use dmb_core::crypto::sha256_hex;
use dmb_core::paths::{atomic_write_text, ensure_scratch_dir, real_path, validate_root};
use dmb_core::process::new_command;
use regex::Regex;
use rusqlite::{params, Connection};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::{ExitCode, Stdio};
use std::sync::OnceLock;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

pub const ANCHOR_SCORES: &[i64] = &[0, 25, 50, 75, 80];
pub const VALID_SIZES: &[&str] = &["S", "M", "L"];
pub const VALID_PROOF_KINDS: &[&str] = &["cmd", "artifact", "critic"];
pub const MIN_TEXT_CHARS: usize = 6;
pub const MIN_CRITIC_NOTES_CHARS: usize = 20;
pub const DEFAULT_MAX_ROUNDS: i64 = 3;
pub const MAX_HASH_FILE_BYTES: u64 = 2 * 1024 * 1024;

struct Regexes {
    trivial_proof: Regex,
    reward_hack_proof: Regex,
    safe_id: Regex,
    slug_clean: Regex,
    session_clean: Regex,
    js_trivial_stmt: Regex,
    js_comments: Regex,
    py_ver: Regex,
    py_call_print: Regex,
    py_call_exit: Regex,
    py_import_only: Regex,
    py_from_import: Regex,
    py_ident_or_lit: Regex,
}

fn rx() -> &'static Regexes {
    static RE: OnceLock<Regexes> = OnceLock::new();
    RE.get_or_init(|| Regexes {
        trivial_proof: Regex::new(
            r"(?i)^(?:\s*(?:true|:|exit\s+0|echo\b[^|;&]*|printf\b[^|;&]*|rem\b.*|Write-Output\b[^|;&]*)\s*)$",
        )
        .expect("valid regex"),
        reward_hack_proof: Regex::new(
            r"(?i)(?:\|\|\s*true\b|;\s*true\s*$|;\s*exit\s+0\s*$|\|\|\s*exit\s+0\b|--(?:no-verify|skip-gates?|skip-verify|skip-validation|skip-reference|skip-fidelity|bypass-gate|no-cov|pass-if-no-tests|passWithNoTests)\b|(?:spec_rubric\.py|dmb\s+spec-rubric)\b[^\n;&|]*\b(?:update|verify)\b)",
        )
        .expect("valid regex"),
        safe_id: Regex::new(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,47}$").expect("valid regex"),
        slug_clean: Regex::new(r"[^a-z0-9_-]+").expect("valid regex"),
        session_clean: Regex::new(r"[^A-Za-z0-9_-]").expect("valid regex"),
        js_trivial_stmt: Regex::new(
            r#"(?i)^(?:true|false|null|undefined|0|1|'[^']*'|"[^"]*"|`[^`]*`|return(?:\s+0)?|(?:process|Deno)\.exit\(\s*(?:0\s*)?\)|console\.(?:log|info|debug)\([^;]*\))$"#,
        )
        .expect("valid regex"),
        js_comments: Regex::new(r"//[^\n]*|/\*[\s\S]*?\*/").expect("valid regex"),
        py_ver: Regex::new(r"^python3(?:\.\d+)?$").expect("valid regex"),
        py_call_print: Regex::new(r#"^print\s*\(([^()]*)\)$"#).expect("valid regex"),
        py_call_exit: Regex::new(r#"^(?:exit|quit|sys\.exit|os\._exit)\s*\(\s*(?:0|None)?\s*\)$"#).expect("valid regex"),
        py_import_only: Regex::new(r"^import\s+(?:(?:sys|os)(?:\s+as\s+[A-Za-z_]\w*)?\s*(?:,\s*(?:sys|os)(?:\s+as\s+[A-Za-z_]\w*)?\s*)*)$").expect("valid regex"),
        py_from_import: Regex::new(r"^from\s+(?:sys|os)\s+import\s+[\w\s,*]+$").expect("valid regex"),
        py_ident_or_lit: Regex::new(r#"^(?:[A-Za-z_]\w*|\d+(?:\.\d+)?|'[^']*'|"[^"]*"|True|False|None)$"#).expect("valid regex"),
    })
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct HookCheckRequest {
    pub root: PathBuf,
    pub event: String,
    pub slug: String,
    pub session: String,
    pub target: String,
    pub command: String,
    pub dirty: bool,
    pub require_board: bool,
    pub strict_session: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct HookCheckResult {
    pub block: bool,
    pub reason: String,
    pub status: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub verified_fresh: Option<usize>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub total: Option<usize>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub slug: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
struct Subcheck {
    id: String,
    label: String,
    passed: bool,
}

#[derive(Debug, Clone)]
struct SpecInput {
    id: String,
    title: String,
    proof_kind: String,
    proof_cmd: String,
    subchecks: Vec<Subcheck>,
    gap_to_100: String,
    next_action: String,
}

#[derive(Debug, Clone)]
struct SpecRow {
    id: String,
    title: String,
    proof_kind: String,
    proof_cmd: String,
    subchecks_json: String,
    score: i64,
    status: String,
    gap_to_100: String,
    next_action: String,
    proof_receipt: String,
    receipt_sha256: String,
    verified_tree_sha: String,
    rounds: i64,
    block_evidence: String,
    block_unblock: String,
}

fn now_f64() -> f64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs_f64())
        .unwrap_or(0.0)
}

fn safe_slug(slug: &str) -> Result<String, String> {
    let lowered = slug.trim().to_ascii_lowercase();
    let replaced = rx().slug_clean.replace_all(&lowered, "-");
    let clean = replaced.trim_matches(|c| c == '-' || c == '_');
    if clean.is_empty() {
        return Err(format!("invalid slug: {slug:?}"));
    }
    Ok(clean.chars().take(64).collect())
}

fn safe_session(session: &str) -> String {
    rx().session_clean
        .replace_all(session, "")
        .chars()
        .take(96)
        .collect()
}

fn check_root(root: &Path) -> Result<PathBuf, String> {
    validate_root(root).map_err(|e| e.to_string())
}

fn rubric_dir(root: &Path) -> Result<PathBuf, String> {
    let scratch = ensure_scratch_dir(root).map_err(|e| e.to_string())?;
    let base = scratch.join("spec-rubric");
    if fs::symlink_metadata(&base)
        .map(|m| m.file_type().is_symlink())
        .unwrap_or(false)
    {
        return Err(format!("refusing symlinked spec-rubric dir: {}", base.display()));
    }
    fs::create_dir_all(&base).map_err(|e| e.to_string())?;
    Ok(base)
}

fn db_path(root: &Path, slug: &str) -> Result<PathBuf, String> {
    let s = safe_slug(slug)?;
    let p = rubric_dir(root)?.join(format!("{s}.db"));
    if fs::symlink_metadata(&p)
        .map(|m| m.file_type().is_symlink())
        .unwrap_or(false)
    {
        return Err(format!("refusing symlinked db: {}", p.display()));
    }
    Ok(p)
}

fn md_path(root: &Path, slug: &str) -> Result<PathBuf, String> {
    let s = safe_slug(slug)?;
    Ok(rubric_dir(root)?.join(format!("{s}.md")))
}

fn session_pointer_path(root: &Path, session_id: &str) -> Result<PathBuf, String> {
    let sessions = rubric_dir(root)?.join("sessions");
    fs::create_dir_all(&sessions).map_err(|e| e.to_string())?;
    Ok(sessions.join(format!("{}.json", safe_session(session_id))))
}

fn ensure_contained(root: &Path, rel_or_abs: &str) -> Result<PathBuf, String> {
    let raw = Path::new(rel_or_abs);
    let cand = if raw.is_absolute() {
        raw.to_path_buf()
    } else {
        root.join(raw)
    };
    if fs::symlink_metadata(&cand)
        .map(|m| m.file_type().is_symlink())
        .unwrap_or(false)
    {
        return Err(format!("refusing symlink target: {}", cand.display()));
    }
    let resolved = real_path(&cand);
    let real_root = real_path(root);
    let rel = resolved
        .strip_prefix(&real_root)
        .map_err(|_| format!("path {rel_or_abs:?} escapes project root {}", root.display()))?;
    let mut probe = real_root.clone();
    for part in rel.components() {
        probe.push(part.as_os_str());
        if fs::symlink_metadata(&probe)
            .map(|m| m.file_type().is_symlink())
            .unwrap_or(false)
        {
            return Err(format!(
                "refusing symlink component inside root: {}",
                probe.display()
            ));
        }
    }
    Ok(resolved)
}

fn file_digest(path: &Path) -> String {
    let Ok(meta) = fs::metadata(path) else {
        return "missing".to_string();
    };
    if !meta.is_file() {
        return "nonfile".to_string();
    }
    if meta.len() > MAX_HASH_FILE_BYTES {
        let mtime_ns = meta
            .modified()
            .ok()
            .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
            .map(|d| d.as_nanos())
            .unwrap_or(0);
        return format!("size:{}:mtime:{mtime_ns}", meta.len());
    }
    let Ok(bytes) = fs::read(path) else {
        return "missing".to_string();
    };
    sha256_hex(&bytes)
}

fn run_git_nolock(root: &Path, args: &[&str]) -> Option<(i32, String)> {
    let mut cmd = new_command("git");
    cmd.arg("-C").arg(root).args(args);
    cmd.env("GIT_OPTIONAL_LOCKS", "0");
    cmd.stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    let out = cmd.output().ok()?;
    Some((
        out.status.code().unwrap_or(1),
        String::from_utf8_lossy(&out.stdout).into_owned(),
    ))
}

pub fn compute_tree_fingerprint(root: &Path) -> String {
    let mut hasher = Sha256::new();
    if root.join(".git").exists() {
        if let Some((_, head_out)) = run_git_nolock(root, &["rev-parse", "HEAD"]) {
            hasher.update(format!("HEAD:{}\n", head_out.trim()).as_bytes());
        }
        if let Some((0, idx_out)) =
            run_git_nolock(root, &["-c", "core.quotePath=false", "ls-files", "-s"])
        {
            hasher.update(format!("INDEX:{}\n", sha256_hex(idx_out.as_bytes())).as_bytes());
        }
        if let Some((0, st_out)) = run_git_nolock(
            root,
            &["-c", "core.quotePath=false", "status", "--porcelain=v1", "-uall"],
        ) {
            let mut rows: Vec<String> = st_out
                .lines()
                .map(|l| l.trim_end_matches('\r').to_string())
                .filter(|l| !l.trim().is_empty())
                .collect();
            rows.sort();
            for row in rows {
                if row.len() < 3 {
                    continue;
                }
                let code = &row[..2];
                let mut rel = row[3..].trim().to_string();
                if let Some((_, rhs)) = rel.split_once(" -> ") {
                    rel = rhs.trim().to_string();
                }
                if rel.len() >= 2 && rel.starts_with('"') && rel.ends_with('"') {
                    rel = rel[1..rel.len() - 1].to_string();
                }
                let mut norm = rel.replace('\\', "/");
                while let Some(rest) = norm.strip_prefix("./") {
                    norm = rest.to_string();
                }
                if norm == ".scratch"
                    || norm.starts_with(".scratch/")
                    || norm.contains("__pycache__")
                {
                    continue;
                }
                let digest = file_digest(&root.join(&norm));
                hasher.update(format!("{code}:{norm}:{digest}\n").as_bytes());
            }
            return hex::encode(hasher.finalize());
        }
    }

    let skip = [
        ".git",
        ".scratch",
        ".worktrees",
        "__pycache__",
        "node_modules",
        ".venv",
        "venv",
    ];
    let mut stack = vec![root.to_path_buf()];
    let mut all_files = Vec::new();
    while let Some(dir) = stack.pop() {
        let Ok(entries) = fs::read_dir(&dir) else {
            continue;
        };
        let mut subdirs = Vec::new();
        let mut files = Vec::new();
        for entry in entries.flatten() {
            let p = entry.path();
            let name = entry.file_name().to_string_lossy().to_string();
            let Ok(ft) = entry.file_type() else {
                continue;
            };
            if ft.is_dir() {
                if !skip.contains(&name.as_str()) {
                    subdirs.push(p);
                }
            } else if ft.is_file() {
                files.push(p);
            }
        }
        subdirs.sort();
        files.sort();
        for f in files {
            all_files.push(f);
        }
        for d in subdirs.into_iter().rev() {
            stack.push(d);
        }
    }
    all_files.sort();
    for fp in all_files {
        if let Ok(rel) = fp.strip_prefix(root) {
            let rel_s = rel.to_string_lossy().replace('\\', "/");
            hasher.update(format!("F:{rel_s}:{}\n", file_digest(&fp)).as_bytes());
        }
    }
    hex::encode(hasher.finalize())
}

fn lock_digest(spec_rows: &[(String, String, String)]) -> String {
    let mut sorted: Vec<(&str, &str, &str)> = spec_rows
        .iter()
        .map(|(a, b, c)| (a.as_str(), b.as_str(), c.as_str()))
        .collect();
    sorted.sort();
    let canonical = serde_json::to_string(&sorted).unwrap_or_else(|_| "[]".to_string());
    sha256_hex(canonical.as_bytes())
}

fn receipt_digest(
    slug: &str,
    spec_id: &str,
    proof_kind: &str,
    proof_cmd: &str,
    receipt_json: &str,
    tree_sha: &str,
) -> String {
    let payload = format!(
        "dmb-spec-v1|{slug}|{spec_id}|{proof_kind}|{proof_cmd}|{receipt_json}|{tree_sha}"
    );
    sha256_hex(payload.as_bytes())
}

fn connect(db_file: &Path) -> Result<Connection, String> {
    if let Some(parent) = db_file.parent() {
        fs::create_dir_all(parent).map_err(|e| e.to_string())?;
    }
    let conn = Connection::open(db_file).map_err(|e| e.to_string())?;
    conn.busy_timeout(Duration::from_millis(5000))
        .map_err(|e| e.to_string())?;
    conn.execute_batch(
        "PRAGMA journal_mode=WAL;
         PRAGMA synchronous=NORMAL;
         PRAGMA foreign_keys=ON;
         CREATE TABLE IF NOT EXISTS boards (
             slug TEXT PRIMARY KEY,
             session_id TEXT NOT NULL DEFAULT '',
             title TEXT NOT NULL,
             size TEXT NOT NULL DEFAULT 'M',
             spec_lock_sha256 TEXT NOT NULL,
             baseline_tree_sha TEXT NOT NULL,
             max_rounds INTEGER NOT NULL DEFAULT 3,
             created_at REAL NOT NULL,
             updated_at REAL NOT NULL
         );
         CREATE TABLE IF NOT EXISTS specs (
             id TEXT PRIMARY KEY,
             title TEXT NOT NULL,
             proof_kind TEXT NOT NULL DEFAULT 'cmd',
             proof_cmd TEXT NOT NULL DEFAULT '',
             subchecks_json TEXT NOT NULL DEFAULT '[]',
             score INTEGER NOT NULL DEFAULT 0,
             status TEXT NOT NULL DEFAULT 'open',
             gap_to_100 TEXT NOT NULL DEFAULT '',
             next_action TEXT NOT NULL DEFAULT '',
             proof_receipt TEXT NOT NULL DEFAULT '',
             receipt_sha256 TEXT NOT NULL DEFAULT '',
             verified_tree_sha TEXT NOT NULL DEFAULT '',
             rounds INTEGER NOT NULL DEFAULT 0,
             block_evidence TEXT NOT NULL DEFAULT '',
             block_unblock TEXT NOT NULL DEFAULT '',
             updated_at REAL NOT NULL
         );
         CREATE TABLE IF NOT EXISTS events (
             id INTEGER PRIMARY KEY AUTOINCREMENT,
             spec_id TEXT NOT NULL DEFAULT '',
             action TEXT NOT NULL,
             score INTEGER,
             detail TEXT NOT NULL DEFAULT '',
             created_at REAL NOT NULL
         );",
    )
    .map_err(|e| e.to_string())?;
    Ok(conn)
}

fn shlex_split(input: &str) -> Result<Vec<String>, ()> {
    let mut out = Vec::new();
    let mut cur = String::new();
    let mut in_token = false;
    let mut quote: Option<char> = None;
    let mut chars = input.chars().peekable();
    while let Some(c) = chars.next() {
        match quote {
            Some('\'') => {
                if c == '\'' {
                    quote = None;
                } else {
                    cur.push(c);
                }
            }
            Some('"') => {
                if c == '"' {
                    quote = None;
                } else if c == '\\' {
                    if let Some(&nxt) = chars.peek() {
                        if matches!(nxt, '"' | '\\' | '$' | '`' | '\n') {
                            chars.next();
                            cur.push(nxt);
                        } else {
                            cur.push(c);
                        }
                    } else {
                        return Err(());
                    }
                } else {
                    cur.push(c);
                }
            }
            None => {
                if c.is_whitespace() {
                    if in_token {
                        out.push(std::mem::take(&mut cur));
                        in_token = false;
                    }
                } else if c == '\'' || c == '"' {
                    quote = Some(c);
                    in_token = true;
                } else if c == '\\' {
                    if let Some(nxt) = chars.next() {
                        cur.push(nxt);
                        in_token = true;
                    } else {
                        return Err(());
                    }
                } else {
                    cur.push(c);
                    in_token = true;
                }
            }
            _ => {}
        }
    }
    if quote.is_some() {
        return Err(());
    }
    if in_token {
        out.push(cur);
    }
    Ok(out)
}

fn is_trivial_py_stmt(stmt: &str) -> bool {
    let s = stmt.trim();
    if s.is_empty() || s == "pass" {
        return true;
    }
    let re = rx();
    if re.py_import_only.is_match(s)
        || re.py_from_import.is_match(s)
        || re.py_call_exit.is_match(s)
        || re.py_ident_or_lit.is_match(s)
    {
        return true;
    }
    if let Some(caps) = re.py_call_print.captures(s) {
        let inner = caps.get(1).map(|m| m.as_str()).unwrap_or("").trim();
        if inner.is_empty() {
            return true;
        }
        return inner
            .split(',')
            .all(|arg| re.py_ident_or_lit.is_match(arg.trim()));
    }
    false
}

fn is_trivial_python_code(code: &str) -> bool {
    let mut stmts = Vec::new();
    for line in code.lines() {
        let no_cmt = line.split('#').next().unwrap_or("");
        for part in no_cmt.split(';') {
            let t = part.trim();
            if !t.is_empty() {
                stmts.push(t);
            }
        }
    }
    stmts.is_empty() || stmts.iter().all(|s| is_trivial_py_stmt(s))
}

fn is_trivial_js_code(code: &str) -> bool {
    let cleaned = rx().js_comments.replace_all(code, "");
    let trimmed = cleaned.trim();
    if trimmed.is_empty() {
        return true;
    }
    let parts: Vec<&str> = trimmed
        .split(';')
        .map(str::trim)
        .filter(|p| !p.is_empty())
        .collect();
    parts.is_empty() || parts.iter().all(|p| rx().js_trivial_stmt.is_match(p))
}

fn is_trivial_interpreter_cmd(cmd: &str, depth: usize) -> bool {
    if depth > 3 {
        return false;
    }
    let Ok(tokens) = shlex_split(cmd) else {
        return false;
    };
    if tokens.is_empty() {
        return true;
    }
    let raw_base = tokens[0]
        .replace('\\', "/")
        .rsplit('/')
        .next()
        .unwrap_or("")
        .to_ascii_lowercase();
    let base = raw_base.strip_suffix(".exe").unwrap_or(&raw_base);

    if matches!(base, "python" | "python3" | "py") || rx().py_ver.is_match(base) {
        for (i, tok) in tokens.iter().enumerate().skip(1) {
            if tok == "-c" && i + 1 < tokens.len() {
                return is_trivial_python_code(&tokens[i + 1]);
            }
            if let Some(rest) = tok.strip_prefix("-c") {
                if !rest.is_empty() {
                    return is_trivial_python_code(rest);
                }
            }
        }
    }
    if matches!(base, "node" | "bun" | "deno") {
        for (i, tok) in tokens.iter().enumerate().skip(1) {
            if matches!(tok.as_str(), "-e" | "--eval" | "-p" | "--print") && i + 1 < tokens.len() {
                return is_trivial_js_code(&tokens[i + 1]);
            }
        }
    }
    if matches!(
        base,
        "sh" | "bash" | "zsh" | "dash" | "pwsh" | "powershell" | "cmd"
    ) {
        for (i, tok) in tokens.iter().enumerate().skip(1) {
            if matches!(tok.to_ascii_lowercase().as_str(), "-c" | "-command" | "/c")
                && i + 1 < tokens.len()
            {
                let inner = tokens[i + 1].trim();
                return inner.is_empty()
                    || rx().trivial_proof.is_match(inner)
                    || rx().reward_hack_proof.is_match(inner)
                    || is_trivial_interpreter_cmd(inner, depth + 1);
            }
        }
    }
    false
}

pub fn validate_proof_cmd(proof_cmd: &str) -> Result<String, String> {
    let cmd = proof_cmd.trim();
    if cmd.is_empty() {
        return Err("cmd proof requires a non-empty verification command".to_string());
    }
    if rx().trivial_proof.is_match(cmd) || is_trivial_interpreter_cmd(cmd, 0) {
        return Err(format!("trivial no-op proof command rejected: {cmd:?}"));
    }
    if let Some(m) = rx().reward_hack_proof.find(cmd) {
        return Err(format!(
            "reward-hacking proof command rejected ({:?}): {cmd:?}",
            m.as_str()
        ));
    }
    Ok(cmd.to_string())
}

fn parse_spec_arg(raw: &str) -> Result<SpecInput, String> {
    let parts: Vec<&str> = raw.splitn(3, '|').map(str::trim).collect();
    if parts.len() < 3 {
        return Err(format!(
            "invalid --spec {raw:?}; expected 'ID|Title|cmd:<command>' or 'ID|Title|artifact:<path>'"
        ));
    }
    let (sid, title, proof) = (parts[0], parts[1], parts[2]);
    if !rx().safe_id.is_match(sid) {
        return Err(format!("invalid spec id {sid:?}"));
    }
    if title.len() < 3 {
        return Err(format!("spec {sid} title is too short"));
    }
    let Some((kind_raw, target_raw)) = proof.split_once(':') else {
        return Err(format!(
            "spec {sid} proof {proof:?} must start with cmd:, artifact:, or critic:"
        ));
    };
    let kind = kind_raw.trim().to_ascii_lowercase();
    let mut target = target_raw.trim().to_string();
    if !VALID_PROOF_KINDS.contains(&kind.as_str()) {
        return Err(format!(
            "spec {sid} proof kind {kind:?} must be one of {VALID_PROOF_KINDS:?}"
        ));
    }
    if kind == "cmd" {
        target = validate_proof_cmd(&target)?;
    } else if target.is_empty() {
        return Err(format!(
            "spec {sid} {kind} proof requires a non-empty target path/criteria"
        ));
    }
    Ok(SpecInput {
        id: sid.to_string(),
        title: title.to_string(),
        proof_kind: kind.clone(),
        proof_cmd: target.clone(),
        subchecks: Vec::new(),
        gap_to_100: format!("Not implemented yet; satisfy '{title}' and pass {kind}:{target}"),
        next_action: format!("Implement {sid} ({title}) and verify with {kind}:{target}"),
    })
}

fn normalize_spec_obj(val: &Value) -> Result<SpecInput, String> {
    let Some(obj) = val.as_object() else {
        return Err("each spec entry must be a JSON object".to_string());
    };
    let sid = obj
        .get("id")
        .and_then(Value::as_str)
        .unwrap_or("")
        .trim()
        .to_string();
    let title = obj
        .get("title")
        .and_then(Value::as_str)
        .unwrap_or("")
        .trim()
        .to_string();
    let kind = obj
        .get("proof_kind")
        .and_then(Value::as_str)
        .unwrap_or("cmd")
        .trim()
        .to_ascii_lowercase();
    let mut cmd = obj
        .get("proof_cmd")
        .or_else(|| obj.get("proof"))
        .or_else(|| obj.get("check"))
        .and_then(Value::as_str)
        .unwrap_or("")
        .trim()
        .to_string();
    if !rx().safe_id.is_match(&sid) {
        return Err(format!("invalid spec id {sid:?}"));
    }
    if title.len() < 3 {
        return Err(format!("spec {sid} title is too short"));
    }
    if !VALID_PROOF_KINDS.contains(&kind.as_str()) {
        return Err(format!(
            "spec {sid} proof_kind {kind:?} must be one of {VALID_PROOF_KINDS:?}"
        ));
    }
    if kind == "cmd" {
        cmd = validate_proof_cmd(&cmd)?;
    } else if cmd.is_empty() {
        return Err(format!(
            "spec {sid} {kind} proof requires a non-empty proof_cmd/target"
        ));
    }
    let mut subchecks = Vec::new();
    let mut seen_ck = HashSet::new();
    if let Some(arr) = obj.get("subchecks").and_then(Value::as_array) {
        for raw_ck in arr {
            let (cid, label) = if let Some(s) = raw_ck.as_str() {
                if s.trim().is_empty() {
                    return Err(format!("spec {sid} has invalid subcheck entry"));
                }
                (format!("c{}", subchecks.len() + 1), s.trim().to_string())
            } else if let Some(co) = raw_ck.as_object() {
                let id = co
                    .get("id")
                    .and_then(Value::as_str)
                    .map(|s| s.trim().to_string())
                    .filter(|s| !s.is_empty())
                    .unwrap_or_else(|| format!("c{}", subchecks.len() + 1));
                let lb = co
                    .get("label")
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .trim()
                    .to_string();
                (id, lb)
            } else {
                return Err(format!("spec {sid} has invalid subcheck entry"));
            };
            if !rx().safe_id.is_match(&cid) || seen_ck.contains(&cid) || label.len() < 2 {
                return Err(format!("spec {sid} has invalid or duplicate subcheck {cid:?}"));
            }
            seen_ck.insert(cid.clone());
            subchecks.push(Subcheck {
                id: cid,
                label,
                passed: false,
            });
        }
    }
    let gap = obj
        .get("gap_to_100")
        .and_then(Value::as_str)
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(String::from)
        .unwrap_or_else(|| format!("Not implemented yet; satisfy '{title}' and pass {kind}:{cmd}"));
    let nxt = obj
        .get("next_action")
        .and_then(Value::as_str)
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(String::from)
        .unwrap_or_else(|| format!("Implement {sid} ({title}) and run verify"));
    Ok(SpecInput {
        id: sid,
        title,
        proof_kind: kind,
        proof_cmd: cmd,
        subchecks,
        gap_to_100: gap,
        next_action: nxt,
    })
}

fn recompute_lock(conn: &Connection) -> Result<String, String> {
    let mut stmt = conn
        .prepare("SELECT id, proof_kind, proof_cmd FROM specs ORDER BY id")
        .map_err(|e| e.to_string())?;
    let rows: Vec<(String, String, String)> = stmt
        .query_map([], |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)))
        .map_err(|e| e.to_string())?
        .flatten()
        .collect();
    let digest = lock_digest(&rows);
    conn.execute(
        "UPDATE boards SET spec_lock_sha256 = ?1, updated_at = ?2",
        params![digest, now_f64()],
    )
    .map_err(|e| e.to_string())?;
    Ok(digest)
}

fn record_pointers(root: &Path, slug: &str, session_id: &str) -> Result<(), String> {
    let payload = format!(
        "{}\n",
        serde_json::to_string_pretty(&json!({
            "slug": slug,
            "session_id": session_id,
            "updated_at": now_f64(),
        }))
        .expect("checked invariant")
    );
    atomic_write_text(&rubric_dir(root)?.join("latest.json"), &payload)
        .map_err(|e| e.to_string())?;
    if !session_id.is_empty() {
        atomic_write_text(&session_pointer_path(root, session_id)?, &payload)
            .map_err(|e| e.to_string())?;
    }
    Ok(())
}

pub fn resolve_slug(root: &Path, slug: Option<&str>, session_id: Option<&str>) -> Option<String> {
    if let Some(s) = slug.filter(|x| !x.trim().is_empty()) {
        let clean = safe_slug(s).ok()?;
        let p = root.join(".scratch").join("spec-rubric").join(format!("{clean}.db"));
        return if p.is_file() { Some(clean) } else { None };
    }
    let sid = safe_session(session_id.unwrap_or(""));
    let rdir = root.join(".scratch").join("spec-rubric");
    if !rdir.is_dir() {
        return None;
    }
    if !sid.is_empty() {
        let sp = rdir.join("sessions").join(format!("{sid}.json"));
        if sp.is_file() {
            let txt = fs::read_to_string(&sp).ok()?;
            let data: Value = serde_json::from_str(&txt).ok()?;
            let cand = safe_slug(data.get("slug").and_then(Value::as_str).unwrap_or("")).ok()?;
            if rdir.join(format!("{cand}.db")).is_file() {
                return Some(cand);
            }
        }
        return None;
    }
    let latest = rdir.join("latest.json");
    if latest.is_file() {
        let txt = fs::read_to_string(&latest).ok()?;
        let data: Value = serde_json::from_str(&txt).ok()?;
        let cand = safe_slug(data.get("slug").and_then(Value::as_str).unwrap_or("")).ok()?;
        if rdir.join(format!("{cand}.db")).is_file() {
            return Some(cand);
        }
    }
    None
}

fn fetch_spec_row(conn: &Connection, id: &str) -> Result<Option<SpecRow>, String> {
    let mut stmt = conn
        .prepare(
            "SELECT id, title, proof_kind, proof_cmd, subchecks_json, score, status, gap_to_100,
                    next_action, proof_receipt, receipt_sha256, verified_tree_sha, rounds,
                    block_evidence, block_unblock
             FROM specs WHERE id = ?1",
        )
        .map_err(|e| e.to_string())?;
    let mut rows = stmt
        .query_map(params![id], |r| {
            Ok(SpecRow {
                id: r.get(0)?,
                title: r.get(1)?,
                proof_kind: r.get(2)?,
                proof_cmd: r.get(3)?,
                subchecks_json: r.get(4)?,
                score: r.get(5)?,
                status: r.get(6)?,
                gap_to_100: r.get(7)?,
                next_action: r.get(8)?,
                proof_receipt: r.get(9)?,
                receipt_sha256: r.get(10)?,
                verified_tree_sha: r.get(11)?,
                rounds: r.get(12)?,
                block_evidence: r.get(13)?,
                block_unblock: r.get(14)?,
            })
        })
        .map_err(|e| e.to_string())?;
    Ok(rows.next().and_then(Result::ok))
}

fn fetch_all_specs(conn: &Connection) -> Result<Vec<SpecRow>, String> {
    let mut stmt = conn
        .prepare(
            "SELECT id, title, proof_kind, proof_cmd, subchecks_json, score, status, gap_to_100,
                    next_action, proof_receipt, receipt_sha256, verified_tree_sha, rounds,
                    block_evidence, block_unblock
             FROM specs ORDER BY id",
        )
        .map_err(|e| e.to_string())?;
    let rows = stmt
        .query_map([], |r| {
            Ok(SpecRow {
                id: r.get(0)?,
                title: r.get(1)?,
                proof_kind: r.get(2)?,
                proof_cmd: r.get(3)?,
                subchecks_json: r.get(4)?,
                score: r.get(5)?,
                status: r.get(6)?,
                gap_to_100: r.get(7)?,
                next_action: r.get(8)?,
                proof_receipt: r.get(9)?,
                receipt_sha256: r.get(10)?,
                verified_tree_sha: r.get(11)?,
                rounds: r.get(12)?,
                block_evidence: r.get(13)?,
                block_unblock: r.get(14)?,
            })
        })
        .map_err(|e| e.to_string())?;
    Ok(rows.flatten().collect())
}

fn evaluate_board(root: &Path, slug: &str, allow_blocked: bool) -> Result<Value, String> {
    let db = db_path(root, slug)?;
    if !db.is_file() {
        return Err(format!("spec board {slug:?} does not exist"));
    }
    let current_tree = compute_tree_fingerprint(root);
    let conn = connect(&db)?;
    let (session_id, title, size, spec_lock, max_rounds): (String, String, String, String, i64) =
        conn.query_row(
            "SELECT session_id, title, size, spec_lock_sha256, max_rounds FROM boards WHERE slug = ?1",
            params![slug],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?)),
        )
        .map_err(|_| format!("corrupt spec board {slug:?}: missing boards row"))?;
    let rows = fetch_all_specs(&conn)?;
    drop(conn);

    let lock_pairs: Vec<(String, String, String)> = rows
        .iter()
        .map(|r| (r.id.clone(), r.proof_kind.clone(), r.proof_cmd.clone()))
        .collect();
    let expected_lock = lock_digest(&lock_pairs);
    let lock_ok = expected_lock == spec_lock;

    let mut specs_out = Vec::new();
    let mut open_ids: Vec<String> = Vec::new();
    let mut stale_ids: Vec<String> = Vec::new();
    let mut tampered_ids: Vec<String> = Vec::new();
    let mut blocked_ids: Vec<String> = Vec::new();
    let mut verified_fresh = 0usize;
    let mut score_sum = 0i64;

    for r in rows {
        let subchecks: Value = serde_json::from_str(&r.subchecks_json).unwrap_or_else(|_| json!([]));
        let mut stale = false;
        let mut tampered = false;

        if r.status == "verified" || r.score == 100 {
            let expected_rcpt = receipt_digest(
                slug,
                &r.id,
                &r.proof_kind,
                &r.proof_cmd,
                &r.proof_receipt,
                &r.verified_tree_sha,
            );
            if r.score != 100
                || r.status != "verified"
                || r.proof_receipt.is_empty()
                || r.receipt_sha256 != expected_rcpt
            {
                tampered = true;
                tampered_ids.push(r.id.clone());
            } else if r.verified_tree_sha != current_tree {
                stale = true;
                stale_ids.push(r.id.clone());
            } else {
                verified_fresh += 1;
            }
        } else if r.status == "blocked" {
            if r.block_evidence.trim().is_empty() || r.block_unblock.trim().is_empty() {
                tampered = true;
                tampered_ids.push(r.id.clone());
            } else {
                blocked_ids.push(r.id.clone());
                if !allow_blocked {
                    open_ids.push(r.id.clone());
                }
            }
        } else {
            open_ids.push(r.id.clone());
        }

        let effective_score = if tampered {
            0
        } else if stale {
            80
        } else {
            r.score
        };
        score_sum += effective_score;

        let gap_to_100 = if tampered {
            "TAMPERED: receipt/lock mismatch; re-verify cleanly".to_string()
        } else if stale {
            "STALE: repo files changed after last verify; run reverify-all".to_string()
        } else {
            r.gap_to_100.clone()
        };
        let next_action = if stale {
            format!("Run dmb spec-rubric reverify-all --root . --slug {slug}")
        } else {
            r.next_action.clone()
        };

        specs_out.push(json!({
            "id": r.id,
            "title": r.title,
            "proof_kind": r.proof_kind,
            "proof_cmd": r.proof_cmd,
            "score": r.score,
            "effective_score": effective_score,
            "status": r.status,
            "stale": stale,
            "tampered": tampered,
            "rounds": r.rounds,
            "gap_to_100": gap_to_100,
            "next_action": next_action,
            "block_evidence": r.block_evidence,
            "block_unblock": r.block_unblock,
            "subchecks": subchecks,
            "verified_tree_sha": r.verified_tree_sha,
        }));
    }

    let total = specs_out.len();
    let mut reasons = Vec::new();
    if total == 0 {
        reasons.push("board has zero specs".to_string());
    }
    if !lock_ok {
        reasons.push("spec lock hash mismatch (specs were altered outside CLI)".to_string());
    }
    if !tampered_ids.is_empty() {
        reasons.push(format!(
            "tampered/unbacked 100 receipts on: {}",
            tampered_ids.join(", ")
        ));
    }
    if !stale_ids.is_empty() {
        reasons.push(format!(
            "stale specs after repo edits (run reverify-all): {}",
            stale_ids.join(", ")
        ));
    }
    if !open_ids.is_empty() {
        reasons.push(format!("specs below 100: {}", open_ids.join(", ")));
    }
    let passed = total > 0
        && lock_ok
        && tampered_ids.is_empty()
        && stale_ids.is_empty()
        && open_ids.is_empty();
    let avg_score = if total > 0 {
        ((score_sum as f64 / total as f64) * 10.0).round() / 10.0
    } else {
        0.0
    };
    Ok(json!({
        "slug": slug,
        "session_id": session_id,
        "title": title,
        "size": size,
        "max_rounds": max_rounds,
        "current_tree_sha": current_tree,
        "lock_ok": lock_ok,
        "passed": passed,
        "verdict": if passed { "SPEC_RUBRIC_100_PASSED" } else { "SPEC_RUBRIC_INCOMPLETE" },
        "verified_fresh": verified_fresh,
        "total": total,
        "avg_score": avg_score,
        "open_ids": open_ids,
        "stale_ids": stale_ids,
        "tampered_ids": tampered_ids,
        "blocked_ids": blocked_ids,
        "reasons": reasons,
        "specs": specs_out,
    }))
}

pub fn render_markdown(state: &Value) -> String {
    let title = state.get("title").and_then(Value::as_str).unwrap_or("");
    let slug = state.get("slug").and_then(Value::as_str).unwrap_or("");
    let verdict = state.get("verdict").and_then(Value::as_str).unwrap_or("");
    let vf = state.get("verified_fresh").and_then(Value::as_u64).unwrap_or(0);
    let total = state.get("total").and_then(Value::as_u64).unwrap_or(0);
    let avg = state.get("avg_score").and_then(Value::as_f64).unwrap_or(0.0);
    let size = state.get("size").and_then(Value::as_str).unwrap_or("M");
    let tree: String = state
        .get("current_tree_sha")
        .and_then(Value::as_str)
        .unwrap_or("")
        .chars()
        .take(12)
        .collect();

    let mut lines = vec![
        format!("# Spec-to-100 Scoreboard: {title} (`{slug}`)"),
        String::new(),
        format!("- Verdict: `{verdict}` ({vf}/{total} specs at 100% fresh, avg {avg}/100)"),
        format!("- Size: `{size}` | Tree: `{tree}`"),
        String::new(),
        "| Spec | Score | Status | Left to 100 | Proof |".to_string(),
        "|---|---:|---|---|---|".to_string(),
    ];
    if let Some(specs) = state.get("specs").and_then(Value::as_array) {
        for s in specs {
            let stale = s.get("stale").and_then(Value::as_bool).unwrap_or(false);
            let tampered = s.get("tampered").and_then(Value::as_bool).unwrap_or(false);
            let score = s.get("score").and_then(Value::as_i64).unwrap_or(0);
            let eff = s.get("effective_score").and_then(Value::as_i64).unwrap_or(0);
            let score_txt = if stale {
                format!("{score}*")
            } else {
                eff.to_string()
            };
            let status_raw = s.get("status").and_then(Value::as_str).unwrap_or("open");
            let st_txt = if tampered {
                "TAMPERED"
            } else if stale {
                "STALE"
            } else {
                status_raw
            };
            let gap_raw = s.get("gap_to_100").and_then(Value::as_str).unwrap_or("");
            let gap = if gap_raw.is_empty() {
                "DONE (verified)".to_string()
            } else {
                gap_raw.replace('|', "\\|")
            };
            let pk = s.get("proof_kind").and_then(Value::as_str).unwrap_or("cmd");
            let pc = s.get("proof_cmd").and_then(Value::as_str).unwrap_or("");
            let proof = format!("`{pk}:{pc}`").replace('|', "\\|");
            let sid = s.get("id").and_then(Value::as_str).unwrap_or("");
            let stitle = s.get("title").and_then(Value::as_str).unwrap_or("").replace('|', " ");
            lines.push(format!(
                "| **{sid}**: {stitle} | {score_txt}/100 | {st_txt} | {gap} | {proof} |"
            ));
        }
    }
    if let Some(reasons) = state.get("reasons").and_then(Value::as_array) {
        if !reasons.is_empty() {
            lines.push(String::new());
            lines.push("## Blocking Gaps".to_string());
            lines.push(String::new());
            for r in reasons {
                if let Some(rs) = r.as_str() {
                    lines.push(format!("- {rs}"));
                }
            }
        }
    }
    lines.push(String::new());
    lines.join("\n")
}

fn sync_markdown(root: &Path, slug: &str) -> Result<Value, String> {
    let state = evaluate_board(root, slug, false)?;
    atomic_write_text(&md_path(root, slug)?, &render_markdown(&state))
        .map_err(|e| e.to_string())?;
    Ok(state)
}

fn format_gap_summary(state: &Value) -> String {
    let slug = state.get("slug").and_then(Value::as_str).unwrap_or("");
    let vf = state.get("verified_fresh").and_then(Value::as_u64).unwrap_or(0);
    let total = state.get("total").and_then(Value::as_u64).unwrap_or(0);
    let mut lines = vec![format!(
        "Spec-to-100 board `{slug}` is NOT 100% done ({vf}/{total} fresh at 100):"
    )];
    if let Some(specs) = state.get("specs").and_then(Value::as_array) {
        for s in specs {
            let eff = s.get("effective_score").and_then(Value::as_i64).unwrap_or(0);
            let status = s.get("status").and_then(Value::as_str).unwrap_or("open");
            let tampered = s.get("tampered").and_then(Value::as_bool).unwrap_or(false);
            if eff < 100 && !(status == "blocked" && !tampered) {
                lines.push(format!(
                    "  - {} ({}/100, {}): left={} | next={}",
                    s.get("id").and_then(Value::as_str).unwrap_or(""),
                    eff,
                    s.get("title").and_then(Value::as_str).unwrap_or(""),
                    s.get("gap_to_100").and_then(Value::as_str).unwrap_or(""),
                    s.get("next_action").and_then(Value::as_str).unwrap_or(""),
                ));
            }
        }
    }
    let stale_ids = state
        .get("stale_ids")
        .and_then(Value::as_array)
        .map(|a| !a.is_empty())
        .unwrap_or(false);
    if stale_ids {
        lines.push(format!("Run: dmb spec-rubric reverify-all --root . --slug {slug}"));
    } else if let Some(first) = state
        .get("open_ids")
        .and_then(Value::as_array)
        .and_then(|a| a.first())
        .and_then(Value::as_str)
    {
        lines.push(format!(
            "Close gaps and prove 100 via: dmb spec-rubric verify --root . --slug {slug} --id {first}"
        ));
    }
    lines.join("\n")
}

fn run_shell_with_timeout(cmd_str: &str, cwd: &Path, timeout_secs: u64) -> (i32, String) {
    #[cfg(windows)]
    let mut cmd = {
        use std::os::windows::process::CommandExt;
        let mut c = new_command("cmd");
        c.raw_arg("/d /s /c");
        c.raw_arg(format!("\"{cmd_str}\""));
        c
    };
    #[cfg(not(windows))]
    let mut cmd = {
        let mut c = new_command("sh");
        c.args(["-c", cmd_str]);
        c
    };
    cmd.current_dir(cwd)
        .env("PYTHONDONTWRITEBYTECODE", "1")
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());

    let Ok(mut child) = cmd.spawn() else {
        return (127, "failed to spawn proof command".to_string());
    };
    let deadline = Instant::now() + Duration::from_secs(timeout_secs.max(1));
    loop {
        match child.try_wait() {
            Ok(Some(_)) => {
                if let Ok(output) = child.wait_with_output() {
                    let stdout = String::from_utf8_lossy(&output.stdout);
                    let stderr = String::from_utf8_lossy(&output.stderr);
                    let combined = format!("{stdout}\n{stderr}").trim().to_string();
                    return (output.status.code().unwrap_or(1), combined);
                }
                return (1, String::new());
            }
            Ok(None) => {
                if Instant::now() >= deadline {
                    let pid = child.id();
                    dmb_core::process::kill_process_tree(pid);
                    let _ = child.kill();
                    let _ = child.wait();
                    return (124, format!("timed out after {timeout_secs}s"));
                }
                std::thread::sleep(Duration::from_millis(25));
            }
            Err(e) => return (1, e.to_string()),
        }
    }
}

fn verify_one(
    root: &Path,
    slug: &str,
    conn: &Connection,
    row: &SpecRow,
    timeout: u64,
    artifact: Option<&str>,
    critic_verdict: Option<&str>,
    critic_notes: Option<&str>,
) -> Result<(bool, Value), String> {
    let sid = &row.id;
    let kind = &row.proof_kind;
    let proof_cmd = &row.proof_cmd;
    let now = now_f64();
    let tree_sha = compute_tree_fingerprint(root);
    let rounds = row.rounds + 1;

    if kind == "cmd" {
        validate_proof_cmd(proof_cmd)?;
        let (rc, combined) = run_shell_with_timeout(proof_cmd, root, timeout);
        let out_sha = sha256_hex(combined.as_bytes());
        let tail = if combined.is_empty() {
            "(no output)".to_string()
        } else {
            let chars: Vec<char> = combined.chars().collect();
            if chars.len() > 600 {
                chars[chars.len() - 600..].iter().collect()
            } else {
                combined.clone()
            }
        };
        if rc == 0 {
            let receipt = serde_json::to_string(&json!({
                "kind": "cmd",
                "cmd": proof_cmd,
                "exit_code": 0,
                "output_sha256": out_sha,
                "output_tail": tail,
                "verified_at": now,
            }))
            .expect("checked invariant");
            let rcpt_sha = receipt_digest(slug, sid, kind, proof_cmd, &receipt, &tree_sha);
            let mut subchecks: Vec<Subcheck> =
                serde_json::from_str(&row.subchecks_json).unwrap_or_default();
            for ck in &mut subchecks {
                ck.passed = true;
            }
            let sc_json = serde_json::to_string(&subchecks).unwrap_or_else(|_| "[]".to_string());
            conn.execute(
                "UPDATE specs SET score = 100, status = 'verified', gap_to_100 = '', next_action = '',
                 proof_receipt = ?1, receipt_sha256 = ?2, verified_tree_sha = ?3, rounds = ?4,
                 subchecks_json = ?5, updated_at = ?6 WHERE id = ?7",
                params![receipt, rcpt_sha, tree_sha, rounds, sc_json, now, sid],
            )
            .map_err(|e| e.to_string())?;
            conn.execute(
                "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?1, 'verify-pass', 100, ?2, ?3)",
                params![sid, &out_sha[..16.min(out_sha.len())], now],
            )
            .map_err(|e| e.to_string())?;
            return Ok((
                true,
                json!({"id": sid, "passed": true, "score": 100, "exit_code": 0, "output_tail": tail}),
            ));
        }

        let last_line: String = tail
            .lines()
            .last()
            .unwrap_or("non-zero exit")
            .chars()
            .take(200)
            .collect();
        let fail_gap = format!("proof command failed (exit {rc}): {last_line}");
        let new_score = if row.score < 100 {
            row.score.min(75)
        } else {
            50
        };
        conn.execute(
            "UPDATE specs SET score = ?1, status = 'open', gap_to_100 = ?2, next_action = ?3,
             proof_receipt = '', receipt_sha256 = '', verified_tree_sha = '', rounds = ?4, updated_at = ?5 WHERE id = ?6",
            params![
                new_score,
                fail_gap,
                format!("Fix failing proof for {sid} and re-run verify"),
                rounds,
                now,
                sid
            ],
        )
        .map_err(|e| e.to_string())?;
        let detail_short: String = fail_gap.chars().take(200).collect();
        conn.execute(
            "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?1, 'verify-fail', ?2, ?3, ?4)",
            params![sid, new_score, detail_short, now],
        )
        .map_err(|e| e.to_string())?;
        return Ok((
            false,
            json!({"id": sid, "passed": false, "score": new_score, "exit_code": rc, "output_tail": tail}),
        ));
    }

    let target_rel = artifact
        .filter(|s| !s.trim().is_empty())
        .unwrap_or(proof_cmd.as_str());
    let resolved = ensure_contained(root, target_rel)?;
    let meta = fs::metadata(&resolved)
        .map_err(|_| format!("artifact {target_rel:?} does not exist or is empty"))?;
    if !meta.is_file() || meta.len() == 0 {
        return Err(format!("artifact {target_rel:?} does not exist or is empty"));
    }
    let notes = critic_notes.unwrap_or("").trim();
    if !critic_verdict
        .unwrap_or("")
        .trim()
        .eq_ignore_ascii_case("approve")
    {
        return Err(format!(
            "{kind} proof requires --critic-verdict approve from a fresh verifier"
        ));
    }
    if notes.len() < MIN_CRITIC_NOTES_CHARS {
        return Err(format!(
            "{kind} proof requires --critic-notes of at least {MIN_CRITIC_NOTES_CHARS} chars"
        ));
    }
    let art_sha = file_digest(&resolved);
    let rel_art = resolved
        .strip_prefix(real_path(root))
        .unwrap_or(&resolved)
        .to_string_lossy()
        .replace('\\', "/");
    let receipt = serde_json::to_string(&json!({
        "kind": kind,
        "artifact": rel_art,
        "artifact_sha256": art_sha,
        "critic_verdict": "approve",
        "critic_notes": notes,
        "verified_at": now,
    }))
    .expect("checked invariant");
    let rcpt_sha = receipt_digest(slug, sid, kind, proof_cmd, &receipt, &tree_sha);
    conn.execute(
        "UPDATE specs SET score = 100, status = 'verified', gap_to_100 = '', next_action = '',
         proof_receipt = ?1, receipt_sha256 = ?2, verified_tree_sha = ?3, rounds = ?4, updated_at = ?5 WHERE id = ?6",
        params![receipt, rcpt_sha, tree_sha, rounds, now, sid],
    )
    .map_err(|e| e.to_string())?;
    conn.execute(
        "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?1, 'verify-pass', 100, ?2, ?3)",
        params![sid, &art_sha[..16.min(art_sha.len())], now],
    )
    .map_err(|e| e.to_string())?;
    Ok((
        true,
        json!({"id": sid, "passed": true, "score": 100, "artifact_sha256": art_sha}),
    ))
}

fn is_exempt_write_path(root: &Path, target: &str) -> (bool, bool) {
    let norm = target.trim().replace('\\', "/");
    let low = norm.to_ascii_lowercase();
    if low.contains("/.scratch/spec-rubric/")
        || low.starts_with(".scratch/spec-rubric/")
        || low == ".scratch/spec-rubric"
        || low.ends_with("/.scratch/spec-rubric")
    {
        return (true, false);
    }
    let cand = {
        let p = Path::new(target);
        if p.is_absolute() {
            p.to_path_buf()
        } else {
            root.join(p)
        }
    };
    let resolved = real_path(&cand);
    let real_root = real_path(root);
    if let Ok(rel_pb) = resolved.strip_prefix(&real_root) {
        let rel = rel_pb.to_string_lossy().replace('\\', "/").to_ascii_lowercase();
        if rel == ".scratch/spec-rubric" || rel.starts_with(".scratch/spec-rubric/") {
            return (true, false);
        }
        if rel == ".scratch" || rel.starts_with(".scratch/") {
            return (false, true);
        }
    } else {
        if low.contains("/.gemini/") && low.contains("/brain/") {
            return (false, true);
        }
        if low.contains("/.scratch/") || low.starts_with(".scratch/") {
            return (false, true);
        }
    }
    (false, false)
}

/// Direct in-process Rust API for cross-harness PreWrite / PreShip / Stop hooks.
pub fn hook_check(req: &HookCheckRequest) -> HookCheckResult {
    let Ok(root) = check_root(&req.root) else {
        return HookCheckResult {
            block: false,
            reason: String::new(),
            status: String::new(),
            verified_fresh: None,
            total: None,
            slug: None,
        };
    };
    let session_id = safe_session(&req.session);
    let mut slug = if !session_id.is_empty() {
        resolve_slug(&root, Some(&req.slug), Some(&session_id))
    } else {
        resolve_slug(&root, Some(&req.slug), None)
    };
    if slug.is_none() && !req.strict_session {
        slug = resolve_slug(&root, None, None);
    }

    let make_res = |block: bool, reason: String, status: String, board: Option<&Value>| {
        HookCheckResult {
            block,
            reason,
            status,
            verified_fresh: board
                .and_then(|b| b.get("verified_fresh"))
                .and_then(Value::as_u64)
                .map(|v| v as usize),
            total: board
                .and_then(|b| b.get("total"))
                .and_then(Value::as_u64)
                .map(|v| v as usize),
            slug: board
                .and_then(|b| b.get("slug"))
                .and_then(Value::as_str)
                .map(String::from),
        }
    };

    match req.event.as_str() {
        "pre-write" => {
            let (tamper, exempt) = is_exempt_write_path(&root, &req.target);
            if tamper {
                return make_res(
                    true,
                    "deepmodebot spec-rubric anti-tamper blocked direct edits to .scratch/spec-rubric/: use dmb spec-rubric init/update/verify/reverify-all instead.".to_string(),
                    String::new(),
                    None,
                );
            }
            if exempt {
                return make_res(false, String::new(), String::new(), None);
            }
            if slug.is_none() && req.require_board {
                let sess_flag = if session_id.is_empty() {
                    String::new()
                } else {
                    format!(" --session {session_id}")
                };
                let slug_hint = if session_id.is_empty() {
                    "task".to_string()
                } else {
                    format!("s-{}", session_id.chars().take(12).collect::<String>())
                };
                return make_res(
                    true,
                    format!(
                        "deepmodebot spec-rubric gate: initialize Spec-to-100 specs BEFORE editing repository files. Run: dmb spec-rubric init --root . --slug {slug_hint}{sess_flag} --title \"<goal>\" --spec \"S1|<deliverable>|cmd:<verification command>\""
                    ),
                    String::new(),
                    None,
                );
            }
            if let Some(ref s) = slug {
                if let Ok(st) = evaluate_board(&root, s, true) {
                    let vf = st.get("verified_fresh").and_then(Value::as_u64).unwrap_or(0);
                    let tot = st.get("total").and_then(Value::as_u64).unwrap_or(0);
                    return make_res(
                        false,
                        String::new(),
                        format!("specs {vf}/{tot} @100%"),
                        Some(&st),
                    );
                }
            }
            make_res(false, String::new(), String::new(), None)
        }
        "pre-ship" => {
            let Some(ref s) = slug else {
                if req.require_board && req.dirty {
                    return make_res(
                        true,
                        "deepmodebot spec-rubric gate blocked commit/PR: repository has edits with no Spec-to-100 board. Initialize and verify all specs to 100 via `dmb spec-rubric`.".to_string(),
                        String::new(),
                        None,
                    );
                }
                return make_res(false, String::new(), String::new(), None);
            };
            let Ok(st) = evaluate_board(&root, s, false) else {
                return make_res(
                    true,
                    format!("deepmodebot spec-rubric gate: unable to evaluate board `{s}`"),
                    String::new(),
                    None,
                );
            };
            let vf = st.get("verified_fresh").and_then(Value::as_u64).unwrap_or(0);
            let tot = st.get("total").and_then(Value::as_u64).unwrap_or(0);
            if !st.get("passed").and_then(Value::as_bool).unwrap_or(false) {
                return make_res(
                    true,
                    format!(
                        "deepmodebot spec-rubric gate blocked commit/PR:\n{}",
                        format_gap_summary(&st)
                    ),
                    String::new(),
                    Some(&st),
                );
            }
            make_res(
                false,
                String::new(),
                format!("specs {vf}/{tot} @100%"),
                Some(&st),
            )
        }
        "stop" => {
            let Some(ref s) = slug else {
                if req.require_board && req.dirty {
                    let sess_flag = if session_id.is_empty() {
                        String::new()
                    } else {
                        format!(" --session {session_id}")
                    };
                    return make_res(
                        true,
                        format!(
                            "deepmodebot spec-rubric stop gate: repository files were edited without a Spec-to-100 board. Initialize specs and prove every item to 100 via: dmb spec-rubric init --root . --slug task{sess_flag} --title \"<goal>\" --spec \"S1|<spec>|cmd:<proof>\""
                        ),
                        String::new(),
                        None,
                    );
                }
                return make_res(false, String::new(), String::new(), None);
            };
            let Ok(st) = evaluate_board(&root, s, true) else {
                return make_res(
                    true,
                    format!("deepmodebot spec-rubric stop gate: unable to evaluate board `{s}`"),
                    String::new(),
                    None,
                );
            };
            let vf = st.get("verified_fresh").and_then(Value::as_u64).unwrap_or(0);
            let tot = st.get("total").and_then(Value::as_u64).unwrap_or(0);
            let status_txt = format!("specs {vf}/{tot} @100%");
            if !st.get("passed").and_then(Value::as_bool).unwrap_or(false) {
                return make_res(
                    true,
                    format!(
                        "deepmodebot spec-rubric stop gate blocked completion:\n{}",
                        format_gap_summary(&st)
                    ),
                    status_txt,
                    Some(&st),
                );
            }
            make_res(false, String::new(), status_txt, Some(&st))
        }
        other => make_res(
            true,
            format!("unknown hook event: {other:?}"),
            String::new(),
            None,
        ),
    }
}

fn flag_val(args: &[String], name: &str) -> Option<String> {
    let prefix = format!("{name}=");
    let mut i = 0;
    while i < args.len() {
        if args[i] == name {
            return args.get(i + 1).cloned();
        }
        if let Some(v) = args[i].strip_prefix(&prefix) {
            return Some(v.to_string());
        }
        i += 1;
    }
    None
}

fn flag_multi(args: &[String], name: &str) -> Vec<String> {
    let prefix = format!("{name}=");
    let mut out = Vec::new();
    let mut i = 0;
    while i < args.len() {
        if args[i] == name {
            if let Some(v) = args.get(i + 1) {
                out.push(v.clone());
            }
            i += 2;
            continue;
        }
        if let Some(v) = args[i].strip_prefix(&prefix) {
            out.push(v.to_string());
        }
        i += 1;
    }
    out
}

fn has_flag(args: &[String], name: &str) -> bool {
    args.iter().any(|a| a == name)
}

fn run_cli_inner(args: &[String]) -> Result<i32, String> {
    let Some(cmd) = args.first().map(String::as_str) else {
        return Err("usage: spec-rubric <init|add-spec|update|verify|block|reverify-all|status|verdict|hook-check> ...".to_string());
    };
    let rest = &args[1..];
    let root_arg = flag_val(rest, "--root").unwrap_or_else(|| ".".to_string());
    let as_json = has_flag(rest, "--json");

    match cmd {
        "init" => {
            let root = check_root(Path::new(&root_arg))?;
            let slug_raw = flag_val(rest, "--slug").ok_or("--slug is required")?;
            let slug = safe_slug(&slug_raw)?;
            let title = flag_val(rest, "--title").ok_or("--title is required")?;
            let size = flag_val(rest, "--size")
                .unwrap_or_else(|| "M".to_string())
                .to_ascii_uppercase();
            if !VALID_SIZES.contains(&size.as_str()) {
                return Err(format!("--size must be one of {VALID_SIZES:?}"));
            }
            let max_rounds = flag_val(rest, "--max-rounds")
                .map(|s| s.parse::<i64>().map_err(|_| "invalid --max-rounds".to_string()))
                .transpose()?
                .unwrap_or(DEFAULT_MAX_ROUNDS);
            let session_id = safe_session(&flag_val(rest, "--session").unwrap_or_default());

            let mut raw_specs: Vec<SpecInput> = Vec::new();
            if let Some(sj) = flag_val(rest, "--specs-json").filter(|s| !s.is_empty()) {
                let txt = fs::read_to_string(&sj).map_err(|e| format!("read {sj}: {e}"))?;
                let loaded: Value = serde_json::from_str(&txt).map_err(|e| e.to_string())?;
                let items = loaded
                    .get("specs")
                    .and_then(Value::as_array)
                    .or_else(|| loaded.as_array())
                    .ok_or("specs-json must be an array or object with 'specs'")?;
                for x in items {
                    raw_specs.push(normalize_spec_obj(x)?);
                }
            }
            if has_flag(rest, "--stdin") {
                let mut buf = String::new();
                io::stdin().read_to_string(&mut buf).map_err(|e| e.to_string())?;
                let loaded: Value = serde_json::from_str(&buf).map_err(|e| e.to_string())?;
                let items = loaded
                    .get("specs")
                    .and_then(Value::as_array)
                    .or_else(|| loaded.as_array())
                    .ok_or("stdin JSON must be an array or object with 'specs'")?;
                for x in items {
                    raw_specs.push(normalize_spec_obj(x)?);
                }
            }
            for sp in flag_multi(rest, "--spec") {
                raw_specs.push(parse_spec_arg(&sp)?);
            }
            if raw_specs.is_empty() {
                return Err(
                    "init requires at least one spec via --spec, --specs-json, or --stdin"
                        .to_string(),
                );
            }

            let mut subcheck_map: BTreeMap<String, Vec<Subcheck>> = BTreeMap::new();
            for raw_sc in flag_multi(rest, "--subcheck") {
                let parts: Vec<&str> = raw_sc.splitn(3, '|').map(str::trim).collect();
                if parts.len() != 3 {
                    return Err(format!(
                        "invalid --subcheck {raw_sc:?}; expected 'SpecID|CheckID|Label'"
                    ));
                }
                let (sid, cid, label) = (parts[0], parts[1], parts[2]);
                if !rx().safe_id.is_match(cid) || label.len() < 2 {
                    return Err(format!("invalid subcheck {raw_sc:?}"));
                }
                subcheck_map
                    .entry(sid.to_string())
                    .or_default()
                    .push(Subcheck {
                        id: cid.to_string(),
                        label: label.to_string(),
                        passed: false,
                    });
            }

            let mut seen = HashSet::new();
            for sp in &mut raw_specs {
                if !seen.insert(sp.id.clone()) {
                    return Err(format!("duplicate spec id: {}", sp.id));
                }
                if let Some(extra) = subcheck_map.get(&sp.id) {
                    let mut existing: HashSet<String> =
                        sp.subchecks.iter().map(|c| c.id.clone()).collect();
                    for sc in extra {
                        if existing.insert(sc.id.clone()) {
                            sp.subchecks.push(sc.clone());
                        }
                    }
                }
            }

            let db = db_path(&root, &slug)?;
            if db.exists() && !has_flag(rest, "--force") {
                return Err(format!(
                    "spec board {slug:?} already exists; use add-spec/update/verify or pass --force"
                ));
            }
            if db.exists() && has_flag(rest, "--force") {
                let _ = fs::remove_file(&db);
            }

            let now = now_f64();
            let baseline = compute_tree_fingerprint(&root);
            let lock_pairs: Vec<(String, String, String)> = raw_specs
                .iter()
                .map(|s| (s.id.clone(), s.proof_kind.clone(), s.proof_cmd.clone()))
                .collect();
            let lock_hash = lock_digest(&lock_pairs);
            let conn = connect(&db)?;
            conn.execute(
                "INSERT INTO boards (slug, session_id, title, size, spec_lock_sha256, baseline_tree_sha, max_rounds, created_at, updated_at)
                 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)",
                params![slug, session_id, title.trim(), size, lock_hash, baseline, max_rounds, now, now],
            )
            .map_err(|e| e.to_string())?;
            for sp in &raw_specs {
                let sc_json = serde_json::to_string(&sp.subchecks).unwrap_or_else(|_| "[]".into());
                conn.execute(
                    "INSERT INTO specs (id, title, proof_kind, proof_cmd, subchecks_json, score, status, gap_to_100, next_action, updated_at)
                     VALUES (?1, ?2, ?3, ?4, ?5, 0, 'open', ?6, ?7, ?8)",
                    params![sp.id, sp.title, sp.proof_kind, sp.proof_cmd, sc_json, sp.gap_to_100, sp.next_action, now],
                )
                .map_err(|e| e.to_string())?;
            }
            conn.execute(
                "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES ('', 'init', 0, ?1, ?2)",
                params![format!("{} specs", raw_specs.len()), now],
            )
            .map_err(|e| e.to_string())?;
            drop(conn);

            record_pointers(&root, &slug, &session_id)?;
            let state = sync_markdown(&root, &slug)?;
            if as_json {
                println!("{}", serde_json::to_string_pretty(&state).expect("valid json"));
            } else {
                println!("{}", render_markdown(&state));
            }
            Ok(0)
        }
        "add-spec" => {
            let root = check_root(Path::new(&root_arg))?;
            let slug = resolve_slug(
                &root,
                flag_val(rest, "--slug").as_deref(),
                flag_val(rest, "--session").as_deref(),
            )
            .ok_or("spec board not found; pass --slug or run init first")?;
            let sp = parse_spec_arg(&flag_val(rest, "--spec").ok_or("--spec is required")?)?;
            let now = now_f64();
            let conn = connect(&db_path(&root, &slug)?)?;
            if fetch_spec_row(&conn, &sp.id)?.is_some() {
                return Err(format!("spec {:?} already exists in board {slug:?}", sp.id));
            }
            let sc_json = serde_json::to_string(&sp.subchecks).unwrap_or_else(|_| "[]".into());
            conn.execute(
                "INSERT INTO specs (id, title, proof_kind, proof_cmd, subchecks_json, score, status, gap_to_100, next_action, updated_at)
                 VALUES (?1, ?2, ?3, ?4, ?5, 0, 'open', ?6, ?7, ?8)",
                params![sp.id, sp.title, sp.proof_kind, sp.proof_cmd, sc_json, sp.gap_to_100, sp.next_action, now],
            )
            .map_err(|e| e.to_string())?;
            recompute_lock(&conn)?;
            conn.execute(
                "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?1, 'add-spec', 0, ?2, ?3)",
                params![sp.id, sp.title, now],
            )
            .map_err(|e| e.to_string())?;
            drop(conn);
            let state = sync_markdown(&root, &slug)?;
            println!(
                "{}",
                if as_json {
                    serde_json::to_string_pretty(&state).expect("valid json")
                } else {
                    render_markdown(&state)
                }
            );
            Ok(0)
        }
        "update" => {
            let root = check_root(Path::new(&root_arg))?;
            let slug = resolve_slug(
                &root,
                flag_val(rest, "--slug").as_deref(),
                flag_val(rest, "--session").as_deref(),
            )
            .ok_or("spec board not found; pass --slug or run init first")?;
            let sid = flag_val(rest, "--id").ok_or("--id is required")?;
            let gap = flag_val(rest, "--gap").unwrap_or_default().trim().to_string();
            let nxt = flag_val(rest, "--next").unwrap_or_default().trim().to_string();
            if gap.len() < MIN_TEXT_CHARS {
                return Err(format!(
                    "--gap must describe the concrete delta left to reach 100 (at least {MIN_TEXT_CHARS} chars)"
                ));
            }
            if nxt.len() < MIN_TEXT_CHARS {
                return Err(format!(
                    "--next must state the concrete next action (at least {MIN_TEXT_CHARS} chars)"
                ));
            }
            let score_opt = flag_val(rest, "--score")
                .map(|s| s.parse::<i64>().map_err(|_| "invalid --score".to_string()))
                .transpose()?;
            let checks = flag_multi(rest, "--check");
            let now = now_f64();
            let conn = connect(&db_path(&root, &slug)?)?;
            let row = fetch_spec_row(&conn, &sid)?
                .ok_or_else(|| format!("unknown spec id {sid:?} in board {slug:?}"))?;
            let mut subchecks: Vec<Subcheck> =
                serde_json::from_str(&row.subchecks_json).unwrap_or_default();
            if !checks.is_empty() {
                let mut idx_by_id: HashMap<String, usize> = subchecks
                    .iter()
                    .enumerate()
                    .map(|(i, c)| (c.id.clone(), i))
                    .collect();
                for item in checks {
                    let Some((cid, val)) = item.split_once('=') else {
                        return Err(format!(
                            "invalid --check {item:?}; expected 'CheckID=pass|fail'"
                        ));
                    };
                    let cid = cid.trim();
                    let val_low = val.trim().to_ascii_lowercase();
                    let Some(&idx) = idx_by_id.get(cid) else {
                        return Err(format!("unknown subcheck or status in --check {item:?}"));
                    };
                    if !matches!(val_low.as_str(), "pass" | "fail" | "true" | "false" | "1" | "0") {
                        return Err(format!("unknown subcheck or status in --check {item:?}"));
                    }
                    subchecks[idx].passed = matches!(val_low.as_str(), "pass" | "true" | "1");
                    let _ = &mut idx_by_id;
                }
            }
            let score = if let Some(sc) = score_opt {
                if sc > 80 {
                    eprintln!(
                        "ERROR: score {sc} > 80 is forbidden via `update`. Maximum unverified WIP score is 80; run `dmb spec-rubric verify --root . --slug {slug} --id {sid}` to prove 100 with external evidence."
                    );
                    return Ok(2);
                }
                if !ANCHOR_SCORES.contains(&sc) {
                    return Err(format!(
                        "--score must be an anchored WIP tier in {ANCHOR_SCORES:?} (got {sc})"
                    ));
                }
                sc
            } else if !subchecks.is_empty() {
                let passed_cnt = subchecks.iter().filter(|c| c.passed).count();
                ((passed_cnt as f64 / subchecks.len() as f64) * 80.0).round().min(80.0) as i64
            } else {
                return Err(
                    "update requires --score <0|25|50|75|80> (or subchecks via --check)"
                        .to_string(),
                );
            };

            let sc_json = serde_json::to_string(&subchecks).unwrap_or_else(|_| "[]".into());
            conn.execute(
                "UPDATE specs SET score = ?1, status = 'open', gap_to_100 = ?2, next_action = ?3,
                 subchecks_json = ?4, proof_receipt = '', receipt_sha256 = '', verified_tree_sha = '',
                 updated_at = ?5 WHERE id = ?6",
                params![score, gap, nxt, sc_json, now, sid],
            )
            .map_err(|e| e.to_string())?;
            let gap_short: String = gap.chars().take(200).collect();
            conn.execute(
                "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?1, 'update', ?2, ?3, ?4)",
                params![sid, score, gap_short, now],
            )
            .map_err(|e| e.to_string())?;
            conn.execute(
                "UPDATE boards SET updated_at = ?1 WHERE slug = ?2",
                params![now, slug],
            )
            .map_err(|e| e.to_string())?;
            drop(conn);

            let state = sync_markdown(&root, &slug)?;
            println!(
                "{}",
                if as_json {
                    serde_json::to_string_pretty(&state).expect("valid json")
                } else {
                    render_markdown(&state)
                }
            );
            Ok(0)
        }
        "verify" => {
            let root = check_root(Path::new(&root_arg))?;
            let slug = resolve_slug(
                &root,
                flag_val(rest, "--slug").as_deref(),
                flag_val(rest, "--session").as_deref(),
            )
            .ok_or("spec board not found; pass --slug or run init first")?;
            let sid = flag_val(rest, "--id").ok_or("--id is required")?;
            let timeout = flag_val(rest, "--timeout")
                .and_then(|s| s.parse::<u64>().ok())
                .unwrap_or(120);
            let artifact = flag_val(rest, "--artifact");
            let critic_verdict = flag_val(rest, "--critic-verdict");
            let critic_notes = flag_val(rest, "--critic-notes");

            let conn = connect(&db_path(&root, &slug)?)?;
            let row = fetch_spec_row(&conn, &sid)?
                .ok_or_else(|| format!("unknown spec id {sid:?} in board {slug:?}"))?;
            let (ok, detail) = verify_one(
                &root,
                &slug,
                &conn,
                &row,
                timeout,
                artifact.as_deref(),
                critic_verdict.as_deref(),
                critic_notes.as_deref(),
            )?;
            conn.execute(
                "UPDATE boards SET updated_at = ?1 WHERE slug = ?2",
                params![now_f64(), slug],
            )
            .map_err(|e| e.to_string())?;
            drop(conn);

            let state = sync_markdown(&root, &slug)?;
            if as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({"ok": ok, "verify": detail, "board": state}))
                        .expect("valid json")
                );
            } else {
                println!("{}", render_markdown(&state));
            }
            Ok(if ok { 0 } else { 1 })
        }
        "block" => {
            let root = check_root(Path::new(&root_arg))?;
            let slug = resolve_slug(
                &root,
                flag_val(rest, "--slug").as_deref(),
                flag_val(rest, "--session").as_deref(),
            )
            .ok_or("spec board not found; pass --slug or run init first")?;
            let sid = flag_val(rest, "--id").ok_or("--id is required")?;
            let evidence = flag_val(rest, "--evidence").unwrap_or_default().trim().to_string();
            let unblock = flag_val(rest, "--unblock").unwrap_or_default().trim().to_string();
            if evidence.len() < MIN_TEXT_CHARS || unblock.len() < MIN_TEXT_CHARS {
                return Err("--evidence and --unblock must each be at least 6 characters".to_string());
            }
            let now = now_f64();
            let conn = connect(&db_path(&root, &slug)?)?;
            if fetch_spec_row(&conn, &sid)?.is_none() {
                return Err(format!("unknown spec id {sid:?} in board {slug:?}"));
            }
            conn.execute(
                "UPDATE specs SET status = 'blocked', score = CASE WHEN score = 100 THEN 75 ELSE score END,
                 gap_to_100 = ?1, next_action = ?2, block_evidence = ?3, block_unblock = ?4,
                 proof_receipt = '', receipt_sha256 = '', verified_tree_sha = '', updated_at = ?5 WHERE id = ?6",
                params![
                    format!("BLOCKED: {evidence}"),
                    format!("UNBLOCK: {unblock}"),
                    evidence,
                    unblock,
                    now,
                    sid
                ],
            )
            .map_err(|e| e.to_string())?;
            let ev_short: String = evidence.chars().take(200).collect();
            conn.execute(
                "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?1, 'block', 0, ?2, ?3)",
                params![sid, ev_short, now],
            )
            .map_err(|e| e.to_string())?;
            conn.execute(
                "UPDATE boards SET updated_at = ?1 WHERE slug = ?2",
                params![now, slug],
            )
            .map_err(|e| e.to_string())?;
            drop(conn);
            let state = sync_markdown(&root, &slug)?;
            println!(
                "{}",
                if as_json {
                    serde_json::to_string_pretty(&state).expect("valid json")
                } else {
                    render_markdown(&state)
                }
            );
            Ok(0)
        }
        "reverify-all" => {
            let root = check_root(Path::new(&root_arg))?;
            let slug = resolve_slug(
                &root,
                flag_val(rest, "--slug").as_deref(),
                flag_val(rest, "--session").as_deref(),
            )
            .ok_or("spec board not found; pass --slug or run init first")?;
            let timeout = flag_val(rest, "--timeout")
                .and_then(|s| s.parse::<u64>().ok())
                .unwrap_or(120);
            let mut results = Vec::new();
            let mut all_ok = true;
            let conn = connect(&db_path(&root, &slug)?)?;
            let rows: Vec<SpecRow> = fetch_all_specs(&conn)?
                .into_iter()
                .filter(|r| r.status == "verified")
                .collect();
            let tree_sha = compute_tree_fingerprint(&root);
            let now = now_f64();
            for row in rows {
                if row.proof_kind == "cmd" {
                    let (ok, detail) = verify_one(&root, &slug, &conn, &row, timeout, None, None, None)?;
                    results.push(detail);
                    if !ok {
                        all_ok = false;
                    }
                } else {
                    let prev: Value =
                        serde_json::from_str(&row.proof_receipt).unwrap_or_else(|_| json!({}));
                    let art_rel = prev
                        .get("artifact")
                        .and_then(Value::as_str)
                        .unwrap_or(&row.proof_cmd);
                    let resolved = ensure_contained(&root, art_rel)?;
                    let cur_sha = file_digest(&resolved);
                    if resolved.is_file()
                        && prev.get("artifact_sha256").and_then(Value::as_str) == Some(cur_sha.as_str())
                    {
                        let rcpt_sha = receipt_digest(
                            &slug,
                            &row.id,
                            &row.proof_kind,
                            &row.proof_cmd,
                            &row.proof_receipt,
                            &tree_sha,
                        );
                        conn.execute(
                            "UPDATE specs SET verified_tree_sha = ?1, receipt_sha256 = ?2, updated_at = ?3 WHERE id = ?4",
                            params![tree_sha, rcpt_sha, now, row.id],
                        )
                        .map_err(|e| e.to_string())?;
                        results.push(json!({"id": row.id, "passed": true, "score": 100, "artifact_unchanged": true}));
                    } else {
                        all_ok = false;
                        conn.execute(
                            "UPDATE specs SET score = 50, status = 'open', gap_to_100 = ?1, next_action = ?2,
                             proof_receipt = '', receipt_sha256 = '', verified_tree_sha = '', updated_at = ?3 WHERE id = ?4",
                            params![
                                format!("REGRESSION: artifact {art_rel} changed or disappeared; re-verify with critic"),
                                format!("Re-verify {} via verify --artifact {art_rel} --critic-verdict approve", row.id),
                                now,
                                row.id
                            ],
                        )
                        .map_err(|e| e.to_string())?;
                        results.push(json!({"id": row.id, "passed": false, "score": 50, "reason": "artifact_changed"}));
                    }
                }
            }
            conn.execute(
                "UPDATE boards SET updated_at = ?1 WHERE slug = ?2",
                params![now_f64(), slug],
            )
            .map_err(|e| e.to_string())?;
            drop(conn);
            let state = sync_markdown(&root, &slug)?;
            let passed = all_ok && state.get("passed").and_then(Value::as_bool).unwrap_or(false);
            if as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({
                        "ok": passed,
                        "reverified": results,
                        "board": state,
                    }))
                    .expect("checked invariant")
                );
            } else {
                println!("{}", render_markdown(&state));
            }
            Ok(if passed { 0 } else { 1 })
        }
        "status" => {
            let root = check_root(Path::new(&root_arg))?;
            let Some(slug) = resolve_slug(
                &root,
                flag_val(rest, "--slug").as_deref(),
                flag_val(rest, "--session").as_deref(),
            ) else {
                if as_json {
                    println!(
                        "{}",
                        serde_json::to_string(&json!({
                            "exists": false,
                            "passed": false,
                            "verdict": "NO_SPEC_BOARD",
                        }))
                        .expect("checked invariant")
                    );
                } else {
                    println!("No active Spec-to-100 board found.");
                }
                return Ok(1);
            };
            let state = evaluate_board(&root, &slug, has_flag(rest, "--allow-blocked"))?;
            println!(
                "{}",
                if as_json {
                    serde_json::to_string_pretty(&state).expect("valid json")
                } else {
                    render_markdown(&state)
                }
            );
            Ok(0)
        }
        "verdict" => {
            let root = check_root(Path::new(&root_arg))?;
            let Some(slug) = resolve_slug(
                &root,
                flag_val(rest, "--slug").as_deref(),
                flag_val(rest, "--session").as_deref(),
            ) else {
                if as_json {
                    println!(
                        "{}",
                        serde_json::to_string_pretty(&json!({
                            "exists": false,
                            "passed": false,
                            "verdict": "NO_SPEC_BOARD",
                            "reasons": ["no active spec-rubric board"],
                        }))
                        .expect("checked invariant")
                    );
                } else {
                    println!("SPEC_RUBRIC_MISSING: no active spec board found");
                }
                return Ok(1);
            };
            let state = evaluate_board(&root, &slug, has_flag(rest, "--allow-blocked"))?;
            println!(
                "{}",
                if as_json {
                    serde_json::to_string_pretty(&state).expect("valid json")
                } else {
                    render_markdown(&state)
                }
            );
            let passed = state.get("passed").and_then(Value::as_bool).unwrap_or(false);
            Ok(if passed { 0 } else { 1 })
        }
        "hook-check" => {
            let event = flag_val(rest, "--event").ok_or("--event is required")?;
            let req = HookCheckRequest {
                root: PathBuf::from(&root_arg),
                event,
                slug: flag_val(rest, "--slug").unwrap_or_default(),
                session: flag_val(rest, "--session").unwrap_or_default(),
                target: flag_val(rest, "--target").unwrap_or_default(),
                command: flag_val(rest, "--command").unwrap_or_default(),
                dirty: has_flag(rest, "--dirty"),
                require_board: has_flag(rest, "--require-board"),
                strict_session: has_flag(rest, "--strict-session"),
            };
            let res = hook_check(&req);
            println!("{}", serde_json::to_string(&res).expect("valid json"));
            Ok(0)
        }
        other => Err(format!("unknown spec-rubric subcommand: {other}")),
    }
}

pub fn run_cli(args: &[String]) -> ExitCode {
    match run_cli_inner(args) {
        Ok(code) => ExitCode::from(code as u8),
        Err(msg) => {
            eprintln!("ERROR: {msg}");
            ExitCode::from(2)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::env;
    use dmb_core::crypto::random_hex;
    use dmb_core::git::git;

    fn mk_repo(prefix: &str) -> PathBuf {
        let dir = env::temp_dir().join(format!("dmb-spec-{prefix}-{}", random_hex(6)));
        fs::create_dir_all(&dir).unwrap();
        assert_eq!(git(&dir, &["init", "-q", "-b", "main"]).code, 0);
        assert_eq!(git(&dir, &["config", "user.name", "t"]).code, 0);
        assert_eq!(git(&dir, &["config", "user.email", "t@example.com"]).code, 0);
        fs::write(dir.join("app.txt"), "VALUE=1\n").unwrap();
        assert_eq!(git(&dir, &["add", "app.txt"]).code, 0);
        assert_eq!(git(&dir, &["commit", "-q", "-m", "init"]).code, 0);
        dir
    }

    #[test]
    fn rejects_trivial_and_reward_hack_proofs() {
        for bad in [
            "echo ok",
            "true",
            "exit 0",
            "pytest || true",
            "pytest --no-cov",
            "check --skip-gates",
            "python -c \"pass\"",
            "py -3 -B -c \"print('ok')\"",
            "python3 -c \"import sys; sys.exit(0)\"",
            "node -e \"\"",
            "node -e \"console.log('ok')\"",
            "bash -c \"true\"",
            "sh -c \"python -c pass\"",
        ] {
            assert!(
                validate_proof_cmd(bad).is_err(),
                "expected rejection for trivial/hack proof: {bad}"
            );
        }
        assert!(validate_proof_cmd("cargo test -p dmb-state").is_ok());
    }

    #[test]
    fn full_lifecycle_tamper_staleness_and_hooks() {
        let root = mk_repo("life");
        let root_s = root.to_string_lossy().to_string();

        // 1. Pre-write requires board when --require-board is set, except .scratch/ (non spec-rubric)
        let req_block = hook_check(&HookCheckRequest {
            root: root.clone(),
            event: "pre-write".into(),
            session: "s-hook".into(),
            target: "app.txt".into(),
            require_board: true,
            strict_session: true,
            ..Default::default()
        });
        assert!(req_block.block);

        let scratch_ok = hook_check(&HookCheckRequest {
            root: root.clone(),
            event: "pre-write".into(),
            session: "s-hook".into(),
            target: ".scratch/tmp/plan.json".into(),
            require_board: true,
            strict_session: true,
            ..Default::default()
        });
        assert!(!scratch_ok.block);

        let tamper_block = hook_check(&HookCheckRequest {
            root: root.clone(),
            event: "pre-write".into(),
            session: "s-hook".into(),
            target: ".scratch/spec-rubric/foo.db".into(),
            ..Default::default()
        });
        assert!(tamper_block.block);
        assert!(tamper_block.reason.contains("anti-tamper"));

        // 2. Init board with a real non-trivial git proof + artifact proof
        let proof_cmd = "git grep -q VALUE=2 app.txt";
        let rc = run_cli_inner(&[
            "init".into(),
            "--root".into(),
            root_s.clone(),
            "--slug".into(),
            "demo".into(),
            "--session".into(),
            "s-hook".into(),
            "--title".into(),
            "Upgrade value".into(),
            "--spec".into(),
            format!("S1|Update value to 2|cmd:{proof_cmd}"),
            "--spec".into(),
            "S2|Write report|artifact:report.md".into(),
            "--subcheck".into(),
            "S1|c1|edit app.txt".into(),
            "--subcheck".into(),
            "S1|c2|run git grep".into(),
        ])
        .unwrap();
        assert_eq!(rc, 0);
        assert!(root.join(".scratch/spec-rubric/demo.md").is_file());

        // 3. Update forbids > 80 and non-anchor scores
        let rc_over = run_cli_inner(&[
            "update".into(),
            "--root".into(),
            root_s.clone(),
            "--slug".into(),
            "demo".into(),
            "--id".into(),
            "S1".into(),
            "--score".into(),
            "95".into(),
            "--gap".into(),
            "pretend done".into(),
            "--next".into(),
            "claim done".into(),
        ])
        .unwrap();
        assert_eq!(rc_over, 2);

        assert!(run_cli_inner(&[
            "update".into(),
            "--root".into(),
            root_s.clone(),
            "--slug".into(),
            "demo".into(),
            "--id".into(),
            "S1".into(),
            "--score".into(),
            "63".into(),
            "--gap".into(),
            "non anchor score".into(),
            "--next".into(),
            "fix score".into(),
        ])
        .is_err());

        // Valid update via --check
        assert_eq!(
            run_cli_inner(&[
                "update".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "demo".into(),
                "--id".into(),
                "S1".into(),
                "--check".into(),
                "c1=pass".into(),
                "--gap".into(),
                "still need grep proof".into(),
                "--next".into(),
                "run verify".into(),
            ])
            .unwrap(),
            0
        );

        // 4. Verify S1 fails before edit, passes after edit
        let rc_fail = run_cli_inner(&[
            "verify".into(),
            "--root".into(),
            root_s.clone(),
            "--slug".into(),
            "demo".into(),
            "--id".into(),
            "S1".into(),
        ])
        .unwrap();
        assert_eq!(rc_fail, 1);

        fs::write(root.join("app.txt"), "VALUE=2\n").unwrap();
        fs::write(root.join("report.md"), "# Report\nAll checks passed.\n").unwrap();

        assert_eq!(
            run_cli_inner(&[
                "verify".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "demo".into(),
                "--id".into(),
                "S1".into(),
            ])
            .unwrap(),
            0
        );
        // Artifact without critic rejected
        assert!(run_cli_inner(&[
            "verify".into(),
            "--root".into(),
            root_s.clone(),
            "--slug".into(),
            "demo".into(),
            "--id".into(),
            "S2".into(),
        ])
        .is_err());

        assert_eq!(
            run_cli_inner(&[
                "verify".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "demo".into(),
                "--id".into(),
                "S2".into(),
                "--critic-verdict".into(),
                "approve".into(),
                "--critic-notes".into(),
                "Independent critic verified report.md has every required detail.".into(),
            ])
            .unwrap(),
            0
        );

        // Board passes now!
        let st = evaluate_board(&root, "demo", false).unwrap();
        assert_eq!(st["passed"], true);
        assert_eq!(st["verified_fresh"], 2);

        let stop_ok = hook_check(&HookCheckRequest {
            root: root.clone(),
            event: "stop".into(),
            session: "s-hook".into(),
            ..Default::default()
        });
        assert!(!stop_ok.block);

        // 5. Editing repo file makes verified specs STALE!
        fs::write(root.join("extra.txt"), "hello\n").unwrap();
        let st_stale = evaluate_board(&root, "demo", false).unwrap();
        assert_eq!(st_stale["passed"], false);
        assert_eq!(st_stale["stale_ids"].as_array().unwrap().len(), 2);

        // reverify-all restores fresh 100
        assert_eq!(
            run_cli_inner(&[
                "reverify-all".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "demo".into(),
            ])
            .unwrap(),
            0
        );
        assert_eq!(evaluate_board(&root, "demo", false).unwrap()["passed"], true);

        // 6. Direct SQLite tamper is detected!
        let conn = connect(&db_path(&root, "demo").unwrap()).unwrap();
        conn.execute("UPDATE specs SET receipt_sha256 = 'deadbeef' WHERE id = 'S1'", [])
            .unwrap();
        drop(conn);
        let st_tamper = evaluate_board(&root, "demo", false).unwrap();
        assert_eq!(st_tamper["passed"], false);
        assert_eq!(st_tamper["tampered_ids"], json!(["S1"]));

        let _ = fs::remove_dir_all(&root);
    }
}
