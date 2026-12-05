use crate::process::{run_cmd, CmdResult};
use std::path::{Path, PathBuf};

pub fn git(root: &Path, args: &[&str]) -> CmdResult {
    let mut full = Vec::with_capacity(args.len() + 2);
    full.push("-C");
    let root_s = root.to_string_lossy().to_string();
    full.push(&root_s);
    full.extend_from_slice(args);
    run_cmd("git", &full)
}

pub fn git_stdout(root: &Path, args: &[&str]) -> Option<String> {
    let res = git(root, args);
    if res.code == 0 {
        Some(res.stdout)
    } else {
        None
    }
}

pub fn git_lines(root: &Path, args: &[&str]) -> Vec<String> {
    git_stdout(root, args)
        .map(|s| {
            s.lines()
                .map(|l| l.trim_end_matches('\r').to_string())
                .filter(|l| !l.is_empty())
                .collect()
        })
        .unwrap_or_default()
}

pub fn git_head_sha(root: &Path) -> Option<String> {
    git_stdout(root, &["rev-parse", "HEAD"]).map(|s| s.trim().to_string())
}

pub fn git_branch(root: &Path) -> Option<String> {
    git_stdout(root, &["rev-parse", "--abbrev-ref", "HEAD"]).map(|s| s.trim().to_string())
}

pub fn git_cat_file_exists(root: &Path, spec: &str) -> bool {
    git(root, &["cat-file", "-e", spec]).code == 0
}

pub fn git_show_blob(root: &Path, spec: &str) -> Option<String> {
    git_stdout(root, &["show", spec])
}

pub fn git_status_porcelain(root: &Path) -> Vec<String> {
    git_stdout(root, &["status", "--porcelain=v1", "-uall"])
        .map(|s| {
            s.lines()
                .map(|l| l.trim_end_matches('\r').to_string())
                .filter(|l| !l.is_empty())
                .collect()
        })
        .unwrap_or_default()
}

pub fn git_diff_names(root: &Path, base: Option<&str>, staged: bool) -> Vec<String> {
    if staged {
        return git_lines(root, &["diff", "--cached", "--name-only"]);
    }
    if let Some(b) = base {
        return git_lines(root, &["diff", "--name-only", &format!("{b}...HEAD")]);
    }
    let mut set = std::collections::BTreeSet::new();
    for f in git_lines(root, &["diff", "--name-only", "HEAD"]) {
        set.insert(f);
    }
    for f in git_lines(root, &["ls-files", "--others", "--exclude-standard"]) {
        set.insert(f);
    }
    set.into_iter().collect()
}

#[derive(Debug, Clone)]
pub struct WorktreeInfo {
    pub path: PathBuf,
    pub head: String,
    pub branch: String,
    pub detached: bool,
}

pub fn git_worktrees(root: &Path) -> Vec<WorktreeInfo> {
    let Some(out) = git_stdout(root, &["worktree", "list", "--porcelain"]) else {
        return Vec::new();
    };
    let mut items = Vec::new();
    let mut cur_path: Option<PathBuf> = None;
    let mut cur_head = String::new();
    let mut cur_branch = String::new();
    let mut detached = false;
    for raw in out.lines().chain(std::iter::once("")) {
        let line = raw.trim_end_matches('\r');
        if line.is_empty() {
            if let Some(p) = cur_path.take() {
                items.push(WorktreeInfo {
                    path: p,
                    head: std::mem::take(&mut cur_head),
                    branch: std::mem::take(&mut cur_branch),
                    detached,
                });
                detached = false;
            }
            continue;
        }
        if let Some(v) = line.strip_prefix("worktree ") {
            cur_path = Some(PathBuf::from(v.trim()));
        } else if let Some(v) = line.strip_prefix("HEAD ") {
            cur_head = v.trim().to_string();
        } else if let Some(v) = line.strip_prefix("branch ") {
            cur_branch = v
                .trim()
                .strip_prefix("refs/heads/")
                .unwrap_or(v.trim())
                .to_string();
        } else if line == "detached" {
            detached = true;
        }
    }
    items
}
