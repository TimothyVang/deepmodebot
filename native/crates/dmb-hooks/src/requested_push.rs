use crate::common::{check_pre_ship_verdict_for_cmd, spec_rubric_mode, SpecMode};
use dmb_core::crypto::sha256_hex;
use dmb_core::git::{git, git_branch, git_head_sha, git_stdout, git_worktrees, shipped_tree_mismatch};
use dmb_core::paths::{inside, norm_compare_key, real_path};
use regex::Regex;
use serde::{Deserialize, Serialize};
use std::path::{Path, PathBuf};
use std::sync::LazyLock;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub(crate) struct RequestedPush {
    root: PathBuf,
    origin: String,
    branch: String,
    pub(crate) prompt_hash: String,
}

fn origin_id(root: &Path) -> Option<String> {
    let urls = git_stdout(root, &["remote", "get-url", "--push", "--all", "origin"])?;
    let mut lines = urls.lines();
    let url = lines.next()?;
    if url.is_empty() || lines.next().is_some() || Path::new(url).is_relative() && !url.contains(':') {
        return None;
    }
    Some(sha256_hex(url.as_bytes()))
}

pub(crate) fn pinned_worktree(cwd: &Path, sid: &str, command: &str) -> Result<Option<PathBuf>, String> {
    static PINNED: LazyLock<Regex> = LazyLock::new(|| Regex::new(concat!(
        r"\Agit +-C +(\.worktrees/[a-zA-Z0-9_][a-zA-Z0-9_.-]*) +push +(?:--dry-run +)?origin +",
        r"([0-9a-f]{40}|[0-9a-f]{64}):refs/heads/([a-zA-Z0-9_][a-zA-Z0-9_./-]*)\z"
    )).expect("valid pinned worktree refspec"));
    let Some(args) = PINNED.captures(command.trim_matches(' ')) else { return Ok(None) };
    let branch = &args[3];
    if matches!(branch, "main" | "master" | "trunk") {
        return Ok(None);
    }
    let root = real_path(&cwd.join(&args[1]));
    let registered = git_worktrees(cwd).into_iter().any(|wt| {
        !wt.detached && wt.head == args[2] && wt.branch == branch
            && norm_compare_key(&wt.path) == norm_compare_key(&root)
    });
    if !registered || root.parent() != Some(real_path(cwd).join(".worktrees").as_path()) {
        return Err("Push requires a registered worktree with matching HEAD and branch.".into());
    }
    let common = ["rev-parse", "--path-format=absolute", "--git-common-dir"];
    let parent = git_stdout(cwd, &common).ok_or("Cannot resolve the parent Git repository.")?;
    let origin = origin_id(cwd).ok_or("Cannot resolve one origin push URL for the parent.")?;
    if git_stdout(&root, &common).as_ref() != Some(&parent) || origin_id(&root) != Some(origin) {
        return Err("Shipping worktree must share the parent Git repository and origin.".into());
    }
    if spec_rubric_mode(&root) == SpecMode::Off || !crate::common::has_session_board(&root, sid) {
        return Err(format!("Push requires this session's verification board in {}.", root.display()));
    }
    check_single_ref_config(&root)?;
    Ok(Some(root))
}

fn check_single_ref_config(root: &Path) -> Result<(), String> {
    let config = git(root, &["config", "--get-regexp", r"^(remote\.origin\.mirror|push\.followtags|push\.recursesubmodules)$"]);
    if config.code != 1 && (config.code != 0 || config.stdout.lines().any(|s| {
        !matches!(s.split_once(' ').map(|(_, v)| v.trim()), Some("false" | "no" | "off" | "0"))
    })) {
        return Err("Cannot guarantee a single branch push with this Git configuration.".into());
    }
    Ok(())
}

impl RequestedPush {
    pub(crate) fn from_prompt(root: &Path, prompt: &str) -> Option<Self> {
        static REQUEST: LazyLock<Regex> = LazyLock::new(|| Regex::new(concat!(
            r"\A(?i:(?:/deep +)?(?:please +)?(?:commit +(?:and|&) +)?",
            r"(?:push(?: +(?:everything|all(?: +changes)?|it|the changes|my changes|completed assets))?|sync +(?:completed assets|everything|all changes))",
            r"(?: +to +(?:origin/|origin +)?(?P<branch>main|master|trunk)| +to +(?:github|origin))?(?: +now)?[.!]?)\z"
        )).expect("valid explicit push request pattern"));
        let request = REQUEST.captures(prompt.trim())?;
        let branch = match request.name("branch") {
            Some(dest) => dest.as_str().to_ascii_lowercase(),
            None => git_branch(root).filter(|b| b != "HEAD")?,
        };
        Some(Self {
            root: real_path(root), origin: origin_id(root)?, branch,
            prompt_hash: sha256_hex(prompt.as_bytes()),
        })
    }

    pub(crate) fn directive(&self, sid: &str) -> String {
        format!("Push the requested work to origin/{0} this turn. Review scope and secrets; never stage unrelated files. \
            If other edits remain, use a clean detached worktree under .scratch at the intended commit. \
            Verify the shipping checkout with `dmb start --root <checkout> --session {sid} --slug <slug> --spec ...` \
            and `dmb prove --root <checkout> --slug <slug> --id <spec-id>` for each spec. Fetch and check fast-forward separately. \
            Run `git -C <checkout> push origin <full-HEAD-sha>:refs/heads/{0}` alone, then verify with git ls-remote. \
            Never force or use --all.", self.branch)
    }

    pub(crate) fn checkout(&self, cwd: &Path, command: &str) -> Option<Result<PathBuf, String>> {
        static PUSH: LazyLock<Regex> = LazyLock::new(|| Regex::new(concat!(
            r"\A(?:cd +([a-zA-Z0-9_./:-]+) +&& +git|git(?: +-C +([a-zA-Z0-9_./:-]+))?)",
            r" +push +origin +(HEAD|[0-9a-fA-F]{7,64}):refs/heads/([a-zA-Z0-9_./-]+)\z"
        )).expect("valid single-ref push command pattern"));
        let args = PUSH.captures(command.trim_matches(' '))?;
        let path = args.get(1).or_else(|| args.get(2))
            .map_or_else(|| cwd.to_path_buf(), |m| cwd.join(m.as_str()));
        Some(self.validate(&path, &args[3], &args[4]))
    }

    fn validate(&self, path: &Path, source: &str, dest: &str) -> Result<PathBuf, String> {
        let root = real_path(path);
        if dest != self.branch || !inside(&root, &self.root) || !root.join(".git").exists()
            || origin_id(&root).as_ref() != Some(&self.origin)
        {
            return Err(format!("Push must use a checkout of the requested origin and destination refs/heads/{}.", self.branch));
        }
        let head = git_head_sha(&root).ok_or("Push requires a committed HEAD.")?;
        if source != "HEAD" && git_stdout(&root, &["rev-parse", "--verify", source]).as_deref().map(str::trim) != Some(&head) {
            return Err("Push source must resolve to the verified checkout's HEAD.".into());
        }
        check_single_ref_config(&root)?;
        Ok(root)
    }

    pub(crate) fn check(root: &Path, sid: &str, command: &str) -> Option<String> {
        let mode = spec_rubric_mode(root);
        if mode == SpecMode::Off {
            if let Some(reason) = shipped_tree_mismatch(root) {
                return Some(reason);
            }
        }
        check_pre_ship_verdict_for_cmd(root, sid, mode, true, true, command)
    }
}
