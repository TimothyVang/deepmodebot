use dmb_core::paths::{
    ensure_scratch_dir, home_dir, lexically_normalize, norm_compare_key, real_path,
};
use dmb_core::process::{new_command, run_cmd_full, which, CmdResult};
use dmb_core::walk::parallel_map_limited;
use regex::Regex;
use rusqlite::{params, Connection, OpenFlags, TransactionBehavior};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::env;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::{ExitCode, Stdio};
use std::sync::OnceLock;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};
mod intelligence;
pub use intelligence::build_task_intelligence;

pub const SCHEMA_VERSION: i64 = 2;
pub const MAX_FILE_BYTES: u64 = 256 * 1024;
pub const MAX_SIGNATURE_CHARS: usize = 120;
pub const PR_TTL_SECONDS: f64 = 180.0;
pub const DEFAULT_OVERVIEW_BYTES: usize = 1400;
pub const DEFAULT_PRUNE_DAYS: f64 = 30.0;
pub const MMAP_SIZE_BYTES: i64 = 0;
pub const MAX_DIRTY_CHECK_WORKTREES: usize = 16;
const MAX_STATUS_PROCESSES: usize = 3;

const PR_JSON_FIELDS: &str = "number,title,headRefName,baseRefName,state,isDraft,mergeStateStatus,reviewDecision,url,updatedAt,statusCheckRollup";

const SKIP_DIR_PARTS: &[&str] = &[
    ".git",
    ".scratch",
    ".worktrees",
    "node_modules",
    "__pycache__",
    ".venv",
    "venv",
    ".tox",
    ".mypy_cache",
    ".pytest_cache",
    ".ruff_cache",
];

const LOCKFILE_NAMES: &[&str] = &[
    "package-lock.json",
    "yarn.lock",
    "pnpm-lock.yaml",
    "cargo.lock",
    "poetry.lock",
    "uv.lock",
    "composer.lock",
    "gemfile.lock",
    "bun.lock",
    "bun.lockb",
    "flake.lock",
    "pipfile.lock",
    "podfile.lock",
    "go.sum",
    "shrinkwrap.yaml",
    "npm-shrinkwrap.json",
];

const SKIP_SUFFIXES: &[&str] = &[
    ".min.js",
    ".min.css",
    ".min.mjs",
    ".min.cjs",
    ".bundle.js",
    ".js.map",
    ".css.map",
];

const BINARY_MEDIA_EXTS: &[&str] = &[
    ".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".bmp", ".tif", ".tiff", ".psd", ".avif",
    ".heic", ".tga", ".exr", ".hdr", ".icns", ".svg", ".mp3", ".wav", ".ogg", ".flac", ".m4a",
    ".aac", ".mp4", ".mov", ".avi", ".mkv", ".webm", ".blend", ".blend1", ".fbx", ".glb", ".gltf",
    ".obj", ".stl", ".dae", ".usdz", ".usd", ".usda", ".usdc", ".abc", ".ply", ".3ds", ".uasset",
    ".umap", ".pak", ".unitypackage", ".dds", ".ktx", ".ktx2", ".zip", ".tar", ".gz", ".bz2",
    ".xz", ".7z", ".rar", ".exe", ".dll", ".so", ".dylib", ".pdb", ".lib", ".a", ".o", ".pyc",
    ".pyo", ".class", ".jar", ".war", ".wasm", ".pdf", ".woff", ".woff2", ".ttf", ".otf", ".eot",
    ".sqlite", ".sqlite3", ".db", ".bin", ".dat", ".hex", ".dmg", ".iso",
];

const ENTRYPOINT_NAMES: &[&str] = &[
    "main.py",
    "app.py",
    "cli.py",
    "server.py",
    "manage.py",
    "run.py",
    "__main__.py",
    "index.ts",
    "index.tsx",
    "index.js",
    "index.mjs",
    "main.ts",
    "main.js",
    "server.ts",
    "server.js",
    "main.rs",
    "lib.rs",
    "main.go",
    "program.cs",
    "makefile",
    "justfile",
    "package.json",
    "pyproject.toml",
    "cargo.toml",
    "go.mod",
];

const TOP_DOC_NAMES: &[&str] = &[
    "readme.md",
    "agents.md",
    "claude.md",
    "contributing.md",
    "project_brief.md",
];

const CLAN_CONTROL_KW: &[&str] = &[
    "if", "for", "while", "switch", "catch", "return", "else", "sizeof", "typeof", "delete", "new",
    "throw", "case", "do", "using", "lock", "fixed",
];

const SCHEMA_SQL: &str = r#"
CREATE TABLE IF NOT EXISTS meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS repos (
    repo_key TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    main_checkout TEXT NOT NULL,
    common_dir TEXT NOT NULL,
    remote_url TEXT NOT NULL DEFAULT '',
    remote_slug TEXT NOT NULL DEFAULT '',
    default_branch TEXT NOT NULL DEFAULT '',
    last_sync_ts REAL NOT NULL DEFAULT 0,
    last_pr_sync_ts REAL NOT NULL DEFAULT 0,
    file_count INTEGER NOT NULL DEFAULT 0,
    symbol_count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS files (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    worktree_key TEXT NOT NULL DEFAULT '',
    rel_path TEXT NOT NULL,
    mtime_ns INTEGER NOT NULL,
    size INTEGER NOT NULL,
    lang TEXT NOT NULL,
    role TEXT NOT NULL,
    blob_sha TEXT NOT NULL DEFAULT '',
    UNIQUE(repo_key, worktree_key, rel_path)
);
CREATE INDEX IF NOT EXISTS idx_files_repo_role ON files(repo_key, worktree_key, role);

CREATE TABLE IF NOT EXISTS worktree_deleted (
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    worktree_key TEXT NOT NULL,
    rel_path TEXT NOT NULL,
    PRIMARY KEY (repo_key, worktree_key, rel_path)
);

CREATE TABLE IF NOT EXISTS symbols (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    worktree_key TEXT NOT NULL DEFAULT '',
    rel_path TEXT NOT NULL,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    line INTEGER NOT NULL,
    signature TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_symbols_file ON symbols(file_id);
CREATE INDEX IF NOT EXISTS idx_symbols_repo_wt ON symbols(repo_key, worktree_key);

CREATE VIRTUAL TABLE IF NOT EXISTS symbols_fts USING fts5(
    name,
    signature,
    rel_path,
    content='symbols',
    content_rowid='id'
);

CREATE TRIGGER IF NOT EXISTS symbols_ai AFTER INSERT ON symbols BEGIN
    INSERT INTO symbols_fts(rowid, name, signature, rel_path)
    VALUES (new.id, new.name, new.signature, new.rel_path);
END;

CREATE TRIGGER IF NOT EXISTS symbols_ad AFTER DELETE ON symbols BEGIN
    INSERT INTO symbols_fts(symbols_fts, rowid, name, signature, rel_path)
    VALUES ('delete', old.id, old.name, old.signature, old.rel_path);
END;

CREATE TRIGGER IF NOT EXISTS symbols_au AFTER UPDATE ON symbols BEGIN
    INSERT INTO symbols_fts(symbols_fts, rowid, name, signature, rel_path)
    VALUES ('delete', old.id, old.name, old.signature, old.rel_path);
    INSERT INTO symbols_fts(rowid, name, signature, rel_path)
    VALUES (new.id, new.name, new.signature, new.rel_path);
END;

CREATE TABLE IF NOT EXISTS workspaces (
    worktree_key TEXT PRIMARY KEY,
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    path TEXT NOT NULL,
    branch TEXT NOT NULL DEFAULT '',
    head_sha TEXT NOT NULL DEFAULT '',
    is_main INTEGER NOT NULL DEFAULT 0,
    is_detached INTEGER NOT NULL DEFAULT 0,
    is_dirty INTEGER NOT NULL DEFAULT 0,
    dirty_count INTEGER NOT NULL DEFAULT 0,
    source TEXT NOT NULL DEFAULT 'git',
    orca_id TEXT NOT NULL DEFAULT '',
    orca_name TEXT NOT NULL DEFAULT '',
    orca_host TEXT NOT NULL DEFAULT '',
    orca_status TEXT NOT NULL DEFAULT '',
    updated_at REAL NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_workspaces_repo ON workspaces(repo_key);
CREATE INDEX IF NOT EXISTS idx_workspaces_branch ON workspaces(repo_key, branch);

CREATE TABLE IF NOT EXISTS prs (
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    number INTEGER NOT NULL,
    title TEXT NOT NULL,
    head_branch TEXT NOT NULL DEFAULT '',
    base_branch TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT 'OPEN',
    is_draft INTEGER NOT NULL DEFAULT 0,
    merge_state TEXT NOT NULL DEFAULT '',
    review_decision TEXT NOT NULL DEFAULT '',
    checks_summary TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT '',
    synced_at REAL NOT NULL DEFAULT 0,
    PRIMARY KEY (repo_key, number)
);
CREATE INDEX IF NOT EXISTS idx_prs_branch ON prs(repo_key, head_branch);

CREATE TABLE IF NOT EXISTS project_state (
    repo_key TEXT NOT NULL REFERENCES repos(repo_key) ON DELETE CASCADE,
    worktree_key TEXT NOT NULL DEFAULT '',
    state_key TEXT NOT NULL,
    source_kind TEXT NOT NULL,
    source_path TEXT NOT NULL,
    product TEXT NOT NULL DEFAULT '',
    active_sprint INTEGER,
    passed_slices INTEGER NOT NULL DEFAULT 0,
    active_slices INTEGER NOT NULL DEFAULT 0,
    total_slices INTEGER NOT NULL DEFAULT 0,
    deferred_count INTEGER NOT NULL DEFAULT 0,
    pending_inventory INTEGER NOT NULL DEFAULT 0,
    sme_gate_blocked INTEGER NOT NULL DEFAULT 0,
    last_exit_code INTEGER,
    last_exit_reason TEXT NOT NULL DEFAULT '',
    updated_at REAL NOT NULL DEFAULT 0,
    PRIMARY KEY (repo_key, worktree_key, state_key)
);
CREATE INDEX IF NOT EXISTS idx_project_state_repo ON project_state(repo_key);
"#;

struct RegexSet {
    js_func: Regex,
    js_class: Regex,
    js_iface: Regex,
    js_type: Regex,
    js_enum: Regex,
    js_arrow: Regex,
    rs_fn: Regex,
    rs_struct: Regex,
    rs_enum: Regex,
    rs_trait: Regex,
    rs_impl: Regex,
    rs_type: Regex,
    go_func: Regex,
    go_type: Regex,
    clan_type: Regex,
    clan_func: Regex,
    md_fence: Regex,
    md_heading: Regex,
    remote_slug: Regex,
    ws_run: Regex,
    py_class: Regex,
    py_def: Regex,
}

fn regexes() -> &'static RegexSet {
    static RE: OnceLock<RegexSet> = OnceLock::new();
    RE.get_or_init(|| RegexSet {
        js_func: Regex::new(r"^\s*(?:export\s+(?:default\s+)?)?(?:async\s+)?function\s*\*?\s+([A-Za-z_$][\w$]*)\s*(?:<[^>{]*>)?\s*\([^)]*\)").expect("valid regex"),
        js_class: Regex::new(r"^\s*(?:export\s+(?:default\s+)?)?(?:abstract\s+)?class\s+([A-Za-z_$][\w$]*)").expect("valid regex"),
        js_iface: Regex::new(r"^\s*(?:export\s+)?interface\s+([A-Za-z_$][\w$]*)").expect("valid regex"),
        js_type: Regex::new(r"^\s*(?:export\s+)?type\s+([A-Za-z_$][\w$]*)\s*(?:<[^>]*>)?\s*=").expect("valid regex"),
        js_enum: Regex::new(r"^\s*(?:export\s+)?(?:const\s+)?enum\s+([A-Za-z_$][\w$]*)").expect("valid regex"),
        js_arrow: Regex::new(r"^\s*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]{1,60})?=\s*(?:async\s*)?(?:\([^)]*\)|[A-Za-z_$][\w$]*)\s*=>").expect("valid regex"),
        rs_fn: Regex::new(r#"^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(?:unsafe\s+)?(?:const\s+)?(?:extern\s+"[^"]*"\s+)?fn\s+([A-Za-z_]\w*)"#).expect("valid regex"),
        rs_struct: Regex::new(r"^\s*(?:pub(?:\([^)]*\))?\s+)?struct\s+([A-Za-z_]\w*)").expect("valid regex"),
        rs_enum: Regex::new(r"^\s*(?:pub(?:\([^)]*\))?\s+)?enum\s+([A-Za-z_]\w*)").expect("valid regex"),
        rs_trait: Regex::new(r"^\s*(?:pub(?:\([^)]*\))?\s+)?(?:unsafe\s+)?trait\s+([A-Za-z_]\w*)").expect("valid regex"),
        rs_impl: Regex::new(r"^\s*(?:unsafe\s+)?impl(?:<[^>]*>)?\s+([A-Za-z_][\w:<>,\s]*?)(?:\s+where\b|\s*\{|$)").expect("valid regex"),
        rs_type: Regex::new(r"^\s*(?:pub(?:\([^)]*\))?\s+)?type\s+([A-Za-z_]\w*)\b").expect("valid regex"),
        go_func: Regex::new(r"^func\s+(?:\(([^)]*)\)\s+)?([A-Za-z_]\w*)\s*\(").expect("valid regex"),
        go_type: Regex::new(r"^type\s+([A-Za-z_]\w*)\s+(struct|interface|\S+)").expect("valid regex"),
        clan_type: Regex::new(r"^\s*(?:(?:public|private|protected|internal|static|final|abstract|sealed|partial|readonly|export)\s+)*(class|struct|interface|enum|record)\s+([A-Za-z_]\w*)").expect("valid regex"),
        clan_func: Regex::new(r"^\s*(?:(?:public|private|protected|internal|static|virtual|override|async|inline|extern|constexpr|const|final|synchronized|abstract|native|unsafe)\s+)*(?:[\w:<>\[\],*&~]+\s+)+([A-Za-z_~]\w*)\s*\([^;{}]*\)\s*(?:const\s*)?(?:noexcept\s*)?(?:override\s*)?(?:throws\s+[\w.,\s]+)?(?:\{|=>|$)").expect("valid regex"),
        md_fence: Regex::new(r"^\s*(`{3,}|~{3,})").expect("valid regex"),
        md_heading: Regex::new(r"^(#{1,2})\s+(.+?)\s*#*\s*$").expect("valid regex"),
        remote_slug: Regex::new(r"(?i)(?:github\.com[:/]|[:/])([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+?)(?:\.git)?/?$").expect("valid regex"),
        ws_run: Regex::new(r"\s+").expect("valid regex"),
        py_class: Regex::new(r"^(\s*)class\s+([A-Za-z_]\w*)\s*(?:\(([^)]*)\))?\s*:").expect("valid regex"),
        py_def: Regex::new(r"^(\s*)(async\s+)?def\s+([A-Za-z_]\w*)\s*\(([^)]*)\)\s*(?:->\s*([^:#]+?))?\s*:").expect("valid regex"),
    })
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct RepoInfo {
    pub repo_key: String,
    pub name: String,
    pub checkout_root: PathBuf,
    pub worktree_key: String,
    pub main_checkout: PathBuf,
    pub common_dir: PathBuf,
    pub remote_url: String,
    pub remote_slug: String,
    pub current_branch: String,
    pub default_branch: String,
}

#[derive(Debug, Clone, Serialize)]
pub struct FileStats {
    pub files_indexed: usize,
    pub files_skipped: usize,
    pub files_filtered: usize,
    pub files_removed: usize,
    pub total_files: usize,
    pub total_symbols: usize,
}

#[derive(Debug, Clone, Serialize)]
pub struct SyncStats {
    pub repo: String,
    pub repo_key: String,
    pub checkout: String,
    pub main_checkout: String,
    pub branch: String,
    pub files_indexed: usize,
    pub files_skipped: usize,
    pub files_filtered: usize,
    pub files_removed: usize,
    pub total_files: usize,
    pub total_symbols: usize,
    pub workspaces_count: usize,
    pub orca_used: bool,
    pub prs_count: usize,
    pub prs_cached: bool,
    pub project_states: usize,
    pub elapsed_ms: f64,
}

#[derive(Debug, Clone)]
struct WorktreeRow {
    worktree_key: String,
    path: String,
    raw_path: PathBuf,
    branch: String,
    head_sha: String,
    is_main: i64,
    is_detached: i64,
    is_dirty: i64,
    dirty_count: i64,
    source: String,
    orca_id: String,
    orca_name: String,
    orca_host: String,
    orca_status: String,
}

#[derive(Debug, Clone)]
struct OrcaWorktree {
    raw_path: PathBuf,
    worktree_key: String,
    path: String,
    branch: String,
    repo_path: String,
    orca_id: String,
    orca_name: String,
    orca_host: String,
    orca_status: String,
    is_dirty: i64,
}

#[derive(Debug, Clone)]
struct ProjectStateRecord {
    state_key: String,
    source_kind: String,
    source_path: String,
    product: String,
    active_sprint: Option<i64>,
    passed_slices: i64,
    active_slices: i64,
    total_slices: i64,
    deferred_count: i64,
    pending_inventory: i64,
    sme_gate_blocked: i64,
    last_exit_code: Option<i64>,
    last_exit_reason: String,
}

#[derive(Debug, Clone, Serialize)]
struct QueryHit {
    rel_path: String,
    line: i64,
    kind: String,
    name: String,
    signature: String,
    repo_name: String,
}

fn now_f64() -> f64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs_f64())
        .unwrap_or(0.0)
}

fn file_mtime_ns(meta: &fs::Metadata) -> i64 {
    meta.modified()
        .ok()
        .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
        .map(|d| d.as_nanos() as i64)
        .unwrap_or(0)
}

fn file_mtime_f64(path: &Path) -> f64 {
    fs::metadata(path)
        .ok()
        .and_then(|m| m.modified().ok())
        .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
        .map(|d| d.as_secs_f64())
        .unwrap_or(0.0)
}

pub fn normalize_path_key(path: &Path) -> String {
    let key = norm_compare_key(path);
    if key.is_empty() {
        "/".to_string()
    } else {
        key
    }
}

pub fn display_path(path: &Path) -> String {
    real_path(path).to_string_lossy().replace('\\', "/")
}

pub fn cap_sig(text: &str, limit: usize) -> String {
    let clean = regexes().ws_run.replace_all(text, " ").trim().to_string();
    let chars: Vec<char> = clean.chars().collect();
    if chars.len() <= limit {
        return clean;
    }
    if limit <= 3 {
        return chars.into_iter().take(limit).collect();
    }
    let prefix: String = chars.into_iter().take(limit - 3).collect();
    format!("{}...", prefix.trim_end())
}

pub fn truncate_utf8(text: &str, max_bytes: usize) -> String {
    if text.len() <= max_bytes {
        return text.to_string();
    }
    if max_bytes == 0 {
        return String::new();
    }
    let suffix = if max_bytes >= 8 { "\n..." } else { "..." };
    if max_bytes <= suffix.len() {
        let mut end = max_bytes;
        while end > 0 && !text.is_char_boundary(end) {
            end -= 1;
        }
        return text[..end].to_string();
    }
    let target = max_bytes - suffix.len();
    let mut end = target.min(text.len());
    while end > 0 && !text.is_char_boundary(end) {
        end -= 1;
    }
    let mut decoded = text[..end].trim_end().to_string();
    let mut result = format!("{decoded}{suffix}");
    while result.len() > max_bytes && !decoded.is_empty() {
        decoded.pop();
        result = format!("{decoded}{suffix}");
    }
    result
}

pub fn db_disk_bytes(db_path: &Path) -> u64 {
    let base = db_path.to_string_lossy();
    let mut total = 0u64;
    for suffix in ["", "-wal", "-shm"] {
        let cand = PathBuf::from(format!("{base}{suffix}"));
        if let Ok(meta) = fs::metadata(&cand) {
            total += meta.len();
        }
    }
    total
}

pub fn global_db_path() -> PathBuf {
    home_dir()
        .join(".cache")
        .join("deepmodebot")
        .join("workspace-map.db")
}

pub fn parse_remote_slug(remote_url: &str) -> String {
    let trimmed = remote_url.trim();
    if trimmed.is_empty() {
        return String::new();
    }
    regexes()
        .remote_slug
        .captures(trimmed)
        .and_then(|c| c.get(1))
        .map(|m| m.as_str().to_string())
        .unwrap_or_default()
}

fn read_git_head_branch(git_dir: &Path) -> Option<String> {
    let content = fs::read_to_string(git_dir.join("HEAD")).ok()?;
    let line = content.lines().next()?.trim();
    if let Some(rest) = line.strip_prefix("ref: refs/heads/") {
        Some(rest.trim().to_string())
    } else {
        Some(String::new())
    }
}

fn read_origin_remote_url(common_dir: &Path) -> Option<String> {
    let content = fs::read_to_string(common_dir.join("config")).ok()?;
    let mut in_origin = false;
    let mut has_include = false;
    for raw in content.lines() {
        let line = raw.trim();
        if line.is_empty() || line.starts_with('#') || line.starts_with(';') {
            continue;
        }
        if line.starts_with('[') && line.ends_with(']') {
            let header = line[1..line.len() - 1].trim().to_ascii_lowercase();
            in_origin = header == r#"remote "origin""#;
            if header.starts_with("include") {
                has_include = true;
            }
            continue;
        }
        if in_origin {
            if let Some((k, v)) = line.split_once('=') {
                if k.trim().eq_ignore_ascii_case("url") {
                    return Some(v.trim().to_string());
                }
            }
        }
    }
    if has_include {
        None
    } else {
        Some(String::new())
    }
}

fn read_origin_default_branch(common_dir: &Path) -> String {
    let ref_path = common_dir
        .join("refs")
        .join("remotes")
        .join("origin")
        .join("HEAD");
    let Ok(content) = fs::read_to_string(ref_path) else {
        return String::new();
    };
    let line = content.lines().next().unwrap_or("").trim();
    line.strip_prefix("ref: refs/remotes/origin/")
        .map(|s| s.trim().to_string())
        .unwrap_or_default()
}

fn run_git_bytes(root: &Path, args: &[&str]) -> Option<Vec<u8>> {
    let mut cmd = new_command("git");
    cmd.arg("-C").arg(root).args(args);
    cmd.stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    let output = cmd.output().ok()?;
    if output.status.success() {
        Some(output.stdout)
    } else {
        None
    }
}

fn run_git_text(root: &Path, args: &[&str]) -> CmdResult {
    let root_s = root.to_string_lossy().to_string();
    let mut full = Vec::with_capacity(args.len() + 2);
    full.push("-C");
    full.push(&root_s);
    full.extend_from_slice(args);
    run_cmd_full("git", &full, None, None, None)
}

pub fn resolve_repo(path: &Path) -> Option<RepoInfo> {
    let abs = if path.is_absolute() {
        lexically_normalize(path)
    } else {
        let cwd = env::current_dir().unwrap_or_else(|_| PathBuf::from("."));
        lexically_normalize(&cwd.join(path))
    };
    let mut probe = if abs.is_dir() {
        abs.clone()
    } else {
        abs.parent().map(Path::to_path_buf).unwrap_or(abs)
    };
    while !probe.exists() {
        let Some(p) = probe.parent() else {
            break;
        };
        if p == probe {
            break;
        }
        probe = p.to_path_buf();
    }
    if !probe.is_dir() {
        return None;
    }

    let rev = run_git_text(
        &probe,
        &[
            "rev-parse",
            "--path-format=absolute",
            "--show-toplevel",
            "--git-common-dir",
            "--git-dir",
        ],
    );
    let lines: Vec<String> = rev
        .stdout
        .lines()
        .map(|l| l.trim().to_string())
        .filter(|l| !l.is_empty())
        .collect();
    let (checkout_root, common_dir, git_dir) = if rev.code == 0 && lines.len() >= 3 {
        (
            real_path(Path::new(&lines[0])),
            real_path(Path::new(&lines[1])),
            real_path(Path::new(&lines[2])),
        )
    } else {
        let top = run_git_text(&probe, &["rev-parse", "--show-toplevel"]);
        if top.code != 0 || top.stdout.trim().is_empty() {
            return None;
        }
        let co = real_path(Path::new(top.stdout.trim()));
        let common = run_git_text(&co, &["rev-parse", "--git-common-dir"]);
        if common.code != 0 || common.stdout.trim().is_empty() {
            return None;
        }
        let raw_common = PathBuf::from(common.stdout.trim());
        let cdir = real_path(&if raw_common.is_absolute() {
            raw_common
        } else {
            co.join(raw_common)
        });
        let gdir_res = run_git_text(&co, &["rev-parse", "--git-dir"]);
        let raw_gdir = if gdir_res.code == 0 && !gdir_res.stdout.trim().is_empty() {
            PathBuf::from(gdir_res.stdout.trim())
        } else {
            PathBuf::from(".git")
        };
        let gdir = real_path(&if raw_gdir.is_absolute() {
            raw_gdir
        } else {
            co.join(raw_gdir)
        });
        (co, cdir, gdir)
    };

    let main_checkout = if common_dir
        .file_name()
        .and_then(|n| n.to_str())
        .map(|s| s.eq_ignore_ascii_case(".git"))
        .unwrap_or(false)
    {
        common_dir
            .parent()
            .map(real_path)
            .unwrap_or_else(|| common_dir.clone())
    } else {
        common_dir.clone()
    };

    let repo_key = normalize_path_key(&main_checkout);
    let remote_url = read_origin_remote_url(&common_dir).unwrap_or_else(|| {
        let r = run_git_text(&checkout_root, &["config", "--get", "remote.origin.url"]);
        if r.code == 0 {
            r.stdout.trim().to_string()
        } else {
            String::new()
        }
    });
    let remote_slug = parse_remote_slug(&remote_url);

    let current_branch = read_git_head_branch(&git_dir).unwrap_or_else(|| {
        let b = run_git_text(&checkout_root, &["symbolic-ref", "--short", "HEAD"]);
        if b.code == 0 {
            b.stdout.trim().to_string()
        } else {
            String::new()
        }
    });

    let def_branch = {
        let b = read_origin_default_branch(&common_dir);
        if b.is_empty() {
            current_branch.clone()
        } else {
            b
        }
    };

    let name = if !remote_slug.is_empty() {
        remote_slug.clone()
    } else {
        main_checkout
            .file_name()
            .and_then(|n| n.to_str())
            .filter(|s| !s.is_empty())
            .unwrap_or("repo")
            .to_string()
    };

    Some(RepoInfo {
        repo_key,
        name,
        worktree_key: normalize_path_key(&checkout_root),
        checkout_root,
        main_checkout,
        common_dir,
        remote_url,
        remote_slug,
        current_branch,
        default_branch: def_branch,
    })
}

pub fn resolve_db_path(
    explicit_db: Option<&str>,
    use_global: bool,
    repo_info: Option<&RepoInfo>,
) -> PathBuf {
    if let Some(db) = explicit_db {
        if !db.trim().is_empty() {
            let p = PathBuf::from(db);
            return if p.is_absolute() {
                lexically_normalize(&p)
            } else {
                lexically_normalize(&env::current_dir().unwrap_or_default().join(p))
            };
        }
    }
    if use_global {
        return global_db_path();
    }
    if let Ok(env_db) = env::var("DEEPMODEBOT_MAP_DB") {
        let t = env_db.trim();
        if !t.is_empty() {
            let p = PathBuf::from(t);
            return if p.is_absolute() {
                lexically_normalize(&p)
            } else {
                lexically_normalize(&env::current_dir().unwrap_or_default().join(p))
            };
        }
    }
    if let Some(info) = repo_info {
        return info.main_checkout.join(".scratch").join("workspace-map.db");
    }
    global_db_path()
}

pub fn connect_db(db_path: &Path, readonly: bool) -> Result<Connection, String> {
    if readonly {
        let conn = Connection::open_with_flags(
            db_path,
            OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX,
        )
        .map_err(|e| format!("open readonly db {}: {e}", db_path.display()))?;
        conn.busy_timeout(Duration::from_millis(5000))
            .map_err(|e| format!("configure readonly busy_timeout: {e}"))?;
        conn.execute_batch(&format!(
            "PRAGMA query_only=ON;
             PRAGMA mmap_size={MMAP_SIZE_BYTES};"
        ))
        .map_err(|e| format!("configure readonly db: {e}"))?;
        return Ok(conn);
    }
    if let Some(parent) = db_path.parent() {
        if parent.file_name().and_then(|n| n.to_str()) == Some(".scratch") {
            if let Some(root) = parent.parent() {
                let _ = ensure_scratch_dir(root);
            }
        }
        fs::create_dir_all(parent).map_err(|e| format!("create db dir {}: {e}", parent.display()))?;
    }
    let conn = Connection::open(db_path)
        .map_err(|e| format!("open db {}: {e}", db_path.display()))?;
    // Set busy_timeout BEFORE any PRAGMA (auto_vacuum, journal_mode=WAL) to prevent SQLITE_BUSY storms.
    conn.busy_timeout(Duration::from_millis(5000))
        .map_err(|e| format!("configure busy_timeout: {e}"))?;
    conn.execute_batch(&format!(
        "PRAGMA auto_vacuum=INCREMENTAL;
         PRAGMA journal_mode=WAL;
         PRAGMA synchronous=NORMAL;
         PRAGMA mmap_size={MMAP_SIZE_BYTES};
         PRAGMA foreign_keys=ON;"
    ))
    .map_err(|e| format!("configure db: {e}"))?;

    conn.execute_batch("BEGIN IMMEDIATE")
        .map_err(|e| format!("begin schema transaction: {e}"))?;
    let schema_res = (|| -> Result<(), String> {
        let mut has_files_table = false;
        let mut has_wt_col = false;
        {
            let mut stmt = conn
                .prepare("PRAGMA table_info(files)")
                .map_err(|e| e.to_string())?;
            let rows = stmt
                .query_map([], |r| r.get::<_, String>(1))
                .map_err(|e| e.to_string())?;
            for col in rows.flatten() {
                has_files_table = true;
                if col == "worktree_key" {
                    has_wt_col = true;
                }
            }
        }
        if has_files_table && !has_wt_col {
            conn.execute_batch(
                "DROP TRIGGER IF EXISTS symbols_ai;
                 DROP TRIGGER IF EXISTS symbols_ad;
                 DROP TRIGGER IF EXISTS symbols_au;
                 DROP TABLE IF EXISTS symbols_fts;
                 DROP TABLE IF EXISTS symbols;
                 DROP TABLE IF EXISTS files;",
            )
            .map_err(|e| format!("migrate schema: {e}"))?;
        }
        conn.execute_batch(SCHEMA_SQL)
            .map_err(|e| format!("init schema: {e}"))?;
        conn.execute(
            "INSERT OR REPLACE INTO meta(key, value) VALUES('schema_version', ?1)",
            params![SCHEMA_VERSION.to_string()],
        )
        .map_err(|e| format!("write schema_version: {e}"))?;
        Ok(())
    })();
    match schema_res {
        Ok(()) => conn
            .execute_batch("COMMIT")
            .map_err(|e| format!("commit schema transaction: {e}"))?,
        Err(e) => {
            let _ = conn.execute_batch("ROLLBACK");
            return Err(e);
        }
    }
    Ok(conn)
}

pub fn should_skip_relpath(rel_path: &str) -> bool {
    let mut norm = rel_path.replace('\\', "/");
    while let Some(rest) = norm.strip_prefix("./") {
        norm = rest.to_string();
    }
    let norm = norm.trim_start_matches('/');
    if norm.is_empty() {
        return true;
    }
    let parts: Vec<String> = norm.split('/').map(|p| p.to_ascii_lowercase()).collect();
    if parts.len() > 1
        && parts[..parts.len() - 1]
            .iter()
            .any(|part| SKIP_DIR_PARTS.contains(&part.as_str()))
    {
        return true;
    }
    let base = parts.last().map(|s| s.as_str()).unwrap_or("");
    if LOCKFILE_NAMES.contains(&base) {
        return true;
    }
    if SKIP_SUFFIXES.iter().any(|suf| base.ends_with(suf)) {
        return true;
    }
    if let Some(dot) = base.rfind('.') {
        let ext = &base[dot..];
        if BINARY_MEDIA_EXTS.contains(&ext) {
            return true;
        }
    }
    false
}

pub fn detect_lang(rel_path: &str) -> &'static str {
    let base = rel_path
        .rsplit(['/', '\\'])
        .next()
        .unwrap_or(rel_path)
        .to_ascii_lowercase();
    match base.as_str() {
        "makefile" => return "makefile",
        "justfile" => return "justfile",
        "dockerfile" => return "dockerfile",
        _ => {}
    }
    let ext = base.rfind('.').map(|i| &base[i..]).unwrap_or("");
    match ext {
        ".py" | ".pyi" => "python",
        ".ts" | ".tsx" | ".mts" | ".cts" => "typescript",
        ".js" | ".jsx" | ".mjs" | ".cjs" => "javascript",
        ".rs" => "rust",
        ".go" => "go",
        ".cs" => "csharp",
        ".java" => "java",
        ".cpp" | ".cc" | ".cxx" | ".hpp" | ".hh" => "cpp",
        ".c" | ".h" => "c",
        ".md" | ".mdx" => "markdown",
        ".json" => "json",
        ".toml" => "toml",
        ".yaml" | ".yml" => "yaml",
        ".sh" | ".bash" => "shell",
        ".ps1" => "powershell",
        ".html" => "html",
        ".css" => "css",
        ".sql" => "sql",
        _ => "text",
    }
}

pub fn classify_role(rel_path: &str) -> &'static str {
    let norm = rel_path.replace('\\', "/").to_ascii_lowercase();
    let parts: Vec<&str> = norm.split('/').collect();
    let base = *parts.last().unwrap_or(&"");
    if base == "skill.md" {
        if parts.len() >= 2 && parts[parts.len() - 2].starts_with("verify-") {
            return "verify-skill";
        }
        return "skill";
    }
    if base.ends_with("-manifest.json")
        && (norm.starts_with("docs/specs/") || norm.starts_with(".scratch/goals/"))
    {
        return "manifest";
    }
    let in_test_dir = parts.len() > 1
        && parts[..parts.len() - 1]
            .iter()
            .any(|p| matches!(*p, "tests" | "test" | "__tests__"));
    let is_test_name = base.starts_with("test_")
        || [
            "_test.py", "_test.go", "_test.rs", ".test.ts", ".test.js", ".test.tsx", ".spec.ts",
            ".spec.js",
        ]
        .iter()
        .any(|suf| base.ends_with(suf));
    if in_test_dir || is_test_name {
        return "test";
    }
    if TOP_DOC_NAMES.contains(&base)
        || (parts.len() == 1 && base.ends_with(".md"))
        || (parts[0] == "docs" && base.ends_with(".md"))
    {
        return "doc";
    }
    if ENTRYPOINT_NAMES.contains(&base)
        || (matches!(parts[0], "bin" | "cmd" | "scripts") && !base.ends_with(".md"))
    {
        return "entrypoint";
    }
    if [".json", ".toml", ".yaml", ".yml", ".ini", ".cfg"]
        .iter()
        .any(|suf| base.ends_with(suf))
        || norm.starts_with(".github/workflows/")
    {
        return "config";
    }
    "source"
}

fn indent_cols(ws: &str) -> usize {
    ws.chars().map(|c| if c == '\t' { 4 } else { 1 }).sum()
}

fn extract_python_symbols(text: &str) -> Vec<(String, &'static str, i64, String)> {
    let re = regexes();
    let mut out = Vec::new();
    let mut class_stack: Vec<(usize, String)> = Vec::new();
    let mut in_triple: Option<&'static str> = None;

    for (idx, line) in text.lines().enumerate() {
        let lineno = (idx + 1) as i64;
        let trimmed = line.trim();
        if let Some(delim) = in_triple {
            if trimmed.contains(delim) {
                let count = line.matches(delim).count();
                if count % 2 == 1 {
                    in_triple = None;
                }
            }
            continue;
        }
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }
        // Track triple-quoted multi-line strings on non-def lines
        if trimmed.starts_with("\"\"\"") || trimmed.starts_with("'''") {
            let delim = if trimmed.starts_with("\"\"\"") {
                "\"\"\""
            } else {
                "'''"
            };
            if line.matches(delim).count() % 2 == 1 {
                in_triple = Some(delim);
            }
            continue;
        }

        if let Some(caps) = re.py_class.captures(line) {
            let ind = indent_cols(caps.get(1).map(|m| m.as_str()).unwrap_or(""));
            while class_stack.last().is_some_and(|(ci, _)| *ci >= ind) {
                class_stack.pop();
            }
            let cname = caps.get(2).map(|m| m.as_str()).unwrap_or("");
            let bases = caps
                .get(3)
                .map(|m| m.as_str().trim())
                .filter(|s| !s.is_empty());
            let full_name = if let Some((_, parent)) = class_stack.last() {
                format!("{parent}.{cname}")
            } else {
                cname.to_string()
            };
            let sig = if let Some(b) = bases {
                cap_sig(&format!("class {full_name}({b})"), MAX_SIGNATURE_CHARS)
            } else {
                cap_sig(&format!("class {full_name}"), MAX_SIGNATURE_CHARS)
            };
            out.push((full_name.clone(), "class", lineno, sig));
            class_stack.push((ind, full_name));
            continue;
        }

        if let Some(caps) = re.py_def.captures(line) {
            let ind = indent_cols(caps.get(1).map(|m| m.as_str()).unwrap_or(""));
            while class_stack.last().is_some_and(|(ci, _)| *ci >= ind) {
                class_stack.pop();
            }
            let is_async = caps.get(2).is_some();
            let fname = caps.get(3).map(|m| m.as_str()).unwrap_or("");
            let args = caps.get(4).map(|m| m.as_str().trim()).unwrap_or("");
            let ret = caps
                .get(5)
                .map(|m| format!(" -> {}", m.as_str().trim()))
                .unwrap_or_default();
            let prefix = if is_async { "async def" } else { "def" };
            let (full_name, kind) = if let Some((_, parent)) = class_stack.last() {
                (format!("{parent}.{fname}"), "method")
            } else {
                (fname.to_string(), "function")
            };
            let sig = cap_sig(
                &format!("{prefix} {full_name}({args}){ret}"),
                MAX_SIGNATURE_CHARS,
            );
            out.push((full_name, kind, lineno, sig));
            continue;
        }

        // Pop class scope if a top-level / dedented statement occurs (non-decorator)
        if !trimmed.starts_with('@') {
            let ws_len = line.len() - line.trim_start().len();
            let ind = indent_cols(&line[..ws_len]);
            while class_stack.last().is_some_and(|(ci, _)| *ci >= ind) {
                class_stack.pop();
            }
        }
    }
    out
}

fn extract_js_ts_symbols(text: &str) -> Vec<(String, &'static str, i64, String)> {
    let re = regexes();
    let mut out = Vec::new();
    let matchers: &[(&Regex, &str)] = &[
        (&re.js_func, "function"),
        (&re.js_class, "class"),
        (&re.js_iface, "interface"),
        (&re.js_type, "type"),
        (&re.js_enum, "enum"),
        (&re.js_arrow, "function"),
    ];
    for (idx, line) in text.lines().enumerate() {
        let stripped = line.trim_start();
        if stripped.is_empty()
            || stripped.starts_with("//")
            || stripped.starts_with("/*")
            || stripped.starts_with('*')
        {
            continue;
        }
        for (rx, kind) in matchers {
            if let Some(caps) = rx.captures(line) {
                let name = caps.get(1).map(|m| m.as_str()).unwrap_or("").to_string();
                let sig_raw = stripped.split('{').next().unwrap_or(stripped).trim_end();
                out.push((name, *kind, (idx + 1) as i64, cap_sig(sig_raw, MAX_SIGNATURE_CHARS)));
                break;
            }
        }
    }
    out
}

fn extract_rust_symbols(text: &str) -> Vec<(String, &'static str, i64, String)> {
    let re = regexes();
    let mut out = Vec::new();
    let matchers: &[(&Regex, &str)] = &[
        (&re.rs_fn, "function"),
        (&re.rs_struct, "struct"),
        (&re.rs_enum, "enum"),
        (&re.rs_trait, "trait"),
        (&re.rs_impl, "impl"),
        (&re.rs_type, "type"),
    ];
    for (idx, line) in text.lines().enumerate() {
        let stripped = line.trim_start();
        if stripped.is_empty()
            || stripped.starts_with("//")
            || stripped.starts_with("/*")
            || stripped.starts_with('*')
            || stripped.starts_with("#[")
        {
            continue;
        }
        for (rx, kind) in matchers {
            if let Some(caps) = rx.captures(line) {
                let raw_name = caps.get(1).map(|m| m.as_str()).unwrap_or("");
                let name = re.ws_run.replace_all(raw_name, " ").trim().to_string();
                let sig_raw = stripped
                    .split('{')
                    .next()
                    .unwrap_or(stripped)
                    .trim_end_matches([';', ' ']);
                out.push((name, *kind, (idx + 1) as i64, cap_sig(sig_raw, MAX_SIGNATURE_CHARS)));
                break;
            }
        }
    }
    out
}

fn extract_go_symbols(text: &str) -> Vec<(String, &'static str, i64, String)> {
    let re = regexes();
    let mut out = Vec::new();
    for (idx, line) in text.lines().enumerate() {
        let stripped = line.trim_start();
        if stripped.is_empty()
            || stripped.starts_with("//")
            || stripped.starts_with("/*")
            || stripped.starts_with('*')
        {
            continue;
        }
        if let Some(caps) = re.go_func.captures(line) {
            let recv = caps.get(1);
            let name = caps.get(2).map(|m| m.as_str()).unwrap_or("").to_string();
            let kind = if recv.is_some() { "method" } else { "function" };
            let sig_raw = stripped.split('{').next().unwrap_or(stripped).trim_end();
            out.push((name, kind, (idx + 1) as i64, cap_sig(sig_raw, MAX_SIGNATURE_CHARS)));
            continue;
        }
        if let Some(caps) = re.go_type.captures(line) {
            let name = caps.get(1).map(|m| m.as_str()).unwrap_or("").to_string();
            let target = caps.get(2).map(|m| m.as_str()).unwrap_or("");
            let kind = match target {
                "struct" => "struct",
                "interface" => "interface",
                _ => "type",
            };
            let sig_raw = stripped.split('{').next().unwrap_or(stripped).trim_end();
            out.push((name, kind, (idx + 1) as i64, cap_sig(sig_raw, MAX_SIGNATURE_CHARS)));
        }
    }
    out
}

fn extract_clan_symbols(text: &str) -> Vec<(String, &'static str, i64, String)> {
    let re = regexes();
    let mut out = Vec::new();
    for (idx, line) in text.lines().enumerate() {
        let stripped = line.trim_start();
        if stripped.is_empty()
            || stripped.starts_with("//")
            || stripped.starts_with("/*")
            || stripped.starts_with('*')
            || stripped.starts_with('#')
        {
            continue;
        }
        if let Some(caps) = re.clan_type.captures(line) {
            let kind_str = caps.get(1).map(|m| m.as_str()).unwrap_or("class");
            let kind: &'static str = match kind_str {
                "struct" => "struct",
                "interface" => "interface",
                "enum" => "enum",
                "record" => "record",
                _ => "class",
            };
            let name = caps.get(2).map(|m| m.as_str()).unwrap_or("").to_string();
            let sig_raw = stripped.split('{').next().unwrap_or(stripped).trim_end();
            out.push((name, kind, (idx + 1) as i64, cap_sig(sig_raw, MAX_SIGNATURE_CHARS)));
            continue;
        }
        if let Some(caps) = re.clan_func.captures(line) {
            let name = caps.get(1).map(|m| m.as_str()).unwrap_or("");
            if CLAN_CONTROL_KW.contains(&name.to_ascii_lowercase().as_str()) {
                continue;
            }
            let sig_raw = stripped
                .split('{')
                .next()
                .unwrap_or(stripped)
                .split("=>")
                .next()
                .unwrap_or(stripped)
                .trim_end();
            out.push((
                name.to_string(),
                "function",
                (idx + 1) as i64,
                cap_sig(sig_raw, MAX_SIGNATURE_CHARS),
            ));
        }
    }
    out
}

fn extract_markdown_symbols(text: &str) -> Vec<(String, &'static str, i64, String)> {
    let re = regexes();
    let mut out = Vec::new();
    let mut fence_char: Option<char> = None;
    let mut fence_len = 0usize;
    for (idx, line) in text.lines().enumerate() {
        if let Some(caps) = re.md_fence.captures(line) {
            let marker = caps.get(1).map(|m| m.as_str()).unwrap_or("");
            let ch = marker.chars().next();
            match fence_char {
                None => {
                    fence_char = ch;
                    fence_len = marker.len();
                }
                Some(fc) if Some(fc) == ch && marker.len() >= fence_len => {
                    fence_char = None;
                    fence_len = 0;
                }
                _ => {}
            }
            continue;
        }
        if fence_char.is_some() {
            continue;
        }
        if let Some(caps) = re.md_heading.captures(line) {
            let hashes = caps.get(1).map(|m| m.as_str()).unwrap_or("#");
            let title = caps.get(2).map(|m| m.as_str().trim()).unwrap_or("");
            out.push((
                cap_sig(title, 80),
                "heading",
                (idx + 1) as i64,
                cap_sig(&format!("{hashes} {title}"), MAX_SIGNATURE_CHARS),
            ));
        }
    }
    out
}

pub fn extract_symbols(lang: &str, text: &str) -> Vec<(String, &'static str, i64, String)> {
    match lang {
        "python" => extract_python_symbols(text),
        "typescript" | "javascript" => extract_js_ts_symbols(text),
        "rust" => extract_rust_symbols(text),
        "go" => extract_go_symbols(text),
        "csharp" | "java" | "cpp" | "c" => extract_clan_symbols(text),
        "markdown" => extract_markdown_symbols(text),
        _ => Vec::new(),
    }
}

fn list_tracked_blobs(checkout_root: &Path) -> Vec<(String, String)> {
    let Some(raw) = run_git_bytes(checkout_root, &["ls-files", "-s", "-z"]) else {
        let fallback = run_git_bytes(checkout_root, &["ls-files", "-z"]).unwrap_or_default();
        return fallback
            .split(|b| *b == 0)
            .filter(|s| !s.is_empty())
            .map(|s| (String::from_utf8_lossy(s).replace('\\', "/"), String::new()))
            .collect();
    };
    let mut dirty = HashSet::new();
    if let Some(d_raw) = run_git_bytes(checkout_root, &["diff", "--name-only", "-z"]) {
        for item in d_raw.split(|b| *b == 0) {
            if !item.is_empty() {
                dirty.insert(String::from_utf8_lossy(item).replace('\\', "/"));
            }
        }
    }
    let mut ordered = Vec::new();
    let mut seen_idx: HashMap<String, usize> = HashMap::new();
    for entry in raw.split(|b| *b == 0) {
        if entry.is_empty() {
            continue;
        }
        let Some(tab) = entry.iter().position(|b| *b == b'\t') else {
            continue;
        };
        let meta = String::from_utf8_lossy(&entry[..tab]);
        let parts: Vec<&str> = meta.split_whitespace().collect();
        let blob_sha = if parts.len() >= 2 {
            parts[1].to_string()
        } else {
            String::new()
        };
        let rel_path = String::from_utf8_lossy(&entry[tab + 1..]).replace('\\', "/");
        let clean_sha = if dirty.contains(&rel_path) {
            String::new()
        } else {
            blob_sha
        };
        if let Some(&idx) = seen_idx.get(&rel_path) {
            ordered[idx] = (rel_path, clean_sha);
        } else {
            seen_idx.insert(rel_path.clone(), ordered.len());
            ordered.push((rel_path, clean_sha));
        }
    }
    ordered
}

fn active_view_counts(conn: &Connection, repo_key: &str, wt_key: &str) -> Result<(usize, usize), String> {
    let is_main = wt_key.is_empty() || wt_key == repo_key;
    if is_main {
        let total_files: i64 = conn
            .query_row(
                "SELECT COUNT(*) FROM files WHERE repo_key = ?1 AND worktree_key = ''",
                params![repo_key],
                |r| r.get(0),
            )
            .map_err(|e| e.to_string())?;
        let total_symbols: i64 = conn
            .query_row(
                "SELECT COUNT(*) FROM symbols WHERE repo_key = ?1 AND worktree_key = ''",
                params![repo_key],
                |r| r.get(0),
            )
            .map_err(|e| e.to_string())?;
        return Ok((total_files as usize, total_symbols as usize));
    }
    let total_files: i64 = conn
        .query_row(
            "SELECT COUNT(*) FROM files f
             WHERE f.repo_key = ?1
               AND (f.worktree_key = ?2 OR (
                   f.worktree_key = ''
                   AND NOT EXISTS (
                       SELECT 1 FROM files ov
                       WHERE ov.repo_key = f.repo_key AND ov.worktree_key = ?2 AND ov.rel_path = f.rel_path
                   )
                   AND NOT EXISTS (
                       SELECT 1 FROM worktree_deleted wd
                       WHERE wd.repo_key = f.repo_key AND wd.worktree_key = ?2 AND wd.rel_path = f.rel_path
                   )
               ))",
            params![repo_key, wt_key],
            |r| r.get(0),
        )
        .map_err(|e| e.to_string())?;
    let total_symbols: i64 = conn
        .query_row(
            "SELECT COUNT(*) FROM symbols s
             WHERE s.repo_key = ?1
               AND (s.worktree_key = ?2 OR (
                   s.worktree_key = ''
                   AND NOT EXISTS (
                       SELECT 1 FROM files ov
                       WHERE ov.repo_key = s.repo_key AND ov.worktree_key = ?2 AND ov.rel_path = s.rel_path
                   )
                   AND NOT EXISTS (
                       SELECT 1 FROM worktree_deleted wd
                       WHERE wd.repo_key = s.repo_key AND wd.worktree_key = ?2 AND wd.rel_path = s.rel_path
                   )
               ))",
            params![repo_key, wt_key],
            |r| r.get(0),
        )
        .map_err(|e| e.to_string())?;
    Ok((total_files as usize, total_symbols as usize))
}

struct FileSyncPlan {
    is_main: bool,
    target_wt: String,
    files_indexed: usize,
    files_skipped: usize,
    files_filtered: usize,
    file_updates: Vec<(i64, i64, &'static str, &'static str, String, i64)>,
    delete_sym_ids: Vec<i64>,
    pending_existing_syms: Vec<(i64, String, String, String, String, &'static str, i64, String)>,
    file_inserts: Vec<(String, String, String, i64, i64, &'static str, &'static str, String)>,
    pending_new_syms: Vec<(String, Vec<(String, &'static str, i64, String)>)>,
    removed_ids: Vec<i64>,
    worktree_deleted_paths: Vec<String>,
}

fn prepare_files_and_symbols(conn: &Connection, repo_info: &RepoInfo) -> Result<FileSyncPlan, String> {
    let repo_key = &repo_info.repo_key;
    let wt_key = &repo_info.worktree_key;
    let is_main = wt_key == repo_key;
    let target_wt = if is_main { "" } else { wt_key.as_str() };
    let tracked = list_tracked_blobs(&repo_info.checkout_root);

    let mut baseline: HashMap<String, (i64, i64, i64, String)> = HashMap::new();
    {
        let mut stmt = conn
            .prepare("SELECT id, rel_path, mtime_ns, size, blob_sha FROM files WHERE repo_key = ?1 AND worktree_key = ''")
            .map_err(|e| e.to_string())?;
        let rows = stmt
            .query_map(params![repo_key], |r| {
                Ok((
                    r.get::<_, String>(1)?,
                    (r.get::<_, i64>(0)?, r.get::<_, i64>(2)?, r.get::<_, i64>(3)?, r.get::<_, String>(4)?),
                ))
            })
            .map_err(|e| e.to_string())?;
        for row in rows.flatten() {
            baseline.insert(row.0, row.1);
        }
    }

    let wt_existing: HashMap<String, (i64, i64, i64, String)> = if is_main {
        HashMap::new()
    } else {
        let mut map = HashMap::new();
        let mut stmt = conn
            .prepare("SELECT id, rel_path, mtime_ns, size, blob_sha FROM files WHERE repo_key = ?1 AND worktree_key = ?2")
            .map_err(|e| e.to_string())?;
        let rows = stmt
            .query_map(params![repo_key, target_wt], |r| {
                Ok((
                    r.get::<_, String>(1)?,
                    (r.get::<_, i64>(0)?, r.get::<_, i64>(2)?, r.get::<_, i64>(3)?, r.get::<_, String>(4)?),
                ))
            })
            .map_err(|e| e.to_string())?;
        for row in rows.flatten() {
            map.insert(row.0, row.1);
        }
        map
    };
    let existing: &HashMap<String, (i64, i64, i64, String)> = if is_main {
        &baseline
    } else {
        &wt_existing
    };

    let mut seen_target = HashSet::new();
    let mut seen_all_tracked = HashSet::new();
    let mut files_indexed = 0usize;
    let mut files_skipped = 0usize;
    let mut files_filtered = 0usize;

    let mut file_updates: Vec<(i64, i64, &'static str, &'static str, String, i64)> = Vec::new();
    let mut delete_sym_ids: Vec<i64> = Vec::new();
    let mut pending_existing_syms: Vec<(i64, String, String, String, String, &'static str, i64, String)> =
        Vec::new();
    let mut file_inserts: Vec<(String, String, String, i64, i64, &'static str, &'static str, String)> =
        Vec::new();
    let mut pending_new_syms: Vec<(String, Vec<(String, &'static str, i64, String)>)> = Vec::new();

    for (rel_path, blob_sha) in tracked {
        if should_skip_relpath(&rel_path) {
            files_filtered += 1;
            continue;
        }
        // Fast path: when git reports an unmodified clean blob SHA matching our indexed row,
        // skip redundant fs::metadata() syscalls and file reads completely.
        if !blob_sha.is_empty() {
            if !is_main {
                if let Some(base_row) = baseline.get(&rel_path) {
                    if !base_row.3.is_empty() && base_row.3 == blob_sha {
                        seen_all_tracked.insert(rel_path);
                        files_skipped += 1;
                        continue;
                    }
                }
            }
            if let Some(prev) = existing.get(&rel_path) {
                if !prev.3.is_empty() && prev.3 == blob_sha {
                    seen_all_tracked.insert(rel_path.clone());
                    seen_target.insert(rel_path);
                    files_skipped += 1;
                    continue;
                }
            }
        }

        let abs_path = repo_info.checkout_root.join(&rel_path);
        let Ok(meta) = fs::metadata(&abs_path) else {
            continue;
        };
        if !meta.is_file() {
            continue;
        }
        if meta.len() > MAX_FILE_BYTES {
            files_filtered += 1;
            continue;
        }
        seen_all_tracked.insert(rel_path.clone());

        let mtime = file_mtime_ns(&meta);
        let size = meta.len() as i64;
        if let Some(prev) = existing.get(&rel_path) {
            if prev.1 == mtime && prev.2 == size && prev.3 == blob_sha {
                seen_target.insert(rel_path);
                files_skipped += 1;
                continue;
            }
        }

        let Ok(raw) = fs::read(&abs_path) else {
            continue;
        };
        if raw.len() as u64 > MAX_FILE_BYTES || raw.iter().take(8192).any(|b| *b == 0) {
            files_filtered += 1;
            continue;
        }

        let text = String::from_utf8_lossy(&raw);
        let lang = detect_lang(&rel_path);
        let role = classify_role(&rel_path);
        let symbols = extract_symbols(lang, &text);

        if let Some(prev) = existing.get(&rel_path) {
            let file_id = prev.0;
            file_updates.push((mtime, size, lang, role, blob_sha, file_id));
            delete_sym_ids.push(file_id);
            for (name, kind, line, sig) in symbols {
                pending_existing_syms.push((
                    file_id,
                    repo_key.clone(),
                    target_wt.to_string(),
                    rel_path.clone(),
                    name,
                    kind,
                    line,
                    sig,
                ));
            }
        } else {
            file_inserts.push((
                repo_key.clone(),
                target_wt.to_string(),
                rel_path.clone(),
                mtime,
                size,
                lang,
                role,
                blob_sha,
            ));
            if !symbols.is_empty() {
                pending_new_syms.push((rel_path.clone(), symbols));
            }
        }
        seen_target.insert(rel_path);
        files_indexed += 1;
    }

    let removed_ids: Vec<i64> = existing
        .iter()
        .filter(|(rp, _)| !seen_target.contains(*rp))
        .map(|(_, (fid, _, _, _))| *fid)
        .collect();

    let worktree_deleted_paths: Vec<String> = if is_main {
        Vec::new()
    } else {
        baseline
            .keys()
            .filter(|rp| !seen_all_tracked.contains(*rp))
            .cloned()
            .collect()
    };

    Ok(FileSyncPlan {
        is_main,
        target_wt: target_wt.to_string(),
        files_indexed,
        files_skipped,
        files_filtered,
        file_updates,
        delete_sym_ids,
        pending_existing_syms,
        file_inserts,
        pending_new_syms,
        removed_ids,
        worktree_deleted_paths,
    })
}

fn apply_files_and_symbols(
    conn: &Connection,
    repo_info: &RepoInfo,
    plan: FileSyncPlan,
) -> Result<FileStats, String> {
    let repo_key = &repo_info.repo_key;
    let wt_key = &repo_info.worktree_key;
    let target_wt = plan.target_wt.as_str();
    let mut pending_existing_syms = plan.pending_existing_syms;

    if !plan.file_updates.is_empty() {
        let mut stmt = conn
            .prepare("UPDATE files SET mtime_ns = ?1, size = ?2, lang = ?3, role = ?4, blob_sha = ?5 WHERE id = ?6")
            .map_err(|e| e.to_string())?;
        for (mtime, size, lang, role, sha, fid) in plan.file_updates {
            stmt.execute(params![mtime, size, lang, role, sha, fid])
                .map_err(|e| e.to_string())?;
        }
    }
    if !plan.delete_sym_ids.is_empty() {
        let mut stmt = conn
            .prepare("DELETE FROM symbols WHERE file_id = ?1")
            .map_err(|e| e.to_string())?;
        for fid in plan.delete_sym_ids {
            stmt.execute(params![fid]).map_err(|e| e.to_string())?;
        }
    }
    if !plan.file_inserts.is_empty() {
        let mut stmt = conn
            .prepare(
                "INSERT INTO files(repo_key, worktree_key, rel_path, mtime_ns, size, lang, role, blob_sha)
                 VALUES(?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)
                 ON CONFLICT(repo_key, worktree_key, rel_path) DO UPDATE SET
                    mtime_ns=excluded.mtime_ns, size=excluded.size, lang=excluded.lang,
                    role=excluded.role, blob_sha=excluded.blob_sha",
            )
            .map_err(|e| e.to_string())?;
        for (rk, wt, rp, mtime, size, lang, role, sha) in plan.file_inserts {
            stmt.execute(params![rk, wt, rp, mtime, size, lang, role, sha])
                .map_err(|e| e.to_string())?;
        }
        if !plan.pending_new_syms.is_empty() {
            let mut id_map = HashMap::new();
            let mut q = conn
                .prepare("SELECT id, rel_path FROM files WHERE repo_key = ?1 AND worktree_key = ?2")
                .map_err(|e| e.to_string())?;
            let rows = q
                .query_map(params![repo_key, target_wt], |r| {
                    Ok((r.get::<_, String>(1)?, r.get::<_, i64>(0)?))
                })
                .map_err(|e| e.to_string())?;
            for r in rows.flatten() {
                id_map.insert(r.0, r.1);
            }
            let mut del_stmt = conn
                .prepare("DELETE FROM symbols WHERE file_id = ?1")
                .map_err(|e| e.to_string())?;
            for (rp, syms) in plan.pending_new_syms {
                if let Some(&fid) = id_map.get(&rp) {
                    del_stmt.execute(params![fid]).map_err(|e| e.to_string())?;
                    for (name, kind, line, sig) in syms {
                        pending_existing_syms.push((
                            fid,
                            repo_key.clone(),
                            target_wt.to_string(),
                            rp.clone(),
                            name,
                            kind,
                            line,
                            sig,
                        ));
                    }
                }
            }
        }
    }
    if !pending_existing_syms.is_empty() {
        let mut stmt = conn
            .prepare(
                "INSERT INTO symbols(file_id, repo_key, worktree_key, rel_path, name, kind, line, signature)
                 VALUES(?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)",
            )
            .map_err(|e| e.to_string())?;
        for (fid, rk, wt, rp, name, kind, line, sig) in pending_existing_syms {
            stmt.execute(params![fid, rk, wt, rp, name, kind, line, sig])
                .map_err(|e| e.to_string())?;
        }
    }

    if !plan.removed_ids.is_empty() {
        let mut stmt = conn
            .prepare("DELETE FROM files WHERE id = ?1")
            .map_err(|e| e.to_string())?;
        for fid in &plan.removed_ids {
            stmt.execute(params![fid]).map_err(|e| e.to_string())?;
        }
    }

    if plan.is_main {
        conn.execute(
            "DELETE FROM files
             WHERE repo_key = ?1 AND worktree_key != '' AND blob_sha != ''
               AND EXISTS (
                   SELECT 1 FROM files b
                   WHERE b.repo_key = files.repo_key AND b.worktree_key = ''
                     AND b.rel_path = files.rel_path AND b.blob_sha = files.blob_sha
               )",
            params![repo_key],
        )
        .map_err(|e| e.to_string())?;
    } else {
        conn.execute(
            "DELETE FROM worktree_deleted WHERE repo_key = ?1 AND worktree_key = ?2",
            params![repo_key, target_wt],
        )
        .map_err(|e| e.to_string())?;
        if !plan.worktree_deleted_paths.is_empty() {
            let mut stmt = conn
                .prepare("INSERT OR IGNORE INTO worktree_deleted(repo_key, worktree_key, rel_path) VALUES(?1, ?2, ?3)")
                .map_err(|e| e.to_string())?;
            for rp in &plan.worktree_deleted_paths {
                stmt.execute(params![repo_key, target_wt, rp])
                    .map_err(|e| e.to_string())?;
            }
        }
    }

    let (total_files, total_symbols) = active_view_counts(conn, repo_key, wt_key)?;
    Ok(FileStats {
        files_indexed: plan.files_indexed,
        files_skipped: plan.files_skipped,
        files_filtered: plan.files_filtered,
        files_removed: plan.removed_ids.len(),
        total_files,
        total_symbols,
    })
}

pub fn sync_files_and_symbols(conn: &Connection, repo_info: &RepoInfo) -> Result<FileStats, String> {
    let plan = prepare_files_and_symbols(conn, repo_info)?;
    conn.execute_batch("BEGIN IMMEDIATE")
        .map_err(|e| e.to_string())?;
    match apply_files_and_symbols(conn, repo_info, plan) {
        Ok(stats) => {
            conn.execute_batch("COMMIT").map_err(|e| e.to_string())?;
            Ok(stats)
        }
        Err(e) => {
            let _ = conn.execute_batch("ROLLBACK");
            Err(e)
        }
    }
}

fn parse_git_worktrees(checkout_root: &Path, main_checkout: &Path) -> Option<Vec<WorktreeRow>> {
    let res = run_git_text(checkout_root, &["worktree", "list", "--porcelain"]);
    if res.code != 0 {
        return None;
    }
    let main_key = normalize_path_key(main_checkout);
    let mut items = Vec::new();
    let mut cur_path = String::new();
    let mut cur_head = String::new();
    let mut cur_branch = String::new();
    let mut cur_detached = false;
    let mut cur_prunable = false;

    let flush = |items: &mut Vec<WorktreeRow>,
                 cur_path: &mut String,
                 cur_head: &mut String,
                 cur_branch: &mut String,
                 cur_detached: &mut bool,
                 cur_prunable: &mut bool| {
        if cur_path.is_empty() {
            return;
        }
        let raw = PathBuf::from(cur_path.as_str());
        if !*cur_prunable && raw.is_dir() {
            let wkey = normalize_path_key(&raw);
            let head_short: String = cur_head.chars().take(12).collect();
            items.push(WorktreeRow {
                is_main: if wkey == main_key { 1 } else { 0 },
                worktree_key: wkey,
                path: display_path(&raw),
                raw_path: raw,
                branch: cur_branch.clone(),
                head_sha: head_short,
                is_detached: if *cur_detached { 1 } else { 0 },
                is_dirty: 0,
                dirty_count: 0,
                source: "git".to_string(),
                orca_id: String::new(),
                orca_name: String::new(),
                orca_host: String::new(),
                orca_status: String::new(),
            });
        }
        cur_path.clear();
        cur_head.clear();
        cur_branch.clear();
        *cur_detached = false;
        *cur_prunable = false;
    };

    for raw_line in res.stdout.lines() {
        let line = raw_line.trim_end_matches('\r');
        if line.trim().is_empty() {
            flush(
                &mut items,
                &mut cur_path,
                &mut cur_head,
                &mut cur_branch,
                &mut cur_detached,
                &mut cur_prunable,
            );
            continue;
        }
        if let Some(v) = line.strip_prefix("worktree ") {
            cur_path = v.trim().to_string();
        } else if let Some(v) = line.strip_prefix("HEAD ") {
            cur_head = v.trim().to_string();
        } else if let Some(v) = line.strip_prefix("branch ") {
            let r = v.trim();
            cur_branch = r.strip_prefix("refs/heads/").unwrap_or(r).to_string();
        } else if line == "detached" {
            cur_detached = true;
        } else if line.starts_with("prunable") {
            cur_prunable = true;
        }
    }
    flush(
        &mut items,
        &mut cur_path,
        &mut cur_head,
        &mut cur_branch,
        &mut cur_detached,
        &mut cur_prunable,
    );
    Some(items)
}

fn check_dirty(raw_path: &Path) -> (i64, i64) {
    let res = run_git_text(raw_path, &["-c", "core.preloadIndex=false", "status", "--porcelain"]);
    if res.code != 0 {
        return (0, 0);
    }
    let count = res.stdout.lines().filter(|l| !l.trim().is_empty()).count() as i64;
    (if count > 0 { 1 } else { 0 }, count)
}

fn populate_dirty_status(worktrees: &mut [WorktreeRow], current_wkey: &str, fast: bool) {
    let mut indices = Vec::new();
    let mut seen = HashSet::new();
    let max_checks = if fast { 2 } else { MAX_DIRTY_CHECK_WORKTREES };

    let passes: Vec<fn(&WorktreeRow, &str) -> bool> = if fast {
        vec![
            |w, cur| w.worktree_key == cur,
            |w, _| w.is_main == 1,
        ]
    } else {
        vec![
            |w, cur| w.worktree_key == cur,
            |w, _| w.is_main == 1,
            |w, _| w.is_detached == 0,
        ]
    };
    for pred in passes {
        for (idx, wt) in worktrees.iter().enumerate() {
            if !seen.contains(&wt.worktree_key) && pred(wt, current_wkey) {
                seen.insert(wt.worktree_key.clone());
                indices.push(idx);
            }
            if indices.len() >= max_checks {
                break;
            }
        }
        if indices.len() >= max_checks {
            break;
        }
    }
    if indices.is_empty() {
        return;
    }
    let paths: Vec<(usize, PathBuf)> = indices
        .iter()
        .map(|&i| (i, worktrees[i].raw_path.clone()))
        .collect();
    let results = parallel_map_limited(&paths, MAX_STATUS_PROCESSES, |(idx, path)| (*idx, check_dirty(path)));
    for (idx, (is_dirty, dirty_count)) in results {
        worktrees[idx].is_dirty = is_dirty;
        worktrees[idx].dirty_count = dirty_count;
    }
}

fn fetch_orca_worktrees() -> Option<Vec<OrcaWorktree>> {
    which("orca")?;
    let res = run_cmd_full("orca", &["worktree", "list", "--json"], None, None, None);
    if res.code != 0 || res.stdout.trim().is_empty() {
        return None;
    }
    let payload: Value = serde_json::from_str(&res.stdout).ok()?;
    let rows = if let Some(arr) = payload.as_array() {
        arr.clone()
    } else if let Some(obj) = payload.as_object() {
        obj.get("worktrees")
            .or_else(|| obj.get("items"))
            .or_else(|| obj.get("data"))
            .or_else(|| obj.get("rows"))
            .and_then(Value::as_array)
            .cloned()
            .unwrap_or_default()
    } else {
        return None;
    };
    let mut parsed = Vec::new();
    for item in rows {
        let Some(obj) = item.as_object() else {
            continue;
        };
        let raw_path_str = ["path", "worktreePath", "worktree_path", "directory", "dir"]
            .iter()
            .find_map(|k| obj.get(*k).and_then(Value::as_str))
            .unwrap_or("")
            .trim();
        if raw_path_str.is_empty() {
            continue;
        }
        let raw_path = PathBuf::from(raw_path_str);
        let mut branch = ["branch", "headRef", "gitBranch"]
            .iter()
            .find_map(|k| obj.get(*k).and_then(Value::as_str))
            .unwrap_or("")
            .to_string();
        if let Some(rest) = branch.strip_prefix("refs/heads/") {
            branch = rest.to_string();
        }
        let repo_path = ["repoPath", "repo_path", "repoRoot"]
            .iter()
            .find_map(|k| obj.get(*k).and_then(Value::as_str))
            .unwrap_or("")
            .to_string();
        let is_dirty = obj
            .get("dirty")
            .or_else(|| obj.get("isDirty"))
            .and_then(Value::as_bool)
            .unwrap_or(false);
        parsed.push(OrcaWorktree {
            worktree_key: normalize_path_key(&raw_path),
            path: display_path(&raw_path),
            raw_path,
            branch,
            repo_path,
            orca_id: obj
                .get("id")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            orca_name: obj
                .get("name")
                .or_else(|| obj.get("displayName"))
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            orca_host: obj
                .get("host")
                .or_else(|| obj.get("environment"))
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            orca_status: obj
                .get("status")
                .or_else(|| obj.get("state"))
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            is_dirty: if is_dirty { 1 } else { 0 },
        });
    }
    Some(parsed)
}

fn upsert_repo_row(conn: &Connection, repo_info: &RepoInfo, touch_sync: bool) -> Result<(), String> {
    let now = if touch_sync { now_f64() } else { 0.0 };
    conn.execute(
        "INSERT INTO repos(
            repo_key, name, main_checkout, common_dir, remote_url, remote_slug, default_branch, last_sync_ts
         ) VALUES(?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)
         ON CONFLICT(repo_key) DO UPDATE SET
            name=excluded.name, main_checkout=excluded.main_checkout, common_dir=excluded.common_dir,
            remote_url=excluded.remote_url, remote_slug=excluded.remote_slug,
            default_branch=excluded.default_branch,
            last_sync_ts=CASE WHEN excluded.last_sync_ts > 0 THEN excluded.last_sync_ts ELSE repos.last_sync_ts END",
        params![
            repo_info.repo_key,
            repo_info.name,
            display_path(&repo_info.main_checkout),
            display_path(&repo_info.common_dir),
            repo_info.remote_url,
            repo_info.remote_slug,
            repo_info.default_branch,
            now,
        ],
    )
    .map_err(|e| e.to_string())?;
    Ok(())
}

type ForeignWorkspaceRow = (
    String,
    String,
    String,
    String,
    i64,
    i64,
    i64,
    i64,
    String,
    String,
    String,
    String,
    f64,
);

struct WorkspaceSyncPlan {
    git_ok: bool,
    orca_used: bool,
    now: f64,
    by_key: BTreeMap<String, WorktreeRow>,
    foreign_repos: Vec<RepoInfo>,
    foreign_rows: Vec<ForeignWorkspaceRow>,
}

fn prepare_workspaces(
    repo_info: &RepoInfo,
    no_orca: bool,
    include_foreign_orca: bool,
    fast: bool,
) -> WorkspaceSyncPlan {
    let repo_key = &repo_info.repo_key;
    let now = now_f64();
    let (git_ok, mut git_wts) =
        match parse_git_worktrees(&repo_info.checkout_root, &repo_info.main_checkout) {
            Some(rows) => (true, rows),
            None => (false, Vec::new()),
        };
    populate_dirty_status(&mut git_wts, &repo_info.worktree_key, fast);

    let mut by_key: BTreeMap<String, WorktreeRow> = git_wts
        .into_iter()
        .map(|w| (w.worktree_key.clone(), w))
        .collect();

    let mut orca_used = false;
    let mut foreign_repos = Vec::new();
    let mut foreign_rows = Vec::new();
    if !no_orca {
        if let Some(orca_rows) = fetch_orca_worktrees() {
            orca_used = true;
            let main_prefix = format!("{repo_key}/");
            for row in orca_rows {
                let wkey = row.worktree_key.clone();
                if let Some(target) = by_key.get_mut(&wkey) {
                    target.source = "git+orca".to_string();
                    target.orca_id = row.orca_id;
                    target.orca_name = row.orca_name;
                    target.orca_host = row.orca_host;
                    target.orca_status = row.orca_status;
                    if target.branch.is_empty() && !row.branch.is_empty() {
                        target.branch = row.branch;
                    }
                    continue;
                }
                let same_repo = (!row.repo_path.is_empty()
                    && normalize_path_key(Path::new(&row.repo_path)) == *repo_key)
                    || wkey == *repo_key
                    || wkey.starts_with(&main_prefix);
                if same_repo && row.raw_path.is_dir() {
                    by_key.insert(
                        wkey.clone(),
                        WorktreeRow {
                            is_main: if wkey == *repo_key { 1 } else { 0 },
                            worktree_key: wkey,
                            path: row.path,
                            raw_path: row.raw_path,
                            is_detached: if row.branch.is_empty() { 1 } else { 0 },
                            branch: row.branch,
                            head_sha: String::new(),
                            dirty_count: if row.is_dirty != 0 { 1 } else { 0 },
                            is_dirty: row.is_dirty,
                            source: "orca".to_string(),
                            orca_id: row.orca_id,
                            orca_name: row.orca_name,
                            orca_host: row.orca_host,
                            orca_status: row.orca_status,
                        },
                    );
                } else if include_foreign_orca && row.raw_path.is_dir() {
                    if let Some(foreign) = resolve_repo(&row.raw_path) {
                        if foreign.repo_key != *repo_key {
                            foreign_rows.push((
                                wkey.clone(),
                                foreign.repo_key.clone(),
                                row.path,
                                row.branch.clone(),
                                if wkey == foreign.repo_key { 1i64 } else { 0i64 },
                                if row.branch.is_empty() { 1i64 } else { 0i64 },
                                row.is_dirty,
                                if row.is_dirty != 0 { 1i64 } else { 0i64 },
                                row.orca_id,
                                row.orca_name,
                                row.orca_host,
                                row.orca_status,
                                now,
                            ));
                            foreign_repos.push(foreign);
                        }
                    }
                }
            }
        }
    }

    WorkspaceSyncPlan {
        git_ok,
        orca_used,
        now,
        by_key,
        foreign_repos,
        foreign_rows,
    }
}

fn apply_workspaces(
    conn: &Connection,
    repo_info: &RepoInfo,
    plan: WorkspaceSyncPlan,
) -> Result<(usize, bool), String> {
    let repo_key = &repo_info.repo_key;
    for foreign in &plan.foreign_repos {
        upsert_repo_row(conn, foreign, false)?;
    }
    if !plan.foreign_rows.is_empty() {
        let mut stmt = conn
            .prepare(
                "INSERT INTO workspaces(
                    worktree_key, repo_key, path, branch, head_sha, is_main, is_detached,
                    is_dirty, dirty_count, source, orca_id, orca_name, orca_host, orca_status, updated_at
                 ) VALUES(?1, ?2, ?3, ?4, '', ?5, ?6, ?7, ?8, 'orca', ?9, ?10, ?11, ?12, ?13)
                 ON CONFLICT(worktree_key) DO UPDATE SET
                    repo_key=excluded.repo_key, path=excluded.path, branch=excluded.branch,
                    source=CASE WHEN workspaces.source='git' THEN 'git+orca' ELSE excluded.source END,
                    orca_id=excluded.orca_id, orca_name=excluded.orca_name,
                    orca_host=excluded.orca_host, orca_status=excluded.orca_status,
                    updated_at=excluded.updated_at",
            )
            .map_err(|e| e.to_string())?;
        for r in plan.foreign_rows {
            stmt.execute(params![
                r.0, r.1, r.2, r.3, r.4, r.5, r.6, r.7, r.8, r.9, r.10, r.11, r.12
            ])
            .map_err(|e| e.to_string())?;
        }
    }

    // Never prune existing workspaces/files if `git worktree list` failed transiently.
    if plan.git_ok {
        let mut existing_keys = HashSet::new();
        {
            let mut stmt = conn
                .prepare("SELECT worktree_key FROM workspaces WHERE repo_key = ?1")
                .map_err(|e| e.to_string())?;
            let rows = stmt
                .query_map(params![repo_key], |r| r.get::<_, String>(0))
                .map_err(|e| e.to_string())?;
            for k in rows.flatten() {
                existing_keys.insert(k);
            }
        }
        for stale in existing_keys.into_iter().filter(|k| !plan.by_key.contains_key(k)) {
            conn.execute("DELETE FROM workspaces WHERE worktree_key = ?1", params![stale])
                .map_err(|e| e.to_string())?;
            conn.execute(
                "DELETE FROM files WHERE repo_key = ?1 AND worktree_key = ?2",
                params![repo_key, stale],
            )
            .map_err(|e| e.to_string())?;
            conn.execute(
                "DELETE FROM worktree_deleted WHERE repo_key = ?1 AND worktree_key = ?2",
                params![repo_key, stale],
            )
            .map_err(|e| e.to_string())?;
        }
    }

    if !plan.by_key.is_empty() {
        let mut stmt = conn
            .prepare(
                "INSERT INTO workspaces(
                    worktree_key, repo_key, path, branch, head_sha, is_main, is_detached,
                    is_dirty, dirty_count, source, orca_id, orca_name, orca_host, orca_status, updated_at
                 ) VALUES(?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15)
                 ON CONFLICT(worktree_key) DO UPDATE SET
                    repo_key=excluded.repo_key, path=excluded.path, branch=excluded.branch,
                    head_sha=excluded.head_sha, is_main=excluded.is_main, is_detached=excluded.is_detached,
                    is_dirty=excluded.is_dirty, dirty_count=excluded.dirty_count, source=excluded.source,
                    orca_id=excluded.orca_id, orca_name=excluded.orca_name, orca_host=excluded.orca_host,
                    orca_status=excluded.orca_status, updated_at=excluded.updated_at",
            )
            .map_err(|e| e.to_string())?;
        for wt in plan.by_key.values() {
            stmt.execute(params![
                wt.worktree_key,
                repo_key,
                wt.path,
                wt.branch,
                wt.head_sha,
                wt.is_main,
                wt.is_detached,
                wt.is_dirty,
                wt.dirty_count,
                wt.source,
                wt.orca_id,
                wt.orca_name,
                wt.orca_host,
                wt.orca_status,
                plan.now
            ])
            .map_err(|e| e.to_string())?;
        }
    }
    Ok((plan.by_key.len(), plan.orca_used))
}

fn sync_workspaces(
    conn: &Connection,
    repo_info: &RepoInfo,
    no_orca: bool,
    include_foreign_orca: bool,
    fast: bool,
) -> Result<(usize, bool), String> {
    let plan = prepare_workspaces(repo_info, no_orca, include_foreign_orca, fast);
    conn.execute_batch("BEGIN IMMEDIATE")
        .map_err(|e| e.to_string())?;
    match apply_workspaces(conn, repo_info, plan) {
        Ok(v) => {
            conn.execute_batch("COMMIT").map_err(|e| e.to_string())?;
            Ok(v)
        }
        Err(e) => {
            let _ = conn.execute_batch("ROLLBACK");
            Err(e)
        }
    }
}

pub fn summarize_checks(rollup: Option<&Value>) -> String {
    let Some(items) = rollup.and_then(Value::as_array) else {
        return String::new();
    };
    if items.is_empty() {
        return String::new();
    }
    let mut passed = 0usize;
    let mut failed = 0usize;
    let mut pending = 0usize;
    for item in items {
        let Some(obj) = item.as_object() else {
            continue;
        };
        let conclusion = obj
            .get("conclusion")
            .or_else(|| obj.get("state"))
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_ascii_uppercase();
        match conclusion.as_str() {
            "SUCCESS" | "NEUTRAL" | "SKIPPED" => passed += 1,
            "FAILURE" | "ERROR" | "TIMED_OUT" | "CANCELLED" | "ACTION_REQUIRED"
            | "STARTUP_FAILURE" => failed += 1,
            _ => pending += 1,
        }
    }
    let mut parts = Vec::new();
    if failed > 0 {
        parts.push(format!("fail:{failed}"));
    }
    if pending > 0 {
        parts.push(format!("pending:{pending}"));
    }
    if passed > 0 {
        parts.push(format!("pass:{passed}"));
    }
    parts.join(",")
}

enum PrSyncPlan {
    Cached(usize),
    Fresh { items: Vec<Value>, now: f64 },
}

fn prepare_prs(
    conn: &Connection,
    repo_info: &RepoInfo,
    offline: bool,
    force_prs: bool,
) -> Result<PrSyncPlan, String> {
    let repo_key = &repo_info.repo_key;
    let cached_count = || -> Result<usize, String> {
        let c: i64 = conn
            .query_row("SELECT COUNT(*) FROM prs WHERE repo_key = ?1", params![repo_key], |r| r.get(0))
            .map_err(|e| e.to_string())?;
        Ok(c as usize)
    };
    if offline || repo_info.remote_url.is_empty() || which("gh").is_none() {
        return Ok(PrSyncPlan::Cached(cached_count()?));
    }
    let last_pr_ts: f64 = conn
        .query_row(
            "SELECT last_pr_sync_ts FROM repos WHERE repo_key = ?1",
            params![repo_key],
            |r| r.get(0),
        )
        .unwrap_or(0.0);
    let now = now_f64();
    if !force_prs && last_pr_ts > 0.0 && (now - last_pr_ts) < PR_TTL_SECONDS {
        return Ok(PrSyncPlan::Cached(cached_count()?));
    }
    let res = run_cmd_full(
        "gh",
        &[
            "pr",
            "list",
            "--author",
            "@me",
            "--state",
            "open",
            "--limit",
            "50",
            "--json",
            PR_JSON_FIELDS,
        ],
        Some(&repo_info.checkout_root),
        None,
        None,
    );
    if res.code != 0 || res.stdout.trim().is_empty() {
        return Ok(PrSyncPlan::Cached(cached_count()?));
    }
    let Ok(Value::Array(items)) = serde_json::from_str::<Value>(&res.stdout) else {
        return Ok(PrSyncPlan::Cached(cached_count()?));
    };
    Ok(PrSyncPlan::Fresh { items, now })
}

fn apply_prs(
    conn: &Connection,
    repo_info: &RepoInfo,
    plan: PrSyncPlan,
) -> Result<(usize, bool), String> {
    let repo_key = &repo_info.repo_key;
    let (items, now) = match plan {
        PrSyncPlan::Cached(c) => return Ok((c, true)),
        PrSyncPlan::Fresh { items, now } => (items, now),
    };
    let mut seen_nums = HashSet::new();
    let mut stmt = conn
        .prepare(
            "INSERT INTO prs(
                repo_key, number, title, head_branch, base_branch, state, is_draft,
                merge_state, review_decision, checks_summary, url, updated_at, synced_at
             ) VALUES(?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13)
             ON CONFLICT(repo_key, number) DO UPDATE SET
                title=excluded.title, head_branch=excluded.head_branch, base_branch=excluded.base_branch,
                state=excluded.state, is_draft=excluded.is_draft, merge_state=excluded.merge_state,
                review_decision=excluded.review_decision, checks_summary=excluded.checks_summary,
                url=excluded.url, updated_at=excluded.updated_at, synced_at=excluded.synced_at",
        )
        .map_err(|e| e.to_string())?;
    for pr in items {
        let Some(obj) = pr.as_object() else {
            continue;
        };
        let Some(num) = obj.get("number").and_then(Value::as_i64) else {
            continue;
        };
        seen_nums.insert(num);
        let title = cap_sig(obj.get("title").and_then(Value::as_str).unwrap_or(""), 120);
        let head = obj.get("headRefName").and_then(Value::as_str).unwrap_or("");
        let base = obj.get("baseRefName").and_then(Value::as_str).unwrap_or("");
        let state = obj.get("state").and_then(Value::as_str).unwrap_or("OPEN");
        let is_draft = if obj.get("isDraft").and_then(Value::as_bool).unwrap_or(false) {
            1i64
        } else {
            0i64
        };
        let merge_state = obj.get("mergeStateStatus").and_then(Value::as_str).unwrap_or("");
        let review_dec = obj.get("reviewDecision").and_then(Value::as_str).unwrap_or("");
        let checks = summarize_checks(obj.get("statusCheckRollup"));
        let url = obj.get("url").and_then(Value::as_str).unwrap_or("");
        let updated_at = obj.get("updatedAt").and_then(Value::as_str).unwrap_or("");
        stmt.execute(params![
            repo_key,
            num,
            title,
            head,
            base,
            state,
            is_draft,
            merge_state,
            review_dec,
            checks,
            url,
            updated_at,
            now
        ])
        .map_err(|e| e.to_string())?;
    }

    let mut existing_nums = Vec::new();
    {
        let mut q = conn
            .prepare("SELECT number FROM prs WHERE repo_key = ?1")
            .map_err(|e| e.to_string())?;
        let rows = q
            .query_map(params![repo_key], |r| r.get::<_, i64>(0))
            .map_err(|e| e.to_string())?;
        for n in rows.flatten() {
            if !seen_nums.contains(&n) {
                existing_nums.push(n);
            }
        }
    }
    for n in existing_nums {
        conn.execute(
            "DELETE FROM prs WHERE repo_key = ?1 AND number = ?2",
            params![repo_key, n],
        )
        .map_err(|e| e.to_string())?;
    }
    conn.execute(
        "UPDATE repos SET last_pr_sync_ts = ?1 WHERE repo_key = ?2",
        params![now, repo_key],
    )
    .map_err(|e| e.to_string())?;
    Ok((seen_nums.len(), false))
}

fn sync_prs(
    conn: &Connection,
    repo_info: &RepoInfo,
    offline: bool,
    force_prs: bool,
) -> Result<(usize, bool), String> {
    let plan = prepare_prs(conn, repo_info, offline, force_prs)?;
    conn.execute_batch("BEGIN IMMEDIATE")
        .map_err(|e| e.to_string())?;
    match apply_prs(conn, repo_info, plan) {
        Ok(v) => {
            conn.execute_batch("COMMIT").map_err(|e| e.to_string())?;
            Ok(v)
        }
        Err(e) => {
            let _ = conn.execute_batch("ROLLBACK");
            Err(e)
        }
    }
}

fn parse_goal_frontmatter(goal_path: &Path) -> HashMap<String, String> {
    let mut fields = HashMap::new();
    let Ok(bytes) = fs::read(goal_path) else {
        return fields;
    };
    let slice = &bytes[..bytes.len().min(32768)];
    let text = String::from_utf8_lossy(slice);
    let mut lines = text.lines();
    if lines.next().map(|l| l.trim()) != Some("---") {
        return fields;
    }
    for line in lines {
        if line.trim() == "---" {
            break;
        }
        if line.starts_with(' ') || line.starts_with('\t') {
            continue;
        }
        if let Some((k, v)) = line.split_once(':') {
            let mut val = v.trim().to_string();
            if val.len() >= 2
                && ((val.starts_with('"') && val.ends_with('"'))
                    || (val.starts_with('\'') && val.ends_with('\'')))
            {
                val = val[1..val.len() - 1].to_string();
            }
            fields.insert(k.trim().to_string(), val);
        }
    }
    fields
}

fn normalize_rel_manifest(raw: &str) -> String {
    let mut rel = raw.trim().replace('\\', "/");
    while let Some(rest) = rel.strip_prefix("./") {
        rel = rest.to_string();
    }
    rel
}

fn safe_val_i64(v: Option<&Value>, default: i64) -> i64 {
    match v {
        Some(Value::Number(n)) => n.as_i64().unwrap_or(default),
        Some(Value::String(s)) => s.trim().parse::<i64>().unwrap_or(default),
        _ => default,
    }
}

fn scan_project_state_for_checkout(checkout_root: &Path) -> BTreeMap<String, ProjectStateRecord> {
    let mut records: BTreeMap<String, ProjectStateRecord> = BTreeMap::new();
    let root_key = normalize_path_key(checkout_root);

    let mut goal_by_manifest: HashMap<String, (String, Option<i64>)> = HashMap::new();
    let mut linked_manifest_paths: BTreeSet<PathBuf> = BTreeSet::new();

    let goals_dir = checkout_root.join(".scratch").join("goals");
    let mut goal_files: Vec<PathBuf> = Vec::new();
    if let Ok(entries) = fs::read_dir(&goals_dir) {
        for entry in entries.flatten() {
            let p = entry.path();
            if p.is_file() && p.extension().and_then(|e| e.to_str()) == Some("md") {
                goal_files.push(p);
            }
        }
    }
    goal_files.sort_by(|a, b| {
        file_mtime_f64(a)
            .partial_cmp(&file_mtime_f64(b))
            .unwrap_or(std::cmp::Ordering::Equal)
            .then_with(|| a.cmp(b))
    });

    for gpath in goal_files {
        let fields = parse_goal_frontmatter(&gpath);
        let manifest_rel = normalize_rel_manifest(fields.get("manifest").map(String::as_str).unwrap_or(""));
        if manifest_rel.is_empty() {
            continue;
        }
        let active_sprint = fields
            .get("active_sprint")
            .and_then(|s| s.trim().parse::<i64>().ok())
            .filter(|&n| n >= 1);
        let goal = fields.get("goal").map(|s| s.trim().to_string()).unwrap_or_default();
        goal_by_manifest.insert(manifest_rel.clone(), (goal, active_sprint));
        let cand = checkout_root.join(&manifest_rel);
        if cand.is_file() {
            let ckey = normalize_path_key(&cand);
            if ckey == root_key || ckey.starts_with(&format!("{root_key}/")) {
                linked_manifest_paths.insert(real_path(&cand));
            }
        }
    }

    let mut manifest_paths: BTreeSet<PathBuf> = linked_manifest_paths;
    for dir in [
        checkout_root.join("docs").join("specs"),
        checkout_root.join(".scratch").join("goals"),
    ] {
        if let Ok(entries) = fs::read_dir(&dir) {
            for entry in entries.flatten() {
                let p = entry.path();
                if p.is_file()
                    && p.file_name()
                        .and_then(|n| n.to_str())
                        .is_some_and(|n| n.ends_with("-manifest.json"))
                {
                    manifest_paths.insert(real_path(&p));
                }
            }
        }
    }

    let real_root = real_path(checkout_root);
    for mpath in manifest_paths {
        let Ok(raw) = fs::read_to_string(&mpath) else {
            continue;
        };
        let Ok(Value::Object(data)) = serde_json::from_str::<Value>(&raw) else {
            continue;
        };
        let Some(Value::Array(raw_slices)) = data.get("slices") else {
            continue;
        };
        let Ok(rel_pb) = mpath.strip_prefix(&real_root) else {
            continue;
        };
        let rel = normalize_rel_manifest(&rel_pb.to_string_lossy());
        let slices: Vec<&serde_json::Map<String, Value>> =
            raw_slices.iter().filter_map(Value::as_object).collect();
        let (goal_title, active_sprint) = goal_by_manifest
            .get(&rel)
            .cloned()
            .unwrap_or_else(|| (String::new(), None));
        let (active_slices, deferred_count): (Vec<&serde_json::Map<String, Value>>, i64) =
            if let Some(sp) = active_sprint {
                let act: Vec<_> = slices
                    .iter()
                    .copied()
                    .filter(|s| safe_val_i64(s.get("sprint"), 1) <= sp)
                    .collect();
                let def = (slices.len() - act.len()) as i64;
                (act, def)
            } else {
                (slices.clone(), 0)
            };
        let pending_inv = data
            .get("inventory")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .filter_map(Value::as_object)
                    .filter(|item| {
                        item.get("status")
                            .and_then(Value::as_str)
                            .is_some_and(|s| s.eq_ignore_ascii_case("pending"))
                    })
                    .count() as i64
            })
            .unwrap_or(0);
        let sme_blocked = data
            .get("sme_gate")
            .and_then(Value::as_str)
            .is_some_and(|s| s.eq_ignore_ascii_case("required"))
            || active_slices.iter().any(|s| {
                s.get("sme_gate")
                    .and_then(Value::as_str)
                    .is_some_and(|v| v.eq_ignore_ascii_case("required"))
            });
        let prod_raw = data
            .get("product")
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
            .map(String::from)
            .or_else(|| (!goal_title.is_empty()).then_some(goal_title))
            .unwrap_or_else(|| {
                mpath
                    .file_stem()
                    .and_then(|s| s.to_str())
                    .unwrap_or("")
                    .to_string()
            });
        records.insert(
            rel.clone(),
            ProjectStateRecord {
                state_key: rel.clone(),
                source_kind: "manifest".to_string(),
                source_path: rel,
                product: cap_sig(&prod_raw, 80),
                active_sprint,
                passed_slices: 0,
                active_slices: active_slices.len() as i64,
                total_slices: slices.len() as i64,
                deferred_count,
                pending_inventory: pending_inv,
                sme_gate_blocked: if sme_blocked { 1 } else { 0 },
                last_exit_code: None,
                last_exit_reason: String::new(),
            },
        );
    }

    let mut summary_paths: Vec<PathBuf> = Vec::new();
    if let Ok(entries) = fs::read_dir(&goals_dir) {
        for entry in entries.flatten() {
            let p = entry.path().join("latest-summary.json");
            if p.is_file() {
                summary_paths.push(p);
            }
        }
    }
    summary_paths.sort_by(|a, b| {
        file_mtime_f64(a)
            .partial_cmp(&file_mtime_f64(b))
            .unwrap_or(std::cmp::Ordering::Equal)
            .then_with(|| a.cmp(b))
    });

    for spath in summary_paths {
        let Ok(raw) = fs::read_to_string(&spath) else {
            continue;
        };
        let Ok(Value::Object(data)) = serde_json::from_str::<Value>(&raw) else {
            continue;
        };
        let real_s = real_path(&spath);
        let Ok(rel_pb) = real_s.strip_prefix(&real_root) else {
            continue;
        };
        let rel = normalize_rel_manifest(&rel_pb.to_string_lossy());
        let exit_code = data.get("exit_code").and_then(Value::as_i64);
        let exit_reason = data
            .get("exit_reason")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        if let Some(scope) = data.get("scope").and_then(Value::as_object) {
            let manifest_rel =
                normalize_rel_manifest(scope.get("manifest").and_then(Value::as_str).unwrap_or(""));
            let s_sprint = scope.get("active_sprint").and_then(Value::as_i64);
            let deferred_count = match scope.get("deferred_slices") {
                Some(Value::Array(a)) => a.len() as i64,
                other => safe_val_i64(other, 0),
            };
            let pending_count = match scope.get("pending_inventory") {
                Some(Value::Array(a)) => a.len() as i64,
                other => safe_val_i64(other, 0),
            };
            let passed = safe_val_i64(scope.get("passed_slices"), 0);
            let active_cnt = safe_val_i64(scope.get("active_slices"), 0);
            let total_cnt = safe_val_i64(scope.get("total_slices"), 0);
            let sme_blocked = if scope
                .get("sme_gate_blocked")
                .and_then(Value::as_bool)
                .unwrap_or(false)
            {
                1i64
            } else {
                0i64
            };
            if !manifest_rel.is_empty() {
                if let Some(rec) = records.get_mut(&manifest_rel) {
                    if let Some(sp) = s_sprint {
                        rec.active_sprint = Some(sp);
                    }
                    rec.passed_slices = passed;
                    if active_cnt != 0 {
                        rec.active_slices = active_cnt;
                    }
                    if total_cnt != 0 {
                        rec.total_slices = total_cnt;
                    }
                    rec.deferred_count = deferred_count;
                    rec.pending_inventory = pending_count;
                    rec.sme_gate_blocked = if rec.sme_gate_blocked != 0 || sme_blocked != 0 {
                        1
                    } else {
                        0
                    };
                    rec.last_exit_code = exit_code;
                    rec.last_exit_reason = exit_reason;
                    continue;
                }
            }
            let prod = data
                .get("goal")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(String::from)
                .unwrap_or_else(|| {
                    spath
                        .parent()
                        .and_then(|p| p.file_name())
                        .and_then(|s| s.to_str())
                        .unwrap_or("")
                        .to_string()
                });
            records.insert(
                rel.clone(),
                ProjectStateRecord {
                    state_key: rel.clone(),
                    source_kind: "goal_summary".to_string(),
                    source_path: rel,
                    product: cap_sig(&prod, 80),
                    active_sprint: s_sprint,
                    passed_slices: passed,
                    active_slices: active_cnt,
                    total_slices: total_cnt,
                    deferred_count,
                    pending_inventory: pending_count,
                    sme_gate_blocked: sme_blocked,
                    last_exit_code: exit_code,
                    last_exit_reason: exit_reason,
                },
            );
        } else {
            let prod = data
                .get("goal")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(String::from)
                .unwrap_or_else(|| {
                    spath
                        .parent()
                        .and_then(|p| p.file_name())
                        .and_then(|s| s.to_str())
                        .unwrap_or("")
                        .to_string()
                });
            records.insert(
                rel.clone(),
                ProjectStateRecord {
                    state_key: rel.clone(),
                    source_kind: "goal_summary".to_string(),
                    source_path: rel,
                    product: cap_sig(&prod, 80),
                    active_sprint: None,
                    passed_slices: 0,
                    active_slices: 0,
                    total_slices: 0,
                    deferred_count: 0,
                    pending_inventory: 0,
                    sme_gate_blocked: 0,
                    last_exit_code: exit_code,
                    last_exit_reason: exit_reason,
                },
            );
        }
    }
    records
}

fn apply_project_state(
    conn: &Connection,
    repo_info: &RepoInfo,
    records: &BTreeMap<String, ProjectStateRecord>,
) -> Result<usize, String> {
    let repo_key = &repo_info.repo_key;
    let wkey = &repo_info.worktree_key;
    let now = now_f64();

    let mut existing = HashSet::new();
    {
        let mut stmt = conn
            .prepare("SELECT state_key FROM project_state WHERE repo_key = ?1 AND worktree_key = ?2")
            .map_err(|e| e.to_string())?;
        let rows = stmt
            .query_map(params![repo_key, wkey], |r| r.get::<_, String>(0))
            .map_err(|e| e.to_string())?;
        for k in rows.flatten() {
            existing.insert(k);
        }
    }
    for sk in existing.into_iter().filter(|k| !records.contains_key(k)) {
        conn.execute(
            "DELETE FROM project_state WHERE repo_key = ?1 AND worktree_key = ?2 AND state_key = ?3",
            params![repo_key, wkey, sk],
        )
        .map_err(|e| e.to_string())?;
    }

    if !records.is_empty() {
        let mut stmt = conn
            .prepare(
                "INSERT INTO project_state(
                    repo_key, worktree_key, state_key, source_kind, source_path, product,
                    active_sprint, passed_slices, active_slices, total_slices, deferred_count,
                    pending_inventory, sme_gate_blocked, last_exit_code, last_exit_reason, updated_at
                 ) VALUES(?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16)
                 ON CONFLICT(repo_key, worktree_key, state_key) DO UPDATE SET
                    source_kind=excluded.source_kind, source_path=excluded.source_path, product=excluded.product,
                    active_sprint=excluded.active_sprint, passed_slices=excluded.passed_slices,
                    active_slices=excluded.active_slices, total_slices=excluded.total_slices,
                    deferred_count=excluded.deferred_count, pending_inventory=excluded.pending_inventory,
                    sme_gate_blocked=excluded.sme_gate_blocked, last_exit_code=excluded.last_exit_code,
                    last_exit_reason=excluded.last_exit_reason, updated_at=excluded.updated_at",
            )
            .map_err(|e| e.to_string())?;
        for rec in records.values() {
            stmt.execute(params![
                repo_key,
                wkey,
                rec.state_key,
                rec.source_kind,
                rec.source_path,
                rec.product,
                rec.active_sprint,
                rec.passed_slices,
                rec.active_slices,
                rec.total_slices,
                rec.deferred_count,
                rec.pending_inventory,
                rec.sme_gate_blocked,
                rec.last_exit_code,
                rec.last_exit_reason,
                now
            ])
            .map_err(|e| e.to_string())?;
        }
    }
    Ok(records.len())
}

fn sync_project_state(conn: &Connection, repo_info: &RepoInfo) -> Result<usize, String> {
    let records = scan_project_state_for_checkout(&repo_info.checkout_root);
    conn.execute_batch("BEGIN IMMEDIATE")
        .map_err(|e| e.to_string())?;
    match apply_project_state(conn, repo_info, &records) {
        Ok(v) => {
            conn.execute_batch("COMMIT").map_err(|e| e.to_string())?;
            Ok(v)
        }
        Err(e) => {
            let _ = conn.execute_batch("ROLLBACK");
            Err(e)
        }
    }
}

pub fn perform_sync(
    conn: &Connection,
    repo_info: &RepoInfo,
    offline: bool,
    no_orca: bool,
    force_prs: bool,
    include_foreign_orca: bool,
    fast: bool,
) -> Result<SyncStats, String> {
    let started = Instant::now();

    // Phase 1: Do all filesystem, git, orca, and gh scanning OUTSIDE the SQLite write transaction.
    let (file_plan, ws_plan, pr_plan, ps_records) = std::thread::scope(|scope| -> Result<_, String> {
        let workspaces = scope.spawn(|| prepare_workspaces(repo_info, no_orca, include_foreign_orca, fast));
        let file_plan = prepare_files_and_symbols(conn, repo_info)?;
        let pr_plan = prepare_prs(conn, repo_info, offline, force_prs)?;
        let ps_records = scan_project_state_for_checkout(&repo_info.checkout_root);
        let ws_plan = workspaces.join().map_err(|_| "worktree scan panicked".to_string())?;
        Ok((file_plan, ws_plan, pr_plan, ps_records))
    })?;

    // Phase 2: Apply all DB writes in a single atomic BEGIN IMMEDIATE ... COMMIT transaction.
    conn.execute_batch("BEGIN IMMEDIATE")
        .map_err(|e| e.to_string())?;
    let tx_res = (|| -> Result<(FileStats, usize, bool, usize, bool, usize), String> {
        upsert_repo_row(conn, repo_info, true)?;
        let file_stats = apply_files_and_symbols(conn, repo_info, file_plan)?;
        let (wt_count, orca_used) = apply_workspaces(conn, repo_info, ws_plan)?;
        let (pr_count, prs_cached) = apply_prs(conn, repo_info, pr_plan)?;
        let ps_count = apply_project_state(conn, repo_info, &ps_records)?;
        conn.execute(
            "UPDATE repos SET file_count = ?1, symbol_count = ?2, last_sync_ts = ?3 WHERE repo_key = ?4",
            params![
                file_stats.total_files as i64,
                file_stats.total_symbols as i64,
                now_f64(),
                repo_info.repo_key
            ],
        )
        .map_err(|e| e.to_string())?;
        Ok((file_stats, wt_count, orca_used, pr_count, prs_cached, ps_count))
    })();
    let (file_stats, wt_count, orca_used, pr_count, prs_cached, ps_count) = match tx_res {
        Ok(v) => {
            conn.execute_batch("COMMIT").map_err(|e| e.to_string())?;
            v
        }
        Err(e) => {
            let _ = conn.execute_batch("ROLLBACK");
            return Err(e);
        }
    };

    let _ = conn.execute_batch("PRAGMA incremental_vacuum;");
    let elapsed_ms = (started.elapsed().as_secs_f64() * 10000.0).round() / 10.0;
    Ok(SyncStats {
        repo: repo_info.name.clone(),
        repo_key: repo_info.repo_key.clone(),
        checkout: display_path(&repo_info.checkout_root),
        main_checkout: display_path(&repo_info.main_checkout),
        branch: if repo_info.current_branch.is_empty() {
            "detached".to_string()
        } else {
            repo_info.current_branch.clone()
        },
        files_indexed: file_stats.files_indexed,
        files_skipped: file_stats.files_skipped,
        files_filtered: file_stats.files_filtered,
        files_removed: file_stats.files_removed,
        total_files: file_stats.total_files,
        total_symbols: file_stats.total_symbols,
        workspaces_count: wt_count,
        orca_used,
        prs_count: pr_count,
        prs_cached,
        project_states: ps_count,
        elapsed_ms,
    })
}

pub fn build_fts_query(raw_term: &str) -> String {
    let mut parts = Vec::new();
    for tok in raw_term.split_whitespace() {
        let prefix = tok.ends_with('*') && tok.len() > 1;
        let core = if prefix { &tok[..tok.len() - 1] } else { tok }.trim_matches('"');
        if core.is_empty() {
            continue;
        }
        let escaped = core.replace('"', "\"\"");
        if prefix {
            parts.push(format!("\"{escaped}\"*"));
        } else {
            parts.push(format!("\"{escaped}\""));
        }
    }
    parts.join(" ")
}

fn format_project_state_compact(ps: &Value) -> String {
    let product = ps
        .get("product")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
        .or_else(|| ps.get("source_path").and_then(Value::as_str))
        .unwrap_or("");
    let mut parts = vec![product.to_string()];
    if let Some(sp) = ps.get("active_sprint").and_then(Value::as_i64) {
        parts.push(format!("S{sp}"));
    }
    let total = ps.get("total_slices").and_then(Value::as_i64).unwrap_or(0);
    if total > 0 {
        let passed = ps.get("passed_slices").and_then(Value::as_i64).unwrap_or(0);
        parts.push(format!("{passed}/{total}"));
    }
    let def = ps.get("deferred_count").and_then(Value::as_i64).unwrap_or(0);
    if def > 0 {
        parts.push(format!("def={def}"));
    }
    let pend = ps.get("pending_inventory").and_then(Value::as_i64).unwrap_or(0);
    if pend > 0 {
        parts.push(format!("pend_inv={pend}"));
    }
    if ps.get("sme_gate_blocked").and_then(Value::as_i64).unwrap_or(0) != 0 {
        parts.push("SME_BLOCKED".to_string());
    }
    if let Some(ec) = ps.get("last_exit_code").and_then(Value::as_i64) {
        let reason = ps
            .get("last_exit_reason")
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
            .map(|r| format!("({r})"))
            .unwrap_or_default();
        parts.push(format!("exit={ec}{reason}"));
    }
    parts.join(" ")
}

fn collect_project_states(conn: &Connection, repo_key: Option<&str>) -> Result<Vec<Value>, String> {
    let (sql, p_vec): (&str, Vec<&str>) = match repo_key {
        Some(rk) => (
            "SELECT repo_key, worktree_key, state_key, source_kind, source_path, product,
                    active_sprint, passed_slices, active_slices, total_slices, deferred_count,
                    pending_inventory, sme_gate_blocked, last_exit_code, last_exit_reason, updated_at
             FROM project_state WHERE repo_key = ?1 ORDER BY updated_at DESC, source_path",
            vec![rk],
        ),
        None => (
            "SELECT repo_key, worktree_key, state_key, source_kind, source_path, product,
                    active_sprint, passed_slices, active_slices, total_slices, deferred_count,
                    pending_inventory, sme_gate_blocked, last_exit_code, last_exit_reason, updated_at
             FROM project_state ORDER BY updated_at DESC, source_path",
            vec![],
        ),
    };
    let mut stmt = conn.prepare(sql).map_err(|e| e.to_string())?;
    let mut out = Vec::new();
    let map_row = |r: &rusqlite::Row| -> rusqlite::Result<Value> {
        Ok(json!({
            "repo_key": r.get::<_, String>(0)?,
            "worktree_key": r.get::<_, String>(1)?,
            "state_key": r.get::<_, String>(2)?,
            "source_kind": r.get::<_, String>(3)?,
            "source_path": r.get::<_, String>(4)?,
            "product": r.get::<_, String>(5)?,
            "active_sprint": r.get::<_, Option<i64>>(6)?,
            "passed_slices": r.get::<_, i64>(7)?,
            "active_slices": r.get::<_, i64>(8)?,
            "total_slices": r.get::<_, i64>(9)?,
            "deferred_count": r.get::<_, i64>(10)?,
            "pending_inventory": r.get::<_, i64>(11)?,
            "sme_gate_blocked": r.get::<_, i64>(12)?,
            "last_exit_code": r.get::<_, Option<i64>>(13)?,
            "last_exit_reason": r.get::<_, String>(14)?,
            "updated_at": r.get::<_, f64>(15)?,
        }))
    };
    let rows = if let Some(rk) = p_vec.first() {
        stmt.query_map(params![rk], map_row)
    } else {
        stmt.query_map([], map_row)
    }
    .map_err(|e| e.to_string())?;
    for v in rows.flatten() {
        out.push(v);
    }
    Ok(out)
}

fn collect_workspaces(conn: &Connection, repo_key: Option<&str>) -> Result<Vec<Value>, String> {
    let mut prs_by_key: HashMap<(String, String), Value> = HashMap::new();
    {
        let sql = if repo_key.is_some() {
            "SELECT repo_key, number, title, head_branch, merge_state, checks_summary, is_draft, url
             FROM prs WHERE repo_key = ?1 ORDER BY number DESC"
        } else {
            "SELECT repo_key, number, title, head_branch, merge_state, checks_summary, is_draft, url
             FROM prs ORDER BY number DESC"
        };
        let mut stmt = conn.prepare(sql).map_err(|e| e.to_string())?;
        let map_row = |r: &rusqlite::Row| {
            Ok((
                r.get::<_, String>(0)?,
                r.get::<_, String>(3)?,
                json!({
                    "number": r.get::<_, i64>(1)?,
                    "title": r.get::<_, String>(2)?,
                    "merge_state": r.get::<_, String>(4)?,
                    "checks_summary": r.get::<_, String>(5)?,
                    "is_draft": r.get::<_, i64>(6)? != 0,
                    "url": r.get::<_, String>(7)?,
                }),
            ))
        };
        let rows = if let Some(rk) = repo_key {
            stmt.query_map(params![rk], map_row)
        } else {
            stmt.query_map([], map_row)
        }
        .map_err(|e| e.to_string())?;
        for (rk, branch, val) in rows.flatten() {
            if !branch.is_empty() {
                prs_by_key.entry((rk, branch)).or_insert(val);
            }
        }
    }

    let mut ps_by_wt: HashMap<(String, String), Vec<Value>> = HashMap::new();
    for ps in collect_project_states(conn, repo_key)? {
        let rk = ps.get("repo_key").and_then(Value::as_str).unwrap_or("").to_string();
        let wk = ps.get("worktree_key").and_then(Value::as_str).unwrap_or("").to_string();
        ps_by_wt.entry((rk, wk)).or_default().push(ps);
    }

    let sql = if repo_key.is_some() {
        "SELECT w.worktree_key, w.repo_key, w.path, w.branch, w.head_sha, w.is_main, w.is_detached,
                w.is_dirty, w.dirty_count, w.source, w.orca_id, w.orca_name, w.orca_host, w.orca_status,
                w.updated_at, r.name AS repo_name
         FROM workspaces w JOIN repos r ON r.repo_key = w.repo_key
         WHERE w.repo_key = ?1
         ORDER BY r.name, w.is_main DESC, w.is_detached ASC, w.path ASC"
    } else {
        "SELECT w.worktree_key, w.repo_key, w.path, w.branch, w.head_sha, w.is_main, w.is_detached,
                w.is_dirty, w.dirty_count, w.source, w.orca_id, w.orca_name, w.orca_host, w.orca_status,
                w.updated_at, r.name AS repo_name
         FROM workspaces w JOIN repos r ON r.repo_key = w.repo_key
         ORDER BY r.name, w.is_main DESC, w.is_detached ASC, w.path ASC"
    };
    let mut stmt = conn.prepare(sql).map_err(|e| e.to_string())?;
    let map_row = |r: &rusqlite::Row| {
        let wk: String = r.get(0)?;
        let rk: String = r.get(1)?;
        let branch: String = r.get(3)?;
        let pr = if branch.is_empty() {
            Value::Null
        } else {
            prs_by_key.get(&(rk.clone(), branch.clone())).cloned().unwrap_or(Value::Null)
        };
        let pstates = ps_by_wt.get(&(rk.clone(), wk.clone())).cloned().unwrap_or_default();
        Ok(json!({
            "worktree_key": wk,
            "repo_key": rk,
            "path": r.get::<_, String>(2)?,
            "branch": branch,
            "head_sha": r.get::<_, String>(4)?,
            "is_main": r.get::<_, i64>(5)?,
            "is_detached": r.get::<_, i64>(6)?,
            "is_dirty": r.get::<_, i64>(7)?,
            "dirty_count": r.get::<_, i64>(8)?,
            "source": r.get::<_, String>(9)?,
            "orca_id": r.get::<_, String>(10)?,
            "orca_name": r.get::<_, String>(11)?,
            "orca_host": r.get::<_, String>(12)?,
            "orca_status": r.get::<_, String>(13)?,
            "updated_at": r.get::<_, f64>(14)?,
            "repo_name": r.get::<_, String>(15)?,
            "pr": pr,
            "project_state": pstates,
        }))
    };
    let rows = if let Some(rk) = repo_key {
        stmt.query_map(params![rk], map_row)
    } else {
        stmt.query_map([], map_row)
    }
    .map_err(|e| e.to_string())?;
    Ok(rows.flatten().collect())
}

fn collect_prs(conn: &Connection, repo_key: Option<&str>) -> Result<Vec<Value>, String> {
    let mut wt_by_branch: HashMap<(String, String), (String, bool)> = HashMap::new();
    {
        let sql = if repo_key.is_some() {
            "SELECT repo_key, branch, path, is_dirty FROM workspaces WHERE repo_key = ?1 ORDER BY is_main DESC, path ASC"
        } else {
            "SELECT repo_key, branch, path, is_dirty FROM workspaces ORDER BY is_main DESC, path ASC"
        };
        let mut stmt = conn.prepare(sql).map_err(|e| e.to_string())?;
        let map_row = |r: &rusqlite::Row| {
            Ok((
                r.get::<_, String>(0)?,
                r.get::<_, String>(1)?,
                r.get::<_, String>(2)?,
                r.get::<_, i64>(3)? != 0,
            ))
        };
        let rows = if let Some(rk) = repo_key {
            stmt.query_map(params![rk], map_row)
        } else {
            stmt.query_map([], map_row)
        }
        .map_err(|e| e.to_string())?;
        for (rk, br, path, dirty) in rows.flatten() {
            if !br.is_empty() {
                wt_by_branch.entry((rk, br)).or_insert((path, dirty));
            }
        }
    }

    let sql = if repo_key.is_some() {
        "SELECT p.repo_key, p.number, p.title, p.head_branch, p.base_branch, p.state, p.is_draft,
                p.merge_state, p.review_decision, p.checks_summary, p.url, p.updated_at, p.synced_at, r.name AS repo_name
         FROM prs p JOIN repos r ON r.repo_key = p.repo_key
         WHERE p.repo_key = ?1 ORDER BY r.name, p.number DESC"
    } else {
        "SELECT p.repo_key, p.number, p.title, p.head_branch, p.base_branch, p.state, p.is_draft,
                p.merge_state, p.review_decision, p.checks_summary, p.url, p.updated_at, p.synced_at, r.name AS repo_name
         FROM prs p JOIN repos r ON r.repo_key = p.repo_key
         ORDER BY r.name, p.number DESC"
    };
    let mut stmt = conn.prepare(sql).map_err(|e| e.to_string())?;
    let map_row = |r: &rusqlite::Row| {
        let rk: String = r.get(0)?;
        let head: String = r.get(3)?;
        let wt = if head.is_empty() {
            None
        } else {
            wt_by_branch.get(&(rk.clone(), head.clone()))
        };
        Ok(json!({
            "repo_key": rk,
            "number": r.get::<_, i64>(1)?,
            "title": r.get::<_, String>(2)?,
            "head_branch": head,
            "base_branch": r.get::<_, String>(4)?,
            "state": r.get::<_, String>(5)?,
            "is_draft": r.get::<_, i64>(6)?,
            "merge_state": r.get::<_, String>(7)?,
            "review_decision": r.get::<_, String>(8)?,
            "checks_summary": r.get::<_, String>(9)?,
            "url": r.get::<_, String>(10)?,
            "updated_at": r.get::<_, String>(11)?,
            "synced_at": r.get::<_, f64>(12)?,
            "repo_name": r.get::<_, String>(13)?,
            "worktree_path": wt.map(|(p, _)| Value::String(p.clone())).unwrap_or(Value::Null),
            "worktree_dirty": wt.map(|(_, d)| Value::Bool(*d)).unwrap_or(Value::Null),
        }))
    };
    let rows = if let Some(rk) = repo_key {
        stmt.query_map(params![rk], map_row)
    } else {
        stmt.query_map([], map_row)
    }
    .map_err(|e| e.to_string())?;
    Ok(rows.flatten().collect())
}

fn role_files(
    conn: &Connection,
    rkey: &str,
    wkey: &str,
    role: &str,
    order_by_len: bool,
    limit: i64,
) -> Result<Vec<String>, String> {
    let is_main = wkey == rkey;
    let order = if order_by_len {
        "length(rel_path), rel_path"
    } else {
        "rel_path"
    };
    let mut out = Vec::new();
    if is_main {
        let sql = format!(
            "SELECT rel_path FROM files WHERE repo_key = ?1 AND worktree_key = '' AND role = ?2 ORDER BY {order} LIMIT ?3"
        );
        let mut stmt = conn.prepare(&sql).map_err(|e| e.to_string())?;
        let rows = stmt
            .query_map(params![rkey, role, limit], |r| r.get::<_, String>(0))
            .map_err(|e| e.to_string())?;
        for r in rows.flatten() {
            out.push(r);
        }
    } else {
        let sql = format!(
            "SELECT rel_path FROM files f
             WHERE f.repo_key = ?1 AND f.role = ?2
               AND (f.worktree_key = ?3 OR (
                   f.worktree_key = ''
                   AND NOT EXISTS (SELECT 1 FROM files ov WHERE ov.repo_key = f.repo_key AND ov.worktree_key = ?3 AND ov.rel_path = f.rel_path)
                   AND NOT EXISTS (SELECT 1 FROM worktree_deleted wd WHERE wd.repo_key = f.repo_key AND wd.worktree_key = ?3 AND wd.rel_path = f.rel_path)
               ))
             ORDER BY {order} LIMIT ?4"
        );
        let mut stmt = conn.prepare(&sql).map_err(|e| e.to_string())?;
        let rows = stmt
            .query_map(params![rkey, role, wkey, limit], |r| r.get::<_, String>(0))
            .map_err(|e| e.to_string())?;
        for r in rows.flatten() {
            out.push(r);
        }
    }
    Ok(out)
}

#[allow(clippy::too_many_arguments)]
fn render_overview_text(
    repo_info: &RepoInfo,
    stats: &SyncStats,
    db_size_kb: f64,
    docs: &[String],
    entrypoints: &[String],
    verify_skills: &[String],
    workspaces: &[Value],
    prs: &[Value],
    states: &[Value],
    max_bytes: usize,
) -> String {
    let mut lines = Vec::new();
    let branch = if repo_info.current_branch.is_empty() {
        "detached"
    } else {
        repo_info.current_branch.as_str()
    };
    let cur_wkey = &repo_info.worktree_key;
    lines.push(format!(
        "repo: {} [{}] | files:{} syms:{} | db:{:.1}KB",
        repo_info.name, branch, stats.total_files, stats.total_symbols, db_size_kb
    ));
    if normalize_path_key(&repo_info.checkout_root) != repo_info.repo_key {
        lines.push(format!(
            "cwd: {} (main: {})",
            display_path(&repo_info.checkout_root),
            display_path(&repo_info.main_checkout)
        ));
    } else {
        lines.push(format!("root: {}", display_path(&repo_info.main_checkout)));
    }

    let mut key_bits = Vec::new();
    if !docs.is_empty() {
        key_bits.push(format!(
            "docs: {}",
            docs.iter().take(5).cloned().collect::<Vec<_>>().join(", ")
        ));
    }
    if !entrypoints.is_empty() {
        key_bits.push(format!(
            "entry: {}",
            entrypoints.iter().take(5).cloned().collect::<Vec<_>>().join(", ")
        ));
    }
    if !verify_skills.is_empty() {
        key_bits.push(format!(
            "verify: {}",
            verify_skills.iter().take(4).cloned().collect::<Vec<_>>().join(", ")
        ));
    }
    if !key_bits.is_empty() {
        lines.push(key_bits.join(" | "));
    }

    if !states.is_empty() {
        let state_bits: Vec<String> = states
            .iter()
            .take(3)
            .map(format_project_state_compact)
            .collect();
        let extra = if states.len() > 3 {
            format!(" (+{})", states.len() - 3)
        } else {
            String::new()
        };
        lines.push(format!("state: {}{}", state_bits.join("; "), extra));
    }

    if !prs.is_empty() {
        let mut pr_bits = Vec::new();
        for pr in prs.iter().take(4) {
            let mut meta = Vec::new();
            if pr.get("is_draft").and_then(Value::as_i64).unwrap_or(0) != 0 {
                meta.push("draft");
            }
            if let Some(ms) = pr.get("merge_state").and_then(Value::as_str).filter(|s| !s.is_empty()) {
                meta.push(ms);
            }
            if let Some(cs) = pr.get("checks_summary").and_then(Value::as_str).filter(|s| !s.is_empty()) {
                meta.push(cs);
            }
            let mstr = if meta.is_empty() {
                String::new()
            } else {
                format!(" ({})", meta.join(", "))
            };
            let num = pr.get("number").and_then(Value::as_i64).unwrap_or(0);
            let hb = pr.get("head_branch").and_then(Value::as_str).unwrap_or("");
            let title = cap_sig(pr.get("title").and_then(Value::as_str).unwrap_or(""), 42);
            pr_bits.push(format!("#{num}[{hb}] {title}{mstr}"));
        }
        let extra = if prs.len() > 4 {
            format!(" (+{})", prs.len() - 4)
        } else {
            String::new()
        };
        lines.push(format!("prs: {}{}", pr_bits.join("; "), extra));
    }

    if !workspaces.is_empty() {
        let mut interesting: Vec<&Value> = Vec::new();
        let mut detached_extra = 0usize;
        for wt in workspaces {
            let wkey = wt.get("worktree_key").and_then(Value::as_str).unwrap_or("");
            let is_cur = wkey == cur_wkey;
            let is_main = wt.get("is_main").and_then(Value::as_i64).unwrap_or(0) != 0;
            let is_detached = wt.get("is_detached").and_then(Value::as_i64).unwrap_or(0) != 0;
            let src = wt.get("source").and_then(Value::as_str).unwrap_or("git");
            let has_pr = wt.get("pr").is_some_and(|v| !v.is_null());
            if is_cur || is_main || !is_detached || src != "git" || has_pr {
                interesting.push(wt);
            } else {
                detached_extra += 1;
            }
        }
        interesting.sort_by_key(|w| {
            let wkey = w.get("worktree_key").and_then(Value::as_str).unwrap_or("");
            let has_pr = w.get("pr").is_some_and(|v| !v.is_null());
            let src = w.get("source").and_then(Value::as_str).unwrap_or("git");
            let is_main = w.get("is_main").and_then(Value::as_i64).unwrap_or(0) != 0;
            let br = w.get("branch").and_then(Value::as_str).unwrap_or("");
            let p = w.get("path").and_then(Value::as_str).unwrap_or("");
            (
                if wkey == cur_wkey { 0u8 } else { 1u8 },
                if has_pr { 0u8 } else { 1u8 },
                if src != "git" { 0u8 } else { 1u8 },
                if is_main { 0u8 } else { 1u8 },
                if br.is_empty() { p.to_string() } else { br.to_string() },
            )
        });
        let mut wt_lines = Vec::new();
        let mut shown = 0usize;
        for wt in interesting.iter().take(6) {
            shown += 1;
            let wkey = wt.get("worktree_key").and_then(Value::as_str).unwrap_or("");
            let tag = if wkey == cur_wkey { "*" } else { " " };
            let dirty = if wt.get("is_dirty").and_then(Value::as_i64).unwrap_or(0) != 0 {
                format!(
                    " dirty({})",
                    wt.get("dirty_count").and_then(Value::as_i64).unwrap_or(0)
                )
            } else {
                String::new()
            };
            let br = wt.get("branch").and_then(Value::as_str).unwrap_or("");
            let head = wt.get("head_sha").and_then(Value::as_str).unwrap_or("");
            let label = if br.is_empty() {
                format!("detached@{head}")
            } else {
                br.to_string()
            };
            let src_raw = wt.get("source").and_then(Value::as_str).unwrap_or("git");
            let src = if src_raw != "git" {
                format!(" [{src_raw}]")
            } else {
                String::new()
            };
            let pr_tag = wt
                .get("pr")
                .and_then(|v| v.get("number"))
                .and_then(Value::as_i64)
                .map(|n| format!(" PR#{n}"))
                .unwrap_or_default();
            let path_s = wt.get("path").and_then(Value::as_str).unwrap_or("");
            let short_p = path_s
                .trim_end_matches('/')
                .rsplit('/')
                .next()
                .filter(|s| !s.is_empty())
                .unwrap_or(path_s);
            wt_lines.push(format!("  {tag} {short_p} ({label}){dirty}{src}{pr_tag}"));
        }
        let omitted = (interesting.len() - shown) + detached_extra;
        let mut header = format!("worktrees ({}):", workspaces.len());
        if omitted > 0 {
            header.push_str(&format!(" (+{omitted} more)"));
        }
        lines.push(header);
        lines.extend(wt_lines);
    }

    truncate_utf8(&lines.join("\n"), max_bytes)
}

/// Direct library API for fast hook-injected overview generation.
pub fn build_overview(
    cwd: &Path,
    fast: bool,
    offline: bool,
    only_if_db_exists: bool,
) -> Option<String> {
    let repo_info = resolve_repo(cwd)?;
    let db_path = resolve_db_path(None, false, Some(&repo_info));
    if only_if_db_exists && !db_path.is_file() {
        return None;
    }
    let conn = connect_db(&db_path, false).ok()?;
    let no_orca = offline || fast;
    let stats = perform_sync(&conn, &repo_info, offline, no_orca, false, false, fast).ok()?;
    let rkey = &repo_info.repo_key;
    let wkey = &repo_info.worktree_key;
    let docs = role_files(&conn, rkey, wkey, "doc", true, 8).ok()?;
    let entrypoints = role_files(&conn, rkey, wkey, "entrypoint", true, 8).ok()?;
    let verify_skills = role_files(&conn, rkey, wkey, "verify-skill", false, 8).ok()?;
    let workspaces = collect_workspaces(&conn, Some(rkey)).ok()?;
    let prs = collect_prs(&conn, Some(rkey)).ok()?;
    let states = collect_project_states(&conn, Some(rkey)).ok()?;
    drop(conn);
    let db_kb = ((db_disk_bytes(&db_path) as f64 / 1024.0) * 100.0).round() / 100.0;
    let cap = if fast && offline {
        1200
    } else {
        DEFAULT_OVERVIEW_BYTES
    };
    Some(render_overview_text(
        &repo_info,
        &stats,
        db_kb,
        &docs,
        &entrypoints,
        &verify_skills,
        &workspaces,
        &prs,
        &states,
        cap,
    ))
}

fn query_symbols(
    conn: &Connection,
    term: &str,
    repo_key: Option<&str>,
    wt_key: Option<&str>,
    limit: usize,
) -> Result<Vec<QueryHit>, String> {
    let fts_q = build_fts_query(term);
    if fts_q.is_empty() {
        return Ok(Vec::new());
    }
    let mut sql = String::from(
        "SELECT s.rel_path, s.line, s.kind, s.name, s.signature, r.name AS repo_name
         FROM symbols_fts f
         JOIN symbols s ON s.id = f.rowid
         JOIN repos r ON r.repo_key = s.repo_key
         WHERE symbols_fts MATCH ?1",
    );
    let mut dyn_params: Vec<rusqlite::types::Value> = vec![fts_q.into()];
    if let Some(rk) = repo_key {
        dyn_params.push(rk.to_string().into());
        sql.push_str(&format!(" AND s.repo_key = ?{}", dyn_params.len()));
        if let Some(wk) = wt_key {
            if !wk.is_empty() && wk != rk {
                let p_wt = dyn_params.len() + 1;
                dyn_params.push(wk.to_string().into());
                sql.push_str(&format!(
                    " AND (s.worktree_key = ?{p_wt} OR (
                        s.worktree_key = ''
                        AND NOT EXISTS (SELECT 1 FROM files ov WHERE ov.repo_key = s.repo_key AND ov.worktree_key = ?{p_wt} AND ov.rel_path = s.rel_path)
                        AND NOT EXISTS (SELECT 1 FROM worktree_deleted wd WHERE wd.repo_key = s.repo_key AND wd.worktree_key = ?{p_wt} AND wd.rel_path = s.rel_path)
                    ))"
                ));
            } else {
                sql.push_str(" AND s.worktree_key = ''");
            }
        } else {
            sql.push_str(" AND s.worktree_key = ''");
        }
    } else {
        sql.push_str(
            " AND (s.worktree_key = '' OR NOT EXISTS (
                SELECT 1 FROM files fb WHERE fb.repo_key = s.repo_key AND fb.worktree_key = ''
            ))",
        );
    }
    dyn_params.push((limit.max(1) as i64).into());
    sql.push_str(&format!(
        " ORDER BY bm25(symbols_fts, 10.0, 3.0, 1.0), s.rel_path, s.line LIMIT ?{}",
        dyn_params.len()
    ));

    let Ok(mut stmt) = conn.prepare(&sql) else {
        return Ok(Vec::new());
    };
    let refs: Vec<&dyn rusqlite::ToSql> = dyn_params
        .iter()
        .map(|v| v as &dyn rusqlite::ToSql)
        .collect();
    let Ok(rows) = stmt.query_map(refs.as_slice(), |r| {
        Ok(QueryHit {
            rel_path: r.get(0)?,
            line: r.get(1)?,
            kind: r.get(2)?,
            name: r.get(3)?,
            signature: r.get(4)?,
            repo_name: r.get(5)?,
        })
    }) else {
        return Ok(Vec::new());
    };
    Ok(rows.flatten().collect())
}

fn list_symbols_plain(
    conn: &Connection,
    repo_key: Option<&str>,
    wt_key: Option<&str>,
    limit: usize,
) -> Result<Vec<QueryHit>, String> {
    let mut sql = String::from(
        "SELECT s.rel_path, s.line, s.kind, s.name, s.signature, r.name AS repo_name
         FROM symbols s JOIN repos r ON r.repo_key = s.repo_key WHERE 1=1",
    );
    let mut dyn_params: Vec<rusqlite::types::Value> = Vec::new();
    if let Some(rk) = repo_key {
        dyn_params.push(rk.to_string().into());
        sql.push_str(&format!(" AND s.repo_key = ?{}", dyn_params.len()));
        if let Some(wk) = wt_key {
            if !wk.is_empty() && wk != rk {
                let p_wt = dyn_params.len() + 1;
                dyn_params.push(wk.to_string().into());
                sql.push_str(&format!(
                    " AND (s.worktree_key = ?{p_wt} OR (
                        s.worktree_key = ''
                        AND NOT EXISTS (SELECT 1 FROM files ov WHERE ov.repo_key = s.repo_key AND ov.worktree_key = ?{p_wt} AND ov.rel_path = s.rel_path)
                        AND NOT EXISTS (SELECT 1 FROM worktree_deleted wd WHERE wd.repo_key = s.repo_key AND wd.worktree_key = ?{p_wt} AND wd.rel_path = s.rel_path)
                    ))"
                ));
            } else {
                sql.push_str(" AND s.worktree_key = ''");
            }
        } else {
            sql.push_str(" AND s.worktree_key = ''");
        }
    }
    dyn_params.push((limit.max(1) as i64).into());
    sql.push_str(&format!(
        " ORDER BY s.rel_path, s.line LIMIT ?{}",
        dyn_params.len()
    ));
    let mut stmt = conn.prepare(&sql).map_err(|e| e.to_string())?;
    let refs: Vec<&dyn rusqlite::ToSql> = dyn_params
        .iter()
        .map(|v| v as &dyn rusqlite::ToSql)
        .collect();
    let rows = stmt
        .query_map(refs.as_slice(), |r| {
            Ok(QueryHit {
                rel_path: r.get(0)?,
                line: r.get(1)?,
                kind: r.get(2)?,
                name: r.get(3)?,
                signature: r.get(4)?,
                repo_name: r.get(5)?,
            })
        })
        .map_err(|e| e.to_string())?;
    Ok(rows.flatten().collect())
}

#[derive(Default)]
struct CliOpts {
    as_json: bool,
    db: Option<String>,
    use_global: bool,
    offline: bool,
    no_orca: bool,
    force_prs: bool,
    fast: bool,
    max_bytes: usize,
    limit: usize,
    depth: usize,
    all_repos: bool,
    no_sync: bool,
    days: f64,
    format: String,
    positionals: Vec<String>,
}

fn parse_cli_args(args: &[String]) -> Result<(String, CliOpts), String> {
    let mut opts = CliOpts {
        max_bytes: DEFAULT_OVERVIEW_BYTES,
        limit: 15,
        depth: 2,
        days: DEFAULT_PRUNE_DAYS,
        format: "text".to_string(),
        ..Default::default()
    };
    let mut subcmd: Option<String> = None;
    let mut i = 0;
    while i < args.len() {
        let a = args[i].as_str();
        match a {
            "--json" => opts.as_json = true,
            "--global" => opts.use_global = true,
            "--offline" => opts.offline = true,
            "--no-orca" => opts.no_orca = true,
            "--force-prs" => opts.force_prs = true,
            "--fast" => opts.fast = true,
            "--all-repos" => opts.all_repos = true,
            "--no-sync" => opts.no_sync = true,
            "--db" => {
                i += 1;
                opts.db = Some(args.get(i).ok_or("--db requires a value")?.clone());
            }
            "--max-bytes" => {
                i += 1;
                opts.max_bytes = args
                    .get(i)
                    .ok_or("--max-bytes requires a value")?
                    .parse::<usize>()
                    .map_err(|_| "invalid --max-bytes")?;
            }
            "--depth" => {
                i += 1;
                opts.depth = args.get(i).ok_or("--depth requires a value")?
                    .parse::<usize>().map_err(|_| "invalid --depth")?;
            }
            "--limit" => {
                i += 1;
                opts.limit = args
                    .get(i)
                    .ok_or("--limit requires a value")?
                    .parse::<usize>()
                    .map_err(|_| "invalid --limit")?;
            }
            "--days" => {
                i += 1;
                opts.days = args
                    .get(i)
                    .ok_or("--days requires a value")?
                    .parse::<f64>()
                    .map_err(|_| "invalid --days")?;
            }
            "--format" => {
                i += 1;
                opts.format = args.get(i).ok_or("--format requires a value")?.clone();
                if opts.format.eq_ignore_ascii_case("json") {
                    opts.as_json = true;
                }
            }
            other if other.starts_with("--") => {
                if let Some(v) = other.strip_prefix("--db=") {
                    opts.db = Some(v.to_string());
                } else if let Some(v) = other.strip_prefix("--max-bytes=") {
                    opts.max_bytes = v.parse::<usize>().map_err(|_| "invalid --max-bytes")?;
                } else if let Some(v) = other.strip_prefix("--depth=") {
                    opts.depth = v.parse::<usize>().map_err(|_| "invalid --depth")?;
                } else if let Some(v) = other.strip_prefix("--limit=") {
                    opts.limit = v.parse::<usize>().map_err(|_| "invalid --limit")?;
                } else if let Some(v) = other.strip_prefix("--days=") {
                    opts.days = v.parse::<f64>().map_err(|_| "invalid --days")?;
                } else if let Some(v) = other.strip_prefix("--format=") {
                    opts.format = v.to_string();
                    if opts.format.eq_ignore_ascii_case("json") {
                        opts.as_json = true;
                    }
                } else {
                    return Err(format!("unknown flag: {other}"));
                }
            }
            other if other.starts_with('-') => return Err(format!("unknown flag: {other}")),
            pos => {
                if subcmd.is_none() {
                    subcmd = Some(pos.to_string());
                } else {
                    opts.positionals.push(pos.to_string());
                }
            }
        }
        i += 1;
    }
    let cmd = subcmd.ok_or_else(|| {
        "usage: workspace-map <sync|build|overview|query|workspaces|worktrees|prs|prune|status|symbols> ...".to_string()
    })?;
    Ok((cmd, opts))
}

fn run_cli_inner(args: &[String]) -> Result<i32, String> {
    let (cmd, opts) = parse_cli_args(args)?;
    match cmd.as_str() {
        "intel" => {
            let task = opts.positionals.first().ok_or("intel requires <task> [path]")?;
            if opts.positionals.len() > 2 { return Err("intel accepts <task> [path]".into()); }
            let root = Path::new(opts.positionals.get(1).map(String::as_str).unwrap_or("."));
            let intel = build_task_intelligence(root, task, opts.max_bytes, opts.depth)?;
            if opts.as_json {
                println!("{}", serde_json::to_string_pretty(&intel).map_err(|e| e.to_string())?);
            } else {
                println!("Predicted risk: {} / 100; reasoning effort: {}",
                    intel["risk_score"], intel["reasoning_effort"].as_str().unwrap_or("medium"));
                print!("{}", intel["context"].as_str().unwrap_or(""));
                println!("Coverage: {}", intel["coverage"]);
            }
            Ok(0)
        }
        "sync" | "build" => {
            let path = opts.positionals.first().map(String::as_str).unwrap_or(".");
            let repo_info = resolve_repo(Path::new(path))
                .ok_or_else(|| format!("not inside a git repository: {path}"))?;
            let db_path = resolve_db_path(opts.db.as_deref(), opts.use_global, Some(&repo_info));
            let conn = connect_db(&db_path, false)?;
            let stats = perform_sync(
                &conn,
                &repo_info,
                opts.offline,
                opts.no_orca,
                opts.force_prs,
                opts.use_global,
                opts.fast,
            )?;
            drop(conn);
            let db_kb = ((db_disk_bytes(&db_path) as f64 / 1024.0) * 100.0).round() / 100.0;
            if opts.as_json {
                let mut v = serde_json::to_value(&stats).expect("valid json");
                if let Some(obj) = v.as_object_mut() {
                    obj.insert("db_path".into(), json!(display_path(&db_path)));
                    obj.insert("db_size_kb".into(), json!(db_kb));
                }
                println!("{}", serde_json::to_string_pretty(&v).expect("valid json"));
            } else {
                println!(
                    "synced {} [{}]: {} indexed, {} skipped, {} removed ({} files, {} symbols, {} worktrees, {} prs, {} states) | db {:.1} KB in {}ms",
                    stats.repo,
                    stats.branch,
                    stats.files_indexed,
                    stats.files_skipped,
                    stats.files_removed,
                    stats.total_files,
                    stats.total_symbols,
                    stats.workspaces_count,
                    stats.prs_count,
                    stats.project_states,
                    db_kb,
                    stats.elapsed_ms
                );
            }
            Ok(0)
        }
        "overview" => {
            let path = opts.positionals.first().map(String::as_str).unwrap_or(".");
            let repo_info = resolve_repo(Path::new(path))
                .ok_or_else(|| format!("not inside a git repository: {path}"))?;
            let db_path = resolve_db_path(opts.db.as_deref(), opts.use_global, Some(&repo_info));
            let conn = connect_db(&db_path, false)?;
            let stats = perform_sync(
                &conn,
                &repo_info,
                opts.offline,
                opts.no_orca,
                false,
                opts.use_global,
                opts.fast,
            )?;
            let rkey = &repo_info.repo_key;
            let wkey = &repo_info.worktree_key;
            let docs = role_files(&conn, rkey, wkey, "doc", true, 8)?;
            let entrypoints = role_files(&conn, rkey, wkey, "entrypoint", true, 8)?;
            let verify_skills = role_files(&conn, rkey, wkey, "verify-skill", false, 8)?;
            let workspaces = collect_workspaces(&conn, Some(rkey))?;
            let prs = collect_prs(&conn, Some(rkey))?;
            let states = collect_project_states(&conn, Some(rkey))?;
            drop(conn);
            let db_kb = ((db_disk_bytes(&db_path) as f64 / 1024.0) * 100.0).round() / 100.0;
            let overview_text = render_overview_text(
                &repo_info,
                &stats,
                db_kb,
                &docs,
                &entrypoints,
                &verify_skills,
                &workspaces,
                &prs,
                &states,
                opts.max_bytes,
            );
            if opts.as_json {
                let payload = json!({
                    "repo": repo_info.name,
                    "repo_key": repo_info.repo_key,
                    "branch": if repo_info.current_branch.is_empty() { "detached" } else { &repo_info.current_branch },
                    "checkout": display_path(&repo_info.checkout_root),
                    "main_checkout": display_path(&repo_info.main_checkout),
                    "db_path": display_path(&db_path),
                    "db_size_kb": db_kb,
                    "sync": stats,
                    "docs": docs,
                    "entrypoints": entrypoints,
                    "verify_skills": verify_skills,
                    "workspaces": workspaces,
                    "prs": prs,
                    "project_state": states,
                    "overview_text": overview_text,
                });
                println!("{}", serde_json::to_string_pretty(&payload).expect("valid json"));
            } else {
                println!("{overview_text}");
            }
            Ok(0)
        }
        "query" => {
            let term = opts
                .positionals
                .first()
                .ok_or("query requires <term>")?
                .clone();
            let path = opts.positionals.get(1).map(String::as_str).unwrap_or(".");
            let repo_info = resolve_repo(Path::new(path));
            let db_path = resolve_db_path(opts.db.as_deref(), opts.use_global, repo_info.as_ref());
            let mut just_synced = false;
            if !db_path.exists() {
                let Some(ref info) = repo_info else {
                    return Err(format!("index DB does not exist: {}", db_path.display()));
                };
                let conn = connect_db(&db_path, false)?;
                perform_sync(&conn, info, true, true, false, false, true)?;
                just_synced = true;
            }
            let conn = connect_db(&db_path, opts.no_sync)?;
            let mut repo_key = if opts.all_repos {
                None
            } else {
                repo_info.as_ref().map(|r| r.repo_key.clone())
            };
            let mut wt_key = if repo_key.is_some() {
                repo_info.as_ref().map(|r| r.worktree_key.clone())
            } else {
                None
            };
            if let Some(ref info) = repo_info {
                let exists: bool = conn
                    .query_row(
                        "SELECT 1 FROM repos WHERE repo_key = ?1",
                        params![info.repo_key],
                        |_| Ok(true),
                    )
                    .unwrap_or(false);
                if !exists && opts.db.is_some() {
                    if repo_key.as_deref() == Some(info.repo_key.as_str()) {
                        repo_key = None;
                        wt_key = None;
                    }
                } else if !exists && !opts.no_sync && !just_synced {
                    perform_sync(&conn, info, true, true, false, false, true)?;
                } else if exists && !opts.no_sync && !just_synced {
                    let fs = sync_files_and_symbols(&conn, info)?;
                    conn.execute(
                        "UPDATE repos SET file_count = ?1, symbol_count = ?2, last_sync_ts = ?3 WHERE repo_key = ?4",
                        params![fs.total_files as i64, fs.total_symbols as i64, now_f64(), info.repo_key],
                    )
                    .map_err(|e| e.to_string())?;
                }
            }
            let results = query_symbols(
                &conn,
                &term,
                repo_key.as_deref(),
                wt_key.as_deref(),
                opts.limit,
            )?;
            if opts.as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({
                        "query": term,
                        "count": results.len(),
                        "results": results,
                    }))
                    .expect("checked invariant")
                );
            } else {
                let unique_repos: HashSet<&str> =
                    results.iter().map(|r| r.repo_name.as_str()).collect();
                let multi_repo = opts.all_repos && unique_repos.len() > 1;
                for r in &results {
                    let prefix = if multi_repo {
                        format!("[{}] ", r.repo_name)
                    } else {
                        String::new()
                    };
                    println!("{}{}:{} {} {}", prefix, r.rel_path, r.line, r.kind, r.signature);
                }
                if results.is_empty() {
                    println!("no matches for '{term}'");
                }
            }
            Ok(0)
        }
        "symbols" => {
            let first = opts.positionals.first().map(String::as_str);
            let (term_opt, path) = match first {
                Some(f) if Path::new(f).is_dir() => (None, f),
                Some(f) => (
                    Some(f.to_string()),
                    opts.positionals.get(1).map(String::as_str).unwrap_or("."),
                ),
                None => (None, "."),
            };
            let repo_info = resolve_repo(Path::new(path));
            let db_path = resolve_db_path(opts.db.as_deref(), opts.use_global, repo_info.as_ref());
            if !db_path.exists() {
                if let Some(ref info) = repo_info {
                    let conn = connect_db(&db_path, false)?;
                    perform_sync(&conn, info, true, true, false, false, true)?;
                } else {
                    return Err(format!("index DB does not exist: {}", db_path.display()));
                }
            }
            let conn = connect_db(&db_path, opts.no_sync)?;
            let rk = if opts.all_repos {
                None
            } else {
                repo_info.as_ref().map(|r| r.repo_key.as_str())
            };
            let wk = if rk.is_some() {
                repo_info.as_ref().map(|r| r.worktree_key.as_str())
            } else {
                None
            };
            let results = if let Some(ref t) = term_opt {
                query_symbols(&conn, t, rk, wk, opts.limit)?
            } else {
                list_symbols_plain(&conn, rk, wk, opts.limit)?
            };
            if opts.as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({
                        "count": results.len(),
                        "results": results,
                    }))
                    .expect("valid json")
                );
            } else {
                for r in &results {
                    println!("{}:{} {} {}", r.rel_path, r.line, r.kind, r.signature);
                }
            }
            Ok(0)
        }
        "status" => {
            let path = opts.positionals.first().map(String::as_str).unwrap_or(".");
            let repo_info = resolve_repo(Path::new(path));
            let db_path = resolve_db_path(opts.db.as_deref(), opts.use_global, repo_info.as_ref());
            let exists = db_path.is_file();
            let mut total_files = 0usize;
            let mut total_symbols = 0usize;
            let mut workspaces_count = 0usize;
            let mut prs_count = 0usize;
            if exists {
                if let Ok(conn) = connect_db(&db_path, true) {
                    if let Some(ref info) = repo_info {
                        if let Ok((f, s)) =
                            active_view_counts(&conn, &info.repo_key, &info.worktree_key)
                        {
                            total_files = f;
                            total_symbols = s;
                        }
                        workspaces_count = conn
                            .query_row(
                                "SELECT COUNT(*) FROM workspaces WHERE repo_key = ?1",
                                params![info.repo_key],
                                |r| r.get::<_, i64>(0),
                            )
                            .unwrap_or(0) as usize;
                        prs_count = conn
                            .query_row(
                                "SELECT COUNT(*) FROM prs WHERE repo_key = ?1",
                                params![info.repo_key],
                                |r| r.get::<_, i64>(0),
                            )
                            .unwrap_or(0) as usize;
                    }
                }
            }
            let db_kb = ((db_disk_bytes(&db_path) as f64 / 1024.0) * 100.0).round() / 100.0;
            if opts.as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({
                        "exists": exists,
                        "db_path": display_path(&db_path),
                        "db_size_kb": db_kb,
                        "repo": repo_info.as_ref().map(|r| r.name.as_str()).unwrap_or(""),
                        "branch": repo_info.as_ref().map(|r| r.current_branch.as_str()).unwrap_or(""),
                        "total_files": total_files,
                        "total_symbols": total_symbols,
                        "workspaces_count": workspaces_count,
                        "prs_count": prs_count,
                    }))
                    .expect("checked invariant")
                );
            } else if exists {
                println!(
                    "workspace-map: {} ({} files, {} symbols, {} worktrees, {} prs, {:.1} KB)",
                    display_path(&db_path),
                    total_files,
                    total_symbols,
                    workspaces_count,
                    prs_count,
                    db_kb
                );
            } else {
                println!("workspace-map: not initialized ({})", display_path(&db_path));
            }
            Ok(0)
        }
        "workspaces" | "worktrees" => {
            let path = opts.positionals.first().map(String::as_str).unwrap_or(".");
            let repo_info = resolve_repo(Path::new(path));
            let db_path = resolve_db_path(opts.db.as_deref(), opts.use_global, repo_info.as_ref());
            let mut just_synced = false;
            if !db_path.exists() {
                let Some(ref info) = repo_info else {
                    return Err(format!("index DB does not exist: {}", db_path.display()));
                };
                let conn = connect_db(&db_path, false)?;
                perform_sync(&conn, info, true, opts.no_orca, false, opts.use_global, opts.fast)?;
                just_synced = true;
            }
            let conn = connect_db(&db_path, false)?;
            let mut repo_key = if opts.all_repos {
                None
            } else {
                repo_info.as_ref().map(|r| r.repo_key.clone())
            };
            if let Some(ref info) = repo_info {
                let exists: bool = conn
                    .query_row(
                        "SELECT 1 FROM repos WHERE repo_key = ?1",
                        params![info.repo_key],
                        |_| Ok(true),
                    )
                    .unwrap_or(false);
                if !exists && opts.db.is_some() {
                    if repo_key.as_deref() == Some(info.repo_key.as_str()) {
                        repo_key = None;
                    }
                } else if !exists && !just_synced {
                    perform_sync(&conn, info, true, opts.no_orca, false, opts.use_global, opts.fast)?;
                } else if exists && !just_synced {
                    sync_workspaces(&conn, info, opts.no_orca, opts.use_global, opts.fast)?;
                    sync_project_state(&conn, info)?;
                }
            }
            let items = collect_workspaces(&conn, repo_key.as_deref())?;
            if opts.as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({
                        "count": items.len(),
                        "workspaces": items,
                    }))
                    .expect("valid json")
                );
            } else {
                for wt in &items {
                    let br = wt.get("branch").and_then(Value::as_str).unwrap_or("");
                    let head = wt.get("head_sha").and_then(Value::as_str).unwrap_or("");
                    let branch = if br.is_empty() {
                        format!("detached@{head}")
                    } else {
                        br.to_string()
                    };
                    let dirty = if wt.get("is_dirty").and_then(Value::as_i64).unwrap_or(0) != 0 {
                        format!(
                            "dirty({})",
                            wt.get("dirty_count").and_then(Value::as_i64).unwrap_or(0)
                        )
                    } else {
                        "clean".to_string()
                    };
                    let path_s = wt.get("path").and_then(Value::as_str).unwrap_or("");
                    let src = wt.get("source").and_then(Value::as_str).unwrap_or("git");
                    let pr_s = wt
                        .get("pr")
                        .and_then(|p| p.get("number"))
                        .and_then(Value::as_i64)
                        .map(|n| format!(" PR#{n}"))
                        .unwrap_or_default();
                    println!("{path_s} [{branch}] {dirty} ({src}){pr_s}");
                }
                if items.is_empty() {
                    println!("no workspaces indexed");
                }
            }
            Ok(0)
        }
        "prs" => {
            let path = opts.positionals.first().map(String::as_str).unwrap_or(".");
            let repo_info = resolve_repo(Path::new(path));
            let db_path = resolve_db_path(opts.db.as_deref(), opts.use_global, repo_info.as_ref());
            if !db_path.exists() {
                if let Some(ref info) = repo_info {
                    let conn = connect_db(&db_path, false)?;
                    perform_sync(
                        &conn,
                        info,
                        opts.offline,
                        true,
                        opts.force_prs,
                        opts.use_global,
                        true,
                    )?;
                } else {
                    return Err(format!("index DB does not exist: {}", db_path.display()));
                }
            }
            let conn = connect_db(&db_path, false)?;
            let mut repo_key = if opts.all_repos {
                None
            } else {
                repo_info.as_ref().map(|r| r.repo_key.clone())
            };
            if let Some(ref info) = repo_info {
                let exists: bool = conn
                    .query_row(
                        "SELECT 1 FROM repos WHERE repo_key = ?1",
                        params![info.repo_key],
                        |_| Ok(true),
                    )
                    .unwrap_or(false);
                if !exists && opts.db.is_some() {
                    if repo_key.as_deref() == Some(info.repo_key.as_str()) {
                        repo_key = None;
                    }
                } else {
                    if !exists {
                        upsert_repo_row(&conn, info, true)?;
                    }
                    sync_prs(&conn, info, opts.offline, opts.force_prs)?;
                }
            }
            let items = collect_prs(&conn, repo_key.as_deref())?;
            if opts.as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({
                        "count": items.len(),
                        "prs": items,
                    }))
                    .expect("valid json")
                );
            } else {
                for pr in &items {
                    let draft = if pr.get("is_draft").and_then(Value::as_i64).unwrap_or(0) != 0 {
                        "draft "
                    } else {
                        ""
                    };
                    let mut bits = Vec::new();
                    for k in ["merge_state", "review_decision", "checks_summary"] {
                        if let Some(v) = pr.get(k).and_then(Value::as_str).filter(|s| !s.is_empty()) {
                            bits.push(v);
                        }
                    }
                    let status_str = if bits.is_empty() {
                        pr.get("state").and_then(Value::as_str).unwrap_or("OPEN").to_string()
                    } else {
                        bits.join(", ")
                    };
                    let wt_str = pr
                        .get("worktree_path")
                        .and_then(Value::as_str)
                        .unwrap_or("none");
                    println!(
                        "#{} [{}{}->{}] {} | {} | wt={}",
                        pr.get("number").and_then(Value::as_i64).unwrap_or(0),
                        draft,
                        pr.get("head_branch").and_then(Value::as_str).unwrap_or(""),
                        pr.get("base_branch").and_then(Value::as_str).unwrap_or(""),
                        pr.get("title").and_then(Value::as_str).unwrap_or(""),
                        status_str,
                        wt_str
                    );
                }
                if items.is_empty() {
                    println!("no open PRs indexed");
                }
            }
            Ok(0)
        }
        "prune" => {
            let repo_info = resolve_repo(Path::new("."));
            let db_path = resolve_db_path(opts.db.as_deref(), opts.use_global, repo_info.as_ref());
            if !db_path.exists() {
                let payload = json!({
                    "db_path": display_path(&db_path),
                    "dropped_repos": 0,
                    "dropped_workspaces": 0,
                    "dropped_prs": 0,
                    "dropped_states": 0,
                    "before_bytes": 0,
                    "after_bytes": 0,
                    "reclaimed_bytes": 0,
                });
                if opts.as_json {
                    println!("{}", serde_json::to_string_pretty(&payload).expect("valid json"));
                } else {
                    println!("prune: nothing to prune ({} does not exist)", db_path.display());
                }
                return Ok(0);
            }
            let before_bytes = db_disk_bytes(&db_path);
            let cutoff = now_f64() - (opts.days.max(0.0) * 86400.0);
            let mut conn = connect_db(&db_path, false)?;
            let tx = conn
                .transaction_with_behavior(TransactionBehavior::Immediate)
                .map_err(|e| e.to_string())?;
            let mut wt_max_by_repo: HashMap<String, f64> = HashMap::new();
            {
                let mut stmt = tx
                    .prepare("SELECT repo_key, MAX(updated_at) FROM workspaces GROUP BY repo_key")
                    .map_err(|e| e.to_string())?;
                let rows = stmt
                    .query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, Option<f64>>(1)?.unwrap_or(0.0))))
                    .map_err(|e| e.to_string())?;
                for (k, v) in rows.flatten() {
                    wt_max_by_repo.insert(k, v);
                }
            }
            let mut drop_repos = Vec::new();
            {
                let mut stmt = tx
                    .prepare("SELECT repo_key, main_checkout, last_sync_ts, last_pr_sync_ts FROM repos")
                    .map_err(|e| e.to_string())?;
                let rows = stmt
                    .query_map([], |r| {
                        Ok((
                            r.get::<_, String>(0)?,
                            r.get::<_, String>(1)?,
                            r.get::<_, f64>(2)?,
                            r.get::<_, f64>(3)?,
                        ))
                    })
                    .map_err(|e| e.to_string())?;
                for (rk, mc, lts, lpr_ts) in rows.flatten() {
                    let mut last_ts = lts.max(lpr_ts);
                    if last_ts <= 0.0 {
                        last_ts = wt_max_by_repo.get(&rk).copied().unwrap_or(0.0);
                    }
                    let stale = (last_ts <= 0.0 && opts.days >= 0.0) || (last_ts > 0.0 && last_ts < cutoff);
                    if !Path::new(&mc).is_dir() || stale {
                        drop_repos.push(rk);
                    }
                }
            }
            for rk in &drop_repos {
                tx.execute("DELETE FROM repos WHERE repo_key = ?1", params![rk])
                    .map_err(|e| e.to_string())?;
            }

            let mut drop_wts = Vec::new();
            {
                let mut stmt = tx
                    .prepare("SELECT repo_key, worktree_key, path, updated_at FROM workspaces")
                    .map_err(|e| e.to_string())?;
                let rows = stmt
                    .query_map([], |r| {
                        Ok((
                            r.get::<_, String>(0)?,
                            r.get::<_, String>(1)?,
                            r.get::<_, String>(2)?,
                            r.get::<_, f64>(3)?,
                        ))
                    })
                    .map_err(|e| e.to_string())?;
                for (rk, wk, p, uts) in rows.flatten() {
                    let stale = uts > 0.0 && uts < cutoff;
                    if !Path::new(&p).is_dir() || stale {
                        drop_wts.push((rk, wk));
                    }
                }
            }
            for (rk, wk) in &drop_wts {
                tx.execute("DELETE FROM workspaces WHERE worktree_key = ?1", params![wk])
                    .map_err(|e| e.to_string())?;
                if wk != rk {
                    tx.execute(
                        "DELETE FROM files WHERE repo_key = ?1 AND worktree_key = ?2",
                        params![rk, wk],
                    )
                    .map_err(|e| e.to_string())?;
                    tx.execute(
                        "DELETE FROM worktree_deleted WHERE repo_key = ?1 AND worktree_key = ?2",
                        params![rk, wk],
                    )
                    .map_err(|e| e.to_string())?;
                }
            }
            let dropped_prs = tx
                .execute("DELETE FROM prs WHERE synced_at > 0 AND synced_at < ?1", params![cutoff])
                .map_err(|e| e.to_string())?;
            let dropped_states = tx
                .execute(
                    "DELETE FROM project_state WHERE updated_at > 0 AND updated_at < ?1",
                    params![cutoff],
                )
                .map_err(|e| e.to_string())?;
            tx.commit().map_err(|e| e.to_string())?;
            let _ = conn.execute("INSERT INTO symbols_fts(symbols_fts) VALUES('optimize')", []);
            let _ = conn.execute_batch("PRAGMA wal_checkpoint(TRUNCATE); VACUUM;");
            drop(conn);

            let after_bytes = db_disk_bytes(&db_path);
            let reclaimed = before_bytes.saturating_sub(after_bytes);
            let payload = json!({
                "db_path": display_path(&db_path),
                "dropped_repos": drop_repos.len(),
                "dropped_workspaces": drop_wts.len(),
                "dropped_prs": dropped_prs,
                "dropped_states": dropped_states,
                "before_bytes": before_bytes,
                "after_bytes": after_bytes,
                "reclaimed_bytes": reclaimed,
            });
            if opts.as_json {
                println!("{}", serde_json::to_string_pretty(&payload).expect("valid json"));
            } else {
                println!(
                    "pruned: repos={} workspaces={} prs={} states={} | reclaimed {} bytes ({} -> {})",
                    drop_repos.len(),
                    drop_wts.len(),
                    dropped_prs,
                    dropped_states,
                    reclaimed,
                    before_bytes,
                    after_bytes
                );
            }
            Ok(0)
        }
        other => Err(format!("unknown workspace-map subcommand: {other}")),
    }
}

pub fn run_cli(args: &[String]) -> ExitCode {
    match run_cli_inner(args) {
        Ok(code) => ExitCode::from(code as u8),
        Err(msg) => {
            eprintln!("workspace-map: {msg}");
            ExitCode::from(1)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use dmb_core::crypto::random_hex;
    use dmb_core::git::git;

    fn mk_temp_repo(prefix: &str) -> PathBuf {
        let dir = env::temp_dir().join(format!("dmb-wmap-{prefix}-{}", random_hex(6)));
        fs::create_dir_all(&dir).unwrap();
        assert_eq!(git(&dir, &["init", "-b", "main"]).code, 0);
        assert_eq!(git(&dir, &["config", "user.email", "t@example.com"]).code, 0);
        assert_eq!(git(&dir, &["config", "user.name", "Test"]).code, 0);
        assert_eq!(
            git(&dir, &["remote", "add", "origin", "https://github.com/acme/demo-app.git"]).code,
            0
        );
        dir
    }

    #[test]
    fn symbol_extractors_cover_python_rust_ts_go_c_md() {
        let py = extract_symbols(
            "python",
            "class Engine(Base):\n    async def run(self, x: int) -> bool:\n        return True\ndef top():\n    pass\n",
        );
        assert_eq!(py.len(), 3);
        assert_eq!(py[0].0, "Engine");
        assert_eq!(py[1].0, "Engine.run");
        assert_eq!(py[1].1, "method");
        assert_eq!(py[2].0, "top");

        let rs = extract_symbols("rust", "pub struct Foo;\npub async fn bar(x: i32) -> i32 { x }\nimpl Foo {}\n");
        assert_eq!(rs.len(), 3);
        assert_eq!(rs[0].0, "Foo");
        assert_eq!(rs[1].0, "bar");
        assert_eq!(rs[2].1, "impl");

        let ts = extract_symbols("typescript", "export interface Item { id: string }\nexport const runTask = async (a: number) => a;\n");
        assert_eq!(ts.len(), 2);
        assert_eq!(ts[0].0, "Item");
        assert_eq!(ts[1].0, "runTask");

        let go = extract_symbols("go", "type Svc struct {}\nfunc (s *Svc) Serve(x int) {}\n");
        assert_eq!(go.len(), 2);
        assert_eq!(go[1].1, "method");

        let md = extract_symbols("markdown", "# Title\n```md\n# NotHeading\n```\n## Section\n");
        assert_eq!(md.len(), 2);
        assert_eq!(md[0].0, "Title");
        assert_eq!(md[1].0, "Section");
    }

    #[test]
    fn sync_query_overview_and_worktree_isolation() {
        let root = mk_temp_repo("iso");
        fs::write(root.join("README.md"), "# Demo App\n\n## Architecture\nDetails.\n").unwrap();
        fs::write(root.join("shared.py"), "def shared_unchanged():\n    return 1\n").unwrap();
        fs::write(root.join("core.py"), "def main_branch_fn():\n    return 'main'\n").unwrap();
        fs::write(root.join("only_main.py"), "def stay_on_main():\n    return True\n").unwrap();
        assert_eq!(git(&root, &["add", "."]).code, 0);
        assert_eq!(git(&root, &["commit", "-m", "init"]).code, 0);

        let wt_b = root.parent().unwrap().join(format!("dmb-wmap-wt-{}", random_hex(6)));
        assert_eq!(
            git(&root, &["worktree", "add", "-b", "feat/b", &wt_b.to_string_lossy()]).code,
            0
        );
        fs::write(wt_b.join("core.py"), "def feat_b_fn():\n    return 'b'\n").unwrap();
        fs::write(wt_b.join("only_b.py"), "def b_only_helper():\n    return 2\n").unwrap();
        assert_eq!(git(&wt_b, &["rm", "-f", "only_main.py"]).code, 0);
        assert_eq!(git(&wt_b, &["add", "."]).code, 0);
        assert_eq!(git(&wt_b, &["commit", "-m", "feat b"]).code, 0);

        let db_path = root.join(".scratch").join("workspace-map.db");
        let main_info = resolve_repo(&root).unwrap();
        let b_info = resolve_repo(&wt_b).unwrap();
        assert_eq!(main_info.repo_key, b_info.repo_key);

        let conn = connect_db(&db_path, false).unwrap();
        let s1 = perform_sync(&conn, &main_info, true, true, false, false, true).unwrap();
        assert_eq!(s1.files_indexed, 4);
        assert_eq!(s1.files_skipped, 0);

        let s2 = perform_sync(&conn, &main_info, true, true, false, false, true).unwrap();
        assert_eq!(s2.files_indexed, 0);
        assert_eq!(s2.files_skipped, 4);

        let sb = perform_sync(&conn, &b_info, true, true, false, false, true).unwrap();
        assert_eq!(sb.files_indexed, 2); // core.py + only_b.py
        assert_eq!(sb.files_skipped, 2); // README.md + shared.py inherited from baseline

        // Main sees main_branch_fn and stay_on_main, not b_only_helper
        let q_main = query_symbols(&conn, "main_branch_fn", Some(&main_info.repo_key), Some(&main_info.worktree_key), 10).unwrap();
        assert_eq!(q_main.len(), 1);
        let q_main_no_b = query_symbols(&conn, "b_only_helper", Some(&main_info.repo_key), Some(&main_info.worktree_key), 10).unwrap();
        assert_eq!(q_main_no_b.len(), 0);

        // Worktree B sees feat_b_fn, b_only_helper, shared_unchanged, NOT main_branch_fn or stay_on_main
        assert_eq!(query_symbols(&conn, "feat_b_fn", Some(&b_info.repo_key), Some(&b_info.worktree_key), 10).unwrap().len(), 1);
        assert_eq!(query_symbols(&conn, "b_only_helper", Some(&b_info.repo_key), Some(&b_info.worktree_key), 10).unwrap().len(), 1);
        assert_eq!(query_symbols(&conn, "shared_unchanged", Some(&b_info.repo_key), Some(&b_info.worktree_key), 10).unwrap().len(), 1);
        assert_eq!(query_symbols(&conn, "main_branch_fn", Some(&b_info.repo_key), Some(&b_info.worktree_key), 10).unwrap().len(), 0);
        assert_eq!(query_symbols(&conn, "stay_on_main", Some(&b_info.repo_key), Some(&b_info.worktree_key), 10).unwrap().len(), 0);

        // Shared file stored only ONCE in files table
        let shared_rows: i64 = conn
            .query_row("SELECT COUNT(*) FROM files WHERE rel_path = 'shared.py'", [], |r| r.get(0))
            .unwrap();
        assert_eq!(shared_rows, 1);
        drop(conn);

        let ov = build_overview(&root, true, true, false).unwrap();
        assert!(ov.contains("acme/demo-app"));
        assert!(ov.len() <= 1200);

        let _ = fs::remove_dir_all(&wt_b);
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn concurrent_multi_worktree_sync_succeeds_with_busy_timeout_and_atomic_tx() {
        let root = mk_temp_repo("conc");
        fs::write(root.join("alpha.py"), "def alpha_fn():\n    return 1\n").unwrap();
        fs::write(root.join("beta.py"), "def beta_fn():\n    return 2\n").unwrap();
        assert_eq!(git(&root, &["add", "."]).code, 0);
        assert_eq!(git(&root, &["commit", "-m", "init"]).code, 0);

        let db_path = root.join(".scratch").join("workspace-map.db");
        let main_info = resolve_repo(&root).unwrap();
        let conn = connect_db(&db_path, false).unwrap();
        let timeout_ms: i64 = conn
            .query_row("PRAGMA busy_timeout", [], |r| r.get(0))
            .unwrap();
        assert!(timeout_ms >= 5000, "busy_timeout was {timeout_ms}");
        drop(conn);

        // Spawn 4 concurrent threads hammering perform_sync against the shared WAL DB.
        let handles: Vec<_> = (0..4)
            .map(|_| {
                let dbp = db_path.clone();
                let info = main_info.clone();
                std::thread::spawn(move || {
                    let c = connect_db(&dbp, false)?;
                    perform_sync(&c, &info, true, true, false, false, true)
                })
            })
            .collect();
        for h in handles {
            let res = h.join().expect("thread join");
            assert!(res.is_ok(), "concurrent perform_sync failed: {:?}", res.err());
        }

        let verify_conn = connect_db(&db_path, true).unwrap();
        let ro_timeout: i64 = verify_conn
            .query_row("PRAGMA busy_timeout", [], |r| r.get(0))
            .unwrap();
        assert!(ro_timeout >= 5000);
        assert_eq!(
            query_symbols(
                &verify_conn,
                "alpha_fn",
                Some(&main_info.repo_key),
                Some(&main_info.worktree_key),
                10
            )
            .unwrap()
            .len(),
            1
        );
        drop(verify_conn);
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn summarize_checks_and_prune_preserves_freshly_pr_synced_repo() {
        let rollup = json!([
            {"conclusion": "SUCCESS"},
            {"conclusion": "FAILURE"},
            {"conclusion": "", "status": "IN_PROGRESS"},
            {"conclusion": "PENDING"}
        ]);
        assert_eq!(summarize_checks(Some(&rollup)), "fail:1,pending:2,pass:1");

        let fresh_repo = mk_temp_repo("prune-fresh-pr");
        let stale_repo = mk_temp_repo("prune-stale");
        let db_path = fresh_repo.join(".scratch").join("workspace-map.db");
        let fresh_info = resolve_repo(&fresh_repo).unwrap();
        let stale_info = resolve_repo(&stale_repo).unwrap();

        let conn = connect_db(&db_path, false).unwrap();
        upsert_repo_row(&conn, &fresh_info, false).unwrap();
        conn.execute(
            "UPDATE repos SET last_pr_sync_ts = ?1 WHERE repo_key = ?2",
            params![now_f64(), fresh_info.repo_key],
        )
        .unwrap();
        upsert_repo_row(&conn, &stale_info, false).unwrap();
        conn.execute(
            "UPDATE repos SET last_sync_ts = 1.0, last_pr_sync_ts = 1.0 WHERE repo_key = ?1",
            params![stale_info.repo_key],
        )
        .unwrap();
        drop(conn);

        assert_eq!(
            run_cli_inner(&[
                "prune".into(),
                "--db".into(),
                db_path.to_string_lossy().into_owned(),
                "--days".into(),
                "30".into(),
                "--json".into(),
            ])
            .unwrap(),
            0
        );

        let check_conn = connect_db(&db_path, true).unwrap();
        let fresh_exists: i64 = check_conn
            .query_row(
                "SELECT COUNT(*) FROM repos WHERE repo_key = ?1",
                params![fresh_info.repo_key],
                |r| r.get(0),
            )
            .unwrap();
        let stale_exists: i64 = check_conn
            .query_row(
                "SELECT COUNT(*) FROM repos WHERE repo_key = ?1",
                params![stale_info.repo_key],
                |r| r.get(0),
            )
            .unwrap();
        assert_eq!(fresh_exists, 1, "freshly PR-synced repo must survive prune");
        assert_eq!(stale_exists, 0, "stale repo should be pruned");
        drop(check_conn);

        let _ = fs::remove_dir_all(&fresh_repo);
        let _ = fs::remove_dir_all(&stale_repo);
    }
}
