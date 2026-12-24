use crate::process::{new_command, CmdResult};
use std::io::{self, BufRead, BufReader, Read, Write};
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

/// Reads one `git cat-file --batch` record. `Ok(None)` is an object that is missing, not a blob,
/// or larger than `max_bytes`.
fn read_batch_record(reader: &mut impl BufRead, max_bytes: u64) -> io::Result<Option<Vec<u8>>> {
    let mut header = Vec::new();
    if reader.read_until(b'\n', &mut header)? == 0 {
        return Err(io::ErrorKind::UnexpectedEof.into());
    }
    let header = String::from_utf8_lossy(&header);
    let mut parts = header.trim_end().split(' ');
    // A miss echoes the requested spec, which holds a `:`, so it never looks like an object id.
    let hit = match (parts.next(), parts.next(), parts.next(), parts.next()) {
        (Some(oid), Some(kind), Some(size), None) if oid.bytes().all(|b| b.is_ascii_hexdigit()) => {
            size.parse::<u64>().ok().map(|size| (kind, size))
        }
        _ => None,
    };
    let Some((kind, size)) = hit else {
        return Ok(None);
    };
    if kind != "blob" || size > max_bytes {
        let skipped = io::copy(&mut reader.take(size + 1), &mut io::sink())?;
        return if skipped == size + 1 { Ok(None) } else { Err(io::ErrorKind::UnexpectedEof.into()) };
    }
    let mut data = vec![0u8; size as usize];
    reader.read_exact(&mut data)?;
    reader.read_exact(&mut [0u8; 1])?;
    Ok(Some(data))
}

/// Calls `visit(index, content)` for every `<rev>:<path>` in `specs`, in order, using one git
/// process instead of one per file. `content` is `None` for a missing, non-blob or oversized object.
pub fn for_each_git_blob(
    root: &Path,
    specs: &[String],
    max_bytes: u64,
    mut visit: impl FnMut(usize, Option<Vec<u8>>),
) {
    let mut done = 0;
    // The batch protocol is line-based, so a path holding a newline cannot be requested through it.
    if !specs.is_empty() && !specs.iter().any(|s| s.contains(['\n', '\r'])) {
        let child = new_command("git")
            .arg("-C")
            .arg(root)
            .args(["cat-file", "--batch"])
            .env("GIT_OPTIONAL_LOCKS", "0")
            .env("GIT_TERMINAL_PROMPT", "0")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn();
        if let Ok(mut child) = child {
            let stdin = child.stdin.take();
            let stdout = child.stdout.take();
            std::thread::scope(|scope| {
                // Write from another thread: git blocks on a full stdout pipe while we still send specs.
                scope.spawn(move || {
                    if let Some(mut stdin) = stdin {
                        let _ = stdin.write_all(format!("{}\n", specs.join("\n")).as_bytes());
                    }
                });
                if let Some(stdout) = stdout {
                    let mut reader = BufReader::new(stdout);
                    while done < specs.len() {
                        let Ok(content) = read_batch_record(&mut reader, max_bytes) else { break };
                        visit(done, content);
                        done += 1;
                    }
                }
            });
            let _ = child.wait();
        }
    }
    for (idx, spec) in specs.iter().enumerate().skip(done) {
        let out = new_command("git").arg("-C").arg(root).args(["cat-file", "blob", spec]).stdin(Stdio::null()).output();
        let content = out.ok().filter(|o| o.status.success() && o.stdout.len() as u64 <= max_bytes);
        visit(idx, content.map(|o| o.stdout));
    }
}

/// [`for_each_git_blob`] collected in `specs` order.
pub fn git_blobs(root: &Path, specs: &[String], max_bytes: u64) -> Vec<Option<Vec<u8>>> {
    let mut out = Vec::with_capacity(specs.len());
    for_each_git_blob(root, specs, max_bytes, |_, content| out.push(content));
    out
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

    #[cfg(windows)]
    #[test]
    fn git_children_commit_little_memory_with_or_without_the_launcher_path() {
        use crate::process::{status_with_peak_memory, which};
        let on_path = which("git").expect("git on PATH");
        for program in ["git", &on_path.to_string_lossy()] {
            let mut cmd = new_command(program);
            cmd.arg("--version").stdout(Stdio::null());
            let (status, peak) = status_with_peak_memory(&mut cmd).unwrap();
            assert!(status.success());
            assert!(peak < 6 << 20, "{program} committed {peak} bytes");
        }
    }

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

    #[test]
    fn batched_blobs_match_their_specs_across_misses_binary_and_oversized_files() {
        let dir = std::env::temp_dir().join(format!("dmb-core-blobs-{}", crate::crypto::random_hex(6)));
        std::fs::create_dir_all(dir.join("sub")).unwrap();
        assert_eq!(git(&dir, &["init", "-q", "-b", "main"]).code, 0);
        let big = vec![b'x'; 300_000];
        std::fs::write(dir.join("a b.txt"), "spaced\n").unwrap();
        std::fs::write(dir.join("empty"), "").unwrap();
        std::fs::write(dir.join("sub/bin"), [0u8, 10, 13, 255]).unwrap();
        std::fs::write(dir.join("big"), &big).unwrap();
        assert_eq!(git(&dir, &["-c", "core.autocrlf=false", "add", "-A"]).code, 0);
        let specs: Vec<String> = [":big", ":no such file", ":a b.txt", ":empty", ":sub/bin", ":gone"]
            .iter()
            .map(|s| s.to_string())
            .collect();
        let small = vec![Some(b"spaced\n".to_vec()), Some(Vec::new()), Some(vec![0u8, 10, 13, 255]), None];
        let expect = |first: Option<Vec<u8>>| [vec![first, None], small.clone()].concat();
        assert_eq!(git_blobs(&dir, &specs, 1 << 20), expect(Some(big)));
        assert_eq!(git_blobs(&dir, &specs, 1000), expect(None));

        let with_newline: Vec<String> = [":empty", ":a\nb", ":a b.txt"].iter().map(|s| s.to_string()).collect();
        assert_eq!(
            git_blobs(&dir, &with_newline, 1000),
            vec![Some(Vec::new()), None, Some(b"spaced\n".to_vec())]
        );
        assert!(git_blobs(&dir, &[], 1000).is_empty());
        let _ = std::fs::remove_dir_all(&dir);
    }
}
