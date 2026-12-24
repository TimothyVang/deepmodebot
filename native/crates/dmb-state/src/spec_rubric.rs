use dmb_core::crypto::sha256_hex;
use dmb_core::paths::{atomic_write_text, ensure_scratch_dir, real_path, validate_root};
use dmb_core::process::new_command;
use dmb_core::windows_job::JobGuard;
use regex::Regex;
use rusqlite::{params, Connection, TransactionBehavior};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::{ExitCode, Stdio};
use std::sync::{mpsc, LazyLock, OnceLock};
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

pub const ANCHOR_SCORES: &[i64] = &[0, 25, 50, 75, 80];
pub const VALID_SIZES: &[&str] = &["S", "M", "L"];
pub const VALID_PROOF_KINDS: &[&str] = &["cmd", "test", "artifact", "critic"];
pub const MIN_TEXT_CHARS: usize = 6;
pub const MIN_CRITIC_NOTES_CHARS: usize = 20;
pub const DEFAULT_MAX_ROUNDS: i64 = 3;
pub const MAX_HASH_FILE_BYTES: u64 = 2 * 1024 * 1024;
const MAX_PIPE_CAPTURE_BYTES: usize = 1024 * 1024;

mod digest_cache;
mod execution;
pub use digest_cache::{enable as enable_digest_cache, full_content_hash};
pub use execution::{refresh_stale_stop_proofs, verification_in_progress};
use execution::{EvidenceCache, VerificationFence};

/// A live OS lock, not a timestamp or receipt, controls the verification write fence.
pub fn verification_write_fence(root: &Path, target: &Path) -> Option<String> {
    let resolved = real_path(target);
    let scratch = real_path(&root.join(".scratch"));
    if resolved != scratch && resolved.starts_with(&scratch) {
        return None;
    }
    execution::fence_reason(root)
}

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
            r"(?im)(?:\|\|\s*true\b|;\s*true\s*$|;\s*exit\s+0\s*$|\|\|\s*exit\s+0\b|--(?:no-verify|skip-gates?|skip-verify|skip-validation|skip-reference|skip-fidelity|bypass-gate|no-cov|pass-if-no-tests|passWithNoTests)\b|(?:spec_rubric\.py|dmb\s+spec(?:-rubric)?)\b[^\n;&|]*\b(?:update|verify)\b)",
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
    #[serde(default)]
    proof_kind: String,
    #[serde(default)]
    proof_cmd: String,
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
    let Ok(mut file) = fs::File::open(path) else {
        return "missing".to_string();
    };
    let mut hash = Sha256::new();
    let mut buffer = [0u8; 65536];
    loop {
        match file.read(&mut buffer) {
            Ok(0) => return hex::encode(hash.finalize()),
            Ok(n) => hash.update(&buffer[..n]),
            Err(_) => return "missing".to_string(),
        }
    }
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

fn excluded_status_row(root: &Path, code: &str, norm: &str) -> bool {
    if norm == ".scratch" || norm.starts_with(".scratch/") || norm.contains("__pycache__") {
        return true;
    }
    code == "??" && is_contained_linked_worktree(root, norm)
}

/// Containment puts worktrees at `.worktrees/<name>/`, which the non-git walk already skips.
/// git reports such a linked worktree as one untracked row whose digest is the constant "nonfile",
/// so only its presence entered the fingerprint, and adding one staled every board on the root.
/// Plain nested repositories, and anything outside `.worktrees/`, still count.
fn is_contained_linked_worktree(root: &Path, norm: &str) -> bool {
    let Some(name) = norm.strip_prefix(".worktrees/").and_then(|n| n.strip_suffix('/')) else {
        return false;
    };
    if name.is_empty() || name.contains('/') {
        return false;
    }
    let dir = root.join(".worktrees").join(name);
    let Ok(pointer) = fs::read_to_string(dir.join(".git")) else {
        return false;
    };
    let Some(gitdir) = pointer.trim().strip_prefix("gitdir:").map(|p| dir.join(p.trim())) else {
        return false;
    };
    gitdir.join("commondir").is_file() && gitdir.join("HEAD").is_file()
}

fn excluded_content_path(norm: &str) -> bool {
    norm == ".scratch" || norm.starts_with(".scratch/") || norm.contains("__pycache__")
}

/// Mode a dirty path would be committed with: the executable bit where the OS has one, else the
/// mode already in the index (Windows checkouts do not track it).
fn worktree_mode(meta: &fs::Metadata, index_mode: Option<&str>) -> String {
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = index_mode;
        if meta.permissions().mode() & 0o111 != 0 { "100755" } else { "100644" }.to_string()
    }
    #[cfg(not(unix))]
    {
        let _ = meta;
        index_mode.unwrap_or("100644").to_string()
    }
}

/// Every tracked or untracked path mapped to `<mode> <sha256 of its bytes on disk>`.
/// Committing, staging and branch switches never rewrite the working tree, so they leave this
/// unchanged and proofs stay fresh across the commit that ships them; any byte change (including
/// one git's clean/EOL filters would hide) or mode change stales it. Paths come from
/// NUL-delimited git output, so names with quotes, tabs or newlines are never mangled.
fn git_content_entries(root: &Path) -> Option<BTreeMap<String, String>> {
    let (index, status) = std::thread::scope(|scope| {
        let index = scope.spawn(|| run_git_nolock(root, &["ls-files", "-s", "-z"]));
        let status = run_git_nolock(root, &["status", "--porcelain=v1", "-uall", "-z"]);
        (index.join().ok().flatten(), status)
    });
    let ((0, idx_out), (0, st_out)) = (index?, status?) else {
        return None;
    };
    let mut modes: BTreeMap<String, Option<String>> = BTreeMap::new();
    for record in idx_out.split('\0') {
        let Some((meta, path)) = record.split_once('\t') else {
            continue;
        };
        if !excluded_content_path(path) {
            modes.insert(path.to_string(), meta.split_whitespace().next().map(str::to_owned));
        }
    }
    let mut records = st_out.split('\0');
    while let Some(row) = records.next() {
        if row.len() < 4 {
            continue;
        }
        let code = &row[..2];
        if code.contains('R') || code.contains('C') {
            records.next(); // rename/copy source; the destination is `row`
        }
        let path = &row[3..];
        if !excluded_status_row(root, code, path) {
            modes.entry(path.to_string()).or_insert(None);
        }
    }
    Some(digest_cache::content_entries(root, modes))
}

pub fn compute_tree_fingerprint(root: &Path) -> String {
    let mut hasher = Sha256::new();
    hasher.update(format!("ROOT:{:?}\n", real_path(root)).as_bytes());
    if root.join(".git").exists() {
        if let Some(entries) = git_content_entries(root) {
            for (path, blob) in entries {
                hasher.update(format!("F:{path}:{blob}\n").as_bytes());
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
        "target",
        "dist",
        "build",
        ".next",
        ".nuxt",
        "vendor",
        "out",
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

fn locked_proof(command: &str, checks: &[Subcheck]) -> String {
    if checks.is_empty() {
        return command.to_string();
    }
    let definitions: Vec<_> = checks.iter()
        .map(|c| (&c.id, &c.label, &c.proof_kind, &c.proof_cmd))
        .collect();
    format!("{command}\nSUBCHECKS:{}", serde_json::to_string(&definitions).expect("serializable"))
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

fn remove_db_files(db: &Path) {
    let _ = fs::remove_file(db);
    let mut wal = db.as_os_str().to_os_string();
    wal.push("-wal");
    let _ = fs::remove_file(PathBuf::from(wal));
    let mut shm = db.as_os_str().to_os_string();
    shm.push("-shm");
    let _ = fs::remove_file(PathBuf::from(shm));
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
             paused INTEGER NOT NULL DEFAULT 0,
             pause_reason TEXT NOT NULL DEFAULT '',
             paused_at REAL NOT NULL DEFAULT 0,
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
         );
         CREATE TABLE IF NOT EXISTS notes (
             id INTEGER PRIMARY KEY AUTOINCREMENT,
             spec_id TEXT NOT NULL DEFAULT '',
             kind TEXT NOT NULL DEFAULT 'note',
             body TEXT NOT NULL,
             created_at REAL NOT NULL
         );",
    )
    .map_err(|e| e.to_string())?;
    // Idempotent column migration for pre-existing boards without pause metadata.
    let mut cols = HashSet::new();
    {
        let mut stmt = conn
            .prepare("PRAGMA table_info(boards)")
            .map_err(|e| e.to_string())?;
        let rows = stmt
            .query_map([], |r| r.get::<_, String>(1))
            .map_err(|e| e.to_string())?;
        for c in rows.flatten() {
            cols.insert(c);
        }
    }
    if !cols.contains("paused") {
        let _ = conn.execute(
            "ALTER TABLE boards ADD COLUMN paused INTEGER NOT NULL DEFAULT 0",
            [],
        );
    }
    if !cols.contains("pause_reason") {
        let _ = conn.execute(
            "ALTER TABLE boards ADD COLUMN pause_reason TEXT NOT NULL DEFAULT ''",
            [],
        );
    }
    if !cols.contains("paused_at") {
        let _ = conn.execute(
            "ALTER TABLE boards ADD COLUMN paused_at REAL NOT NULL DEFAULT 0",
            [],
        );
    }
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

fn split_shell_segments(cmd: &str) -> Result<Vec<String>, ()> {
    let mut segments = Vec::new();
    let mut cur = String::new();
    let mut chars = cmd.chars().peekable();
    let mut in_single = false;
    let mut in_double = false;
    while let Some(c) = chars.next() {
        if in_single {
            if c == '\'' {
                in_single = false;
            }
            cur.push(c);
            continue;
        }
        if in_double {
            cur.push(c);
            if c == '\\' {
                if let Some(next) = chars.next() {
                    cur.push(next);
                }
            } else if c == '"' {
                in_double = false;
            }
            continue;
        }
        match c {
            '\\' => {
                cur.push(c);
                if let Some(next) = chars.next() {
                    cur.push(next);
                }
            }
            '\'' => {
                in_single = true;
                cur.push(c);
            }
            '"' => {
                in_double = true;
                cur.push(c);
            }
            ';' | '\n' => {
                let trimmed = cur.trim();
                if !trimmed.is_empty() {
                    segments.push(trimmed.to_string());
                }
                cur.clear();
            }
            '&' => {
                if cur.ends_with('>') || cur.ends_with('<') || chars.peek() == Some(&'>') {
                    cur.push(c);
                    continue;
                }
                if chars.peek() == Some(&'&') {
                    chars.next();
                }
                let trimmed = cur.trim();
                if !trimmed.is_empty() {
                    segments.push(trimmed.to_string());
                }
                cur.clear();
            }
            '|' => {
                if chars.peek() == Some(&'|') {
                    chars.next();
                }
                let trimmed = cur.trim();
                if !trimmed.is_empty() {
                    segments.push(trimmed.to_string());
                }
                cur.clear();
            }
            _ => cur.push(c),
        }
    }
    if in_single || in_double {
        return Err(());
    }
    let trimmed = cur.trim();
    if !trimmed.is_empty() {
        segments.push(trimmed.to_string());
    }
    Ok(segments)
}

fn is_env_assignment(tok: &str) -> bool {
    let Some((key, _)) = tok.split_once('=') else {
        return false;
    };
    let mut chars = key.chars();
    let Some(first) = chars.next() else {
        return false;
    };
    (first.is_ascii_alphabetic() || first == '_')
        && chars.all(|c| c.is_ascii_alphanumeric() || c == '_')
}

fn cmd_base_name(tok: &str) -> String {
    let raw = tok
        .replace('\\', "/")
        .rsplit('/')
        .next()
        .unwrap_or("")
        .to_ascii_lowercase();
    raw.strip_suffix(".exe").unwrap_or(&raw).to_string()
}

fn skip_wrapper_flags(
    tokens: &[String],
    mut i: usize,
    value_opts: &[&str],
    stop_single_dash: bool,
) -> usize {
    while i < tokens.len() && tokens[i].starts_with('-') {
        let opt = tokens[i].as_str();
        i += 1;
        if opt == "--" || (stop_single_dash && opt == "-") {
            break;
        }
        if value_opts.contains(&opt) && i < tokens.len() {
            i += 1;
        }
    }
    i
}

fn strip_env_and_wrappers(tokens: &[String]) -> &[String] {
    let mut i = 0usize;
    while i < tokens.len() {
        if is_env_assignment(&tokens[i]) {
            i += 1;
            continue;
        }
        match cmd_base_name(&tokens[i]).as_str() {
            "env" => {
                i = skip_wrapper_flags(
                    tokens,
                    i + 1,
                    &["-u", "-C", "-S", "--unset", "--chdir", "--split-string"],
                    true,
                );
            }
            "nice" => {
                i = skip_wrapper_flags(tokens, i + 1, &["-n", "--adjustment"], false);
            }
            "timeout" => {
                i = skip_wrapper_flags(tokens, i + 1, &["-k", "-s", "--kill-after", "--signal"], false);
                if i < tokens.len() {
                    i += 1;
                }
            }
            "command" => {
                i += 1;
                while i < tokens.len() && matches!(tokens[i].as_str(), "-p" | "--") {
                    let end = tokens[i] == "--";
                    i += 1;
                    if end {
                        break;
                    }
                }
            }
            _ => break,
        }
    }
    &tokens[i..]
}

fn extract_python_code_arg(tokens: &[String]) -> Option<&str> {
    let mut i = 1usize;
    while i < tokens.len() {
        let tok = tokens[i].as_str();
        if tok == "--" || tok == "-m" {
            break;
        }
        if matches!(tok, "-W" | "-X") {
            i += 2;
            continue;
        }
        if tok == "-c" {
            return tokens.get(i + 1).map(String::as_str);
        }
        if let Some(rest) = tok.strip_prefix("-c") {
            if !rest.is_empty() {
                return Some(rest);
            }
        }
        if tok.starts_with('-') && !tok.starts_with("--") && tok.len() > 2 {
            let flags = &tok[1..];
            for (off, ch) in flags.char_indices() {
                if ch == 'c' {
                    let tail = &flags[off + 1..];
                    return if tail.is_empty() {
                        tokens.get(i + 1).map(String::as_str)
                    } else {
                        Some(tail)
                    };
                }
                if !matches!(
                    ch,
                    'B' | 'b' | 'd' | 'E' | 'i' | 'I' | 'O' | 'P' | 'q' | 's' | 'S' | 'u' | 'v'
                ) {
                    break;
                }
            }
        }
        if !tok.starts_with('-') {
            break;
        }
        i += 1;
    }
    None
}

fn extract_js_code_arg<'a>(base: &str, tokens: &'a [String]) -> Option<&'a str> {
    if base == "deno" && tokens.get(1).map(String::as_str) == Some("eval") {
        let mut j = 2usize;
        while j < tokens.len() {
            let tok = tokens[j].as_str();
            if tok == "--" {
                return tokens.get(j + 1).map(String::as_str);
            }
            if !tok.starts_with('-') {
                return Some(tok);
            }
            j += 1;
        }
        return None;
    }
    let mut i = 1usize;
    while i < tokens.len() {
        let tok = tokens[i].as_str();
        if tok == "--" {
            break;
        }
        if matches!(tok, "-e" | "--eval" | "-p" | "--print") {
            return tokens.get(i + 1).map(String::as_str);
        }
        for prefix in ["--eval=", "-e=", "--print=", "-p="] {
            if let Some(rest) = tok.strip_prefix(prefix) {
                return Some(rest);
            }
        }
        if tok.starts_with('-') && !tok.starts_with("--") && tok.len() > 2 {
            let flags = &tok[1..];
            if flags
                .chars()
                .all(|c| matches!(c, 'e' | 'p' | 'c' | 'i' | 'v'))
                && (flags.contains('e') || flags.contains('p'))
            {
                return tokens.get(i + 1).map(String::as_str);
            }
        }
        if !tok.starts_with('-') {
            break;
        }
        i += 1;
    }
    None
}

fn extract_shell_code_arg(base: &str, tokens: &[String]) -> Option<String> {
    for (i, tok) in tokens.iter().enumerate().skip(1) {
        let low = tok.to_ascii_lowercase();
        if base == "cmd" && low == "/c" && i + 1 < tokens.len() {
            return Some(tokens[i + 1..].join(" "));
        }
        if matches!(base, "pwsh" | "powershell")
            && matches!(low.as_str(), "-c" | "-command")
            && i + 1 < tokens.len()
        {
            return Some(tokens[i + 1].clone());
        }
        if matches!(base, "sh" | "bash" | "zsh" | "dash") && i + 1 < tokens.len() {
            let is_c_flag = tok == "-c"
                || (tok.starts_with('-')
                    && !tok.starts_with("--")
                    && tok.len() > 2
                    && tok[1..].chars().all(|c| c.is_ascii_alphabetic())
                    && tok.ends_with('c'));
            if is_c_flag {
                return Some(tokens[i + 1].clone());
            }
        }
    }
    None
}

fn is_trivial_segment(seg: &str, depth: usize) -> bool {
    if depth > 3 {
        return false;
    }
    let trimmed = seg.trim();
    if trimmed.is_empty() || rx().trivial_proof.is_match(trimmed) {
        return true;
    }
    let Ok(tokens) = shlex_split(trimmed) else {
        // Fail closed on malformed/unbalanced shell quoting.
        return true;
    };
    let core = strip_env_and_wrappers(&tokens);
    if core.is_empty() {
        return true;
    }
    let base = cmd_base_name(&core[0]);
    if matches!(
        base.as_str(),
        "true" | ":" | "echo" | "printf" | "rem" | "write-output"
    ) {
        return true;
    }
    if base == "exit" && core.get(1).is_none_or(|a| a == "0") {
        return true;
    }
    if matches!(base.as_str(), "python" | "python3" | "py") || rx().py_ver.is_match(&base) {
        if let Some(code) = extract_python_code_arg(core) {
            return is_trivial_python_code(code);
        }
    }
    if matches!(base.as_str(), "node" | "bun" | "deno") {
        if let Some(code) = extract_js_code_arg(&base, core) {
            return is_trivial_js_code(code);
        }
    }
    if matches!(
        base.as_str(),
        "sh" | "bash" | "zsh" | "dash" | "pwsh" | "powershell" | "cmd"
    ) {
        if let Some(inner) = extract_shell_code_arg(&base, core) {
            return is_trivial_or_hack_inner(&inner, depth + 1);
        }
    }
    false
}

fn is_trivial_or_hack_inner(cmd: &str, depth: usize) -> bool {
    let trimmed = cmd.trim();
    if trimmed.is_empty() || rx().reward_hack_proof.is_match(trimmed) {
        return true;
    }
    let Ok(segs) = split_shell_segments(trimmed) else {
        return true;
    };
    segs.is_empty() || segs.iter().all(|s| is_trivial_segment(s, depth))
}

pub fn validate_proof_cmd(proof_cmd: &str) -> Result<String, String> {
    let cmd = proof_cmd.trim();
    if cmd.is_empty() {
        return Err("cmd proof requires a non-empty verification command".to_string());
    }
    if let Some(m) = rx().reward_hack_proof.find(cmd) {
        return Err(format!(
            "reward-hacking proof command rejected ({:?}): {cmd:?}",
            m.as_str()
        ));
    }
    let Ok(segments) = split_shell_segments(cmd) else {
        return Err(format!("trivial no-op proof command rejected: {cmd:?}"));
    };
    if segments.is_empty() || segments.iter().all(|s| is_trivial_segment(s, 0)) {
        return Err(format!("trivial no-op proof command rejected: {cmd:?}"));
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
    if kind == "cmd" || kind == "test" {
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

fn parse_json_subchecks(sid: &str, value: Option<&Value>) -> Result<Vec<Subcheck>, String> {
    let Some(value) = value else { return Ok(Vec::new()) };
    let arr = value.as_array().ok_or_else(|| format!("spec {sid} subchecks must be an array"))?;
    let mut checks = Vec::new();
    let mut ids = HashSet::new();
    for raw in arr {
        let default_id = format!("c{}", checks.len() + 1);
        let (id, label) = match raw {
            Value::String(s) => (default_id, s.trim().to_string()),
            Value::Object(o) => (
                o.get("id").and_then(Value::as_str).map(str::trim).filter(|s| !s.is_empty()).unwrap_or(&default_id).to_string(),
                o.get("label").and_then(Value::as_str).unwrap_or("").trim().to_string(),
            ),
            _ => return Err(format!("spec {sid} has invalid subcheck entry")),
        };
        if !rx().safe_id.is_match(&id) || !ids.insert(id.clone()) || label.len() < 2 {
            return Err(format!("spec {sid} has invalid or duplicate subcheck {id:?}"));
        }
        let kind = raw.get("proof_kind").and_then(Value::as_str).unwrap_or("").trim();
        let command = raw.get("proof_cmd").and_then(Value::as_str).unwrap_or("").trim();
        let (proof_kind, proof_cmd) = validate_subcheck_proof(kind, command)?;
        checks.push(Subcheck { id, label, passed: false, proof_kind, proof_cmd });
    }
    Ok(checks)
}

fn validate_subcheck_proof(kind: &str, command: &str) -> Result<(String, String), String> {
    if kind.is_empty() && command.is_empty() {
        return Ok((String::new(), String::new()));
    }
    if !matches!(kind, "cmd" | "test") {
        return Err("subcheck proof requires cmd: or test:".into());
    }
    Ok((kind.to_string(), validate_proof_cmd(command)?))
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
    if kind == "cmd" || kind == "test" {
        cmd = validate_proof_cmd(&cmd)?;
    } else if cmd.is_empty() {
        return Err(format!(
            "spec {sid} {kind} proof requires a non-empty proof_cmd/target"
        ));
    }
    let subchecks = parse_json_subchecks(&sid, obj.get("subchecks"))?;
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
        .prepare("SELECT id, proof_kind, proof_cmd, subchecks_json FROM specs ORDER BY id")
        .map_err(|e| e.to_string())?;
    let rows: Vec<(String, String, String)> = stmt
        .query_map([], |r| {
            let cmd: String = r.get(2)?;
            let raw: String = r.get(3)?;
            let checks: Vec<Subcheck> = serde_json::from_str(&raw).map_err(|e| rusqlite::Error::FromSqlConversionFailure(3, rusqlite::types::Type::Text, Box::new(e)))?;
            Ok((r.get(0)?, r.get(1)?, locked_proof(&cmd, &checks)))
        })
        .map_err(|e| e.to_string())?
        .collect::<Result<Vec<_>, _>>()
        .map_err(|e| e.to_string())?;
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

fn fetch_recent_notes(conn: &Connection, limit: usize) -> Vec<Value> {
    let Ok(mut stmt) = conn.prepare(
        "SELECT id, spec_id, kind, body, created_at FROM notes ORDER BY id DESC LIMIT ?1",
    ) else {
        return Vec::new();
    };
    let Ok(rows) = stmt.query_map(params![limit as i64], |r| {
        Ok(json!({
            "id": r.get::<_, i64>(0)?,
            "spec_id": r.get::<_, String>(1)?,
            "kind": r.get::<_, String>(2)?,
            "body": r.get::<_, String>(3)?,
            "created_at": r.get::<_, f64>(4)?,
        }))
    }) else {
        return Vec::new();
    };
    let mut out: Vec<Value> = rows.flatten().collect();
    out.reverse();
    out
}

fn normalize_rel_target(root: &Path, raw: &str) -> String {
    if let Ok(resolved) = ensure_contained(root, raw) {
        let real_root = real_path(root);
        if let Ok(rel) = resolved.strip_prefix(&real_root) {
            return rel.to_string_lossy().replace('\\', "/");
        }
    }
    let mut s = raw.trim().replace('\\', "/");
    while let Some(rest) = s.strip_prefix("./") {
        s = rest.to_string();
    }
    s
}

pub fn evaluate_board(root: &Path, slug: &str, allow_blocked: bool) -> Result<Value, String> {
    let db = db_path(root, slug)?;
    if !db.is_file() {
        return Err(format!("spec board {slug:?} does not exist"));
    }
    let conn = connect(&db)?;
    let rows = fetch_all_specs(&conn)?;
    evaluate_rows(root, slug, allow_blocked, &conn, &rows)
}

#[derive(PartialEq)]
enum ProofStatus { Fresh, Stale, Tampered, Blocked, Open }

fn proof_status(root: &Path, slug: &str, row: &SpecRow, tree: &str) -> ProofStatus {
    if row.status != "verified" && row.score != 100 {
        if row.status != "blocked" {
            return ProofStatus::Open;
        }
        if row.block_evidence.trim().is_empty() || row.block_unblock.trim().is_empty() {
            return ProofStatus::Tampered;
        }
        return ProofStatus::Blocked;
    }
    if !receipt_matches_row(slug, row) {
        return ProofStatus::Tampered;
    }
    if matches!(row.proof_kind.as_str(), "artifact" | "critic") {
        let receipt: Value = serde_json::from_str(&row.proof_receipt).unwrap_or_default();
        let target = receipt["artifact"].as_str().unwrap_or_default();
        let digest = receipt["artifact_sha256"].as_str().unwrap_or_default();
        if !valid_artifact_target(root, row, target) || digest.is_empty() {
            return ProofStatus::Tampered;
        }
        if !ensure_contained(root, target).is_ok_and(|path| path.is_file() && file_digest(&path) == digest) {
            return ProofStatus::Stale;
        }
    }
    if row.verified_tree_sha == tree { ProofStatus::Fresh } else { ProofStatus::Stale }
}

fn spec_report(r: &SpecRow, slug: &str, status: ProofStatus) -> (i64, Value) {
    let subchecks: Value = serde_json::from_str(&r.subchecks_json).unwrap_or_else(|_| json!([]));
    let stale = status == ProofStatus::Stale;
    let tampered = status == ProofStatus::Tampered;
    let (effective_score, gap_to_100) = match status {
        ProofStatus::Tampered => (0, "TAMPERED: receipt/lock mismatch; re-verify cleanly"),
        ProofStatus::Stale => (80, "STALE: repo files changed after last verify; run reverify-all"),
        _ => (r.score, r.gap_to_100.as_str()),
    };
    let next_action = if stale {
        format!("Run dmb spec reverify-all --root . --slug {slug} --stale-only")
    } else {
        r.next_action.clone()
    };

    (effective_score, json!({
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
    }))
}

fn board_reasons(total: usize, lock_ok: bool, tampered_ids: &[String], stale_ids: &[String], open_ids: &[String]) -> Vec<String> {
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
    reasons
}

fn evaluate_rows(root: &Path, slug: &str, allow_blocked: bool, conn: &Connection, rows: &[SpecRow]) -> Result<Value, String> {
    let current_tree = compute_tree_fingerprint(root);
    let (session_id, title, size, spec_lock, max_rounds, paused, pause_reason, paused_at): (
        String,
        String,
        String,
        String,
        i64,
        i64,
        String,
        f64,
    ) = conn
        .query_row(
            "SELECT session_id, title, size, spec_lock_sha256, max_rounds, paused, pause_reason, paused_at
             FROM boards WHERE slug = ?1",
            params![slug],
            |r| {
                Ok((
                    r.get(0)?,
                    r.get(1)?,
                    r.get(2)?,
                    r.get(3)?,
                    r.get(4)?,
                    r.get(5)?,
                    r.get(6)?,
                    r.get(7)?,
                ))
            },
        )
        .map_err(|_| format!("corrupt spec board {slug:?}: missing boards row"))?;
    let notes = fetch_recent_notes(conn, 10);

    let lock_pairs: Vec<(String, String, String)> = rows
        .iter()
        .map(|r| {
            let checks: Vec<Subcheck> = serde_json::from_str(&r.subchecks_json)
                .map_err(|e| format!("invalid subchecks for {}: {e}", r.id))?;
            Ok((r.id.clone(), r.proof_kind.clone(), locked_proof(&r.proof_cmd, &checks)))
        })
        .collect::<Result<_, String>>()?;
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
        let status = proof_status(root, slug, r, &current_tree);
        match status {
            ProofStatus::Fresh => verified_fresh += 1,
            ProofStatus::Stale => stale_ids.push(r.id.clone()),
            ProofStatus::Tampered => tampered_ids.push(r.id.clone()),
            ProofStatus::Open => open_ids.push(r.id.clone()),
            ProofStatus::Blocked => {
                blocked_ids.push(r.id.clone());
                if !allow_blocked {
                    open_ids.push(r.id.clone());
                }
            }
        }

        let (score, report) = spec_report(r, slug, status);
        score_sum += score;
        specs_out.push(report);
    }

    let total = specs_out.len();
    let reasons = board_reasons(total, lock_ok, &tampered_ids, &stale_ids, &open_ids);
    let passed = total > 0
        && lock_ok
        && tampered_ids.is_empty()
        && stale_ids.is_empty()
        && open_ids.is_empty();
    let is_paused = paused != 0;
    let verdict = if passed {
        "SPEC_RUBRIC_100_PASSED"
    } else if is_paused {
        "SPEC_RUBRIC_PAUSED"
    } else {
        "SPEC_RUBRIC_INCOMPLETE"
    };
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
        "paused": is_paused,
        "pause_reason": pause_reason,
        "paused_at": paused_at,
        "notes": notes,
        "current_tree_sha": current_tree,
        "lock_ok": lock_ok,
        "passed": passed,
        "verdict": verdict,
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
    let paused = state.get("paused").and_then(Value::as_bool).unwrap_or(false);
    let pause_reason = state
        .get("pause_reason")
        .and_then(Value::as_str)
        .unwrap_or("");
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
    ];
    if paused {
        let why = if pause_reason.is_empty() {
            "paused by operator"
        } else {
            pause_reason
        };
        lines.push(format!(
            "- Paused: `{why}` (resume with `dmb spec resume --root . --slug {slug}`)"
        ));
    }
    lines.push(String::new());
    lines.push("| Spec | Score | Status | Left to 100 | Proof |".to_string());
    lines.push("|---|---:|---|---|---|".to_string());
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
        lines.push(format!("Run: dmb spec reverify-all --root . --slug {slug} --stale-only"));
    } else if let Some(first) = state
        .get("open_ids")
        .and_then(Value::as_array)
        .and_then(|a| a.first())
        .and_then(Value::as_str)
    {
        lines.push(format!(
            "Close gaps and prove 100 via: dmb spec verify --root . --slug {slug} --id {first}"
        ));
    }
    lines.join("\n")
}

fn drain_pipe_bounded<R: Read>(mut reader: R, cap: usize) -> Vec<u8> {
    let mut out = Vec::new();
    let mut chunk = [0u8; 8192];
    loop {
        match reader.read(&mut chunk) {
            Ok(0) => break,
            Ok(n) => {
                let slice = &chunk[..n];
                if out.len() + n <= cap {
                    out.extend_from_slice(slice);
                } else if n >= cap {
                    out.clear();
                    out.extend_from_slice(&slice[n - cap..]);
                } else {
                    let drop_n = out.len() + n - cap;
                    out.drain(..drop_n);
                    out.extend_from_slice(slice);
                }
            }
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(_) => break,
        }
    }
    out
}

struct ProofProcessResult {
    evidence: (i32, String),
    timed_out: bool,
}

fn run_shell_with_timeout(cmd_str: &str, cwd: &Path, timeout_secs: u64) -> ProofProcessResult {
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
    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        cmd.process_group(0);
    }

    let Ok(mut child) = cmd.spawn() else {
        return ProofProcessResult { evidence: (127, "failed to spawn proof command".into()), timed_out: false };
    };
    let job = JobGuard::new_kill_on_close().ok();
    if let Some(ref j) = job {
        let _ = j.assign_pid(child.id());
    }

    // Drain stdout & stderr concurrently on dedicated threads so large outputs never deadlock pipes.
    let out_pipe = child.stdout.take().map(|s| {
        let (tx, rx) = mpsc::channel();
        let handle = thread::spawn(move || {
            let _ = tx.send(drain_pipe_bounded(s, MAX_PIPE_CAPTURE_BYTES));
        });
        (rx, handle)
    });
    let err_pipe = child.stderr.take().map(|s| {
        let (tx, rx) = mpsc::channel();
        let handle = thread::spawn(move || {
            let _ = tx.send(drain_pipe_bounded(s, MAX_PIPE_CAPTURE_BYTES));
        });
        (rx, handle)
    });

    let deadline = Instant::now() + Duration::from_secs(timeout_secs.max(1));
    loop {
        match child.try_wait() {
            Ok(Some(status)) => {
                let out_bytes = out_pipe
                    .map(|(rx, h)| {
                        let bytes = rx.recv().unwrap_or_default();
                        let _ = h.join();
                        bytes
                    })
                    .unwrap_or_default();
                let err_bytes = err_pipe
                    .map(|(rx, h)| {
                        let bytes = rx.recv().unwrap_or_default();
                        let _ = h.join();
                        bytes
                    })
                    .unwrap_or_default();
                let stdout = String::from_utf8_lossy(&out_bytes);
                let stderr = String::from_utf8_lossy(&err_bytes);
                let combined = format!("{stdout}\n{stderr}").trim().to_string();
                return ProofProcessResult { evidence: (status.code().unwrap_or(1), combined), timed_out: false };
            }
            Ok(None) => {
                if Instant::now() >= deadline {
                    let pid = child.id();
                    if let Some(ref j) = job {
                        j.terminate(124);
                    }
                    dmb_core::process::kill_process_tree(pid);
                    let _ = child.kill();
                    let _ = child.wait();
                    let wait_cap = Duration::from_millis(200);
                    if let Some((rx, _handle)) = out_pipe {
                        let _ = rx.recv_timeout(wait_cap);
                    }
                    if let Some((rx, _handle)) = err_pipe {
                        let _ = rx.recv_timeout(wait_cap);
                    }
                    return ProofProcessResult { evidence: (124, format!("timed out after {timeout_secs}s")), timed_out: true };
                }
                thread::sleep(Duration::from_millis(25));
            }
            Err(e) => {
                let pid = child.id();
                if let Some(ref j) = job {
                    j.terminate(1);
                }
                dmb_core::process::kill_process_tree(pid);
                let _ = child.kill();
                let _ = child.wait();
                return ProofProcessResult { evidence: (1, e.to_string()), timed_out: false };
            }
        }
    }
}
fn valid_artifact_target(root: &Path, row: &SpecRow, target: &str) -> bool {
    !target.is_empty() && (row.proof_kind == "critic" || target == normalize_rel_target(root, &row.proof_cmd))
}

fn receipt_matches_row(slug: &str, row: &SpecRow) -> bool {
    row.score == 100 && row.status == "verified" && !row.proof_receipt.is_empty()
        && row.receipt_sha256 == receipt_digest(slug, &row.id, &row.proof_kind, &row.proof_cmd,
            &row.proof_receipt, &row.verified_tree_sha)
        && receipt_has_subcheck_evidence(&row.subchecks_json, &row.proof_receipt)
}

fn receipt_has_subcheck_evidence(raw: &str, receipt: &str) -> bool {
    let Ok(checks) = serde_json::from_str::<Vec<Subcheck>>(raw) else { return false };
    if checks.is_empty() {
        return true;
    }
    let Ok(receipt) = serde_json::from_str::<Value>(receipt) else { return false };
    let Some(evidence) = receipt.get("subchecks").and_then(Value::as_array) else { return false };
    checks.len() == evidence.len() && checks.iter().zip(evidence).all(|(check, item)| {
        check.passed && item.get("id").and_then(Value::as_str) == Some(check.id.as_str())
            && item.get("kind").and_then(Value::as_str) == Some(check.proof_kind.as_str())
            && item.get("cmd").and_then(Value::as_str) == Some(check.proof_cmd.as_str())
            && item.get("output_sha256").and_then(Value::as_str).is_some_and(|s| s.len() == 64)
    })
}

pub fn test_output_passed(output: &str) -> bool {
    static RUST: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"(?m)^test result: (ok|FAILED)\. (\d+) passed; (\d+) failed; (\d+) ignored;").unwrap());
    static NODE: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"(?m)^# (tests|pass|fail|skipped|cancelled|todo) (\d+)\s*$").unwrap());
    static PYTHON: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"(?m)^Ran (\d+) tests? in [^\r\n]+\r?$").unwrap());
    let mut found = false;
    let mut passed = 0u64;
    for c in RUST.captures_iter(output) {
        found = true;
        if &c[1] != "ok" || &c[3] != "0" || &c[4] != "0" {
            return false;
        }
        passed += c[2].parse::<u64>().unwrap_or(0);
    }
    if found {
        return passed > 0;
    }
    let mut counts = HashMap::new();
    for c in NODE.captures_iter(output) {
        if counts.insert(c[1].to_string(), c[2].parse::<u64>().unwrap_or(0)).is_some() {
            return false;
        }
    }
    if !counts.is_empty() {
        return counts.get("tests").copied().unwrap_or(0) > 0
            && counts.get("tests") == counts.get("pass")
            && ["fail", "skipped", "cancelled", "todo"].iter().all(|k| counts.get(*k) == Some(&0));
    }
    let runs: Vec<_> = PYTHON.captures_iter(output).collect();
    runs.len() == 1 && runs[0][1].parse::<u64>().unwrap_or(0) > 0
        && output.lines().any(|line| line.trim() == "OK")
        && !output.lines().any(|line| line.contains("skipped=") || line.contains("FAILED"))
}

fn run_evidence_cached<'a>(root: &Path, kind: &str, command: &str, timeout: u64, cache: Option<&'a EvidenceCache>) -> (i32, std::borrow::Cow<'a, str>) {
    if !matches!(kind, "cmd" | "test") || validate_proof_cmd(command).is_err() {
        return (1, "missing or invalid independent subcheck proof".into());
    }
    let (rc, output) = match cache {
        Some(cache) => match cache.get(command) {
            Some((rc, output)) => (*rc, std::borrow::Cow::Borrowed(output.as_str())),
            None => return (1, "proof absent from bounded execution plan".into()),
        },
        None => {
            let (rc, output) = run_shell_with_timeout(command, root, timeout).evidence;
            (rc, std::borrow::Cow::Owned(output))
        }
    };
    if rc == 0 && kind == "test" && !test_output_passed(&output) {
        return (1, format!("test proof has missing, skipped, failed, or zero executed tests\n{output}").into());
    }
    (rc, output)
}

struct ProofContext<'a> {
    tree_sha: &'a str,
    cache: Option<&'a EvidenceCache>,
    include_pending: bool,
}

fn verify_one(
    root: &Path,
    slug: &str,
    conn: &mut Connection,
    row: &SpecRow,
    timeout: u64,
    artifact: Option<&str>,
    critic_verdict: Option<&str>,
    critic_notes: Option<&str>,
) -> Result<(bool, Value), String> {
    let _fence = VerificationFence::acquire(root)?;
    let tree_sha = compute_tree_fingerprint(root);
    let proof = ProofContext { tree_sha: &tree_sha, cache: None, include_pending: false };
    verify_one_cached(root, slug, conn, row, timeout, artifact, critic_verdict, critic_notes, &proof)
}

fn verify_one_cached(
    root: &Path, slug: &str, conn: &mut Connection, row: &SpecRow, timeout: u64,
    artifact: Option<&str>, critic_verdict: Option<&str>, critic_notes: Option<&str>,
    proof: &ProofContext<'_>,
) -> Result<(bool, Value), String> {
    let mut subchecks: Vec<Subcheck> = serde_json::from_str(&row.subchecks_json)
        .map_err(|e| format!("invalid subchecks for {}: {e}", row.id))?;
    let result = execute_subchecks(root, row, &mut subchecks, timeout, proof.cache);
    if let Err(error) = result.as_ref() {
        return demote_proof(conn, slug, row, &subchecks, error);
    }
    let evidence = result?;
    if row.proof_kind == "cmd" || row.proof_kind == "test" {
        return verify_command(root, slug, conn, row, timeout, proof, subchecks, evidence);
    }
    verify_artifact(root, slug, conn, row, proof, subchecks, evidence, artifact, critic_verdict, critic_notes)
}

fn execute_subchecks(root: &Path, row: &SpecRow, checks: &mut [Subcheck], timeout: u64, cache: Option<&EvidenceCache>) -> Result<Vec<Value>, String> {
    for check in checks.iter_mut() {
        check.passed = false;
    }
    let mut commands = HashSet::new();
    commands.insert(row.proof_cmd.clone());
    let mut evidence = Vec::new();
    for check in checks {
        if !commands.insert(check.proof_cmd.clone()) {
            return Err(format!("duplicate proof for subcheck {}", check.id));
        }
        let (rc, output) = run_evidence_cached(root, &check.proof_kind, &check.proof_cmd, timeout, cache);
        if rc != 0 {
            return Err(format!("subcheck {} failed: {output}", check.id));
        }
        check.passed = true;
        evidence.push(json!({"id": check.id, "kind": check.proof_kind, "cmd": check.proof_cmd,
            "output_sha256": sha256_hex(output.as_bytes())}));
    }
    Ok(evidence)
}

fn verify_command(root: &Path, slug: &str, conn: &mut Connection, row: &SpecRow, timeout: u64,
    proof: &ProofContext<'_>, subchecks: Vec<Subcheck>, evidence: Vec<Value>) -> Result<(bool, Value), String> {
    let sid = &row.id;
    let kind = &row.proof_kind;
    let proof_cmd = &row.proof_cmd;
    let now = now_f64();
        validate_proof_cmd(proof_cmd)?;
        let (mut rc, mut combined) = run_evidence_cached(root, kind, proof_cmd, timeout, proof.cache);
        if rc == 0 && proof.cache.is_none() && compute_tree_fingerprint(root) != proof.tree_sha {
            rc = 1;
            combined = "tree changed during proof execution".into();
        }
        let out_sha = sha256_hex(combined.as_bytes());
        let tail = if combined.is_empty() {
            "(no output)".to_string()
        } else {
            let start = combined.char_indices().rev().nth(599).map(|(i, _)| i).unwrap_or(0);
            combined[start..].to_owned()
        };
        if rc == 0 {
            let receipt = serde_json::to_string(&json!({
                "kind": kind,
                "cmd": proof_cmd,
                "subchecks": evidence,
                "exit_code": 0,
                "output_sha256": out_sha,
                "output_tail": tail,
                "verified_at": now,
            }))
            .expect("checked invariant");
            let rcpt_sha = receipt_digest(slug, sid, kind, proof_cmd, &receipt, proof.tree_sha);
            let sc_json = serde_json::to_string(&subchecks).unwrap_or_else(|_| "[]".to_string());
            let tx = conn
                .transaction_with_behavior(TransactionBehavior::Immediate)
                .map_err(|e| e.to_string())?;
            tx.execute(
                "UPDATE specs SET score = 100, status = 'verified', gap_to_100 = '', next_action = '',
                 proof_receipt = ?1, receipt_sha256 = ?2, verified_tree_sha = ?3, rounds = rounds + 1,
                 subchecks_json = ?4, updated_at = ?5 WHERE id = ?6",
                params![receipt, rcpt_sha, proof.tree_sha, sc_json, now, sid],
            )
            .map_err(|e| e.to_string())?;
            tx.execute(
                "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?1, 'verify-pass', 100, ?2, ?3)",
                params![sid, &out_sha[..16.min(out_sha.len())], now],
            )
            .map_err(|e| e.to_string())?;
            tx.execute(
                "UPDATE boards SET updated_at = ?1 WHERE slug = ?2",
                params![now, slug],
            )
            .map_err(|e| e.to_string())?;
            tx.commit().map_err(|e| e.to_string())?;
            return Ok((
                true,
                json!({"id": sid, "passed": true, "score": 100, "exit_code": 0, "output_tail": tail}),
            ));
        }

        let fail_gap = format!("proof command failed (exit {rc}): {tail}");
        demote_proof(conn, slug, row, &subchecks, &fail_gap)
}

fn verify_artifact(root: &Path, slug: &str, conn: &mut Connection, row: &SpecRow,
    proof: &ProofContext<'_>, subchecks: Vec<Subcheck>, evidence: Vec<Value>, artifact: Option<&str>,
    critic_verdict: Option<&str>, critic_notes: Option<&str>) -> Result<(bool, Value), String> {
    let sid = &row.id;
    let kind = &row.proof_kind;
    let proof_cmd = &row.proof_cmd;
    let now = now_f64();
    if proof.cache.is_none() && compute_tree_fingerprint(root) != proof.tree_sha {
        return Err("tree changed during proof execution".into());
    }
    if kind == "artifact" && artifact.is_some_and(|s| !s.trim().is_empty()) {
        return Err(format!(
            "refusing --artifact override for locked artifact spec {sid:?} (locked target: {proof_cmd:?})"
        ));
    }
    let target_rel = if kind == "artifact" {
        proof_cmd.as_str()
    } else {
        artifact
            .filter(|s| !s.trim().is_empty())
            .unwrap_or(proof_cmd.as_str())
    };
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
        "subchecks": evidence,
        "verified_at": now,
    }))
    .expect("checked invariant");
    let rcpt_sha = receipt_digest(slug, sid, kind, proof_cmd, &receipt, proof.tree_sha);
    let tx = conn
        .transaction_with_behavior(TransactionBehavior::Immediate)
        .map_err(|e| e.to_string())?;
    tx.execute(
        "UPDATE specs SET score = 100, status = 'verified', gap_to_100 = '', next_action = '',
         proof_receipt = ?1, receipt_sha256 = ?2, verified_tree_sha = ?3, rounds = rounds + 1, subchecks_json = ?6, updated_at = ?4 WHERE id = ?5",
        params![receipt, rcpt_sha, proof.tree_sha, now, sid, serde_json::to_string(&subchecks).map_err(|e| e.to_string())?],
    )
    .map_err(|e| e.to_string())?;
    tx.execute(
        "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?1, 'verify-pass', 100, ?2, ?3)",
        params![sid, &art_sha[..16.min(art_sha.len())], now],
    )
    .map_err(|e| e.to_string())?;
    tx.execute(
        "UPDATE boards SET updated_at = ?1 WHERE slug = ?2",
        params![now, slug],
    )
    .map_err(|e| e.to_string())?;
    tx.commit().map_err(|e| e.to_string())?;
    Ok((
        true,
        json!({"id": sid, "passed": true, "score": 100, "artifact_sha256": art_sha}),
    ))
}

fn demote_proof(conn: &mut Connection, slug: &str, row: &SpecRow, checks: &[Subcheck], reason: &str) -> Result<(bool, Value), String> {
    let now = now_f64();
    let score = if row.score < 100 { row.score.min(75) } else { 50 };
    let checks_json = serde_json::to_string(checks).map_err(|e| e.to_string())?;
    let detail: String = reason.chars().take(200).collect();
    let tx = conn.transaction_with_behavior(TransactionBehavior::Immediate).map_err(|e| e.to_string())?;
    tx.execute(
        "UPDATE specs SET score = ?1, status = 'open', gap_to_100 = ?2, next_action = ?3,
         proof_receipt = '', receipt_sha256 = '', verified_tree_sha = '', rounds = rounds + 1,
         subchecks_json = ?4, updated_at = ?5 WHERE id = ?6",
        params![score, detail, format!("Fix failing proof for {} and re-run verify", row.id), checks_json, now, row.id],
    ).map_err(|e| e.to_string())?;
    tx.execute("INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?1, 'verify-fail', ?2, ?3, ?4)",
        params![row.id, score, detail, now]).map_err(|e| e.to_string())?;
    tx.execute("UPDATE boards SET updated_at = ?1 WHERE slug = ?2", params![now, slug]).map_err(|e| e.to_string())?;
    tx.commit().map_err(|e| e.to_string())?;
    Ok((false, json!({"id": row.id, "passed": false, "score": score, "exit_code": 1, "output_tail": detail})))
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
                    "deepmodebot spec-rubric anti-tamper blocked direct edits to .scratch/spec-rubric/: use dmb spec init/update/verify/reverify-all instead.".to_string(),
                    String::new(),
                    None,
                );
            }
            if let Some(reason) = verification_write_fence(&root, &root.join(&req.target)) {
                return make_res(true, reason, "verifying".into(), None);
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
                        "deepmodebot spec-rubric gate: initialize Spec-to-100 specs BEFORE editing repository files. Run: dmb spec init --root . --slug {slug_hint}{sess_flag} --title \"<goal>\" --spec \"S1|<deliverable>|cmd:<verification command>\""
                    ),
                    String::new(),
                    None,
                );
            }
            // Fast path: when a board exists for `slug`, allow edits immediately without
            // spawning git or computing tree fingerprints on every Write/Edit.
            if let Some(ref s) = slug {
                if db_path(&root, s).map(|p| p.is_file()).unwrap_or(false) {
                    return HookCheckResult {
                        block: false,
                        reason: String::new(),
                        status: String::new(),
                        verified_fresh: None,
                        total: None,
                        slug: Some(s.clone()),
                    };
                }
            }
            make_res(false, String::new(), String::new(), None)
        }
        "pre-ship" => {
            let Some(ref s) = slug else {
                if req.require_board && req.dirty {
                    return make_res(
                        true,
                        "deepmodebot spec-rubric gate blocked commit/PR: repository has edits with no Spec-to-100 board. Initialize and verify all specs to 100 via `dmb spec`.".to_string(),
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
            if st.get("paused").and_then(Value::as_bool).unwrap_or(false) {
                let why = st
                    .get("pause_reason")
                    .and_then(Value::as_str)
                    .unwrap_or("paused");
                return make_res(
                    false,
                    String::new(),
                    format!("paused ({vf}/{tot} @100%): {why}"),
                    Some(&st),
                );
            }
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
                            "deepmodebot spec-rubric stop gate: repository files were edited without a Spec-to-100 board. Initialize specs and prove every item to 100 via: dmb spec init --root . --slug task{sess_flag} --title \"<goal>\" --spec \"S1|<spec>|cmd:<proof>\""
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
            if st.get("paused").and_then(Value::as_bool).unwrap_or(false) {
                let why = st
                    .get("pause_reason")
                    .and_then(Value::as_str)
                    .unwrap_or("paused");
                return make_res(
                    false,
                    String::new(),
                    format!("paused ({vf}/{tot} @100%): {why}"),
                    Some(&st),
                );
            }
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

fn is_slug_paused(root: &Path, slug: &str) -> bool {
    let Ok(db) = db_path(root, slug) else {
        return false;
    };
    if !db.is_file() {
        return false;
    }
    let Ok(conn) = connect(&db) else {
        return false;
    };
    conn.query_row(
        "SELECT paused FROM boards WHERE slug = ?1",
        params![slug],
        |r| r.get::<_, i64>(0),
    )
    .map(|p| p != 0)
    .unwrap_or(false)
}

fn existing_board_allows_reset(root: &Path, slug: &str) -> bool {
    let Ok(db) = db_path(root, slug) else {
        return true;
    };
    if !db.is_file() {
        return true;
    }
    if is_slug_paused(root, slug) {
        return true;
    }
    evaluate_board(root, slug, true)
        .ok()
        .and_then(|st| st.get("passed").and_then(Value::as_bool))
        .unwrap_or(false)
}

fn existing_board_allows_rebind(root: &Path, slug: &str) -> bool {
    if existing_board_allows_reset(root, slug) {
        return true;
    }
    evaluate_board(root, slug, true).ok().is_some_and(|st| {
        st["lock_ok"] == true
            && st["total"].as_i64().unwrap_or(0) > 0
            && ["open_ids", "blocked_ids", "tampered_ids"]
                .iter()
                .all(|k| st[*k] == json!([]))
    })
}

/// Resolve an explicit `--session`, active harness session env var, or a sole bound session pointer.
pub fn detect_implicit_session(root: &Path, explicit: Option<&str>) -> Option<String> {
    if let Some(raw) = explicit {
        let clean = safe_session(raw);
        return (!clean.is_empty()).then_some(clean);
    }
    for var in [
        "OMP_SESSION_ID",
        "CLAUDE_SESSION_ID",
        "CODEX_THREAD_ID",
        "CODEX_SESSION_ID",
        "ANTIGRAVITY_CONVERSATION_ID",
    ] {
        if let Ok(val) = std::env::var(var) {
            let clean = safe_session(&val);
            if !clean.is_empty() {
                return Some(clean);
            }
        }
    }
    let entries = fs::read_dir(root.join(".scratch/spec-rubric/sessions")).ok()?;
    let mut json_files: Vec<PathBuf> = entries
        .filter_map(|e| e.ok().map(|d| d.path()))
        .filter(|p| p.extension().and_then(|s| s.to_str()) == Some("json"))
        .collect();
    if json_files.len() != 1 {
        return None;
    }
    let path = json_files.pop()?;
    let txt = fs::read_to_string(path).ok()?;
    let data: Value = serde_json::from_str(&txt).ok()?;
    let clean = safe_session(data.get("session_id").and_then(Value::as_str).unwrap_or(""));
    (!clean.is_empty()).then_some(clean)
}

/// Returns `true` when the board bound to `session_id` (or latest when empty) is paused.
pub fn is_board_paused(root: &Path, session_id: &str) -> bool {
    let Ok(root) = check_root(root) else {
        return false;
    };
    let sid = safe_session(session_id);
    let slug = if sid.is_empty() {
        resolve_slug(&root, None, None)
    } else {
        resolve_slug(&root, None, Some(&sid))
    };
    match slug {
        Some(s) => is_slug_paused(&root, &s),
        None => false,
    }
}

/// Pause an active Spec-to-100 board so Stop / PreShip gates permit clean pausing & WIP commits.
pub fn pause_board(
    root: &Path,
    slug: Option<&str>,
    session_id: Option<&str>,
    reason: &str,
) -> Result<Value, String> {
    let root = check_root(root)?;
    let slug = resolve_slug(&root, slug, session_id)
        .or_else(|| resolve_slug(&root, None, None))
        .ok_or("spec board not found; pass --slug or run `dmb spec init` first")?;
    let reason_clean = if reason.trim().is_empty() {
        "paused by operator".to_string()
    } else {
        reason.trim().chars().take(240).collect()
    };
    let now = now_f64();
    let conn = connect(&db_path(&root, &slug)?)?;
    conn.execute_batch("BEGIN IMMEDIATE")
        .map_err(|e| e.to_string())?;
    let res = (|| -> Result<(), String> {
        conn.execute(
            "UPDATE boards SET paused = 1, pause_reason = ?1, paused_at = ?2, updated_at = ?2 WHERE slug = ?3",
            params![reason_clean, now, slug],
        )
        .map_err(|e| e.to_string())?;
        conn.execute(
            "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES ('', 'pause', 0, ?1, ?2)",
            params![reason_clean, now],
        )
        .map_err(|e| e.to_string())?;
        Ok(())
    })();
    match res {
        Ok(()) => conn.execute_batch("COMMIT").map_err(|e| e.to_string())?,
        Err(e) => {
            let _ = conn.execute_batch("ROLLBACK");
            return Err(e);
        }
    }
    drop(conn);
    sync_markdown(&root, &slug)
}

/// Format a concise <=10-line resume banner showing progress, next gap, and active notes.
pub fn format_resume_banner(state: &Value) -> String {
    let slug = state.get("slug").and_then(Value::as_str).unwrap_or("");
    let title = state.get("title").and_then(Value::as_str).unwrap_or("");
    let vf = state.get("verified_fresh").and_then(Value::as_u64).unwrap_or(0);
    let total = state.get("total").and_then(Value::as_u64).unwrap_or(0);
    let avg = state.get("avg_score").and_then(Value::as_f64).unwrap_or(0.0);
    let size = state.get("size").and_then(Value::as_str).unwrap_or("M");
    let mut lines = vec![
        format!("Resumed Spec-to-100 board `{slug}`: {title}"),
        format!("Progress: verified {vf}/{total} @100% (avg {avg}/100, size={size})"),
    ];
    if let Some(specs) = state.get("specs").and_then(Value::as_array) {
        if let Some(next_spec) = specs.iter().find(|s| {
            s.get("effective_score").and_then(Value::as_i64).unwrap_or(0) < 100
                && s.get("status").and_then(Value::as_str).unwrap_or("") != "blocked"
        }) {
            let sid = next_spec.get("id").and_then(Value::as_str).unwrap_or("");
            let eff = next_spec
                .get("effective_score")
                .and_then(Value::as_i64)
                .unwrap_or(0);
            let gap = next_spec
                .get("gap_to_100")
                .and_then(Value::as_str)
                .unwrap_or("");
            let nxt = next_spec
                .get("next_action")
                .and_then(Value::as_str)
                .unwrap_or("");
            lines.push(format!("Next gap: {sid} ({eff}/100) — {gap}"));
            lines.push(format!("Next action: {nxt}"));
        } else {
            lines.push("Next gap: none (all specs verified at 100%)".to_string());
        }
    }
    if let Some(notes) = state.get("notes").and_then(Value::as_array) {
        if !notes.is_empty() {
            lines.push("Active notes:".to_string());
            let start = notes.len().saturating_sub(5);
            for n in &notes[start..] {
                if lines.len() >= 10 {
                    break;
                }
                let kind = n.get("kind").and_then(Value::as_str).unwrap_or("note");
                let spec_id = n.get("spec_id").and_then(Value::as_str).unwrap_or("");
                let body: String = n
                    .get("body")
                    .and_then(Value::as_str)
                    .unwrap_or("")
                    .chars()
                    .take(120)
                    .collect();
                if spec_id.is_empty() {
                    lines.push(format!("  - [{kind}] {body}"));
                } else {
                    lines.push(format!("  - [{kind} {spec_id}] {body}"));
                }
            }
        }
    }
    lines.truncate(10);
    lines.join("\n")
}

/// Clear paused state on a board and return `(state, resume_banner)`.
pub fn resume_board(
    root: &Path,
    slug: Option<&str>,
    session_id: Option<&str>,
) -> Result<(Value, String), String> {
    let root = check_root(root)?;
    let slug = resolve_slug(&root, slug, session_id)
        .or_else(|| resolve_slug(&root, None, None))
        .ok_or("spec board not found; pass --slug or run `dmb spec init` first")?;
    let now = now_f64();
    let conn = connect(&db_path(&root, &slug)?)?;
    conn.execute_batch("BEGIN IMMEDIATE")
        .map_err(|e| e.to_string())?;
    let res = (|| -> Result<(), String> {
        conn.execute(
            "UPDATE boards SET paused = 0, pause_reason = '', paused_at = 0, updated_at = ?1 WHERE slug = ?2",
            params![now, slug],
        )
        .map_err(|e| e.to_string())?;
        conn.execute(
            "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES ('', 'resume', 0, '', ?1)",
            params![now],
        )
        .map_err(|e| e.to_string())?;
        Ok(())
    })();
    match res {
        Ok(()) => conn.execute_batch("COMMIT").map_err(|e| e.to_string())?,
        Err(e) => {
            let _ = conn.execute_batch("ROLLBACK");
            return Err(e);
        }
    }
    drop(conn);
    let state = sync_markdown(&root, &slug)?;
    let banner = format_resume_banner(&state);
    Ok((state, banner))
}

fn resume_board_candidates(root: &Path, wait_for_db: bool) -> Option<Vec<(f64, u128, String)>> {
    let scratch = root.join(".scratch");
    if fs::symlink_metadata(&scratch)
        .map(|m| m.file_type().is_symlink())
        .unwrap_or(false)
    {
        return None;
    }
    let rdir = scratch.join("spec-rubric");
    let rdir_meta = fs::symlink_metadata(&rdir).ok()?;
    if rdir_meta.file_type().is_symlink() || !rdir_meta.is_dir() {
        return None;
    }
    let entries = fs::read_dir(&rdir).ok()?;
    let mut candidates: Vec<(f64, u128, String)> = Vec::new();
    for entry in entries.flatten() {
        let path = entry.path();
        let Ok(meta) = fs::symlink_metadata(&path) else {
            continue;
        };
        if meta.file_type().is_symlink() || !meta.is_file() {
            continue;
        }
        if path.extension().and_then(|e| e.to_str()) != Some("db") {
            continue;
        }
        let Some(stem) = path.file_stem().and_then(|s| s.to_str()) else {
            continue;
        };
        let Ok(slug) = safe_slug(stem) else {
            continue;
        };
        if slug != stem {
            continue;
        }
        let mtime_ns = meta
            .modified()
            .ok()
            .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
            .map(|d| d.as_nanos())
            .unwrap_or(0);
        let db_updated = dmb_core::db::open_sqlite_readonly(&path)
            .ok()
            .and_then(|conn| {
                if !wait_for_db {
                    conn.busy_timeout(Duration::ZERO).ok()?;
                }
                conn.query_row(
                    "SELECT updated_at FROM boards WHERE slug = ?1",
                    params![&slug],
                    |r| r.get::<_, f64>(0),
                )
                .ok()
            })
            .filter(|v| v.is_finite())
            .unwrap_or((mtime_ns as f64) / 1e9);
        candidates.push((db_updated, mtime_ns, slug));
    }
    candidates.sort_by(|a, b| {
        b.0.total_cmp(&a.0)
            .then_with(|| b.1.cmp(&a.1))
            .then_with(|| a.2.cmp(&b.2))
    });
    Some(candidates)
}

/// Read an advisory preview of a previously unfinished or paused board without checking proofs.
pub fn saved_resume_hint(root: &Path) -> Option<(String, String)> {
    let root = check_root(root).ok()?;
    for (_, _, slug) in resume_board_candidates(&root, false)? {
        let Ok(path) = db_path(&root, &slug) else {
            continue;
        };
        let Ok(conn) = dmb_core::db::open_sqlite_readonly(&path) else {
            continue;
        };
        let Ok(()) = conn.busy_timeout(Duration::ZERO) else {
            continue;
        };
        let title: Result<String, _> = conn.query_row(
            "SELECT title FROM boards WHERE slug = ?1 AND (paused != 0 OR
             NOT EXISTS (SELECT 1 FROM specs) OR EXISTS
             (SELECT 1 FROM specs WHERE score != 100 OR status != 'verified'))",
            [&slug],
            |row| row.get(0),
        );
        if let Ok(title) = title {
            return Some((slug, title));
        }
    }
    None
}

/// Find the most recently updated board that has not passed full proof verification.
pub fn find_unfinished_board(root: &Path) -> Option<(String, Value, String)> {
    let root = check_root(root).ok()?;
    for (_, _, slug) in resume_board_candidates(&root, true)? {
        let Ok(state) = evaluate_board(&root, &slug, false) else {
            continue;
        };
        if !state.get("passed").and_then(Value::as_bool).unwrap_or(false) {
            let banner = format_resume_banner(&state);
            return Some((slug, state, banner));
        }
    }
    None
}

/// Rebind a new harness session ID to an existing board after restarts, compactions, or handoffs.
pub fn attach_session(
    root: &Path,
    session_id: &str,
    slug: Option<&str>,
) -> Result<Value, String> {
    let root = check_root(root)?;
    let clean_sid = safe_session(session_id);
    if clean_sid.is_empty() {
        return Err("--session is required and must contain alphanumeric characters".to_string());
    }
    let target_slug = resolve_slug(&root, slug, None)
        .ok_or("spec board not found to attach; pass --slug or run `dmb spec init` first")?;
    let now = now_f64();
    let conn = connect(&db_path(&root, &target_slug)?)?;
    conn.execute_batch("BEGIN IMMEDIATE")
        .map_err(|e| e.to_string())?;
    let res = (|| -> Result<(), String> {
        conn.execute(
            "UPDATE boards SET session_id = ?1, updated_at = ?2 WHERE slug = ?3",
            params![clean_sid, now, target_slug],
        )
        .map_err(|e| e.to_string())?;
        conn.execute(
            "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES ('', 'attach', 0, ?1, ?2)",
            params![clean_sid, now],
        )
        .map_err(|e| e.to_string())?;
        Ok(())
    })();
    match res {
        Ok(()) => conn.execute_batch("COMMIT").map_err(|e| e.to_string())?,
        Err(e) => {
            let _ = conn.execute_batch("ROLLBACK");
            return Err(e);
        }
    }
    drop(conn);
    record_pointers(&root, &target_slug, &clean_sid)?;
    sync_markdown(&root, &target_slug)
}

/// Record a durable hypothesis, decision, or note on the active board for deepwork continuity.
pub fn add_note(
    root: &Path,
    slug: Option<&str>,
    session_id: Option<&str>,
    spec_id: Option<&str>,
    kind: &str,
    body: &str,
) -> Result<Value, String> {
    let root = check_root(root)?;
    let target_slug = resolve_slug(&root, slug, session_id)
        .or_else(|| resolve_slug(&root, None, None))
        .ok_or("spec board not found; pass --slug or run `dmb spec init` first")?;
    let text = body.trim();
    if text.len() < 3 {
        return Err("note text must be at least 3 characters".to_string());
    }
    let clean_kind = match kind.trim().to_ascii_lowercase().as_str() {
        "" | "note" => "note",
        "hypothesis" => "hypothesis",
        "decision" => "decision",
        "blocker" => "blocker",
        "checkpoint" => "checkpoint",
        other => {
            return Err(format!(
                "invalid note kind {other:?}; expected note|hypothesis|decision|blocker|checkpoint"
            ));
        }
    };
    let sid = spec_id.unwrap_or("").trim();
    let now = now_f64();
    let conn = connect(&db_path(&root, &target_slug)?)?;
    if !sid.is_empty() && fetch_spec_row(&conn, sid)?.is_none() {
        return Err(format!("unknown spec id {sid:?} in board {target_slug:?}"));
    }
    conn.execute_batch("BEGIN IMMEDIATE")
        .map_err(|e| e.to_string())?;
    let res = (|| -> Result<i64, String> {
        conn.execute(
            "INSERT INTO notes (spec_id, kind, body, created_at) VALUES (?1, ?2, ?3, ?4)",
            params![sid, clean_kind, text, now],
        )
        .map_err(|e| e.to_string())?;
        let detail: String = text.chars().take(200).collect();
        conn.execute(
            "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?1, 'note', 0, ?2, ?3)",
            params![sid, detail, now],
        )
        .map_err(|e| e.to_string())?;
        conn.execute(
            "UPDATE boards SET updated_at = ?1 WHERE slug = ?2",
            params![now, target_slug],
        )
        .map_err(|e| e.to_string())?;
        let count: i64 = conn
            .query_row("SELECT COUNT(*) FROM notes", [], |r| r.get(0))
            .map_err(|e| e.to_string())?;
        Ok(count)
    })();
    let notes_count = match res {
        Ok(c) => {
            conn.execute_batch("COMMIT").map_err(|e| e.to_string())?;
            c
        }
        Err(e) => {
            let _ = conn.execute_batch("ROLLBACK");
            return Err(e);
        }
    };
    drop(conn);
    Ok(json!({
        "slug": target_slug,
        "spec_id": sid,
        "kind": clean_kind,
        "body": text,
        "created_at": now,
        "notes_count": notes_count,
    }))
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

fn attach_cli_subchecks(specs: &mut [SpecInput], args: &[String]) -> Result<(), String> {
    let mut seen = HashSet::new();
    for spec in specs.iter() {
        if !seen.insert(spec.id.clone()) {
            return Err(format!("duplicate spec id: {}", spec.id));
        }
    }
    for raw in flag_multi(args, "--subcheck") {
        let parts: Vec<&str> = raw.splitn(4, '|').map(str::trim).collect();
        if parts.len() < 3 || !rx().safe_id.is_match(parts[1]) || parts[2].len() < 2 {
            return Err(format!("invalid --subcheck {raw:?}"));
        }
        let spec = specs.iter_mut().find(|s| s.id == parts[0])
            .ok_or_else(|| format!("subcheck references unknown spec {}", parts[0]))?;
        if spec.subchecks.iter().any(|c| c.id == parts[1]) {
            return Err(format!("duplicate subcheck {} for {}", parts[1], spec.id));
        }
        let (kind, command) = if parts.len() == 4 {
            parts[3].split_once(':').ok_or("subcheck proof requires cmd: or test:")?
        } else { ("", "") };
        let (proof_kind, proof_cmd) = validate_subcheck_proof(kind, command)?;
        spec.subchecks.push(Subcheck {
            id: parts[1].into(), label: parts[2].into(), passed: false, proof_kind, proof_cmd,
        });
    }
    Ok(())
}

fn reverify_cached(root: &Path, slug: &str, conn: &mut Connection, row: &SpecRow, timeout: u64, proof: &ProofContext<'_>) -> Result<(bool, Value), String> {
    if proof.include_pending && execution::unverified_open(row) {
        return verify_one_cached(root, slug, conn, row, timeout, None, None, None, proof);
    }
    if !execution::executable_retry(row) && !receipt_matches_row(slug, row) {
        let mut checks: Vec<Subcheck> = serde_json::from_str(&row.subchecks_json).map_err(|e| e.to_string())?;
        for check in &mut checks { check.passed = false; }
        return demote_proof(conn, slug, row, &checks, "receipt tampered; fresh verification required");
    }
    if matches!(row.proof_kind.as_str(), "cmd" | "test") {
        return verify_one_cached(root, slug, conn, row, timeout, None, None, None, proof);
    }
    let previous: Value = serde_json::from_str(&row.proof_receipt).map_err(|e| e.to_string())?;
    let artifact = previous.get("artifact").and_then(Value::as_str).unwrap_or(&row.proof_cmd);
    let resolved = ensure_contained(root, artifact)?;
    if !resolved.is_file() || previous.get("artifact_sha256").and_then(Value::as_str) != Some(file_digest(&resolved).as_str()) {
        let mut checks: Vec<Subcheck> = serde_json::from_str(&row.subchecks_json).map_err(|e| e.to_string())?;
        for check in &mut checks { check.passed = false; }
        return demote_proof(conn, slug, row, &checks, "artifact changed; fresh critic approval required");
    }
    verify_one_cached(root, slug, conn, row, timeout,
        (row.proof_kind == "critic").then_some(artifact),
        previous.get("critic_verdict").and_then(Value::as_str),
        previous.get("critic_notes").and_then(Value::as_str), proof)
}

fn reverify_results(
    root: &Path, slug: &str, conn: &mut Connection, rows: &[SpecRow], timeout: u64,
    proof: &ProofContext<'_>,
) -> Result<(bool, Vec<Value>), String> {
    let mut results = Vec::with_capacity(rows.len());
    let mut all_ok = true;
    for row in rows {
        let (ok, detail) = reverify_cached(root, slug, conn, row, timeout, proof)?;
        all_ok &= ok;
        results.push(detail);
    }
    if compute_tree_fingerprint(root) != proof.tree_sha {
        return Err("tree changed during reverify-all; cached evidence discarded".into());
    }
    Ok((all_ok, results))
}

/// A full workspace test suite takes minutes; a shorter default failed real proofs as timeouts.
pub(crate) const DEFAULT_PROOF_TIMEOUT_SECS: u64 = 1800;

const SPEC_USAGE: &str = "Usage: dmb spec <subcommand> --root <repo> [--slug <board> | --session <id>] [options]

Subcommands:
  init          --slug <s> --title <t> [--size S|M|L|XL] [--max-rounds <n>] [--session <id>]
                [--spec <json> ... | --specs-json <file> | --stdin] [--confirm-reset]
  add-spec      --spec <json>
  update        --id <S1> [--score <0-100>] [--gap <text>] [--next <text>] [--artifact <path>]
  verify        --id <S1> [--timeout <seconds, default 1800>] [--artifact <path>]
                [--critic-verdict <v>] [--critic-notes <text>]
  reverify-all  [--stale-only] [--timeout <seconds, default 1800>] [--jobs <1..32>] [--execution-plan <file>]
                (dmb spec reverify-all --help for details)
  block         --id <S1> --evidence <text> [--unblock]
  status        [--allow-blocked] [--json]
  verdict       [--allow-blocked] [--json]
  pause         --reason <text>
  resume
  attach        --session <id> --slug <s>
  note          --text <text> [--kind <k>] [--id <S1>]
  hook-check    --event <e> [--target <path>] [--command <cmd>] [--dirty] [--require-board] [--strict-session]

Freshness: a proof stays fresh while file contents are unchanged. Commits, `git add` and branch
switches that keep the same contents do not stale a board; any content change does.";

/// `reverify-all --help` prints its own, longer usage.
fn wants_spec_usage(cmd: &str, rest: &[String]) -> bool {
    matches!(cmd, "--help" | "-h" | "help")
        || (cmd != "reverify-all" && rest.iter().any(|x| x == "--help" || x == "-h"))
}

fn run_cli_inner(args: &[String]) -> Result<i32, String> {
    let Some(cmd) = args.first().map(String::as_str) else {
        return Err(SPEC_USAGE.to_string());
    };
    let rest = &args[1..];
    if wants_spec_usage(cmd, rest) {
        println!("{SPEC_USAGE}");
        return Ok(0);
    }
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

            attach_cli_subchecks(&mut raw_specs, rest)?;
            let db = db_path(&root, &slug)?;
            let confirm_reset = has_flag(rest, "--confirm-reset");
            if !session_id.is_empty() {
                if let Some(prev_slug) = resolve_slug(&root, None, Some(&session_id)) {
                    if prev_slug != slug
                        && !existing_board_allows_rebind(&root, &prev_slug)
                        && !confirm_reset
                    {
                        return Err(format!(
                            "refusing to rebind session {session_id:?} away from incomplete board {prev_slug:?} with unverified open specs; finish/pause {prev_slug:?} or pass --confirm-reset"
                        ));
                    }
                }
            }
            if db.exists() && !has_flag(rest, "--force") {
                return Err(format!(
                    "spec board {slug:?} already exists; use add-spec/update/verify or pass --force"
                ));
            }
            if db.exists() && has_flag(rest, "--force") {
                if !existing_board_allows_reset(&root, &slug) && !confirm_reset {
                    return Err(format!(
                        "refusing `init --force` on incomplete board {slug:?} with unverified open specs; verify/pause first or pass --confirm-reset"
                    ));
                }
                remove_db_files(&db);
            }

            let now = now_f64();
            let baseline = compute_tree_fingerprint(&root);
            let lock_pairs: Vec<(String, String, String)> = raw_specs
                .iter()
                .map(|s| (s.id.clone(), s.proof_kind.clone(), locked_proof(&s.proof_cmd, &s.subchecks)))
                .collect();
            let lock_hash = lock_digest(&lock_pairs);
            let conn = connect(&db)?;
            conn.execute_batch("BEGIN IMMEDIATE")
                .map_err(|e| e.to_string())?;
            let init_res = (|| -> Result<(), String> {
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
                Ok(())
            })();
            match init_res {
                Ok(()) => conn.execute_batch("COMMIT").map_err(|e| e.to_string())?,
                Err(e) => {
                    let _ = conn.execute_batch("ROLLBACK");
                    return Err(e);
                }
            }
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
            conn.execute_batch("BEGIN IMMEDIATE")
                .map_err(|e| e.to_string())?;
            let add_res = (|| -> Result<(), String> {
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
                Ok(())
            })();
            match add_res {
                Ok(()) => conn.execute_batch("COMMIT").map_err(|e| e.to_string())?,
                Err(e) => {
                    let _ = conn.execute_batch("ROLLBACK");
                    return Err(e);
                }
            }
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
            let mut conn = connect(&db_path(&root, &slug)?)?;
            let row = fetch_spec_row(&conn, &sid)?
                .ok_or_else(|| format!("unknown spec id {sid:?} in board {slug:?}"))?;
            if row.proof_kind == "artifact" && flag_val(rest, "--artifact").is_some() {
                return Err(format!(
                    "refusing --artifact override for locked artifact spec {sid:?} via update"
                ));
            }
            let mut subchecks: Vec<Subcheck> =
                serde_json::from_str(&row.subchecks_json).map_err(|e| format!("invalid subchecks: {e}"))?;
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
                        "ERROR: score {sc} > 80 is forbidden via `update`. Maximum unverified WIP score is 80; run `dmb spec verify --root . --slug {slug} --id {sid}` to prove 100 with external evidence."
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
            let tx = conn
                .transaction_with_behavior(TransactionBehavior::Immediate)
                .map_err(|e| e.to_string())?;
            tx.execute(
                "UPDATE specs SET score = ?1, status = 'open', gap_to_100 = ?2, next_action = ?3,
                 subchecks_json = ?4, proof_receipt = '', receipt_sha256 = '', verified_tree_sha = '',
                 updated_at = ?5 WHERE id = ?6",
                params![score, gap, nxt, sc_json, now, sid],
            )
            .map_err(|e| e.to_string())?;
            let gap_short: String = gap.chars().take(200).collect();
            tx.execute(
                "INSERT INTO events (spec_id, action, score, detail, created_at) VALUES (?1, 'update', ?2, ?3, ?4)",
                params![sid, score, gap_short, now],
            )
            .map_err(|e| e.to_string())?;
            tx.execute(
                "UPDATE boards SET updated_at = ?1 WHERE slug = ?2",
                params![now, slug],
            )
            .map_err(|e| e.to_string())?;
            tx.commit().map_err(|e| e.to_string())?;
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
                .unwrap_or(DEFAULT_PROOF_TIMEOUT_SECS);
            let artifact = flag_val(rest, "--artifact");
            let critic_verdict = flag_val(rest, "--critic-verdict");
            let critic_notes = flag_val(rest, "--critic-notes");

            let mut conn = connect(&db_path(&root, &slug)?)?;
            let row = fetch_spec_row(&conn, &sid)?
                .ok_or_else(|| format!("unknown spec id {sid:?} in board {slug:?}"))?;
            let (ok, detail) = verify_one(
                &root,
                &slug,
                &mut conn,
                &row,
                timeout,
                artifact.as_deref(),
                critic_verdict.as_deref(),
                critic_notes.as_deref(),
            )?;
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
            if rest == ["--help"] || rest == ["-h"] {
                println!("Usage: dmb spec reverify-all --root <repo> [--stale-only] [--slug <board> | --session <id>] [--timeout <seconds>] [--jobs <1..32>] [--execution-plan <json-file>] [--json]\n\
Use --stale-only to wait for a live verifier, skip fresh receipts and retry failed command proofs. Omit it to force a full pass on previously verified proofs. An explicit execution plan requires a full pass.\n\
Default: one worker, exclusive effects. Exact command text is reused only within this stable-tree run; spec/subcheck/test/critic decisions and receipts remain independent.\n\
Execution plan: JSON array of {{\"command\":\"<locked proof>\",\"effect\":\"read-only\",\"resources\":[\"<exclusive resource>\"],\"depends_on\":[\"<locked proof>\"]}}. Unspecified effects are exclusive ordering barriers. Dependencies must exist and be acyclic.\n\
Measure: compare warm --jobs 1 and --jobs N runs using the same explicit safe plan and --json. execution.elapsed_ms reports end-to-end revalidation time; requested_commands / unique_commands reports execution deduplication on passing runs. Compare unchanged board verdicts and individual receipts, not time alone.");
                return Ok(0);
            }
            let root = check_root(Path::new(&root_arg))?;
            let slug = resolve_slug(
                &root,
                flag_val(rest, "--slug").as_deref(),
                flag_val(rest, "--session").as_deref(),
            )
            .ok_or("spec board not found; pass --slug or run init first")?;
            execution::reverify(&root, &slug, rest)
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
        "pause" => {
            let reason = flag_val(rest, "--reason").unwrap_or_default();
            let state = pause_board(
                Path::new(&root_arg),
                flag_val(rest, "--slug").as_deref(),
                flag_val(rest, "--session").as_deref(),
                &reason,
            )?;
            if as_json {
                println!("{}", serde_json::to_string_pretty(&state).expect("valid json"));
            } else {
                println!("{}", render_markdown(&state));
            }
            Ok(0)
        }
        "resume" => {
            let (state, banner) = resume_board(
                Path::new(&root_arg),
                flag_val(rest, "--slug").as_deref(),
                flag_val(rest, "--session").as_deref(),
            )?;
            if as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({
                        "banner": banner,
                        "board": state,
                    }))
                    .expect("valid json")
                );
            } else {
                println!("{banner}");
            }
            Ok(0)
        }
        "attach" => {
            let session_id = flag_val(rest, "--session").ok_or("--session is required")?;
            let state = attach_session(
                Path::new(&root_arg),
                &session_id,
                flag_val(rest, "--slug").as_deref(),
            )?;
            if as_json {
                println!("{}", serde_json::to_string_pretty(&state).expect("valid json"));
            } else {
                println!("{}", render_markdown(&state));
            }
            Ok(0)
        }
        "note" => {
            let text = flag_val(rest, "--text")
                .or_else(|| flag_val(rest, "--body"))
                .or_else(|| flag_val(rest, "--note"))
                .or_else(|| flag_val(rest, "--message"))
                .ok_or("--text (or --body/--note) is required")?;
            let kind = flag_val(rest, "--kind").unwrap_or_else(|| "note".to_string());
            let res = add_note(
                Path::new(&root_arg),
                flag_val(rest, "--slug").as_deref(),
                flag_val(rest, "--session").as_deref(),
                flag_val(rest, "--id").as_deref(),
                &kind,
                &text,
            )?;
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).expect("valid json"));
            } else {
                println!(
                    "Recorded [{}] note on `{}` (total notes: {}).",
                    res["kind"].as_str().unwrap_or("note"),
                    res["slug"].as_str().unwrap_or(""),
                    res["notes_count"].as_i64().unwrap_or(0)
                );
            }
            Ok(0)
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
        other => Err(format!("unknown dmb spec subcommand: {other}")),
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

    #[test]
    fn tree_fingerprint_tracks_contents_not_commits() {
        let root = mk_repo("fp-content");
        fs::write(root.join("app.txt"), "VALUE=2\n").unwrap();
        fs::write(root.join("new.txt"), "fresh file\n").unwrap();
        let proved = compute_tree_fingerprint(&root);

        assert_eq!(git(&root, &["add", "-A"]).code, 0);
        assert_eq!(compute_tree_fingerprint(&root), proved, "staging must not stale a proof");
        assert_eq!(git(&root, &["-c", "commit.gpgsign=false", "commit", "-q", "-m", "ship"]).code, 0);
        assert_eq!(compute_tree_fingerprint(&root), proved, "committing the proved contents must not stale it");
        assert_eq!(git(&root, &["switch", "-q", "-c", "feature"]).code, 0);
        assert_eq!(compute_tree_fingerprint(&root), proved, "a branch switch with equal contents must not stale it");

        fs::write(root.join("app.txt"), "VALUE=3\n").unwrap();
        let edited = compute_tree_fingerprint(&root);
        assert_ne!(edited, proved);
        fs::write(root.join("app.txt"), "VALUE=2\n").unwrap();
        assert_eq!(compute_tree_fingerprint(&root), proved, "restoring the contents restores freshness");
        fs::remove_file(root.join("new.txt")).unwrap();
        assert_ne!(compute_tree_fingerprint(&root), proved, "a deleted file must stale it");

        // Names git would quote in text output map to one entry, so editing them stales the board.
        let odd = "we\"ird\\name.txt";
        if fs::write(root.join(odd), "one").is_ok() {
            assert_eq!(git(&root, &["add", "--", odd]).code, 0);
            assert_eq!(git(&root, &["-c", "commit.gpgsign=false", "commit", "-q", "-m", "odd"]).code, 0);
            let before = compute_tree_fingerprint(&root);
            fs::write(root.join(odd), "two").unwrap();
            assert_ne!(compute_tree_fingerprint(&root), before, "edit to a quoted-name file");
        }

        // A line-ending-only edit stales it even when git's filters would store the same blob.
        assert_eq!(git(&root, &["config", "core.autocrlf", "true"]).code, 0);
        let lf = compute_tree_fingerprint(&root);
        fs::write(root.join("app.txt"), "VALUE=2\r\n").unwrap();
        assert_ne!(compute_tree_fingerprint(&root), lf, "CRLF-only edit");
        fs::write(root.join("app.txt"), "a\r\nb\n").unwrap();
        let mixed = compute_tree_fingerprint(&root);
        fs::write(root.join("app.txt"), "a\nb\r\n").unwrap();
        assert_ne!(compute_tree_fingerprint(&root), mixed, "same-size line-ending swap");
        fs::write(root.join("app.txt"), "VALUE=2\n").unwrap();
        assert_eq!(git(&root, &["config", "--unset", "core.autocrlf"]).code, 0);

        // Staging scratch output (board databases, receipts) never changes the fingerprint.
        let clean = compute_tree_fingerprint(&root);
        fs::create_dir_all(root.join(".scratch")).unwrap();
        fs::write(root.join(".scratch/board.db"), "x").unwrap();
        assert_eq!(git(&root, &["add", "-f", ".scratch/board.db"]).code, 0);
        assert_eq!(compute_tree_fingerprint(&root), clean, "staged scratch file");

        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            fs::set_permissions(root.join("app.txt"), fs::Permissions::from_mode(0o755)).unwrap();
            assert_ne!(compute_tree_fingerprint(&root), clean, "an executable-bit change must stale it");
        }
        fs::remove_dir_all(&root).unwrap();
    }

    #[test]
    fn tree_fingerprint_ignores_untracked_nested_checkouts_only() {
        let root = real_path(&std::env::temp_dir().join(format!("dmb-fp-nested-{}", random_hex(6))));
        fs::create_dir_all(&root).unwrap();
        assert_eq!(git(&root, &["init", "-q"]).code, 0);
        assert_eq!(git(&root, &["config", "user.email", "t@example.com"]).code, 0);
        assert_eq!(git(&root, &["config", "user.name", "t"]).code, 0);
        fs::write(root.join("a.txt"), "alpha").unwrap();
        assert_eq!(git(&root, &["add", "a.txt"]).code, 0);
        assert_eq!(git(&root, &["-c", "commit.gpgsign=false", "commit", "-q", "-m", "init"]).code, 0);
        let before = compute_tree_fingerprint(&root);

        let wt = root.join(".worktrees").join("feature");
        assert_eq!(git(&root, &["worktree", "add", "-q", "--detach", wt.to_str().unwrap(), "HEAD"]).code, 0);
        fs::write(wt.join("inside.txt"), "nested change").unwrap();
        assert_eq!(compute_tree_fingerprint(&root), before);

        fs::write(root.join(".worktrees").join("stray.txt"), "untracked source").unwrap();
        let with_stray = compute_tree_fingerprint(&root);
        assert_ne!(with_stray, before);
        fs::write(root.join(".worktrees").join("stray.txt"), "edited source!!").unwrap();
        let edited = compute_tree_fingerprint(&root);
        assert_ne!(edited, with_stray);

        for nested in [root.join(".worktrees").join("plain"), root.join("src-nested")] {
            fs::create_dir_all(&nested).unwrap();
            assert_eq!(git(&nested, &["init", "-q"]).code, 0);
            fs::write(nested.join("hidden.rs"), "fn hidden() {}").unwrap();
            assert_ne!(compute_tree_fingerprint(&root), edited, "plain nested repo at {} must count", nested.display());
            fs::remove_dir_all(&nested).unwrap();
        }

        assert_eq!(git(&root, &["worktree", "remove", "--force", wt.to_str().unwrap()]).code, 0);
        fs::remove_dir_all(&root).unwrap();
    }

    #[test]
    fn tree_fingerprint_digest_cache_matches_full_hash() {
        let root = mk_repo("fp-cache");
        let old = SystemTime::now() - Duration::from_secs(3600);
        let settle = |name: &str, body: &str| {
            fs::write(root.join(name), body).unwrap();
            fs::File::options().write(true).open(root.join(name)).unwrap().set_modified(old).unwrap();
        };
        settle("app.txt", "VALUE=1\n");
        settle("big.txt", "aaaa");
        let full = compute_tree_fingerprint(&root);

        enable_digest_cache();
        let cache = root.join(".scratch/spec-rubric/digest-cache.tsv");
        // Setting mtime moves a Unix ctime to now, so under the real window nothing is settled yet.
        assert_eq!(compute_tree_fingerprint(&root), full, "an unsettled run must match a full hash");
        assert!(
            !fs::read_to_string(&cache).unwrap_or_default().contains("\tapp.txt") || cfg!(windows),
            "files changed inside the racy window are not recorded"
        );
        std::thread::sleep(Duration::from_millis(50));
        digest_cache::set_racy_window_ns(0);
        assert_eq!(compute_tree_fingerprint(&root), full, "first cached run must match a full hash");
        let recorded = fs::read_to_string(&cache).unwrap();
        assert!(recorded.contains("\tapp.txt") && recorded.contains("\tbig.txt"), "settled files are recorded");
        assert_eq!(compute_tree_fingerprint(&root), full, "cache hits must match a full hash");

        fs::write(root.join("big.txt"), "bbbb").unwrap();
        let edited = compute_tree_fingerprint(&root);
        assert_ne!(edited, full, "a same-size edit that moves mtime stales the fingerprint");
        assert_eq!(edited, full_content_hash(|| compute_tree_fingerprint(&root)));

        // A rewrite that restores size and mtime can fool a stat key; ship checks hash every byte.
        settle("big.txt", "aaaa");
        assert_eq!(compute_tree_fingerprint(&root), full);
        fs::write(root.join("big.txt"), "cccc").unwrap();
        fs::File::options().write(true).open(root.join("big.txt")).unwrap().set_modified(old).unwrap();
        let strict = full_content_hash(|| compute_tree_fingerprint(&root));
        assert_ne!(strict, full, "a full hash sees content behind a restored stat");
        settle("big.txt", "aaaa");
        assert_eq!(full_content_hash(|| compute_tree_fingerprint(&root)), full);

        fs::write(&cache, "dmb-digest-cache-v1\nbogus\tdeadbeef\tapp.txt\n").unwrap();
        assert_eq!(compute_tree_fingerprint(&root), full, "entries with a stale stat key are ignored");

        digest_cache::set_racy_window_ns(3_000_000_000);
        fs::write(root.join("fresh.txt"), "new").unwrap();
        compute_tree_fingerprint(&root);
        assert!(!fs::read_to_string(&cache).unwrap().contains("\tfresh.txt"), "a just-written file is never recorded");
        fs::remove_dir_all(&root).unwrap();
    }

    pub(super) fn mk_repo(prefix: &str) -> PathBuf {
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
    fn typed_test_evidence_requires_executed_and_unskipped_tests() {
        let empty = "test result: ok. 0 passed; 0 failed; 0 ignored; 7 filtered out";
        let good = "test result: ok. 2 passed; 0 failed; 0 ignored; 0 filtered out";
        assert!(!test_output_passed(empty));
        assert!(test_output_passed(&format!("{empty}\n{good}")));
        assert!(!test_output_passed("test result: ok. 1 passed; 0 failed; 1 ignored; 0 filtered out"));
        assert!(!test_output_passed("test result: FAILED. 1 passed; 1 failed; 0 ignored;"));
        let tap = "# tests 2\n# pass 2\n# fail 0\n# cancelled 0\n# skipped 0\n# todo 0\n";
        assert!(test_output_passed(tap));
        assert!(!test_output_passed(&tap.replace("# skipped 0", "# skipped 1")));
        assert!(!test_output_passed(&format!("{tap}# pass 2\n")));
        assert!(test_output_passed("Ran 1 test in 0.001s\n\nOK\n"));
        assert!(!test_output_passed("Ran 1 test in 0.001s\n\nOK (skipped=1)\n"));
        assert!(!test_output_passed("Ran 0 tests in 0.001s\n\nOK\n"));
    }

    #[test]
    fn real_empty_test_filter_does_not_prove_success() {
        let executable = std::env::current_exe().unwrap();
        let command = format!("\"{}\" --exact spec_rubric::tests::no_such_test", executable.display());
        let (rc, _) = run_evidence_cached(&std::env::current_dir().unwrap(), "test", &command, 30, None);
        assert_ne!(rc, 0);
    }

    #[test]
    fn subchecks_require_distinct_evidence_and_cannot_be_forged_by_updates() {
        let root = mk_repo("subcheck-evidence");
        let root_s = root.to_string_lossy().to_string();
        let common = vec!["--root".to_string(), root_s, "--slug".into(), "evidence".into()];
        let mut init = vec!["init".into()];
        init.extend(common.clone());
        init.extend(["--title", "Evidence board", "--spec", "S1|Check value|cmd:git grep -q VALUE app.txt",
            "--subcheck", "S1|c1|independent check"].map(String::from));
        assert_eq!(run_cli_inner(&init).unwrap(), 0);
        let mut update = vec!["update".into()];
        update.extend(common.clone());
        update.extend(["--id", "S1", "--check", "c1=pass", "--gap", "needs proof", "--next", "run proof"].map(String::from));
        assert_eq!(run_cli_inner(&update).unwrap(), 0);
        let mut verify = vec!["verify".into()];
        verify.extend(common.clone());
        verify.extend(["--id", "S1"].map(String::from));
        assert_eq!(run_cli_inner(&verify).unwrap(), 1);
        assert!(!evaluate_board(&root, "evidence", false).unwrap()["passed"].as_bool().unwrap());
        let conn = connect(&db_path(&root, "evidence").unwrap()).unwrap();
        let row = fetch_spec_row(&conn, "S1").unwrap().unwrap();
        let checks: Vec<Subcheck> = serde_json::from_str(&row.subchecks_json).unwrap();
        assert!(!checks[0].passed);
        drop(conn);
        let mut duplicate = vec!["init".into()];
        duplicate.extend(["--root", root.to_str().unwrap(), "--slug", "duplicate", "--title", "Duplicate proof",
            "--spec", "S1|Check value|cmd:git grep -q VALUE app.txt", "--subcheck", "S1|c1|first",
            "--subcheck", "S1|c1|second"].map(String::from));
        assert!(run_cli_inner(&duplicate).is_err());
    }

    #[test]
    fn generic_and_typed_proofs_are_verified_independently() {
        let root = mk_repo("typed-proof");
        let path = root.to_string_lossy().to_string();
        let init = |slug: &str, proof: &str, subcheck: &str| {
            run_cli_inner(&["init".into(), "--root".into(), path.clone(), "--slug".into(), slug.into(),
                "--title".into(), "Independent proofs".into(), "--spec".into(),
                format!("S1|Check value|{proof}"), "--subcheck".into(), subcheck.into()]).unwrap()
        };
        let verify = |slug: &str| run_cli_inner(&["verify".into(), "--root".into(), path.clone(),
            "--slug".into(), slug.into(), "--id".into(), "S1".into()]).unwrap();
        assert_eq!(init("generic", "cmd:git grep -q VALUE app.txt",
            "S1|c1|tracked file|cmd:git ls-files --error-unmatch app.txt"), 0);
        assert_eq!(verify("generic"), 0);
        assert!(evaluate_board(&root, "generic", false).unwrap()["passed"].as_bool().unwrap());
        assert_eq!(init("empty", "test:git grep -q VALUE app.txt",
            "S1|c1|tracked file|cmd:git ls-files --error-unmatch app.txt"), 0);
        assert_eq!(verify("empty"), 1);
        assert_eq!(init("same", "cmd:git grep -q VALUE app.txt",
            "S1|c1|same command|cmd:git grep -q VALUE app.txt"), 0);
        assert_eq!(verify("same"), 1);
        fs::write(root.join("app.txt"), "VALUE=changed\n").unwrap();
        assert!(!evaluate_board(&root, "generic", false).unwrap()["passed"].as_bool().unwrap());
    }

    #[test]
    fn artifact_reverify_demotes_when_subcheck_fails() {
        let root = mk_repo("artifact-subcheck");
        fs::write(root.join("report.txt"), "approved report").unwrap();
        let root_s = root.to_string_lossy().to_string();
        let common = ["--root".to_string(), root_s, "--slug".into(), "artifact-check".into()];
        let mut init = vec!["init".into()];
        init.extend(common.clone());
        init.extend(["--title", "Artifact evidence", "--spec", "S1|Check report|artifact:report.txt",
            "--subcheck", "S1|c1|value exists|cmd:git grep -q VALUE app.txt"].map(String::from));
        assert_eq!(run_cli_inner(&init).unwrap(), 0);
        let mut verify = vec!["verify".into()];
        verify.extend(common.clone());
        verify.extend(["--id", "S1", "--critic-verdict", "approve", "--critic-notes",
            "The report was reviewed and is complete."].map(String::from));
        assert_eq!(run_cli_inner(&verify).unwrap(), 0);
        fs::write(root.join("app.txt"), "changed\n").unwrap();
        let mut reverify = vec!["reverify-all".into()];
        reverify.extend(common);
        assert_eq!(run_cli_inner(&reverify).unwrap(), 1);
        let conn = connect(&db_path(&root, "artifact-check").unwrap()).unwrap();
        let row = fetch_spec_row(&conn, "S1").unwrap().unwrap();
        let checks: Vec<Subcheck> = serde_json::from_str(&row.subchecks_json).unwrap();
        assert_eq!(row.status, "open");
        assert!(row.proof_receipt.is_empty());
        assert!(!checks[0].passed);
    }

    #[test]
    fn fingerprints_bind_checkout_identity_and_dirty_content() {
        let root = mk_repo("identity");
        let other = root.with_extension("worktree");
        assert_eq!(git(&root, &["worktree", "add", "--detach", other.to_str().unwrap(), "HEAD"]).code, 0);
        let original = compute_tree_fingerprint(&root);
        assert_ne!(original, compute_tree_fingerprint(&other));
        fs::write(root.join("app.txt"), "VALUE=2\n").unwrap();
        assert_ne!(original, compute_tree_fingerprint(&root));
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
            "S1|c1|edit app.txt|cmd:git grep -q VALUE app.txt".into(),
            "--subcheck".into(),
            "S1|c2|run git grep|cmd:git ls-files --error-unmatch app.txt".into(),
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

    #[test]
    fn run_shell_drains_large_output_without_pipe_deadlock() {
        let root = mk_repo("pipe");
        // Emit >128 KiB across stdout and stderr (well past Windows 4 KiB & Unix 64 KiB pipes).
        #[cfg(windows)]
        let cmd = "powershell -NoProfile -Command \"$s='A'*200000; [Console]::Out.Write($s); [Console]::Error.Write('B'*200000)\"";
        #[cfg(not(windows))]
        let cmd = "sh -c 'head -c 200000 /dev/zero | tr \"\\0\" A; head -c 200000 /dev/zero | tr \"\\0\" B >&2'";
        let (rc, combined) = run_shell_with_timeout(cmd, &root, 20).evidence;
        assert_eq!(rc, 0, "pipe drain failed: {combined}");
        assert!(combined.len() >= 200_000, "unexpected output len: {}", combined.len());
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn init_force_artifact_lock_and_deepwork_pause_resume_attach_note() {
        let root = mk_repo("deepwork");
        let root_s = root.to_string_lossy().to_string();
        fs::write(root.join("report.md"), "Valid report contents.\n").unwrap();
        fs::write(root.join("decoy.md"), "Decoy artifact.\n").unwrap();

        // 1. Init board bound to session s-old
        assert_eq!(
            run_cli_inner(&[
                "init".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "dw".into(),
                "--session".into(),
                "s-old".into(),
                "--title".into(),
                "Deepwork Upgrade".into(),
                "--spec".into(),
                "S1|Check app|cmd:git grep -q VALUE=1 app.txt".into(),
                "--spec".into(),
                "S2|Report artifact|artifact:report.md".into(),
            ])
            .unwrap(),
            0
        );

        // 2. Reject --artifact override on locked artifact spec in both verify and update
        assert!(run_cli_inner(&[
            "verify".into(),
            "--root".into(),
            root_s.clone(),
            "--slug".into(),
            "dw".into(),
            "--id".into(),
            "S2".into(),
            "--artifact".into(),
            "decoy.md".into(),
            "--critic-verdict".into(),
            "approve".into(),
            "--critic-notes".into(),
            "Attempting to substitute decoy.md for locked report.md.".into(),
        ])
        .is_err());

        assert!(run_cli_inner(&[
            "update".into(),
            "--root".into(),
            root_s.clone(),
            "--slug".into(),
            "dw".into(),
            "--id".into(),
            "S2".into(),
            "--score".into(),
            "50".into(),
            "--artifact".into(),
            "decoy.md".into(),
            "--gap".into(),
            "still working on report".into(),
            "--next".into(),
            "finish report".into(),
        ])
        .is_err());

        // 3. pre-write fast-path allows edits with slug set and no blocking
        let pre = hook_check(&HookCheckRequest {
            root: root.clone(),
            event: "pre-write".into(),
            session: "s-old".into(),
            target: "app.txt".into(),
            require_board: true,
            strict_session: true,
            ..Default::default()
        });
        assert!(!pre.block);
        assert_eq!(pre.slug.as_deref(), Some("dw"));
        assert!(pre.verified_fresh.is_none(), "pre-write fast path must skip evaluate_board");

        // 4. init --force and session rebinding refused while open specs exist without --confirm-reset
        assert!(run_cli_inner(&[
            "init".into(),
            "--root".into(),
            root_s.clone(),
            "--slug".into(),
            "dw".into(),
            "--force".into(),
            "--title".into(),
            "Reset attempt".into(),
            "--spec".into(),
            "S1|New|cmd:git grep -q VALUE=1 app.txt".into(),
        ])
        .is_err());

        assert!(run_cli_inner(&[
            "init".into(),
            "--root".into(),
            root_s.clone(),
            "--slug".into(),
            "dw-hijack".into(),
            "--session".into(),
            "s-old".into(),
            "--title".into(),
            "Hijack attempt".into(),
            "--spec".into(),
            "S1|New|cmd:git grep -q VALUE=1 app.txt".into(),
        ])
        .is_err());

        // 5. Record note, pause board -> stop & pre-ship allow clean pause/WIP commit
        let note_res = add_note(
            &root,
            Some("dw"),
            None,
            Some("S1"),
            "hypothesis",
            "Check git grep exit behavior on CRLF lines.",
        )
        .unwrap();
        assert_eq!(note_res["notes_count"], 1);

        assert!(!is_board_paused(&root, "s-old"));
        let paused_st = pause_board(&root, Some("dw"), None, "waiting on user review").unwrap();
        assert_eq!(paused_st["paused"], true);
        assert_eq!(paused_st["verdict"], "SPEC_RUBRIC_PAUSED");
        assert!(is_board_paused(&root, "s-old"));

        let stop_paused = hook_check(&HookCheckRequest {
            root: root.clone(),
            event: "stop".into(),
            session: "s-old".into(),
            require_board: true,
            strict_session: true,
            ..Default::default()
        });
        assert!(!stop_paused.block, "stop should allow when board is paused");

        let ship_paused = hook_check(&HookCheckRequest {
            root: root.clone(),
            event: "pre-ship".into(),
            session: "s-old".into(),
            require_board: true,
            strict_session: true,
            ..Default::default()
        });
        assert!(!ship_paused.block, "pre-ship should allow WIP commit when paused");

        // 6. Attach a new session after compaction/restart, then resume -> <=10-line banner
        let attached = attach_session(&root, "s-new", None).unwrap();
        assert_eq!(attached["session_id"], "s-new");
        assert!(is_board_paused(&root, "s-new"));

        let (resumed_st, banner) = resume_board(&root, None, Some("s-new")).unwrap();
        assert_eq!(resumed_st["paused"], false);
        assert!(!is_board_paused(&root, "s-new"));
        assert!(banner.lines().count() <= 10, "resume banner too long:\n{banner}");
        assert!(banner.contains("verified 0/2"));
        assert!(banner.contains("CRLF"));

        // 7. Stop blocks again after resume and emits `dmb spec` (not `dmb spec-rubric`)
        let stop_resumed = hook_check(&HookCheckRequest {
            root: root.clone(),
            event: "stop".into(),
            session: "s-new".into(),
            require_board: true,
            strict_session: true,
            ..Default::default()
        });
        assert!(stop_resumed.block);
        assert!(stop_resumed.reason.contains("dmb spec "));
        assert!(!stop_resumed.reason.contains("dmb spec-rubric"));

        // 8. init --force --confirm-reset removes WAL/SHM sidecars cleanly
        let db = db_path(&root, "dw").unwrap();
        let wal = PathBuf::from(format!("{}-wal", db.display()));
        let shm = PathBuf::from(format!("{}-shm", db.display()));
        fs::write(&wal, b"stale-wal").unwrap();
        fs::write(&shm, b"stale-shm").unwrap();
        assert_eq!(
            run_cli_inner(&[
                "init".into(),
                "--root".into(),
                root_s,
                "--slug".into(),
                "dw".into(),
                "--force".into(),
                "--confirm-reset".into(),
                "--title".into(),
                "Clean Reset".into(),
                "--spec".into(),
                "S1|Fresh|cmd:git grep -q VALUE=1 app.txt".into(),
            ])
            .unwrap(),
            0
        );
        // Fresh DB opens cleanly without corruption from orphaned WAL/SHM
        let fresh_st = evaluate_board(&root, "dw", false).unwrap();
        assert_eq!(fresh_st["total"], 1);

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn find_unfinished_board_returns_open_or_paused_and_none_when_passed() {
        let root = mk_repo("auto-resume");
        let root_s = root.to_string_lossy().into_owned();

        // Empty repo has no unfinished board and does not create .scratch/spec-rubric
        assert!(find_unfinished_board(&root).is_none());
        assert!(!root.join(".scratch/spec-rubric").exists());

        // 1. Open board is surfaced with <=10-line resume banner
        assert_eq!(
            run_cli_inner(&[
                "init".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "alpha".into(),
                "--title".into(),
                "Alpha Feature".into(),
                "--spec".into(),
                "S1|Value check|cmd:git grep -q VALUE=1 app.txt".into(),
            ])
            .unwrap(),
            0
        );
        let (slug, st, banner) = find_unfinished_board(&root).expect("open board should be found");
        assert_eq!(slug, "alpha");
        assert_eq!(st["passed"], false);
        assert_eq!(st["verdict"], "SPEC_RUBRIC_INCOMPLETE");
        assert!(banner.lines().count() <= 10, "banner too long:\n{banner}");
        assert!(banner.contains("alpha"));

        // 2. Paused board is still surfaced as unfinished
        pause_board(&root, Some("alpha"), None, "compaction pause").unwrap();
        let (slug_p, st_p, banner_p) =
            find_unfinished_board(&root).expect("paused board should still be found");
        assert_eq!(slug_p, "alpha");
        assert_eq!(st_p["paused"], true);
        assert_eq!(st_p["passed"], false);
        assert_eq!(st_p["verdict"], "SPEC_RUBRIC_PAUSED");
        assert!(banner_p.lines().count() <= 10);

        // 3. More recently updated board wins when multiple unfinished boards exist
        std::thread::sleep(Duration::from_millis(20));
        assert_eq!(
            run_cli_inner(&[
                "init".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "beta".into(),
                "--title".into(),
                "Beta Feature".into(),
                "--spec".into(),
                "S1|Value check|cmd:git grep -q VALUE=1 app.txt".into(),
            ])
            .unwrap(),
            0
        );
        let (slug_b, _, _) =
            find_unfinished_board(&root).expect("most recently updated unfinished board should win");
        assert_eq!(slug_b, "beta");

        // 4. Verifying beta to 100 falls back to alpha
        assert_eq!(
            run_cli_inner(&[
                "verify".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "beta".into(),
                "--id".into(),
                "S1".into(),
            ])
            .unwrap(),
            0
        );
        let beta_st = evaluate_board(&root, "beta", false).unwrap();
        assert_eq!(beta_st["verdict"], "SPEC_RUBRIC_100_PASSED");
        let (slug_after_beta, _, _) =
            find_unfinished_board(&root).expect("alpha is still unfinished");
        assert_eq!(slug_after_beta, "alpha");

        // 5. Resuming & verifying alpha to 100 makes find_unfinished_board return None
        resume_board(&root, Some("alpha"), None).unwrap();
        assert_eq!(
            run_cli_inner(&[
                "verify".into(),
                "--root".into(),
                root_s,
                "--slug".into(),
                "alpha".into(),
                "--id".into(),
                "S1".into(),
            ])
            .unwrap(),
            0
        );
        let alpha_st = evaluate_board(&root, "alpha", false).unwrap();
        assert_eq!(alpha_st["verdict"], "SPEC_RUBRIC_100_PASSED");
        assert!(
            find_unfinished_board(&root).is_none(),
            "expected None once all boards reach SPEC_RUBRIC_100_PASSED"
        );

        // 6. Symlinked *.db entries inside spec-rubric/ are skipped
        let rogue_src = root.join(".scratch/rogue-target.db");
        fs::copy(db_path(&root, "alpha").unwrap(), &rogue_src).unwrap();
        let rconn = connect(&rogue_src).unwrap();
        rconn
            .execute("UPDATE boards SET slug = 'rogue'", [])
            .unwrap();
        rconn
            .execute("UPDATE specs SET score = 0, status = 'open'", [])
            .unwrap();
        drop(rconn);
        let rogue_link = root.join(".scratch/spec-rubric/rogue.db");
        #[cfg(unix)]
        let linked = std::os::unix::fs::symlink(&rogue_src, &rogue_link).is_ok();
        #[cfg(windows)]
        let linked = std::os::windows::fs::symlink_file(&rogue_src, &rogue_link).is_ok();
        if linked {
            assert!(
                find_unfinished_board(&root).is_none(),
                "symlinked .db must be skipped"
            );
        }

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn validate_proof_cmd_hardening_and_sql_rounds_increment() {
        for bad in [
            "true && true",
            ": && :",
            "echo ok && echo ok",
            "echo ok 2>&1",
            "FOO=1 true",
            "env FOO=1 python3 -Bc \"pass\"",
            "nice -n 5 timeout 10 command python3 -uBc \"print(1)\"",
            "node --eval=\"console.log('ok')\"",
            "node -e=true",
            "node -pe \"0\"",
            "sh -lc \"true && :\"",
        ] {
            assert!(
                validate_proof_cmd(bad).is_err(),
                "expected rejection for hardened proof bypass: {bad}"
            );
        }
        for good in [
            "cargo test -p dmb-state",
            "FOO=1 cargo test",
            "env RUST_BACKTRACE=1 cargo test",
            "python3 -m pytest -c pytest.ini",
            "pytest && echo passed",
        ] {
            assert!(
                validate_proof_cmd(good).is_ok(),
                "expected valid proof command to pass: {good}"
            );
        }

        let root = mk_repo("rounds-sql");
        let root_s = root.to_string_lossy().to_string();
        assert_eq!(
            run_cli_inner(&[
                "init".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "rounds-test".into(),
                "--title".into(),
                "Verify rounds".into(),
                "--spec".into(),
                "S1|Check value|cmd:git grep -q VALUE=1 app.txt".into(),
            ])
            .unwrap(),
            0
        );
        for expected_round in [1i64, 2i64] {
            assert_eq!(
                run_cli_inner(&[
                    "verify".into(),
                    "--root".into(),
                    root_s.clone(),
                    "--slug".into(),
                    "rounds-test".into(),
                    "--id".into(),
                    "S1".into(),
                ])
                .unwrap(),
                0
            );
            let st = evaluate_board(&root, "rounds-test", false).unwrap();
            assert_eq!(st["specs"][0]["rounds"].as_i64(), Some(expected_round));
        }
        let _ = fs::remove_dir_all(&root);
    }
}
