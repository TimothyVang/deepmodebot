use crate::util::{json_escape, parallel_map, walk_files};
use dmb_core::paths::{atomic_write_text, inside, real_path};
use dmb_core::time::now_iso8601;
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;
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
    let mut out = String::with_capacity(line.len());
    let mut quote: Option<u8> = None;
    let mut i = 0;
    while i < bytes.len() {
        let b = bytes[i];
        if let Some(q) = quote {
            if b == b'\\' && i + 1 < bytes.len() {
                if keep_strings {
                    out.push(b as char);
                    out.push(bytes[i + 1] as char);
                } else {
                    out.push_str("  ");
                }
                i += 2;
                continue;
            }
            if b == q {
                out.push(b as char);
                quote = None;
            } else if keep_strings {
                out.push(b as char);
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
            if let Some(end) = line[i + 2..].find("*/") {
                for _ in 0..(end + 4) {
                    out.push(' ');
                }
                i += end + 4;
                continue;
            }
            break;
        }
        if b == b'\'' || b == b'"' || b == b'`' {
            quote = Some(b);
            out.push(b as char);
            i += 1;
            continue;
        }
        out.push(b as char);
        i += 1;
    }
    out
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

fn check_cross_lang_parity(root: &Path, out: &mut Vec<GapFinding>) {
    let perf_py = root.join("plugins/deepmodebot/skills/deepmodebot/assets/perf-audit/perf_audit.py");
    let perf_rs = root.join("native/dmb-gate/src/perf.rs");
    if let (Ok(py_txt), Ok(rs_txt)) = (fs::read_to_string(&perf_py), fs::read_to_string(&perf_rs)) {
        for rule in [
            "db-n-plus-one-loop",
            "async-await-in-loop",
            "py-sync-in-async",
            "http-missing-timeout",
            "db-offset-pagination",
            "db-pool-per-request",
        ] {
            if py_txt.contains(rule) && !rs_txt.contains(rule) {
                out.push(GapFinding {
                    severity: "P1",
                    rule: "cross-lang-gate-drift",
                    file: "native/dmb-gate/src/perf.rs".to_string(),
                    line: 1,
                    message: format!(
                        "Rule `{}` exists in perf_audit.py but is missing in native/dmb-gate/src/perf.rs.",
                        rule
                    ),
                    fix: "Implement 1:1 rule parity across Python and Rust gates.".to_string(),
                });
            }
        }
    }

    let ui_py = root.join("plugins/deepmodebot/skills/frontend-ui/scripts/ui_audit.py");
    let ui_rs = root.join("native/dmb-gate/src/ui.rs");
    if let (Ok(py_txt), Ok(rs_txt)) = (fs::read_to_string(&ui_py), fs::read_to_string(&ui_rs)) {
        let pairs = [
            ("no-transition-all", "ui-transition-all"),
            ("no-layout-transition", "ui-layout-transition"),
            ("no-scale-zero-entry", "ui-scale-zero"),
            ("no-ease-in-ui", "ui-ease-in"),
            ("checkbox-not-circular", "ui-circular-checkbox"),
            ("icon-button-label", "ui-icon-button-unlabeled"),
            ("no-pure-black-surface", "ui-pure-black-surface"),
            ("no-100vw-overflow", "ui-100vw-overflow"),
            ("sticky-overflow-x-hidden", "ui-sticky-overflow-x-hidden"),
            ("no-zoom-disable", "ui-no-zoom-disable"),
            ("no-paste-block", "ui-no-paste-block"),
            ("no-fake-live-pulse", "ui-fake-live-pulse"),
            ("no-ai-slop-copy", "ui-ai-slop-copy"),
            ("no-gradient-text-slop", "ui-gradient-text-slop"),
            ("no-purple-slop-glow", "ui-purple-slop-glow"),
            ("no-cursor-none", "ui-cursor-none"),
            ("no-heavy-blur", "ui-heavy-blur"),
            ("no-keyframe-css-var", "ui-keyframe-css-var"),
            ("no-nonpassive-scroll", "ui-nonpassive-scroll"),
            ("no-clickable-div", "ui-clickable-div"),
            ("no-will-change-overuse", "ui-will-change-overuse"),
            ("no-scrolltrigger-killall", "ui-scrolltrigger-killall"),
            ("no-generic-inter-only", "ui-generic-inter-only"),
            ("no-raw-hex-soup", "ui-raw-hex-soup"),
            ("no-uniform-fade-up-spam", "ui-uniform-fade-up-spam"),
        ];
        for (py_r, rs_r) in pairs {
            if py_txt.contains(py_r) && !rs_txt.contains(rs_r) {
                out.push(GapFinding {
                    severity: "P1",
                    rule: "cross-lang-gate-drift",
                    file: "native/dmb-gate/src/ui.rs".to_string(),
                    line: 1,
                    message: format!(
                        "Blocking UI rule `{}` in ui_audit.py has no Rust counterpart in native/dmb-gate/src/ui.rs.",
                        py_r
                    ),
                    fix: "Add matching rule coverage in native/dmb-gate/src/ui.rs.".to_string(),
                });
            }
        }
    }

    let reward_py = root.join("plugins/deepmodebot/skills/deepmodebot/assets/reward-guard/reward_guard.py");
    let reward_rs = root.join("native/dmb-gate/src/reward.rs");
    if let (Ok(py_txt), Ok(rs_txt)) = (fs::read_to_string(&reward_py), fs::read_to_string(&reward_rs)) {
        for rule in [
            "reward-hack-threshold-zero",
            "reward-hack-assertion-weakened",
            "reward-hack-test-skip",
            "reward-hack-primitive-standin",
            "reward-hack-hardcoded-pass",
            "reward-hack-contract-tampered",
        ] {
            if py_txt.contains(rule) && !rs_txt.contains(rule) {
                out.push(GapFinding {
                    severity: "P1",
                    rule: "cross-lang-gate-drift",
                    file: "native/dmb-gate/src/reward.rs".to_string(),
                    line: 1,
                    message: format!(
                        "Reward-guard rule `{}` exists in reward_guard.py but is missing in native/dmb-gate/src/reward.rs.",
                        rule
                    ),
                    fix: "Keep reward_guard.py and native/dmb-gate/src/reward.rs rule sets identical.".to_string(),
                });
            }
        }
    }
}

pub fn scan_repo_gaps(root: &Path) -> (usize, Vec<GapFinding>) {
    let has_plugins = root.join("plugins").is_dir();
    let files: Vec<PathBuf> = walk_files(root, None, crate::util::SKIP_DIRS);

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
    let entries: Vec<(String, String)> = all_texts
        .iter()
        .map(|(k, v)| (k.clone(), v.clone()))
        .collect();

    let per_file = parallel_map(&entries, |(rel, txt)| {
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
    check_cross_lang_parity(root, &mut findings);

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
            r"(?i)\b(?:issues?|bugs?|changelog|breaking|cve|advisor(?:y|ies)|source|code|line|repro|cmd:|test|benchmark|edge|limit|timeout|race|contradict|mismatch|falsif|counterexample|fail|regression|retract\w*|errat\w*|corrigendum|replicat\w*|sample\s+size|p-value|confound\w*|preprint|peer[- ]review\w*|methodolog\w*|ablation|meta[- ]analys\w*|rct|randomiz\w*|conflict|cohort|bias|generaliz\w*|effect\s+size|terminated|withdrawn)\b",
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

fn verify_local_or_external_receipt(receipt: &str, root: &Path) -> Result<&'static str, String> {
    let r = receipt.trim();
    if r.is_empty() {
        return Err("empty receipt".to_string());
    }
    if let Some(kind) = classify_structured_receipt(r) {
        return Ok(kind);
    }
    if let Some(rest) = r.strip_prefix("https://").or_else(|| r.strip_prefix("http://")) {
        if rest.is_empty() || rest.contains(char::is_whitespace) || !rest.contains('.') && !rest.starts_with("localhost") {
            return Err(format!("malformed URL receipt: {receipt}"));
        }
        return Ok("url");
    }
    if r.starts_with("cmd:") && r.len() > 6 {
        return Ok("command");
    }
    if let Some(rest) = r.strip_prefix("scan:").or_else(|| r.strip_prefix("missing:")) {
        if !rest.trim().is_empty() {
            return Ok("scan-state");
        }
    }
    if let Some((left, right)) = r.split_once(':') {
        if left.contains('@') && !left.starts_with('/') && !right.trim().is_empty() {
            return Ok("versioned-source");
        }
    }
    let (path_part, line_part) = match r.split_once(':') {
        Some((p, rest)) if p.len() > 1 => {
            let line_tok = rest.split(':').next().unwrap_or("").split('-').next().unwrap_or("").trim();
            (p.trim(), line_tok)
        }
        _ => (r, ""),
    };
    let safe_root = real_path(root);
    let cand = real_path(&safe_root.join(path_part));
    if !inside(&cand, &safe_root) {
        return Err(format!("receipt path escapes root: {receipt}"));
    }
    if !cand.exists() {
        return Err(format!("receipt path does not exist on disk: {path_part}"));
    }
    if !line_part.is_empty() && line_part.bytes().all(|b| b.is_ascii_digit()) && cand.is_file() {
        let line_no = line_part.parse::<usize>().unwrap_or(0);
        let total = fs::read_to_string(&cand)
            .map(|s| s.lines().count())
            .unwrap_or(0);
        if line_no < 1 || (total > 0 && line_no > total) {
            return Err(format!(
                "receipt line {line_no} out of range (1..{total}) in {path_part}"
            ));
        }
    }
    Ok("local-file")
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
    let has_code_files = !walk_files(&safe_root, Some(CODE_EXTS), crate::util::SKIP_DIRS).is_empty();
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
    let ledger = ResearchLedger {
        schema_version: 1,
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
    };
    save_research_ledger(&ledger_path, &ledger)?;
    Ok(json!({
        "ok": true,
        "slug": slug,
        "dir": out_dir.to_string_lossy(),
        "ledger_path": ledger_path.to_string_lossy(),
        "repo_gap_counts": {"P0": p0, "P1": p1, "P2": p2},
    }))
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
    if !EVIDENCE_TIERS.contains(&evidence_tier) {
        return Err(format!(
            "invalid --evidence-tier {evidence_tier:?} (expected one of {EVIDENCE_TIERS:?})"
        ));
    }
    if !DISCONFIRM_RESULTS.contains(&disconfirmation_result) {
        return Err(format!(
            "invalid --disconfirmation-result {disconfirmation_result:?} (expected one of {DISCONFIRM_RESULTS:?})"
        ));
    }
    let cid = claim_id.trim();
    if cid.is_empty() || claim.trim().is_empty() {
        return Err("record-claim requires non-empty --id and --claim".to_string());
    }
    let (safe_root, ledger_path, mut ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    let receipt_kind = verify_local_or_external_receipt(primary_receipt, &safe_root)
        .map_err(|e| format!("invalid primary receipt for {cid}: {e}"))?;
    let probe = disconfirmation_probe.trim();
    if probe.len() < 15 || trivial_probe_re().is_match(probe) {
        return Err(format!(
            "disconfirmation_probe for {cid} is too shallow; record the exact issue/code/repro/limit probe run"
        ));
    }
    let effective_caveat = if caveat.trim().is_empty() && evidence_tier == "docs-only" {
        "docs-claimed only; not yet corroborated against source code or runtime probe".to_string()
    } else if caveat.trim().is_empty() && evidence_tier == "preprint" {
        "preprint only; not yet peer-reviewed or independently replicated".to_string()
    } else {
        caveat.trim().to_string()
    };
    let entry = ResearchClaim {
        id: cid.to_string(),
        claim: claim.trim().to_string(),
        evidence_tier: evidence_tier.to_string(),
        primary_receipt: primary_receipt.trim().to_string(),
        receipt_kind: receipt_kind.to_string(),
        disconfirmation_probe: probe.to_string(),
        disconfirmation_result: disconfirmation_result.to_string(),
        caveat: effective_caveat,
    };
    ledger.claims.retain(|c| c.id != entry.id);
    ledger.claims.push(entry.clone());
    let total = ledger.claims.len();
    save_research_ledger(&ledger_path, &ledger)?;
    Ok(json!({
        "ok": true,
        "recorded_claim": entry,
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
    Ok(json!({
        "ok": true,
        "recorded_gap": entry,
        "total_gaps": total,
    }))
}

fn escape_md_cell(s: &str) -> String {
    s.replace('|', "\\|").replace(['\r', '\n'], " ")
}

pub fn render_research_markdown(ledger: &ResearchLedger) -> String {
    let mut lines = vec![
        format!("# Research & Gap Brief: {}", ledger.question),
        String::new(),
        format!("As-of: `{}` | Slug: `{}`", ledger.as_of, ledger.slug),
        String::new(),
        "## Verified Claims & Disconfirmation Receipts".to_string(),
        String::new(),
    ];
    for c in &ledger.claims {
        let badge = format!("[{} / {}]", c.evidence_tier, c.disconfirmation_result);
        let cav = if c.caveat.is_empty() {
            String::new()
        } else {
            format!(" (Bound: {})", c.caveat)
        };
        lines.push(format!(
            "- **{}** {}: {} — Source: `{}`; Disconfirmation probe: {}{}",
            c.id, badge, c.claim, c.primary_receipt, c.disconfirmation_probe, cav
        ));
    }
    lines.extend([
        String::new(),
        "## SOTA vs Target-Repo Differential Gap Matrix".to_string(),
        String::new(),
        "| ID | Priority | Capability / Invariant | Upstream Source | Repo State | Repo Evidence | Actionable Leverage |".to_string(),
        "| :--- | :--- | :--- | :--- | :--- | :--- | :--- |".to_string(),
    ]);
    for g in &ledger.gaps {
        lines.push(format!(
            "| `{}` | `{}` | {} | `{}` | `{}` | `{}` | {} |",
            escape_md_cell(&g.id),
            escape_md_cell(&g.priority),
            escape_md_cell(&g.capability),
            escape_md_cell(&g.source_ref),
            escape_md_cell(&g.repo_state),
            escape_md_cell(&g.repo_evidence),
            escape_md_cell(&g.leverage),
        ));
    }
    let files_checked = ledger
        .repo_gap_baseline
        .get("files_checked")
        .and_then(Value::as_u64)
        .unwrap_or(0);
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

fn validate_research_claims(
    ledger: &ResearchLedger,
    safe_root: &Path,
    strict: bool,
    violations: &mut Vec<String>,
) {
    if ledger.claims.is_empty() {
        violations.push("zero claims recorded; record at least one primary-sourced claim".to_string());
        return;
    }
    let mut has_adversarial_probe = false;
    let mut has_non_docs_claim = false;
    for c in &ledger.claims {
        let tier = c.evidence_tier.as_str();
        if !EVIDENCE_TIERS.contains(&tier) {
            violations.push(format!("claim {}: invalid evidence_tier {:?}", c.id, tier));
        }
        if matches!(tier, "code-verified" | "peer-reviewed" | "spec-rfc" | "measured") {
            has_non_docs_claim = true;
        }
        if let Err(msg) = verify_local_or_external_receipt(&c.primary_receipt, safe_root) {
            violations.push(format!("claim {}: {msg}", c.id));
        }
        let probe = c.disconfirmation_probe.trim();
        if probe.len() < 15 || trivial_probe_re().is_match(probe) {
            violations.push(format!("claim {}: missing substantive disconfirmation_probe", c.id));
        }
        if adversarial_signal_re().is_match(probe)
            || matches!(c.disconfirmation_result.as_str(), "qualified" | "refuted")
        {
            has_adversarial_probe = true;
        }
        if !DISCONFIRM_RESULTS.contains(&c.disconfirmation_result.as_str()) {
            violations.push(format!(
                "claim {}: invalid disconfirmation_result {:?}",
                c.id, c.disconfirmation_result
            ));
        }
        if c.disconfirmation_result == "qualified" && c.caveat.trim().is_empty() {
            violations.push(format!("claim {}: qualified claim requires a non-empty caveat", c.id));
        }
        if matches!(tier, "preprint" | "docs-only" | "unverified") && universal_claim_re().is_match(&c.claim) {
            violations.push(format!(
                "claim {}: universal guarantee language is forbidden on `{tier}` evidence",
                c.id
            ));
        }
    }
    if !has_adversarial_probe {
        violations.push(
            "no adversarial disconfirmation signal found across probes (check issues, source code, changelogs, CVEs, retractions, replication, or runtime repro)".to_string(),
        );
    }
    if strict && !has_non_docs_claim {
        violations.push(
            "strict mode requires at least one claim corroborated at `code-verified`, `peer-reviewed`, `spec-rfc`, or `measured` tier (never 100% docs-only/preprint)".to_string(),
        );
    }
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

pub fn verify_research_ledger(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    strict: bool,
    require_gap_matrix: bool,
    render_out: Option<&Path>,
) -> Result<Value, String> {
    let (safe_root, ledger_path, ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    let mut violations = Vec::new();
    validate_research_claims(&ledger, &safe_root, strict, &mut violations);
    validate_research_gaps(&ledger, &safe_root, require_gap_matrix, &mut violations);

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
    Ok(json!({
        "ok": ok,
        "status": status,
        "claims_count": ledger.claims.len(),
        "gaps_count": ledger.gaps.len(),
        "violations": violations,
        "rendered_path": rendered_path,
        "markdown": rendered_markdown,
    }))
}

fn run_init_research(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut slug = String::new();
    let mut question = String::new();
    let mut sources = String::new();
    let mut force = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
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
    match init_research_ledger(&root, &slug, &question, &src_list, force) {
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
    let mut dir: Option<PathBuf> = None;
    let mut root: Option<PathBuf> = None;
    let mut slug: Option<String> = None;
    let mut id = String::new();
    let mut claim = String::new();
    let mut tier = String::new();
    let mut receipt = String::new();
    let mut probe = String::new();
    let mut result = String::new();
    let mut caveat = String::new();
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
            "--claim" if i + 1 < args.len() => {
                claim = args[i + 1].clone();
                i += 2;
            }
            "--evidence-tier" if i + 1 < args.len() => {
                tier = args[i + 1].clone();
                i += 2;
            }
            "--primary-receipt" if i + 1 < args.len() => {
                receipt = args[i + 1].clone();
                i += 2;
            }
            "--disconfirmation-probe" if i + 1 < args.len() => {
                probe = args[i + 1].clone();
                i += 2;
            }
            "--disconfirmation-result" if i + 1 < args.len() => {
                result = args[i + 1].clone();
                i += 2;
            }
            "--caveat" if i + 1 < args.len() => {
                caveat = args[i + 1].clone();
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            other => {
                eprintln!("dmb-gate gap record-claim error: unknown argument `{other}`");
                return ExitCode::from(2);
            }
        }
    }
    match record_research_claim(
        dir.as_deref(),
        root.as_deref(),
        slug.as_deref(),
        &id,
        &claim,
        &tier,
        &receipt,
        &probe,
        &result,
        &caveat,
    ) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_else(|_| "{}".into()));
            } else {
                println!(
                    "recorded claim {} ({} total)",
                    id,
                    res.get("total_claims").and_then(Value::as_u64).unwrap_or(0)
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("dmb-gate gap record-claim error: {e}");
            ExitCode::from(1)
        }
    }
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

fn run_verify_research(args: &[String]) -> ExitCode {
    let mut dir: Option<PathBuf> = None;
    let mut root: Option<PathBuf> = None;
    let mut slug: Option<String> = None;
    let mut strict = false;
    let mut require_gap_matrix = false;
    let mut render_out: Option<PathBuf> = None;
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
            "--strict" => {
                strict = true;
                i += 1;
            }
            "--require-gap-matrix" => {
                require_gap_matrix = true;
                i += 1;
            }
            "--render" => {
                if i + 1 < args.len() && !args[i + 1].starts_with('-') {
                    render_out = Some(PathBuf::from(&args[i + 1]));
                    i += 2;
                } else {
                    render_out = Some(PathBuf::new());
                    i += 1;
                }
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            other => {
                eprintln!("dmb-gate gap verify-research error: unknown argument `{other}`");
                return ExitCode::from(2);
            }
        }
    }
    match verify_research_ledger(
        dir.as_deref(),
        root.as_deref(),
        slug.as_deref(),
        strict,
        require_gap_matrix,
        render_out.as_deref(),
    ) {
        Ok(res) => {
            let ok = res.get("ok").and_then(Value::as_bool).unwrap_or(false);
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_else(|_| "{}".into()));
            } else {
                println!(
                    "research-verify [{}]: claims={}, gaps={}",
                    res.get("status").and_then(Value::as_str).unwrap_or("NEEDS_WORK"),
                    res.get("claims_count").and_then(Value::as_u64).unwrap_or(0),
                    res.get("gaps_count").and_then(Value::as_u64).unwrap_or(0),
                );
                if let Some(arr) = res.get("violations").and_then(Value::as_array) {
                    for v in arr {
                        if let Some(s) = v.as_str() {
                            println!("  VIOLATION: {s}");
                        }
                    }
                }
                if let Some(rp) = res.get("rendered_path").and_then(Value::as_str) {
                    println!("  rendered: {rp}");
                }
            }
            if ok {
                ExitCode::SUCCESS
            } else {
                ExitCode::from(1)
            }
        }
        Err(e) => {
            eprintln!("dmb-gate gap verify-research error: {e}");
            ExitCode::from(1)
        }
    }
}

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

    let root = fs::canonicalize(&root).unwrap_or(root);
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

pub fn run(args: &[String]) -> ExitCode {
    match args.first().map(String::as_str) {
        None => run_scan(&[]),
        Some("scan") => run_scan(&args[1..]),
        Some("init-research") => run_init_research(&args[1..]),
        Some("record-claim") => run_record_claim(&args[1..]),
        Some("record-gap") => run_record_gap(&args[1..]),
        Some("verify-research") => run_verify_research(&args[1..]),
        Some("-h" | "--help" | "help") => {
            println!("usage: dmb-gate gap <scan|init-research|record-claim|record-gap|verify-research> [options]");
            ExitCode::SUCCESS
        }
        Some(first) if first.starts_with('-') => run_scan(args),
        Some(other) => {
            eprintln!(
                "dmb-gate gap error: unknown subcommand `{other}` (expected scan|init-research|record-claim|record-gap|verify-research)"
            );
            ExitCode::from(2)
        }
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
        let repo = crate::tests::TestRepo::new("gap-research-ledger");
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
        let repo = crate::tests::TestRepo::new("gap-research-scholarly");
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
}
