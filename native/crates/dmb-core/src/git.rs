use crate::process::{new_command, CmdResult};
use std::path::{Path, PathBuf};
use std::process::Stdio;

pub fn git(root: &Path, args: &[&str]) -> CmdResult {
    let mut cmd = new_command("git");
    cmd.arg("-C")
        .arg(root)
        .args(["-c", "core.quotePath=false"])
        .args(args)
        .env("GIT_OPTIONAL_LOCKS", "0")
        .env("GIT_TERMINAL_PROMPT", "0")
        .stdin(Stdio::null());
    match cmd.output() {
        Ok(o) => {
            let stdout = String::from_utf8_lossy(&o.stdout).into_owned();
            let stderr = String::from_utf8_lossy(&o.stderr).into_owned();
            let out = if stderr.is_empty() {
                stdout.clone()
            } else if stdout.is_empty() {
                stderr.clone()
            } else {
                format!("{stdout}{stderr}")
            };
            CmdResult {
                code: o.status.code().unwrap_or(1),
                stdout,
                stderr,
                out,
            }
        }
        Err(e) => CmdResult::err(e.to_string()),
    }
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

/// Proofs run on the working tree; a push or merge ships HEAD. They must agree on every file
/// (tracked changes and untracked, non-ignored files), or a commit could carry contents no proof
/// ever ran on. Repositories without a commit
/// (or outside git) have nothing to compare and pass.
pub fn shipped_tree_mismatch(root: &Path) -> Option<String> {
    if git_head_sha(root).is_none() {
        return None;
    }
    let mut names = Vec::new();
    for args in [
        &["diff", "HEAD", "--name-only", "--no-renames", "--"][..],
        &["ls-files", "--others", "--exclude-standard"][..],
    ] {
        let out = git(root, args);
        if out.code != 0 {
            return Some(format!("cannot compare the working tree with HEAD (git {}): {}", args.join(" "), out.stderr.trim()));
        }
        names.extend(out.stdout.lines().map(str::to_owned));
    }
    let names: Vec<String> = names
        .into_iter()
        .filter(|n| n != ".scratch" && !n.starts_with(".scratch/") && !n.starts_with(".worktrees/"))
        .collect();
    if names.is_empty() {
        return None;
    }
    Some(format!(
        "the working tree differs from HEAD ({}{}); the proofs cover the working tree, not what ships. \
         Commit (or stash) these changes, then ship.",
        names.iter().take(5).cloned().collect::<Vec<_>>().join(", "),
        if names.len() > 5 { ", ..." } else { "" }
    ))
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

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn git_handles_non_ascii_paths_without_octal_quoting() {
        let dir = std::env::temp_dir().join(format!(
            "dmb-core-git-caf\u{00e9}-{}",
            crate::crypto::random_hex(6)
        ));
        std::fs::create_dir_all(&dir).unwrap();
        assert_eq!(git(&dir, &["init", "-q", "-b", "main"]).code, 0);
        std::fs::write(dir.join("caf\u{00e9}.txt"), "hello\n").unwrap();
        let status = git_status_porcelain(&dir);
        assert!(
            status.iter().any(|l| l.contains("caf\u{00e9}.txt") && !l.contains("\\303")),
            "expected unquoted UTF-8 path in status: {status:?}"
        );
        let _ = std::fs::remove_dir_all(&dir);
    }
}
