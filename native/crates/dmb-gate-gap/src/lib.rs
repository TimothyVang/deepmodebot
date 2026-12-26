use dmb_gate_base::util::{json_escape, parallel_map, walk_files};
use dmb_core::paths::{atomic_write_text, inside, real_path};
use dmb_core::time::now_iso8601;
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::fs;
use std::io::Write as _;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::{LazyLock, OnceLock};
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct GapFinding {
    pub severity: &'static str,
    pub rule: &'static str,
    pub file: String,
    pub line: usize,
    pub message: String,
    pub fix: String,
}

const SCAN_EXTS: &[&str] = &[
    "md", "py", "mjs", "cjs", "js", "ts", "tsx", "jsx", "sh", "rs", "go", "json", "yml", "yaml",
    "toml",
];

const JS_EXTS: &[&str] = &["ts", "tsx", "js", "jsx", "mjs", "cjs"];

fn is_test_rel(rel: &str) -> bool {
    let low = rel.to_ascii_lowercase();
    for seg in [
        "tests/", "test/", "spec/", "__tests__/", "evals/", "corpus/", "fixtures/",
    ] {
        if low.starts_with(seg) || low.contains(&format!("/{}", seg)) {
            return true;
        }
    }
    let file_name = low.rsplit('/').next().unwrap_or(&low);
    file_name.starts_with("test_")
        || file_name.contains("_test.")
        || file_name.contains(".test.")
        || file_name.contains(".spec.")
}

fn scrub_c_like_line(line: &str, keep_strings: bool) -> String {
    let bytes = line.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut quote: Option<u8> = None;
    let mut i = 0;
    while i < bytes.len() {
        let b = bytes[i];
        if let Some(q) = quote {
            if b == b'\\' && i + 1 < bytes.len() {
                if keep_strings {
                    out.push(b);
                    out.push(bytes[i + 1]);
                } else {
                    out.extend_from_slice(b"  ");
                }
                i += 2;
                continue;
            }
            if b == q {
                out.push(b);
                quote = None;
            } else if keep_strings {
                out.push(b);
            } else {
                out.push(b' ');
            }
            i += 1;
            continue;
        }
        if b == b'/' && i + 1 < bytes.len() && bytes[i + 1] == b'/' {
            break;
        }
        if b == b'/' && i + 1 < bytes.len() && bytes[i + 1] == b'*' {
            if let Some(end) = line[i + 2..].find("*/") {
                out.resize(out.len() + end + 4, b' ');
                i += end + 4;
                continue;
            }
            break;
        }
        if b == b'\'' || b == b'"' || b == b'`' {
            quote = Some(b);
            out.push(b);
            i += 1;
            continue;
        }
        out.push(b);
        i += 1;
    }
    String::from_utf8_lossy(&out).into_owned()
}

fn extract_argparse_flags(txt: &str) -> BTreeSet<String> {
    let mut flags = BTreeSet::new();
    let mut rest = txt;
    while let Some(idx) = rest.find(".add_argument(") {
        let after = &rest[idx + ".add_argument(".len()..];
        let mut depth = 1i32;
        let mut end_idx = after.len();
        for (ci, ch) in after.char_indices() {
            if ch == '(' {
                depth += 1;
            } else if ch == ')' {
                depth -= 1;
                if depth == 0 {
                    end_idx = ci;
                    break;
                }
            }
        }
        let call_body = &after[..end_idx];
        let bytes = call_body.as_bytes();
        let mut k = 0;
        while k < bytes.len() {
            let q = bytes[k];
            if q == b'\'' || q == b'"' {
                let mut end_q = k + 1;
                while end_q < bytes.len() && bytes[end_q] != q {
                    if bytes[end_q] == b'\\' {
                        end_q += 1;
                    }
                    end_q += 1;
                }
                if end_q < bytes.len() {
                    let lit = &call_body[k + 1..end_q];
                    if lit.starts_with("--")
                        && lit.len() > 2
                        && lit[2..]
                            .bytes()
                            .all(|c| c.is_ascii_alphanumeric() || c == b'-')
                    {
                        flags.insert(lit.to_string());
                    }
                    k = end_q + 1;
                    continue;
                }
            }
            k += 1;
        }
        rest = &after[end_idx..];
    }
    if !flags.is_empty() {
        flags.insert("--help".to_string());
    }
    flags
}

fn discover_cli_subcommands(root: &Path) -> (BTreeSet<String>, BTreeSet<String>) {
    let mut gate_subs = BTreeSet::new();
    let mut net_subs = BTreeSet::new();

    if let Ok(txt) = fs::read_to_string(root.join("native/dmb-gate/src/main.rs")) {
        for line in txt.lines() {
            let t = line.trim();
            if let Some(rest) = t.strip_prefix('"') {
                if let Some(end_q) = rest.find('"') {
                    let cand = &rest[..end_q];
                    let after = rest[end_q + 1..].trim_start();
                    if after.starts_with("=>")
                        && !cand.is_empty()
                        && cand
                            .bytes()
                            .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
                    {
                        gate_subs.insert(cand.to_string());
                    }
                }
            }
        }
    }

    if let Ok(txt) = fs::read_to_string(root.join("bin/deepmodebot.mjs")) {
        if let Some(start) = txt.find("const map = {") {
            let after = &txt[start + "const map = {".len()..];
            if let Some(end) = after.find("};") {
                for line in after[..end].lines() {
                    let t = line.trim();
                    if let Some(colon) = t.find(':') {
                        let key = t[..colon].trim();
                        if !key.is_empty()
                            && key
                                .bytes()
                                .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
                        {
                            gate_subs.insert(key.to_string());
                        }
                    }
                }
            }
        }
    }

    if let Ok(txt) = fs::read_to_string(root.join("native/dmb-net/main.go")) {
        for line in txt.lines() {
            let t = line.trim();
            if let Some(rest) = t.strip_prefix("case \"") {
                if let Some(end_q) = rest.find("\":") {
                    let cand = &rest[..end_q];
                    if !cand.is_empty()
                        && cand
                            .bytes()
                            .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
                    {
                        net_subs.insert(cand.to_string());
                    }
                }
            }
        }
    }

    (gate_subs, net_subs)
}

fn scan_md_line_flags(
    rel: &str,
    line_no: usize,
    line: &str,
    argparse_by_name: &BTreeMap<String, Vec<(String, BTreeSet<String>)>>,
    out: &mut Vec<GapFinding>,
) {
    let bytes = line.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        if let Some(py_pos) = line[i..].find(".py") {
            let dot_idx = i + py_pos;
            let after_py = dot_idx + 3;
            let valid_end =
                after_py == bytes.len() || !(bytes[after_py].is_ascii_alphanumeric() || bytes[after_py] == b'_');
            if valid_end {
                let mut start = dot_idx;
                while start > 0
                    && (bytes[start - 1].is_ascii_lowercase()
                        || bytes[start - 1].is_ascii_digit()
                        || bytes[start - 1] == b'_')
                {
                    start -= 1;
                }
                let valid_start = start == 0
                    || matches!(
                        bytes[start - 1],
                        b' ' | b'\t' | b'"' | b'\'' | b'`' | b'/' | b'\\'
                    );
                if valid_start && start < dot_idx {
                    let sname = &line[start..after_py];
                    if let Some(entries) = argparse_by_name.get(sname) {
                        if entries.len() == 1 {
                            let rest = &line[after_py..];
                            let mut tail_end = rest.len();
                            for (ti, ch) in rest.char_indices() {
                                if matches!(ch, '`' | '|' | ';' | ')') {
                                    tail_end = ti;
                                    break;
                                }
                                if ch == '&' && rest[ti..].starts_with("&&") {
                                    tail_end = ti;
                                    break;
                                }
                            }
                            let tail = &rest[..tail_end];
                            if !tail.contains("--<") && !tail.contains("--{") {
                                let (srel, valid_flags) = &entries[0];
                                let tb = tail.as_bytes();
                                let mut p = 0;
                                while p + 2 < tb.len() {
                                    if tb[p] == b'-'
                                        && tb[p + 1] == b'-'
                                        && (p > 0 && tb[p - 1].is_ascii_whitespace())
                                        && tb[p + 2].is_ascii_lowercase()
                                    {
                                        let mut fe = p + 2;
                                        while fe < tb.len()
                                            && (tb[fe].is_ascii_lowercase()
                                                || tb[fe].is_ascii_digit()
                                                || tb[fe] == b'-')
                                        {
                                            fe += 1;
                                        }
                                        let boundary_ok = fe == tb.len()
                                            || tb[fe].is_ascii_whitespace()
                                            || matches!(tb[fe], b'=' | b'`' | b'"' | b'\'');
                                        if boundary_ok {
                                            let flg = &tail[p..fe];
                                            if !valid_flags.contains(flg) {
                                                out.push(GapFinding {
                                                    severity: "P1",
                                                    rule: "doc-script-flag-drift",
                                                    file: rel.to_string(),
                                                    line: line_no,
                                                    message: format!(
                                                        "Doc passes `{}` to `{}`, which does not define that flag.",
                                                        flg, srel
                                                    ),
                                                    fix: format!(
                                                        "Update `{}` or add `{}` to `{}`'s argparse definition.",
                                                        rel, flg, srel
                                                    ),
                                                });
                                            }
                                        }
                                        p = fe;
                                        continue;
                                    }
                                    p += 1;
                                }
                            }
                        }
                    }
                }
            }
            i = after_py;
        } else {
            break;
        }
    }
}

fn scan_md_cli_subcommands(
    rel: &str,
    line_no: usize,
    line: &str,
    gate_subs: &BTreeSet<String>,
    net_subs: &BTreeSet<String>,
    out: &mut Vec<GapFinding>,
) {
    for prefix in ["dmb-gate ", "deepmodebot gate "] {
        let mut start = 0;
        while let Some(pos) = line[start..].find(prefix) {
            let idx = start + pos;
            let prev_ok = idx == 0
                || !matches!(
                    line.as_bytes()[idx - 1],
                    b'/' | b'.' | b'-' | b'_' | b'a'..=b'z' | b'A'..=b'Z' | b'0'..=b'9'
                );
            let after = idx + prefix.len();
            if prev_ok && !gate_subs.is_empty() {
                let rest = line[after..].trim_start();
                let tok: String = rest
                    .chars()
                    .take_while(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || *c == '-' || *c == '|')
                    .collect();
                if !tok.is_empty() && rest.chars().next().map(|c| c.is_ascii_lowercase()).unwrap_or(false) {
                    for part in tok.split('|') {
                        if !part.is_empty() && part != "help" && !gate_subs.contains(part) {
                            out.push(GapFinding {
                                severity: "P1",
                                rule: "doc-cli-subcommand-drift",
                                file: rel.to_string(),
                                line: line_no,
                                message: format!("Doc references unknown dmb-gate subcommand `{}`.", part),
                                fix: "Update the documented gate subcommand or wire it into dmb-gate and bin/deepmodebot.mjs.".to_string(),
                            });
                        }
                    }
                }
            }
            start = after;
        }
    }

    let mut start = 0;
    while let Some(pos) = line[start..].find("dmb-net ") {
        let idx = start + pos;
        let prev_ok = idx == 0
            || !matches!(
                line.as_bytes()[idx - 1],
                b'/' | b'.' | b'-' | b'_' | b'a'..=b'z' | b'A'..=b'Z' | b'0'..=b'9'
            );
        let after = idx + "dmb-net ".len();
        if prev_ok && !net_subs.is_empty() {
            let rest = line[after..].trim_start();
            let tok: String = rest
                .chars()
                .take_while(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || *c == '-' || *c == '|')
                .collect();
            if !tok.is_empty() && rest.chars().next().map(|c| c.is_ascii_lowercase()).unwrap_or(false) {
                for part in tok.split('|') {
                    if !part.is_empty() && part != "help" && !net_subs.contains(part) {
                        out.push(GapFinding {
                            severity: "P1",
                            rule: "doc-cli-subcommand-drift",
                            file: rel.to_string(),
                            line: line_no,
                            message: format!("Doc references unknown dmb-net subcommand `{}`.", part),
                            fix: "Update the documented dmb-net subcommand or add it to native/dmb-net/main.go.".to_string(),
                        });
                    }
                }
            }
        }
        start = after;
    }
}

fn check_replaces_comment(
    rel: &str,
    line_no: usize,
    line: &str,
    live_paths: &BTreeSet<String>,
    live_basenames: &BTreeSet<String>,
    out: &mut Vec<GapFinding>,
) {
    let comment = if let Some(idx) = line.find("//") {
        &line[idx + 2..]
    } else if let Some(idx) = line.find('#') {
        &line[idx + 1..]
    } else {
        return;
    };
    let low = comment.to_ascii_lowercase();
    let Some(rpos) = low.find("replaces ") else {
        return;
    };
    let prev_ok = rpos == 0 || !low.as_bytes()[rpos - 1].is_ascii_alphanumeric();
    if !prev_ok {
        return;
    }
    let after = comment[rpos + "replaces ".len()..].trim_start();
    let cand: String = after
        .chars()
        .take_while(|c| c.is_ascii_alphanumeric() || matches!(c, '_' | '.' | '/' | '-'))
        .collect();
    let cand = cand.trim_end_matches('.').trim_start_matches("./");
    let valid_ext = ["py", "rs", "go", "ts", "js", "mjs", "sh"]
        .iter()
        .any(|ext| cand.ends_with(&format!(".{}", ext)));
    if !valid_ext {
        return;
    }
    let base = cand.rsplit('/').next().unwrap_or(cand);
    let still_live = live_paths.contains(cand)
        || (!cand.contains('/') && live_basenames.contains(base))
        || live_paths.iter().any(|p| p.ends_with(&format!("/{}", cand)));
    if still_live {
        out.push(GapFinding {
            severity: "P1",
            rule: "stale-replaces-claim",
            file: rel.to_string(),
            line: line_no,
            message: format!(
                "Comment claims to replace `{}`, which is still an active file in the repo.",
                cand
            ),
            fix: format!(
                "Migrate callers and delete `{}`, or clarify how this module complements `{}`.",
                cand, cand
            ),
        });
    }
}

fn is_js_teardown_prefix(prefix: &str) -> bool {
    for kw in ["finished", "unlink", "rm", "rmdir", "close", "abort", "cancel", "dispose"] {
        let mut start = 0;
        while let Some(pos) = prefix[start..].find(kw) {
            let idx = start + pos;
            let prev_ok = idx == 0 || !(prefix.as_bytes()[idx - 1].is_ascii_alphanumeric() || prefix.as_bytes()[idx - 1] == b'_');
            let after = idx + kw.len();
            let next_ok = after == prefix.len() || !(prefix.as_bytes()[after].is_ascii_alphanumeric() || prefix.as_bytes()[after] == b'_');
            if prev_ok && next_ok {
                return true;
            }
            start = after;
        }
    }
    false
}

fn has_js_empty_catch(scrubbed: &str) -> bool {
    let Some(pos) = scrubbed.find(".catch") else {
        return false;
    };
    if is_js_teardown_prefix(&scrubbed[..pos]) {
        return false;
    }
    let after = scrubbed[pos + 6..].trim_start();
    let Some(inner) = after.strip_prefix('(') else {
        return false;
    };
    let Some(brace_open) = inner.find('{') else {
        return false;
    };
    let between = inner[..brace_open].trim();
    let is_fn = between.contains("=>") || between.starts_with("function");
    if !is_fn {
        return false;
    }
    let after_open = inner[brace_open + 1..].trim_start();
    let Some(after_close) = after_open.strip_prefix('}') else {
        return false;
    };
    after_close.trim_start().starts_with(')')
}

fn has_js_stub_throw(with_str: &str) -> bool {
    let low = with_str.to_ascii_lowercase();
    let Some(pos) = low.find("throw new error") else {
        return false;
    };
    let after = low[pos + "throw new error".len()..].trim_start();
    let Some(inner) = after.strip_prefix('(') else {
        return false;
    };
    let inner = inner.trim_start();
    let Some(_q) = inner.bytes().next().filter(|b| *b == b'\'' || *b == b'"') else {
        return false;
    };
    let msg = &inner[1..];
    msg.starts_with("not implemented")
        || msg.starts_with("todo")
        || msg.starts_with("unimplemented")
}

fn indent_width(line: &str) -> usize {
    line.bytes()
        .take_while(|b| *b == b' ' || *b == b'\t')
        .map(|b| if b == b'\t' { 4 } else { 1 })
        .sum()
}

fn strip_py_comment(line: &str) -> &str {
    let bytes = line.as_bytes();
    let mut quote: Option<u8> = None;
    let mut i = 0;
    while i < bytes.len() {
        let b = bytes[i];
        if let Some(q) = quote {
            if b == b'\\' && i + 1 < bytes.len() {
                i += 2;
                continue;
            }
            if b == q {
                quote = None;
            }
            i += 1;
            continue;
        }
        if b == b'\'' || b == b'"' {
            quote = Some(b);
            i += 1;
            continue;
        }
        if b == b'#' {
            return line[..i].trim_end();
        }
        i += 1;
    }
    line.trim_end()
}

#[derive(Clone, Copy)]
enum PyScope {
    Class { is_abstract: bool },
    Func,
}

fn is_py_abstract_class_header(rest: &str) -> bool {
    let Some(open) = rest.find('(') else {
        return false;
    };
    let Some(close) = rest[open + 1..].rfind(')') else {
        return false;
    };
    let bases = &rest[open + 1..open + 1 + close];
    for part in bases.split(',') {
        let base_no_gen = part.split('[').next().unwrap_or("").trim();
        let tail = base_no_gen.rsplit('.').next().unwrap_or("").trim();
        if matches!(tail, "ABC" | "Protocol") {
            return true;
        }
    }
    false
}

fn find_py_def_header_colon(lines: &[&str], start: usize) -> Option<(usize, String)> {
    let mut sig_end = start;
    let mut paren_depth: i32 = 0;
    let mut saw_open_paren = false;
    let mut in_quote: Option<char> = None;
    while sig_end < lines.len() {
        let sc = strip_py_comment(lines[sig_end]);
        let mut escaped = false;
        for (bidx, ch) in sc.char_indices() {
            if let Some(q) = in_quote {
                if escaped {
                    escaped = false;
                } else if ch == '\\' {
                    escaped = true;
                } else if ch == q {
                    in_quote = None;
                }
                continue;
            }
            match ch {
                '\'' | '"' => in_quote = Some(ch),
                '(' | '[' | '{' => {
                    if ch == '(' {
                        saw_open_paren = true;
                    }
                    paren_depth += 1;
                }
                ')' | ']' | '}' => {
                    paren_depth -= 1;
                }
                ':' if saw_open_paren && paren_depth <= 0 => {
                    let inline_tail = sc[bidx + 1..].trim().to_string();
                    return Some((sig_end, inline_tail));
                }
                _ => {}
            }
        }
        sig_end += 1;
    }
    None
}

fn split_py_inline_stmts(inline_tail: &str) -> Vec<String> {
    let mut parts = Vec::new();
    let mut cur = String::new();
    let mut in_quote: Option<char> = None;
    let mut escaped = false;
    for ch in inline_tail.chars() {
        if let Some(q) = in_quote {
            cur.push(ch);
            if escaped {
                escaped = false;
            } else if ch == '\\' {
                escaped = true;
            } else if ch == q {
                in_quote = None;
            }
            continue;
        }
        match ch {
            '\'' | '"' => {
                in_quote = Some(ch);
                cur.push(ch);
            }
            ';' => {
                let t = cur.trim();
                if !t.is_empty() {
                    parts.push(t.to_string());
                }
                cur.clear();
            }
            _ => cur.push(ch),
        }
    }
    let tail = cur.trim();
    if !tail.is_empty() {
        parts.push(tail.to_string());
    }
    if let Some(first) = parts.first() {
        let is_str_doc = (first.starts_with('"') && first.ends_with('"') && first.len() >= 2)
            || (first.starts_with('\'') && first.ends_with('\'') && first.len() >= 2);
        if is_str_doc && first != "..." {
            parts.remove(0);
        }
    }
    parts
}

fn is_py_broad_except(clause: &str) -> bool {
    let trimmed = clause.trim();
    if trimmed == "except:" {
        return true;
    }
    let Some(rest) = trimmed.strip_prefix("except") else {
        return false;
    };
    if !rest.starts_with(char::is_whitespace) && !rest.starts_with('(') {
        return false;
    }
    let Some(body) = rest.trim().strip_suffix(':') else {
        return false;
    };
    let body = body.trim();
    if body.is_empty() {
        return true;
    }
    let expr = if let Some((before_as, after_as)) = body.rsplit_once(" as ") {
        let ident = after_as.trim();
        if !ident.is_empty() && ident.chars().all(|c| c.is_ascii_alphanumeric() || c == '_') {
            before_as.trim()
        } else {
            body
        }
    } else {
        body
    };
    let inner = expr
        .strip_prefix('(')
        .and_then(|s| s.strip_suffix(')'))
        .unwrap_or(expr);
    inner
        .split(',')
        .any(|item| matches!(item.trim(), "Exception" | "BaseException"))
}

fn scan_python_file_gaps(rel: &str, txt: &str, out: &mut Vec<GapFinding>) {
    let lines: Vec<&str> = txt.lines().collect();
    let n = lines.len();

    let mut scope_stack: Vec<(usize, PyScope)> = Vec::new();
    let mut pending_abstract_dec = false;
    let mut i = 0;

    while i < n {
        let raw = lines[i];
        let clean = strip_py_comment(raw);
        let trimmed = clean.trim();
        if trimmed.is_empty() {
            i += 1;
            continue;
        }
        let ind = indent_width(raw);
        scope_stack.retain(|(si, _)| *si < ind);

        if trimmed.starts_with('@') {
            if trimmed.contains("abstract") || trimmed.ends_with("overload") {
                pending_abstract_dec = true;
            }
            i += 1;
            continue;
        }

        if let Some(rest) = trimmed.strip_prefix("class ") {
            pending_abstract_dec = false;
            let is_abs = is_py_abstract_class_header(rest);
            scope_stack.push((ind, PyScope::Class { is_abstract: is_abs }));
            i += 1;
            continue;
        }

        if trimmed == "except:" || trimmed.starts_with("except:") {
            let inline_after = trimmed.strip_prefix("except:").unwrap_or("").trim();
            let bare_swallowed = if !inline_after.is_empty() {
                let parts = split_py_inline_stmts(inline_after);
                parts.len() == 1 && (parts[0] == "pass" || parts[0] == "...")
            } else {
                let mut j = i + 1;
                let mut body_lines = Vec::new();
                while j < n {
                    let b_clean = strip_py_comment(lines[j]);
                    let bt = b_clean.trim();
                    if bt.is_empty() {
                        j += 1;
                        continue;
                    }
                    if indent_width(lines[j]) <= ind {
                        break;
                    }
                    body_lines.push(bt);
                    j += 1;
                }
                body_lines.len() == 1 && (body_lines[0] == "pass" || body_lines[0] == "...")
            };
            if bare_swallowed {
                out.push(GapFinding {
                    severity: "P1",
                    rule: "swallowed-exception",
                    file: rel.to_string(),
                    line: i + 1,
                    message: "Bare `except: pass` silently swallows all errors including KeyboardInterrupt/SystemExit.".to_string(),
                    fix: "Catch a narrow exception type and handle, log, or re-raise it.".to_string(),
                });
            }
        }

        let def_rest = trimmed
            .strip_prefix("def ")
            .or_else(|| trimmed.strip_prefix("async def "));
        if let Some(drest) = def_rest {
            let parent_is_abstract = matches!(
                scope_stack.last(),
                Some((_, PyScope::Class { is_abstract: true }))
            );
            let is_abstract = pending_abstract_dec || parent_is_abstract;
            pending_abstract_dec = false;
            scope_stack.push((ind, PyScope::Func));

            let fname: String = drest
                .chars()
                .take_while(|c| c.is_ascii_alphanumeric() || *c == '_')
                .collect();
            let def_line = i + 1;

            let Some((sig_end, inline_tail)) = find_py_def_header_colon(&lines, i) else {
                i += 1;
                continue;
            };

            let mut stmts: Vec<(usize, usize, String)> = Vec::new();
            if !inline_tail.is_empty() {
                for part in split_py_inline_stmts(&inline_tail) {
                    stmts.push((sig_end + 1, ind + 4, part));
                }
            } else {
                let mut j = sig_end + 1;
                while j < n {
                    let bc = strip_py_comment(lines[j]);
                    let bt = bc.trim();
                    if bt.is_empty() {
                        j += 1;
                        continue;
                    }
                    let bind = indent_width(lines[j]);
                    if bind <= ind {
                        break;
                    }
                    if stmts.is_empty() && (bt.starts_with("\"\"\"") || bt.starts_with("'''")) {
                        let delim = &bt[..3];
                        if bt.len() >= 6 && bt[3..].contains(delim) {
                            j += 1;
                            continue;
                        }
                        j += 1;
                        while j < n && !lines[j].contains(delim) {
                            j += 1;
                        }
                        j += 1;
                        continue;
                    }
                    stmts.push((j + 1, bind, bt.to_string()));
                    j += 1;
                }
            }

            let is_exempt = (fname.starts_with("__") && fname.ends_with("__"))
                || matches!(fname.as_str(), "log_message" | "noop" | "_noop");

            if !is_abstract && !is_exempt && stmts.len() == 1 {
                let s0 = stmts[0].2.as_str();
                if s0 == "pass" || s0 == "..." {
                    out.push(GapFinding {
                        severity: "P1",
                        rule: "hollow-stub-body",
                        file: rel.to_string(),
                        line: def_line,
                        message: format!("Function `{}` has a hollow no-op body (`pass`/`...`).", fname),
                        fix: "Implement real behavior, mark `@abstractmethod` on a Protocol/ABC, or delete dead scaffolding.".to_string(),
                    });
                } else if s0 == "raise NotImplementedError" || s0.starts_with("raise NotImplementedError(") {
                    out.push(GapFinding {
                        severity: "P1",
                        rule: "hollow-stub-body",
                        file: rel.to_string(),
                        line: def_line,
                        message: format!(
                            "Function `{}` raises `NotImplementedError` outside an ABC/Protocol.",
                            fname
                        ),
                        fix: "Implement the function or move the interface contract onto an explicit `ABC`/`Protocol`.".to_string(),
                    });
                }
            }

            if !stmts.is_empty() && stmts[0].2 == "try:" {
                let try_ind = stmts[0].1;
                let top_clauses: Vec<(usize, &str)> = stmts
                    .iter()
                    .filter(|(_, bi, _)| *bi == try_ind)
                    .map(|(ln, _, txt_s)| (*ln, txt_s.as_str()))
                    .collect();
                let only_try_except = top_clauses.len() >= 2
                    && top_clauses[1..]
                        .iter()
                        .all(|(_, c)| c.starts_with("except ") || c.starts_with("except(") || *c == "except:");
                if only_try_except {
                    let mut all_broad_pass = true;
                    for (cl_idx, (cl_line, cl_txt)) in top_clauses.iter().enumerate().skip(1) {
                        if !is_py_broad_except(cl_txt) {
                            all_broad_pass = false;
                            break;
                        }
                        let next_top_line = top_clauses
                            .get(cl_idx + 1)
                            .map(|(nl, _)| *nl)
                            .unwrap_or(usize::MAX);
                        let handler_body: Vec<&str> = stmts
                            .iter()
                            .filter(|(ln, bi, _)| *ln > *cl_line && *ln < next_top_line && *bi > try_ind)
                            .map(|(_, _, t)| t.as_str())
                            .collect();
                        if handler_body.len() != 1
                            || (handler_body[0] != "pass" && handler_body[0] != "...")
                        {
                            all_broad_pass = false;
                            break;
                        }
                    }
                    if all_broad_pass {
                        out.push(GapFinding {
                            severity: "P1",
                            rule: "swallowed-exception",
                            file: rel.to_string(),
                            line: top_clauses[1].0,
                            message: format!(
                                "Function `{}` wraps its entire body in broad `except Exception: pass`.",
                                fname
                            ),
                            fix: "Catch narrow expected errors or surface/return structured failure state.".to_string(),
                        });
                    }
                }
            }

            i += 1;
            continue;
        }

        pending_abstract_dec = false;
        i += 1;
    }
}


pub fn scan_repo_gaps(root: &Path) -> (usize, Vec<GapFinding>) {
    let has_plugins = root.join("plugins").is_dir();
    let files: Vec<PathBuf> = walk_files(root, None, dmb_gate_base::util::SKIP_DIRS);

    let loaded = parallel_map(&files, |p| {
        let meta = fs::symlink_metadata(p).ok()?;
        if meta.file_type().is_symlink() || !meta.is_file() || meta.len() > 512_000 {
            return None;
        }
        let rel_p = p.strip_prefix(root).ok()?;
        let rel = rel_p.to_string_lossy().replace('\\', "/");
        let is_test = is_test_rel(&rel);
        let fname = p
            .file_name()
            .and_then(|s| s.to_str())
            .unwrap_or("")
            .to_string();
        let ext = p
            .extension()
            .and_then(|s| s.to_str())
            .map(|s| s.to_ascii_lowercase())
            .unwrap_or_default();
        let want_text = SCAN_EXTS.contains(&ext.as_str())
            && (has_plugins || !matches!(ext.as_str(), "json" | "yml" | "yaml" | "toml"));
        let txt = if want_text {
            fs::read_to_string(p).ok()
        } else {
            None
        };
        Some((rel, fname, ext, is_test, txt))
    });

    let mut all_texts: BTreeMap<String, String> = BTreeMap::new();
    let mut live_paths: BTreeSet<String> = BTreeSet::new();
    let mut live_basenames: BTreeSet<String> = BTreeSet::new();
    let mut argparse_by_name: BTreeMap<String, Vec<(String, BTreeSet<String>)>> = BTreeMap::new();
    let mut asset_scripts: Vec<String> = Vec::new();

    for item in loaded.into_iter().flatten() {
        let (rel, fname, ext, is_test, txt_opt) = item;
        if !is_test {
            live_paths.insert(rel.clone());
            live_basenames.insert(fname.clone());
        }
        let Some(txt) = txt_opt else {
            continue;
        };
        if ext == "py" && !is_test {
            let parts: Vec<&str> = rel.split('/').collect();
            let is_skill_script = (parts.len() == 6
                && parts[0] == "plugins"
                && parts[2] == "skills"
                && parts[4] == "scripts")
                || (parts.len() == 7
                    && parts[0] == "plugins"
                    && parts[2] == "skills"
                    && parts[4] == "assets");
            if is_skill_script && fname != "__init__.py" {
                asset_scripts.push(rel.clone());
            }
            if txt.contains(".add_argument(")
                && !txt.contains("parse_known_args")
                && !txt.contains("REMAINDER")
                && !txt.contains("parse_intermixed_args")
            {
                let flags = extract_argparse_flags(&txt);
                if !flags.is_empty() {
                    argparse_by_name
                        .entry(fname)
                        .or_default()
                        .push((rel.clone(), flags));
                }
            }
        }
        all_texts.insert(rel, txt);
    }
    let files_checked = all_texts.len();
    let (gate_subs, net_subs) = discover_cli_subcommands(root);
    let entries: Vec<(&String, &String)> = all_texts.iter().collect();

    let per_file = parallel_map(&entries, |&(rel, txt)| {
        let mut local = Vec::new();
        let ext = Path::new(rel)
            .extension()
            .and_then(|s| s.to_str())
            .map(|s| s.to_ascii_lowercase())
            .unwrap_or_default();
        let is_test = is_test_rel(rel);

        if ext == "md" {
            let fname = Path::new(rel)
                .file_name()
                .and_then(|s| s.to_str())
                .unwrap_or("");
            if rel.starts_with("docs/evidence/")
                || rel.starts_with("docs/research/")
                || rel.starts_with("evals/")
                || rel.starts_with("trending/")
                || fname.to_ascii_uppercase().starts_with("CHANGELOG")
            {
                return local;
            }
            for (idx, line) in txt.lines().enumerate() {
                scan_md_line_flags(rel, idx + 1, line, &argparse_by_name, &mut local);
                scan_md_cli_subcommands(rel, idx + 1, line, &gate_subs, &net_subs, &mut local);
            }
            return local;
        }

        if is_test {
            return local;
        }

        if matches!(ext.as_str(), "py" | "rs" | "go") || JS_EXTS.contains(&ext.as_str()) {
            for (idx, line) in txt.lines().enumerate() {
                check_replaces_comment(rel, idx + 1, line, &live_paths, &live_basenames, &mut local);
            }
        }

        if ext == "py" {
            scan_python_file_gaps(rel, txt, &mut local);
        } else if ext == "rs" {
            for (idx, line) in txt.lines().enumerate() {
                if line.trim_start().starts_with("#[cfg(test)]") {
                    break;
                }
                let scrubbed = scrub_c_like_line(line, false);
                if scrubbed.contains("todo!(") || scrubbed.contains("unimplemented!(") {
                    local.push(GapFinding {
                        severity: "P1",
                        rule: "hollow-stub-body",
                        file: rel.clone(),
                        line: idx + 1,
                        message: "Production Rust code leaves `todo!()` / `unimplemented!()` stub.".to_string(),
                        fix: "Implement the code path before shipping.".to_string(),
                    });
                }
            }
        } else if JS_EXTS.contains(&ext.as_str()) && !rel.starts_with("docs/assets/") {
            for (idx, line) in txt.lines().enumerate() {
                let scrubbed_no_str = scrub_c_like_line(line, false);
                let scrubbed_with_str = scrub_c_like_line(line, true);
                if has_js_empty_catch(&scrubbed_no_str) {
                    local.push(GapFinding {
                        severity: "P1",
                        rule: "swallowed-exception",
                        file: rel.clone(),
                        line: idx + 1,
                        message: "Empty `.catch(() => {})` silently drops rejected Promises.".to_string(),
                        fix: "Log, propagate, or surface structured error state instead of swallowing rejections.".to_string(),
                    });
                }
                if scrubbed_no_str.contains("throw new Error")
                    && has_js_stub_throw(&scrubbed_with_str)
                {
                    local.push(GapFinding {
                        severity: "P1",
                        rule: "hollow-stub-body",
                        file: rel.clone(),
                        line: idx + 1,
                        message: "Production JS/TS code throws a `not implemented` / `TODO` placeholder error.".to_string(),
                        fix: "Implement the real handler or remove the dead entrypoint.".to_string(),
                    });
                }
            }
        }

        local
    });

    let mut findings: Vec<GapFinding> = per_file.into_iter().flatten().collect();

    for srel in &asset_scripts {
        let sname = Path::new(srel)
            .file_name()
            .and_then(|s| s.to_str())
            .unwrap_or("");
        let stem = Path::new(srel)
            .file_stem()
            .and_then(|s| s.to_str())
            .unwrap_or("");
        let sdir = Path::new(srel)
            .parent()
            .map(|p| p.to_string_lossy().replace('\\', "/"))
            .unwrap_or_default();
        let sdir_prefix = format!("{}/", sdir);
        let mut referenced = false;
        for (orel, otxt) in &all_texts {
            if orel == srel {
                continue;
            }
            if orel.starts_with(&sdir_prefix) && is_test_rel(orel) {
                continue;
            }
            if otxt.contains(sname) || (orel.starts_with(&sdir_prefix) && otxt.contains(stem)) {
                referenced = true;
                break;
            }
        }
        if !referenced {
            findings.push(GapFinding {
                severity: "P2",
                rule: "unwired-script-asset",
                file: srel.clone(),
                line: 1,
                message: format!(
                    "Skill script `{}` is never referenced by any skill, command, CLI, or non-test module.",
                    srel
                ),
                fix: "Wire the script into its owning SKILL.md / reference workflow or remove dead code.".to_string(),
            });
        }
    }

    let sev_rank = |s: &str| match s {
        "P0" => 0usize,
        "P1" => 1,
        _ => 2,
    };
    findings.sort_by(|a, b| {
        sev_rank(a.severity)
            .cmp(&sev_rank(b.severity))
            .then_with(|| a.file.cmp(&b.file))
            .then_with(|| a.line.cmp(&b.line))
            .then_with(|| a.rule.cmp(b.rule))
    });

    (files_checked, findings)
}

const EVIDENCE_TIERS: &[&str] = &[
    "code-verified",
    "peer-reviewed",
    "spec-rfc",
    "measured",
    "preprint",
    "docs-only",
    "unverified",
];
const DISCONFIRM_RESULTS: &[&str] = &["survived", "qualified", "refuted"];
const REPO_STATES: &[&str] = &["missing", "partial", "stubbed", "divergent", "parity"];
const PRIORITIES: &[&str] = &["P0", "P1", "P2"];
const CODE_EXTS: &[&str] = &["py", "mjs", "cjs", "js", "ts", "tsx", "jsx", "rs", "go", "sh"];
const CURATION_STATES: &[&str] = &["raw", "curated", "discarded"];
const QUESTION_STATES: &[&str] = &["pending", "in_progress", "resolved", "failed", "discarded"];
const QUESTION_PRIORITIES: &[&str] = &["high", "medium", "low"];
const CONTRADICTION_STATES: &[&str] = &["open", "resolved"];
const SURVIVED_SUPPORT_FLOOR: f64 = 0.12;
const MEDIUM_SUPPORT_FLOOR: f64 = 0.25;
const HIGH_SUPPORT_FLOOR: f64 = 0.50;
const QUESTION_DUP_JACCARD: f64 = 0.55;
const CLAIM_DUP_JACCARD: f64 = 0.85;
const SUPPORT_CONTEXT_LINES: usize = 5;
const SUPPORT_HEAD_LINES: usize = 120;
const SUPPORT_MIN_WINDOW_CHARS: usize = 150;

const STOPWORDS: &[&str] = &[
    "a", "about", "above", "across", "after", "again", "against", "all", "also", "am", "among", "an",
    "and", "any", "are", "as", "at", "be", "been", "before", "being", "below", "between", "both",
    "but", "by", "can", "could", "did", "do", "does", "doing", "done", "down", "during", "each",
    "else", "few", "for", "from", "further", "had", "has", "have", "having", "he", "her", "here",
    "his", "how", "i", "if", "in", "into", "is", "it", "its", "just", "may", "me", "might", "more",
    "most", "must", "my", "no", "nor", "not", "of", "off", "on", "only", "onto", "or", "other",
    "our", "out", "over", "own", "per", "same", "shall", "she", "should", "so", "some", "such",
    "than", "that", "the", "their", "them", "then", "there", "these", "they", "this", "those",
    "through", "to", "too", "under", "up", "very", "via", "vs", "was", "we", "were", "what", "when",
    "where", "whether", "which", "while", "who", "whom", "whose", "why", "will", "with", "within",
    "without", "would", "yes", "you", "your",
];
const SCOPE_LEAD_WORDS: &[&str] = &[
    "analyse", "analysis", "analyze", "assess", "audit", "best", "build", "check", "compare",
    "comparison", "current", "deep", "describe", "design", "determine", "discuss", "evaluate",
    "evaluation", "examine", "explain", "find", "future", "give", "guide", "identify", "implement",
    "improve", "introduction", "investigate", "latest", "list", "map", "modern", "new", "outline",
    "overview", "propose", "provide", "recommend", "research", "review", "show", "state", "study",
    "summarise", "summarize", "survey", "tell", "top", "use", "using", "verify", "versus",
];
const GENERIC_ACRONYMS: &[&str] = &[
    "ai", "api", "cpu", "gpu", "http", "https", "json", "llm", "ml", "nlp", "sdk", "sql", "url", "xml",
];
const HYPHEN_PREFIX_WORDS: &[&str] = &[
    "anti", "built", "co", "cross", "double", "end", "first", "full", "half", "high", "large", "long",
    "low", "multi", "next", "non", "open", "post", "pre", "re", "real", "self", "semi", "short",
    "single", "small", "state", "sub", "top", "well", "wide", "zero",
];
const SHORT_TECH_TOKENS: &[&str] = &[
    "db", "io", "ip", "os", "fs", "ui", "go", "ts", "js", "py", "rs", "ci", "pr", "kv", "s3", "ml",
    "ai", "rl", "v1", "v2", "v3",
];
const META_FILLER_PHRASES: &[&str] = &[
    "the provided text",
    "the provided context",
    "the given text",
    "the provided document",
    "based on the information provided",
    "according to the text",
    "as an ai",
    "this passage",
];

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct ClaimSupport {
    pub score: f64,
    pub band: String,
    pub phrase_score: f64,
    pub term_score: f64,
    pub numeric_score: Option<f64>,
    pub matched_terms: usize,
    pub total_terms: usize,
}

fn default_curation_status() -> String {
    "raw".to_string()
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ResearchClaim {
    pub id: String,
    pub claim: String,
    pub evidence_tier: String,
    pub primary_receipt: String,
    pub receipt_kind: String,
    pub disconfirmation_probe: String,
    pub disconfirmation_result: String,
    #[serde(default)]
    pub caveat: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub question_id: String,
    #[serde(default = "default_curation_status")]
    pub curation_status: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub tags: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub counterfactual_check: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub specific_to_reference: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub support: Option<ClaimSupport>,
}

impl ResearchClaim {
    fn is_active(&self) -> bool {
        self.curation_status != "discarded" && self.disconfirmation_result != "refuted"
    }
}

#[derive(Clone, Debug, Default)]
pub struct ClaimAnnotations {
    pub question_id: String,
    pub curation_status: String,
    pub tags: Vec<String>,
    pub counterfactual_check: String,
    pub specific_to_reference: Option<bool>,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ResearchQuestion {
    pub id: String,
    pub question: String,
    pub status: String,
    pub priority: String,
    #[serde(default)]
    pub discovered_by: String,
    #[serde(default)]
    pub last_error: String,
    #[serde(default)]
    pub created_at: String,
    #[serde(default)]
    pub updated_at: String,
}

impl ResearchQuestion {
    fn is_open(&self) -> bool {
        matches!(self.status.as_str(), "pending" | "in_progress" | "failed")
    }
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ResearchContradiction {
    pub id: String,
    pub claim_a: String,
    pub claim_b: String,
    pub summary: String,
    pub status: String,
    #[serde(default)]
    pub resolution: String,
    #[serde(default)]
    pub resolution_question: String,
    #[serde(default)]
    pub created_at: String,
    #[serde(default)]
    pub updated_at: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ResearchGap {
    pub id: String,
    pub capability: String,
    pub source_ref: String,
    pub repo_state: String,
    pub repo_evidence: String,
    pub priority: String,
    pub leverage: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ResearchLedger {
    pub schema_version: u32,
    pub slug: String,
    pub root: String,
    pub question: String,
    pub as_of: String,
    #[serde(default)]
    pub sources: Vec<String>,
    #[serde(default)]
    pub has_code_files: bool,
    #[serde(default)]
    pub repo_gap_baseline: Value,
    #[serde(default)]
    pub claims: Vec<ResearchClaim>,
    #[serde(default)]
    pub gaps: Vec<ResearchGap>,
    #[serde(default)]
    pub scope_entities: Vec<String>,
    #[serde(default)]
    pub questions: Vec<ResearchQuestion>,
    #[serde(default)]
    pub contradictions: Vec<ResearchContradiction>,
}

fn slug_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[a-z0-9]+(?:-[a-z0-9]+)*$").expect("valid regex"))
}

fn trivial_probe_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"(?i)^(?:ok|yes|checked|done|none|n/a|na|verified|looks\s+good|true)\.?$")
            .expect("valid regex")
    })
}

fn universal_claim_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(
            r"(?i)(?:^|[^A-Za-z0-9_])(?:100%|always\s+works|never\s+fails|zero\s+(?:bugs|errors|failures|gaps)|completely\s+bug[- ]free|supports?\s+all|handles?\s+every|guaranteed\s+to)(?:$|[^A-Za-z0-9_])",
        )
        .expect("valid regex")
    })
}

fn adversarial_signal_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(
            r"(?i)\b(?:issues?|bugs?|changelog|breaking|cve|advisor(?:y|ies)|source|code|line|repro|cmd:|test|benchmark|edge|limit|timeout|race|contradict|mismatch|falsif|counterexample|fail|regression|retract\w*|errat\w*|corrigendum|replicat\w*|sample\s+size|p-value|confound\w*|preprint|peer[- ]review\w*|methodolog\w*|ablation|meta[- ]analys\w*|rct|randomiz\w*|conflict|cohort|bias|generaliz\w*|effect\s+size|terminated|withdrawn|counterfactual\w*|lexical|overlap\w*|ssrf|injection\w*|fail-open|bypass\w*|deadlock\w*|drift\w*)\b",
        )
        .expect("valid regex")
    })
}

fn classify_structured_receipt(r: &str) -> Option<&'static str> {
    let (prefix, rest) = r.split_once(':')?;
    let body = rest.trim();
    if body.is_empty() || body.contains(char::is_whitespace) {
        return None;
    }
    match prefix.to_ascii_lowercase().as_str() {
        "doi" if body.starts_with("10.") && body.contains('/') => Some("doi"),
        "pmid" if body.bytes().all(|b| b.is_ascii_digit()) => Some("pubmed"),
        "pmcid" if body.starts_with("PMC") && body.len() > 3 => Some("pubmed"),
        "arxiv" if body.len() >= 6 => Some("arxiv"),
        "nct" if body.starts_with("NCT") && body.len() >= 7 => Some("clinical-trial"),
        "ror" if body.len() >= 6 => Some("ror"),
        "cve" if body.to_ascii_uppercase().starts_with("CVE-") => Some("advisory"),
        "ghsa" if body.to_ascii_uppercase().starts_with("GHSA-") => Some("advisory"),
        "rfc" if body.bytes().all(|b| b.is_ascii_digit()) => Some("rfc"),
        _ => None,
    }
}

fn is_receipt_line_spec(s: &str) -> bool {
    let t = s.trim();
    if t.is_empty() {
        return false;
    }
    match t.split_once('-') {
        Some((a, b)) => {
            !a.is_empty()
                && a.bytes().all(|c| c.is_ascii_digit())
                && !b.is_empty()
                && b.bytes().all(|c| c.is_ascii_digit())
        }
        None => t.bytes().all(|c| c.is_ascii_digit()),
    }
}

fn split_receipt_path_and_span(r: &str) -> (&str, &str, &str) {
    if let Some((head, tail)) = r.rsplit_once(':') {
        if head.len() > 1 && is_receipt_line_spec(tail) {
            if let Some((path2, line2)) = head.rsplit_once(':') {
                if path2.len() > 1
                    && !tail.contains('-')
                    && !line2.is_empty()
                    && line2.bytes().all(|c| c.is_ascii_digit())
                {
                    let line = line2.trim();
                    return (path2.trim(), line, line);
                }
            }
            let tail = tail.trim();
            let (start, end) = tail.split_once('-').unwrap_or((tail, tail));
            return (head.trim(), start.trim(), end.trim());
        }
    }
    (r.trim(), "", "")
}

pub fn split_receipt_path_and_line(r: &str) -> (&str, &str) {
    let (path, start, _) = split_receipt_path_and_span(r);
    (path, start)
}

fn versioned_source_error(r: &str) -> Option<Result<(), String>> {
    let (left, right) = r.split_once(':')?;
    if !left.contains('@') || left.starts_with('/') {
        return None;
    }
    let (repo, rev) = left.split_once('@').unwrap_or((left, ""));
    if repo.trim().is_empty() || rev.trim().is_empty() || right.trim().is_empty() {
        return Some(Err(format!(
            "malformed versioned-source receipt {r:?} (expected non-empty repo@ref:path)"
        )));
    }
    Some(Ok(()))
}

fn verify_local_file_span(cand: &Path, path_part: &str, receipt: &str, start: &str, end: &str) -> Result<(), String> {
    if !cand.is_file() {
        return Err(format!(
            "receipt line spec `{start}` is attached to a directory, not a file: {path_part}"
        ));
    }
    let (Ok(first), Ok(last)) = (start.parse::<usize>(), end.parse::<usize>()) else {
        return Err(format!("unparseable receipt line spec in {receipt}"));
    };
    let total = fs::read(cand)
        .map(|b| String::from_utf8_lossy(&b).lines().count())
        .unwrap_or(0);
    if first < 1 {
        return Err(format!("receipt start line must be >= 1 in {path_part}"));
    }
    if last < first {
        return Err(format!("receipt line range {first}-{last} is inverted in {path_part}"));
    }
    if last > total {
        return Err(format!("receipt line {last} out of range (1..{total}) in {path_part}"));
    }
    Ok(())
}

fn verify_local_or_external_receipt(receipt: &str, root: &Path) -> Result<&'static str, String> {
    let r = receipt.trim();
    if r.is_empty() {
        return Err("empty receipt".to_string());
    }
    if let Some(kind) = classify_structured_receipt(r) {
        return Ok(kind);
    }
    if let Some(rest) = r.strip_prefix("https://").or_else(|| r.strip_prefix("http://")) {
        let valid_host = !rest.is_empty()
            && !rest.contains(char::is_whitespace)
            && (rest.contains('.') || rest.starts_with("localhost"));
        return if valid_host { Ok("url") } else { Err(format!("malformed URL receipt: {receipt}")) };
    }
    if r.starts_with("cmd:") && r.len() > 6 {
        return Ok("command");
    }
    if r.strip_prefix("scan:")
        .or_else(|| r.strip_prefix("missing:"))
        .is_some_and(|rest| !rest.trim().is_empty())
    {
        return Ok("scan-state");
    }
    let versioned = versioned_source_error(r);
    if let Some(Ok(())) = versioned {
        return Ok("versioned-source");
    }
    let (path_part, start, end) = split_receipt_path_and_span(r);
    let safe_root = real_path(root);
    let cand = real_path(&safe_root.join(path_part));
    if !inside(&cand, &safe_root) {
        return Err(format!("receipt path escapes root: {receipt}"));
    }
    if !cand.exists() {
        return Err(match versioned {
            Some(Err(msg)) => msg,
            _ => format!("receipt path does not exist on disk: {path_part}"),
        });
    }
    if !start.is_empty() {
        verify_local_file_span(&cand, path_part, receipt, start, end)?;
    }
    Ok("local-file")
}

fn receipt_window_text(receipt: &str, root: &Path) -> Option<String> {
    let (path_part, start, end) = split_receipt_path_and_span(receipt.trim());
    let safe_root = real_path(root);
    let cand = real_path(&safe_root.join(path_part));
    if !inside(&cand, &safe_root) || !cand.is_file() {
        return None;
    }
    let bytes = fs::read(&cand).ok()?;
    let text = String::from_utf8_lossy(&bytes);
    let lines: Vec<&str> = text.lines().collect();
    let (lo, hi) = match (start.parse::<usize>(), end.parse::<usize>()) {
        (Ok(first), Ok(last)) if first >= 1 && last >= first => (
            first.saturating_sub(SUPPORT_CONTEXT_LINES).max(1),
            last.saturating_add(SUPPORT_CONTEXT_LINES).min(lines.len()),
        ),
        _ => (1, SUPPORT_HEAD_LINES.min(lines.len())),
    };
    if lo > hi {
        return Some(String::new());
    }
    Some(lines[lo - 1..hi].join("\n"))
}

static STOPWORD_SET: LazyLock<HashSet<&'static str>> = LazyLock::new(|| STOPWORDS.iter().copied().collect());
static SCOPE_IDENT_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"(?i)^(?:CVE-\d{4}-\d{4,}|GHSA(?:-[0-9a-z]{4}){3}|RFC-?\d{1,5})$").expect("valid regex")
});
static OWNER_REPO_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"^([A-Za-z0-9][A-Za-z0-9_.-]*)/([A-Za-z0-9][A-Za-z0-9_.-]*)$").expect("valid regex")
});
static COMPOUND_IDENT_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"^[A-Za-z][A-Za-z0-9]*(?:[-_][A-Za-z0-9]+)+$").expect("valid regex"));

fn is_numeric_token(s: &str) -> bool {
    let (int, frac) = match s.split_once('.') {
        Some((i, f)) => (i, Some(f)),
        None => (s, None),
    };
    !int.is_empty()
        && int.bytes().all(|b| b.is_ascii_digit())
        && frac.is_none_or(|f| !f.is_empty() && f.bytes().all(|b| b.is_ascii_digit()))
}

fn is_significant_term(w: &str) -> bool {
    !STOPWORD_SET.contains(w)
        && !w.bytes().all(|b| b.is_ascii_digit())
        && (w.chars().count() >= 3 || SHORT_TECH_TOKENS.contains(&w))
}

fn camel_components(s: &str) -> Vec<String> {
    let chars: Vec<char> = s.chars().collect();
    let mut out = Vec::new();
    let mut cur = String::new();
    for (i, &c) in chars.iter().enumerate() {
        if i > 0 && c.is_uppercase() && !cur.is_empty() {
            let prev = chars[i - 1];
            let next_lower = chars.get(i + 1).is_some_and(|n| n.is_lowercase());
            if prev.is_lowercase() || prev.is_ascii_digit() || (prev.is_uppercase() && next_lower) {
                out.push(cur.to_lowercase());
                cur.clear();
            }
        }
        cur.push(c);
    }
    if !cur.is_empty() {
        out.push(cur.to_lowercase());
    }
    out
}

fn is_word_char(c: char) -> bool {
    c.is_alphanumeric() || matches!(c, '_' | '-' | '.')
}

fn raw_words(text: &str) -> impl Iterator<Item = &str> {
    text.split(|c: char| !is_word_char(c))
        .map(|w| w.trim_matches(|c| matches!(c, '_' | '-' | '.')))
        .filter(|w| !w.is_empty())
}

#[derive(Default)]
struct LexProfile {
    seq: Vec<String>,
    terms: BTreeSet<String>,
    numbers: BTreeSet<String>,
}

fn lex_profile(text: &str) -> LexProfile {
    let mut p = LexProfile::default();
    for word in raw_words(text) {
        if is_numeric_token(word) {
            p.numbers.insert(word.to_string());
            continue;
        }
        for piece in word.split('.').filter(|s| !s.is_empty()) {
            if is_numeric_token(piece) {
                p.numbers.insert(piece.to_string());
                continue;
            }
            let comps: Vec<String> = piece
                .split(['_', '-'])
                .filter(|s| !s.is_empty())
                .flat_map(camel_components)
                .collect();
            if comps.len() > 1 {
                let whole = piece.to_lowercase();
                if is_significant_term(&whole) {
                    p.terms.insert(whole);
                }
            }
            for comp in comps {
                if is_numeric_token(&comp) {
                    p.numbers.insert(comp);
                } else if is_significant_term(&comp) {
                    p.terms.insert(comp.clone());
                    p.seq.push(comp);
                }
            }
        }
    }
    p
}

fn word_set(text: &str) -> BTreeSet<String> {
    raw_words(text)
        .map(str::to_lowercase)
        .filter(|w| is_significant_term(w) && !is_numeric_token(w))
        .collect()
}

fn coverage_tokens(text: &str) -> HashSet<String> {
    let mut out = HashSet::new();
    for word in raw_words(text) {
        out.insert(word.to_lowercase());
        for piece in word.split('.').filter(|s| !s.is_empty()) {
            out.insert(piece.to_lowercase());
            for part in piece.split(['_', '-']).filter(|s| !s.is_empty()) {
                out.insert(part.to_lowercase());
                out.extend(camel_components(part));
            }
        }
    }
    out
}

fn phrase_set(seq: &[String]) -> BTreeSet<String> {
    let mut out = BTreeSet::new();
    for n in 2..=3 {
        for w in seq.windows(n) {
            out.insert(w.join(" "));
        }
    }
    out
}

fn recall_ratio(claim: &BTreeSet<String>, source: &BTreeSet<String>) -> f64 {
    if claim.is_empty() {
        0.0
    } else {
        claim.intersection(source).count() as f64 / claim.len() as f64
    }
}

fn jaccard(a: &BTreeSet<String>, b: &BTreeSet<String>) -> f64 {
    let union = a.union(b).count();
    if union == 0 {
        0.0
    } else {
        a.intersection(b).count() as f64 / union as f64
    }
}

fn round4(x: f64) -> f64 {
    (x * 10_000.0).round() / 10_000.0
}

pub fn score_claim_support(claim: &str, source_text: &str) -> ClaimSupport {
    let c = lex_profile(claim);
    let s = lex_profile(source_text);
    let matched_terms = c.terms.intersection(&s.terms).count();
    let total_terms = c.terms.len();
    let term_score = recall_ratio(&c.terms, &s.terms);
    let claim_phrases = phrase_set(&c.seq);
    let phrase_score = if claim_phrases.is_empty() {
        term_score
    } else {
        recall_ratio(&claim_phrases, &phrase_set(&s.seq))
    };
    let numeric_score = (!c.numbers.is_empty()).then(|| recall_ratio(&c.numbers, &s.numbers));
    let score = round4(if matched_terms == 0 {
        0.0
    } else {
        match numeric_score {
            Some(ns) => 0.40 * phrase_score + 0.35 * term_score + 0.25 * ns,
            None => 0.50 * phrase_score + 0.50 * term_score,
        }
    });
    let band = if score >= HIGH_SUPPORT_FLOOR {
        "high"
    } else if score >= MEDIUM_SUPPORT_FLOOR {
        "medium"
    } else {
        "low"
    };
    ClaimSupport {
        score,
        band: band.to_string(),
        phrase_score: round4(phrase_score),
        term_score: round4(term_score),
        numeric_score: numeric_score.map(round4),
        matched_terms,
        total_terms,
    }
}

fn local_claim_support(claim: &ResearchClaim, receipt_kind: &str, root: &Path) -> Option<(ClaimSupport, usize)> {
    if receipt_kind != "local-file" {
        return None;
    }
    let window = receipt_window_text(&claim.primary_receipt, root)?;
    let window_chars = window.trim().chars().count();
    Some((score_claim_support(&claim.claim, &window), window_chars))
}

fn is_generic_scope_word(lower: &str) -> bool {
    let acronym_stem = lower.strip_suffix('s').unwrap_or(lower);
    STOPWORD_SET.contains(lower)
        || SCOPE_LEAD_WORDS.contains(&lower)
        || GENERIC_ACRONYMS.contains(&lower)
        || GENERIC_ACRONYMS.contains(&acronym_stem)
}

fn scope_entity_candidate(token: &str) -> Option<String> {
    if SCOPE_IDENT_RE.is_match(token) {
        return Some(token.to_string());
    }
    if let Some(caps) = OWNER_REPO_RE.captures(token) {
        let has_letter = |s: &str| s.chars().any(char::is_alphabetic);
        let (owner, repo) = (&caps[1], &caps[2]);
        let generic = |s: &str| STOPWORD_SET.contains(s.to_lowercase().as_str());
        return (has_letter(owner) && has_letter(repo) && !generic(owner) && !generic(repo))
            .then(|| token.to_string());
    }
    if COMPOUND_IDENT_RE.is_match(token) {
        if token.contains('_') {
            return Some(token.to_string());
        }
        let parts: Vec<String> = token.split('-').map(str::to_lowercase).collect();
        let last = parts.last().map_or("", String::as_str);
        let english_adj = last.ends_with("ed")
            || last.ends_with("ing")
            || matches!(last, "only" | "first" | "aware" | "free" | "safe" | "level" | "scale" | "wide" | "ready");
        let english = english_adj
            || parts.iter().any(|p| {
                STOPWORD_SET.contains(p.as_str()) || (p.chars().count() == 1 && p.chars().all(char::is_alphabetic))
            })
            || HYPHEN_PREFIX_WORDS.contains(&parts[0].as_str());
        return (!english).then(|| token.to_string());
    }
    if token.chars().count() < 2 || !token.chars().all(|c| c.is_alphanumeric() || matches!(c, '.' | '+' | '#')) {
        return None;
    }
    let mut chars = token.chars();
    let first_upper = chars.next().is_some_and(char::is_uppercase);
    let inner_upper = chars.any(char::is_uppercase);
    let has_alpha = token.chars().any(char::is_alphabetic);
    let has_digit = token.chars().any(|c| c.is_ascii_digit());
    let lower = token.to_lowercase();
    let version_tag = lower.strip_prefix('v').is_some_and(|d| !d.is_empty() && d.bytes().all(|b| b.is_ascii_digit()));
    if !(first_upper || inner_upper || (has_alpha && has_digit)) || version_tag || is_generic_scope_word(&lower) {
        return None;
    }
    Some(token.to_string())
}

pub fn extract_scope_entities(query: &str) -> Vec<String> {
    let tokens: Vec<&str> = query
        .split_whitespace()
        .map(|t| {
            let t = t.trim_matches(|c: char| "\"'`()[]{}<>,;:!?.*“”‘’".contains(c));
            t.strip_suffix("'s").or_else(|| t.strip_suffix("’s")).unwrap_or(t)
        })
        .filter(|t| !t.is_empty())
        .collect();
    let mut seen = HashSet::new();
    let mut out = Vec::new();
    let mut i = 0;
    while i < tokens.len() {
        let tok = tokens[i];
        let mut entity = None;
        if tok.eq_ignore_ascii_case("rfc") {
            if let Some(num) = tokens.get(i + 1).filter(|n| n.bytes().all(|b| b.is_ascii_digit())) {
                entity = Some(format!("{tok} {num}"));
                i += 1;
            }
        }
        if entity.is_none() {
            entity = if let Some(idx) = tok.find("github.com/") {
                let mut segs = tok[idx + "github.com/".len()..].split('/').filter(|s| !s.is_empty());
                match (segs.next(), segs.next()) {
                    (Some(owner), Some(repo)) => Some(format!("{owner}/{}", repo.trim_end_matches(".git"))),
                    _ => None,
                }
            } else if tok.contains("://") {
                None
            } else {
                scope_entity_candidate(tok)
            };
        }
        if let Some(e) = entity {
            if seen.insert(e.to_lowercase()) {
                out.push(e);
            }
        }
        i += 1;
    }
    out
}

fn normalize_csv(raw: &str) -> Vec<String> {
    let mut seen = HashSet::new();
    raw.split(',')
        .map(str::trim)
        .filter(|s| !s.is_empty() && seen.insert(s.to_lowercase()))
        .map(str::to_string)
        .collect()
}

fn audit_log_path(ledger_path: &Path, slug: &str) -> PathBuf {
    let parent = ledger_path.parent().unwrap_or_else(|| Path::new("."));
    if ledger_path.file_name().is_some_and(|n| n == "ledger.json") || !slug_re().is_match(slug) {
        parent.join("audit.jsonl")
    } else {
        parent.join(slug).join("audit.jsonl")
    }
}

fn append_research_audit(ledger_path: &Path, slug: &str, event: &str, id: &str, detail: Value) {
    let path = audit_log_path(ledger_path, slug);
    let line = json!({"ts": now_iso8601(), "slug": slug, "event": event, "id": id, "detail": detail});
    let appended = path
        .parent()
        .map_or(Ok(()), fs::create_dir_all)
        .and_then(|()| fs::OpenOptions::new().create(true).append(true).open(&path))
        .and_then(|mut f| writeln!(f, "{line}"));
    if let Err(e) = appended {
        eprintln!("dmb-gate gap warning: cannot append audit log {}: {e}", path.display());
    }
}

fn resolve_ledger_file(dir_arg: Option<&Path>, root_arg: Option<&Path>, slug_arg: Option<&str>) -> Result<PathBuf, String> {
    if let Some(d) = dir_arg {
        let resolved = real_path(d);
        if resolved.is_file() {
            return Ok(resolved);
        }
        let nested = resolved.join("ledger.json");
        if nested.is_file() {
            return Ok(nested);
        }
        let flat = PathBuf::from(format!("{}.json", resolved.display()));
        if flat.is_file() {
            return Ok(flat);
        }
        return Err(format!("missing ledger.json in {}", resolved.display()));
    }
    if let Some(slug) = slug_arg {
        if !slug_re().is_match(slug) {
            return Err(format!("invalid kebab-case slug: {slug:?}"));
        }
        let base = real_path(root_arg.unwrap_or_else(|| Path::new(".")))
            .join(".scratch")
            .join("research");
        let nested = base.join(slug).join("ledger.json");
        if nested.is_file() {
            return Ok(nested);
        }
        let flat = base.join(format!("{slug}.json"));
        if flat.is_file() {
            return Ok(flat);
        }
        return Err(format!("missing research ledger for slug `{slug}` under {}", base.display()));
    }
    Err("either --dir <ledger-dir> or --slug <slug> is required".to_string())
}

fn load_research_ledger(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
) -> Result<(PathBuf, PathBuf, ResearchLedger), String> {
    let ledger_path = resolve_ledger_file(dir_arg, root_arg, slug_arg)?;
    let raw = fs::read_to_string(&ledger_path)
        .map_err(|e| format!("cannot read {}: {e}", ledger_path.display()))?;
    let ledger: ResearchLedger = serde_json::from_str(&raw)
        .map_err(|e| format!("invalid ledger JSON in {}: {e}", ledger_path.display()))?;
    let safe_root = real_path(Path::new(&ledger.root));
    if !inside(&ledger_path, &safe_root) {
        return Err(format!(
            "ledger path {} escapes recorded root {}",
            ledger_path.display(),
            safe_root.display()
        ));
    }
    Ok((safe_root, ledger_path, ledger))
}

fn save_research_ledger(ledger_path: &Path, ledger: &ResearchLedger) -> Result<(), String> {
    let body = serde_json::to_string_pretty(ledger)
        .map_err(|e| format!("serialize ledger: {e}"))?;
    atomic_write_text(ledger_path, &format!("{body}\n")).map_err(|e| e.to_string())
}

pub fn init_research_ledger(
    root: &Path,
    slug: &str,
    question: &str,
    sources: &[String],
    force: bool,
) -> Result<Value, String> {
    init_research_ledger_scoped(root, slug, question, sources, &[], force)
}

pub fn init_research_ledger_scoped(
    root: &Path,
    slug: &str,
    question: &str,
    sources: &[String],
    scope_entities: &[String],
    force: bool,
) -> Result<Value, String> {
    let safe_root = real_path(root);
    if !safe_root.is_dir() {
        return Err(format!("root directory does not exist: {}", safe_root.display()));
    }
    if !slug_re().is_match(slug) {
        return Err(format!("invalid kebab-case slug: {slug:?}"));
    }
    let q = question.trim();
    if q.is_empty() {
        return Err("research question cannot be empty".to_string());
    }
    let out_dir = safe_root.join(".scratch").join("research").join(slug);
    if !inside(&out_dir, &safe_root) {
        return Err(format!("research dir escapes root: {}", out_dir.display()));
    }
    let ledger_path = out_dir.join("ledger.json");
    if ledger_path.exists() && !force {
        return Err(format!(
            "research ledger already exists at {} (pass --force to overwrite)",
            ledger_path.display()
        ));
    }
    fs::create_dir_all(&out_dir).map_err(|e| e.to_string())?;
    let scratch_gi = safe_root.join(".scratch").join(".gitignore");
    if !scratch_gi.exists() {
        let _ = atomic_write_text(&scratch_gi, "*\n");
    }

    let (files_checked, findings) = scan_repo_gaps(&safe_root);
    let has_code_files = !walk_files(&safe_root, Some(CODE_EXTS), dmb_gate_base::util::SKIP_DIRS).is_empty();
    let p0 = findings.iter().filter(|f| f.severity == "P0").count();
    let p1 = findings.iter().filter(|f| f.severity == "P1").count();
    let p2 = findings.iter().filter(|f| f.severity == "P2").count();
    let top_findings: Vec<Value> = findings
        .iter()
        .take(10)
        .map(|f| {
            json!({
                "severity": f.severity,
                "rule": f.rule,
                "file": f.file,
                "line": f.line,
                "message": f.message,
                "fix": f.fix,
            })
        })
        .collect();
    let as_of = now_iso8601()
        .split('T')
        .next()
        .unwrap_or("1970-01-01")
        .to_string();
    let counts = json!({"P0": p0, "P1": p1, "P2": p2});
    let explicit_scope = normalize_csv(&scope_entities.join(","));
    let scope_entities = if explicit_scope.is_empty() {
        extract_scope_entities(q)
    } else {
        explicit_scope
    };
    let ledger = ResearchLedger {
        schema_version: 2,
        slug: slug.to_string(),
        root: safe_root.to_string_lossy().into_owned(),
        question: q.to_string(),
        as_of,
        sources: sources
            .iter()
            .map(|s| s.trim().to_string())
            .filter(|s| !s.is_empty())
            .collect(),
        has_code_files,
        repo_gap_baseline: json!({
            "files_checked": files_checked,
            "counts": counts,
            "top_findings": top_findings,
        }),
        claims: Vec::new(),
        gaps: Vec::new(),
        scope_entities,
        questions: Vec::new(),
        contradictions: Vec::new(),
    };
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        slug,
        "init-research",
        slug,
        json!({"question": q, "scope_entities": ledger.scope_entities}),
    );
    Ok(json!({
        "ok": true,
        "slug": slug,
        "dir": out_dir.to_string_lossy(),
        "ledger_path": ledger_path.to_string_lossy(),
        "repo_gap_counts": {"P0": p0, "P1": p1, "P2": p2},
        "scope_entities": ledger.scope_entities,
    }))
}

#[derive(Clone, Copy, Debug)]
pub struct LedgerTarget<'a> {
    pub dir: Option<&'a Path>,
    pub root: Option<&'a Path>,
    pub slug: Option<&'a str>,
}

pub struct ClaimInput<'a> {
    pub id: &'a str,
    pub claim: &'a str,
    pub evidence_tier: &'a str,
    pub primary_receipt: &'a str,
    pub disconfirmation_probe: &'a str,
    pub disconfirmation_result: &'a str,
    pub caveat: &'a str,
}

fn validate_claim_inputs(input: &ClaimInput<'_>, curation: &str) -> Result<(&'static str, String), String> {
    if !EVIDENCE_TIERS.contains(&input.evidence_tier) {
        return Err(format!(
            "invalid --evidence-tier {:?} (expected one of {EVIDENCE_TIERS:?})",
            input.evidence_tier
        ));
    }
    if !DISCONFIRM_RESULTS.contains(&input.disconfirmation_result) {
        return Err(format!(
            "invalid --disconfirmation-result {:?} (expected one of {DISCONFIRM_RESULTS:?})",
            input.disconfirmation_result
        ));
    }
    if !curation.is_empty() && !CURATION_STATES.contains(&curation) {
        return Err(format!(
            "invalid --curation {curation:?} (expected one of {CURATION_STATES:?})"
        ));
    }
    let cid = input.id.trim();
    if cid.is_empty() || input.claim.trim().is_empty() {
        return Err("record-claim requires non-empty --id and --claim".to_string());
    }
    let probe = input.disconfirmation_probe.trim();
    if probe.len() < 15 || trivial_probe_re().is_match(probe) {
        return Err(format!(
            "disconfirmation_probe for {cid} is too shallow; record the exact issue/code/repro/limit probe run"
        ));
    }
    let effective_caveat = match (input.caveat.trim(), input.evidence_tier) {
        ("", "docs-only") => "docs-claimed only; not yet corroborated against source code or runtime probe".to_string(),
        ("", "preprint") => "preprint only; not yet peer-reviewed or independently replicated".to_string(),
        (other, _) => other.to_string(),
    };
    Ok(("ok", effective_caveat))
}

fn merge_previous_claim_fields(entry: &mut ResearchClaim, prev: Option<ResearchClaim>) {
    if let Some(prev) = prev {
        if entry.question_id.is_empty() {
            entry.question_id = prev.question_id;
        }
        if entry.curation_status.is_empty() {
            entry.curation_status = prev.curation_status;
        }
        if entry.tags.is_empty() {
            entry.tags = prev.tags;
        }
        if entry.counterfactual_check.is_empty() {
            entry.counterfactual_check = prev.counterfactual_check;
        }
        if entry.specific_to_reference.is_none() {
            entry.specific_to_reference = prev.specific_to_reference;
        }
    }
    if entry.curation_status.is_empty() {
        entry.curation_status = default_curation_status();
    }
}

fn duplicate_claim_warning(ledger: &ResearchLedger, entry: &ResearchClaim) -> Option<String> {
    let claim_words = word_set(&entry.claim);
    ledger
        .claims
        .iter()
        .filter(|c| c.id != entry.id)
        .map(|c| (c.id.as_str(), jaccard(&claim_words, &word_set(&c.claim))))
        .filter(|(_, j)| *j >= CLAIM_DUP_JACCARD)
        .max_by(|a, b| a.1.total_cmp(&b.1))
        .map(|(id, j)| format!("claim {} near-duplicates {id} (jaccard {:.2})", entry.id, round4(j)))
}

#[allow(clippy::too_many_arguments)]
pub fn record_research_claim(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    claim_id: &str,
    claim: &str,
    evidence_tier: &str,
    primary_receipt: &str,
    disconfirmation_probe: &str,
    disconfirmation_result: &str,
    caveat: &str,
) -> Result<Value, String> {
    record_research_claim_annotated(
        LedgerTarget { dir: dir_arg, root: root_arg, slug: slug_arg },
        &ClaimInput {
            id: claim_id,
            claim,
            evidence_tier,
            primary_receipt,
            disconfirmation_probe,
            disconfirmation_result,
            caveat,
        },
        &ClaimAnnotations::default(),
    )
}

pub fn record_research_claim_annotated(
    target: LedgerTarget<'_>,
    input: &ClaimInput<'_>,
    annotations: &ClaimAnnotations,
) -> Result<Value, String> {
    let curation = annotations.curation_status.trim();
    let (_, effective_caveat) = validate_claim_inputs(input, curation)?;
    let cid = input.id.trim();
    let (safe_root, ledger_path, mut ledger) = load_research_ledger(target.dir, target.root, target.slug)?;
    let qid = annotations.question_id.trim();
    if !qid.is_empty() && !ledger.questions.iter().any(|q| q.id == qid) {
        return Err(format!("--question-id {qid:?} does not exist in the question bank"));
    }
    let receipt_kind = verify_local_or_external_receipt(input.primary_receipt, &safe_root)
        .map_err(|e| format!("invalid primary receipt for {cid}: {e}"))?;
    if is_research_ledger_receipt(input.primary_receipt, receipt_kind, &safe_root) {
        let (path_part, _, _) = split_receipt_path_and_span(input.primary_receipt.trim());
        return Err(format!(
            "claim {cid}: receipt cannot point inside .scratch/research ({path_part})"
        ));
    }
    let previous = ledger.claims.iter().find(|c| c.id == cid).cloned();
    let mut entry = ResearchClaim {
        id: cid.to_string(),
        claim: input.claim.trim().to_string(),
        evidence_tier: input.evidence_tier.to_string(),
        primary_receipt: input.primary_receipt.trim().to_string(),
        receipt_kind: receipt_kind.to_string(),
        disconfirmation_probe: input.disconfirmation_probe.trim().to_string(),
        disconfirmation_result: input.disconfirmation_result.to_string(),
        caveat: effective_caveat,
        question_id: qid.to_string(),
        curation_status: curation.to_string(),
        tags: normalize_csv(&annotations.tags.join(",")),
        counterfactual_check: annotations.counterfactual_check.trim().to_string(),
        specific_to_reference: annotations.specific_to_reference,
        support: None,
    };
    merge_previous_claim_fields(&mut entry, previous);
    entry.support = local_claim_support(&entry, receipt_kind, &safe_root).map(|(s, _)| s);
    let duplicate_warning = duplicate_claim_warning(&ledger, &entry);
    ledger.claims.retain(|c| c.id != entry.id);
    ledger.claims.push(entry.clone());
    let total = ledger.claims.len();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "record-claim",
        cid,
        json!({"tier": entry.evidence_tier, "result": entry.disconfirmation_result, "support": entry.support.as_ref().map(|s| s.score)}),
    );
    Ok(json!({
        "ok": true,
        "recorded_claim": entry,
        "support": entry.support,
        "duplicate_warning": duplicate_warning,
        "total_claims": total,
    }))
}

#[allow(clippy::too_many_arguments)]
pub fn record_research_gap(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    gap_id: &str,
    capability: &str,
    source_ref: &str,
    repo_state: &str,
    repo_evidence: &str,
    priority: &str,
    leverage: &str,
) -> Result<Value, String> {
    if !REPO_STATES.contains(&repo_state) {
        return Err(format!(
            "invalid --repo-state {repo_state:?} (expected one of {REPO_STATES:?})"
        ));
    }
    if !PRIORITIES.contains(&priority) {
        return Err(format!(
            "invalid --priority {priority:?} (expected one of {PRIORITIES:?})"
        ));
    }
    let gid = gap_id.trim();
    if gid.is_empty() || capability.trim().is_empty() {
        return Err("record-gap requires non-empty --id and --capability".to_string());
    }
    let (safe_root, ledger_path, mut ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    verify_local_or_external_receipt(source_ref, &safe_root)
        .map_err(|e| format!("invalid source_ref for {gid}: {e}"))?;
    verify_local_or_external_receipt(repo_evidence, &safe_root)
        .map_err(|e| format!("invalid repo_evidence for {gid}: {e}"))?;
    let entry = ResearchGap {
        id: gid.to_string(),
        capability: capability.trim().to_string(),
        source_ref: source_ref.trim().to_string(),
        repo_state: repo_state.to_string(),
        repo_evidence: repo_evidence.trim().to_string(),
        priority: priority.to_string(),
        leverage: leverage.trim().to_string(),
    };
    ledger.gaps.retain(|g| g.id != entry.id);
    ledger.gaps.push(entry.clone());
    let total = ledger.gaps.len();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "record-gap",
        gid,
        json!({"priority": entry.priority, "repo_state": entry.repo_state}),
    );
    Ok(json!({
        "ok": true,
        "recorded_gap": entry,
        "total_gaps": total,
    }))
}

fn next_auto_id<'a>(prefix: char, existing: impl Iterator<Item = &'a str>) -> String {
    let max = existing
        .filter_map(|id| id.strip_prefix(prefix)?.parse::<usize>().ok())
        .max()
        .unwrap_or(0);
    format!("{prefix}{}", max + 1)
}

pub fn add_research_question(
    target: LedgerTarget<'_>,
    question_id: &str,
    question: &str,
    priority: &str,
    discovered_by: &str,
    force: bool,
) -> Result<Value, String> {
    let text = question.trim();
    if text.is_empty() {
        return Err("add-question requires a non-empty --question".to_string());
    }
    let priority = if priority.trim().is_empty() { "medium" } else { priority.trim() };
    if !QUESTION_PRIORITIES.contains(&priority) {
        return Err(format!(
            "invalid --priority {priority:?} (expected one of {QUESTION_PRIORITIES:?})"
        ));
    }
    let (_, ledger_path, mut ledger) = load_research_ledger(target.dir, target.root, target.slug)?;
    let qid = if question_id.trim().is_empty() {
        next_auto_id('Q', ledger.questions.iter().map(|q| q.id.as_str()))
    } else {
        question_id.trim().to_string()
    };
    if ledger.questions.iter().any(|q| q.id == qid) {
        return Err(format!("question {qid} already exists; use update-question"));
    }
    let words = word_set(text);
    let near = ledger
        .questions
        .iter()
        .filter(|q| q.status != "discarded")
        .map(|q| (q, jaccard(&words, &word_set(&q.question))))
        .filter(|(_, j)| *j >= QUESTION_DUP_JACCARD)
        .max_by(|a, b| a.1.total_cmp(&b.1))
        .map(|(dup, j)| {
            format!(
                "question near-duplicates {} (jaccard {:.2} >= {QUESTION_DUP_JACCARD}): {:?}",
                dup.id,
                round4(j),
                dup.question
            )
        });
    if let (Some(msg), false) = (&near, force) {
        return Err(format!("{msg}; pass --force to add anyway"));
    }
    let now = now_iso8601();
    let entry = ResearchQuestion {
        id: qid.clone(),
        question: text.to_string(),
        status: "pending".to_string(),
        priority: priority.to_string(),
        discovered_by: if discovered_by.trim().is_empty() {
            "manual".to_string()
        } else {
            discovered_by.trim().to_string()
        },
        last_error: String::new(),
        created_at: now.clone(),
        updated_at: now,
    };
    ledger.questions.push(entry.clone());
    let total = ledger.questions.len();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "add-question",
        &qid,
        json!({"priority": entry.priority, "forced": force && near.is_some()}),
    );
    Ok(json!({"ok": true, "recorded_question": entry, "total_questions": total}))
}

pub fn update_research_question(
    target: LedgerTarget<'_>,
    question_id: &str,
    status: &str,
    priority: &str,
    error: Option<&str>,
) -> Result<Value, String> {
    let (status, priority) = (status.trim(), priority.trim());
    if !status.is_empty() && !QUESTION_STATES.contains(&status) {
        return Err(format!("invalid --status {status:?} (expected one of {QUESTION_STATES:?})"));
    }
    if !priority.is_empty() && !QUESTION_PRIORITIES.contains(&priority) {
        return Err(format!(
            "invalid --priority {priority:?} (expected one of {QUESTION_PRIORITIES:?})"
        ));
    }
    if status.is_empty() && priority.is_empty() && error.is_none() {
        return Err("update-question requires --status, --priority, or --error".to_string());
    }
    let qid = question_id.trim();
    let (_, ledger_path, mut ledger) = load_research_ledger(target.dir, target.root, target.slug)?;
    let entry = ledger
        .questions
        .iter_mut()
        .find(|q| q.id == qid)
        .ok_or_else(|| format!("unknown question id {qid:?}"))?;
    if !status.is_empty() {
        entry.status = status.to_string();
    }
    if !priority.is_empty() {
        entry.priority = priority.to_string();
    }
    if let Some(err) = error {
        entry.last_error = err.trim().to_string();
    }
    entry.updated_at = now_iso8601();
    let updated = entry.clone();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "update-question",
        qid,
        json!({"status": updated.status, "priority": updated.priority, "error": updated.last_error}),
    );
    Ok(json!({"ok": true, "updated_question": updated}))
}

pub fn curate_research_claim(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    claim_id: &str,
    status: &str,
    tags: Option<&[String]>,
) -> Result<Value, String> {
    let status = status.trim();
    if !status.is_empty() && !CURATION_STATES.contains(&status) {
        return Err(format!("invalid --status {status:?} (expected one of {CURATION_STATES:?})"));
    }
    if status.is_empty() && tags.is_none() {
        return Err("curate-claim requires --status or --tags".to_string());
    }
    let cid = claim_id.trim();
    let (_, ledger_path, mut ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    let entry = ledger
        .claims
        .iter_mut()
        .find(|c| c.id == cid)
        .ok_or_else(|| format!("unknown claim id {cid:?}"))?;
    if !status.is_empty() {
        entry.curation_status = status.to_string();
    }
    if let Some(t) = tags {
        entry.tags = normalize_csv(&t.join(","));
    }
    let updated = entry.clone();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "curate-claim",
        cid,
        json!({"curation_status": updated.curation_status, "tags": updated.tags}),
    );
    Ok(json!({"ok": true, "curated_claim": updated}))
}

pub struct ContradictionInput<'a> {
    pub id: &'a str,
    pub claim_a: &'a str,
    pub claim_b: &'a str,
    pub summary: &'a str,
    pub status: &'a str,
    pub resolution: &'a str,
    pub resolution_question: &'a str,
}

pub fn record_research_contradiction(
    target: LedgerTarget<'_>,
    input: &ContradictionInput<'_>,
) -> Result<Value, String> {
    let status = if input.status.trim().is_empty() { "open" } else { input.status.trim() };
    if !CONTRADICTION_STATES.contains(&status) {
        return Err(format!(
            "invalid --status {status:?} (expected one of {CONTRADICTION_STATES:?})"
        ));
    }
    let (a, b) = (input.claim_a.trim(), input.claim_b.trim());
    if a.is_empty() || b.is_empty() || input.summary.trim().is_empty() {
        return Err("record-contradiction requires non-empty --claim-a, --claim-b, and --summary".to_string());
    }
    if a == b {
        return Err(format!("--claim-a and --claim-b must differ (both {a:?})"));
    }
    if status == "resolved" && input.resolution.trim().is_empty() {
        return Err("resolved contradiction requires a non-empty --resolution".to_string());
    }
    let (_, ledger_path, mut ledger) = load_research_ledger(target.dir, target.root, target.slug)?;
    for cid in [a, b] {
        if !ledger.claims.iter().any(|c| c.id == cid) {
            return Err(format!("unknown claim id {cid:?} in contradiction"));
        }
    }
    let rq = input.resolution_question.trim();
    if !rq.is_empty() && !ledger.questions.iter().any(|q| q.id == rq) {
        return Err(format!("--resolution-question {rq:?} does not exist in the question bank"));
    }
    let xid = if input.id.trim().is_empty() {
        next_auto_id('X', ledger.contradictions.iter().map(|x| x.id.as_str()))
    } else {
        input.id.trim().to_string()
    };
    let now = now_iso8601();
    let created_at = ledger
        .contradictions
        .iter()
        .find(|x| x.id == xid)
        .map_or_else(|| now.clone(), |x| x.created_at.clone());
    let entry = ResearchContradiction {
        id: xid.clone(),
        claim_a: a.to_string(),
        claim_b: b.to_string(),
        summary: input.summary.trim().to_string(),
        status: status.to_string(),
        resolution: input.resolution.trim().to_string(),
        resolution_question: rq.to_string(),
        created_at,
        updated_at: now,
    };
    ledger.contradictions.retain(|x| x.id != xid);
    ledger.contradictions.push(entry.clone());
    let total = ledger.contradictions.len();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "record-contradiction",
        &xid,
        json!({"claim_a": a, "claim_b": b, "status": status}),
    );
    Ok(json!({"ok": true, "recorded_contradiction": entry, "total_contradictions": total}))
}

fn escape_md_cell(s: &str) -> String {
    s.replace('|', "\\|").replace(['\r', '\n'], " ")
}

fn ledger_scope_entities(ledger: &ResearchLedger) -> Vec<String> {
    if ledger.scope_entities.is_empty() {
        extract_scope_entities(&ledger.question)
    } else {
        ledger.scope_entities.clone()
    }
}

fn uncovered_scope_entities(ledger: &ResearchLedger, scope: &[String]) -> Vec<String> {
    if scope.is_empty() {
        return Vec::new();
    }
    let mut text = String::new();
    for c in ledger.claims.iter().filter(|c| c.is_active()) {
        for part in [&c.claim, &c.primary_receipt, &c.caveat, &c.counterfactual_check] {
            text.push_str(part);
            text.push('\n');
        }
        text.push_str(&c.tags.join(" "));
        text.push('\n');
    }
    for g in &ledger.gaps {
        for part in [&g.capability, &g.source_ref, &g.repo_evidence, &g.leverage] {
            text.push_str(part);
            text.push('\n');
        }
    }
    let lower = text.to_lowercase();
    let tokens = coverage_tokens(&text);
    scope
        .iter()
        .filter(|e| {
            let el = e.to_lowercase();
            let covered = if el.chars().all(char::is_alphanumeric) {
                tokens.contains(&el)
            } else {
                lower.contains(&el)
            };
            !covered
        })
        .cloned()
        .collect()
}

fn normalize_reference(raw: &str) -> String {
    let t = raw
        .trim()
        .trim_matches(|c| matches!(c, '<' | '>' | '`' | '"' | '\''))
        .trim()
        .trim_end_matches(['.', ',', ';', '/']);
    let lower = t.to_lowercase();
    let bare = lower
        .strip_prefix("https://")
        .or_else(|| lower.strip_prefix("http://"))
        .unwrap_or(&lower);
    let bare = bare.strip_prefix("www.").unwrap_or(bare);
    if let Some(doi) = bare.strip_prefix("doi.org/").or_else(|| bare.strip_prefix("dx.doi.org/")) {
        return format!("doi:{doi}");
    }
    if let Some(id) = bare.strip_prefix("arxiv.org/abs/") {
        return format!("arxiv:{id}");
    }
    bare.to_string()
}

fn canonical_references(ledger: &ResearchLedger) -> Vec<String> {
    let claim_refs = ledger
        .claims
        .iter()
        .filter(|c| c.is_active())
        .map(|c| c.primary_receipt.as_str());
    let gap_refs = ledger
        .gaps
        .iter()
        .flat_map(|g| [g.source_ref.as_str(), g.repo_evidence.as_str()])
        .filter(|r| !r.starts_with("scan:") && !r.starts_with("missing:"));
    let mut seen = HashSet::new();
    claim_refs
        .chain(gap_refs)
        .map(str::trim)
        .filter(|r| !r.is_empty() && seen.insert(normalize_reference(r)))
        .map(str::to_string)
        .collect()
}

fn reference_display(r: &str) -> String {
    if r.starts_with("https://") || r.starts_with("http://") {
        format!("<{r}>")
    } else if r.contains('`') {
        format!("`` {r} ``")
    } else {
        format!("`{r}`")
    }
}

fn references_block(refs: &[String]) -> Vec<String> {
    let mut lines = vec!["## References".to_string(), String::new()];
    if refs.is_empty() {
        lines.push("_No canonical references recorded._".to_string());
    }
    for (i, r) in refs.iter().enumerate() {
        lines.push(format!("- [{}] {}", i + 1, reference_display(r)));
    }
    lines
}

fn priority_rank(p: &str) -> u8 {
    match p {
        "P0" => 0,
        "P1" => 1,
        _ => 2,
    }
}

fn render_questions_section(questions: &[ResearchQuestion], lines: &mut Vec<String>) {
    if questions.is_empty() {
        return;
    }
    let resolved = questions.iter().filter(|q| q.status == "resolved").count();
    let high_open = questions.iter().filter(|q| q.priority == "high" && q.is_open()).count();
    lines.extend([
        "## Question Bank & Coverage".to_string(),
        String::new(),
        format!("Resolved `{resolved}/{}`; open high-priority: `{high_open}`.", questions.len()),
        String::new(),
        "| ID | Priority | Status | Question |".to_string(),
        "| :--- | :--- | :--- | :--- |".to_string(),
    ]);
    for q in questions {
        lines.push(format!(
            "| `{}` | `{}` | `{}` | {} |",
            escape_md_cell(&q.id),
            escape_md_cell(&q.priority),
            escape_md_cell(&q.status),
            escape_md_cell(&q.question)
        ));
    }
    lines.push(String::new());
}

fn render_claims_section(
    claims: &[ResearchClaim],
    ref_index: &BTreeMap<String, usize>,
    lines: &mut Vec<String>,
) -> Vec<ResearchClaim> {
    lines.extend(["## Verified Claims & Disconfirmation Receipts".to_string(), String::new()]);
    let (active, inactive): (Vec<&ResearchClaim>, Vec<&ResearchClaim>) =
        claims.iter().partition(|c| c.is_active());
    if active.is_empty() {
        lines.push("- _No active claims._".to_string());
    }
    for c in active {
        let cite = ref_index
            .get(&normalize_reference(&c.primary_receipt))
            .map(|n| format!(" [{n}]"))
            .unwrap_or_default();
        let support = c
            .support
            .as_ref()
            .map(|s| format!(" / support {} {:.2}", s.band, s.score))
            .unwrap_or_default();
        let cav = (!c.caveat.is_empty()).then(|| format!(" (Bound: {})", c.caveat)).unwrap_or_default();
        let cf = (!c.counterfactual_check.is_empty())
            .then(|| format!("; Counterfactual: {}", c.counterfactual_check))
            .unwrap_or_default();
        lines.push(format!(
            "- **{}** [{} / {} / {}{}]: {}{} — Source: `{}`; Disconfirmation probe: {}{}{}",
            c.id,
            c.evidence_tier,
            c.disconfirmation_result,
            c.curation_status,
            support,
            c.claim,
            cite,
            c.primary_receipt,
            c.disconfirmation_probe,
            cf,
            cav
        ));
    }
    inactive.into_iter().cloned().collect()
}

fn render_contradictions_and_inactive(
    contradictions: &[ResearchContradiction],
    inactive: &[ResearchClaim],
    lines: &mut Vec<String>,
) {
    if !contradictions.is_empty() {
        lines.extend([
            String::new(),
            "## Contradictions".to_string(),
            String::new(),
            "| ID | Status | Claims | Summary | Resolution |".to_string(),
            "| :--- | :--- | :--- | :--- | :--- |".to_string(),
        ]);
        for x in contradictions {
            lines.push(format!(
                "| `{}` | `{}` | `{}` vs `{}` | {} | {} |",
                escape_md_cell(&x.id),
                escape_md_cell(&x.status),
                escape_md_cell(&x.claim_a),
                escape_md_cell(&x.claim_b),
                escape_md_cell(&x.summary),
                escape_md_cell(&x.resolution)
            ));
        }
    }
    if !inactive.is_empty() {
        lines.extend([String::new(), "## Refuted / Discarded Evidence".to_string(), String::new()]);
        for c in inactive {
            lines.push(format!(
                "- **{}** [{} / {} / {}]: {} — Source: `{}`; Disconfirmation probe: {}",
                c.id,
                c.evidence_tier,
                c.disconfirmation_result,
                c.curation_status,
                c.claim,
                c.primary_receipt,
                c.disconfirmation_probe
            ));
        }
    }
}

fn render_gaps_section(gaps: &[ResearchGap], ref_index: &BTreeMap<String, usize>, lines: &mut Vec<String>) {
    lines.extend([
        String::new(),
        "## SOTA vs Target-Repo Differential Gap Matrix".to_string(),
        String::new(),
        "| ID | Priority | Capability / Invariant | Upstream Source | Repo State | Repo Evidence | Actionable Leverage |".to_string(),
        "| :--- | :--- | :--- | :--- | :--- | :--- | :--- |".to_string(),
    ]);
    let mut sorted: Vec<&ResearchGap> = gaps.iter().collect();
    sorted.sort_by_key(|g| priority_rank(&g.priority));
    for g in sorted {
        let src_cite = ref_index
            .get(&normalize_reference(&g.source_ref))
            .map(|n| format!(" [{n}]"))
            .unwrap_or_default();
        let repo_cite = ref_index
            .get(&normalize_reference(&g.repo_evidence))
            .map(|n| format!(" [{n}]"))
            .unwrap_or_default();
        lines.push(format!(
            "| `{}` | `{}` | {} | `{}`{} | `{}` | `{}`{} | {} |",
            escape_md_cell(&g.id),
            escape_md_cell(&g.priority),
            escape_md_cell(&g.capability),
            escape_md_cell(&g.source_ref),
            src_cite,
            escape_md_cell(&g.repo_state),
            escape_md_cell(&g.repo_evidence),
            repo_cite,
            escape_md_cell(&g.leverage),
        ));
    }
}

pub fn render_research_markdown(ledger: &ResearchLedger) -> String {
    let refs = canonical_references(ledger);
    let ref_index: BTreeMap<String, usize> = refs
        .iter()
        .enumerate()
        .map(|(i, r)| (normalize_reference(r), i + 1))
        .collect();
    let mut lines = vec![
        format!("# Research & Gap Brief: {}", ledger.question),
        String::new(),
        format!("As-of: `{}` | Slug: `{}`", ledger.as_of, ledger.slug),
        String::new(),
    ];
    render_questions_section(&ledger.questions, &mut lines);
    let uncovered = uncovered_scope_entities(ledger, &ledger_scope_entities(ledger));
    if !uncovered.is_empty() {
        let list: Vec<String> = uncovered.iter().map(|e| format!("`{e}`")).collect();
        lines.push(format!("> **Uncovered scope entities:** {}", list.join(", ")));
        lines.push(String::new());
    }
    let inactive = render_claims_section(&ledger.claims, &ref_index, &mut lines);
    render_contradictions_and_inactive(&ledger.contradictions, &inactive, &mut lines);
    render_gaps_section(&ledger.gaps, &ref_index, &mut lines);
    lines.push(String::new());
    lines.extend(references_block(&refs));
    let files_checked = ledger.repo_gap_baseline.get("files_checked").and_then(Value::as_u64).unwrap_or(0);
    let counts = ledger.repo_gap_baseline.get("counts");
    let p0 = counts.and_then(|c| c.get("P0")).and_then(Value::as_u64).unwrap_or(0);
    let p1 = counts.and_then(|c| c.get("P1")).and_then(Value::as_u64).unwrap_or(0);
    let p2 = counts.and_then(|c| c.get("P2")).and_then(Value::as_u64).unwrap_or(0);
    lines.extend([
        String::new(),
        "## Deterministic Repo Gap Baseline".to_string(),
        String::new(),
        format!("- Scanned `{files_checked}` files: `P0={p0}`, `P1={p1}`, `P2={p2}`."),
        String::new(),
    ]);
    lines.join("\n")
}

struct ClaimChecks<'a> {
    strict: bool,
    min_support: Option<f64>,
    violations: &'a mut Vec<String>,
    warnings: &'a mut Vec<String>,
}

fn check_active_claim_support(
    c: &ResearchClaim,
    receipt_kind: Option<&str>,
    safe_root: &Path,
    checks: &mut ClaimChecks<'_>,
) -> Option<ClaimSupport> {
    let kind = receipt_kind?;
    if is_research_ledger_receipt(&c.primary_receipt, kind, safe_root) {
        let (path_part, _, _) = split_receipt_path_and_span(c.primary_receipt.trim());
        checks.violations.push(format!(
            "claim {}: receipt cannot self-cite inside .scratch/research ({path_part})",
            c.id
        ));
    }
    let survived = c.disconfirmation_result == "survived";
    let (support, window_chars) = local_claim_support(c, kind, safe_root)?;
    let detail = format!(
        "{:.4} (matched {}/{} terms) against `{}`",
        support.score, support.matched_terms, support.total_terms, c.primary_receipt
    );
    let gateable = window_chars >= SUPPORT_MIN_WINDOW_CHARS || support.matched_terms == 0;
    if checks.strict && survived && gateable && support.score < SURVIVED_SUPPORT_FLOOR {
        checks.violations.push(format!(
            "claim {}: survived local claim has lexical support {detail} below the {SURVIVED_SUPPORT_FLOOR} floor; cite the exact span or qualify the claim",
            c.id
        ));
    } else if support.score < SURVIVED_SUPPORT_FLOOR {
        let reason = (!gateable)
            .then(|| format!(" (receipt window {window_chars} chars < {SUPPORT_MIN_WINDOW_CHARS}; too short to gate)"))
            .unwrap_or_default();
        checks.warnings.push(format!("claim {}: weak lexical support {detail}{reason}", c.id));
    } else if support.score < MEDIUM_SUPPORT_FLOOR {
        checks.warnings.push(format!("claim {}: low-medium lexical support {detail}", c.id));
    }
    if let Some(min) = checks.min_support.filter(|m| support.score < *m) {
        checks.violations.push(format!(
            "claim {}: lexical support {detail} below --min-support {min}",
            c.id
        ));
    }
    Some(support)
}

fn validate_single_claim(
    c: &ResearchClaim,
    questions: &[ResearchQuestion],
    safe_root: &Path,
    checks: &mut ClaimChecks<'_>,
) -> (bool, bool, Option<ClaimSupport>) {
    let tier = c.evidence_tier.as_str();
    if !EVIDENCE_TIERS.contains(&tier) {
        checks.violations.push(format!("claim {}: invalid evidence_tier {:?}", c.id, tier));
    }
    let non_docs = matches!(tier, "code-verified" | "peer-reviewed" | "spec-rfc" | "measured");
    let receipt_kind = match verify_local_or_external_receipt(&c.primary_receipt, safe_root) {
        Ok(kind) => Some(kind),
        Err(msg) => {
            checks.violations.push(format!("claim {}: {msg}", c.id));
            None
        }
    };
    let probe = c.disconfirmation_probe.trim();
    if probe.len() < 15 || trivial_probe_re().is_match(probe) {
        checks.violations.push(format!("claim {}: missing substantive disconfirmation_probe", c.id));
    }
    let adversarial = adversarial_signal_re().is_match(probe)
        || matches!(c.disconfirmation_result.as_str(), "qualified" | "refuted");
    if !DISCONFIRM_RESULTS.contains(&c.disconfirmation_result.as_str()) {
        checks.violations.push(format!("claim {}: invalid disconfirmation_result {:?}", c.id, c.disconfirmation_result));
    }
    if c.disconfirmation_result == "qualified" && c.caveat.trim().is_empty() {
        checks.violations.push(format!("claim {}: qualified claim requires a non-empty caveat", c.id));
    }
    if matches!(tier, "preprint" | "docs-only" | "unverified") && universal_claim_re().is_match(&c.claim) {
        checks.violations.push(format!("claim {}: universal guarantee language is forbidden on `{tier}` evidence", c.id));
    }
    if !CURATION_STATES.contains(&c.curation_status.as_str()) {
        checks.violations.push(format!("claim {}: invalid curation_status {:?}", c.id, c.curation_status));
    }
    if !c.is_active() {
        return (false, false, None);
    }
    let support = check_active_claim_support(c, receipt_kind, safe_root, checks);
    if checks.strict && c.disconfirmation_result == "survived" && c.specific_to_reference == Some(false) {
        checks.violations.push(format!(
            "claim {}: counterfactual check marks this survived claim as not specific to its reference; qualify it or cite a source-specific receipt",
            c.id
        ));
    }
    let lower = format!("{} {}", c.claim, c.caveat).to_lowercase();
    if let Some(phrase) = META_FILLER_PHRASES.iter().find(|p| lower.contains(**p)) {
        checks.warnings.push(format!(
            "claim {}: meta-filler phrase {phrase:?}; state the finding about the source itself",
            c.id
        ));
    }
    if !c.question_id.is_empty() && !questions.iter().any(|q| q.id == c.question_id) {
        checks.warnings.push(format!("claim {}: question_id {:?} is not in the question bank", c.id, c.question_id));
    }
    (adversarial, non_docs, support)
}

fn is_research_ledger_receipt(receipt: &str, receipt_kind: &str, safe_root: &Path) -> bool {
    if receipt_kind != "local-file" {
        return false;
    }
    let (path_part, _, _) = split_receipt_path_and_span(receipt.trim());
    let research_dir = real_path(&safe_root.join(".scratch").join("research"));
    inside(&real_path(&safe_root.join(path_part)), &research_dir)
}

fn validate_research_claims(
    ledger: &ResearchLedger,
    safe_root: &Path,
    mut checks: ClaimChecks<'_>,
) -> BTreeMap<String, ClaimSupport> {
    let mut supports = BTreeMap::new();
    if ledger.claims.is_empty() {
        checks.violations.push("zero claims recorded; record at least one primary-sourced claim".to_string());
        return supports;
    }
    let mut has_active_claim = false;
    let mut has_adversarial_probe = false;
    let mut has_non_docs_claim = false;
    for c in &ledger.claims {
        if c.is_active() {
            has_active_claim = true;
        }
        let (adv, non_docs, sup) = validate_single_claim(c, &ledger.questions, safe_root, &mut checks);
        has_adversarial_probe |= adv;
        has_non_docs_claim |= non_docs;
        if let Some(s) = sup {
            supports.insert(c.id.clone(), s);
        }
    }
    if checks.strict && !has_active_claim {
        checks.violations.push(
            "zero active claims recorded; at least one non-discarded, non-refuted claim is required".to_string(),
        );
    }
    if !has_adversarial_probe {
        checks.violations.push(
            "no adversarial disconfirmation signal found across probes (check issues, source code, changelogs, CVEs, retractions, replication, or runtime repro)".to_string(),
        );
    }
    if checks.strict && !has_non_docs_claim {
        checks.violations.push(
            "strict mode requires at least one claim corroborated at `code-verified`, `peer-reviewed`, `spec-rfc`, or `measured` tier (never 100% docs-only/preprint)".to_string(),
        );
    }
    supports
}

fn validate_research_gaps(
    ledger: &ResearchLedger,
    safe_root: &Path,
    require_gap_matrix: bool,
    violations: &mut Vec<String>,
) {
    if (require_gap_matrix || ledger.has_code_files) && ledger.gaps.is_empty() {
        violations.push(
            "missing Differential Gap Matrix entries (`record-gap`); map external SOTA/spec against target repo state".to_string(),
        );
    }
    for g in &ledger.gaps {
        if !REPO_STATES.contains(&g.repo_state.as_str()) {
            violations.push(format!("gap {}: invalid repo_state {:?}", g.id, g.repo_state));
        }
        if !PRIORITIES.contains(&g.priority.as_str()) {
            violations.push(format!("gap {}: invalid priority {:?}", g.id, g.priority));
        }
        if let Err(msg) = verify_local_or_external_receipt(&g.source_ref, safe_root) {
            violations.push(format!("gap {}: source_ref {msg}", g.id));
        }
        if let Err(msg) = verify_local_or_external_receipt(&g.repo_evidence, safe_root) {
            violations.push(format!("gap {}: repo_evidence {msg}", g.id));
        }
        if g.leverage.trim().is_empty() {
            violations.push(format!("gap {}: missing actionable leverage description", g.id));
        }
    }
}

fn validate_research_questions(ledger: &ResearchLedger, strict: bool, violations: &mut Vec<String>) {
    for q in &ledger.questions {
        if !QUESTION_STATES.contains(&q.status.as_str()) {
            violations.push(format!("question {}: invalid status {:?}", q.id, q.status));
        }
        if !QUESTION_PRIORITIES.contains(&q.priority.as_str()) {
            violations.push(format!("question {}: invalid priority {:?}", q.id, q.priority));
        }
    }
    if !strict || ledger.questions.is_empty() {
        return;
    }
    let high_open: Vec<&str> = ledger
        .questions
        .iter()
        .filter(|q| q.priority == "high" && q.is_open())
        .map(|q| q.id.as_str())
        .collect();
    if !high_open.is_empty() {
        violations.push(format!(
            "question coverage floor: high-priority question(s) still open: {}",
            high_open.join(", ")
        ));
    }
    if !ledger.questions.iter().any(|q| q.status == "resolved") {
        violations.push("question coverage floor: zero resolved questions in the question bank".to_string());
    }
}

fn validate_research_contradictions(ledger: &ResearchLedger, strict: bool, violations: &mut Vec<String>) {
    for x in &ledger.contradictions {
        if !CONTRADICTION_STATES.contains(&x.status.as_str()) {
            violations.push(format!("contradiction {}: invalid status {:?}", x.id, x.status));
        }
        for cid in [&x.claim_a, &x.claim_b] {
            if !ledger.claims.iter().any(|c| &c.id == cid) {
                violations.push(format!("contradiction {}: references unknown claim {cid:?}", x.id));
            }
        }
        if x.status == "resolved" && x.resolution.trim().is_empty() {
            violations.push(format!("contradiction {}: resolved without a resolution", x.id));
        }
        if strict && x.status == "open" {
            violations.push(format!(
                "contradiction {} between {} and {} is still open: {}",
                x.id, x.claim_a, x.claim_b, x.summary
            ));
        }
    }
}

struct LedgerAssessment {
    violations: Vec<String>,
    warnings: Vec<String>,
    supports: BTreeMap<String, ClaimSupport>,
    scope_entities: Vec<String>,
    uncovered: Vec<String>,
}

fn assess_research_ledger(
    ledger: &ResearchLedger,
    safe_root: &Path,
    strict: bool,
    require_gap_matrix: bool,
    min_support: Option<f64>,
) -> LedgerAssessment {
    let mut violations = Vec::new();
    let mut warnings = Vec::new();
    let supports = validate_research_claims(
        ledger,
        safe_root,
        ClaimChecks { strict, min_support, violations: &mut violations, warnings: &mut warnings },
    );
    validate_research_gaps(ledger, safe_root, require_gap_matrix, &mut violations);
    validate_research_questions(ledger, strict, &mut violations);
    validate_research_contradictions(ledger, strict, &mut violations);
    let scope_entities = ledger_scope_entities(ledger);
    let uncovered = uncovered_scope_entities(ledger, &scope_entities);
    if !uncovered.is_empty() {
        warnings.push(format!(
            "uncovered scope entities (no active claim or gap mentions them): {}",
            uncovered.join(", ")
        ));
    }
    LedgerAssessment { violations, warnings, supports, scope_entities, uncovered }
}

pub fn verify_research_ledger(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    strict: bool,
    require_gap_matrix: bool,
    render_out: Option<&Path>,
) -> Result<Value, String> {
    verify_research_ledger_with_support(dir_arg, root_arg, slug_arg, strict, require_gap_matrix, render_out, None)
}

pub fn verify_research_ledger_with_support(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    strict: bool,
    require_gap_matrix: bool,
    render_out: Option<&Path>,
    min_support: Option<f64>,
) -> Result<Value, String> {
    let (safe_root, ledger_path, mut ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    let assessment = assess_research_ledger(&ledger, &safe_root, strict, require_gap_matrix, min_support);
    for c in &mut ledger.claims {
        if let Some(s) = assessment.supports.get(&c.id) {
            c.support = Some(s.clone());
        }
    }
    let violations = assessment.violations;

    let mut rendered_path: Option<String> = None;
    let mut rendered_markdown: Option<String> = None;
    if let Some(out_p) = render_out {
        if violations.is_empty() {
            let resolved_out = if out_p.is_absolute() {
                real_path(out_p)
            } else if out_p.as_os_str().is_empty() {
                ledger_path
                    .parent()
                    .unwrap_or(&safe_root)
                    .join("report.md")
            } else {
                real_path(&safe_root.join(out_p))
            };
            if !inside(&resolved_out, &safe_root) {
                return Err(format!(
                    "render output path {} escapes root {}",
                    resolved_out.display(),
                    safe_root.display()
                ));
            }
            if let Some(parent) = resolved_out.parent() {
                fs::create_dir_all(parent).map_err(|e| e.to_string())?;
            }
            let md = render_research_markdown(&ledger);
            atomic_write_text(&resolved_out, &md).map_err(|e| e.to_string())?;
            rendered_path = Some(resolved_out.to_string_lossy().into_owned());
            rendered_markdown = Some(md);
        }
    }

    let ok = violations.is_empty();
    let status = if ok { "PASS" } else { "NEEDS_WORK" };
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "verify-research",
        &ledger.slug,
        json!({"status": status, "strict": strict, "violations": violations.len(), "warnings": assessment.warnings.len()}),
    );
    Ok(json!({
        "ok": ok,
        "status": status,
        "claims_count": ledger.claims.len(),
        "gaps_count": ledger.gaps.len(),
        "violations": violations,
        "warnings": assessment.warnings,
        "claim_support": assessment.supports,
        "scope_entities": assessment.scope_entities,
        "uncovered_scope_entities": assessment.uncovered,
        "rendered_path": rendered_path,
        "markdown": rendered_markdown,
    }))
}

fn fence_marker(line: &str) -> Option<(char, usize)> {
    let t = line.trim_start();
    let ch = t.chars().next().filter(|c| matches!(c, '`' | '~'))?;
    let n = t.chars().take_while(|&c| c == ch).count();
    (n >= 3).then_some((ch, n))
}

fn heading_level(line: &str) -> Option<usize> {
    let t = line.trim_start();
    let n = t.bytes().take_while(|&b| b == b'#').count();
    ((1..=6).contains(&n) && t[n..].chars().next().is_none_or(char::is_whitespace)).then_some(n)
}

fn find_code_span_end(chars: &[char], start: usize) -> (usize, Option<usize>) {
    let run = chars[start..].iter().take_while(|&&c| c == '`').count();
    let mut j = start + run;
    while j < chars.len() {
        if chars[j] == '`' {
            let r = chars[j..].iter().take_while(|&&c| c == '`').count();
            if r == run {
                return (run, Some(j + r));
            }
            j += r;
        } else {
            j += 1;
        }
    }
    (run, None)
}

fn strip_inline_code(line: &str) -> String {
    let chars: Vec<char> = line.chars().collect();
    let mut out = String::with_capacity(line.len());
    let mut i = 0;
    while i < chars.len() {
        if chars[i] != '`' {
            out.push(chars[i]);
            i += 1;
            continue;
        }
        let (run, close) = find_code_span_end(&chars, i);
        match close {
            Some(end) => {
                out.push(' ');
                i = end;
            }
            None => {
                out.extend(&chars[i..i + run]);
                i += run;
            }
        }
    }
    out
}

fn first_code_span(text: &str) -> Option<String> {
    let start = text.find('`')?;
    let run = text[start..].bytes().take_while(|&b| b == b'`').count();
    let fence = &text[start..start + run];
    let body_start = start + run;
    let end = text[body_start..].find(fence)? + body_start;
    Some(text[body_start..end].trim().to_string())
}

static REFERENCES_HEADING_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"(?i)^#{1,4}\s*(?:references|sources|bibliography|works\s+cited)\s*$").expect("valid regex")
});
static INLINE_CITATION_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"\[(\d+(?:\s*,\s*\d+)*)\]").expect("valid regex"));
static REFERENCE_ENTRY_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"^\s*(?:[-*+]\s+)?(?:\[(\d+)\]:?|(\d+)[.)])\s+(.+?)\s*$").expect("valid regex")
});
static URL_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r#"https?://[^\s<>`\]\)"']+"#).expect("valid regex"));

fn reference_entry_target(text: &str) -> String {
    if let Some(m) = URL_RE.find(text) {
        return m.as_str().trim_end_matches(['.', ',', ';', ':']).to_string();
    }
    first_code_span(text).unwrap_or_else(|| text.trim().to_string())
}

struct ReportScan {
    inline: BTreeSet<usize>,
    section: Option<(usize, usize)>,
    entries: Vec<(usize, String)>,
}

fn scan_fences_and_headings(lines: &[&str]) -> (Vec<bool>, Vec<usize>) {
    let mut in_code = vec![false; lines.len()];
    let mut headings = Vec::new();
    let mut fence: Option<(char, usize)> = None;
    for (i, line) in lines.iter().enumerate() {
        if let Some((ch, n)) = fence {
            in_code[i] = true;
            let closes = fence_marker(line).is_some_and(|(c, m)| {
                c == ch && m >= n && line.trim_start().trim_start_matches(c).trim().is_empty()
            });
            if closes {
                fence = None;
            }
        } else if let Some(marker) = fence_marker(line) {
            in_code[i] = true;
            fence = Some(marker);
        } else if heading_level(line).is_some() {
            headings.push(i);
        }
    }
    (in_code, headings)
}

fn parse_ref_entry(line: &str) -> Option<(usize, String)> {
    let caps = REFERENCE_ENTRY_RE.captures(line)?;
    let n = caps
        .get(1)
        .or_else(|| caps.get(2))
        .and_then(|m| m.as_str().parse::<usize>().ok())
        .unwrap_or(usize::MAX);
    Some((n, reference_entry_target(&caps[3])))
}

fn scan_report(text: &str) -> ReportScan {
    let lines: Vec<&str> = text.lines().collect();
    let (in_code, headings) = scan_fences_and_headings(&lines);
    let section = headings
        .iter()
        .position(|&i| REFERENCES_HEADING_RE.is_match(lines[i].trim_end()))
        .map(|pos| (headings[pos], headings.get(pos + 1).copied().unwrap_or(lines.len())));
    let mut inline = BTreeSet::new();
    let mut entries = Vec::new();
    for (i, line) in lines.iter().enumerate() {
        if in_code[i] || section.is_some_and(|(s, _)| i == s) {
            continue;
        }
        if section.is_some_and(|(s, e)| i > s && i < e) {
            if let Some(entry) = parse_ref_entry(line) {
                entries.push(entry);
            }
            continue;
        }
        for caps in INLINE_CITATION_RE.captures_iter(&strip_inline_code(line)) {
            for num in caps[1].split(',') {
                inline.insert(num.trim().parse::<usize>().unwrap_or(usize::MAX));
            }
        }
    }
    ReportScan { inline, section, entries }
}

fn build_citation_remap(entries: &[(usize, String)], refs: &[String]) -> BTreeMap<usize, usize> {
    let canonical_idx: BTreeMap<String, usize> = refs
        .iter()
        .enumerate()
        .map(|(i, r)| (normalize_reference(r), i + 1))
        .collect();
    let mut remap = BTreeMap::new();
    for (old_n, target) in entries {
        if let Some(&new_n) = canonical_idx.get(&normalize_reference(target)) {
            remap.insert(*old_n, new_n);
        }
    }
    remap
}

fn remap_inline_citations_in_segment(seg: &str, remap: &BTreeMap<usize, usize>) -> String {
    INLINE_CITATION_RE
        .replace_all(seg, |caps: &regex::Captures<'_>| {
            let mapped: Vec<String> = caps[1]
                .split(',')
                .map(|part| {
                    let trimmed = part.trim();
                    match trimmed.parse::<usize>().ok().and_then(|n| remap.get(&n)) {
                        Some(new_n) => new_n.to_string(),
                        None => trimmed.to_string(),
                    }
                })
                .collect();
            format!("[{}]", mapped.join(", "))
        })
        .into_owned()
}

fn remap_line_outside_inline_code(line: &str, remap: &BTreeMap<usize, usize>) -> String {
    if remap.is_empty() || !line.contains('[') {
        return line.to_string();
    }
    let chars: Vec<char> = line.chars().collect();
    let mut out = String::with_capacity(line.len());
    let mut seg = String::new();
    let mut i = 0;
    while i < chars.len() {
        if chars[i] != '`' {
            seg.push(chars[i]);
            i += 1;
            continue;
        }
        let (run, close) = find_code_span_end(&chars, i);
        match close {
            Some(end) => {
                if !seg.is_empty() {
                    out.push_str(&remap_inline_citations_in_segment(&seg, remap));
                    seg.clear();
                }
                out.extend(&chars[i..end]);
                i = end;
            }
            None => {
                seg.extend(&chars[i..i + run]);
                i += run;
            }
        }
    }
    if !seg.is_empty() {
        out.push_str(&remap_inline_citations_in_segment(&seg, remap));
    }
    out
}

fn repaired_report(text: &str, scan: &ReportScan, refs: &[String]) -> String {
    let lines: Vec<&str> = text.lines().collect();
    let (in_code, _) = scan_fences_and_headings(&lines);
    let remap = build_citation_remap(&scan.entries, refs);
    let needs_remap = remap.iter().any(|(k, v)| k != v);
    let map_line = |idx: usize, l: &str| {
        if !needs_remap || in_code[idx] {
            l.to_string()
        } else {
            remap_line_outside_inline_code(l, &remap)
        }
    };
    let block = references_block(refs);
    let mut out: Vec<String> = Vec::with_capacity(lines.len() + block.len() + 2);
    match scan.section {
        Some((start, end)) => {
            out.extend((0..start).map(|i| map_line(i, lines[i])));
            out.extend(block);
            if end < lines.len() {
                out.push(String::new());
                out.extend((end..lines.len()).map(|i| map_line(i, lines[i])));
            }
        }
        None => {
            let keep = lines.iter().rposition(|l| !l.trim().is_empty()).map_or(0, |p| p + 1);
            out.extend((0..keep).map(|i| map_line(i, lines[i])));
            if !out.is_empty() {
                out.push(String::new());
            }
            out.extend(block);
        }
    }
    let mut body = out.join("\n");
    body.push('\n');
    body
}

fn citation_audit(scan: &ReportScan, refs: &[String]) -> Value {
    let n = refs.len();
    let invalid_inline: Vec<usize> = scan.inline.iter().copied().filter(|&k| k < 1 || k > n).collect();
    let unmatched: Vec<Value> = scan
        .entries
        .iter()
        .filter_map(|(k, target)| {
            let expected = k.checked_sub(1).and_then(|i| refs.get(i));
            let matched = expected.is_some_and(|e| normalize_reference(e) == normalize_reference(target));
            (!matched).then(|| json!({"n": k, "target": target, "expected": expected}))
        })
        .collect();
    let uncited: Vec<Value> = refs
        .iter()
        .enumerate()
        .filter(|(i, _)| !scan.inline.contains(&(i + 1)))
        .map(|(i, r)| json!({"n": i + 1, "ref": r}))
        .collect();
    json!({
        "ok": invalid_inline.is_empty() && unmatched.is_empty(),
        "canonical_count": n,
        "has_references_section": scan.section.is_some(),
        "inline_refs": scan.inline,
        "invalid_inline": invalid_inline,
        "llm_ref_entries": scan.entries.len(),
        "unmatched_refs": unmatched.len(),
        "unmatched": unmatched,
        "uncited_canonical": uncited,
    })
}

pub fn check_research_citations(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    report: &Path,
    repair: bool,
) -> Result<Value, String> {
    let (safe_root, ledger_path, ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    let file = if report.is_absolute() {
        real_path(report)
    } else {
        real_path(&safe_root.join(report))
    };
    if !inside(&file, &safe_root) {
        return Err(format!(
            "report path {} escapes root {}",
            file.display(),
            safe_root.display()
        ));
    }
    let text = fs::read_to_string(&file).map_err(|e| format!("cannot read report {}: {e}", file.display()))?;
    let refs = canonical_references(&ledger);
    let scan = scan_report(&text);
    let mut audit = citation_audit(&scan, &refs);
    let canonical_set: BTreeSet<String> = refs.iter().map(|r| normalize_reference(r)).collect();
    let hallucinated: Vec<Value> = scan
        .entries
        .iter()
        .filter(|(_, target)| !canonical_set.contains(&normalize_reference(target)))
        .map(|(n, target)| json!({"n": n, "target": target}))
        .collect();
    let mut changed = false;
    if repair {
        let fixed = repaired_report(&text, &scan, &refs);
        if fixed != text {
            atomic_write_text(&file, &fixed).map_err(|e| e.to_string())?;
            changed = true;
        }
        let pre = json!({
            "invalid_inline": audit["invalid_inline"].clone(),
            "unmatched_refs": audit["unmatched_refs"].clone(),
            "hallucinated_refs": hallucinated.len(),
        });
        audit = citation_audit(&scan_report(&fixed), &refs);
        audit["pre_repair"] = pre;
        if !hallucinated.is_empty() {
            audit["ok"] = json!(false);
            audit["hallucinated_refs"] = json!(hallucinated);
        }
    } else if !hallucinated.is_empty() {
        audit["hallucinated_refs"] = json!(hallucinated);
    }
    audit["file"] = json!(file.to_string_lossy());
    audit["canonical"] = json!(refs);
    audit["repaired"] = json!(repair);
    audit["changed"] = json!(changed);
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "check-citations",
        &file.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default(),
        json!({"ok": audit["ok"].clone(), "repaired": repair, "changed": changed}),
    );
    Ok(audit)
}

fn count_by<'a>(items: impl Iterator<Item = &'a str>) -> BTreeMap<String, usize> {
    let mut out = BTreeMap::new();
    for k in items {
        *out.entry(k.to_string()).or_insert(0) += 1;
    }
    out
}

pub fn research_status(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
) -> Result<Value, String> {
    let (safe_root, _, ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    let assessment = assess_research_ledger(&ledger, &safe_root, true, false, None);
    let q = &ledger.questions;
    let by_status = |s: &str| q.iter().filter(|x| x.status == s).count();
    let resolved = by_status("resolved");
    let discarded = by_status("discarded");
    let high_open = q.iter().filter(|x| x.priority == "high" && x.is_open()).count();
    let closed_ratio = if q.is_empty() {
        0.0
    } else {
        round4((resolved + discarded) as f64 / q.len() as f64)
    };
    let next_question = q
        .iter()
        .filter(|x| x.is_open())
        .min_by_key(|x| QUESTION_PRIORITIES.iter().position(|p| *p == x.priority).unwrap_or(QUESTION_PRIORITIES.len()))
        .map(|x| json!({"id": x.id, "question": x.question, "priority": x.priority, "status": x.status}));
    let supports: Vec<f64> = assessment.supports.values().map(|s| s.score).collect();
    let local_support_avg = (!supports.is_empty()).then(|| round4(supports.iter().sum::<f64>() / supports.len() as f64));
    let open_contradictions = ledger.contradictions.iter().filter(|x| x.status == "open").count();
    let mut blockers = assessment.violations;
    if !assessment.uncovered.is_empty() {
        blockers.push(format!(
            "uncovered scope entities: {}",
            assessment.uncovered.join(", ")
        ));
    }
    let gap_counts = |p: &str| ledger.gaps.iter().filter(|g| g.priority == p).count();
    Ok(json!({
        "ok": true,
        "slug": ledger.slug,
        "question": ledger.question,
        "questions": {
            "total": q.len(),
            "resolved": resolved,
            "pending": by_status("pending"),
            "in_progress": by_status("in_progress"),
            "failed": by_status("failed"),
            "discarded": discarded,
            "high_open": high_open,
            "closed_ratio": closed_ratio,
            "coverage_floor_ok": q.is_empty() || (high_open == 0 && resolved > 0),
            "next_question": next_question,
        },
        "claims": {
            "total": ledger.claims.len(),
            "by_tier": count_by(ledger.claims.iter().map(|c| c.evidence_tier.as_str())),
            "by_disconfirmation": count_by(ledger.claims.iter().map(|c| c.disconfirmation_result.as_str())),
            "by_curation": count_by(ledger.claims.iter().map(|c| c.curation_status.as_str())),
            "local_support_avg": local_support_avg,
        },
        "contradictions": {
            "open": open_contradictions,
            "resolved": ledger.contradictions.len() - open_contradictions,
        },
        "gaps": {"P0": gap_counts("P0"), "P1": gap_counts("P1"), "P2": gap_counts("P2")},
        "scope_entities": assessment.scope_entities,
        "uncovered_scope_entities": assessment.uncovered,
        "warnings": assessment.warnings,
        "ready": blockers.is_empty(),
        "blockers": blockers,
    }))
}

fn run_init_research(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut slug = String::new();
    let mut question = String::new();
    let mut sources = String::new();
    let mut scope = String::new();
    let mut force = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--scope-entities" if i + 1 < args.len() => {
                scope = args[i + 1].clone();
                i += 2;
            }
            "--slug" if i + 1 < args.len() => {
                slug = args[i + 1].clone();
                i += 2;
            }
            "--question" if i + 1 < args.len() => {
                question = args[i + 1].clone();
                i += 2;
            }
            "--sources" if i + 1 < args.len() => {
                sources = args[i + 1].clone();
                i += 2;
            }
            "--force" => {
                force = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            other => {
                eprintln!("dmb-gate gap init-research error: unknown argument `{other}`");
                return ExitCode::from(2);
            }
        }
    }
    let src_list: Vec<String> = sources
        .split(',')
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .collect();
    match init_research_ledger_scoped(&root, &slug, &question, &src_list, &normalize_csv(&scope), force) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_else(|_| "{}".into()));
            } else {
                println!(
                    "initialized: {}",
                    res.get("ledger_path").and_then(Value::as_str).unwrap_or("")
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("dmb-gate gap init-research error: {e}");
            ExitCode::from(1)
        }
    }
}

fn run_record_claim(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "record-claim",
        args,
        &[
            "--dir",
            "--root",
            "--slug",
            "--id",
            "--claim",
            "--evidence-tier",
            "--primary-receipt",
            "--disconfirmation-probe",
            "--disconfirmation-result",
            "--caveat",
            "--question-id",
            "--curation",
            "--tags",
            "--counterfactual",
            "--specific-to-source",
        ],
        &["--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let specific = match a.values.get("--specific-to-source") {
        Some(raw) => match parse_bool_flag(raw) {
            Some(v) => Some(v),
            None => {
                eprintln!("dmb-gate gap record-claim error: --specific-to-source expects true|false");
                return ExitCode::from(2);
            }
        },
        None => None,
    };
    let annotations = ClaimAnnotations {
        question_id: a.get("--question-id").to_string(),
        curation_status: a.get("--curation").to_string(),
        tags: normalize_csv(a.get("--tags")),
        counterfactual_check: a.get("--counterfactual").to_string(),
        specific_to_reference: specific,
    };
    let (dir, root) = (a.dir(), a.root());
    let target = LedgerTarget { dir: dir.as_deref(), root: root.as_deref(), slug: a.slug() };
    let input = ClaimInput {
        id: a.get("--id"),
        claim: a.get("--claim"),
        evidence_tier: a.get("--evidence-tier"),
        primary_receipt: a.get("--primary-receipt"),
        disconfirmation_probe: a.get("--disconfirmation-probe"),
        disconfirmation_result: a.get("--disconfirmation-result"),
        caveat: a.get("--caveat"),
    };
    let res = record_research_claim_annotated(target, &input, &annotations);
    emit_research_result("record-claim", res, a.switches.contains("--json"), |v| {
        let mut out = format!(
            "recorded claim {} ({} total)",
            input.id,
            v.get("total_claims").and_then(Value::as_u64).unwrap_or(0)
        );
        if let Some(s) = v.get("support").and_then(|s| s.get("score")).and_then(Value::as_f64) {
            out.push_str(&format!("\n  local lexical support: {s:.4}"));
        }
        if let Some(w) = v.get("duplicate_warning").and_then(Value::as_str) {
            eprintln!("  warning: {w}");
        }
        out
    })
}

fn run_record_gap(args: &[String]) -> ExitCode {
    let mut dir: Option<PathBuf> = None;
    let mut root: Option<PathBuf> = None;
    let mut slug: Option<String> = None;
    let mut id = String::new();
    let mut capability = String::new();
    let mut source_ref = String::new();
    let mut repo_state = String::new();
    let mut repo_evidence = String::new();
    let mut priority = String::new();
    let mut leverage = String::new();
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--dir" if i + 1 < args.len() => {
                dir = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "--root" if i + 1 < args.len() => {
                root = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "--slug" if i + 1 < args.len() => {
                slug = Some(args[i + 1].clone());
                i += 2;
            }
            "--id" if i + 1 < args.len() => {
                id = args[i + 1].clone();
                i += 2;
            }
            "--capability" if i + 1 < args.len() => {
                capability = args[i + 1].clone();
                i += 2;
            }
            "--source-ref" if i + 1 < args.len() => {
                source_ref = args[i + 1].clone();
                i += 2;
            }
            "--repo-state" if i + 1 < args.len() => {
                repo_state = args[i + 1].clone();
                i += 2;
            }
            "--repo-evidence" if i + 1 < args.len() => {
                repo_evidence = args[i + 1].clone();
                i += 2;
            }
            "--priority" if i + 1 < args.len() => {
                priority = args[i + 1].clone();
                i += 2;
            }
            "--leverage" if i + 1 < args.len() => {
                leverage = args[i + 1].clone();
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            other => {
                eprintln!("dmb-gate gap record-gap error: unknown argument `{other}`");
                return ExitCode::from(2);
            }
        }
    }
    match record_research_gap(
        dir.as_deref(),
        root.as_deref(),
        slug.as_deref(),
        &id,
        &capability,
        &source_ref,
        &repo_state,
        &repo_evidence,
        &priority,
        &leverage,
    ) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_else(|_| "{}".into()));
            } else {
                println!(
                    "recorded gap {} ({} total)",
                    id,
                    res.get("total_gaps").and_then(Value::as_u64).unwrap_or(0)
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("dmb-gate gap record-gap error: {e}");
            ExitCode::from(1)
        }
    }
}

fn format_verify_research_text(res: &Value) -> String {
    let mut out = format!(
        "research-verify [{}]: claims={}, gaps={}",
        res.get("status").and_then(Value::as_str).unwrap_or("NEEDS_WORK"),
        res.get("claims_count").and_then(Value::as_u64).unwrap_or(0),
        res.get("gaps_count").and_then(Value::as_u64).unwrap_or(0),
    );
    for v in res.get("violations").and_then(Value::as_array).into_iter().flatten().filter_map(Value::as_str) {
        out.push_str(&format!("\n  VIOLATION: {v}"));
    }
    for w in res.get("warnings").and_then(Value::as_array).into_iter().flatten().filter_map(Value::as_str) {
        out.push_str(&format!("\n  WARNING: {w}"));
    }
    if let Some(rp) = res.get("rendered_path").and_then(Value::as_str) {
        out.push_str(&format!("\n  rendered: {rp}"));
    }
    out
}

fn run_verify_research(args: &[String]) -> ExitCode {
    let mut render_out: Option<PathBuf> = None;
    let mut filtered = Vec::with_capacity(args.len());
    let mut i = 0;
    while i < args.len() {
        if args[i] == "--render" {
            if i + 1 < args.len() && !args[i + 1].starts_with('-') {
                render_out = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            } else {
                render_out = Some(PathBuf::new());
                i += 1;
            }
        } else {
            filtered.push(args[i].clone());
            i += 1;
        }
    }
    let a = match SubArgs::parse(
        "verify-research",
        &filtered,
        &["--dir", "--root", "--slug", "--min-support"],
        &["--strict", "--require-gap-matrix", "--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let min_support = match a.values.get("--min-support") {
        Some(raw) => match raw.parse::<f64>() {
            Ok(v) if (0.0..=1.0).contains(&v) => Some(v),
            _ => {
                eprintln!("dmb-gate gap verify-research error: --min-support expects a number in 0..=1");
                return ExitCode::from(2);
            }
        },
        None => None,
    };
    let (dir, root) = (a.dir(), a.root());
    let res = verify_research_ledger_with_support(
        dir.as_deref(),
        root.as_deref(),
        a.slug(),
        a.switches.contains("--strict"),
        a.switches.contains("--require-gap-matrix"),
        render_out.as_deref(),
        min_support,
    );
    let ok = res.as_ref().is_ok_and(|v| v.get("ok").and_then(Value::as_bool) == Some(true));
    let code = emit_research_result("verify-research", res, a.switches.contains("--json"), format_verify_research_text);
    if code == ExitCode::SUCCESS && !ok { ExitCode::from(1) } else { code }
}

fn parse_bool_flag(raw: &str) -> Option<bool> {
    match raw.trim().to_ascii_lowercase().as_str() {
        "true" | "yes" | "1" => Some(true),
        "false" | "no" | "0" => Some(false),
        _ => None,
    }
}

struct SubArgs {
    values: BTreeMap<&'static str, String>,
    switches: BTreeSet<&'static str>,
}

impl SubArgs {
    fn parse(sub: &str, args: &[String], valued: &[&'static str], switches: &[&'static str]) -> Result<Self, ExitCode> {
        let mut out = SubArgs { values: BTreeMap::new(), switches: BTreeSet::new() };
        let mut i = 0;
        while i < args.len() {
            let a = args[i].as_str();
            if let Some(flag) = valued.iter().find(|f| **f == a).filter(|_| i + 1 < args.len()) {
                out.values.insert(flag, args[i + 1].clone());
                i += 2;
            } else if let Some(flag) = switches.iter().find(|f| **f == a) {
                out.switches.insert(flag);
                i += 1;
            } else {
                eprintln!("dmb-gate gap {sub} error: unknown argument `{a}`");
                return Err(ExitCode::from(2));
            }
        }
        Ok(out)
    }

    fn get(&self, flag: &str) -> &str {
        self.values.get(flag).map_or("", String::as_str)
    }

    fn dir(&self) -> Option<PathBuf> {
        self.values.get("--dir").map(PathBuf::from)
    }

    fn root(&self) -> Option<PathBuf> {
        self.values.get("--root").map(PathBuf::from)
    }

    fn slug(&self) -> Option<&str> {
        self.values.get("--slug").map(String::as_str)
    }
}

fn emit_research_result(sub: &str, res: Result<Value, String>, as_json: bool, summary: impl FnOnce(&Value) -> String) -> ExitCode {
    match res {
        Ok(v) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&v).unwrap_or_else(|_| "{}".into()));
            } else {
                println!("{}", summary(&v));
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("dmb-gate gap {sub} error: {e}");
            ExitCode::from(1)
        }
    }
}

fn run_add_question(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "add-question",
        args,
        &["--dir", "--root", "--slug", "--id", "--question", "--priority", "--discovered-by"],
        &["--force", "--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let (dir, root) = (a.dir(), a.root());
    let target = LedgerTarget { dir: dir.as_deref(), root: root.as_deref(), slug: a.slug() };
    let res = add_research_question(
        target,
        a.get("--id"),
        a.get("--question"),
        a.get("--priority"),
        a.get("--discovered-by"),
        a.switches.contains("--force"),
    );
    emit_research_result("add-question", res, a.switches.contains("--json"), |v| {
        format!(
            "recorded question {} ({} total)",
            v["recorded_question"]["id"].as_str().unwrap_or(""),
            v["total_questions"].as_u64().unwrap_or(0)
        )
    })
}

fn run_update_question(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "update-question",
        args,
        &["--dir", "--root", "--slug", "--id", "--status", "--priority", "--error"],
        &["--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let (dir, root) = (a.dir(), a.root());
    let target = LedgerTarget { dir: dir.as_deref(), root: root.as_deref(), slug: a.slug() };
    let res = update_research_question(
        target,
        a.get("--id"),
        a.get("--status"),
        a.get("--priority"),
        a.values.get("--error").map(String::as_str),
    );
    emit_research_result("update-question", res, a.switches.contains("--json"), |v| {
        let q = &v["updated_question"];
        format!(
            "updated question {} -> {} ({})",
            q["id"].as_str().unwrap_or(""),
            q["status"].as_str().unwrap_or(""),
            q["priority"].as_str().unwrap_or("")
        )
    })
}

fn run_curate_claim(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "curate-claim",
        args,
        &["--dir", "--root", "--slug", "--id", "--status", "--tags"],
        &["--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let (dir, root) = (a.dir(), a.root());
    let tags = a.values.get("--tags").map(|t| normalize_csv(t));
    let res = curate_research_claim(
        dir.as_deref(),
        root.as_deref(),
        a.slug(),
        a.get("--id"),
        a.get("--status"),
        tags.as_deref(),
    );
    emit_research_result("curate-claim", res, a.switches.contains("--json"), |v| {
        let c = &v["curated_claim"];
        format!(
            "curated claim {} -> {}",
            c["id"].as_str().unwrap_or(""),
            c["curation_status"].as_str().unwrap_or("")
        )
    })
}

fn run_record_contradiction(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "record-contradiction",
        args,
        &[
            "--dir",
            "--root",
            "--slug",
            "--id",
            "--claim-a",
            "--claim-b",
            "--summary",
            "--status",
            "--resolution",
            "--resolution-question",
        ],
        &["--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let (dir, root) = (a.dir(), a.root());
    let target = LedgerTarget { dir: dir.as_deref(), root: root.as_deref(), slug: a.slug() };
    let input = ContradictionInput {
        id: a.get("--id"),
        claim_a: a.get("--claim-a"),
        claim_b: a.get("--claim-b"),
        summary: a.get("--summary"),
        status: a.get("--status"),
        resolution: a.get("--resolution"),
        resolution_question: a.get("--resolution-question"),
    };
    let res = record_research_contradiction(target, &input);
    emit_research_result("record-contradiction", res, a.switches.contains("--json"), |v| {
        let x = &v["recorded_contradiction"];
        format!(
            "recorded contradiction {} [{}] ({} total)",
            x["id"].as_str().unwrap_or(""),
            x["status"].as_str().unwrap_or(""),
            v["total_contradictions"].as_u64().unwrap_or(0)
        )
    })
}

fn run_check_citations(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "check-citations",
        args,
        &["--dir", "--root", "--slug", "--file"],
        &["--repair", "--strict", "--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    if a.get("--file").is_empty() {
        eprintln!("dmb-gate gap check-citations error: --file <report.md> is required");
        return ExitCode::from(2);
    }
    let (dir, root) = (a.dir(), a.root());
    let res = check_research_citations(
        dir.as_deref(),
        root.as_deref(),
        a.slug(),
        Path::new(a.get("--file")),
        a.switches.contains("--repair"),
    );
    let ok = res.as_ref().is_ok_and(|v| v["ok"].as_bool() == Some(true));
    let code = emit_research_result("check-citations", res, a.switches.contains("--json"), |v| {
        format!(
            "check-citations [{}]: canonical={}, inline={}, invalid_inline={}, unmatched_refs={}, uncited={}",
            if v["ok"].as_bool() == Some(true) { "OK" } else { "CITATION_DRIFT" },
            v["canonical_count"],
            v["inline_refs"].as_array().map_or(0, Vec::len),
            v["invalid_inline"],
            v["unmatched_refs"],
            v["uncited_canonical"].as_array().map_or(0, Vec::len)
        )
    });
    if code == ExitCode::SUCCESS && a.switches.contains("--strict") && !ok {
        return ExitCode::from(1);
    }
    code
}

fn run_research_status(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse("status", args, &["--dir", "--root", "--slug"], &["--json"]) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let (dir, root) = (a.dir(), a.root());
    let res = research_status(dir.as_deref(), root.as_deref(), a.slug());
    emit_research_result("status", res, a.switches.contains("--json"), |v| {
        let mut out = format!(
            "research-status [{}]: questions {}/{} resolved, claims={}, open contradictions={}",
            if v["ready"].as_bool() == Some(true) { "READY" } else { "NOT_READY" },
            v["questions"]["resolved"],
            v["questions"]["total"],
            v["claims"]["total"],
            v["contradictions"]["open"]
        );
        for b in v["blockers"].as_array().into_iter().flatten().filter_map(Value::as_str) {
            out.push_str(&format!("\n  BLOCKER: {b}"));
        }
        out
    })
}

const GAP_USAGE: &str = "usage: dmb-gate gap <subcommand> [options]
  scan                 [--root DIR] [--advisory] [--json]
  init-research        --root DIR --slug SLUG --question Q [--sources a,b] [--scope-entities a,b] [--force] [--json]
  add-question         (--dir D | --root R --slug S) --question Q [--id QN] [--priority high|medium|low] [--discovered-by WHO] [--force] [--json]
  update-question      (--dir D | --root R --slug S) --id QN [--status pending|in_progress|resolved|failed|discarded] [--priority P] [--error TEXT] [--json]
  record-claim         (--dir D | --root R --slug S) --id C --claim TEXT --evidence-tier T --primary-receipt R --disconfirmation-probe P --disconfirmation-result survived|qualified|refuted [--caveat B] [--question-id QN] [--curation raw|curated|discarded] [--tags a,b] [--counterfactual TEXT] [--specific-to-source true|false] [--json]
  curate-claim         (--dir D | --root R --slug S) --id C [--status raw|curated|discarded] [--tags a,b] [--json]
  record-contradiction (--dir D | --root R --slug S) --claim-a C --claim-b C --summary TEXT [--id XN] [--status open|resolved] [--resolution TEXT] [--resolution-question QN] [--json]
  record-gap           (--dir D | --root R --slug S) --id G --capability TEXT --source-ref R --repo-state S --repo-evidence R --priority P0|P1|P2 --leverage TEXT [--json]
  status               (--dir D | --root R --slug S) [--json]
  check-citations      (--dir D | --root R --slug S) --file REPORT.md [--repair] [--strict] [--json]
  verify-research      (--dir D | --root R --slug S) [--strict] [--require-gap-matrix] [--min-support 0..1] [--render [OUT.md]] [--json]";

fn run_scan(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut advisory = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "scan" | "--fail-on-p1" => i += 1,
            "--advisory" => {
                advisory = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            other => {
                eprintln!("dmb-gate gap scan error: unknown argument `{other}`");
                return ExitCode::from(2);
            }
        }
    }

    let root = real_path(&root);
    let (files_checked, findings) = scan_repo_gaps(&root);
    let p0 = findings.iter().filter(|f| f.severity == "P0").count();
    let p1 = findings.iter().filter(|f| f.severity == "P1").count();
    let p2 = findings.iter().filter(|f| f.severity == "P2").count();
    let ok = p0 == 0 && p1 == 0;

    if as_json {
        let items: Vec<String> = findings
            .iter()
            .map(|f| {
                format!(
                    "{{\"severity\":{},\"rule\":{},\"file\":{},\"line\":{},\"message\":{},\"fix\":{}}}",
                    json_escape(f.severity),
                    json_escape(f.rule),
                    json_escape(&f.file),
                    f.line,
                    json_escape(&f.message),
                    json_escape(&f.fix)
                )
            })
            .collect();
        println!(
            "{{\"ok\":{},\"engine\":\"rust-parallel\",\"files_checked\":{},\"counts\":{{\"P0\":{},\"P1\":{},\"P2\":{}}},\"findings\":[{}]}}",
            ok,
            files_checked,
            p0,
            p1,
            p2,
            items.join(",")
        );
    } else {
        println!(
            "dmb-gate gap [{}]: {} file(s) — P0:{} P1:{} P2:{}",
            if ok { "OK" } else { "GAPS_FOUND" },
            files_checked,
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
    }

    if advisory || ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

fn dispatch_research_subcmd(name: &str, rest: &[String]) -> Option<ExitCode> {
    let is_known = matches!(
        name,
        "init-research"
            | "record-claim"
            | "record-gap"
            | "verify-research"
            | "add-question"
            | "update-question"
            | "curate-claim"
            | "record-contradiction"
            | "check-citations"
            | "status"
    );
    if is_known && rest.iter().any(|a| a == "--help" || a == "-h") {
        println!("Usage: dmb research {name} [options]\n\n{GAP_USAGE}");
        return Some(ExitCode::SUCCESS);
    }
    match name {
        "init-research" => Some(run_init_research(rest)),
        "record-claim" => Some(run_record_claim(rest)),
        "record-gap" => Some(run_record_gap(rest)),
        "verify-research" => Some(run_verify_research(rest)),
        "add-question" => Some(run_add_question(rest)),
        "update-question" => Some(run_update_question(rest)),
        "curate-claim" => Some(run_curate_claim(rest)),
        "record-contradiction" => Some(run_record_contradiction(rest)),
        "check-citations" => Some(run_check_citations(rest)),
        "status" => Some(run_research_status(rest)),
        _ => None,
    }
}

pub fn run(args: &[String]) -> ExitCode {
    match args.first().map(String::as_str) {
        None => run_scan(&[]),
        Some("scan") => run_scan(&args[1..]),
        Some("-h" | "--help" | "help") => {
            println!("{GAP_USAGE}");
            ExitCode::SUCCESS
        }
        Some(first) if first.starts_with('-') => run_scan(args),
        Some(name) => dispatch_research_subcmd(name, &args[1..]).unwrap_or_else(|| {
            eprintln!("dmb-gate gap error: unknown subcommand `{name}`\n{GAP_USAGE}");
            ExitCode::from(2)
        }),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn python_oneliner_tuple_except_and_nested_concrete_parity() {
        let src = "\
from typing import Protocol

def oneliner(): pass

def tuple_swallow():
    try:
        work()
    except (ValueError, Exception):
        pass

class SubProto(Protocol):
    def proto_method(self) -> int:
        ...

    class NestedConcrete:
        def concrete_stub(self):
            pass
";
        let mut out = Vec::new();
        scan_python_file_gaps("src/tricky.py", src, &mut out);
        let hits: Vec<(&str, usize, &str)> = out
            .iter()
            .map(|f| (f.rule, f.line, f.message.as_str()))
            .collect();
        assert!(
            hits.iter()
                .any(|(r, ln, m)| *r == "hollow-stub-body" && *ln == 3 && m.contains("oneliner")),
            "expected oneliner stub finding, got {:?}",
            hits
        );
        assert!(
            hits.iter()
                .any(|(r, ln, _)| *r == "swallowed-exception" && *ln == 8),
            "expected tuple broad except finding at line 8, got {:?}",
            hits
        );
        assert!(
            !hits.iter().any(|(_, _, m)| m.contains("proto_method")),
            "Protocol method must remain exempt, got {:?}",
            hits
        );
        assert!(
            hits.iter().any(|(r, ln, m)| *r == "hollow-stub-body"
                && *ln == 16
                && m.contains("concrete_stub")),
            "nested concrete class stub inside Protocol must be flagged, got {:?}",
            hits
        );
    }

    #[test]
    fn research_ledger_full_lifecycle_strict_verify_render_and_unknown_subcmd() {
        let repo = dmb_gate_base::testing::TestRepo::new("gap-research-ledger");
        let root = &repo.0;
        fs::create_dir_all(root.join("src")).unwrap();
        fs::write(root.join("src/lib.rs"), "pub fn alpha() -> i32 {\n    42\n}\n").unwrap();
        let root_s = root.to_string_lossy().into_owned();

        // Unknown subcommand MUST fail with exit code 2 (never silent OK!)
        assert_eq!(run(&["bogus-subcmd".into()]), ExitCode::from(2));
        assert_eq!(run(&["scan".into(), "--unknown-flag".into()]), ExitCode::from(2));

        // 1. init-research
        let init = init_research_ledger(
            root,
            "ed25519-strict",
            "How should Ed25519 verification reject small-order keys?",
            &["https://datatracker.ietf.org/doc/html/rfc8032".into()],
            false,
        )
        .unwrap();
        assert_eq!(init["ok"], true);
        let ledger_dir = PathBuf::from(init["dir"].as_str().unwrap());
        assert!(ledger_dir.join("ledger.json").is_file());

        // Empty ledger fails strict verification
        let v0 = verify_research_ledger(Some(&ledger_dir), None, None, true, false, None).unwrap();
        assert_eq!(v0["ok"], false);
        assert_eq!(v0["status"], "NEEDS_WORK");

        // Shallow disconfirmation probe must be rejected
        assert!(record_research_claim(
            Some(&ledger_dir),
            None,
            None,
            "C0",
            "RFC 8032 allows cofactored verification",
            "spec-rfc",
            "https://datatracker.ietf.org/doc/html/rfc8032",
            "checked",
            "survived",
            "",
        )
        .is_err());

        // Path traversal receipt escaping root must be rejected
        assert!(record_research_claim(
            Some(&ledger_dir),
            None,
            None,
            "C-esc",
            "Escaped file",
            "code-verified",
            "../outside.rs:1",
            "Checked source code lines for boundary issues",
            "survived",
            "",
        )
        .is_err());

        // Docs-only claim with universal guarantee language fails verification
        record_research_claim(
            Some(&ledger_dir),
            None,
            None,
            "C1",
            "This implementation always works with zero bugs",
            "docs-only",
            "https://example.com/docs",
            "Checked open issues and changelog for known regressions",
            "survived",
            "",
        )
        .unwrap();
        let v_docs = verify_research_ledger(Some(&ledger_dir), None, None, true, false, None).unwrap();
        assert_eq!(v_docs["ok"], false);
        let viols_docs = v_docs["violations"].as_array().unwrap();
        assert!(viols_docs.iter().any(|v| v.as_str().unwrap().contains("universal guarantee")));
        assert!(viols_docs.iter().any(|v| v.as_str().unwrap().contains("strict mode")));
        assert!(viols_docs.iter().any(|v| v.as_str().unwrap().contains("Differential Gap Matrix")));

        // 2. Replace C1 with code-verified claim + substantive adversarial probe
        let c1 = record_research_claim(
            Some(&ledger_dir),
            None,
            None,
            "C1",
            "Strict verification rejects small-order torsion points where 8*A == identity",
            "code-verified",
            "src/lib.rs:1-3",
            "Checked CVE advisories and ed25519-dalek issue tracker for torsion forgery counterexamples",
            "qualified",
            "Requires canonical y < p and non-identity 8*A and 8*R checks",
        )
        .unwrap();
        assert_eq!(c1["total_claims"], 1);

        // 3. Record SOTA-vs-repo gap row
        let g1 = record_research_gap(
            Some(&ledger_dir),
            None,
            None,
            "G1",
            "Reject 8-torsion public keys and non-canonical encodings",
            "https://datatracker.ietf.org/doc/html/rfc8032",
            "missing",
            "src/lib.rs:1",
            "P0",
            "Enforce strict torsion check in ed25519_verify and add regression tests",
        )
        .unwrap();
        assert_eq!(g1["total_gaps"], 1);

        // 4. verify-research --strict --render via CLI end-to-end
        let out_md = root.join(".scratch/research/ed25519-strict/brief.md");
        let code = run(&[
            "verify-research".into(),
            "--dir".into(),
            ledger_dir.to_string_lossy().into_owned(),
            "--strict".into(),
            "--render".into(),
            out_md.to_string_lossy().into_owned(),
            "--json".into(),
        ]);
        assert_eq!(code, ExitCode::SUCCESS);
        let md = fs::read_to_string(&out_md).unwrap();
        assert!(md.contains("# Research & Gap Brief:"));
        assert!(md.contains("## Verified Claims & Disconfirmation Receipts"));
        assert!(md.contains("## SOTA vs Target-Repo Differential Gap Matrix"));
        assert!(md.contains("| `G1` | `P0` |"));

        // Also verify CLI init-research + bare --render works with --root/--slug
        assert_eq!(
            run(&[
                "init-research".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "cli-demo".into(),
                "--question".into(),
                "CLI test".into(),
                "--json".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            run(&[
                "record-claim".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "cli-demo".into(),
                "--id".into(),
                "C1".into(),
                "--claim".into(),
                "Verified alpha return value".into(),
                "--evidence-tier".into(),
                "code-verified".into(),
                "--primary-receipt".into(),
                "src/lib.rs:2".into(),
                "--disconfirmation-probe".into(),
                "Checked source code edge cases and regression tests".into(),
                "--disconfirmation-result".into(),
                "survived".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            run(&[
                "record-gap".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "cli-demo".into(),
                "--id".into(),
                "G1".into(),
                "--capability".into(),
                "Strict CLI check".into(),
                "--source-ref".into(),
                "https://example.com/spec".into(),
                "--repo-state".into(),
                "parity".into(),
                "--repo-evidence".into(),
                "src/lib.rs:1".into(),
                "--priority".into(),
                "P1".into(),
                "--leverage".into(),
                "Keep regression test green".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            run(&[
                "verify-research".into(),
                "--root".into(),
                root_s,
                "--slug".into(),
                "cli-demo".into(),
                "--strict".into(),
                "--render".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert!(root.join(".scratch/research/cli-demo/report.md").is_file());
    }

    #[test]
    fn research_ledger_supports_peer_reviewed_scholarly_receipts_and_preprint_guards() {
        let repo = dmb_gate_base::testing::TestRepo::new("gap-research-scholarly");
        let root = &repo.0;
        let init = init_research_ledger(
            root,
            "uni-study",
            "Evaluate MIT and Stanford ontology agent studies",
            &["openalex".into(), "pubmed".into()],
            false,
        )
        .expect("init");
        let dir = PathBuf::from(init["dir"].as_str().unwrap());

        // Peer-reviewed DOI + retraction/sample-size disconfirmation passes strict verification
        let rec = record_research_claim(
            Some(&dir),
            None,
            None,
            "C1",
            "VLDB 2024 Agent-OM achieves 0.91 F1 on OAEI benchmark",
            "peer-reviewed",
            "doi:10.14778/3712221.3712222",
            "Checked OpenAlex is_retracted=false and inspected sample size and ablation limits",
            "survived",
            "Evaluated on OAEI ontology alignment tracks only",
        )
        .expect("peer-reviewed claim");
        assert_eq!(rec["recorded_claim"]["receipt_kind"], "doi");

        // Preprint with universal guarantee language fails strict verification
        let pre = record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "Preprint method always works with 100% accuracy",
            "preprint",
            "arxiv:2604.00555",
            "Checked preprint status and replication availability on GitHub",
            "qualified",
            "Unreviewed preprint with synthetic vertical benchmarks",
        )
        .expect("preprint claim");
        assert_eq!(pre["recorded_claim"]["receipt_kind"], "arxiv");

        let bad = verify_research_ledger(Some(&dir), None, None, true, false, None).expect("verify");
        assert_eq!(bad["ok"], false);
        assert!(bad["violations"].to_string().contains("universal guarantee language"));

        // Replace C2 with bounded claim + clinical trial receipt and verify PASS
        let fixed = record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "UCSF pilot RCT NCT03969056 terminated early at n=7 enrollment",
            "measured",
            "nct:NCT03969056",
            "Checked ClinicalTrials.gov overallStatus=TERMINATED and enrollment count",
            "qualified",
            "Pilot trial terminated early; cannot generalize clinically",
        )
        .expect("fixed claim");
        assert_eq!(fixed["recorded_claim"]["receipt_kind"], "clinical-trial");

        assert_eq!(
            verify_local_or_external_receipt("pmid:39500000", root).unwrap(),
            "pubmed"
        );
        assert_eq!(
            verify_local_or_external_receipt("cve:CVE-2026-0001", root).unwrap(),
            "advisory"
        );
        assert_eq!(
            verify_local_or_external_receipt("rfc:9110", root).unwrap(),
            "rfc"
        );
        assert_eq!(
            verify_local_or_external_receipt("ror:042nb2s44", root).unwrap(),
            "ror"
        );

        let ok = verify_research_ledger(Some(&dir), None, None, true, false, None).expect("verify ok");
        assert_eq!(ok["ok"], true, "expected PASS, got {ok}");
    }

    #[test]
    fn scrub_c_like_line_preserves_utf8_and_receipt_splits_windows_drive_paths() {
        let s = scrub_c_like_line("const label = \"café — 日本語\"; // comment", true);
        assert!(s.contains("café — 日本語"), "UTF-8 must not mojibake: {s:?}");
        assert!(!s.contains("comment"));

        assert_eq!(
            split_receipt_path_and_line("C:/repo/src/lib.rs:10"),
            ("C:/repo/src/lib.rs", "10")
        );
        assert_eq!(
            split_receipt_path_and_line("C:/repo/src/lib.rs:10-25"),
            ("C:/repo/src/lib.rs", "10")
        );
        assert_eq!(
            split_receipt_path_and_line("C:/repo/src/lib.rs"),
            ("C:/repo/src/lib.rs", "")
        );

        let repo = dmb_gate_base::testing::TestRepo::new("gap-win-receipt");
        fs::create_dir_all(repo.0.join("src")).unwrap();
        let f = repo.0.join("src/lib.rs");
        fs::write(&f, "pub fn a() {}\npub fn b() {}\n").unwrap();
        let abs_receipt = format!("{}:2", f.to_string_lossy().replace('\\', "/"));
        assert_eq!(
            verify_local_or_external_receipt(&abs_receipt, &repo.0).unwrap(),
            "local-file"
        );
    }

    const TORSION_SRC: &str = "/// Strict verification rejects small-order torsion points.\n\
pub fn reject_small_order(point: &[u8; 32]) -> bool {\n\
    let cofactor = 8;\n\
    !is_small_order(point, cofactor)\n\
}\n";

    fn torsion_ledger(name: &str, scope: &[String]) -> (dmb_gate_base::testing::TestRepo, PathBuf) {
        let repo = dmb_gate_base::testing::TestRepo::new(name);
        fs::create_dir_all(repo.0.join("src")).unwrap();
        fs::write(repo.0.join("src/torsion.rs"), TORSION_SRC).unwrap();
        let init = init_research_ledger_scoped(
            &repo.0,
            "torsion",
            "How should Ed25519 verification reject small-order keys?",
            &[],
            scope,
            false,
        )
        .unwrap();
        let dir = PathBuf::from(init["dir"].as_str().unwrap());
        let c1 = record_research_claim(
            Some(&dir),
            None,
            None,
            "C1",
            "Strict verification rejects small-order torsion points with cofactor 8",
            "code-verified",
            "src/torsion.rs:1-5",
            "Checked source code and regression tests for a small-order bypass",
            "survived",
            "",
        )
        .unwrap();
        assert_eq!(c1["support"]["band"], "high", "grounded claim must score high: {c1}");
        record_research_gap(
            Some(&dir),
            None,
            None,
            "G1",
            "Reject small-order keys during Ed25519 verify",
            "rfc:8032",
            "parity",
            "src/torsion.rs:2",
            "P1",
            "Keep the torsion regression test green",
        )
        .unwrap();
        (repo, dir)
    }

    fn strict_verify(dir: &Path) -> Value {
        verify_research_ledger(Some(dir), None, None, true, false, None).unwrap()
    }

    fn args(items: &[&str]) -> Vec<String> {
        items.iter().map(|s| s.to_string()).collect()
    }

    #[test]
    fn legacy_v1_ledger_loads_with_defaults_and_derives_scope_lazily() {
        let repo = dmb_gate_base::testing::TestRepo::new("gap-legacy-v1");
        let dir = repo.0.join(".scratch/research/legacy");
        fs::create_dir_all(&dir).unwrap();
        let v1 = json!({
            "schema_version": 1,
            "slug": "legacy",
            "root": real_path(&repo.0).to_string_lossy(),
            "question": "Does LangGraph persist checkpoints across crashes?",
            "as_of": "2025-01-01",
            "sources": [],
            "has_code_files": false,
            "repo_gap_baseline": {},
            "claims": [{
                "id": "C1",
                "claim": "Checkpoint writes are fsynced before acknowledgement",
                "evidence_tier": "spec-rfc",
                "primary_receipt": "rfc:8032",
                "receipt_kind": "rfc",
                "disconfirmation_probe": "Checked errata and changelog for contradicting behaviour",
                "disconfirmation_result": "survived",
                "caveat": ""
            }],
            "gaps": []
        });
        let ledger_file = dir.join("ledger.json");
        fs::write(&ledger_file, serde_json::to_string_pretty(&v1).unwrap()).unwrap();

        let (_, _, ledger) = load_research_ledger(Some(&dir), None, None).unwrap();
        assert_eq!(ledger.claims[0].curation_status, "raw");
        assert!(ledger.claims[0].support.is_none() && ledger.questions.is_empty());
        assert!(ledger.scope_entities.is_empty() && ledger.contradictions.is_empty());

        let v = strict_verify(&dir);
        assert_eq!(v["ok"], true, "legacy ledger must still pass strict: {v}");
        assert_eq!(v["scope_entities"], json!(["LangGraph"]));
        assert_eq!(v["uncovered_scope_entities"], json!(["LangGraph"]));
        assert!(v["warnings"].to_string().contains("uncovered scope entities"));
        let on_disk = fs::read_to_string(&ledger_file).unwrap();
        assert!(!on_disk.contains("scope_entities"), "verify must not rewrite the ledger");

        let status = research_status(Some(&dir), None, None).unwrap();
        assert_eq!(status["claims"]["by_curation"]["raw"], 1);
        assert_eq!(status["ready"], false);
        assert!(status["blockers"].to_string().contains("LangGraph"));

        let t = LedgerTarget { dir: Some(&dir), root: None, slug: None };
        add_research_question(t, "", "Is the WAL fsynced on Windows?", "", "", false).unwrap();
        let (_, _, upgraded) = load_research_ledger(Some(&dir), None, None).unwrap();
        assert_eq!(upgraded.questions[0].id, "Q1");
        assert_eq!(upgraded.questions[0].priority, "medium");
        assert_eq!(upgraded.questions[0].discovered_by, "manual");
    }

    #[test]
    fn extract_scope_entities_keeps_named_systems_and_drops_generic_words() {
        let q = "Compare LangGraph and CrewAI vs OpenAI Swarm for LLM agents in dmb-net (see langchain-ai/langgraph, \
                 CVE-2024-12345, RFC 8032) and the agentic_research module; Evaluate the API state-of-the-art, \
                 small-order checks, GPUs and Langgraph.";
        assert_eq!(
            extract_scope_entities(q),
            vec![
                "LangGraph",
                "CrewAI",
                "OpenAI",
                "Swarm",
                "dmb-net",
                "langchain-ai/langgraph",
                "CVE-2024-12345",
                "RFC 8032",
                "agentic_research",
            ]
        );
        assert_eq!(
            extract_scope_entities("Review https://github.com/tokio-rs/axum.git and Ed25519 vs sha256 in v2"),
            vec!["tokio-rs/axum", "Ed25519", "sha256"]
        );
        assert!(extract_scope_entities("Explain the future state of AI and how it works").is_empty());
        assert!(extract_scope_entities("Overview: and/or end-to-end real-time source-anchored JSON APIs").is_empty());
    }

    #[test]
    fn question_bank_dedup_update_and_strict_coverage_floor() {
        let (_repo, dir) = torsion_ledger("gap-questions", &[]);
        assert_eq!(strict_verify(&dir)["ok"], true);

        let t = LedgerTarget { dir: Some(&dir), root: None, slug: None };
        let q1 = add_research_question(
            t,
            "",
            "How does Ed25519 batch verification handle small-order points?",
            "high",
            "planner",
            false,
        )
        .unwrap();
        assert_eq!(q1["recorded_question"]["id"], "Q1");
        let dup = add_research_question(
            t,
            "",
            "How does Ed25519 batch verification treat small-order points?",
            "medium",
            "",
            false,
        )
        .unwrap_err();
        assert!(dup.contains("near-duplicates Q1") && dup.contains("--force"), "{dup}");
        let forced = add_research_question(
            t,
            "",
            "How does Ed25519 batch verification treat small-order points?",
            "medium",
            "",
            true,
        )
        .unwrap();
        assert_eq!(forced["recorded_question"]["id"], "Q2");
        let distinct = add_research_question(
            t,
            "",
            "Which Ed25519 libraries are constant-time?",
            "low",
            "",
            false,
        )
        .unwrap();
        assert_eq!(distinct["recorded_question"]["id"], "Q3");
        assert!(add_research_question(t, "Q3", "Totally new question text", "", "", false)
            .unwrap_err()
            .contains("already exists"));
        assert_eq!(
            run(&args(&["add-question", "--dir", dir.to_str().unwrap(), "--question", "Fresh probe topic", "--priority", "urgent"])),
            ExitCode::from(1)
        );

        let blocked = strict_verify(&dir);
        assert_eq!(blocked["ok"], false);
        let text = blocked["violations"].to_string();
        assert!(text.contains("high-priority question(s) still open: Q1"), "{text}");
        assert!(text.contains("zero resolved questions"), "{text}");
        assert_eq!(
            verify_research_ledger(Some(&dir), None, None, false, false, None).unwrap()["ok"],
            true,
            "coverage floor applies to --strict only"
        );

        assert!(update_research_question(t, "Q9", "resolved", "", None)
            .unwrap_err()
            .contains("unknown question id"));
        assert!(update_research_question(t, "Q1", "done", "", None).is_err());
        assert!(update_research_question(t, "Q1", "", "", None).is_err());
        update_research_question(t, "Q1", "resolved", "", None).unwrap();
        assert_eq!(strict_verify(&dir)["ok"], true);

        let failed = update_research_question(t, "Q3", "failed", "high", Some("upstream API 503")).unwrap();
        assert_eq!(failed["updated_question"]["last_error"], "upstream API 503");
        let refailed = strict_verify(&dir);
        assert!(refailed["violations"].to_string().contains("still open: Q3"), "{refailed}");
        assert_eq!(
            run(&args(&["update-question", "--dir", dir.to_str().unwrap(), "--id", "Q3", "--status", "discarded", "--json"])),
            ExitCode::SUCCESS
        );
        assert_eq!(strict_verify(&dir)["ok"], true);
    }

    #[test]
    fn lexical_support_scores_signals_without_neutral_number_bias() {
        let exact = score_claim_support("rejects small order torsion", "rejects small order torsion");
        assert_eq!(exact.numeric_score, None);
        assert_eq!(exact.score, 1.0);
        assert_eq!(exact.band, "high");
        let missing_number = score_claim_support("rejects small order torsion 99", "rejects small order torsion");
        assert_eq!(missing_number.numeric_score, Some(0.0));
        assert_eq!(missing_number.score, 0.75);
        let numbers_match = score_claim_support("cofactor 8 timeout 2.5", "let cofactor = 8; timeout(2.5)");
        assert_eq!(numbers_match.numeric_score, Some(1.0));

        let camel = score_claim_support("parse config loader", "fn parseConfigLoader() {}");
        assert_eq!((camel.phrase_score, camel.term_score), (1.0, 1.0));
        let snake = score_claim_support("load_user_profile from s3", "fn load_user_profile() { s3.get() }");
        assert_eq!((snake.matched_terms, snake.total_terms, snake.term_score), (5, 5, 1.0));
        let short = score_claim_support("io db s3 ci", "io db s3 ci");
        assert_eq!(short.total_terms, 4);

        let unrelated = score_claim_support("The moon is made of green cheese", TORSION_SRC);
        assert_eq!((unrelated.score, unrelated.matched_terms, unrelated.total_terms), (0.0, 0, 4));
        assert_eq!(unrelated.band, "low");
    }

    #[test]
    fn local_support_gate_blocks_ungrounded_survivors_and_hardens_receipts() {
        let (repo, dir) = torsion_ledger("gap-support", &[]);
        let root = &repo.0;
        let moon = record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "The moon is made of green cheese",
            "code-verified",
            "src/torsion.rs:1-5",
            "Checked source code for any lunar dairy references",
            "survived",
            "",
        )
        .unwrap();
        assert_eq!(moon["support"]["score"], 0.0);
        let bad = strict_verify(&dir);
        assert_eq!(bad["ok"], false);
        let text = bad["violations"].to_string();
        assert!(text.contains("claim C2") && text.contains("0.0000 (matched 0/4 terms)"), "{text}");

        record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "The moon is made of green cheese",
            "code-verified",
            "src/torsion.rs:1-5",
            "Checked source code for any lunar dairy references",
            "qualified",
            "Unrelated to torsion; kept only as a negative control",
        )
        .unwrap();
        let warned = strict_verify(&dir);
        assert_eq!(warned["ok"], true, "{warned}");
        assert!(warned["warnings"].to_string().contains("claim C2: weak lexical support"));
        assert_eq!(warned["claim_support"]["C1"]["band"], "high");

        fs::write(root.join("src/tiny.md"), "# Demo\n").unwrap();
        record_research_claim(
            Some(&dir),
            None,
            None,
            "C4",
            "Lunar dairy deposits exceed terrestrial reserves",
            "code-verified",
            "src/tiny.md:1",
            "Checked source code for any lunar dairy references",
            "survived",
            "",
        )
        .unwrap();
        let tiny = strict_verify(&dir);
        assert_eq!(tiny["ok"], false, "zero-term tiny receipt must fail strict: {tiny}");
        assert!(tiny["violations"].to_string().contains("claim C4: survived local claim has lexical support 0.0000"));
        record_research_claim(
            Some(&dir),
            None,
            None,
            "C4",
            "Demo header anchors alpha beta gamma delta epsilon zeta eta theta",
            "code-verified",
            "src/tiny.md:1",
            "Checked source code for terse demo heading wording",
            "survived",
            "",
        )
        .unwrap();
        let terse = strict_verify(&dir);
        assert_eq!(terse["ok"], true, "terse partial-overlap tiny receipt only warns: {terse}");
        assert!(terse["warnings"].to_string().contains("too short to gate"));

        let gated = verify_research_ledger_with_support(Some(&dir), None, None, false, false, None, Some(0.99)).unwrap();
        assert!(gated["violations"].to_string().contains("below --min-support 0.99"), "{gated}");
        assert_eq!(
            run(&args(&["verify-research", "--dir", dir.to_str().unwrap(), "--min-support", "1.5"])),
            ExitCode::from(2)
        );

        for (receipt, needle) in [
            ("src/torsion.rs:4-2", "inverted"),
            ("src/torsion.rs:1-99", "out of range"),
            ("src/torsion.rs:0", ">= 1"),
            ("src:1", "directory"),
            ("@main:src/torsion.rs", "repo@ref:path"),
            ("owner/repo@:src/lib.rs", "repo@ref:path"),
            ("owner/repo@v1:", "repo@ref:path"),
        ] {
            let err = verify_local_or_external_receipt(receipt, root).unwrap_err();
            assert!(err.contains(needle), "{receipt}: {err}");
        }
        assert_eq!(verify_local_or_external_receipt("src/torsion.rs:1-5", root).unwrap(), "local-file");
        assert_eq!(verify_local_or_external_receipt("src", root).unwrap(), "local-file");
        assert_eq!(
            verify_local_or_external_receipt("owner/repo@v1.2.0:src/lib.rs:10", root).unwrap(),
            "versioned-source"
        );
        let abs = format!("{}:2-5", root.join("src/torsion.rs").to_string_lossy().replace('\\', "/"));
        assert_eq!(verify_local_or_external_receipt(&abs, root).unwrap(), "local-file");
        assert_eq!(split_receipt_path_and_span("C:/repo/src/lib.rs:10-25"), ("C:/repo/src/lib.rs", "10", "25"));
        assert!(record_research_claim(
            Some(&dir),
            None,
            None,
            "C3",
            "Inverted span",
            "code-verified",
            "src/torsion.rs:5-1",
            "Checked source code boundaries for inverted spans",
            "survived",
            "",
        )
        .is_err());
    }

    #[test]
    fn counterfactual_not_specific_to_source_blocks_strict_survivor() {
        let (_repo, dir) = torsion_ledger("gap-counterfactual", &[]);
        let generic = ClaimAnnotations {
            counterfactual_check: "Would this hold without the receipt? Yes, it is textbook knowledge".into(),
            specific_to_reference: Some(false),
            ..ClaimAnnotations::default()
        };
        let t = LedgerTarget { dir: Some(&dir), root: None, slug: None };
        let c1_in = ClaimInput {
            id: "C1",
            claim: "Strict verification rejects small-order torsion points with cofactor 8",
            evidence_tier: "code-verified",
            primary_receipt: "src/torsion.rs:1-5",
            disconfirmation_probe: "Counterfactual check against the receipt and regression tests",
            disconfirmation_result: "survived",
            caveat: "",
        };
        record_research_claim_annotated(t, &c1_in, &generic).unwrap();
        let bad = strict_verify(&dir);
        assert!(bad["violations"].to_string().contains("not specific to its reference"), "{bad}");

        let specific = ClaimAnnotations { specific_to_reference: Some(true), ..ClaimAnnotations::default() };
        let rec = record_research_claim_annotated(t, &c1_in, &specific).unwrap();
        assert_eq!(rec["recorded_claim"]["counterfactual_check"], generic.counterfactual_check.as_str());
        assert_eq!(strict_verify(&dir)["ok"], true);
        assert_eq!(
            run(&args(&[
                "record-claim", "--dir", dir.to_str().unwrap(), "--id", "C4", "--claim", "x", "--evidence-tier",
                "code-verified", "--primary-receipt", "src/torsion.rs:1", "--disconfirmation-probe",
                "Checked source code edge cases", "--disconfirmation-result", "survived", "--specific-to-source", "maybe",
            ])),
            ExitCode::from(2)
        );
    }

    #[test]
    fn contradiction_ledger_validates_and_blocks_strict_until_resolved() {
        let (_repo, dir) = torsion_ledger("gap-contradiction", &[]);
        record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "RFC 8032 permits cofactorless verification equations",
            "spec-rfc",
            "rfc:8032",
            "Checked RFC errata for conflicting verification equations",
            "qualified",
            "Section 5.1.7 allows either equation",
        )
        .unwrap();
        let t = LedgerTarget { dir: Some(&dir), root: None, slug: None };
        let rc = |a: &str, b: &str, status: &str, resolution: &str| {
            record_research_contradiction(
                t,
                &ContradictionInput {
                    id: "",
                    claim_a: a,
                    claim_b: b,
                    summary: "Cofactored vs cofactorless",
                    status,
                    resolution,
                    resolution_question: "",
                },
            )
        };
        assert!(rc("C1", "C1", "open", "").unwrap_err().contains("must differ"));
        assert!(rc("C1", "C9", "open", "").unwrap_err().contains("unknown claim id \"C9\""));
        assert!(rc("C1", "C2", "resolved", "").unwrap_err().contains("--resolution"));
        assert!(rc("C1", "C2", "closed", "").is_err());
        assert!(record_research_contradiction(
            t,
            &ContradictionInput {
                id: "",
                claim_a: "C1",
                claim_b: "C2",
                summary: "s",
                status: "open",
                resolution: "",
                resolution_question: "Q7",
            },
        )
        .unwrap_err()
        .contains("Q7"));
        let x1 = rc("C1", "C2", "open", "").unwrap();
        assert_eq!(x1["recorded_contradiction"]["id"], "X1");
        let created = x1["recorded_contradiction"]["created_at"].clone();
        let bad = strict_verify(&dir);
        assert!(bad["violations"].to_string().contains("contradiction X1 between C1 and C2 is still open"), "{bad}");

        assert_eq!(
            run(&args(&[
                "record-contradiction", "--dir", dir.to_str().unwrap(), "--id", "X1", "--claim-a", "C1", "--claim-b", "C2",
                "--summary", "Cofactored vs cofactorless", "--status", "resolved", "--resolution",
                "Repo uses the cofactored equation, which RFC 8032 permits", "--json",
            ])),
            ExitCode::SUCCESS
        );
        let (_, _, ledger) = load_research_ledger(Some(&dir), None, None).unwrap();
        assert_eq!(ledger.contradictions.len(), 1);
        assert_eq!(json!(ledger.contradictions[0].created_at), created);
        let ok = strict_verify(&dir);
        assert_eq!(ok["ok"], true, "{ok}");
    }

    #[test]
    fn curate_claim_segregates_discarded_and_refuted_evidence() {
        let (_repo, dir) = torsion_ledger("gap-curate", &[]);
        record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "Legacy verifier accepts small-order keys",
            "code-verified",
            "src/torsion.rs:2",
            "Checked source code for a small-order bypass regression",
            "refuted",
            "",
        )
        .unwrap();
        record_research_claim(
            Some(&dir),
            None,
            None,
            "C3",
            "Vendor blog says verification is fast",
            "docs-only",
            "https://blog.example.com/fast",
            "Checked benchmark methodology and sample size",
            "survived",
            "",
        )
        .unwrap();
        assert!(curate_research_claim(Some(&dir), None, None, "C9", "curated", None).is_err());
        assert!(curate_research_claim(Some(&dir), None, None, "C3", "trash", None).is_err());
        assert!(curate_research_claim(Some(&dir), None, None, "C3", "", None).is_err());
        let tags = vec!["perf".to_string(), "Perf".to_string(), "vendor".to_string()];
        let cur = curate_research_claim(Some(&dir), None, None, "C3", "discarded", Some(&tags)).unwrap();
        assert_eq!(cur["curated_claim"]["tags"], json!(["perf", "vendor"]));
        assert_eq!(
            run(&args(&["curate-claim", "--dir", dir.to_str().unwrap(), "--id", "C1", "--status", "curated", "--tags", "core"])),
            ExitCode::SUCCESS
        );

        let v = verify_research_ledger(Some(&dir), None, None, true, false, Some(Path::new(""))).unwrap();
        assert_eq!(v["ok"], true, "{v}");
        let md = v["markdown"].as_str().unwrap();
        let active_start = md.find("## Verified Claims & Disconfirmation Receipts").unwrap();
        let appendix = md.find("## Refuted / Discarded Evidence").expect("appendix rendered");
        let active = &md[active_start..appendix];
        assert!(active.contains("**C1** [code-verified / survived / curated / support high"), "{active}");
        assert!(!active.contains("**C2**") && !active.contains("**C3**"), "{active}");
        assert!(md[appendix..].contains("**C2** [code-verified / refuted / raw]"));
        assert!(md[appendix..].contains("**C3** [docs-only / survived / discarded]"));
        let references = &md[md.find("## References").unwrap()..];
        assert!(!references.contains("blog.example.com"), "discarded receipt must not be canonical");
        let refs = canonical_references(&load_research_ledger(Some(&dir), None, None).unwrap().2);
        assert_eq!(refs, vec!["src/torsion.rs:1-5", "rfc:8032", "src/torsion.rs:2"]);
    }

    #[test]
    fn check_citations_ignores_code_flags_drift_and_repairs_idempotently() {
        let (repo, dir) = torsion_ledger("gap-citations", &[]);
        let report = repo.0.join("docs/brief.md");
        fs::create_dir_all(report.parent().unwrap()).unwrap();
        let original = "# Brief\n\nTorsion check is enforced [1] and spec-backed [2].\n\n```rust\nlet x = arr[99];\n```\n\n\
Inline code `v[42]` is ignored.\n\n~~~\n[77]\n~~~\n\nBogus citation [99].\n\n## Sources and Methods\n\nWe read code.\n\n\
## Sources\n\n1. https://evil.example.com/fake\n2. `rfc:8032`\n";
        fs::write(&report, original).unwrap();

        let audit = check_research_citations(Some(&dir), None, None, &report, false).unwrap();
        assert_eq!(audit["inline_refs"], json!([1, 2, 99]));
        assert_eq!(audit["invalid_inline"], json!([99]));
        assert_eq!(audit["has_references_section"], true);
        assert_eq!(audit["llm_ref_entries"], 2);
        assert_eq!(audit["unmatched_refs"], 1);
        assert_eq!(audit["unmatched"][0]["target"], "https://evil.example.com/fake");
        assert_eq!(audit["uncited_canonical"], json!([{"n": 3, "ref": "src/torsion.rs:2"}]));
        assert_eq!(audit["ok"], false);
        let report_s = report.to_string_lossy().into_owned();
        assert_eq!(
            run(&args(&["check-citations", "--dir", dir.to_str().unwrap(), "--file", &report_s, "--strict"])),
            ExitCode::from(1)
        );
        assert_eq!(
            run(&args(&["check-citations", "--dir", dir.to_str().unwrap(), "--file", &report_s, "--json"])),
            ExitCode::SUCCESS
        );
        assert_eq!(fs::read_to_string(&report).unwrap(), original, "audit without --repair must not write");

        let fixed = check_research_citations(Some(&dir), None, None, &report, true).unwrap();
        assert_eq!(fixed["changed"], true);
        assert_eq!(fixed["pre_repair"]["unmatched_refs"], 1);
        assert_eq!(fixed["unmatched_refs"], 0);
        assert_eq!(fixed["invalid_inline"], json!([99]));
        let once = fs::read_to_string(&report).unwrap();
        assert!(once.contains("## Sources and Methods\n\nWe read code."));
        assert!(once.contains("## References\n\n- [1] `src/torsion.rs:1-5`\n- [2] `rfc:8032`\n- [3] `src/torsion.rs:2`\n"));
        assert!(!once.contains("evil.example.com") && !once.contains("\n## Sources\n"));
        let again = check_research_citations(Some(&dir), None, None, &report, true).unwrap();
        assert_eq!(again["changed"], false);
        assert_eq!(fs::read_to_string(&report).unwrap(), once);

        let bare = repo.0.join("docs/bare.md");
        fs::write(&bare, "# Bare\n\nClaim [1].\n\n\n").unwrap();
        check_research_citations(Some(&dir), None, None, &bare, true).unwrap();
        let first = fs::read_to_string(&bare).unwrap();
        assert!(first.starts_with("# Bare\n\nClaim [1].\n\n## References\n\n- [1]"), "{first}");
        check_research_citations(Some(&dir), None, None, &bare, true).unwrap();
        assert_eq!(fs::read_to_string(&bare).unwrap(), first);

        assert!(check_research_citations(Some(&dir), None, None, Path::new("../outside.md"), false)
            .unwrap_err()
            .contains("escapes root"));

        let rendered = verify_research_ledger(Some(&dir), None, None, true, false, Some(Path::new(""))).unwrap();
        let brief = PathBuf::from(rendered["rendered_path"].as_str().unwrap());
        let self_check = check_research_citations(Some(&dir), None, None, &brief, false).unwrap();
        assert_eq!(self_check["ok"], true, "{self_check}");
        assert_eq!(self_check["uncited_canonical"], json!([]));
        assert_eq!(self_check["llm_ref_entries"], 3);
    }

    #[test]
    fn status_digest_reports_readiness_blockers_and_appends_audit_log() {
        let scope = vec!["Ed25519".to_string(), "libsodium".to_string(), "ed25519".to_string()];
        let (_repo, dir) = torsion_ledger("gap-status", &scope);
        let s0 = research_status(Some(&dir), None, None).unwrap();
        assert_eq!(s0["scope_entities"], json!(["Ed25519", "libsodium"]));
        assert_eq!(s0["uncovered_scope_entities"], json!(["libsodium"]));
        assert_eq!(s0["ready"], false);
        assert_eq!(s0["blockers"], json!(["uncovered scope entities: libsodium"]));
        assert_eq!(s0["claims"]["by_tier"]["code-verified"], 1);
        assert!(s0["claims"]["local_support_avg"].as_f64().unwrap() >= HIGH_SUPPORT_FLOOR);
        assert_eq!(s0["questions"]["coverage_floor_ok"], true);
        assert_eq!(s0["gaps"], json!({"P0": 0, "P1": 1, "P2": 0}));

        record_research_gap(
            Some(&dir),
            None,
            None,
            "G2",
            "Match libsodium crypto_sign_verify_detached small-order rejection",
            "https://doc.libsodium.org/public-key_cryptography/public-key_signatures",
            "partial",
            "src/torsion.rs:4",
            "P0",
            "Port the libsodium blocklist check",
        )
        .unwrap();
        let t = LedgerTarget { dir: Some(&dir), root: None, slug: None };
        add_research_question(t, "", "Does libsodium reject non-canonical R?", "high", "", false).unwrap();
        add_research_question(t, "", "What is the batch verification throughput?", "low", "", false).unwrap();
        let s1 = research_status(Some(&dir), None, None).unwrap();
        assert_eq!(s1["uncovered_scope_entities"], json!([]));
        assert_eq!(s1["questions"]["high_open"], 1);
        assert_eq!(s1["questions"]["next_question"]["id"], "Q1");
        assert_eq!(s1["questions"]["coverage_floor_ok"], false);
        assert_eq!(s1["ready"], false);
        assert!(s1["blockers"].to_string().contains("high-priority question(s) still open: Q1"));

        update_research_question(t, "Q1", "resolved", "", None).unwrap();
        let s2 = research_status(Some(&dir), None, None).unwrap();
        assert_eq!(s2["ready"], true, "{s2}");
        assert_eq!(s2["questions"]["closed_ratio"], 0.5);
        assert_eq!(s2["questions"]["next_question"]["id"], "Q2");
        let md = verify_research_ledger(Some(&dir), None, None, true, false, Some(Path::new(""))).unwrap();
        let md = md["markdown"].as_str().unwrap();
        assert!(md.find("| `G2` | `P0` |").unwrap() < md.find("| `G1` | `P1` |").unwrap());
        assert!(md.contains("## Question Bank & Coverage"));

        assert_eq!(run(&args(&["status", "--dir", dir.to_str().unwrap(), "--json"])), ExitCode::SUCCESS);
        assert_eq!(run(&args(&["status", "--dir", dir.to_str().unwrap(), "--bogus"])), ExitCode::from(2));

        let audit = fs::read_to_string(dir.join("audit.jsonl")).unwrap();
        let events: Vec<String> = audit
            .lines()
            .map(|l| {
                let v: Value = serde_json::from_str(l).unwrap();
                assert!(v["ts"].is_string() && v["slug"] == "torsion" && v.get("detail").is_some());
                v["event"].as_str().unwrap().to_string()
            })
            .collect();
        assert_eq!(
            events,
            [
                "init-research",
                "record-claim",
                "record-gap",
                "record-gap",
                "add-question",
                "add-question",
                "update-question",
                "verify-research",
            ]
        );

        let self_cite = record_research_claim(
            Some(&dir),
            None,
            None,
            "C-SELF",
            "Self citing report text should be rejected",
            "code-verified",
            ".scratch/research/torsion/report.md:1",
            "Checked source code lines for self-citation loopholes",
            "survived",
            "",
        );
        assert!(self_cite.is_err(), "self-citing ledger dir must be rejected");

        let num_only = score_claim_support("Zebra quantum flurbo frobnicates 2", "fn main() { let x = 2; }");
        assert_eq!(num_only.matched_terms, 0);
        assert_eq!(num_only.score, 0.0);

        let swapped_path = dir.parent().unwrap().parent().unwrap().join("swapped.md");
        fs::write(
            &swapped_path,
            "# Swapped\n\nDouble ``q ` w`` span then RFC [1] and torsion [2].\n\n## References\n\n[1] `rfc:8032`\n[2] `src/torsion.rs:1-5`\n",
        )
        .unwrap();
        let rep = check_research_citations(Some(&dir), None, None, &swapped_path, true).unwrap();
        assert_eq!(rep["ok"], true);
        let fixed_body = fs::read_to_string(&swapped_path).unwrap();
        assert!(
            fixed_body.contains("Double ``q ` w`` span then RFC [2] and torsion [1]."),
            "expected multi-backtick remapped inline refs, got:\n{fixed_body}"
        );

        let hallucinated_path = dir.parent().unwrap().parent().unwrap().join("hallucinated.md");
        fs::write(
            &hallucinated_path,
            "# Hallucinated\n\nClaim [1] and phantom [2].\n\n## References\n\n[1] `src/torsion.rs:1-5`\n[2] https://example.com/hallucinated\n",
        )
        .unwrap();
        let hall = check_research_citations(Some(&dir), None, None, &hallucinated_path, true).unwrap();
        assert_eq!(hall["ok"], false, "hallucinated reference must not silently pass repair: {hall}");
        assert_eq!(hall["hallucinated_refs"].as_array().unwrap().len(), 1);
        assert_eq!(run(&["init-research".into(), "--help".into()]), ExitCode::SUCCESS);

        curate_research_claim(Some(&dir), None, None, "C1", "discarded", None).unwrap();
        let no_active = strict_verify(&dir);
        assert_eq!(no_active["ok"], false);
        assert!(
            no_active["violations"].to_string().contains("zero active claims"),
            "expected zero active claims violation, got {no_active}"
        );
    }
}
