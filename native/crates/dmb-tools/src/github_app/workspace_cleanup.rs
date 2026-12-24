use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::OnceLock;

use dmb_core::crypto::sha256_hex;
use dmb_core::paths::norm_compare_key;
use dmb_core::process::{new_command, GIT_LEAN_ENV};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

const PR_COMPLETED: &[&str] = &["reviewed", "merged", "closed", "merged-reverting"];
const ISSUE_COMPLETED: &[&str] = &["discussed", "implemented"];

const ROUTING_GIT_ENVS: &[&str] = &[
    "GIT_DIR",
    "GIT_COMMON_DIR",
    "GIT_WORK_TREE",
    "GIT_INDEX_FILE",
    "GIT_OBJECT_DIRECTORY",
    "GIT_ALTERNATE_OBJECT_DIRECTORIES",
    "GIT_NAMESPACE",
    "GIT_SHALLOW_FILE",
    "GIT_GRAFT_FILE",
    "GIT_REPLACE_REF_BASE",
    "GIT_CONFIG",
    "GIT_CONFIG_COUNT",
    "GIT_CONFIG_PARAMETERS",
    "GIT_CEILING_DIRECTORIES",
    "GIT_DISCOVERY_ACROSS_FILESYSTEM",
    "GIT_IMPLICIT_WORK_TREE",
    "GIT_SSH",
    "GIT_SSH_COMMAND",
    "GIT_PROXY_COMMAND",
    "GIT_EXTERNAL_DIFF",
    "GIT_EXEC_PATH",
    "GIT_TEMPLATE_DIR",
];

const CACHE_DIRS: &[&str] = &[
    "node_modules",
    "__pycache__",
    ".pytest_cache",
    ".mypy_cache",
    ".ruff_cache",
];

const GIT_OP_FILES: &[&str] = &[
    "MERGE_HEAD",
    "REBASE_HEAD",
    "CHERRY_PICK_HEAD",
    "REVERT_HEAD",
    "rebase-merge",
    "rebase-apply",
    "sequencer",
];

const MUTABLE_GIT_ENTRIES: &[&str] = &[
    "objects",
    "refs",
    "logs",
    "worktrees",
    "HEAD",
    "index",
    "packed-refs",
    "FETCH_HEAD",
    "ORIG_HEAD",
    "COMMIT_EDITMSG",
    "shallow",
];

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct CleanupRow {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub path: String,
    pub action: String,
    pub reason: String,
}

fn oid_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^(?:[0-9a-f]{40}|[0-9a-f]{64})$").expect("valid regex"))
}

pub fn completed(kind: &str, item: &Value) -> bool {
    let status = item.get("status").and_then(Value::as_str).unwrap_or("");
    let ok_status = match kind {
        "pr" => PR_COMPLETED.contains(&status),
        "issue" => ISSUE_COMPLETED.contains(&status),
        _ => false,
    };
    let truthy = |k: &str| match item.get(k) {
        None | Some(Value::Null) => false,
        Some(Value::Bool(b)) => *b,
        Some(Value::Array(a)) => !a.is_empty(),
        Some(Value::Object(o)) => !o.is_empty(),
        Some(Value::String(s)) => !s.is_empty(),
        Some(Value::Number(n)) => n.as_i64() != Some(0),
    };
    ok_status
        && !truthy("afterMerge")
        && !truthy("pendingComments")
        && !truthy("workspaceIncomplete")
        && !truthy("workspaceActive")
}

fn baseline_only(item: &Value) -> bool {
    let Some(obj) = item.as_object() else {
        return false;
    };
    if obj.len() != 1 || !obj.contains_key("heads") {
        return false;
    }
    let Some(heads) = obj.get("heads").and_then(Value::as_object) else {
        return false;
    };
    !heads.is_empty()
        && heads
            .values()
            .all(|v| v.as_str() == Some("before-install"))
}

pub fn repository_alias<'a>(
    repo: &str,
    repositories: impl IntoIterator<Item = &'a str>,
) -> Option<String> {
    let storage = repo.replace('/', "-").to_ascii_lowercase();
    repositories
        .into_iter()
        .find(|other| *other != repo && other.replace('/', "-").to_ascii_lowercase() == storage)
        .map(String::from)
}

pub fn clean_git_env_map(
    vars: impl Iterator<Item = (String, String)>,
) -> BTreeMap<String, String> {
    let mut env: BTreeMap<String, String> = vars
        .filter(|(k, _)| {
            let up = k.to_ascii_uppercase();
            !ROUTING_GIT_ENVS.contains(&up.as_str())
                && up != "GIT_CONFIG"
                && !up.starts_with("GIT_CONFIG_")
        })
        .collect();
    env.insert("GIT_NO_REPLACE_OBJECTS".into(), "1".into());
    env
}

fn git_clean_env(cwd: &Path, args: &[&str]) -> Result<String, String> {
    let env = clean_git_env_map(std::env::vars());
    let mut cmd = new_command("git");
    cmd.args(["--no-optional-locks", "-C", &cwd.to_string_lossy()])
        .args(args)
        .env_clear()
        .envs(&env)
        .envs([GIT_LEAN_ENV])
        .stdin(std::process::Stdio::null())
        .stdout(std::process::Stdio::piped())
        .stderr(std::process::Stdio::piped());
    let out = cmd
        .output()
        .map_err(|e| format!("git {} inspection/removal failed: {e}", args.first().copied().unwrap_or("")))?;
    if !out.status.success() {
        let stderr = String::from_utf8_lossy(&out.stderr);
        let tail: String = stderr.trim().chars().rev().take(300).collect();
        let tail: String = tail.chars().rev().collect();
        return Err(format!(
            "git {} inspection/removal failed: {tail}",
            args.first().copied().unwrap_or("")
        ));
    }
    String::from_utf8(out.stdout)
        .map_err(|e| format!("git {} produced non-UTF-8 output: {e}", args.first().copied().unwrap_or("")))
}

pub fn check_plain(path: &Path) -> Result<(), String> {
    let mut cur = Some(path);
    while let Some(part) = cur {
        if part.as_os_str().is_empty() {
            break;
        }
        let meta = fs::symlink_metadata(part)
            .map_err(|e| format!("cannot stat {}: {e}", part.display()))?;
        if meta.file_type().is_symlink() {
            return Err(format!("linked/reparse path: {}", part.display()));
        }
        #[cfg(windows)]
        {
            use std::os::windows::fs::MetadataExt;
            let attrs = meta.file_attributes();
            if (attrs & 0x400) != 0 && (attrs & 0x0040_0000) == 0 {
                return Err(format!("linked/reparse path: {}", part.display()));
            }
        }
        cur = part.parent();
    }
    Ok(())
}

fn dir_fingerprint(path: &Path) -> Result<Value, String> {
    let meta = fs::metadata(path)
        .map_err(|e| format!("cannot stat {}: {e}", path.display()))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::MetadataExt;
        Ok(json!([meta.dev(), meta.ino()]))
    }
    #[cfg(not(unix))]
    {
        let created = meta
            .created()
            .ok()
            .and_then(|t| t.duration_since(std::time::UNIX_EPOCH).ok())
            .map(|d| d.as_nanos().to_string())
            .unwrap_or_default();
        Ok(json!([norm_compare_key(path), meta.is_dir(), created]))
    }
}

pub fn record_worktree(path: &Path, item: &mut Value) -> Result<(), String> {
    let p_fp = dir_fingerprint(path)?;
    let g_fp = dir_fingerprint(&path.join(".git"))?;
    let ignored_raw = git_clean_env(
        path,
        &["ls-files", "--others", "--ignored", "--exclude-standard", "-z"],
    )?;
    let initial_ignored: Vec<String> = ignored_raw
        .split('\0')
        .filter(|s| !s.is_empty())
        .map(String::from)
        .collect();
    let name = path
        .file_name()
        .and_then(|s| s.to_str())
        .ok_or_else(|| "worktree has no filename".to_string())?
        .to_string();
    let obj = item
        .as_object_mut()
        .ok_or_else(|| "item must be a JSON object".to_string())?;
    let ownership = obj
        .entry("workspaceOwnership")
        .or_insert_with(|| json!({}));
    if let Some(map) = ownership.as_object_mut() {
        map.insert(
            name,
            json!({
                "identity": [p_fp, g_fp],
                "initialIgnored": initial_ignored,
            }),
        );
    }
    Ok(())
}

pub fn is_cache_file(name: &str) -> bool {
    let parts: Vec<&str> = name.split('/').collect();
    let Some(last) = parts.last() else {
        return false;
    };
    if *last == ".env" || last.starts_with(".env.") {
        return false;
    }
    if parts.len() >= 2 && parts[..parts.len() - 1].iter().any(|p| CACHE_DIRS.contains(p)) {
        return true;
    }
    if parts.len() >= 3 {
        for i in 0..=(parts.len() - 3) {
            if parts[i] == ".scratch" && parts[i + 1] == "tmp" {
                return true;
            }
        }
    }
    false
}

fn clean_worktree(path: &Path, ownership: Option<&Value>) -> Result<(), String> {
    let status = git_clean_env(path, &["status", "--porcelain=v1", "--untracked-files=all"])?;
    if !status.is_empty() {
        return Err("modified or untracked files remain".to_string());
    }
    let ignored_raw = git_clean_env(
        path,
        &["ls-files", "--others", "--ignored", "--exclude-standard", "-z"],
    )?;
    let ignored: Vec<&str> = ignored_raw.split('\0').filter(|s| !s.is_empty()).collect();
    if ignored.is_empty() && ownership.is_none() {
        return Ok(());
    }
    let expected_id = json!([dir_fingerprint(path)?, dir_fingerprint(&path.join(".git"))?]);
    let Some(own) = ownership else {
        return Err("ignored files remain without a matching creation-ownership receipt".to_string());
    };
    if own.get("identity") != Some(&expected_id) {
        return Err("ignored files remain without a matching creation-ownership receipt".to_string());
    }
    if ignored.is_empty() {
        return Ok(());
    }
    let Some(initial) = own.get("initialIgnored").and_then(Value::as_array) else {
        return Err("ignored non-cache or original files remain".to_string());
    };
    let initial_set: BTreeSet<&str> = initial.iter().filter_map(Value::as_str).collect();
    if ignored
        .iter()
        .any(|name| initial_set.contains(*name) || !is_cache_file(name))
    {
        return Err("ignored non-cache or original files remain".to_string());
    }
    Ok(())
}

fn worktree_records(clone: &Path) -> Result<Vec<(PathBuf, Vec<String>)>, String> {
    let raw = git_clean_env(clone, &["worktree", "list", "--porcelain", "-z"])?;
    let mut records = Vec::new();
    for block in raw.split("\0\0") {
        let fields: Vec<&str> = block.split('\0').filter(|s| !s.is_empty()).collect();
        if let Some(first) = fields.first() {
            if let Some(p) = first.strip_prefix("worktree ") {
                records.push((
                    PathBuf::from(p),
                    fields[1..].iter().map(|s| (*s).to_string()).collect(),
                ));
            }
        }
    }
    if records.is_empty() {
        return Err("Git returned no worktree membership records".to_string());
    }
    Ok(records)
}

fn job_refs(kind: &str, number: u64, item: &Value) -> Result<BTreeMap<String, String>, String> {
    let Some(refs_val) = item.get("workspaceRefs") else {
        return Ok(BTreeMap::new());
    };
    let Some(obj) = refs_val.as_object() else {
        return Err("invalid recorded PR ref manifest".to_string());
    };
    let expected_remote = format!("refs/pull/{number}/head");
    let suffix = format!("/pr/{number}");
    let mut out = BTreeMap::new();
    for (local, remote_v) in obj {
        let remote = remote_v.as_str().unwrap_or("");
        let valid_local = kind == "pr"
            && local.starts_with("refs/")
            && !local.starts_with("refs/heads/")
            && !local.starts_with("refs/remotes/")
            && !local.starts_with("refs/tags/")
            && local.ends_with(&suffix);
        if !valid_local || remote != expected_remote {
            return Err("recorded ref does not belong to this PR".to_string());
        }
        out.insert(local.clone(), remote.to_string());
    }
    Ok(out)
}

fn remote_commits(clone: &Path, pull_refs: &[String]) -> Result<Vec<String>, String> {
    let mut args = vec!["ls-remote", "origin", "refs/heads/*", "refs/tags/*"];
    let unique_refs: BTreeSet<&str> = pull_refs.iter().map(String::as_str).collect();
    args.extend(unique_refs);
    let advertised = git_clean_env(clone, &args)?;
    let mut oids = BTreeSet::new();
    for line in advertised.lines() {
        if let Some(oid) = line.split_whitespace().next() {
            if !oid_re().is_match(oid) {
                return Err("invalid remote object id".to_string());
            }
            oids.insert(oid.to_string());
        }
    }
    let mut commits = Vec::new();
    for oid in oids {
        let spec = format!("{oid}^{{commit}}");
        if let Ok(verified) = git_clean_env(clone, &["rev-parse", "--verify", &spec]) {
            let c = verified.trim();
            if !c.is_empty() {
                commits.push(c.to_string());
            }
        }
    }
    if commits.is_empty() {
        return Err("no locally inspectable commits advertised by origin".to_string());
    }
    Ok(commits)
}

fn walk_check_plain(root: &Path, reject_locks: bool) -> Result<(), String> {
    let mut stack = vec![root.to_path_buf()];
    while let Some(dir) = stack.pop() {
        let entries = fs::read_dir(&dir)
            .map_err(|e| format!("cannot read dir {}: {e}", dir.display()))?;
        for entry in entries.flatten() {
            let p = entry.path();
            check_plain(&p)?;
            let name = entry.file_name().to_string_lossy().into_owned();
            if reject_locks && (name.ends_with(".lock") || GIT_OP_FILES.contains(&name.as_str())) {
                return Err(format!("Git operation/lock present: {}", p.display()));
            }
            if entry.file_type().map(|t| t.is_dir()).unwrap_or(false) {
                stack.push(p);
            }
        }
    }
    Ok(())
}

fn safe_tree(
    clone: &Path,
    root: &Path,
    path: &Path,
    ownership: Option<&Value>,
    pr_refs: &BTreeMap<String, String>,
) -> Result<(), String> {
    check_plain(clone)?;
    check_plain(&clone.join(".git"))?;
    check_plain(path)?;
    if path.parent() != Some(root) || !path.is_dir() {
        return Err("not an immediate job directory inside this repository's worktree root".into());
    }
    if !clone.join(".git").is_dir() {
        return Err("shared clone is itself a linked worktree".into());
    }
    let members: Vec<Vec<String>> = worktree_records(clone)?
        .into_iter()
        .filter(|(p, _)| norm_compare_key(p) == norm_compare_key(path))
        .map(|(_, f)| f)
        .collect();
    if members.len() != 1
        || members[0]
            .iter()
            .any(|f| f.starts_with("locked") || f.starts_with("prunable"))
    {
        return Err("not a unique unlocked, non-prunable member of the shared clone".into());
    }
    let toplevel = git_clean_env(path, &["rev-parse", "--show-toplevel"])?;
    if norm_compare_key(Path::new(toplevel.trim())) != norm_compare_key(path) {
        return Err("Git inspection resolves to a different working directory".into());
    }
    let common_s = git_clean_env(
        path,
        &["rev-parse", "--path-format=absolute", "--git-common-dir"],
    )?;
    let gitdir_s = git_clean_env(path, &["rev-parse", "--absolute-git-dir"])?;
    let common = PathBuf::from(common_s.trim());
    let gitdir = PathBuf::from(gitdir_s.trim());
    if norm_compare_key(&common) != norm_compare_key(&clone.join(".git"))
        || gitdir
            .parent()
            .map(norm_compare_key)
            != Some(norm_compare_key(&common.join("worktrees")))
    {
        return Err("worktree Git metadata belongs to another repository".into());
    }
    check_plain(&gitdir)?;
    check_plain(&path.join(".git"))?;
    walk_check_plain(path, false)?;
    walk_check_plain(&common, true)?;
    clean_worktree(path, ownership)?;

    let pull_refs: Vec<String> = pr_refs.values().cloned().collect();
    let remotes = remote_commits(clone, &pull_refs)?;
    let mut rev_args: Vec<&str> = vec!["rev-list", "--max-count=1", "--reflog", "HEAD", "--not"];
    for c in &remotes {
        rev_args.push(c.as_str());
    }
    let unpushed = git_clean_env(path, &rev_args)?;
    if !unpushed.trim().is_empty() {
        return Err("HEAD or reflog contains commits not recoverable from current origin refs".into());
    }
    Ok(())
}

pub fn cleanup_item(
    work: &Path,
    repo: &str,
    kind: &str,
    number: u64,
    item: &Value,
    apply: bool,
) -> Vec<CleanupRow> {
    if !super::is_valid_repo_slug(repo) || (kind != "pr" && kind != "issue") {
        return vec![CleanupRow {
            path: String::new(),
            action: "retain".into(),
            reason: "invalid repository or item identity".into(),
        }];
    }
    let work_abs = dmb_core::paths::real_path(work);
    let slug = repo.replace('/', "-");
    let clone = work_abs.join("repos").join(&slug);
    let root = work_abs.join("worktrees").join(&slug);

    if !completed(kind, item) {
        return vec![CleanupRow {
            path: String::new(),
            action: "retain".into(),
            reason: "job is unfinished, failed, blocked or waiting".into(),
        }];
    }
    if !item
        .get("workspaceCleanupReady")
        .and_then(Value::as_bool)
        .unwrap_or(false)
    {
        return vec![CleanupRow {
            path: String::new(),
            action: "retain".into(),
            reason: "no durable completed-agent/session receipt; legacy work preserved".into(),
        }];
    }
    if item
        .get("workspaceSessions")
        .and_then(Value::as_array)
        .is_some_and(|a| !a.is_empty())
    {
        return vec![CleanupRow {
            path: String::new(),
            action: "retain".into(),
            reason: "outstanding agent sessions must close before disposal".into(),
        }];
    }
    let names = match item.get("workspacePaths") {
        None => Vec::new(),
        Some(Value::Array(arr)) => {
            if !arr.iter().all(Value::is_string) {
                return vec![CleanupRow {
                    path: String::new(),
                    action: "retain".into(),
                    reason: "invalid workspace ownership manifest".into(),
                }];
            }
            arr.iter()
                .filter_map(Value::as_str)
                .map(String::from)
                .collect()
        }
        Some(_) => {
            return vec![CleanupRow {
                path: String::new(),
                action: "retain".into(),
                reason: "invalid workspace ownership manifest".into(),
            }];
        }
    };

    let pat = if kind == "pr" {
        Regex::new(&format!(r"^pr{number}-(?:review|author|v[1-9][0-9]*|check|revert)$")).expect("valid regex")
    } else {
        Regex::new(&format!(r"^issue{number}(?:-impl)?$")).expect("valid regex")
    };

    let mut seen = BTreeSet::new();
    let mut report = Vec::new();
    for name in names {
        if !seen.insert(name.clone()) {
            continue;
        }
        let path = root.join(&name);
        let mut row = CleanupRow {
            path: path.to_string_lossy().into_owned(),
            action: "retain".into(),
            reason: String::new(),
        };
        if !pat.is_match(&name) {
            row.reason = "manifest path does not belong to this job".into();
            report.push(row);
            continue;
        }
        if fs::symlink_metadata(&path).is_err() {
            row.action = "absent".into();
            row.reason = "already removed".into();
            report.push(row);
            continue;
        }
        let ownership = item.get("workspaceOwnership").and_then(|o| o.get(&name));
        match job_refs(kind, number, item)
            .and_then(|refs| safe_tree(&clone, &root, &path, ownership, &refs))
            .and_then(|()| {
                if apply {
                    let p_s = path.to_string_lossy().into_owned();
                    git_clean_env(&clone, &["worktree", "remove", &p_s])?;
                }
                Ok(())
            }) {
            Ok(()) => {
                row.action = if apply { "removed" } else { "would-remove" }.into();
                row.reason = "completed and recoverable".into();
            }
            Err(err) => {
                row.reason = err;
            }
        }
        report.push(row);
    }
    report
}

pub fn receipt_path(work: &Path, repo: &str) -> PathBuf {
    dmb_core::paths::real_path(work)
        .join("repos")
        .join(format!(".{}.cleanup.json", repo.replace('/', "-")))
}

pub fn metadata_fingerprint(clone: &Path) -> Result<BTreeMap<String, String>, String> {
    let git_dir = clone.join(".git");
    let mut result = BTreeMap::new();
    let mut stack = vec![git_dir.clone()];
    while let Some(dir) = stack.pop() {
        let entries = fs::read_dir(&dir)
            .map_err(|e| format!("cannot read {}: {e}", dir.display()))?;
        let is_root = dir == git_dir;
        for entry in entries.flatten() {
            let p = entry.path();
            let name = entry.file_name().to_string_lossy().into_owned();
            if is_root && MUTABLE_GIT_ENTRIES.contains(&name.as_str()) {
                continue;
            }
            check_plain(&p)?;
            let rel = p
                .strip_prefix(&git_dir)
                .unwrap_or(&p)
                .to_string_lossy()
                .replace('\\', "/");
            if entry.file_type().map(|t| t.is_dir()).unwrap_or(false) {
                result.insert(rel, "directory".to_string());
                stack.push(p);
            } else if p.is_file() {
                let bytes = fs::read(&p)
                    .map_err(|e| format!("cannot read {}: {e}", p.display()))?;
                result.insert(rel, sha256_hex(&bytes));
            }
        }
    }
    Ok(result)
}

pub fn claim_clone(work: &Path, repo: &str) -> Result<(), String> {
    super::validate_repo_slug(repo)?;
    let work_abs = dmb_core::paths::real_path(work);
    let clone = work_abs.join("repos").join(repo.replace('/', "-"));
    check_plain(&clone.join(".git"))?;
    let identity = dir_fingerprint(&clone.join(".git"))?;
    let meta = metadata_fingerprint(&clone)?;
    let receipt = json!({
        "repo": repo,
        "clone": clone.to_string_lossy(),
        "identity": identity,
        "metadata": meta,
    });
    let rp = receipt_path(work, repo);
    if rp.exists() {
        return Err(format!("receipt already exists: {}", rp.display()));
    }
    fs::write(&rp, serde_json::to_string(&receipt).expect("valid json"))
        .map_err(|e| format!("failed writing receipt {}: {e}", rp.display()))
}

pub fn cleanup_clone(
    work: &Path,
    repo: &str,
    items: &BTreeMap<String, Value>,
    apply: bool,
) -> Vec<CleanupRow> {
    let work_abs = dmb_core::paths::real_path(work);
    let clone = work_abs.join("repos").join(repo.replace('/', "-"));
    let mut row = CleanupRow {
        path: clone.to_string_lossy().into_owned(),
        action: "retain".into(),
        reason: String::new(),
    };
    let check = || -> Result<Option<CleanupRow>, String> {
        if !super::is_valid_repo_slug(repo) {
            return Err("invalid repository identity".into());
        }
        let repos_in_items: Vec<&str> = items
            .keys()
            .filter_map(|k| k.split('#').next())
            .collect();
        if let Some(alias) = repository_alias(repo, repos_in_items) {
            return Err(format!(
                "repository storage aliases {alias}; refusing shared-directory disposal"
            ));
        }
        if fs::symlink_metadata(&clone).is_err() {
            return Ok(None);
        }
        let rp = receipt_path(work, repo);
        if !rp.exists() {
            return Err(
                "preexisting clone has no creation-ownership receipt; preserving local Git metadata"
                    .into(),
            );
        }
        check_plain(&clone.join(".git"))?;
        check_plain(&rp)?;
        let receipt: Value = serde_json::from_str(
            &fs::read_to_string(&rp)
                .map_err(|e| format!("failed reading receipt: {e}"))?,
        )
        .map_err(|e| format!("invalid receipt JSON: {e}"))?;
        let identity = dir_fingerprint(&clone.join(".git"))?;
        if receipt.get("repo").and_then(Value::as_str) != Some(repo)
            || receipt.get("clone").and_then(Value::as_str)
                != Some(&clone.to_string_lossy())
            || receipt.get("identity") != Some(&identity)
        {
            return Err("clone ownership receipt does not match this repository/directory".into());
        }

        let prefix = format!("{repo}#");
        let jobs: Vec<(&str, &Value)> = items
            .iter()
            .filter(|(k, v)| k.starts_with(&prefix) && !baseline_only(v))
            .map(|(k, v)| (&k[prefix.len()..], v))
            .collect();
        if jobs.is_empty() {
            return Err("repository has unfinished jobs or lacks durable completed-agent receipts".into());
        }
        let mut pr_refs = BTreeMap::new();
        for (id_s, item) in &jobs {
            let Some((kind, num_s)) = id_s.split_once(':') else {
                return Err("invalid job identity".into());
            };
            let Ok(num) = num_s.parse::<u64>() else {
                return Err("invalid job identity".into());
            };
            let ready = item
                .get("workspaceCleanupReady")
                .and_then(Value::as_bool)
                .unwrap_or(false);
            let active_sess = item
                .get("workspaceSessions")
                .and_then(Value::as_array)
                .is_some_and(|a| !a.is_empty());
            if !completed(kind, item) || !ready || active_sess {
                return Err("repository has unfinished jobs or lacks durable completed-agent receipts".into());
            }
            pr_refs.extend(job_refs(kind, num, item)?);
        }

        let members = worktree_records(&clone)?;
        if members.len() != 1
            || norm_compare_key(&members[0].0) != norm_compare_key(&clone)
            || members[0]
                .1
                .iter()
                .any(|f| f.starts_with("locked") || f.starts_with("prunable"))
        {
            return Err("registered, locked or foreign worktrees still depend on this clone".into());
        }
        let git_dir = git_clean_env(&clone, &["rev-parse", "--absolute-git-dir"])?;
        if norm_compare_key(Path::new(git_dir.trim())) != norm_compare_key(&clone.join(".git")) {
            return Err("clone Git directory is external".into());
        }
        let toplevel = git_clean_env(&clone, &["rev-parse", "--show-toplevel"])?;
        if norm_compare_key(Path::new(toplevel.trim())) != norm_compare_key(&clone) {
            return Err("clone Git inspection resolves to a different working directory".into());
        }
        let cur_meta = json!(metadata_fingerprint(&clone)?);
        if receipt.get("metadata") != Some(&cur_meta) {
            return Err("Git configuration, hooks or other protected metadata changed since creation".into());
        }
        walk_check_plain(&clone, false)?;
        walk_check_plain(&clone.join(".git"), true)?;
        clean_worktree(&clone, None)?;

        let pull_refs: Vec<String> = pr_refs.values().cloned().collect();
        let remotes = remote_commits(&clone, &pull_refs)?;
        let mut rev_args: Vec<&str> = vec!["rev-list", "--max-count=1", "--all", "--reflog", "--not"];
        for c in &remotes {
            rev_args.push(c.as_str());
        }
        let unpushed = git_clean_env(&clone, &rev_args)?;
        if !unpushed.trim().is_empty() {
            return Err("clone contains local commits or refs not recoverable from origin".into());
        }

        if apply {
            fs::remove_dir_all(&clone)
                .map_err(|e| format!("failed removing clone: {e}"))?;
            let _ = fs::remove_file(&rp);
        }
        Ok(Some(CleanupRow {
            path: clone.to_string_lossy().into_owned(),
            action: if apply { "removed" } else { "would-remove" }.into(),
            reason: "completed and recoverable".into(),
        }))
    };

    match check() {
        Ok(None) => Vec::new(),
        Ok(Some(r)) => vec![r],
        Err(err) => {
            row.reason = err;
            vec![row]
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use dmb_core::process::run_cmd_full;
    use uuid::Uuid;

    fn test_git(cwd: &Path, args: &[&str]) -> String {
        let mut env: BTreeMap<String, String> = std::env::vars().collect();
        env.insert("GIT_CONFIG_NOSYSTEM".into(), "1".into());
        env.insert(
            "GIT_CONFIG_GLOBAL".into(),
            if cfg!(windows) { "NUL" } else { "/dev/null" }.into(),
        );
        env.insert("GIT_AUTHOR_NAME".into(), "Cleanup test".into());
        env.insert("GIT_AUTHOR_EMAIL".into(), "c@example.invalid".into());
        env.insert("GIT_COMMITTER_NAME".into(), "Cleanup test".into());
        env.insert("GIT_COMMITTER_EMAIL".into(), "c@example.invalid".into());
        let res = run_cmd_full("git", args, Some(cwd), Some(&env), None);
        assert_eq!(res.code, 0, "git {:?} failed: {}", args, res.stderr);
        res.stdout.trim().to_string()
    }

    #[test]
    fn test_workspace_cleanup_preview_remove_and_guards() {
        let base = std::env::temp_dir().join(format!("dmb-ws-cleanup-{}", Uuid::new_v4()));
        fs::create_dir_all(&base).unwrap();
        let remote = base.join("remote.git");
        let seed = base.join("seed");
        let work = base.join("work");
        let repo = "owner/project";
        let clone = work.join("repos").join("owner-project");
        let tree = work.join("worktrees").join("owner-project").join("issue1");

        test_git(&base, &["init", "--bare", &remote.to_string_lossy()]);
        test_git(&base, &["init", "-b", "main", &seed.to_string_lossy()]);
        fs::write(seed.join("file.txt"), "original\n").unwrap();
        test_git(&seed, &["add", "file.txt"]);
        test_git(&seed, &["commit", "-m", "initial"]);
        test_git(&seed, &["remote", "add", "origin", &remote.to_string_lossy()]);
        test_git(&seed, &["push", "origin", "main"]);
        test_git(&remote, &["symbolic-ref", "HEAD", "refs/heads/main"]);

        fs::create_dir_all(clone.parent().unwrap()).unwrap();
        test_git(
            &base,
            &[
                "clone",
                "--no-hardlinks",
                &remote.to_string_lossy(),
                &clone.to_string_lossy(),
            ],
        );
        claim_clone(&work, repo).unwrap();

        fs::create_dir_all(tree.parent().unwrap()).unwrap();
        test_git(
            &clone,
            &[
                "worktree",
                "add",
                "--detach",
                &tree.to_string_lossy(),
                "origin/main",
            ],
        );

        let mut item = json!({
            "status": "discussed",
            "workspacePaths": ["issue1"],
            "workspaceCleanupReady": true
        });
        record_worktree(&tree, &mut item).unwrap();

        // Unfinished item must be retained
        let mut unfinished = item.clone();
        unfinished["status"] = json!("blocked");
        let r_unfin = cleanup_item(&work, repo, "issue", 1, &unfinished, true);
        assert_eq!(r_unfin[0].action, "retain");
        assert!(r_unfin[0].reason.contains("unfinished"));

        // Path traversal escape rejected
        let mut escape = item.clone();
        escape["workspacePaths"] = json!(["../../../seed"]);
        let r_esc = cleanup_item(&work, repo, "issue", 1, &escape, true);
        assert_eq!(r_esc[0].action, "retain");
        assert!(r_esc[0].reason.contains("does not belong"));

        // Preview then real disposal of worktree and clone
        let preview = cleanup_item(&work, repo, "issue", 1, &item, false);
        assert_eq!(preview[0].action, "would-remove");
        assert!(tree.exists());

        let removed = cleanup_item(&work, repo, "issue", 1, &item, true);
        assert_eq!(removed[0].action, "removed");
        assert!(!tree.exists());

        let mut items = BTreeMap::new();
        items.insert("owner/project#issue:1".to_string(), item);
        let c_prev = cleanup_clone(&work, repo, &items, false);
        assert_eq!(c_prev[0].action, "would-remove");
        assert!(clone.exists());

        let c_rem = cleanup_clone(&work, repo, &items, true);
        assert_eq!(c_rem[0].action, "removed");
        assert!(!clone.exists());
        assert!(!receipt_path(&work, repo).exists());

        let _ = fs::remove_dir_all(&base);
    }
}
