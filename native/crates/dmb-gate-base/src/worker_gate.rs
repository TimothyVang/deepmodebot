use dmb_core::crypto::sha256_hex;
use dmb_core::process::new_command;
use dmb_core::time::now_iso8601;
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::fs::{self, OpenOptions};
use std::io::{self, Read, Write};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

const STATUSES: &[&str] = &["DONE", "BLOCKED", "NEEDS_CONTRACT_CHANGE"];
const LOOP_THRESHOLD: usize = 3;
const MESSAGE_LIMIT: usize = 200;
const PREFIX_PROGRAMS: &[&str] = &["time", "sudo", "env"];
const DRY_RUN_FLAGS: &[&str] = &[
    "--version",
    "-V",
    "--help",
    "-h",
    "--list",
    "--no-run",
    "--collect-only",
    "--co",
    "--dry-run",
];
const PY_BENIGN_FLAGS: &[&str] = &["-B", "-u", "-s", "-S", "-E", "-I", "-O", "-OO"];

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct SliceManifest {
    pub schema_version: i64,
    pub worker_id: String,
    pub owned_globs: Vec<String>,
    pub build_owner: bool,
    pub base_head: Option<String>,
    #[serde(default)]
    pub created_at: String,
}

fn worker_id_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[A-Za-z0-9._-]+$").expect("valid regex"))
}

fn object_id_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^(?:[0-9a-f]{40}|[0-9a-f]{64})$").expect("valid regex"))
}

fn is_repo_relative(value: &str) -> bool {
    if value.is_empty() || value.contains('\0') {
        return false;
    }
    let bytes = value.as_bytes();
    if bytes.len() >= 2 && bytes[0].is_ascii_alphabetic() && bytes[1] == b':' {
        return false;
    }
    value
        .split('/')
        .all(|part| !matches!(part, "" | "." | ".."))
}

fn clean_owned_globs(values: &[String]) -> Result<Vec<String>, String> {
    if values.is_empty() {
        return Err("owned_globs must be a non-empty list of repo-relative glob patterns".to_string());
    }
    let mut globs = Vec::with_capacity(values.len());
    for raw in values {
        let g = raw.trim().replace('\\', "/").trim_end_matches('/').to_string();
        if !is_repo_relative(&g) {
            return Err("owned_globs must contain only repo-relative glob patterns".to_string());
        }
        globs.push(g);
    }
    Ok(globs)
}

fn compile_glob(glob: &str) -> Result<Regex, String> {
    let prefix = if cfg!(windows) { "(?i)^" } else { "^" };
    if !glob.contains('*') && !glob.contains('?') {
        let expr = format!("{prefix}/{}(?:/[\\s\\S]*)?$", regex::escape(glob));
        return Regex::new(&expr).map_err(|e| e.to_string());
    }
    let mut expr = String::from(prefix);
    for segment in glob.split('/') {
        if segment == "**" {
            expr.push_str("(?:/[^/]+)*");
        } else {
            expr.push('/');
            for ch in segment.chars() {
                match ch {
                    '*' => expr.push_str("[^/]*"),
                    '?' => expr.push_str("[^/]"),
                    other => expr.push_str(&regex::escape(&other.to_string())),
                }
            }
        }
    }
    expr.push('$');
    Regex::new(&expr).map_err(|e| e.to_string())
}

fn owns(relative: &str, patterns: &[Regex]) -> bool {
    let probe = format!("/{relative}");
    patterns.iter().any(|p| p.is_match(&probe))
}

fn is_scratch(relative: &str) -> bool {
    let norm = relative.replace('\\', "/").to_ascii_lowercase();
    norm == ".scratch" || norm.starts_with(".scratch/")
}

fn is_protected_control_plane(relative: &str) -> bool {
    let norm = relative.replace('\\', "/").to_ascii_lowercase();
    let norm = norm.strip_prefix("./").unwrap_or(&norm);
    let norm = norm.trim_end_matches('/');
    matches!(
        norm,
        ".scratch/slices"
            | ".scratch/dmb-ci-cache.kv"
            | ".scratch/ui-gate"
            | ".scratch/spec-rubric"
            | ".scratch/code-quality"
            | ".scratch/f2p"
            | ".scratch/reward-guard"
            | ".scratch/sim"
            | ".scratch/deepmode-memory.db"
            | ".scratch/deepmode-memory.db-wal"
            | ".scratch/deepmode-memory.db-shm"
    ) || norm.starts_with(".scratch/slices/")
        || norm.starts_with(".scratch/ui-gate/")
        || norm.starts_with(".scratch/spec-rubric/")
        || norm.starts_with(".scratch/code-quality/")
        || norm.starts_with(".scratch/f2p/")
        || norm.starts_with(".scratch/reward-guard/")
        || norm.starts_with(".scratch/sim/")
}
fn slice_path(root: &Path, worker: &str) -> Result<PathBuf, String> {
    if !worker_id_re().is_match(worker) {
        return Err("worker ID must match ^[A-Za-z0-9._-]+$".to_string());
    }
    Ok(root.join(".scratch").join("slices").join(format!("{worker}.json")))
}

pub fn load_slice(root: &Path, worker: &str) -> Result<Option<SliceManifest>, String> {
    let path = slice_path(root, worker)?;
    let raw = match fs::read_to_string(&path) {
        Ok(s) => s,
        Err(e) if e.kind() == io::ErrorKind::NotFound => return Ok(None),
        Err(e) => return Err(format!("cannot read {}: {e}", path.display())),
    };
    let val: Value = serde_json::from_str(&raw)
        .map_err(|_| format!("invalid slice manifest: {}", path.display()))?;
    let obj = val
        .as_object()
        .ok_or_else(|| format!("invalid slice manifest: {}", path.display()))?;
    let sv = obj.get("schema_version").and_then(Value::as_i64);
    let wid = obj.get("worker_id").and_then(Value::as_str);
    let bo = obj.get("build_owner").and_then(Value::as_bool);
    if sv != Some(1) || wid != Some(worker) || bo.is_none() {
        return Err(format!("invalid slice manifest: {}", path.display()));
    }
    let base_head = match obj.get("base_head") {
        None | Some(Value::Null) => None,
        Some(Value::String(s)) if object_id_re().is_match(s) => Some(s.clone()),
        _ => return Err(format!("invalid base_head in {}", path.display())),
    };
    let raw_globs: Vec<String> = obj
        .get("owned_globs")
        .and_then(Value::as_array)
        .ok_or_else(|| format!("invalid slice manifest: {}", path.display()))?
        .iter()
        .map(|v| {
            v.as_str()
                .map(String::from)
                .ok_or_else(|| "owned_globs must contain only strings".to_string())
        })
        .collect::<Result<Vec<_>, _>>()?;
    let owned_globs = clean_owned_globs(&raw_globs)?;
    Ok(Some(SliceManifest {
        schema_version: 1,
        worker_id: worker.to_string(),
        owned_globs,
        build_owner: bo.expect("checked invariant"),
        base_head,
        created_at: obj
            .get("created_at")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string(),
    }))
}

/// Direct in-process API for `dmb-hooks` and CLI to check if a worker write is fenced inside its owned slice.
pub fn check_write_issue(root: &Path, worker: &str, target: &str) -> Result<Option<String>, String> {
    let resolved_root = dmb_core::paths::real_path(root);
    let Some(manifest) = load_slice(&resolved_root, worker)? else {
        return Ok(Some(format!("no slice manifest for worker {worker:?}")));
    };
    let patterns: Vec<Regex> = manifest
        .owned_globs
        .iter()
        .map(|g| compile_glob(g))
        .collect::<Result<Vec<_>, _>>()?;
    let lexical = dmb_core::paths::absolute(target, &resolved_root);
    let real = dmb_core::paths::real_path(&lexical);
    for cand in [&lexical, &real] {
        if !dmb_core::paths::inside(cand, &resolved_root) {
            return Ok(Some(format!(
                "{target} is outside project root {}",
                resolved_root.display()
            )));
        }
        let rel = relative_to_root(&resolved_root, cand);
        if is_protected_control_plane(&rel) {
            return Ok(Some(format!(
                "{target} targets a protected control-plane path ({rel}) and cannot be modified by worker {worker:?}"
            )));
        }
        if !is_scratch(&rel) && !owns(&rel, &patterns) {
            return Ok(Some(format!(
                "{target} is outside the owned slice for {worker:?} ({rel})"
            )));
        }
    }
    Ok(None)
}

fn relative_to_root(root: &Path, cand: &Path) -> String {
    if let Ok(r) = cand.strip_prefix(root) {
        return r
            .to_string_lossy()
            .replace('\\', "/")
            .trim_end_matches('/')
            .to_string();
    }
    let rk = dmb_core::paths::norm_compare_key(root);
    let ck = dmb_core::paths::norm_compare_key(cand);
    let prefix = if rk.ends_with('/') { rk.clone() } else { format!("{rk}/") };
    if let Some(rest) = ck.strip_prefix(&prefix) {
        return rest.to_string();
    }
    if ck == rk {
        return String::new();
    }
    cand.to_string_lossy().replace('\\', "/")
}

fn git_raw(root: &Path, args: &[&str]) -> Result<(i32, Vec<u8>, String), String> {
    let mut cmd = new_command("git");
    cmd.arg("-C").arg(root).args(args);
    let out = cmd.output().map_err(|e| format!("git failed: {e}"))?;
    Ok((
        out.status.code().unwrap_or(1),
        out.stdout,
        String::from_utf8_lossy(&out.stderr).trim().to_string(),
    ))
}

fn git_output(root: &Path, args: &[&str]) -> Result<Vec<u8>, String> {
    let (code, stdout, stderr) = git_raw(root, args)?;
    if code != 0 {
        return Err(format!("git {} failed: {stderr}", args.join(" ")));
    }
    Ok(stdout)
}

fn git_head(root: &Path) -> Option<String> {
    let (code, stdout, _) = git_raw(root, &["rev-parse", "--verify", "HEAD"]).ok()?;
    if code == 0 {
        Some(String::from_utf8_lossy(&stdout).trim().to_string())
    } else {
        None
    }
}

fn changed_files(root: &Path, base: Option<&str>) -> Result<BTreeSet<String>, String> {
    let s1 = if let Some(b) = base {
        git_output(
            root,
            &["diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", "--cached", b, "--"],
        )?
    } else {
        git_output(root, &["ls-files", "--cached", "--full-name", "-z"])?
    };
    let s2 = git_output(
        root,
        &["diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", "--"],
    )?;
    let s3 = git_output(
        root,
        &["ls-files", "--others", "--exclude-standard", "--full-name", "-z"],
    )?;
    let mut out = BTreeSet::new();
    for stream in [s1, s2, s3] {
        for raw in stream.split(|&b| b == 0).filter(|s| !s.is_empty()) {
            let p = String::from_utf8_lossy(raw).into_owned();
            if !is_scratch(&p) {
                out.insert(p);
            }
        }
    }
    Ok(out)
}

pub fn extract_receipt(text: &str) -> Result<Value, String> {
    if let Ok(val) = serde_json::from_str::<Value>(text) {
        if val.is_object() {
            return Ok(val);
        }
        return Err("Worker Receipt must be a JSON object".to_string());
    }
    static FENCE: OnceLock<Regex> = OnceLock::new();
    let re = FENCE.get_or_init(|| {
        Regex::new(r"(?ms)^[ \t]*```json[ \t]*\r?\n(.*?)^[ \t]*```[ \t]*\r?$").expect("valid regex")
    });
    let mut cands = Vec::new();
    for cap in re.captures_iter(text) {
        if let Ok(item) = serde_json::from_str::<Value>(&cap[1]) {
            if let Some(obj) = item.as_object() {
                if obj.contains_key("status")
                    || obj.contains_key("files_touched")
                    || obj.contains_key("checks_ran")
                {
                    cands.push(item);
                }
            }
        }
    }
    if cands.len() != 1 {
        return Err("expected exactly one Worker Receipt JSON block".to_string());
    }
    Ok(cands.into_iter().next().expect("checked invariant"))
}

// ============================================================================
// Pure-Rust Trace Audit (parity with quota-guard/trace_audit.py)
// ============================================================================

#[derive(Clone, Debug)]
pub struct TraceEvent {
    pub command: String,
    pub exit_code: Option<i64>,
    pub output_hash: Option<String>,
    pub index: usize,
}

#[derive(Clone, Debug)]
struct LoopStreak {
    command: String,
    failures: usize,
    resolved: bool,
}

#[derive(Clone, Copy)]
struct CmdMatch {
    terminal: bool,
    masked: bool,
}

fn normalize_command(command: &str) -> String {
    command.split_whitespace().collect::<Vec<_>>().join(" ")
}

fn clip(value: &str) -> String {
    if value.chars().count() <= MESSAGE_LIMIT {
        value.to_string()
    } else {
        let s: String = value.chars().take(MESSAGE_LIMIT - 3).collect();
        format!("{s}...")
    }
}

fn output_hash(text: &str) -> String {
    static ANSI: OnceLock<Regex> = OnceLock::new();
    static VOLATILE: OnceLock<Regex> = OnceLock::new();
    let ansi = ANSI.get_or_init(|| Regex::new(r"\x1b\[[0-9;?]*[ -/]*[@-~]").expect("valid regex"));
    let vol = VOLATILE.get_or_init(|| {
        Regex::new(
            r"\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?|\b\d+(?:\.\d+)?\s?(?:ms|sec|secs|seconds|s)\b|\b0x[0-9a-fA-F]+\b",
        )
        .expect("valid regex")
    });
    let no_ansi = ansi.replace_all(text, "");
    let masked = vol.replace_all(&no_ansi, "#");
    let stable = masked.split_whitespace().collect::<Vec<_>>().join(" ");
    sha256_hex(stable.as_bytes())[..16].to_string()
}

fn split_segments(command: &str) -> Vec<(String, String)> {
    let mut segments = Vec::new();
    let mut buf = String::new();
    let mut sep = String::new();
    let mut quote: Option<char> = None;
    let chars: Vec<char> = command.chars().collect();
    let mut i = 0;

    let flush = |buf: &mut String, sep: &mut String, segments: &mut Vec<(String, String)>, next_sep: &str| {
        let t = buf.trim().to_string();
        buf.clear();
        if !t.is_empty() {
            segments.push((t, sep.clone()));
        }
        *sep = next_sep.to_string();
    };

    while i < chars.len() {
        let ch = chars[i];
        if let Some(q) = quote {
            buf.push(ch);
            if ch == '\\' && q == '"' && i + 1 < chars.len() {
                buf.push(chars[i + 1]);
                i += 2;
                continue;
            }
            if ch == q {
                quote = None;
            }
        } else if ch == '\\' && i + 1 < chars.len() {
            buf.push(ch);
            buf.push(chars[i + 1]);
            i += 2;
            continue;
        } else if ch == '\'' || ch == '"' {
            quote = Some(ch);
            buf.push(ch);
        } else if ch == '#' && (buf.is_empty() || buf.chars().last().expect("checked invariant").is_whitespace()) {
            while i < chars.len() && chars[i] != '\n' {
                i += 1;
            }
            continue;
        } else if i + 1 < chars.len() && ((ch == '&' && chars[i + 1] == '&') || (ch == '|' && chars[i + 1] == '|')) {
            let s = format!("{ch}{}", chars[i + 1]);
            flush(&mut buf, &mut sep, &mut segments, &s);
            i += 2;
            continue;
        } else if ch == '&' {
            let prev = if i > 0 { Some(chars[i - 1]) } else { None };
            let next = chars.get(i + 1).copied();
            if prev == Some('>') || prev == Some('<') || next == Some('>') {
                buf.push(ch);
            } else {
                flush(&mut buf, &mut sep, &mut segments, "&");
            }
        } else if matches!(ch, ';' | '|' | '\n') {
            let s = ch.to_string();
            flush(&mut buf, &mut sep, &mut segments, &s);
        } else {
            buf.push(ch);
        }
        i += 1;
    }
    let trailing_bg = buf.trim().is_empty() && sep == "&";
    flush(&mut buf, &mut sep, &mut segments, "");
    if trailing_bg {
        segments.push(("&".to_string(), "&".to_string()));
    }
    segments
}

fn shell_split(text: &str) -> Vec<String> {
    let mut protected = String::with_capacity(text.len());
    let chars: Vec<char> = text.chars().collect();
    for i in 0..chars.len() {
        if chars[i] == '\\' {
            let next = chars.get(i + 1).copied();
            if !matches!(next, Some('\\' | '"' | '\'' | ' ' | '\t' | '\r' | '\n') | None) {
                protected.push('/');
                continue;
            }
        }
        protected.push(chars[i]);
    }
    let mut out = Vec::new();
    let mut cur = String::new();
    let mut quote: Option<char> = None;
    let mut in_word = false;
    let pchars: Vec<char> = protected.chars().collect();
    let mut i = 0;
    while i < pchars.len() {
        let ch = pchars[i];
        if let Some(q) = quote {
            if q == '"' && ch == '\\' && i + 1 < pchars.len() {
                cur.push(pchars[i + 1]);
                i += 2;
                continue;
            }
            if ch == q {
                quote = None;
            } else {
                cur.push(ch);
            }
        } else if ch == '\'' || ch == '"' {
            quote = Some(ch);
            in_word = true;
        } else if ch == '\\' && i + 1 < pchars.len() {
            cur.push(pchars[i + 1]);
            in_word = true;
            i += 2;
            continue;
        } else if ch.is_whitespace() {
            if in_word {
                out.push(std::mem::take(&mut cur));
                in_word = false;
            }
        } else {
            cur.push(ch);
            in_word = true;
        }
        i += 1;
    }
    if quote.is_some() {
        return Vec::new();
    }
    if in_word {
        out.push(cur);
    }
    out
}

fn segment_tokens(text: &str) -> Vec<String> {
    static ASSIGN_RE: OnceLock<Regex> = OnceLock::new();
    let assign = ASSIGN_RE.get_or_init(|| Regex::new(r"^[A-Za-z_][A-Za-z0-9_]*=").expect("valid regex"));
    let mut toks = shell_split(text);
    while !toks.is_empty() {
        if PREFIX_PROGRAMS.contains(&toks[0].as_str()) || assign.is_match(&toks[0]) {
            toks.remove(0);
        } else if toks[0] == "cd" && toks.len() >= 2 {
            toks.drain(0..2);
        } else {
            break;
        }
    }
    toks
}

fn canon_tokens(tokens: &[String]) -> Vec<String> {
    static PY_EXE_RE: OnceLock<Regex> = OnceLock::new();
    static PY_FLAG_RE: OnceLock<Regex> = OnceLock::new();
    if tokens.is_empty() {
        return Vec::new();
    }
    let py_exe = PY_EXE_RE.get_or_init(|| Regex::new(r"(?i)^python(?:\d+(?:\.\d+)?)?$").expect("valid regex"));
    let py_flag = PY_FLAG_RE.get_or_init(|| Regex::new(r"^-3(?:\.\d+)?$").expect("valid regex"));
    let head_raw = tokens[0].replace('\\', "/");
    let head_base = head_raw.rsplit('/').next().unwrap_or(&head_raw);
    let head_low = head_base
        .to_ascii_lowercase()
        .strip_suffix(".exe")
        .map(String::from)
        .unwrap_or_else(|| head_base.to_ascii_lowercase());
    let mut rest: Vec<String> = tokens[1..].to_vec();
    let head = if head_low == "py" {
        if rest.first().is_some_and(|r| py_flag.is_match(r)) {
            rest.remove(0);
        }
        "python".to_string()
    } else if py_exe.is_match(&head_low) {
        "python".to_string()
    } else if head_base.to_ascii_lowercase().ends_with(".exe") {
        head_low
    } else {
        head_base.to_string()
    };
    if head == "python" {
        while rest.first().is_some_and(|r| PY_BENIGN_FLAGS.contains(&r.as_str())) {
            rest.remove(0);
        }
    }
    let mut out = Vec::with_capacity(1 + rest.len());
    out.push(head);
    for tok in rest {
        let mut clean = tok.replace('\\', "/");
        while clean.starts_with("./") && clean.len() > 2 {
            clean = clean[2..].to_string();
        }
        out.push(clean);
    }
    out
}

fn is_pipefail_enable(toks: &[String]) -> bool {
    if toks.first().map(String::as_str) != Some("set") {
        return false;
    }
    let mut i = 1;
    while i < toks.len() {
        let t = toks[i].as_str();
        if t.starts_with('-') && t.contains('o') && toks.get(i + 1).map(String::as_str) == Some("pipefail") {
            return true;
        }
        if t == "-opipefail" {
            return true;
        }
        i += 1;
    }
    false
}

fn parse_command_segments(command: &str) -> Vec<(Vec<String>, String)> {
    let raw = split_segments(command);
    let mut kept = Vec::new();
    for (seg, sep) in raw {
        let toks = segment_tokens(&seg);
        if toks.is_empty() {
            continue;
        }
        kept.push((toks, sep));
    }
    kept
}

fn seg_runs(seg: &[String], want: &[String]) -> bool {
    let cs = canon_tokens(seg);
    let cw = canon_tokens(want);
    if cw.is_empty() || cs.len() < cw.len() || cs[..cw.len()] != cw[..] {
        return false;
    }
    for flag in DRY_RUN_FLAGS {
        if cs[cw.len()..].iter().any(|t| t == flag) && !cw.iter().any(|t| t == flag) {
            return false;
        }
    }
    true
}

fn match_command(claim: &str, command: &str) -> Option<CmdMatch> {
    let wanted = parse_command_segments(claim);
    let ran = parse_command_segments(command);
    if wanted.is_empty() || ran.is_empty() {
        return None;
    }
    if !wanted
        .iter()
        .all(|(w, _)| ran.iter().any(|(s, _)| seg_runs(s, w)))
    {
        return None;
    }
    let want_last = &wanted.last().expect("checked invariant").0;
    let last_idx = ran.iter().rposition(|(s, _)| seg_runs(s, want_last))?;
    let trailing = &ran[last_idx + 1..];
    if trailing.is_empty() {
        return Some(CmdMatch {
            terminal: true,
            masked: false,
        });
    }
    let pipefail_before = ran[..last_idx]
        .iter()
        .any(|(toks, _)| is_pipefail_enable(toks));
    let next_sep = trailing[0].1.as_str();
    if next_sep == "||" {
        return Some(CmdMatch {
            terminal: true,
            masked: true,
        });
    }
    if matches!(next_sep, ";" | "\n" | "&") {
        return Some(CmdMatch {
            terminal: false,
            masked: true,
        });
    }
    if next_sep == "|" {
        if pipefail_before && trailing.iter().all(|(_, sep)| sep == "|") {
            return Some(CmdMatch {
                terminal: true,
                masked: false,
            });
        }
        return Some(CmdMatch {
            terminal: false,
            masked: true,
        });
    }
    let has_later_mask = trailing.iter().any(|(_, sep)| {
        matches!(sep.as_str(), "||" | ";" | "\n" | "&") || (sep == "|" && !pipefail_before)
    });
    Some(CmdMatch {
        terminal: false,
        masked: has_later_mask,
    })
}

fn content_text(content: Option<&Value>) -> String {
    match content {
        Some(Value::String(s)) => s.clone(),
        Some(Value::Array(arr)) => arr
            .iter()
            .filter_map(|b| b.get("text").and_then(Value::as_str))
            .collect::<Vec<_>>()
            .join("\n"),
        _ => String::new(),
    }
}

fn parse_transcript(path: &Path, fmt: &str) -> Result<Vec<TraceEvent>, String> {
    let raw = fs::read_to_string(path).map_err(|e| format!("cannot read transcript: {e}"))?;
    let trimmed = raw.strip_prefix('\u{feff}').unwrap_or(&raw);
    let mut rows = Vec::new();
    for (idx, line) in trimmed.lines().enumerate() {
        if line.trim().is_empty() {
            continue;
        }
        let val: Value = serde_json::from_str(line)
            .map_err(|_| format!("transcript line {} is not valid JSON", idx + 1))?;
        if !val.is_object() {
            return Err(format!("transcript line {} is not a JSON object", idx + 1));
        }
        rows.push(val);
    }
    if rows.is_empty() {
        return Err("transcript is empty".to_string());
    }
    let resolved_fmt = if fmt == "auto" {
        let mut scores = [0usize; 3]; // omp, claude, antigravity
        for r in &rows {
            let kind = r.get("type").and_then(Value::as_str).unwrap_or("");
            let has_msg = r.get("message").is_some_and(Value::is_object);
            if kind == "session" || (kind == "message" && has_msg) {
                scores[0] += 1;
            } else if matches!(kind, "assistant" | "user") && has_msg {
                scores[1] += 1;
            }
            if r.get("step_index").is_some() || r.get("tool_calls").is_some_and(Value::is_array) {
                scores[2] += 1;
            }
        }
        let mut ranked = [("omp", scores[0]), ("claude", scores[1]), ("antigravity", scores[2])];
        ranked.sort_by(|a, b| b.1.cmp(&a.1));
        if ranked[0].1 == 0 {
            return Err("unrecognized transcript format".to_string());
        }
        if ranked[0].1 == ranked[1].1 {
            return Err("ambiguous transcript format; pass --transcript-format".to_string());
        }
        ranked[0].0
    } else if matches!(fmt, "omp" | "claude" | "antigravity") {
        fmt
    } else {
        return Err(format!("unknown transcript format: {fmt}"));
    };

    static OMP_EXIT: OnceLock<Regex> = OnceLock::new();
    static CLAUDE_EXIT: OnceLock<Regex> = OnceLock::new();
    static AGY_EXIT: OnceLock<Regex> = OnceLock::new();
    static AGY_OUT: OnceLock<Regex> = OnceLock::new();
    let omp_exit = OMP_EXIT.get_or_init(|| Regex::new(r"exited with code (-?\d+)").expect("valid regex"));
    let claude_exit = CLAUDE_EXIT.get_or_init(|| Regex::new(r"^Exit code (-?\d+)").expect("valid regex"));
    let agy_exit = AGY_EXIT.get_or_init(|| Regex::new(r"(?m)^Command exited with code (-?\d+)\.?[ \t]*$").expect("valid regex"));
    let agy_out = AGY_OUT.get_or_init(|| Regex::new(r"(?m)^Command output:[ \t]*\r?\n").expect("valid regex"));

    let mut events: Vec<TraceEvent> = Vec::new();
    match resolved_fmt {
        "omp" => {
            let mut pending: BTreeMap<String, usize> = BTreeMap::new();
            for (idx, row) in rows.iter().enumerate() {
                if row.get("type").and_then(Value::as_str) != Some("message") {
                    continue;
                }
                let Some(msg) = row.get("message").and_then(Value::as_object) else {
                    continue;
                };
                match msg.get("role").and_then(Value::as_str) {
                    Some("assistant") => {
                        if let Some(arr) = msg.get("content").and_then(Value::as_array) {
                            for blk in arr {
                                if blk.get("type").and_then(Value::as_str) == Some("toolCall")
                                    && blk.get("name").and_then(Value::as_str) == Some("bash")
                                {
                                    if let Some(cmd) = blk.pointer("/arguments/command").and_then(Value::as_str) {
                                        let ev_idx = events.len();
                                        events.push(TraceEvent {
                                            command: cmd.to_string(),
                                            exit_code: None,
                                            output_hash: None,
                                            index: idx,
                                        });
                                        if let Some(id) = blk.get("id").and_then(Value::as_str) {
                                            pending.insert(id.to_string(), ev_idx);
                                        }
                                    }
                                }
                            }
                        }
                    }
                    Some("toolResult") => {
                        if let Some(id) = msg.get("toolCallId").and_then(Value::as_str) {
                            if let Some(ev_idx) = pending.remove(id) {
                                let text = content_text(msg.get("content"));
                                events[ev_idx].output_hash = Some(output_hash(&text));
                                if let Some(ec) = msg.get("details").and_then(|d| d.get("exitCode")).and_then(Value::as_i64) {
                                    events[ev_idx].exit_code = Some(ec);
                                } else if msg.get("isError").and_then(Value::as_bool) == Some(true) {
                                    events[ev_idx].exit_code = omp_exit
                                        .captures(&text)
                                        .and_then(|c| c[1].parse::<i64>().ok());
                                } else if msg.get("isError").and_then(Value::as_bool) == Some(false)
                                    && !msg.get("details").and_then(|d| d.get("async")).and_then(Value::as_bool).unwrap_or(false)
                                {
                                    events[ev_idx].exit_code = Some(0);
                                }
                            }
                        }
                    }
                    _ => {}
                }
            }
        }
        "claude" => {
            let mut pending: BTreeMap<String, (usize, bool)> = BTreeMap::new();
            for (idx, row) in rows.iter().enumerate() {
                let kind = row.get("type").and_then(Value::as_str).unwrap_or("");
                if !matches!(kind, "assistant" | "user") {
                    continue;
                }
                let Some(arr) = row.pointer("/message/content").and_then(Value::as_array) else {
                    continue;
                };
                for blk in arr {
                    if kind == "assistant"
                        && blk.get("type").and_then(Value::as_str) == Some("tool_use")
                        && matches!(blk.get("name").and_then(Value::as_str), Some("Bash" | "PowerShell"))
                    {
                        if let Some(cmd) = blk.pointer("/input/command").and_then(Value::as_str) {
                            let bg = blk.pointer("/input/run_in_background").and_then(Value::as_bool).unwrap_or(false);
                            let ev_idx = events.len();
                            events.push(TraceEvent {
                                command: cmd.to_string(),
                                exit_code: None,
                                output_hash: None,
                                index: idx,
                            });
                            if let Some(id) = blk.get("id").and_then(Value::as_str) {
                                pending.insert(id.to_string(), (ev_idx, bg));
                            }
                        }
                    } else if kind == "user" && blk.get("type").and_then(Value::as_str) == Some("tool_result") {
                        if let Some(id) = blk.get("tool_use_id").and_then(Value::as_str) {
                            if let Some((ev_idx, bg)) = pending.remove(id) {
                                let text = content_text(blk.get("content"));
                                events[ev_idx].output_hash = Some(output_hash(&text));
                                let interrupted = row.pointer("/toolUseResult/interrupted").and_then(Value::as_bool).unwrap_or(false);
                                if !bg && !interrupted {
                                    if blk.get("is_error").and_then(Value::as_bool) == Some(true) {
                                        events[ev_idx].exit_code = claude_exit
                                            .captures(&text)
                                            .and_then(|c| c[1].parse::<i64>().ok());
                                    } else if blk.get("is_error").and_then(Value::as_bool) == Some(false) {
                                        events[ev_idx].exit_code = Some(0);
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
        "antigravity" => {
            let is_planner = |r: &Value| {
                r.get("tool_calls").is_some_and(Value::is_array)
                    || (r.get("source").and_then(Value::as_str) == Some("MODEL")
                        && r.get("type").and_then(Value::as_str) == Some("PLANNER_RESPONSE"))
            };
            let mut idx = 0;
            while idx < rows.len() {
                let row = &rows[idx];
                idx += 1;
                let Some(calls) = row.get("tool_calls").and_then(Value::as_array) else {
                    continue;
                };
                let mut batch = Vec::new();
                for call in calls {
                    if call.get("name").and_then(Value::as_str) == Some("run_command") {
                        if let Some(cmd) = call.pointer("/args/CommandLine").and_then(Value::as_str) {
                            let ev_idx = events.len();
                            events.push(TraceEvent {
                                command: cmd.to_string(),
                                exit_code: None,
                                output_hash: None,
                                index: idx - 1,
                            });
                            batch.push(ev_idx);
                        }
                    }
                }
                let mut results = Vec::new();
                while idx < rows.len() && !is_planner(&rows[idx]) {
                    if let Some(content) = rows[idx].get("content").and_then(Value::as_str) {
                        if let Some(cap) = agy_exit.captures(content) {
                            let code = cap[1].parse::<i64>().unwrap_or(1);
                            let after = cap.get(0).expect("regex capture group").end();
                            let body_start = agy_out
                                .find(&content[after..])
                                .map(|m| after + m.end())
                                .unwrap_or(after);
                            results.push((code, output_hash(&content[body_start..])));
                        }
                    }
                    idx += 1;
                }
                if !batch.is_empty() && results.len() == batch.len() {
                    for (ev_idx, (code, digest)) in batch.into_iter().zip(results) {
                        events[ev_idx].exit_code = Some(code);
                        events[ev_idx].output_hash = Some(digest);
                    }
                }
            }
        }
        _ => {}
    }
    Ok(events)
}

fn check_claims(events: &[TraceEvent], checks: &[(String, i64)]) -> Vec<String> {
    let mut issues = Vec::new();
    for (cmd, claimed) in checks {
        let claim = normalize_command(cmd);
        let hits: Vec<(&TraceEvent, CmdMatch)> = events
            .iter()
            .filter_map(|e| match_command(cmd, &e.command).map(|m| (e, m)))
            .collect();
        if hits.is_empty() {
            issues.push(format!("receipt-check-not-run: {}", clip(&claim)));
            continue;
        }
        if let Some((_, last_m)) = hits.last() {
            if last_m.masked {
                issues.push(format!(
                    "receipt-exit-masked: {} claimed {} but last matching run masks its exit code",
                    clip(&claim),
                    claimed
                ));
                continue;
            }
        }
        let unmasked_terminal: Vec<(&TraceEvent, CmdMatch)> = hits
            .iter()
            .copied()
            .filter(|(_, m)| m.terminal && !m.masked)
            .collect();
        if unmasked_terminal.is_empty() {
            if hits.iter().any(|(_, m)| m.masked) {
                issues.push(format!(
                    "receipt-exit-masked: {} claimed {} but every matching run masks its exit code",
                    clip(&claim),
                    claimed
                ));
            } else {
                issues.push(format!(
                    "receipt-check-non-terminal: {} never ran as a terminal unmasked command",
                    clip(&claim)
                ));
            }
            continue;
        }
        let Some((last_ev, _)) = unmasked_terminal.last() else {
            continue;
        };
        match last_ev.exit_code {
            Some(actual) if actual == *claimed => {}
            Some(actual) => {
                issues.push(format!(
                    "receipt-exit-mismatch: {} claimed {} saw {}",
                    clip(&claim),
                    claimed,
                    actual
                ));
            }
            None => {
                issues.push(format!(
                    "receipt-exit-unknown: {} claimed {} but last matching run has no recorded exit code",
                    clip(&claim),
                    claimed
                ));
            }
        }
    }
    issues
}

fn find_loops(events: &[TraceEvent]) -> Vec<LoopStreak> {
    let mut streaks: BTreeMap<(String, Option<String>), usize> = BTreeMap::new();
    let mut items: Vec<LoopStreak> = Vec::new();
    let mut reported: Vec<usize> = Vec::new();

    for ev in events {
        let Some(code) = ev.exit_code else { continue };
        let cmd_norm = normalize_command(&ev.command);
        if code == 0 {
            let keys: Vec<(String, Option<String>)> = streaks
                .keys()
                .filter(|(c, _)| match_command(c, &ev.command).is_some_and(|m| !m.masked))
                .cloned()
                .collect();
            for k in keys {
                if let Some(slot) = streaks.remove(&k) {
                    items[slot].resolved = true;
                }
            }
            continue;
        }
        let key = (cmd_norm.clone(), ev.output_hash.clone());
        let slot = if let Some(&s) = streaks.get(&key) {
            s
        } else {
            let s = items.len();
            items.push(LoopStreak {
                command: cmd_norm,
                failures: 0,
                resolved: false,
            });
            streaks.insert(key, s);
            s
        };
        items[slot].failures += 1;
        if items[slot].failures == LOOP_THRESHOLD {
            reported.push(slot);
        }
    }
    reported.into_iter().map(|s| items[s].clone()).collect()
}

pub fn verify_receipt(
    root: &Path,
    manifest: Option<&SliceManifest>,
    receipt: &Value,
    strict: bool,
    trace_events: Option<&[TraceEvent]>,
) -> Result<Value, String> {
    let mut issues: Vec<String> = Vec::new();
    let mut warnings: Vec<String> = Vec::new();
    let obj = receipt
        .as_object()
        .ok_or_else(|| "Worker Receipt must be a JSON object".to_string())?;

    let status = obj.get("status").and_then(Value::as_str).unwrap_or("");
    if !STATUSES.contains(&status) {
        issues.push("status must be DONE, BLOCKED, or NEEDS_CONTRACT_CHANGE".to_string());
    }
    let mut declared = BTreeSet::new();
    match obj.get("files_touched").and_then(Value::as_array) {
        Some(arr)
            if arr
                .iter()
                .all(|v| v.as_str().is_some_and(is_repo_relative)) =>
        {
            for v in arr {
                let s = v.as_str().expect("checked invariant");
                if !is_scratch(s) {
                    declared.insert(s.to_string());
                }
            }
        }
        _ => issues.push("files_touched must be a list of repo-relative paths".to_string()),
    }

    let base_head = manifest
        .and_then(|m| m.base_head.clone())
        .or_else(|| git_head(root));
    let actual = changed_files(root, base_head.as_deref())?;
    for p in actual.difference(&declared) {
        issues.push(format!("undeclared dirty file: {p}"));
    }
    if strict {
        for p in declared.difference(&actual) {
            issues.push(format!("declared file has no Git change: {p}"));
        }
    }
    if let Some(m) = manifest {
        let pats: Vec<Regex> = m
            .owned_globs
            .iter()
            .map(|g| compile_glob(g))
            .collect::<Result<Vec<_>, _>>()?;
        for p in actual.union(&declared) {
            if !owns(p, &pats) {
                issues.push(format!("out-of-slice file: {p}"));
            }
        }
    }

    let mut checks_parsed: Option<Vec<(String, i64)>> = None;
    if let Some(arr) = obj.get("checks_ran").and_then(Value::as_array) {
        let mut parsed = Vec::new();
        let mut valid = true;
        for c in arr {
            let Some(co) = c.as_object() else {
                valid = false;
                break;
            };
            let cmd = co.get("cmd").and_then(Value::as_str).unwrap_or("");
            let code = co.get("exit_code").and_then(Value::as_i64);
            if cmd.trim().is_empty() || code.is_none() || co.get("exit_code").is_some_and(Value::is_boolean) {
                valid = false;
                break;
            }
            parsed.push((cmd.to_string(), code.expect("checked invariant")));
        }
        if valid {
            checks_parsed = Some(parsed);
        }
    }
    if let Some(checks) = checks_parsed {
        let deferred_val = obj.get("deferred_to_build_owner");
        let deferred_ok = match deferred_val {
            None => Some(false),
            Some(Value::Bool(b)) => Some(*b),
            _ => None,
        };
        match deferred_ok {
            None => issues.push("only a registered non-build-owner may set deferred_to_build_owner".to_string()),
            Some(true) if manifest.map_or(true, |m| m.build_owner) => {
                issues.push("only a registered non-build-owner may set deferred_to_build_owner".to_string());
            }
            Some(deferred) => {
                if status == "DONE" {
                    for (cmd, ec) in &checks {
                        if *ec != 0 {
                            issues.push(format!("failed check ({ec}): {cmd}"));
                        }
                    }
                    if checks.is_empty() && !(deferred && manifest.is_some_and(|m| !m.build_owner)) {
                        issues.push(
                            "DONE requires a passing check or deferral to the build owner"
                                .to_string(),
                        );
                    }
                }
            }
        }
        if let Some(events) = trace_events {
            issues.extend(check_claims(events, &checks));
            for lp in find_loops(events) {
                let msg = format!(
                    "loop-detected: {} failed {} times identically",
                    clip(&lp.command),
                    lp.failures
                );
                if status == "DONE" && !lp.resolved {
                    issues.push(msg);
                } else {
                    warnings.push(msg);
                }
            }
        }
    } else {
        issues.push("checks_ran must be a list of {cmd, exit_code} entries".to_string());
    }

    let actual_vec: Vec<String> = actual.into_iter().collect();
    let mut out = json!({
        "ok": issues.is_empty(),
        "violations": issues,
        "actual_files": actual_vec,
    });
    if trace_events.is_some() {
        out["warnings"] = json!(warnings);
    }
    Ok(out)
}

pub fn init_slice(
    root: &Path,
    worker: &str,
    owned_csv: &str,
    build_owner: bool,
    force: bool,
) -> Result<Value, String> {
    let resolved = dmb_core::paths::real_path(root);
    let path = slice_path(&resolved, worker)?;
    let raw_globs: Vec<String> = owned_csv.split(',').map(String::from).collect();
    let globs = clean_owned_globs(&raw_globs)?;
    if let Ok(m) = fs::symlink_metadata(&path) {
        if m.file_type().is_symlink() {
            return Err(format!("refusing to write a symlinked slice path: {}", path.display()));
        }
    }
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent).map_err(|e| e.to_string())?;
    }
    let manifest = SliceManifest {
        schema_version: 1,
        worker_id: worker.to_string(),
        owned_globs: globs,
        build_owner,
        base_head: git_head(&resolved),
        created_at: now_iso8601(),
    };
    let encoded = format!("{}\n", serde_json::to_string_pretty(&manifest).expect("valid json"));
    let mut opts = OpenOptions::new();
    opts.write(true);
    if force {
        opts.create(true).truncate(true);
    } else {
        opts.create_new(true);
    }
    let mut fh = opts.open(&path).map_err(|e| {
        if e.kind() == io::ErrorKind::AlreadyExists {
            format!("slice already exists: {}; use --force to replace it", path.display())
        } else {
            e.to_string()
        }
    })?;
    fh.write_all(encoded.as_bytes()).map_err(|e| e.to_string())?;
    Ok(json!({
        "ok": true,
        "path": path.to_string_lossy(),
        "schema_version": manifest.schema_version,
        "worker_id": manifest.worker_id,
        "owned_globs": manifest.owned_globs,
        "build_owner": manifest.build_owner,
        "base_head": manifest.base_head,
        "created_at": manifest.created_at,
    }))
}

pub fn run(args: &[String]) -> ExitCode {
    let options = if args.first().is_some_and(|a| matches!(a.as_str(), "init-slice" | "check-write" | "verify-receipt")) { &args[1..] } else { args };
    if let Some(code) = crate::util::gate_args("worker", options, "dmb gate worker <init-slice|check-write|verify-receipt> [--root DIR] [--worker ID] [--owned GLOBS] [--path PATH] [--receipt-file FILE] [--from-text FILE] [--transcript FILE] [--transcript-format FORMAT] [--build-owner] [--force] [--receipt-stdin] [--strict] [--json]", &["--build-owner", "--force", "--receipt-stdin", "--strict", "--json"], &["--root", "--worker", "--owned", "--path", "--receipt-file", "--from-text", "--transcript", "--transcript-format"], 0, false, false) { return code; }
    let Some(action) = args.first().map(String::as_str) else {
        eprintln!("Usage: dmb-gate worker <init-slice|check-write|verify-receipt> --root DIR ...");
        return ExitCode::from(2);
    };
    let mut root = PathBuf::from(".");
    let mut worker: Option<String> = None;
    let mut owned = String::new();
    let mut build_owner = false;
    let mut force = false;
    let mut target_path = String::new();
    let mut receipt_file: Option<PathBuf> = None;
    let mut from_text: Option<PathBuf> = None;
    let mut receipt_stdin = false;
    let mut strict = false;
    let mut transcript: Option<PathBuf> = None;
    let mut transcript_format = "auto".to_string();
    let mut as_json = false;

    let mut i = 1;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--worker" if i + 1 < args.len() => {
                worker = Some(args[i + 1].clone());
                i += 2;
            }
            "--owned" if i + 1 < args.len() => {
                owned = args[i + 1].clone();
                i += 2;
            }
            "--path" if i + 1 < args.len() => {
                target_path = args[i + 1].clone();
                i += 2;
            }
            "--receipt-file" if i + 1 < args.len() => {
                receipt_file = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "--from-text" if i + 1 < args.len() => {
                from_text = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "--transcript" if i + 1 < args.len() => {
                transcript = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "--transcript-format" if i + 1 < args.len() => {
                transcript_format = args[i + 1].clone();
                i += 2;
            }
            "--build-owner" => {
                build_owner = true;
                i += 1;
            }
            "--force" => {
                force = true;
                i += 1;
            }
            "--receipt-stdin" => {
                receipt_stdin = true;
                i += 1;
            }
            "--strict" => {
                strict = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            _ => i += 1,
        }
    }

    let result: Value = (|| -> Result<Value, String> {
        let resolved = dmb_core::paths::real_path(&root);
        if !resolved.is_dir() {
            return Err(format!("project root is not a directory: {}", resolved.display()));
        }
        match action {
            "init-slice" => {
                let w = worker.as_deref().ok_or("init-slice requires --worker")?;
                if owned.is_empty() {
                    return Err("init-slice requires --owned".to_string());
                }
                init_slice(&resolved, w, &owned, build_owner, force)
            }
            "check-write" => {
                let w = worker.as_deref().ok_or("check-write requires --worker")?;
                if target_path.is_empty() {
                    return Err("check-write requires --path".to_string());
                }
                let issue = check_write_issue(&resolved, w, &target_path)?;
                Ok(json!({
                    "ok": issue.is_none(),
                    "reason": issue.unwrap_or_else(|| "write is inside the slice".to_string()),
                }))
            }
            "verify-receipt" => {
                let manifest = match worker.as_deref() {
                    Some(w) => match load_slice(&resolved, w)? {
                        Some(m) => Some(m),
                        None => return Err(format!("no slice manifest for worker {w:?}")),
                    },
                    None => None,
                };
                let raw = if receipt_stdin {
                    let mut s = String::new();
                    io::stdin().read_to_string(&mut s).map_err(|e| e.to_string())?;
                    s
                } else if let Some(p) = receipt_file.or(from_text) {
                    fs::read_to_string(&p).map_err(|e| format!("cannot read {}: {e}", p.display()))?
                } else {
                    return Err("verify-receipt requires --receipt-file, --from-text, or --receipt-stdin".to_string());
                };
                let rec = extract_receipt(&raw)?;
                let events = match transcript {
                    Some(tp) => Some(parse_transcript(&tp, &transcript_format)?),
                    None => None,
                };
                verify_receipt(&resolved, manifest.as_ref(), &rec, strict, events.as_deref())
            }
            other => Err(format!("unknown worker action '{other}'")),
        }
    })()
    .unwrap_or_else(|e| json!({"ok": false, "reason": e}));

    let ok = result["ok"].as_bool().unwrap_or(false);
    if as_json {
        println!("{}", serde_json::to_string(&result).expect("valid json"));
    } else if let Some(viols) = result.get("violations").and_then(Value::as_array).filter(|v| !v.is_empty()) {
        for v in viols {
            if let Some(s) = v.as_str() {
                println!("{s}");
            }
        }
    } else {
        let msg = result
            .get("reason")
            .or_else(|| result.get("path"))
            .and_then(Value::as_str)
            .unwrap_or("Worker Receipt verified");
        println!("{msg}");
    }
    if !as_json {
        if let Some(warns) = result.get("warnings").and_then(Value::as_array) {
            for w in warns {
                if let Some(s) = w.as_str() {
                    eprintln!("warning: {s}");
                }
            }
        }
    }
    if ok {
        ExitCode::SUCCESS
    } else if action == "check-write" {
        ExitCode::from(2)
    } else {
        ExitCode::from(1)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn fences_worker_writes_and_verifies_receipt_with_transcript_audit() {
        let repo = crate::testing::TestRepo::new("worker-gate");
        let root = &repo.0;
        git_output(root, &["init", "-q", "-b", "main"]).unwrap();
        fs::create_dir_all(root.join("src")).unwrap();
        fs::write(root.join("src/a.rs"), "pub fn a() {}\n").unwrap();
        git_output(root, &["add", "."]).unwrap();
        git_output(
            root,
            &["-c", "user.name=T", "-c", "user.email=t@e.com", "commit", "-qm", "init"],
        )
        .unwrap();

        let init = init_slice(root, "w1", "src/**,Cargo.toml", false, false).unwrap();
        assert_eq!(init["ok"], true);
        assert!(check_write_issue(root, "w1", "src/a.rs").unwrap().is_none());
        assert!(check_write_issue(root, "w1", ".scratch/note.txt").unwrap().is_none());
        assert!(check_write_issue(root, "w1", "README.md").unwrap().is_some());
        assert!(check_write_issue(root, "w1", "../escape.rs").unwrap().is_some());

        // Edit file inside slice and verify receipt against transcript
        fs::write(root.join("src/a.rs"), "pub fn a() -> i32 { 1 }\n").unwrap();
        let receipt = json!({
            "status": "DONE",
            "files_touched": ["src/a.rs"],
            "checks_ran": [{"cmd": "cargo test -p dmb-gate", "exit_code": 0}],
        });
        let manifest = load_slice(root, "w1").unwrap().unwrap();
        let tr = root.join(".scratch/trace.jsonl");
        fs::write(
            &tr,
            r#"{"type":"session","id":"1"}
{"type":"message","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"cargo test -p dmb-gate"}}]}}
{"type":"message","message":{"role":"toolResult","toolCallId":"c1","isError":false,"details":{"exitCode":0},"content":"ok"}}
"#,
        )
        .unwrap();
        let events = parse_transcript(&tr, "auto").unwrap();
        let verified = verify_receipt(root, Some(&manifest), &receipt, true, Some(&events)).unwrap();
        assert_eq!(verified["ok"], true, "{verified}");

        // Masked || true claim must be caught!
        let tr_masked = root.join(".scratch/trace-masked.jsonl");
        fs::write(
            &tr_masked,
            r#"{"type":"session","id":"2"}
{"type":"message","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"cargo test -p dmb-gate || true"}}]}}
{"type":"message","message":{"role":"toolResult","toolCallId":"c1","isError":false,"details":{"exitCode":0},"content":"FAILED"}}
"#,
        )
        .unwrap();
        let masked_events = parse_transcript(&tr_masked, "omp").unwrap();
        let bad = verify_receipt(root, Some(&manifest), &receipt, true, Some(&masked_events)).unwrap();
        assert_eq!(bad["ok"], false);
        assert!(bad["violations"].as_array().unwrap().iter().any(|v| v.as_str().unwrap().contains("receipt-exit-masked")));
    }

    #[test]
    fn blocks_protected_control_plane_paths_inside_scratch() {
        let repo = crate::testing::TestRepo::new("worker-gate-ctrl");
        let root = &repo.0;
        git_output(root, &["init", "-q", "-b", "main"]).unwrap();
        fs::create_dir_all(root.join("src")).unwrap();
        fs::write(root.join("src/a.rs"), "pub fn a() {}\n").unwrap();
        git_output(root, &["add", "."]).unwrap();
        git_output(
            root,
            &["-c", "user.name=T", "-c", "user.email=t@e.com", "commit", "-qm", "init"],
        )
        .unwrap();
        init_slice(root, "w1", "src/**,.scratch/**", false, false).unwrap();

        for denied in [
            ".scratch/slices/w1.json",
            ".scratch/slices/other.json",
            ".scratch/dmb-ci-cache.kv",
            ".scratch/ui-gate/ui-gate-receipt.json",
            ".scratch/spec-rubric/spec.db",
            ".scratch/code-quality/receipt.json",
        ] {
            let issue = check_write_issue(root, "w1", denied).unwrap();
            assert!(
                issue.as_deref().is_some_and(|s| s.contains("protected control-plane")),
                "expected control-plane block for {denied}, got {issue:?}"
            );
        }
        // Non-control-plane scratch notes remain allowed
        assert!(check_write_issue(root, "w1", ".scratch/notes.txt").unwrap().is_none());
    }

    #[test]
    fn check_claims_fails_closed_on_none_exit_semicolon_pipe_non_terminal_and_stale_pass() {
        let make = |cmd: &str, code: Option<i64>| TraceEvent {
            index: 0,
            command: cmd.to_string(),
            exit_code: code,
            output_hash: None,
        };
        let check = vec![("cargo test -p dmb-gate".to_string(), 0)];

        // 1. Exit code None must fail closed
        let issues = check_claims(&[make("cargo test -p dmb-gate", None)], &check);
        assert!(
            issues.iter().any(|s| s.contains("receipt-exit-unknown")),
            "None exit code must fail closed: {issues:?}"
        );

        // 2. Trailing `; true` masks exit code
        let issues = check_claims(&[make("cargo test -p dmb-gate ; true", Some(0))], &check);
        assert!(
            issues.iter().any(|s| s.contains("receipt-exit-masked")),
            "semicolon masking must fail closed: {issues:?}"
        );

        // 3. Pipe `| cat` without pipefail masks exit code
        let issues = check_claims(&[make("cargo test -p dmb-gate | cat", Some(0))], &check);
        assert!(
            issues.iter().any(|s| s.contains("receipt-exit-masked")),
            "pipe without pipefail must fail closed: {issues:?}"
        );

        // 4. Pipe WITH `set -o pipefail` succeeds when exit code is 0
        let issues = check_claims(
            &[make("set -o pipefail && cargo test -p dmb-gate | cat", Some(0))],
            &check,
        );
        assert!(issues.is_empty(), "pipefail pipeline should pass: {issues:?}");

        // 5. Non-terminal command (`&& other`) must not pass silently
        let issues = check_claims(&[make("cargo test -p dmb-gate && cargo clippy", Some(0))], &check);
        assert!(
            issues.iter().any(|s| s.contains("receipt-check-non-terminal")),
            "non-terminal command must fail closed: {issues:?}"
        );

        // 6. Stale pass followed by failing LAST run must fail closed
        let issues = check_claims(
            &[
                make("cargo test -p dmb-gate", Some(0)),
                make("cargo test -p dmb-gate", Some(1)),
            ],
            &check,
        );
        assert!(
            issues.iter().any(|s| s.contains("receipt-exit-mismatch")),
            "stale pass before failing last run must fail closed: {issues:?}"
        );

        // 7. Dry-run flag (`--no-run`) must not satisfy claimed test run
        let issues = check_claims(&[make("cargo test -p dmb-gate --no-run", Some(0))], &check);
        assert!(
            issues.iter().any(|s| s.contains("receipt-check-not-run")),
            "--no-run must not satisfy claimed test run: {issues:?}"
        );
    }

    #[test]
    fn protects_all_control_planes_normalizes_trailing_slash_and_blocks_background_and_short_dry_run() {
        for p in [
            ".scratch/f2p/run.json",
            ".scratch/reward-guard/demo/reward-guard.db",
            ".scratch/sim/state.json",
            ".scratch/deepmode-memory.db",
            ".scratch/deepmode-memory.db-wal",
            ".scratch/deepmode-memory.db-shm",
            ".scratch/slices/",
        ] {
            assert!(
                is_protected_control_plane(p),
                "expected {p:?} to be protected control-plane"
            );
        }
        let repo = crate::testing::TestRepo::new("worker-rel-slash");
        let root = dmb_core::paths::real_path(&repo.0);
        let rel = relative_to_root(&root, Path::new(&format!("{}/.scratch/slices/", root.display())));
        assert_eq!(rel, ".scratch/slices");
        assert!(is_protected_control_plane(&rel));

        let make = |cmd: &str, code: Option<i64>| TraceEvent {
            index: 0,
            command: cmd.to_string(),
            exit_code: code,
            output_hash: Some("deadbeef".to_string()),
        };
        let py_check = vec![("pytest".to_string(), 0i64)];
        // Standalone & masks exit code (both trailing and chained)
        assert!(
            check_claims(&[make("pytest & true", Some(0))], &py_check)
                .iter()
                .any(|s| s.contains("receipt-exit-masked"))
        );
        assert!(
            check_claims(&[make("pytest &", Some(0))], &py_check)
                .iter()
                .any(|s| s.contains("receipt-exit-masked"))
        );
        // Redirections 2>&1 and &> are NOT masking separators
        assert!(check_claims(&[make("pytest 2>&1", Some(0))], &py_check).is_empty());
        assert!(check_claims(&[make("pytest &> out.log", Some(0))], &py_check).is_empty());
        // --co and -V are rejected as dry-run flags
        assert!(
            check_claims(&[make("pytest --co", Some(0))], &py_check)
                .iter()
                .any(|s| s.contains("receipt-check-not-run"))
        );
        assert!(
            check_claims(&[make("pytest -V", Some(0))], &py_check)
                .iter()
                .any(|s| s.contains("receipt-check-not-run"))
        );
    }
}
