use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::OnceLock;

use dmb_core::crypto::sha256_hex;
use dmb_core::paths::atomic_write_text;
use dmb_core::process::{new_command, run_cmd_full, GIT_LEAN_ENV};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use uuid::Uuid;

pub const CANONICAL: &str = "https://github.com/TimothyVang/deepmodebot.git";
pub const CANONICAL_REPOSITORY_ID: u64 = 1_449_516_491;
pub const PLUGIN: &str = "plugins/deepmodebot";
pub const SKILLS: &str = "plugins/deepmodebot/skills";
pub const HISTORY_LIMIT: usize = 2000;
const CACHES: &[&str] = &["__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache"];

#[cfg(windows)]
const FILE_ATTRIBUTE_REPARSE_POINT: u32 = 0x400;
#[cfg(windows)]
const FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS: u32 = 0x0040_0000;

fn canonical_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(
            r"(?i)^(?:https://github\.com/|ssh://git@github\.com/|git@github\.com:)TimothyVang/(?:deepmodebot|deep-mode)(?:\.git)?/?$",
        )
        .expect("valid regex")
    })
}

fn sha40_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[0-9a-f]{40}$").expect("valid regex"))
}

fn token32_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[0-9a-f]{32}$").expect("valid regex"))
}

pub fn canonical(url: &str) -> bool {
    canonical_re().is_match(url.trim())
}

/// Pure-Rust FIPS 180-4 SHA-1 for Git blob hashing (`blob <len>\0<data>`).
pub fn sha1_hex(data: &[u8]) -> String {
    let mut h: [u32; 5] = [
        0x6745_2301,
        0xEFCD_AB89,
        0x98BA_DCFE,
        0x1032_5476,
        0xC3D2_E1F0,
    ];
    let bit_len = (data.len() as u64).wrapping_mul(8);
    let mut msg = Vec::with_capacity(data.len() + 72);
    msg.extend_from_slice(data);
    msg.push(0x80);
    while (msg.len() % 64) != 56 {
        msg.push(0);
    }
    msg.extend_from_slice(&bit_len.to_be_bytes());

    for chunk in msg.chunks_exact(64) {
        let mut w = [0u32; 80];
        for i in 0..16 {
            w[i] = u32::from_be_bytes([
                chunk[i * 4],
                chunk[i * 4 + 1],
                chunk[i * 4 + 2],
                chunk[i * 4 + 3],
            ]);
        }
        for i in 16..80 {
            w[i] = (w[i - 3] ^ w[i - 8] ^ w[i - 14] ^ w[i - 16]).rotate_left(1);
        }
        let [mut a, mut b, mut c, mut d, mut e] = h;
        for (i, &wi) in w.iter().enumerate() {
            let (f, k) = match i {
                0..=19 => ((b & c) | ((!b) & d), 0x5A82_7999u32),
                20..=39 => (b ^ c ^ d, 0x6ED9_EBA1u32),
                40..=59 => ((b & c) | (b & d) | (c & d), 0x8F1B_BCDCu32),
                _ => (b ^ c ^ d, 0xCA62_C1D6u32),
            };
            let temp = a
                .rotate_left(5)
                .wrapping_add(f)
                .wrapping_add(e)
                .wrapping_add(k)
                .wrapping_add(wi);
            e = d;
            d = c;
            c = b.rotate_left(30);
            b = a;
            a = temp;
        }
        h[0] = h[0].wrapping_add(a);
        h[1] = h[1].wrapping_add(b);
        h[2] = h[2].wrapping_add(c);
        h[3] = h[3].wrapping_add(d);
        h[4] = h[4].wrapping_add(e);
    }
    let mut out = [0u8; 20];
    for (i, word) in h.iter().enumerate() {
        out[i * 4..(i + 1) * 4].copy_from_slice(&word.to_be_bytes());
    }
    hex::encode(out)
}

pub fn git_blob_sha1(data: &[u8]) -> String {
    let header = format!("blob {}\0", data.len());
    let mut buf = Vec::with_capacity(header.len() + data.len());
    buf.extend_from_slice(header.as_bytes());
    buf.extend_from_slice(data);
    sha1_hex(&buf)
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum UpdateError {
    Git(String),
    Policy(String),
}

impl std::fmt::Display for UpdateError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::Git(s) | Self::Policy(s) => write!(f, "{s}"),
        }
    }
}

fn git_bytes(path: &Path, args: &[&str], check: bool) -> Result<(i32, Vec<u8>, String), UpdateError> {
    let mut env: BTreeMap<String, String> = std::env::vars()
        .filter(|(k, _)| !k.to_ascii_uppercase().starts_with("GIT_"))
        .collect();
    env.insert("GIT_TERMINAL_PROMPT".into(), "0".into());
    env.insert("GIT_OPTIONAL_LOCKS".into(), "0".into());

    let mut cmd = new_command("git");
    cmd.args(["-c", "core.hooksPath=", "-C", &path.to_string_lossy()])
        .args(args)
        .env_clear()
        .envs(&env)
        .envs([GIT_LEAN_ENV])
        .stdin(std::process::Stdio::null())
        .stdout(std::process::Stdio::piped())
        .stderr(std::process::Stdio::piped());

    let out = cmd
        .output()
        .map_err(|e| UpdateError::Git(format!("failed running git: {e}")))?;
    let code = out.status.code().unwrap_or(1);
    let stderr = String::from_utf8_lossy(&out.stderr).trim().to_string();
    if check && code != 0 {
        return Err(UpdateError::Git(if stderr.is_empty() {
            "git failed".to_string()
        } else {
            stderr
        }));
    }
    Ok((code, out.stdout, stderr))
}

fn git_text(path: &Path, args: &[&str]) -> Result<String, UpdateError> {
    let (_, out, _) = git_bytes(path, args, true)?;
    Ok(String::from_utf8_lossy(&out).trim().to_string())
}

pub fn origin_problem(path: &Path) -> Result<Option<String>, UpdateError> {
    let raw = git_text(path, &["remote", "get-url", "--all", "origin"])?;
    let urls: Vec<&str> = raw.lines().filter(|l| !l.trim().is_empty()).collect();
    if urls.len() != 1 || !canonical(urls[0]) {
        return Ok(Some(
            "origin is a fork or unknown source (canonical upstream does not override origin)"
                .to_string(),
        ));
    }
    Ok(None)
}

pub fn is_link_or_junction(p: &Path) -> bool {
    let Ok(meta) = fs::symlink_metadata(p) else {
        return false;
    };
    if meta.file_type().is_symlink() {
        return true;
    }
    #[cfg(windows)]
    {
        use std::os::windows::fs::MetadataExt;
        let attrs = meta.file_attributes();
        if (attrs & FILE_ATTRIBUTE_REPARSE_POINT) != 0
            && (attrs & FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS) == 0
        {
            return true;
        }
    }
    false
}

pub fn linked(path: &Path) -> bool {
    let mut cur = Some(path);
    while let Some(p) = cur {
        if is_link_or_junction(p) {
            return true;
        }
        cur = p.parent();
    }
    false
}

pub fn generated(name: &str) -> bool {
    name.split('/').any(|part| CACHES.contains(&part))
}

pub fn blob_signature(path: &Path) -> Result<(String, String), UpdateError> {
    if linked(path) || !path.is_file() {
        return Err(UpdateError::Policy(format!(
            "not an unlinked regular file: {}",
            path.display()
        )));
    }
    let data = fs::read(path)
        .map_err(|e| UpdateError::Policy(format!("cannot read {}: {e}", path.display())))?;
    let blob = git_blob_sha1(&data);
    #[cfg(unix)]
    let mode = {
        use std::os::unix::fs::PermissionsExt;
        let perms = fs::metadata(path)
            .map(|m| m.permissions().mode())
            .unwrap_or(0);
        if (perms & 0o100) != 0 {
            "100755".to_string()
        } else {
            "100644".to_string()
        }
    };
    #[cfg(not(unix))]
    let mode = "100644".to_string();
    Ok((blob, mode))
}

pub type FileInventory = BTreeMap<String, (String, String)>;

pub fn inventory(root: &Path) -> Result<FileInventory, UpdateError> {
    let mut files = BTreeMap::new();
    let mut stack = vec![root.to_path_buf()];
    while let Some(dir) = stack.pop() {
        let entries = fs::read_dir(&dir)
            .map_err(|e| UpdateError::Policy(format!("cannot read dir {}: {e}", dir.display())))?;
        for entry in entries.flatten() {
            let child = entry.path();
            if linked(&child) {
                return Err(UpdateError::Policy(format!(
                    "linked file or directory: {}",
                    child.display()
                )));
            }
            let name = entry.file_name();
            let name_s = name.to_string_lossy();
            let ft = entry
                .file_type()
                .map_err(|e| UpdateError::Policy(format!("file_type error: {e}")))?;
            if ft.is_dir() {
                if !CACHES.contains(&name_s.as_ref()) {
                    stack.push(child);
                }
            } else if ft.is_file() {
                let rel = child
                    .strip_prefix(root)
                    .unwrap_or(&child)
                    .to_string_lossy()
                    .replace('\\', "/");
                files.insert(rel, blob_signature(&child)?);
            } else {
                return Err(UpdateError::Policy(format!(
                    "not a regular file: {}",
                    child.display()
                )));
            }
        }
    }
    Ok(files)
}

pub fn case_collision(unknown: &BTreeSet<String>, desired: &FileInventory) -> Option<String> {
    let mut folded: HashMap<String, HashSet<String>> = HashMap::new();
    for name in unknown {
        folded
            .entry(name.to_ascii_lowercase())
            .or_default()
            .insert(name.clone());
    }
    for name in desired.keys() {
        if let Some(set) = folded.get(&name.to_ascii_lowercase()) {
            if set.iter().any(|existing| existing != name) {
                return Some(name.clone());
            }
        }
    }
    None
}

use std::collections::HashSet;

pub struct CanonicalSource {
    pub path: PathBuf,
    pub sha: String,
    trees: HashMap<(String, String), FileInventory>,
}

impl CanonicalSource {
    pub fn new(path: PathBuf, sha: String) -> Self {
        Self {
            path,
            sha,
            trees: HashMap::new(),
        }
    }

    pub fn tree(&mut self, sha: &str, prefix: &str) -> Result<FileInventory, UpdateError> {
        let key = (sha.to_string(), prefix.to_string());
        if let Some(cached) = self.trees.get(&key) {
            return Ok(cached.clone());
        }
        let target = format!("{prefix}/");
        let (_, raw, _) = git_bytes(&self.path, &["ls-tree", "-rz", sha, "--", &target], true)?;
        let mut files = BTreeMap::new();
        for row in raw.split(|&b| b == 0) {
            if row.is_empty() {
                continue;
            }
            let Some(tab) = row.iter().position(|&b| b == b'\t') else {
                continue;
            };
            let info = std::str::from_utf8(&row[..tab]).unwrap_or("");
            let raw_name = std::str::from_utf8(&row[tab + 1..]).unwrap_or("");
            let mut parts = info.split_whitespace();
            let (Some(mode), Some(kind), Some(blob)) = (parts.next(), parts.next(), parts.next())
            else {
                continue;
            };
            if (mode != "100644" && mode != "100755") || kind != "blob" {
                return Err(UpdateError::Policy(format!(
                    "unsupported canonical entry {mode} {kind} {raw_name}"
                )));
            }
            let rel = raw_name
                .strip_prefix(&target)
                .unwrap_or(raw_name)
                .to_string();
            let norm_mode = if cfg!(windows) {
                "100644".to_string()
            } else {
                mode.to_string()
            };
            files.insert(rel, (blob.to_string(), norm_mode));
        }
        self.trees.insert(key, files.clone());
        Ok(files)
    }

    pub fn ancestor(&self, sha: Option<&str>) -> bool {
        let Some(s) = sha else {
            return false;
        };
        if !sha40_re().is_match(s) {
            return false;
        }
        git_bytes(
            &self.path,
            &["merge-base", "--is-ancestor", s, &self.sha],
            false,
        )
        .map(|(code, _, _)| code == 0)
        .unwrap_or(false)
    }

    pub fn historical(
        &mut self,
        prefix: &str,
        current: &FileInventory,
    ) -> Result<String, UpdateError> {
        let limit_s = format!("-{HISTORY_LIMIT}");
        let log = git_text(
            &self.path,
            &["rev-list", "--first-parent", &limit_s, &self.sha, "--", prefix],
        )?;
        for commit in log.lines().filter(|l| !l.trim().is_empty()) {
            let tree = self.tree(commit.trim(), prefix)?;
            if !tree.is_empty() && tree.iter().all(|(k, v)| current.get(k) == Some(v)) {
                return Ok(commit.trim().to_string());
            }
        }
        Err(UpdateError::Policy(
            "copy does not match any canonical historical snapshot; preserved".to_string(),
        ))
    }

    pub fn blob(&self, oid: &str) -> Result<Vec<u8>, UpdateError> {
        let (_, bytes, _) = git_bytes(&self.path, &["cat-file", "blob", oid], true)?;
        Ok(bytes)
    }
}

pub fn checkout_problem(path: &Path) -> Result<Option<String>, UpdateError> {
    if linked(path) {
        return Ok(Some("linked checkout is not managed".to_string()));
    }
    if let Some(p) = origin_problem(path)? {
        return Ok(Some(p));
    }
    let toplevel = git_text(path, &["rev-parse", "--show-toplevel"])?;
    let expected = dmb_core::paths::norm_compare_key(path);
    let actual = dmb_core::paths::norm_compare_key(Path::new(&toplevel));
    if actual != expected {
        return Ok(Some("path is inside another checkout".to_string()));
    }
    let (br_code, br_out, _) = git_bytes(path, &["symbolic-ref", "--quiet", "--short", "HEAD"], false)?;
    if br_code != 0 {
        return Ok(Some(
            "detached HEAD; no branch switch is permitted".to_string(),
        ));
    }
    if String::from_utf8_lossy(&br_out).trim() != "main" {
        return Ok(Some(
            "not on main; feature branches are preserved".to_string(),
        ));
    }
    let ls_v = git_text(path, &["ls-files", "-v"])?;
    if ls_v.lines().any(|l| !l.is_empty() && !l.starts_with('H')) {
        return Ok(Some(
            "index has sparse, skip-worktree, or assume-unchanged entries".to_string(),
        ));
    }
    let (_, status, _) = git_bytes(
        path,
        &["status", "--porcelain=v1", "-z", "--untracked-files=all"],
        true,
    )?;
    for row in status.split(|&b| b == 0) {
        if row.is_empty() {
            continue;
        }
        let s = String::from_utf8_lossy(row);
        if let Some(rest) = s.strip_prefix("?? ") {
            if generated(rest) {
                continue;
            }
        }
        return Ok(Some(
            "dirty checkout; tracked edits or unknown untracked files are preserved".to_string(),
        ));
    }
    let (_, ignored, _) = git_bytes(
        path,
        &["ls-files", "--others", "--ignored", "--exclude-standard", "-z"],
        true,
    )?;
    if ignored
        .split(|&b| b == 0)
        .any(|r| !r.is_empty() && !generated(&String::from_utf8_lossy(r)))
    {
        return Ok(Some(
            "checkout has unknown ignored files; preserved".to_string(),
        ));
    }
    Ok(None)
}

pub fn sync_checkout(
    path: &Path,
    source: &CanonicalSource,
    dry: bool,
) -> Result<(String, Value), UpdateError> {
    if let Some(prob) = checkout_problem(path)? {
        return Err(UpdateError::Policy(prob));
    }
    let before = git_text(path, &["rev-parse", "HEAD"])?;
    if !source.ancestor(Some(&before)) {
        return Err(UpdateError::Policy(
            "local commits or diverged history; no reset, stash, or branch switch".to_string(),
        ));
    }
    if before == source.sha {
        return Ok((
            "current".to_string(),
            json!({"kind": "checkout", "sha": before, "origin": CANONICAL}),
        ));
    }
    if !dry {
        git_bytes(
            path,
            &["fetch", "--no-tags", CANONICAL, "refs/heads/main"],
            true,
        )?;
        if checkout_problem(path)?.is_some() || git_text(path, &["rev-parse", "HEAD"])? != before {
            return Err(UpdateError::Policy(
                "checkout changed during update; preserved".to_string(),
            ));
        }
        git_bytes(path, &["merge", "--ff-only", &source.sha], true)?;
    }
    Ok((
        if dry {
            "would fast-forward".to_string()
        } else {
            "fast-forwarded".to_string()
        },
        json!({"kind": "checkout", "sha": source.sha, "origin": CANONICAL}),
    ))
}

pub fn backup_files(path: &Path, files: &FileInventory, cache: &Path) -> Result<String, UpdateError> {
    let serialized = serde_json::to_string(files).unwrap_or_default();
    let key = sha256_hex(serialized.as_bytes());
    let backups = cache.join("backups");
    let folder = backups.join(&key);
    let done = backups.join(format!("{key}.complete"));
    if folder.is_dir() && done.is_file() && !linked(&folder) {
        return Ok(folder.to_string_lossy().into_owned());
    }
    let staging = backups.join(format!("{key}.{}.partial", Uuid::new_v4().simple()));
    fs::create_dir_all(&staging)
        .map_err(|e| UpdateError::Git(format!("failed creating backup staging: {e}")))?;
    for name in files.keys() {
        let dest = staging.join(name);
        if let Some(p) = dest.parent() {
            fs::create_dir_all(p)
                .map_err(|e| UpdateError::Git(format!("backup mkdir error: {e}")))?;
        }
        fs::copy(path.join(name), &dest)
            .map_err(|e| UpdateError::Git(format!("backup copy error for {name}: {e}")))?;
    }
    if folder.exists() {
        return Ok(staging.to_string_lossy().into_owned());
    }
    fs::rename(&staging, &folder)
        .map_err(|e| UpdateError::Git(format!("backup rename error: {e}")))?;
    let _ = fs::write(&done, &key);
    Ok(folder.to_string_lossy().into_owned())
}

pub fn pending_path(cache: &Path, path: &Path) -> PathBuf {
    let norm = dmb_core::paths::norm_compare_key(path);
    let key = sha256_hex(norm.as_bytes());
    cache.join("pending").join(format!("{key}.json"))
}

pub fn temporary_path(root: &Path, name: &str, token: &str) -> PathBuf {
    let dest = root.join(name);
    let fname = dest
        .file_name()
        .and_then(|s| s.to_str())
        .unwrap_or("file");
    dest.with_file_name(format!(".{fname}.update-{token}"))
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct PendingJournal {
    pub path: String,
    pub origin: String,
    pub prefix: String,
    pub base: String,
    pub sha: String,
    pub token: String,
    pub backup: String,
}

pub fn read_pending(
    journal: &Path,
    path: &Path,
    prefix: &str,
    source: &CanonicalSource,
) -> Result<PendingJournal, UpdateError> {
    if linked(journal) {
        return Err(UpdateError::Policy(
            "linked update journal; preserved".to_string(),
        ));
    }
    let raw = fs::read_to_string(journal)
        .map_err(|e| UpdateError::Policy(format!("failed reading pending journal: {e}")))?;
    let data: PendingJournal = serde_json::from_str(&raw)
        .map_err(|_| UpdateError::Policy("invalid pending update provenance; preserved".into()))?;
    let abs = dmb_core::paths::real_path(path)
        .to_string_lossy()
        .into_owned();
    if data.path != abs
        || data.origin != CANONICAL
        || data.prefix != prefix
        || !source.ancestor(Some(&data.base))
        || !source.ancestor(Some(&data.sha))
        || !token32_re().is_match(&data.token)
    {
        return Err(UpdateError::Policy(
            "invalid pending update provenance; preserved".to_string(),
        ));
    }
    Ok(data)
}

pub fn save_pending(journal: &Path, data: &PendingJournal) -> Result<(), UpdateError> {
    let text = serde_json::to_string(data).unwrap_or_else(|_| "{}".to_string());
    atomic_write_text(journal, &text)
        .map_err(|e| UpdateError::Git(format!("failed writing pending journal: {e}")))
}

pub fn copy_plan(
    path: &Path,
    prefix: &str,
    source: &mut CanonicalSource,
    manifest: Option<&Value>,
) -> Result<(FileInventory, FileInventory, FileInventory, String), UpdateError> {
    if linked(path) {
        return Err(UpdateError::Policy("linked copy is not managed".to_string()));
    }
    let git_check = run_cmd_full("git", &["rev-parse", "--show-toplevel"], Some(path), None, None);
    if git_check.code == 0 {
        return Err(UpdateError::Policy(
            "copy belongs to a Git checkout; register its repository root instead".to_string(),
        ));
    }
    let current = inventory(path)?;
    let (base, previous) = if let Some(m) = manifest {
        let origin = m.get("origin").and_then(Value::as_str).unwrap_or("");
        let mpfx = m.get("prefix").and_then(Value::as_str).unwrap_or("");
        let msha = m.get("sha").and_then(Value::as_str);
        if origin != CANONICAL || mpfx != prefix || !source.ancestor(msha) {
            return Err(UpdateError::Policy(
                "provenance manifest is not a canonical historical snapshot".to_string(),
            ));
        }
        let b = msha.expect("checked invariant").to_string();
        let prev = source.tree(&b, prefix)?;
        if prev.is_empty() || prev.iter().any(|(k, v)| current.get(k) != Some(v)) {
            return Err(UpdateError::Policy(
                "managed files were locally edited or removed; preserved".to_string(),
            ));
        }
        (b, prev)
    } else {
        let b = source.historical(prefix, &current)?;
        let prev = source.tree(&b, prefix)?;
        (b, prev)
    };

    let desired = source.tree(&source.sha.clone(), prefix)?;
    if desired.is_empty() {
        return Err(UpdateError::Policy(
            "copy no longer exists in canonical main; preserved".to_string(),
        ));
    }
    let unknown: BTreeSet<String> = current
        .keys()
        .filter(|k| !previous.contains_key(*k))
        .cloned()
        .collect();
    if unknown.iter().any(|k| desired.contains_key(k)) {
        return Err(UpdateError::Policy(
            "new canonical files collide with unknown local files; preserved".to_string(),
        ));
    }
    if let Some(name) = case_collision(&unknown, &desired) {
        return Err(UpdateError::Policy(format!(
            "canonical file differs only in letter case from a local file: {name}; preserved"
        )));
    }
    for name in desired.keys() {
        let dest = path.join(name);
        if dest.is_dir() {
            return Err(UpdateError::Policy(format!(
                "canonical file collides with a local path: {name}"
            )));
        }
    }
    Ok((current, previous, desired, base))
}

pub fn sync_copy(
    path: &Path,
    prefix: &str,
    source: &mut CanonicalSource,
    manifest: Option<&Value>,
    cache: &Path,
    dry: bool,
) -> Result<(String, Value), UpdateError> {
    let journal = pending_path(cache, path);
    let (previous, desired, base, target_sha, existing_pend) = if journal.is_file() {
        let pend = read_pending(&journal, path, prefix, source)?;
        let _cur = inventory(path)?;
        let prev = source.tree(&pend.base, prefix)?;
        let des = source.tree(&pend.sha, prefix)?;
        let b = pend.base.clone();
        let s = pend.sha.clone();
        (prev, des, b, s, Some(pend))
    } else {
        let (_cur, prev, des, b) = copy_plan(path, prefix, source, manifest)?;
        (prev, des, b, source.sha.clone(), None)
    };

    if previous == desired {
        if existing_pend.is_some() {
            let _ = fs::remove_file(&journal);
        }
        return Ok((
            "current".to_string(),
            json!({"kind": "copy", "origin": CANONICAL, "sha": target_sha, "prefix": prefix}),
        ));
    }
    if dry {
        return Ok((
            "would update".to_string(),
            json!({"kind": "copy", "origin": CANONICAL, "sha": target_sha, "prefix": prefix}),
        ));
    }

    let (bkp, token) = if let Some(prev_pend) = existing_pend {
        (prev_pend.backup, prev_pend.token)
    } else {
        let bkp = backup_files(path, &previous, cache)?;
        let token = Uuid::new_v4().simple().to_string();
        (bkp, token)
    };
    let pend = PendingJournal {
        path: dmb_core::paths::real_path(path)
            .to_string_lossy()
            .into_owned(),
        origin: CANONICAL.to_string(),
        prefix: prefix.to_string(),
        base,
        sha: target_sha.clone(),
        token: token.clone(),
        backup: bkp,
    };
    save_pending(&journal, &pend)?;

    for (name, (oid, mode)) in &desired {
        let blob = source.blob(oid)?;
        let tmp = temporary_path(path, name, &token);
        if let Some(p) = tmp.parent() {
            fs::create_dir_all(p)
                .map_err(|e| UpdateError::Git(format!("mkdir failed for {name}: {e}")))?;
        }
        fs::write(&tmp, &blob)
            .map_err(|e| UpdateError::Git(format!("write failed for {name}: {e}")))?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let perm_bits = if mode == "100755" { 0o755 } else { 0o644 };
            fs::set_permissions(&tmp, fs::Permissions::from_mode(perm_bits))
                .map_err(|e| UpdateError::Git(format!("chmod failed for {name}: {e}")))?;
        }
        #[cfg(not(unix))]
        let _ = mode;
        let dest = path.join(name);
        if let Err(e) = fs::rename(&tmp, &dest) {
            if cfg!(windows) {
                let _ = fs::remove_file(&dest);
                if fs::rename(&tmp, &dest).is_ok() {
                    continue;
                }
            }
            let _ = fs::remove_file(&tmp);
            return Err(UpdateError::Git(format!("replace failed for {name}: {e}")));
        }
    }
    for name in previous.keys() {
        if !desired.contains_key(name) {
            let _ = fs::remove_file(path.join(name));
        }
    }
    let _ = fs::remove_file(&journal);
    Ok((
        "updated".to_string(),
        json!({"kind": "copy", "origin": CANONICAL, "sha": target_sha, "prefix": prefix}),
    ))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_canonical_url_and_git_blob_sha1() {
        assert!(canonical("https://github.com/TimothyVang/deepmodebot.git"));
        assert!(canonical("git@github.com:TimothyVang/deep-mode.git"));
        assert!(!canonical("https://github.com/someone-else/deepmodebot.git"));

        // Known Git empty-blob SHA-1 and "what is up, doc?" test vector from Git docs
        assert_eq!(
            git_blob_sha1(b""),
            "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"
        );
        assert_eq!(
            git_blob_sha1(b"what is up, doc?"),
            "bd9dbf5aae1a3862dd1526723246b20206e5fc37"
        );
    }

    #[test]
    fn test_case_collision_and_generated_caches() {
        let unknown: BTreeSet<String> = ["Notes.md".to_string()].into_iter().collect();
        let mut desired = FileInventory::new();
        desired.insert("notes.md".into(), ("abc".into(), "100644".into()));
        assert_eq!(case_collision(&unknown, &desired).as_deref(), Some("notes.md"));
        assert!(generated("foo/__pycache__/bar.pyc"));
        assert!(!generated("src/lib.rs"));
    }
}
