use dmb_gate_base::util::{glob_match, json_escape, normalize_rel, sha256_hex};
use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode};
use std::thread;
use std::time::Instant;

mod cache;
mod shared;
mod build_pool;
mod options;
mod scheduler;
mod receipt;
#[cfg(test)]
mod test_ci;

#[derive(Clone, Debug)]
pub struct Step {
    pub name: String,
    pub run: String,
    continue_on_error: bool,
    allow_zero_tests: bool,
}

#[derive(Clone, Debug)]
pub struct Job {
    pub needs: Vec<String>,
    pub inputs: Vec<String>,
    pub steps: Vec<Step>,
    allow_soft_fail: bool,
}

#[derive(Clone, Debug)]
pub struct Workflow {
    pub name: String,
    pub jobs: BTreeMap<String, Job>,
    allow_soft_fail: bool,
}

pub use receipt::require_full_for_merge;

fn unquote(s: &str) -> String {
    let t = s.trim();
    if t.len() >= 2 && ((t.starts_with('"') && t.ends_with('"')) || (t.starts_with('\'') && t.ends_with('\''))) {
        let inner = &t[1..t.len() - 1];
        if t.starts_with('"') {
            return inner.replace("\\\"", "\"").replace("\\\\", "\\");
        }
        return inner.to_string();
    }
    t.to_string()
}

fn strip_inline_yaml_comment(s: &str) -> &str {
    let bytes = s.as_bytes();
    let mut quote: Option<u8> = None;
    let mut i = 0;
    while i < bytes.len() {
        let b = bytes[i];
        if let Some(q) = quote {
            if b == b'\\' && q == b'"' && i + 1 < bytes.len() {
                i += 2;
                continue;
            }
            if b == q {
                quote = None;
            }
        } else if b == b'"' || b == b'\'' {
            quote = Some(b);
        } else if b == b'#' && (i == 0 || bytes[i - 1].is_ascii_whitespace()) {
            return s[..i].trim_end();
        }
        i += 1;
    }
    s.trim_end()
}

fn bool_field(line: &str, key: &str) -> Option<bool> {
    let (name, value) = line.split_once(':')?;
    (unquote(name) == key).then(|| {
        let value = strip_inline_yaml_comment(value);
        value.trim().eq_ignore_ascii_case("true")
    })
}

struct RunBlock {
    folded: bool,
    key_indent: usize,
    content_indent: Option<usize>,
    lines: Vec<String>,
}

fn block_scalar_folded(raw_val: &str) -> Option<bool> {
    let val = strip_inline_yaml_comment(raw_val).trim();
    match val {
        "|" | "|-" | "|+" => Some(false),
        ">" | ">-" | ">+" => Some(true),
        _ => None,
    }
}

fn finish_run_block(cur_step: &mut Option<Step>, run_block: &mut Option<RunBlock>) {
    let Some(blk) = run_block.take() else {
        return;
    };
    let Some(st) = cur_step.as_mut() else {
        return;
    };
    let mut lines = blk.lines;
    while lines.last().is_some_and(|l| l.is_empty()) {
        lines.pop();
    }
    st.run = if blk.folded {
        let mut out = String::new();
        let mut prev_empty = false;
        for line in lines {
            if line.is_empty() {
                if !out.is_empty() {
                    out.push('\n');
                    prev_empty = true;
                }
            } else {
                if !out.is_empty() && !prev_empty {
                    out.push(' ');
                }
                out.push_str(line.trim());
                prev_empty = false;
            }
        }
        out
    } else {
        lines.join("\n")
    };
}

fn apply_step_field(
    st: &mut Step,
    field: &str,
    key_indent: usize,
    run_block: &mut Option<RunBlock>,
) {
    if let Some(v) = field.strip_prefix("name:") {
        st.name = unquote(strip_inline_yaml_comment(v));
    } else if let Some(v) = field.strip_prefix("run:") {
        if let Some(folded) = block_scalar_folded(v) {
            *run_block = Some(RunBlock {
                folded,
                key_indent,
                content_indent: None,
                lines: Vec::new(),
            });
        } else {
            st.run = unquote(v);
        }
    } else if let Some(value) = bool_field(field, "continue-on-error") {
        st.continue_on_error = value;
    } else if let Some(value) = bool_field(field, "allow_zero_tests")
        .or_else(|| bool_field(field, "allow-zero-tests"))
    {
        st.allow_zero_tests = value;
    }
}

pub fn parse_ci_yaml(text: &str) -> Workflow {
    let mut wf_name = "local-ci".to_string();
    let mut allow_soft_fail = false;
    let mut jobs: BTreeMap<String, Job> = BTreeMap::new();
    let mut in_jobs = false;
    let mut cur_job: Option<String> = None;
    let mut section: &str = "";
    let mut cur_step: Option<Step> = None;
    let mut run_block: Option<RunBlock> = None;

    let flush_step = |jobs: &mut BTreeMap<String, Job>,
                      cur_job: &Option<String>,
                      cur_step: &mut Option<Step>,
                      run_block: &mut Option<RunBlock>| {
        finish_run_block(cur_step, run_block);
        if let (Some(jid), Some(st)) = (cur_job.as_ref(), cur_step.take()) {
            if let Some(j) = jobs.get_mut(jid) {
                j.steps.push(st);
            }
        }
    };

    for raw in text.lines() {
        let trimmed = raw.trim();
        let indent = raw.bytes().take_while(|b| *b == b' ' || *b == b'\t').count();
        if let Some(ref mut blk) = run_block {
            if trimmed.is_empty() {
                if blk.content_indent.is_some() {
                    blk.lines.push(String::new());
                }
                continue;
            }
            if indent > blk.key_indent {
                let c_indent = *blk.content_indent.get_or_insert(indent);
                let strip = c_indent.min(indent);
                blk.lines.push(raw[strip..].to_string());
                continue;
            }
            finish_run_block(&mut cur_step, &mut run_block);
        }
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }
        if indent == 0 {
            flush_step(&mut jobs, &cur_job, &mut cur_step, &mut run_block);
            if let Some(rest) = trimmed.strip_prefix("name:") {
                wf_name = unquote(strip_inline_yaml_comment(rest));
            } else if trimmed == "jobs:" {
                in_jobs = true;
            } else {
                in_jobs = false;
                if let Some(value) = bool_field(trimmed, "allow-soft-fail") {
                    allow_soft_fail = value;
                }
            }
            continue;
        }
        if !in_jobs {
            continue;
        }
        if indent == 2 && strip_inline_yaml_comment(trimmed).ends_with(':') {
            flush_step(&mut jobs, &cur_job, &mut cur_step, &mut run_block);
            let jid = strip_inline_yaml_comment(trimmed)
                .trim_end_matches(':')
                .trim()
                .to_string();
            jobs.insert(
                jid.clone(),
                Job {
                    needs: Vec::new(),
                    inputs: Vec::new(),
                    steps: Vec::new(),
                    allow_soft_fail: false,
                },
            );
            cur_job = Some(jid);
            section = "";
            continue;
        }
        let Some(jid) = cur_job.clone() else {
            continue;
        };
        if indent == 4 {
            flush_step(&mut jobs, &cur_job, &mut cur_step, &mut run_block);
            if let Some(rest) = trimmed.strip_prefix("needs:") {
                section = "needs";
                let r = strip_inline_yaml_comment(rest).trim();
                if r.starts_with('[') && r.ends_with(']') {
                    let inner = &r[1..r.len() - 1];
                    if let Some(j) = jobs.get_mut(&jid) {
                        for item in inner.split(',') {
                            let v = unquote(item);
                            if !v.is_empty() {
                                j.needs.push(v);
                            }
                        }
                    }
                } else if !r.is_empty() {
                    if let Some(j) = jobs.get_mut(&jid) {
                        j.needs.push(unquote(r));
                    }
                }
            } else if trimmed == "inputs:" {
                section = "inputs";
            } else if trimmed == "steps:" {
                section = "steps";
            } else {
                section = "";
                if let Some(value) = bool_field(trimmed, "allow-soft-fail") {
                    jobs.get_mut(&jid).expect("current job").allow_soft_fail = value;
                }
            }
            continue;
        }
        if section == "needs" && trimmed.starts_with("- ") {
            if let Some(j) = jobs.get_mut(&jid) {
                j.needs.push(unquote(strip_inline_yaml_comment(&trimmed[2..])));
            }
        } else if section == "inputs" && trimmed.starts_with("- ") {
            if let Some(j) = jobs.get_mut(&jid) {
                j.inputs.push(unquote(strip_inline_yaml_comment(&trimmed[2..])));
            }
        } else if section == "steps" {
            if let Some(rest) = trimmed.strip_prefix("- ") {
                flush_step(&mut jobs, &cur_job, &mut cur_step, &mut run_block);
                let mut st = Step {
                    name: String::new(),
                    run: String::new(),
                    continue_on_error: false,
                    allow_zero_tests: false,
                };
                apply_step_field(&mut st, rest, indent + 2, &mut run_block);
                cur_step = Some(st);
            } else if let Some(st) = cur_step.as_mut() {
                apply_step_field(st, trimmed, indent, &mut run_block);
            }
        }
    }
    flush_step(&mut jobs, &cur_job, &mut cur_step, &mut run_block);
    Workflow {
        name: wf_name,
        jobs,
        allow_soft_fail,
    }
}

pub fn validate_workflow(wf: &Workflow) -> Result<(), String> {
    if wf.jobs.is_empty() {
        return Err("missing non-empty `jobs` mapping".into());
    }
    for (id, job) in &wf.jobs {
        if job.steps.is_empty() || job.steps.iter().any(|step| step.run.is_empty()) {
            return Err(format!("job `{id}` has no steps or is missing a `run` command"));
        }
        if !wf.allow_soft_fail && !job.allow_soft_fail {
            if let Some(index) = job.steps.iter().position(|step| step.continue_on_error) {
                return Err(format!(
                    "job `{id}` step[{index}] uses `continue-on-error: true` without `allow-soft-fail: true`"
                ));
            }
        }
    }
    Ok(())
}

pub fn topo_waves(jobs: &BTreeMap<String, Job>) -> Result<Vec<Vec<String>>, String> {
    let mut indeg: HashMap<String, usize> = HashMap::new();
    let mut rev: HashMap<String, Vec<String>> = HashMap::new();
    for (id, j) in jobs {
        indeg.entry(id.clone()).or_insert(0);
        for dep in &j.needs {
            if !jobs.contains_key(dep) {
                return Err(format!("job `{}` needs unknown job `{}`", id, dep));
            }
            *indeg.entry(id.clone()).or_insert(0) += 1;
            rev.entry(dep.clone()).or_default().push(id.clone());
        }
    }
    let mut waves: Vec<Vec<String>> = Vec::new();
    let mut done = 0usize;
    loop {
        let mut ready: Vec<String> = indeg
            .iter()
            .filter_map(|(k, &v)| if v == 0 { Some(k.clone()) } else { None })
            .collect();
        ready.sort();
        if ready.is_empty() {
            break;
        }
        for r in &ready {
            indeg.remove(r);
            done += 1;
            if let Some(children) = rev.get(r) {
                for c in children {
                    if let Some(cnt) = indeg.get_mut(c) {
                        *cnt = cnt.saturating_sub(1);
                    }
                }
            }
        }
        waves.push(ready);
    }
    if done != jobs.len() {
        return Err("cyclic job dependency in ci.yml".to_string());
    }
    Ok(waves)
}

fn load_cache(path: &Path) -> BTreeMap<String, String> {
    let mut map = BTreeMap::new();
    let Ok(txt) = fs::read_to_string(path) else {
        return map;
    };
    for line in txt.lines() {
        if let Some((k, v)) = line.split_once('=') {
            map.insert(k.trim().to_string(), v.trim().to_string());
        }
    }
    map
}

fn save_cache(path: &Path, cache: &BTreeMap<String, String>) {
    if let Some(parent) = path.parent() {
        let _ = fs::create_dir_all(parent);
    }
    let mut out = String::new();
    for (k, v) in cache {
        out.push_str(k);
        out.push('=');
        out.push_str(v);
        out.push('\n');
    }
    let _ = fs::write(path, out);
}

const REPORTERS: [&str; 9] = ["pytest", "unittest", "node", "jest/vitest", "cargo", "go", "dotnet", "maven", "gradle"];
const RAN: u8 = 1;
const ZERO: u8 = 2;
const ERROR: u8 = 4;

fn test_runner(mut words: &[&str]) -> Option<&'static str> {
    let exe = loop {
        let word = words.first()?;
        let mut exe = word.rsplit(['/', '\\']).next()?.to_ascii_lowercase();
        for extension in [".exe", ".cmd", ".bat"] {
            if exe.ends_with(extension) {
                exe.truncate(exe.len() - extension.len());
            }
        }
        if word.contains('=') || matches!(exe.as_str(), "env" | "call" | "npx") {
            words = &words[1..];
        } else if (matches!(exe.as_str(), "uv" | "poetry" | "npm" | "pnpm" | "yarn")
            && words.get(1) == Some(&"exec")) || (matches!(exe.as_str(), "uv" | "poetry") && words.get(1) == Some(&"run"))
        {
            words = &words[2..];
        } else {
            break exe;
        }
    };
    let mut args = &words[1..];
    if exe == "py" || exe.strip_prefix("python").is_some_and(|suffix| suffix.is_empty() ||
        suffix.split('.').all(|s| !s.is_empty() && s.bytes().all(|b| b.is_ascii_digit())))
    {
        while let Some((&word, rest)) = args.split_first() {
            match word {
                "-m" => return match rest.first().copied() {
                    Some("pytest") => Some("pytest"),
                    Some("unittest") => Some("unittest"),
                    _ => None,
                },
                "-" | "--" | "-c" => break,
                "-W" | "-X" => args = rest.get(1..)?,
                _ if word.starts_with('-') => args = rest,
                _ => break,
            }
        }
        return None;
    }
    match exe.as_str() {
        "pytest" => Some("pytest"),
        "jest" | "vitest" => Some("jest/vitest"),
        "node" => {
            while let Some((&word, rest)) = args.split_first() {
                match word {
                    "--test" => return Some("node"),
                    "--" | "-" | "-e" | "--eval" | "-p" | "--print" => break,
                    "-r" | "--require" | "--import" | "--loader" | "--experimental-loader" | "-C"
                    | "--conditions" | "--test-reporter" | "--test-reporter-destination" | "--test-name-pattern" => {
                        args = rest.get(1..)?;
                    }
                    _ if word.starts_with('-') => args = rest,
                    _ => break,
                }
            }
            None
        }
        "npm" | "pnpm" | "yarn" => {
            while let Some((&word, rest)) = args.split_first() {
                if !word.starts_with('-') {
                    break;
                }
                args = if matches!(word, "--prefix" | "--filter" | "--dir" | "--cwd" | "-C" | "-w" | "--workspace") {
                    rest.get(1..)?
                } else {
                    rest
                };
            }
            args = args.strip_prefix(&["run"]).unwrap_or(args);
            matches!(args.first().copied(), Some("test" | "t")).then_some("package-manager")
        }
        "cargo" => {
            if args.first().is_some_and(|word| word.starts_with('+')) {
                args = &args[1..];
            }
            (args.first() == Some(&"test")).then_some("cargo")
        }
        "go" if args.first() == Some(&"test")
            || args.first() == Some(&"-C") && args.get(2) == Some(&"test") => Some("go"),
        "dotnet" if args.first() == Some(&"test") => Some("dotnet"),
        "mvn" | "mvnw" if args.contains(&"test") => Some("maven"),
        "gradle" | "gradlew" if args.iter().any(|word| word.rsplit(':').next() == Some("test")) => Some("gradle"),
        _ => None,
    }
}

fn test_runners(command: &str) -> HashSet<&'static str> {
    let mut runners = HashSet::new();
    let mut words = Vec::new();
    let (mut start, mut quote, mut at_redirect, mut escaped, mut comment) = (0, None, false, false, false);
    let mut chars = command.char_indices().chain(std::iter::once((command.len(), '\n'))).peekable();
    while let Some((i, c)) = chars.next() {
        if comment && c != '\n' {
            continue;
        }
        if escaped {
            escaped = false;
            continue;
        }
        if c == '\\' && quote != Some('\'') && chars.peek().is_some_and(|(at, next)| *at < command.len()
            && matches!(next, '\\' | '\'' | '"' | ';' | '&' | '|' | '\n' | ' '))
        {
            escaped = true;
        } else if let Some(q) = quote {
            if c == q {
                quote = None;
            }
        } else if matches!(c, '\'' | '"') {
            quote = Some(c);
        } else if c == '#' && start == i {
            comment = true;
        } else if c.is_whitespace() || matches!(c, ';' | '&' | '|' | '<' | '>') {
            if start != i && !at_redirect && !comment {
                words.push(command[start..i].trim_matches(['\'', '"']));
            }
            start = i + c.len_utf8();
            if matches!(c, ';' | '&' | '|' | '\n') {
                runners.extend(test_runner(&words));
                words.clear();
                at_redirect = false;
                comment = false;
            } else if matches!(c, '<' | '>') {
                at_redirect = true;
            }
        }
    }
    runners
}

fn count_after(line: &str, label: &str) -> Option<u64> {
    let digits = line.split_once(label)?.1.trim_start();
    let n = digits.bytes().take_while(u8::is_ascii_digit).count();
    (n < 20).then(|| digits[..n].parse().ok()).flatten()
}

fn count_before(line: &str, label: &str) -> Option<u64> {
    let digits = line.split_once(label)?.0.split_whitespace().next_back()?;
    (digits.len() < 20 && digits.bytes().all(|b| b.is_ascii_digit())).then(|| digits.parse().ok()).flatten()
}

fn count_report(count: Option<u64>) -> u8 {
    match count {
        Some(0) => ZERO,
        Some(_) => RAN,
        None => 0,
    }
}

fn starts_any(line: &str, prefixes: &[&str]) -> bool {
    prefixes.iter().any(|prefix| line.starts_with(prefix))
}

fn positive_before(line: &str, labels: &[&str]) -> bool {
    labels.iter().any(|label| count_before(line, label).unwrap_or(0) > 0)
}

fn is_go_elapsed(field: &str) -> bool {
    field
        .strip_suffix('s')
        .and_then(|s| s.split_once('.'))
        .is_some_and(|(sec, frac)| {
            [sec, frac]
                .iter()
                .all(|s| !s.is_empty() && s.bytes().all(|b| b.is_ascii_digit()))
        })
}

fn report_pytest_line(line: &str) -> u8 {
    if starts_any(line, &["error collecting ", "error: "])
        || (line.contains(" during collection")
            && (line.contains(" error") || line.starts_with("error")))
    {
        return ERROR;
    }
    if starts_any(line, &["collected 0 items", "no tests ran"]) || line.contains(" / 0 selected") {
        return ZERO;
    }
    let summary = line.split_once(" in ").map_or(line, |(s, _)| s);
    let mut words = summary.split_whitespace();
    let is_summary = words.next().is_some_and(|w| w.bytes().all(|b| b.is_ascii_digit()))
        && words.next().is_some_and(|status| {
            matches!(
                status.trim_end_matches(','),
                "passed" | "failed" | "skipped" | "deselected" | "xfailed" | "xpassed" | "error" | "errors"
            )
        });
    if !is_summary {
        return 0;
    }
    if positive_before(summary, &[" failed", " error"]) {
        return ERROR;
    }
    if positive_before(summary, &[" passed", " xfailed", " xpassed"]) { RAN } else { ZERO }
}

fn report_js_line(runner: &str, line: &str) -> u8 {
    if runner == "node" {
        for prefix in ["# ", "ℹ "] {
            let Some(summary) = line.strip_prefix(prefix) else { continue };
            if summary.starts_with("fail ") && count_after(summary, "fail ").unwrap_or(0) > 0 {
                return ERROR;
            }
            if summary.starts_with("tests ") {
                return count_report(count_after(summary, "tests "));
            }
            if summary.starts_with("pass ") && count_after(summary, "pass ") == Some(0) {
                return ZERO;
            }
        }
        return 0;
    }
    if starts_any(line, &["test suite failed to run", "error: failed to load config", "unhandled errors"])
        || (starts_any(line, &["test suites:", "test files  "]) && positive_before(line, &[" failed"]))
    {
        return ERROR;
    }
    if starts_any(line, &["no tests found", "no test files found"]) {
        return ZERO;
    }
    if !starts_any(line, &["tests:", "tests  "]) {
        return 0;
    }
    if positive_before(line, &[" failed"]) {
        return ERROR;
    }
    if positive_before(line, &[" passed"]) { RAN } else { ZERO }
}

fn report_go_line(line: &str) -> u8 {
    let fail_pkg = starts_any(line, &["fail ", "fail\t"])
        && (line.contains("[build failed]")
            || line.contains("[setup failed]")
            || line.split_whitespace().nth(2).is_some_and(is_go_elapsed));
    if line.starts_with("--- fail:") || line == "fail" || fail_pkg {
        return ERROR;
    }
    let ok_pkg = starts_any(line, &["ok ", "ok\t"])
        && line
            .split_whitespace()
            .nth(2)
            .is_some_and(|f| f == "(cached)" || is_go_elapsed(f))
        && !line.contains("[no tests to run]");
    if ok_pkg || line.starts_with("--- pass:") { RAN } else { 0 }
}

fn report_jvm_dotnet_line(runner: &str, line: &str) -> u8 {
    if runner == "dotnet" {
        if starts_any(line, &["error ", "error:", "build failed"]) || line.contains(": error ") {
            return ERROR;
        }
        if !starts_any(line, &["passed!", "failed!", "skipped!", "test summary:"]) {
            return 0;
        }
        if line.starts_with("failed!") || count_after(line, "failed:").unwrap_or(0) > 0 {
            return ERROR;
        }
        return if ["passed:", "succeeded:"].iter().any(|l| count_after(line, l).unwrap_or(0) > 0) { RAN } else { ZERO };
    }
    if runner == "maven" {
        let line = line.strip_prefix("[info]").map_or(line, str::trim_start);
        if starts_any(line, &["[error]", "build failure"]) {
            return ERROR;
        }
        if !line.starts_with("tests run:") {
            return 0;
        }
        if count_after(line, "failures:").unwrap_or(0) > 0 || count_after(line, "errors:").unwrap_or(0) > 0 {
            return ERROR;
        }
        return if count_after(line, "tests run:").unwrap_or(0) > count_after(line, "skipped:").unwrap_or(0) { RAN } else { ZERO };
    }
    if starts_any(line, &["build failed", "compilation failed", "failure: build failed"])
        || (line.contains(" > ") && line.ends_with(" failed"))
    {
        return ERROR;
    }
    if line.contains(" > ") && line.ends_with(" passed") {
        return RAN;
    }
    if line.contains(" tests completed") {
        return if positive_before(line, &[" failed"]) {
            ERROR
        } else {
            count_report(count_before(line, " tests completed"))
        };
    }
    0
}

fn test_report(runner: &str, line: &str) -> u8 {
    match runner {
        "pytest" => report_pytest_line(line),
        "unittest" => {
            if starts_any(line, &["error: ", "fail: ", "failed ("]) {
                return ERROR;
            }
            if line.starts_with("ran ") && line.contains(" test") {
                return count_report(count_after(line, "ran "));
            }
            0
        }
        "node" | "jest/vitest" => report_js_line(runner, line),
        "cargo" => {
            if starts_any(line, &["error: could not compile", "error[", "error: aborting"]) {
                return ERROR;
            }
            if !line.starts_with("test result:") {
                return 0;
            }
            if line.starts_with("test result: failed") || positive_before(line, &[" failed;"]) {
                return ERROR;
            }
            if positive_before(line, &[" passed;"]) { RAN } else { ZERO }
        }
        "go" => report_go_line(line),
        "dotnet" | "maven" | "gradle" => report_jvm_dotnet_line(runner, line),
        _ => 0,
    }
}

fn normalize_report_line(mut line: &str) -> String {
    let mut cleaned = String::new();
    while let Some((before, after)) = line.split_once("\x1b[") {
        cleaned.push_str(before);
        let control = after.trim_start_matches(|c: char| c.is_ascii_digit() || c == ';');
        if let Some(rest) = control.strip_prefix('m') {
            line = rest;
        } else {
            cleaned.push_str("\x1b[");
            line = after;
        }
    }
    cleaned.push_str(line);
    cleaned
}

fn executed_tests(runner: &str, report: u8) -> bool {
    let aggregate = matches!(runner, "cargo" | "go" | "dotnet" | "maven" | "gradle");
    report & RAN != 0 && (aggregate || report & ZERO == 0)
}

fn go_json_report(line: &str) -> u8 {
    let Ok(event) = serde_json::from_str::<serde_json::Value>(line) else { return 0 };
    match event.get("Action").and_then(|a| a.as_str()) {
        Some("build-fail" | "fail") => ERROR,
        Some("pass") if event.get("Test").and_then(|t| t.as_str()).is_some_and(|t| !t.is_empty()) => RAN,
        _ => 0,
    }
}

fn test_count_failure(command: &str, output: &str) -> Option<String> {
    let runners = test_runners(command);
    if runners.is_empty() {
        return None;
    }
    let wrapped = runners.contains("package-manager");
    let mut reports: Vec<_> = REPORTERS.into_iter().filter(|name| wrapped || runners.contains(name))
        .map(|name| (name, 0)).collect();
    for raw in output.lines() {
        let normalized = normalize_report_line(raw);
        let line = normalized.trim().trim_matches('=').trim();
        for (name, report) in &mut reports {
            if *name == "go" && line.starts_with('{') {
                *report |= go_json_report(line);
            }
        }
        let line = line.to_ascii_lowercase();
        for (name, report) in &mut reports {
            *report |= test_report(name, &line);
        }
    }
    for &(runner, report) in &reports {
        if report & ERROR != 0 {
            return Some(format!("Test runner reported a test, collection, or build failure: {runner}."));
        }
        if runners.contains(runner) && !executed_tests(runner, report) {
            return Some(format!("Test runner did not report any executed tests: {runner}."));
        }
    }
    if wrapped && !reports.into_iter().any(|(name, report)| executed_tests(name, report)) {
        return Some("Test runner did not report any executed tests: package-manager.".into());
    }
    None
}

fn output_tail(output: &str) -> &str {
    let output = output.trim();
    let start = output.char_indices().rev().nth(599).map_or(0, |(i, _)| i);
    &output[start..]
}

/// Lines that name what failed. Runners print them before trailing noise that fills the tail.
fn failure_lines(output: &str) -> Vec<&str> {
    const PREFIXES: &[&str] = &["not ok ", "✖ ", "--- FAIL:", "FAILED ", "error: ", "error["];
    let mut lines: Vec<&str> = output
        .lines()
        .map(str::trim)
        .filter(|line| {
            line.ends_with("... FAILED") || line.contains("panicked at") || PREFIXES.iter().any(|p| line.starts_with(p))
        })
        .collect();
    lines.dedup();
    lines.truncate(12);
    lines
}

/// What a failed job shows: the lines naming the failure, the end of the output, and where the
/// complete output was saved.
fn failure_report(root: &Path, id: &str, output: &str) -> String {
    let tail = output_tail(output);
    let mut parts: Vec<String> = failure_lines(output)
        .into_iter()
        .filter(|line| !tail.contains(line))
        .map(|line| line.chars().take(300).collect())
        .collect();
    if !tail.is_empty() {
        parts.push(tail.to_string());
    }
    let name: String = id.chars().map(|c| if c.is_ascii_alphanumeric() || c == '-' { c } else { '_' }).collect();
    let rel = format!(".scratch/logs/ci-{name}.log");
    let saved = fs::create_dir_all(root.join(".scratch/logs")).and_then(|()| fs::write(root.join(&rel), output));
    if saved.is_ok() {
        parts.push(format!("full output: {rel}"));
    }
    parts.join("\n")
}

/// Called before the first step that really runs, so that cached runs never wait. Returns environment
/// for the steps. The command line sets it to take processor cores.
pub static BEFORE_WORK: std::sync::OnceLock<fn() -> &'static [(&'static str, String)]> = std::sync::OnceLock::new();
/// Where steps look for programs. A step that calls `dmb` gets the program that runs the gate, not an
/// older one that happens to be installed.
fn program_folders() -> Option<std::ffi::OsString> {
    let path = std::env::var_os("PATH")?;
    let own = std::env::current_exe().ok().filter(|exe| exe.file_stem().is_some_and(|name| name == "dmb"));
    let own = own.as_deref().and_then(Path::parent).map(Path::to_path_buf);
    std::env::join_paths(own.into_iter().chain(std::env::split_paths(&path))).ok()
}

#[derive(Clone, Copy)]
struct WorkLimits {
    env: &'static [(&'static str, String)],
    cores: Option<usize>,
}

impl WorkLimits {
    fn acquire() -> Self {
        let env = BEFORE_WORK.get().map_or(&[][..], |take| take());
        let cores = env.iter().find(|(key, _)| *key == "CARGO_BUILD_JOBS").and_then(|(_, value)| value.parse().ok());
        Self { env, cores }
    }

    /// The gate-wide environment, with the runtime thread pools cut to this job's cores.
    fn runtime_env(&self) -> impl Iterator<Item = (&'static str, String)> + '_ {
        self.env.iter().map(|(name, value)| match self.cores {
            Some(cores) if matches!(*name, "RUST_TEST_THREADS" | "RAYON_NUM_THREADS") => (*name, cores.to_string()),
            _ => (*name, value.clone()),
        })
    }
}

fn run_shell(root: &Path, cmd_str: &str, pool: Option<&build_pool::BuildPool>, limits: WorkLimits) -> (bool, String) {
    #[cfg(windows)]
    let mut cmd = {
        use std::os::windows::process::CommandExt;
        let mut c = Command::new("cmd");
        c.args(["/d", "/s", "/c"]).raw_arg(format!("\"{cmd_str}\""));
        c
    };
    #[cfg(not(windows))]
    let mut cmd = {
        let mut c = Command::new("sh");
        c.arg("-c").arg(cmd_str);
        c
    };
    cmd.current_dir(root)
        .env("PYTHONDONTWRITEBYTECODE", "1")
        .envs([dmb_core::process::GIT_LEAN_ENV])
        .envs(limits.runtime_env())
        .envs(program_folders().map(|folders| ("PATH", folders)))
        .envs(scheduler::cargo_jobs(root, limits.cores).map(|jobs| ("CARGO_BUILD_JOBS", jobs.to_string())));
    if let Some(pool) = pool {
        if let Err(error) = pool.configure(&mut cmd, root) { return (false, error); }
    }
    match cmd.output() {
        Ok(out) => {
            let mut combined = String::from_utf8_lossy(&out.stdout).into_owned();
            let err = String::from_utf8_lossy(&out.stderr);
            if !err.is_empty() {
                if !combined.is_empty() {
                    combined.push('\n');
                }
                combined.push_str(&err);
            }
            (out.status.success(), combined)
        }
        Err(e) => (false, format!("spawn failed: {}", e)),
    }
}

#[derive(Clone, Debug)]
struct JobResult {
    id: String,
    status: &'static str,
    seconds: f64,
    hash: Option<String>,
    tail: String,
}

pub fn run(args: &[String]) -> ExitCode {
    let options = match options::Options::parse(args) {
        Ok(Some(options)) => options,
        Ok(None) => {
            print!("{}{}", options::HELP, options::BUILD_HELP);
            return ExitCode::SUCCESS;
        }
        Err(error) => {
            eprintln!("dmb-gate ci: {error}\n{}{}", options::HELP, options::BUILD_HELP);
            return ExitCode::from(2);
        }
    };
    if options.action != "run" {
        return run_worktree(&options, None);
    }
    let additional = options.build_worktree.as_deref();
    if let Some(other) = additional {
        let first = dmb_core::paths::real_path(&options.root);
        if first == dmb_core::paths::real_path(other) {
            eprintln!("dmb-gate ci: --build-worktree must name a different worktree");
            return ExitCode::from(2);
        }
    }
    for root in std::iter::once(options.root.as_path()).chain(additional) {
        if options.full && options.rerun {
            if let Err(error) = receipt::invalidate(root) {
                eprintln!("dmb-gate ci: {error}");
                return ExitCode::FAILURE;
            }
        }
        let text = match fs::read_to_string(root.join(".deepmodebot/ci.yml")) {
            Ok(text) => text,
            Err(error) => {
                eprintln!("dmb-gate ci: cannot read workflow: {error}");
                return ExitCode::from(1);
            }
        };
        let workflow = parse_ci_yaml(&text);
        if let Err(error) = validate_workflow(&workflow).and_then(|_| topo_waves(&workflow.jobs).map(|_| ())) {
            eprintln!("dmb-gate ci: {error}");
            return ExitCode::from(1);
        }
    }
    let pool = match build_pool::BuildPool::start(&options.root, additional) {
        Ok(pool) => pool,
        Err(error) => {
            eprintln!("dmb-gate ci: {error}");
            return ExitCode::from(1);
        }
    };
    let mut result = run_worktree(&options, pool.as_ref());
    if let Some(root) = additional {
        let mut other = options.clone();
        other.root = root.to_owned();
        let second = run_worktree(&other, pool.as_ref());
        if second != ExitCode::SUCCESS { result = second; }
    }
    result
}

/// A full run reuses a receipt that already covers this exact tree (unless `--rerun`); otherwise the
/// old receipt is dropped before any job runs, so a failed run can never leave one behind.
fn reuse_or_reset_full_receipt(options: &options::Options, root: &Path, wf: &Workflow) -> Option<ExitCode> {
    if !options.full {
        return None;
    }
    if !options.rerun && receipt::is_current(root, wf) {
        if options.json {
            println!("{{\"ok\":true,\"reused\":true}}");
        } else {
            println!("full CI already passed for this exact tree; reusing its receipt (--rerun to run again)");
        }
        return Some(ExitCode::SUCCESS);
    }
    receipt::invalidate(root).err().map(|error| {
        eprintln!("dmb-gate ci: {error}");
        ExitCode::FAILURE
    })
}

fn run_worktree(options: &options::Options, pool: Option<&build_pool::BuildPool>) -> ExitCode {
    let cached = options.cached;
    let as_json = options.json;
    let root = dmb_core::paths::real_path(&options.root);
    let ci_file = root.join(".deepmodebot/ci.yml");
    let Ok(txt) = fs::read_to_string(&ci_file) else {
        eprintln!("dmb-gate ci: missing {}", ci_file.display());
        return ExitCode::from(1);
    };
    let mut wf = parse_ci_yaml(&txt);
    if let Err(error) = validate_workflow(&wf) {
        eprintln!("dmb-gate ci: {error}");
        return ExitCode::from(1);
    }
    if let Err(error) = topo_waves(&wf.jobs) {
        eprintln!("dmb-gate ci: {error}");
        return ExitCode::from(1);
    }
    let unfiltered_cache_workflow = if cached && !options.jobs.is_empty() { Some(wf.clone()) } else { None };
    if !options.jobs.is_empty() {
        let mut selected = options.jobs.clone();
        let mut unknown = selected.iter().filter(|id| !wf.jobs.contains_key(*id))
            .cloned().collect::<Vec<_>>();
        if !unknown.is_empty() {
            unknown.sort();
            eprintln!("dmb-gate ci: unknown --jobs entry: {}", unknown.join(", "));
            return ExitCode::from(2);
        }
        let mut stack = selected.iter().cloned().collect::<Vec<_>>();
        while let Some(id) = stack.pop() {
            for dep in &wf.jobs[&id].needs {
                if selected.insert(dep.clone()) { stack.push(dep.clone()); }
            }
        }
        wf.jobs.retain(|id, _| selected.contains(id));
    }
    let waves = match topo_waves(&wf.jobs) {
        Ok(w) => w,
        Err(e) => {
            eprintln!("dmb-gate ci: {}", e);
            return ExitCode::from(1);
        }
    };
    match options.action.as_str() {
        "validate" => {
            if as_json {
                println!("{{\"ok\":true}}");
            } else {
                println!("ok");
            }
            return ExitCode::SUCCESS;
        }
        "plan" => {
            if as_json {
                let waves = waves.iter().map(|wave| {
                    format!("[{}]", wave.iter().map(|job| json_escape(job)).collect::<Vec<_>>().join(","))
                }).collect::<Vec<_>>().join(",");
                println!("{{\"ok\":true,\"waves\":[{waves}]}}");
            } else {
                for (index, wave) in waves.iter().enumerate() {
                    println!("wave {}: {}", index + 1, wave.join(", "));
                }
            }
            return ExitCode::SUCCESS;
        }
        _ => {}
    }
    if let Some(code) = reuse_or_reset_full_receipt(options, &root, &wf) {
        return code;
    }
    let full_before = if options.full {
        match receipt::fingerprint(&root, &wf) {
            Ok(digest) => Some(digest),
            Err(error) => {
                eprintln!("dmb-gate ci: {error}");
                return ExitCode::from(1);
            }
        }
    } else { None };
    let t0 = Instant::now();
    let cache_path = root.join(".scratch/dmb-ci-cache.kv");
    let shared = if cached { shared::Session::open(&root, &wf, &waves) } else { None };
    let mut cache = if cached {
        load_cache(&cache_path)
    } else {
        BTreeMap::new()
    };

    let cache_workflow = unfiltered_cache_workflow.as_ref().unwrap_or(&wf);
    if let Some(session) = &shared { session.load(&mut cache); }
    let hashes = if cached { cache::scoped_hashes(&root, cache_workflow, &waves, shared.as_ref()) } else { BTreeMap::new() };
    let results = scheduler::dispatch_with_pool(&root, &wf, &hashes, &cache, options, pool);
    let mut failed = results.iter().any(|result| result.status == "failed");
    if !failed {
        if let Some(before) = full_before {
            if let Err(error) = receipt::record(&root, &wf, &before) {
                eprintln!("dmb-gate ci: {error}");
                failed = true;
            }
        }
    }
    if cached {
        let after = cache::scoped_hashes(&root, cache_workflow, &waves, shared.as_ref());
        cache::update(&mut cache, &results, &after);
        if let Some(session) = shared { session.finish(&root, &cache); }
        save_cache(&cache_path, &cache);
    }

    let total_secs = t0.elapsed().as_secs_f64();
    if as_json {
        let jobs_json: Vec<String> = results
            .iter()
            .map(|r| {
                format!(
                    "{{\"id\":{},\"status\":{},\"seconds\":{:.3},\"tail\":{}}}",
                    json_escape(&r.id),
                    json_escape(r.status),
                    r.seconds,
                    json_escape(&r.tail)
                )
            })
            .collect();
        println!(
            "{{\"ok\":{},\"engine\":\"rust-adaptive\",\"workflow\":{},\"seconds\":{:.3},\"jobs\":[{}]}}",
            !failed,
            json_escape(&wf.name),
            total_secs,
            jobs_json.join(",")
        );
    } else {
        println!(
            "dmb-gate ci [{}]: {} ({:.2}s)",
            wf.name,
            if failed { "FAIL" } else { "OK" },
            total_secs
        );
        for r in &results {
            println!("  - {}: {} ({:.2}s)", r.id, r.status, r.seconds);
            if !r.tail.is_empty() {
                for l in r.tail.lines() {
                    println!("      {}", l);
                }
            }
        }
    }

    if failed {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_jobs_share_of_cores_also_limits_its_test_and_rayon_threads() {
        let env: &'static [(&'static str, String)] = Box::leak(Box::new([
            ("CARGO_BUILD_JOBS", "8".to_string()), ("RUST_TEST_THREADS", "8".to_string()),
            ("RAYON_NUM_THREADS", "8".to_string()), ("DMB_OTHER", "8".to_string()),
        ]));
        let share: Vec<_> = WorkLimits { env, cores: Some(2) }.runtime_env().collect();
        assert_eq!(share, [("CARGO_BUILD_JOBS", "8".to_string()), ("RUST_TEST_THREADS", "2".to_string()),
            ("RAYON_NUM_THREADS", "2".to_string()), ("DMB_OTHER", "8".to_string())]);
        let uncounted: Vec<_> = WorkLimits { env, cores: None }.runtime_env().collect();
        assert_eq!(uncounted[1], ("RUST_TEST_THREADS", "8".to_string()));
    }

    #[test]
    fn test_count_rejects_zero_and_masks_neither_collection_nor_build_errors() {
        for (command, output, diagnostic) in [
            ("pytest -q", "collected 0 items", "executed tests: pytest."),
            ("python3.12 -B -m pytest -q", "=== no tests ran in 0.01s ===", "executed tests: pytest."),
            ("pytest || echo done", "ERROR collecting tests/test_app.py\n1 error during collection\n1 passed", "failure: pytest."),
            ("pytest -k absent", "collected 8 items / 8 deselected / 0 selected", "executed tests: pytest."),
            ("python -B -m unittest discover", "Ran 0 tests in 0.000s\n\nOK", "executed tests: unittest."),
            ("py -3 -m unittest || echo done", "ERROR: a (unittest.loader._FailedTest.a)\nRan 1 test", "failure: unittest."),
            ("node --test", "# tests 0\n# pass 0", "executed tests: node."),
            ("node --test --test-reporter=spec", "ℹ tests 2\nℹ pass 0\nℹ skipped 2", "executed tests: node."),
            ("npm test", "# tests 0\n# pass 0", "executed tests: package-manager."),
            ("pnpm --filter app run test", "No test files found, exiting with code 0", "executed tests: package-manager."),
            ("yarn test", "No tests found, exiting with code 0", "executed tests: package-manager."),
            ("npx jest --passWithNoTests", "No tests found, exiting with code 0", "executed tests: jest/vitest."),
            ("vitest run --passWithNoTests", "No test files found, exiting with code 0", "executed tests: jest/vitest."),
            ("vitest run", "Tests  1 passed (1)\nUnhandled Errors", "failure: jest/vitest."),
            ("cargo +stable test", "running 0 tests\ntest result: ok. 0 passed; 0 failed;", "executed tests: cargo."),
            ("cargo test", "running 2 tests\ntest result: ok. 0 passed; 0 failed; 2 ignored", "executed tests: cargo."),
            ("cargo test || echo done", "test result: ok. 1 passed; 0 failed;\nerror: could not compile `app`", "failure: cargo."),
            ("go test ./...", "?\ta\t[no test files]\n?\tb\t[no test files]", "executed tests: go."),
            ("go -C src test ./...", "ok\ta\t0.018s [no tests to run]", "executed tests: go."),
            ("go test ./... || echo done", "ok\ta\t0.018s\nFAIL\tb [build failed]", "failure: go."),
            ("go test -json", r#"{"Action":"pass","Package":"a","Elapsed":0.001}"#, "executed tests: go."),
            ("dotnet test", "Passed! - Failed: 0, Passed: 0, Skipped: 0, Total: 0", "executed tests: dotnet."),
            ("dotnet test", "Test summary: total: 4, failed: 0, succeeded: 0, skipped: 4", "executed tests: dotnet."),
            ("mvn clean test", "[INFO] Tests run: 0, Failures: 0, Errors: 0, Skipped: 0", "executed tests: maven."),
            ("./mvnw test", "[ERROR] COMPILATION ERROR", "failure: maven."),
            ("gradle test", "> Task :test NO-SOURCE\nBUILD SUCCESSFUL", "executed tests: gradle."),
            ("./gradlew :app:test", "> Task :app:test\n0 tests completed", "executed tests: gradle."),
        ] {
            assert!(test_count_failure(command, output).is_some_and(|reason| reason.ends_with(diagnostic)), "{command:?}: {output:?}");
        }
    }

    #[test]
    fn test_count_accepts_mixed_packages_and_ignores_unknown_commands() {
        for (command, output) in [
            (r#""C:\repo name\venv\Scripts\pytest.exe" -q"#, "\x1b[32m=== 1 passed in 0.1s ===\x1b[0m"),
            ("npm test", "# tests 3\n# pass 3"),
            ("pnpm run test", "Tests: 1 passed, 1 total"),
            ("vitest run", "Tests  1 passed (1)"),
            ("cargo test", "running 0 tests\ntest result: ok. 0 passed; 0 failed;\nrunning 1 test\ntest result: ok. 1 passed; 0 failed;"),
            ("go test ./...", "?\tempty\t[no test files]\nok\tactual\t0.017s\n?\tlast\t[no test files]"),
            ("go test -json", r#"{"Action":"pass","Test":"TestContract","Package":"a","Elapsed":0.001}"#),
            ("dotnet test", "Passed! - Failed: 0, Passed: 2, Skipped: 1, Total: 3"),
            ("mvn test", "[INFO] Tests run: 3, Failures: 0, Errors: 0, Skipped: 1"),
            ("gradle test", "> Task :old:test NO-SOURCE\nContract > roundTrip PASSED"),
            (r#"python -c "print('quoted ; pytest')" && echo done"#, "collected 0 items"),
            ("node fixture.js --test", "# tests 0"),
            ("custom-runner test", "no tests ran"),
        ] {
            assert_eq!(test_count_failure(command, output), None, "{command:?}: {output:?}");
        }
        assert!(test_count_failure("echo ready && pytest -q", "collected 0 items").is_some());
    }

    #[test]
    fn test_count_opt_out_is_step_local_and_cannot_reuse_a_cached_pass() {
        let repo = dmb_gate_base::testing::TestRepo::new("test-count");
        let root = &repo.0;
        fs::create_dir(root.join(".deepmodebot")).unwrap();
        fs::create_dir(root.join("suite")).unwrap();
        fs::write(root.join("suite/helper.py"), "").unwrap();
        let file = root.join(".deepmodebot/ci.yml");
        let args = ["run".into(), "--root".into(), root.to_string_lossy().into_owned(), "--cached".into()];
        let workflow = "name: count\njobs:\n  unit:\n    inputs:\n      - suite/*.py\n    steps:\n      - run: python -B -m unittest discover -s suite || echo done\n";
        fs::write(&file, format!("{workflow}        allow_zero_tests: true\n")).unwrap();
        assert_eq!(run(&args), ExitCode::SUCCESS);
        fs::write(&file, format!("{workflow}        allow_zero_tests: \"true\"\n")).unwrap();
        assert_eq!(run(&args), ExitCode::from(1));
        fs::write(&file, format!("{workflow}        allow_zero_tests: true\n      - run: python -B -m unittest discover -s suite || echo done\n")).unwrap();
        assert_eq!(run(&args), ExitCode::from(1));
        fs::write(&file, workflow).unwrap();
        fs::write(root.join("suite/test_contract.py"),
            "import unittest\nfrom pathlib import Path\nclass Contract(unittest.TestCase):\n    def test_input_exists(self):\n        self.assertTrue(Path('suite/helper.py').is_file())\n",
        ).unwrap();
        assert_eq!(run(&args), ExitCode::SUCCESS);
    }

    #[test]
    fn test_count_rejects_exit_masked_failing_suites_across_runners() {
        for (command, output, diagnostic) in [
            ("pytest || true", "=== 1 failed, 2 passed in 0.15s ===", "failure: pytest."),
            ("pytest || true", "=== 2 errors, 1 passed in 0.05s ===", "failure: pytest."),
            ("python -m unittest || true", "Ran 3 tests in 0.01s\n\nFAILED (failures=1)", "failure: unittest."),
            ("python -m unittest || true", "FAIL: test_x (t.Case)\nRan 1 test in 0.00s", "failure: unittest."),
            ("node --test || true", "# tests 3\n# pass 2\n# fail 1", "failure: node."),
            ("npx jest || true", "Tests:       1 failed, 2 passed, 3 total", "failure: jest/vitest."),
            ("vitest run || true", "Tests  1 failed | 2 passed (3)", "failure: jest/vitest."),
            ("cargo test || true", "running 3 tests\ntest result: FAILED. 2 passed; 1 failed; 0 ignored;", "failure: cargo."),
            ("go test ./... || true", "--- FAIL: TestMath (0.00s)\nFAIL\tpkg/math\t0.012s", "failure: go."),
            ("go test -json || true", r#"{"Action":"fail","Test":"TestMath","Package":"a","Elapsed":0.001}"#, "failure: go."),
            ("dotnet test || true", "Failed! - Failed: 1, Passed: 2, Skipped: 0, Total: 3", "failure: dotnet."),
            ("dotnet test || true", "Test summary: total: 3, failed: 1, succeeded: 2, skipped: 0", "failure: dotnet."),
            ("mvn test || true", "[INFO] Tests run: 3, Failures: 1, Errors: 0, Skipped: 0", "failure: maven."),
            ("mvn test || true", "[INFO] Tests run: 3, Failures: 0, Errors: 1, Skipped: 0", "failure: maven."),
            ("gradle test || true", "Contract > roundTrip FAILED", "failure: gradle."),
            ("gradle test || true", "5 tests completed, 1 failed", "failure: gradle."),
        ] {
            assert!(
                test_count_failure(command, output).is_some_and(|reason| reason.ends_with(diagnostic)),
                "expected {diagnostic} for {command:?} / {output:?}, got {:?}",
                test_count_failure(command, output)
            );
        }
    }

    #[test]
    fn parses_multiline_run_scalars_hyphenated_allow_zero_tests_inline_needs_comments_and_rejects_unknown_jobs() {
        let yml = "\
name: demo # workflow comment
jobs:
  lint:
    steps:
      - name: multi
        run: |
          echo line1
          echo line2
        allow-zero-tests: true
  test:
    needs: [lint] # depends on lint
    steps:
      - run: >
          cargo test
          --workspace
        allow_zero_tests: true
";
        let wf = parse_ci_yaml(yml);
        assert_eq!(wf.name, "demo");
        assert_eq!(wf.jobs["lint"].steps[0].run, "echo line1\necho line2");
        assert!(wf.jobs["lint"].steps[0].allow_zero_tests);
        assert_eq!(wf.jobs["test"].needs, vec!["lint"]);
        assert_eq!(wf.jobs["test"].steps[0].run, "cargo test --workspace");
        assert!(wf.jobs["test"].steps[0].allow_zero_tests);
        assert!(validate_workflow(&wf).is_ok());

        let repo = dmb_gate_base::testing::TestRepo::new("ci-unknown-job");
        fs::create_dir(repo.0.join(".deepmodebot")).unwrap();
        fs::write(repo.0.join(".deepmodebot/ci.yml"), yml).unwrap();
        assert_eq!(
            run(&[
                "plan".into(),
                "--root".into(),
                repo.0.to_string_lossy().into_owned(),
                "--jobs".into(),
                "lint,nonexistent".into(),
            ]),
            ExitCode::from(2)
        );
    }
}
