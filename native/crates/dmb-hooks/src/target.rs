use super::{check_pre_ship_verdict_for_cmd, check_stop_verdict, extra_write_roots_for, is_non_scratch_repo_write, path_inside_any, spec_rubric_mode, SpecMode};
use dmb_core::crypto::sha256_hex;
use dmb_core::paths::{norm_compare_key, real_path};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

// This only exempts literal reads from the live proof lock. Normal path,
// holdout, git and owner-rule checks still run on the original command.
fn inspection_step(step: &str) -> bool {
    let words: Vec<_> = step.split_ascii_whitespace().collect();
    let (args, flags): (&[&str], &[&str]) = match words.as_slice() {
        ["sleep", seconds] => return seconds.parse::<u8>().is_ok_and(|n| (1..=60).contains(&n)),
        ["pwd" | "Get-Location"] | ["git", "rev-parse", "HEAD" | "--show-toplevel"] => return true,
        ["git", "status", args @ ..] => (args, &["-s", "-sb", "--short", "--branch", "--porcelain"]),
        ["git", "diff", args @ ..] => (args, &["--stat", "--shortstat", "--name-only", "--name-status",
            "--cached", "--staged", "--check", "--numstat", "--no-ext-diff", "--no-textconv"]),
        ["git", "ls-files", args @ ..] => (args, &["--modified", "--others", "--exclude-standard"]),
        ["ls" | "dir" | "Get-ChildItem", args @ ..] => (args, &["-a", "-l", "-la", "-al", "-Force", "-Name"]),
        ["cat" | "Get-Content", args @ ..] => (args, &["-n", "-Raw", "-Tail", "-TotalCount", "-LiteralPath"]),
        ["head" | "tail", args @ ..] => (args, &["-n"]),
        ["grep" | "rg", args @ ..] => (args, &["-n", "-i", "-c", "-l", "-F", "--files", "--fixed-strings"]),
        ["sed", "-n", range, args @ ..] if print_range(range) => (args, &[]),
        _ => return false,
    };
    args.iter().all(|arg| !arg.starts_with('-') || *arg == "--" || flags.contains(arg))
}

fn print_range(value: &str) -> bool {
    let Some(range) = value.strip_suffix('p') else { return false };
    range.split(',').count() <= 2 && range.split(',').all(|n| !n.is_empty() && n.bytes().all(|b| b.is_ascii_digit()))
}

pub(crate) fn inspection_only(command: &str) -> bool {
    command.split("&&").flat_map(|part| part.split([';', '|'])).all(|step| {
        step.bytes().all(|b| b.is_ascii_alphanumeric() || b" \t./_-,:".contains(&b)) && inspection_step(step)
    })
}

pub fn session_shell_deny_reason(cwd: &Path, roots: &[PathBuf], command: Option<&str>) -> Option<String> {
    if command.is_some_and(inspection_only) {
        return None;
    }
    std::iter::once(cwd).chain(roots.iter().map(PathBuf::as_path)).find_map(verification_shell_deny_reason)
}

fn verification_shell_deny_reason(cwd: &Path) -> Option<String> {
    for root in cwd.ancestors() {
        if let Some(reason) = dmb_state::spec_rubric::verification_write_fence(root, &root.join("verification-shell")) {
            return Some(reason);
        }
    }
    None
}

pub fn verification_write_deny_reason(target: &Path) -> Option<String> {
    let start = if target.is_dir() { target } else { target.parent()? };
    for root in start.ancestors() {
        if let Some(reason) = dmb_state::spec_rubric::verification_write_fence(root, target) {
            return Some(reason);
        }
    }
    None
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct TargetGates {
    #[serde(default)]
    pub roots: Vec<PathBuf>,
    #[serde(default)]
    failure: String,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    deferred_recovery: BTreeMap<PathBuf, Option<String>>,
}

impl TargetGates {
    pub fn capture(&mut self, target: &Path, project: &[PathBuf]) -> Option<PathBuf> {
        let target = real_path(target);
        let mut allowed = project.to_vec();
        allowed.extend(extra_write_roots_for(project));
        if !path_inside_any(&target, &allowed) {
            return None;
        }
        let root = canonical_target_root(&target, &allowed)?;
        if is_non_scratch_repo_write(&root, &target)
            && !self.roots.iter().any(|p| norm_compare_key(p) == norm_compare_key(&root))
        {
            self.roots.push(root.clone());
        }
        Some(root)
    }

    pub fn ship(&self, fallback: &Path, sid: &str, enforced: bool, edited: bool, command: &str) -> Option<String> {
        let roots = match pinned_ship_root(fallback, sid, command) {
            Ok(Some(root)) => vec![root],
            Ok(None) => self.targets(fallback),
            Err(reason) => return Some(reason),
        };
        for root in roots {
            if let Some(reason) = unavailable_target(&root) {
                return Some(reason);
            }
            let mode = spec_rubric_mode(&root);
            if let Some(reason) = check_pre_ship_verdict_for_cmd(&root, sid, mode, enforced || mode == SpecMode::Always, edited, command) {
                return Some(format!("Target {}: {reason}", root.display()));
            }
        }
        None
    }

    pub fn stop(&mut self, fallback: &Path, sid: &str, enforced: bool, edited: bool, active: bool) -> Option<(String, bool)> {
        self.stop_with_deadline(fallback, sid, enforced, edited, active, None)
    }

    pub fn stop_recovering(&mut self, fallback: &Path, sid: &str, enforced: bool, edited: bool, active: bool) -> Option<(String, bool)> {
        let deadline = Instant::now() + Duration::from_secs(20);
        self.stop_with_deadline(fallback, sid, enforced, edited, active, Some(deadline))
    }

    fn stop_with_deadline(&mut self, fallback: &Path, sid: &str, enforced: bool, edited: bool, active: bool, deadline: Option<Instant>) -> Option<(String, bool)> {
        let roots = self.targets(fallback);
        let mut failures = Vec::new();
        for root in &roots {
            if let Some(reason) = unavailable_target(root) {
                failures.push(reason);
                continue;
            }
            let mode = spec_rubric_mode(root);
            let recovery = deadline.map(|deadline| super::StopRecovery { deadline, deferred: self.deferred_recovery.entry(root.clone()).or_default() });
            let Some(reason) = check_stop_verdict(root, sid, mode, enforced || mode == SpecMode::Always, edited, active, recovery) else { continue };
            if dmb_state::spec_rubric::verification_in_progress(root) {
                self.failure.clear();
                return Some((format!(
                    "Verification is still running in {}. Work independently or wait with sleep 30, then check again. Do not start a second verifier. Shipping still requires a passing result.",
                    root.display()
                ), false));
            }
            failures.push(format!("Target {}: {reason}", root.display()));
        }
        self.deferred_recovery.retain(|_, entry| entry.is_some());
        if failures.is_empty() {
            self.failure.clear();
            return None;
        }
        let reason = failures.join("\n");
        let mut inputs = stop_failure_inputs(&roots, sid);
        inputs.push_str(&reason);
        let fingerprint = sha256_hex(inputs.as_bytes());
        let repeated = self.failure == fingerprint;
        self.failure = fingerprint;
        let recovery = if repeated { "Unchanged failure: pause automated continuation; this is NOT approval. " } else { "" };
        Some((format!("{recovery}{reason}\nRecovery: run `dmb spec reverify-all --root <target>` and `dmb gate quality diff --root <target>` on the named target after fixing the reported failure, then retry. Shipping remains blocked until fresh target-bound receipts pass."), repeated))
    }

    fn targets(&self, fallback: &Path) -> Vec<PathBuf> {
        if self.roots.is_empty() { vec![real_path(fallback)] } else { self.roots.clone() }
    }
}

fn stop_failure_inputs(roots: &[PathBuf], sid: &str) -> String {
    let mut inputs = String::new();
    for root in roots {
        inputs.push_str(&norm_compare_key(root));
        if unavailable_target(root).is_some() { continue; }
        inputs.push_str(&dmb_state::spec_rubric::compute_tree_fingerprint(root));
        receipt_input(&root.join(".scratch/spec-rubric/sessions").join(format!("{sid}.json")), &mut inputs);
        receipt_input(&root.join(".scratch/code-quality/receipt.json"), &mut inputs);
    }
    inputs
}

fn pinned_ship_root(cwd: &Path, sid: &str, command: &str) -> Result<Option<PathBuf>, String> {
    if command.trim_start().starts_with("git ") {
        return crate::requested_push::pinned_worktree(cwd, sid, command);
    }
    pinned_merge_root(cwd, command)
}

fn pinned_merge_root(cwd: &Path, command: &str) -> Result<Option<PathBuf>, String> {
    static PINNED: std::sync::LazyLock<regex::Regex> = std::sync::LazyLock::new(|| {
        regex::Regex::new(concat!(
            r"\A(?:cd +(.+?) *&& *)?gh(?:\.exe)? +pr +merge +[1-9][0-9]* +(?:-R|--repo) +",
            r"([a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+) +--(?:squash|merge|rebase) +",
            r"--match-head-commit +([0-9a-fA-F]{40})\z"
        )).expect("literal pinned merge pattern")
    });
    let Some(args) = PINNED.captures(command.trim_matches(' ')) else {
        return Ok(None);
    };
    let root = match args.get(1) {
        Some(dir) => merge_worktree(cwd, dir.as_str())?,
        None => real_path(cwd),
    };
    verify_merge_checkout(&root, &args[2], &args[3])?;
    Ok(Some(root))
}

fn merge_worktree(cwd: &Path, raw: &str) -> Result<PathBuf, String> {
    let dir = raw.trim();
    let unquoted = ['"', '\''].iter().find_map(|q| dir.strip_prefix(*q)?.strip_suffix(*q)).unwrap_or(dir);
    if unquoted.is_empty() || unquoted.contains([';', '|', '&', '$', '`', '<', '>', '\n', '\r', '"', '\'']) {
        return Err(format!("Merge directory {dir} must be one plain path. Use `cd <worktree> && gh pr merge ...` with no other shell syntax."));
    }
    let root = real_path(&dmb_core::paths::absolute(unquoted, cwd));
    let info = root.is_dir().then(|| git_repo_info(&root)).flatten();
    let Some((toplevel, _, _)) = info.filter(|(_, shared, _)| Some(shared) == git_common_dir(cwd).as_ref()) else {
        return Err(format!("Merge directory {} is missing or belongs to a different repository. Merge from a worktree of this checkout.", root.display()));
    };
    if toplevel != norm_compare_key(&root) {
        return Err(format!("Merge directory {} must be the worktree root, not a subdirectory.", root.display()));
    }
    Ok(root)
}

fn git_common_dir(dir: &Path) -> Option<String> {
    let out = dmb_core::git::git(dir, &["rev-parse", "--path-format=absolute", "--git-common-dir"]);
    (out.code == 0).then(|| norm_compare_key(&real_path(Path::new(out.stdout.trim()))))
}

fn git_repo_info(dir: &Path) -> Option<(String, String, Option<String>)> {
    use dmb_core::git::git;
    let full = git(dir, &["rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "HEAD"]);
    let has_head = full.code == 0;
    let out = if has_head {
        full
    } else {
        git(dir, &["rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir"])
    };
    if out.code != 0 {
        return None;
    }
    let mut lines = out.stdout.lines().map(str::trim);
    let key = |line: &str| norm_compare_key(&real_path(Path::new(line)));
    let toplevel = key(lines.next()?);
    let common = key(lines.next()?);
    let head = if has_head { lines.next().map(String::from) } else { None };
    Some((toplevel, common, head))
}

fn verify_merge_checkout(root: &Path, repo: &str, sha: &str) -> Result<(), String> {
    use dmb_core::git::git;
    let info = git_repo_info(root);
    if info.as_ref().map(|(toplevel, _, _)| toplevel) != Some(&norm_compare_key(root)) {
        return Err(format!("Run this merge from the worktree root, not subdirectory {}.", root.display()));
    }
    let head = info.and_then(|(_, _, head)| head);
    if !head.is_some_and(|h| h.eq_ignore_ascii_case(sha)) {
        return Err(format!("Run this merge from the verified worktree with HEAD at {sha}. Set the tool cwd there or prefix `cd <worktree> &&`, then retry."));
    }
    let origin = git(root, &["remote", "get-url", "origin"]);
    let url = origin.stdout.trim().trim_end_matches('/');
    let slug = ["https://github.com/", "git@github.com:", "ssh://git@github.com/"]
        .iter().find_map(|prefix| url.strip_prefix(prefix));
    if origin.code != 0 || !slug.is_some_and(|s| s.strip_suffix(".git").unwrap_or(s).eq_ignore_ascii_case(repo)) {
        return Err(format!("Merge target {repo} does not match this checkout's GitHub origin. Retry in its verified worktree."));
    }
    Ok(())
}

fn canonical_target_root(target: &Path, allowed: &[PathBuf]) -> Option<PathBuf> {
    if let Some(repo) = target.ancestors().find(|p| p.join(".git").exists()) {
        let output = std::process::Command::new("git").arg("-C").arg(repo)
            .args(["rev-parse", "--show-toplevel"]).output().ok()?;
        if !output.status.success() {
            return None;
        }
        let path = PathBuf::from(String::from_utf8(output.stdout).ok()?.trim());
        let canonical = real_path(&path);
        return (norm_compare_key(&canonical) == norm_compare_key(repo)).then_some(canonical);
    }
    allowed.iter().filter(|p| path_inside_any(target, &[(*p).clone()]))
        .max_by_key(|p| p.components().count()).map(|p| real_path(p))
}

fn unavailable_target(root: &Path) -> Option<String> {
    if !root.is_dir() || norm_compare_key(root) != norm_compare_key(&real_path(root)) {
        Some(format!("Target {} is missing or its canonical identity changed; restore the authorized target before verification.", root.display()))
    } else {
        None
    }
}

#[cfg(test)]
mod efficiency_fence {
    use super::*;
    use std::fs::OpenOptions;

    #[test]
    fn stop_recovery_timeout_pauses_without_restarting_proof() {
        let root = std::env::temp_dir().join(format!("dmb-stop-timeout-{}", dmb_core::crypto::random_hex(6)));
        fs::create_dir_all(root.join(".scratch")).unwrap();
        let root = real_path(&root);
        let sid = "deadline-recovery";
        let target = root.join("ready.txt");
        let attempts = root.join(".scratch/attempts");
        fs::write(&target, "ready\n").unwrap();
        fs::write(root.join(".gitignore"), "/.scratch/\n").unwrap();
        fs::write(root.join("proof.cjs"), "const fs = require('node:fs'); if (fs.readFileSync('ready.txt', 'utf8').trim() !== 'ready') { fs.appendFileSync('.scratch/attempts', 'attempt\\n'); setInterval(() => {}, 1000); }").unwrap();
        let args = |command: &str, extra: &[&str]| {
            let mut args = vec![command.to_owned(), "--root".into(), root.to_string_lossy().into_owned(), "--slug".into(), "deadline".into()];
            args.extend(extra.iter().map(|arg| (*arg).to_owned()));
            dmb_state::spec_rubric::run_cli(&args)
        };
        assert_eq!(args("init", &["--title", "Deadline", "--session", sid, "--spec", "S1|Ready check|cmd:node proof.cjs"]), std::process::ExitCode::SUCCESS);
        assert_eq!(args("verify", &["--id", "S1"]), std::process::ExitCode::SUCCESS);
        fs::write(&target, "changed\n").unwrap();
        let mut gates = TargetGates::default();
        let (first, pause) = gates.stop_with_deadline(&root, sid, true, true, true, Some(Instant::now() + Duration::from_secs(12))).unwrap();
        assert!(!pause && first.contains("did not finish"), "{first}");
        assert_eq!(fs::read_to_string(&attempts).unwrap(), "attempt\n");
        let (second, pause) = gates.stop_with_deadline(&root, sid, true, true, true, Some(Instant::now() + Duration::from_secs(20))).unwrap();
        assert!(pause && second.contains("did not finish"), "{second}");
        assert_eq!(fs::read_to_string(&attempts).unwrap(), "attempt\n");
        fs::write(&target, "ready\n").unwrap();
        assert_eq!(gates.stop_recovering(&root, sid, true, true, true), None);

        assert_eq!(dmb_core::git::git(&root, &["init", "-q"]).code, 0);
        fs::write(&target, "ready\n\n").unwrap();
        let (expired, pause) = gates.stop_with_deadline(&root, sid, true, true, true, Some(Instant::now())).unwrap();
        assert!(!pause && expired.contains("STALE"), "{expired}");
        assert_eq!(fs::read_to_string(&attempts).unwrap(), "attempt\n");
        let recovery_deadline = Instant::now() + Duration::from_secs(90);
        assert_eq!(gates.stop_with_deadline(&root, sid, true, true, true, Some(recovery_deadline)), None);
        assert_eq!(gates.stop(&root, sid, true, true, true), None);
        assert_eq!(fs::read_to_string(&attempts).unwrap(), "attempt\n");
        fs::remove_dir_all(root).unwrap();
    }

    fn check_pending_verification(root: &Path) {
        assert!(inspection_only("sleep 30"));
        assert!(!inspection_only("sleep 30; git push"));
        assert!(!inspection_only("sleep 999"));
        let mut gates = TargetGates::default();
        for _ in 0..2 {
            let (reason, pause) = gates.stop(root, "waiting", true, true, true).unwrap();
            assert!(!pause && reason.contains("still running"), "{reason}");
        }
    }

    fn check_shell_inspection(root: &Path) {
        assert!(session_shell_deny_reason(root, &[], None).is_some());
        for cwd in [root, &root.join(".scratch")] {
            for command in [
                "git status --short data | head; git diff --stat data | tail -n 5",
                "git diff --cached --name-only", "git rev-parse HEAD", "ls -la",
                "sed -n 118,135p src/file.rs; git diff --stat -- src/file.rs",
                "cat source.rs | grep -n main", "Get-Content source.rs", "pwd && git status -sb",
            ] {
                assert_eq!(super::super::rule_deny_reason(cwd, &[], command), None, "{command}");
            }
            for command in [
                "git push", "git status; git commit", "git diff --output=file",
                "git status > out", "cat file | sh", "ls $(touch out)", "ls \u{60}touch out\u{60}",
                "git status\nrm file", "sed -n 1w file", "rg --pre=cmd text", "git status & calc",
                "git -c core.pager=cmd diff", "git status || git push", "cat data | tee out",
            ] {
                assert!(super::super::rule_deny_reason(cwd, &[], command).is_some(), "{command}");
            }
        }
    }

    #[test]
    fn efficiency_fence_blocks_all_sessions_and_releases_on_drop() {
        let root = std::env::temp_dir().join(format!("dmb-fence-{}", dmb_core::crypto::random_hex(6)));
        fs::create_dir_all(root.join(".scratch/spec-rubric")).unwrap();
        fs::write(root.join("source.rs"), "fn main() {}").unwrap();
        let root = real_path(&root);
        let lock = OpenOptions::new().read(true).write(true).create(true).truncate(false)
            .open(root.join(".scratch/spec-rubric/verification.lock")).unwrap();
        lock.try_lock().unwrap();
        let target = root.join("source.rs");
        assert!(verification_write_deny_reason(&target).is_some());
        assert!(dmb_state::spec_rubric::verification_in_progress(&root));
        check_pending_verification(&root);
        assert!(verification_write_deny_reason(&root).is_some());
        assert!(verification_write_deny_reason(&root.join(".scratch")).is_some());
        assert!(super::super::anti_tamper_write_deny_reason("source.rs", &target, &target).is_some());
        assert!(super::super::rule_deny_reason(&root, &[], "git status").is_none());
        assert!(super::super::rule_deny_reason(&root.join(".scratch"), &[], "git status").is_none());
        assert!(super::super::rule_deny_reason(&root, &[], "git add .").is_some());
        check_shell_inspection(&root);
        assert!(verification_write_deny_reason(&root.join(".scratch/tmp/notes.txt")).is_none());
        for session in ["", "unrelated-session"] {
            let request = dmb_state::spec_rubric::HookCheckRequest {
                root: root.clone(), event: "pre-write".into(), session: session.into(),
                target: "source.rs".into(), ..Default::default()
            };
            assert!(dmb_state::spec_rubric::hook_check(&request).block);
        }
        let _ = lock.unlock();
        drop(lock);
        assert!(!dmb_state::spec_rubric::verification_in_progress(&root));
        assert!(verification_write_deny_reason(&target).is_none());
        fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn efficiency_fence_rejects_unavailable_lock_identity() {
        let root = std::env::temp_dir().join(format!("dmb-fence-bad-{}", dmb_core::crypto::random_hex(6)));
        fs::create_dir_all(root.join(".scratch/spec-rubric/verification.lock")).unwrap();
        let root = real_path(&root);
        assert!(verification_write_deny_reason(&root.join("source.rs")).is_some());
        assert!(!dmb_state::spec_rubric::verification_in_progress(&root));
        assert!(verification_write_deny_reason(&root.join(".scratch/tmp/notes.txt")).is_none());
        fs::remove_dir_all(root).unwrap();
    }
}

fn receipt_input(path: &Path, inputs: &mut String) {
    if let Ok(bytes) = fs::read(path) {
        inputs.push_str(&sha256_hex(&bytes));
    }
}
