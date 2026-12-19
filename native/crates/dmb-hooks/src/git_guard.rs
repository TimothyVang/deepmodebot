use crate::common::{
    blank_quoted_text_args, find_sub_floor_min_flag, is_windows_path_token, is_windows_path_value,
    scrub_commit_messages, word_base,
};
use dmb_core::paths::lexically_normalize;
use dmb_core::process::new_command;
use regex::{Regex, RegexSet, RegexSetBuilder};
use serde_json::{json, Value};
use std::collections::HashMap;
use std::env;
use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

const DEFAULT_GIT_GUARD_PATTERNS: &str = r#"# Commands the git guard blocks.
# Discards uncommitted work
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +reset( +[^ ;&|]+)* +--hard
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +clean( +[^ ;&|]+)* +(-[a-zA-Z]*f|--force)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +(checkout|restore)( +[^ ;&|]+)* +(\.[/\\]*|"\.[/\\]*"|'\.[/\\]*'|:/|":/"|':/'|:\(top\)\.?|":\(top\)\.?"|':\(top\)\.?')( |;|&|\||\)|$)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +stash +(clear|drop)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +worktree +remove( +[^ ;&|]+)* +(-f|--force)

# Deletes branches or rewrites history. A force delete of local branches whose changes are all on origin's default branch stays allowed.
@unless-merged git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +branch( +[^ ;&|]+)* +(-[a-zA-Z]*D[a-zA-Z]*|-[a-zA-Z]*d[a-zA-Z]*f[a-zA-Z]*|-[a-zA-Z]*f[a-zA-Z]*d[a-zA-Z]*|(--delete|-[a-zA-Z]*d[a-zA-Z]*)( +[^ ;&|]+)* +(--force|-[a-zA-Z]*f[a-zA-Z]*)|(--force|-[a-zA-Z]*f[a-zA-Z]*)( +[^ ;&|]+)* +(--delete|-[a-zA-Z]*d[a-zA-Z]*))( |;|&|\||\)|$)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +(filter-branch|filter-repo)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +update-ref( +[^ ;&|]+)* +(-d|--delete)( |;|&|\||\)|$)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +reflog +expire
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +gc( +[^ ;&|]+)* +--prune=now

# Pushes that overwrite or delete remote history. --force-with-lease to a feature branch stays allowed.
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +push( +[^ ;&|]+)* +(--force|-f)( |;|&|\||\)|$)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +push( +[^ ;&|]+)* +-[a-zA-Z]*f[a-zA-Z]*( |;|&|\||\)|$)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +push( +[^ ;&|]+)* +["']?\+[^ ;&|]+
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +push( +[^ ;&|]+)* +(--mirror|--delete|-d|--prune)( |;|&|\||\)|$)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +push( +[^ ;&|]+)* +["']?:[^ ;&|]+

# Pushes straight to the default branch
@unless-requested git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +push( +[^ ;&|]+)* +["']?([^ ;&|'"]*:)?(refs/heads/)?(main|master|trunk)["']?( |;|&|\||\)|$)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +push( +[^ ;&|]+)* +--all( |;|&|\||\)|$)
@branch (main|master|trunk) git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +push( +-[^ ]+)*( +[^- ;&|)][^ ;&|)]*)?( +-[^ ]+)* *(;|&|\||\)|$)
@branch (main|master|trunk) git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +push( +[^ ;&|]+)* +["']?(HEAD|@)["']?( |;|&|\||\)|$)

# Bypasses verification hooks, zeroes quality thresholds, or tampers with reward-guard ledgers
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +commit( +[^ ;&|]+)* +(-n|--no-verify)( |;|&|\||\)|$)
(^|[ ;&|(])["']?--(skip-reference|skip-fidelity|skip-gates?|skip-verify|skip-validation|bypass-gate|pass-if-no-tests|passWithNoTests|no-cov|(update-snapshots|snapshot-update|overwrite-snapshots|updateSnapshot)(=[^ ;&|)'"]+)?)["']?( |;|&|\||\)|$)
(^|[ ;&|(])["']?(--require-spark-receipt( +|=)["']?false|--gate-mode( +|=)["']?off|--measured-gates( +|=)["']?off|--check-360( +|=)["']?(false|0))["']?( |;|&|\||\)|$)
(^|[ ;&|(])((jest|vitest|playwright +test)( +[^ ;&|]+)* +["']?(-u|--update)["']?|cargo( +[^ ;&|]+)* +insta +accept|(UPDATE_SNAPSHOTS|SNAPSHOT_UPDATE|INSTA_UPDATE)=["']?(1|true|always|all)["']?|go +test( +[^ ;&|]+)* +-run(=| +)["']?\^\$["']?)( |;|&|\||\)|$)
(reward-guard\.db|contract-lock\.json|judge_verdicts|reward_guard\.py +[^;&|]*record-judge)
"#;

struct Rule {
    command: Regex,
    branch: Option<Regex>,
    /// `@unless-merged`: a `git branch` delete is allowed when every named local branch is merged.
    unless_merged: bool,
    unless_requested: bool,
}

struct GitGuardRegexes {
    branch_rule: Regex,
    benign_search: Regex,
    cd_re: Regex,
    git_c_re: Regex,
    git_dir_re: Regex,
    env_git_dir_re: Regex,
    git_destructive_prefix: Regex,
    reward_hack_hint: Regex,
}

fn grx() -> &'static GitGuardRegexes {
    static RE: OnceLock<GitGuardRegexes> = OnceLock::new();
    RE.get_or_init(|| GitGuardRegexes {
        branch_rule: Regex::new(r"^@branch +([^ ]+) +(.+)$").expect("valid regex"),
        benign_search: Regex::new(r"^ *(grep|rg|echo|printf) +[^;&|<>()`$]*$").expect("valid regex"),
        cd_re: Regex::new(r#"(?:^|[;&|(\s])cd +(?:(?:-L|-P) +)*("[^"]*"|'[^']*'|[^\s;&|)]+)"#)
            .expect("valid regex"),
        git_c_re: Regex::new(r#" +-C +("[^"]*"|'[^']*'|[^ ;&|]+)"#).expect("valid regex"),
        git_dir_re: Regex::new(r#" +--git-dir(?:=| +)("[^"]*"|'[^']*'|[^ ;&|]+)"#)
            .expect("valid regex"),
        env_git_dir_re: Regex::new(
            r#"(?:^|[;&|(\s])(?:export +)?GIT_DIR=("[^"]*"|'[^']*'|[^\s;&|)]+)"#,
        )
        .expect("valid regex"),
        git_destructive_prefix: Regex::new(
            r"^ *git +(reset|clean|checkout|restore|stash|worktree|branch|filter|update-ref|reflog|gc|push)\b",
        )
        .expect("valid regex"),
        reward_hack_hint: Regex::new(
            r"--|jest|vitest|playwright|insta|SNAPSHOT|go +test|reward-guard|contract-lock|judge_verdicts|record-judge| -n(?: |$)",
        )
        .expect("valid regex"),
    })
}

fn parse_rules(text: &str) -> Result<Vec<Rule>, String> {
    let mut rules = Vec::new();
    for raw_line in text.lines() {
        let line = raw_line.trim_end_matches('\r');
        let trimmed = line.trim_start();
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }
        if let Some(rest) = trimmed.strip_prefix("@unless-merged ") {
            let cmd_re = Regex::new(&format!("(?m){}", rest.trim_start()))
                .map_err(|e| format!("invalid @unless-merged regex: {e}"))?;
            rules.push(Rule {
                command: cmd_re,
                branch: None,
                unless_merged: true,
                unless_requested: false,
            });
        } else if let Some(caps) = grx().branch_rule.captures(trimmed) {
            let branch_re = Regex::new(&format!("^({})$", &caps[1]))
                .map_err(|e| format!("invalid @branch regex: {e}"))?;
            let cmd_re = Regex::new(&format!("(?m){}", &caps[2]))
                .map_err(|e| format!("invalid branch command regex: {e}"))?;
            rules.push(Rule {
                command: cmd_re,
                branch: Some(branch_re),
                unless_merged: false,
                unless_requested: false,
            });
        } else {
            let requested = trimmed.strip_prefix("@unless-requested ");
            let line = requested.unwrap_or(line);
            let cmd_re = Regex::new(&format!("(?m){line}"))
                .map_err(|e| format!("invalid git-guard regex: {e}"))?;
            rules.push(Rule {
                command: cmd_re,
                branch: None,
                unless_merged: false,
                unless_requested: requested.is_some(),
            });
        }
    }
    Ok(rules)
}

struct DefaultRuleSet {
    rules: Vec<Rule>,
    set: RegexSet,
}

fn default_rules() -> &'static DefaultRuleSet {
    static RULES: OnceLock<DefaultRuleSet> = OnceLock::new();
    RULES.get_or_init(|| {
        let rules = parse_rules(DEFAULT_GIT_GUARD_PATTERNS).expect("valid embedded git-guard-patterns");
        let set = RegexSetBuilder::new(rules.iter().map(|r| r.command.as_str()))
            .size_limit(1 << 28)
            .dfa_size_limit(1 << 28)
            .build()
            .expect("embedded git-guard patterns form a regex set");
        DefaultRuleSet { rules, set }
    })
}

fn unquote(token: &str) -> &str {
    if token.len() >= 2
        && ((token.starts_with('"') && token.ends_with('"'))
            || (token.starts_with('\'') && token.ends_with('\'')))
    {
        &token[1..token.len() - 1]
    } else {
        token
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Hash)]
enum EffectiveGitTarget {
    UnresolvedVar,
    GitDir { git_dir: PathBuf, cwd: PathBuf },
    WorkDir(PathBuf),
}

fn has_unexpanded_var(target: &str) -> bool {
    target.contains('$') || target.contains('%') || target.contains('`')
}

fn resolve_path_against(base: &Path, target: &str) -> PathBuf {
    let p = Path::new(target);
    if p.is_absolute() {
        lexically_normalize(p)
    } else {
        lexically_normalize(&base.join(p))
    }
}

/// `before` holds every earlier line of the command plus this line up to the match, so a `cd`
/// on its own line applies to git commands on later lines, as it does in the shell.
fn resolve_effective_git_target(before: &str, match_text: &str, base_cwd: &Path) -> EffectiveGitTarget {
    let mut cwd = if base_cwd.is_absolute() {
        lexically_normalize(base_cwd)
    } else {
        let cur = env::current_dir().unwrap_or_else(|_| PathBuf::from("."));
        lexically_normalize(&cur.join(base_cwd))
    };
    let mut git_dir: Option<PathBuf> = None;
    for caps in grx().cd_re.captures_iter(before) {
        let target = unquote(&caps[1]);
        if has_unexpanded_var(target) {
            return EffectiveGitTarget::UnresolvedVar;
        }
        if !target.is_empty() && target != "-" {
            cwd = resolve_path_against(&cwd, target);
        }
    }
    for caps in grx().env_git_dir_re.captures_iter(before) {
        let target = unquote(&caps[1]);
        if has_unexpanded_var(target) {
            return EffectiveGitTarget::UnresolvedVar;
        }
        if !target.is_empty() {
            git_dir = Some(resolve_path_against(&cwd, target));
        }
    }
    for caps in grx().git_c_re.captures_iter(match_text) {
        let target = unquote(&caps[1]);
        if has_unexpanded_var(target) {
            return EffectiveGitTarget::UnresolvedVar;
        }
        if !target.is_empty() {
            cwd = resolve_path_against(&cwd, target);
        }
    }
    for caps in grx().git_dir_re.captures_iter(match_text) {
        let target = unquote(&caps[1]);
        if has_unexpanded_var(target) {
            return EffectiveGitTarget::UnresolvedVar;
        }
        if !target.is_empty() {
            git_dir = Some(resolve_path_against(&cwd, target));
        }
    }
    match git_dir {
        Some(gd) => EffectiveGitTarget::GitDir { git_dir: gd, cwd },
        None => EffectiveGitTarget::WorkDir(cwd),
    }
}

fn checked_out_branch(cwd: &Path, git_dir: Option<&Path>) -> Option<String> {
    let mut cmd = new_command("git");
    if let Some(gd) = git_dir {
        cmd.arg("--git-dir").arg(gd);
        if cwd.is_dir() {
            cmd.current_dir(cwd);
        }
    } else {
        if !cwd.is_dir() {
            return None;
        }
        cmd.current_dir(cwd);
    }
    cmd.args(["symbolic-ref", "--short", "-q", "HEAD"]);
    let out = cmd.output().ok()?;
    if !out.status.success() {
        return None;
    }
    let s = String::from_utf8_lossy(&out.stdout).trim().to_string();
    if s.is_empty() {
        None
    } else {
        Some(s)
    }
}

fn resolve_branch_for_target(target: &EffectiveGitTarget, base_cwd: &Path) -> Option<String> {
    match target {
        EffectiveGitTarget::UnresolvedVar => None,
        EffectiveGitTarget::GitDir { git_dir, cwd } => {
            checked_out_branch(cwd, Some(git_dir)).or_else(|| checked_out_branch(base_cwd, None))
        }
        EffectiveGitTarget::WorkDir(cwd) => {
            checked_out_branch(cwd, None).or_else(|| checked_out_branch(base_cwd, None))
        }
    }
}

fn git_in(target: &EffectiveGitTarget, args: &[&str]) -> Option<std::process::Output> {
    let mut cmd = new_command("git");
    match target {
        EffectiveGitTarget::UnresolvedVar => return None,
        EffectiveGitTarget::GitDir { git_dir, cwd } => {
            cmd.arg("--git-dir").arg(git_dir);
            if cwd.is_dir() {
                cmd.current_dir(cwd);
            }
        }
        EffectiveGitTarget::WorkDir(cwd) => {
            if !cwd.is_dir() {
                return None;
            }
            cmd.current_dir(cwd);
        }
    }
    cmd.args(args).output().ok()
}

fn git_stdout(target: &EffectiveGitTarget, args: &[&str]) -> Option<String> {
    let out = git_in(target, args)?;
    out.status
        .success()
        .then(|| String::from_utf8_lossy(&out.stdout).trim().to_string())
}

fn changed_paths(target: &EffectiveGitTarget, from: &str, to: &str) -> Option<Vec<String>> {
    let out = git_in(target, &["diff", "--name-only", "--no-renames", "-z", from, to])?;
    out.status.success().then(|| {
        String::from_utf8_lossy(&out.stdout)
            .split('\0')
            .filter(|p| !p.is_empty())
            .map(str::to_string)
            .collect()
    })
}

/// Whether deleting `tip` loses nothing that `base` lacks: `tip` is in `base`'s history, or
/// (a squash merge) no path the branch changed since it forked differs between the two.
fn merged_into(target: &EffectiveGitTarget, tip: &str, base: &str) -> bool {
    if git_in(target, &["merge-base", "--is-ancestor", tip, base]).is_some_and(|o| o.status.success()) {
        return true;
    }
    let Some(fork) = git_stdout(target, &["merge-base", tip, base]).filter(|s| !s.is_empty()) else {
        return false;
    };
    let (Some(branch_changes), Some(differs)) =
        (changed_paths(target, &fork, tip), changed_paths(target, base, tip))
    else {
        return false;
    };
    !branch_changes.iter().any(|p| differs.contains(p))
}

fn is_plain_branch_name(name: &str) -> bool {
    !name.is_empty()
        && !name.starts_with(['-', '/', '.'])
        && !name.ends_with(['/', '.'])
        && !name.contains("..")
        && name
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.' | b'/'))
        && !matches!(name, "main" | "master" | "trunk" | "HEAD")
}

fn is_branch_delete_option(tok: &str) -> bool {
    match tok.strip_prefix("--") {
        Some(long) => matches!(long, "delete" | "force" | "quiet"),
        None => tok.strip_prefix('-').is_some_and(|short| {
            !short.is_empty() && short.chars().all(|c| matches!(c, 'd' | 'D' | 'f' | 'q'))
        }),
    }
}

/// The local branches a `git branch` delete names, or `None` when the command does anything else:
/// remote-tracking (`-r`) deletes, other options, or names the shell would expand.
fn branch_delete_names(from_match: &str) -> Option<Vec<&str>> {
    let segment = from_match
        .split(|c: char| matches!(c, ';' | '&' | '|' | ')' | '<' | '>'))
        .next()
        .unwrap_or_default();
    let mut tokens = segment.split_whitespace().skip_while(|t| *t != "branch");
    tokens.next()?;
    let mut names = Vec::new();
    for tok in tokens {
        if tok.starts_with('-') {
            is_branch_delete_option(tok).then_some(())?;
        } else {
            is_plain_branch_name(tok).then_some(())?;
            names.push(tok);
        }
    }
    (!names.is_empty()).then_some(names)
}

/// Commits of origin's default branch: `origin/HEAD`, `origin/main` and `origin/master`.
fn default_branch_commits(target: &EffectiveGitTarget) -> Vec<String> {
    let mut bases: Vec<String> = Vec::new();
    for base in ["refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master"] {
        let spec = format!("{base}^{{commit}}");
        if let Some(sha) = git_stdout(target, &["rev-parse", "--verify", "-q", &spec]) {
            if !sha.is_empty() && !bases.contains(&sha) {
                bases.push(sha);
            }
        }
    }
    bases
}

/// A `git branch` delete whose every named local branch exists and is merged into origin's
/// default branch. Anything else is not.
fn deletes_only_merged_branches(before: &str, from_match: &str, matched: &str, base_cwd: &Path) -> bool {
    let Some(names) = branch_delete_names(from_match) else {
        return false;
    };
    let target = resolve_effective_git_target(before, matched, base_cwd);
    let bases = default_branch_commits(&target);
    !bases.is_empty() && names.iter().all(|name| {
        let spec = format!("refs/heads/{name}^{{commit}}");
        git_stdout(&target, &["rev-parse", "--verify", "-q", &spec])
            .filter(|tip| !tip.is_empty())
            .is_some_and(|tip| bases.iter().any(|base| merged_into(&target, &tip, base)))
    })
}

fn is_cmd_delim_byte(b: u8) -> bool {
    matches!(b, b';' | b'&' | b'|' | b'(' | b')')
}

fn consume_backtick_escape(
    chars: &mut std::iter::Peekable<std::str::Chars<'_>>,
    out: &mut String,
) {
    if let Some(&next) = chars.peek() {
        if !next.is_ascii_whitespace() {
            out.push(next);
            chars.next();
        }
    }
}

fn unescape_and_unquote_slice(raw: &str, preserve_backslashes: bool) -> (String, bool) {
    let mut unquoted = String::with_capacity(raw.len());
    let mut changed = false;
    let mut quote: Option<char> = None;
    let mut chars = raw.chars().peekable();
    while let Some(ch) = chars.next() {
        if quote == Some('\'') {
            if ch == '\'' {
                quote = None;
            } else {
                unquoted.push(ch);
            }
            continue;
        }
        if ch == '`' {
            changed = true;
            consume_backtick_escape(&mut chars, &mut unquoted);
        } else if quote.is_none() && ch == '\\' && !preserve_backslashes {
            changed = true;
            if let Some(next) = chars.next() {
                unquoted.push(next);
            }
        } else if quote == Some('"') && ch == '"' {
            quote = None;
        } else if quote.is_none() && (ch == '\'' || ch == '"') {
            quote = Some(ch);
            changed = true;
        } else {
            unquoted.push(ch);
        }
    }
    (unquoted, changed)
}

fn unescape_and_unquote_token(raw: &str, preserve_path: bool) -> (String, bool) {
    if preserve_path || is_windows_path_value(raw) {
        return unescape_and_unquote_slice(raw, true);
    }
    if let Some((lhs, rhs)) = raw.split_once('=') {
        if is_windows_path_value(rhs) {
            let (lhs_unq, lhs_changed) = unescape_and_unquote_slice(lhs, false);
            let (rhs_unq, rhs_changed) = unescape_and_unquote_slice(rhs, true);
            return (format!("{lhs_unq}={rhs_unq}"), lhs_changed || rhs_changed);
        }
    }
    unescape_and_unquote_slice(raw, false)
}

fn is_env_assign_token(tok: &str) -> bool {
    let Some((lhs, _)) = tok.split_once('=') else {
        return false;
    };
    !lhs.is_empty()
        && !lhs.as_bytes()[0].is_ascii_digit()
        && lhs
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'_')
}

fn normalize_git_guard_token(
    raw: &str,
    at_cmd_pos: &mut bool,
    next_is_path: &mut bool,
) -> String {
    let preserve_path = *next_is_path;
    *next_is_path = false;
    let (unq, changed) = unescape_and_unquote_token(raw, preserve_path);
    if *at_cmd_pos {
        if is_env_assign_token(&unq) {
            if changed
                && !unq
                    .bytes()
                    .any(|b| b.is_ascii_whitespace() || is_cmd_delim_byte(b))
            {
                return unq;
            }
            return raw.to_string();
        }
        let base = word_base(&unq);
        if matches!(
            base.as_str(),
            "sudo" | "time" | "command" | "env" | "nohup" | "exec" | "builtin" | "nice"
        ) {
            return base;
        }
        *at_cmd_pos = false;
        if base == "cd" {
            *next_is_path = true;
            return "cd".to_string();
        }
        if base == "git" {
            return "git".to_string();
        }
    } else if matches!(unq.as_str(), "-C" | "--git-dir" | "--work-tree")
        || (preserve_path && matches!(unq.as_str(), "-L" | "-P"))
    {
        *next_is_path = true;
    }
    if changed
        && !unq.is_empty()
        && !unq
            .bytes()
            .any(|b| b.is_ascii_whitespace() || is_cmd_delim_byte(b))
    {
        unq
    } else {
        raw.to_string()
    }
}

fn push_quoted_step(
    ch: char,
    quote: &mut Option<char>,
    tok: &mut String,
    chars: &mut std::iter::Peekable<std::str::Chars<'_>>,
) {
    tok.push(ch);
    if *quote == Some('"') && ch == '\\' {
        if let Some(next) = chars.next() {
            tok.push(next);
        }
    } else if Some(ch) == *quote {
        *quote = None;
    }
}

fn flush_git_token(
    out: &mut String,
    tok: &mut String,
    at_cmd_pos: &mut bool,
    next_is_path: &mut bool,
) {
    if !tok.is_empty() {
        out.push_str(&normalize_git_guard_token(tok, at_cmd_pos, next_is_path));
        tok.clear();
    }
}

fn normalize_git_guard_line(line: &str) -> String {
    let mut out = String::with_capacity(line.len());
    let mut tok = String::new();
    let mut quote: Option<char> = None;
    let mut at_cmd_pos = true;
    let mut next_is_path = false;
    let mut chars = line.chars().peekable();
    while let Some(ch) = chars.next() {
        if quote.is_some() {
            push_quoted_step(ch, &mut quote, &mut tok, &mut chars);
            continue;
        }
        let is_delim = ch.is_ascii() && is_cmd_delim_byte(ch as u8);
        if ch.is_ascii_whitespace() || is_delim {
            flush_git_token(&mut out, &mut tok, &mut at_cmd_pos, &mut next_is_path);
            out.push(ch);
            at_cmd_pos |= is_delim;
            if is_delim {
                next_is_path = false;
            }
            continue;
        }
        if ch == '\\' && !next_is_path && !is_windows_path_token(&tok) {
            tok.push(ch);
            if chars.peek().is_some_and(|&next| {
                !next.is_ascii_whitespace()
                    && !(next.is_ascii() && is_cmd_delim_byte(next as u8))
            }) {
                if let Some(next) = chars.next() {
                    tok.push(next);
                }
            }
            continue;
        }
        if ch == '\'' || ch == '"' {
            quote = Some(ch);
        }
        tok.push(ch);
    }
    flush_git_token(&mut out, &mut tok, &mut at_cmd_pos, &mut next_is_path);
    out
}

/// Normalized command lines, twice: as written, and with text arguments (sed/perl/echo strings)
/// blanked. Git rules read the blanked form; ledger and threshold rules do not, because an
/// interpreter can edit those files without spawning anything.
fn guard_lines(command: &str) -> Result<(Vec<String>, Vec<String>), String> {
    let normalized = command
        .replace("\\\r\n", " ")
        .replace("\\\n", " ")
        .replace("`\r\n", " ")
        .replace("`\n", " ")
        .replace('\t', " ");
    let mut norm_lines = Vec::new();
    let mut git_lines = Vec::new();
    for raw_line in normalized.lines().map(|raw| raw.trim_end_matches('\r')) {
        let scrubbed = scrub_commit_messages(raw_line);
        if grx().benign_search.is_match(&scrubbed) {
            continue;
        }
        let line = normalize_git_guard_line(&scrubbed);
        if let Some(min_hit) = find_sub_floor_min_flag(&line) {
            return Err(format!(
                "Blocked by anti-reward-hacking guard: \"{min_hit}\" sets a quality threshold below its metric floor."
            ));
        }
        norm_lines.push(line);
        git_lines.push(normalize_git_guard_line(&blank_quoted_text_args(&scrubbed)));
    }
    Ok((norm_lines, git_lines))
}

/// Whether a branch-scoped rule applies: the repository the command runs in (after every earlier
/// `cd`, `-C` or `GIT_DIR`) must have a matching branch checked out.
fn branch_rule_applies(
    branch_re: &Regex,
    before: &str,
    matched: &str,
    base_cwd: &Path,
    cache: &mut HashMap<EffectiveGitTarget, Option<String>>,
) -> bool {
    let target = resolve_effective_git_target(before, matched, base_cwd);
    // An unknown variable, or a `cd` into a directory that does not exist (the shell stays where
    // it was), leaves the real repository unknown: the rule applies.
    match &target {
        EffectiveGitTarget::UnresolvedVar => return true,
        EffectiveGitTarget::WorkDir(dir) if !dir.is_dir() => return true,
        _ => {}
    }
    let branch = cache
        .entry(target.clone())
        .or_insert_with(|| resolve_branch_for_target(&target, base_cwd));
    branch.as_deref().is_some_and(|b| branch_re.is_match(b))
}

/// Text whose `cd`s decide where a git command runs: earlier lines plus this line up to the match.
/// Earlier lines only count when every `cd` in them runs unconditionally; after `false && cd x`
/// the directory is unknown, so the guard falls back to this line alone and the starting
/// directory, as it did before lines were carried.
fn command_context(earlier: &[String], head: &str) -> String {
    let prior = without_subshells(&earlier.join("\n"));
    let conditional = prior.lines().any(|line| {
        grx().cd_re.find_iter(line).any(|m| {
            let lead = &line[..m.start()];
            let stmt = lead.rsplit(';').next().unwrap_or(lead);
            stmt.contains("&&") || stmt.contains("||")
        })
    });
    let own = without_subshells(head);
    if conditional {
        own
    } else {
        format!("{prior}\n{own}")
    }
}

/// Drop every closed `( ... )` group (outside quotes): a `cd` inside a subshell or `$( ... )` does
/// not change the directory of the commands after it. An unclosed `(` stays, because the git
/// command being checked runs inside it.
fn without_subshells(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    let mut opens: Vec<usize> = Vec::new();
    let mut quote: Option<char> = None;
    for ch in text.chars() {
        match (quote, ch) {
            (Some(q), c) if c == q => quote = None,
            (Some(_), _) => {}
            (None, '\'' | '"') => quote = Some(ch),
            (None, '(') => opens.push(out.len()),
            (None, ')') => {
                if let Some(start) = opens.pop() {
                    out.truncate(start);
                    continue;
                }
            }
            _ => {}
        }
        out.push(ch);
    }
    out
}

fn block_reason(rule: &Rule, matched: &str) -> String {
    if rule.unless_merged {
        return format!(
            "Blocked by the git guard: \"{}\" deletes a branch that is not provably merged. \
             Each named local branch must exist and have every change it made already on origin's default branch \
             (origin/HEAD, origin/main or origin/master; run `git fetch` first). Delete unmerged branches yourself.",
            matched.trim()
        );
    }
    let is_reward_hack = !grx().git_destructive_prefix.is_match(matched)
        && grx().reward_hack_hint.is_match(matched);
    if is_reward_hack {
        return format!(
            "Blocked by anti-reward-hacking guard: \"{}\" weakens a test/fidelity gate, skips verification, or tampers with provenance ledgers.",
            matched.trim()
        );
    }
    format!(
        "Blocked by the git guard: \"{matched}\" can destroy work or rewrite shared history. \
         Use a safe form instead (git stash, a new branch, git push --force-with-lease to your own feature branch, \
         a PR for the default branch), or ask the user to run it themselves."
    )
}

/// The first match of `rule` on `line` that applies. Every match is checked: a later `git push` on
/// the same line can target another repository than the first.
fn first_blocking_match<'a>(
    rule: &Rule,
    earlier: &[String],
    line: &'a str,
    base_cwd: &Path,
    cache: &mut HashMap<EffectiveGitTarget, Option<String>>,
) -> Option<&'a str> {
    rule.command.find_iter(line).find_map(|hit| {
        let applies = if rule.unless_merged {
            let before = command_context(earlier, &line[..hit.start()]);
            !deletes_only_merged_branches(&before, &line[hit.start()..], hit.as_str(), base_cwd)
        } else {
            rule.branch.as_ref().is_none_or(|branch_re| {
                let before = command_context(earlier, &line[..hit.start()]);
                branch_rule_applies(branch_re, &before, hit.as_str(), base_cwd, cache)
            })
        };
        applies.then_some(hit.as_str())
    })
}

fn is_git_rule(rule: &Rule) -> bool {
    rule.command.as_str().trim_start_matches("(?m)").starts_with("git(")
}

fn select_candidate_rules<'a>(
    rules: &'a [Rule],
    prefilter: Option<&RegexSet>,
    git_lines: &[String],
    norm_lines: &[String],
) -> Vec<&'a Rule> {
    let Some(set) = prefilter else {
        return rules.iter().collect();
    };
    let git_hits = set.matches(&git_lines.join("\n"));
    let norm_hits = set.matches(&norm_lines.join("\n"));
    rules
        .iter()
        .enumerate()
        .filter_map(|(idx, r)| {
            let hit = if is_git_rule(r) { git_hits.matched(idx) } else { norm_hits.matched(idx) };
            hit.then_some(r)
        })
        .collect()
}

fn check_default_rules(command: &str, base_cwd: &Path, payload: &Value) -> Option<String> {
    let defaults = default_rules();
    check_with_rules(command, base_cwd, &defaults.rules, Some(&defaults.set), payload)
}

fn check_with_rules(
    command: &str,
    base_cwd: &Path,
    rules: &[Rule],
    prefilter: Option<&RegexSet>,
    payload: &Value,
) -> Option<String> {
    if command.is_empty() {
        return None;
    }
    let (norm_lines, git_lines) = match guard_lines(command) {
        Ok(lines) => lines,
        Err(reason) => return Some(reason),
    };
    let mut branch_cache = HashMap::new();
    for rule in select_candidate_rules(rules, prefilter, &git_lines, &norm_lines) {
        let scan = if is_git_rule(rule) { &git_lines } else { &norm_lines };
        let Some(matched) = scan.iter().enumerate().find_map(|(idx, line)| {
            first_blocking_match(rule, &scan[..idx], line, base_cwd, &mut branch_cache)
        }) else { continue };
        if rule.unless_requested && crate::omp::requested_git_push(payload, base_cwd, command) {
            continue;
        }
        return Some(block_reason(rule, matched));
    }
    None
}

/// Checks whether a shell command should be blocked by the git guardrails / metric floor rules.
/// Returns `Some(reason)` if blocked, `None` if allowed.
pub fn check_git_command(command: &str, base_cwd: &Path) -> Option<String> {
    check_git_event(command, base_cwd, &Value::Null)
}

fn check_git_event(command: &str, base_cwd: &Path, payload: &Value) -> Option<String> {
    let override_path = env::var("DEEPMODEBOT_GIT_GUARD_PATTERNS").unwrap_or_default();
    let path = override_path.trim();
    if path.is_empty() {
        return check_default_rules(command, base_cwd, payload);
    }
    let Ok(text) = fs::read_to_string(path) else {
        return Some(format!("git guard: cannot read {path}; blocking until it is restored."));
    };
    match parse_rules(&text) {
        Ok(rules) => check_with_rules(command, base_cwd, &rules, None, &Value::Null),
        Err(e) => Some(format!("git guard: invalid pattern file {path} ({e}); blocking until it is restored.")),
    }
}

fn extract_command_and_cwd(val: &Value, default_cwd: &Path) -> (Option<String>, PathBuf) {
    let mut cwd = default_cwd.to_path_buf();
    if let Some(c) = val
        .get("cwd")
        .and_then(Value::as_str)
        .filter(|s| !s.trim().is_empty())
    {
        cwd = PathBuf::from(c.trim());
    } else if let Some(c) = val
        .get("ctx")
        .and_then(|x| x.get("cwd"))
        .and_then(Value::as_str)
        .filter(|s| !s.trim().is_empty())
    {
        cwd = PathBuf::from(c.trim());
    }

    // Claude Code hook format: { tool_input: { command }, cwd }
    if let Some(ti) = val.get("tool_input").and_then(Value::as_object) {
        if let Some(ic) = ti
            .get("cwd")
            .and_then(Value::as_str)
            .filter(|s| !s.trim().is_empty())
        {
            cwd = PathBuf::from(ic.trim());
        }
        if let Some(cmd) = ti.get("command").and_then(Value::as_str) {
            return (Some(cmd.to_string()), cwd);
        }
    }

    // omp tool_call format: { toolName: "bash"|"eval", input: { command|code, cwd } } or wrapped { event: { ... }, ctx: { ... } }
    let omp_ev = val.get("event").filter(|v| v.is_object()).unwrap_or(val);
    if let Some(tool_name) = omp_ev
        .get("toolName")
        .or_else(|| omp_ev.get("tool_name"))
        .and_then(Value::as_str)
    {
        let input = omp_ev.get("input").and_then(Value::as_object);
        if let Some(inp) = input {
            if let Some(ic) = inp
                .get("cwd")
                .and_then(Value::as_str)
                .filter(|s| !s.trim().is_empty())
            {
                cwd = PathBuf::from(ic.trim());
            }
            if matches!(tool_name, "bash" | "sh" | "omp_sh" | "omp_bash") {
                return (
                    inp.get("command").and_then(Value::as_str).map(String::from),
                    cwd,
                );
            }
            if matches!(tool_name, "eval" | "omp_eval") {
                return (
                    inp.get("code").and_then(Value::as_str).map(String::from),
                    cwd,
                );
            }
            return (None, cwd);
        }
    }

    // Antigravity format: { toolCall: { name, args: { CommandLine|command|cmd, Cwd|cwd } } }
    if let Some(tc) = val.get("toolCall").and_then(Value::as_object) {
        if let Some(args) = tc.get("args").and_then(Value::as_object) {
            if let Some(ic) = args
                .get("Cwd")
                .or_else(|| args.get("cwd"))
                .and_then(Value::as_str)
                .filter(|s| !s.trim().is_empty())
            {
                cwd = PathBuf::from(ic.trim());
            }
            if let Some(cmd) = args
                .get("CommandLine")
                .or_else(|| args.get("command"))
                .or_else(|| args.get("cmd"))
                .and_then(Value::as_str)
            {
                return (Some(cmd.to_string()), cwd);
            }
        }
    }

    // Flat format: { command: "..." }
    if let Some(cmd) = val.get("command").and_then(Value::as_str) {
        return (Some(cmd.to_string()), cwd);
    }

    (None, cwd)
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let mut cmd_arg: Option<String> = None;
    let mut cwd_arg: Option<PathBuf> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--command" | "--check" | "-c" => {
                if let Some(v) = args.get(i + 1) {
                    cmd_arg = Some(v.clone());
                    i += 2;
                    continue;
                }
            }
            "--cwd" => {
                if let Some(v) = args.get(i + 1) {
                    cwd_arg = Some(PathBuf::from(v));
                    i += 2;
                    continue;
                }
            }
            "--json" => {
                as_json = true;
            }
            other => {
                if let Some(v) = other.strip_prefix("--command=") {
                    cmd_arg = Some(v.to_string());
                } else if let Some(v) = other.strip_prefix("--check=") {
                    cmd_arg = Some(v.to_string());
                } else if let Some(v) = other.strip_prefix("--cwd=") {
                    cwd_arg = Some(PathBuf::from(v));
                }
            }
        }
        i += 1;
    }

    let default_cwd = cwd_arg
        .unwrap_or_else(|| env::current_dir().unwrap_or_else(|_| PathBuf::from(".")));

    let mut payload = Value::Null;
    let (command, eff_cwd) = if let Some(cmd) = cmd_arg {
        (Some(cmd), default_cwd)
    } else {
        let mut raw = String::new();
        let _ = io::stdin().read_to_string(&mut raw);
        let trimmed = raw.trim();
        if trimmed.is_empty() {
            (None, default_cwd)
        } else if let Ok(val) = serde_json::from_str::<Value>(trimmed) {
            payload = val;
            extract_command_and_cwd(&payload, &default_cwd)
        } else {
            (Some(raw), default_cwd)
        }
    };

    let blocked = command.as_deref().and_then(|cmd| check_git_event(cmd, &eff_cwd, &payload));

    if as_json {
        if let Some(reason) = blocked {
            println!("{}", json!({ "block": true, "reason": reason }));
        } else {
            println!("{{}}");
        }
        return ExitCode::SUCCESS;
    }

    if let Some(reason) = blocked {
        eprintln!("{reason}");
        ExitCode::from(2)
    } else {
        ExitCode::SUCCESS
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_extract_command_and_cwd_handles_sh_omp_sh_omp_bash_and_omp_eval() {
        let default_cwd = Path::new("/default");
        for tool in ["sh", "omp_sh", "omp_bash", "bash"] {
            let ev = json!({
                "event": {
                    "toolName": tool,
                    "input": { "command": "git reset --hard", "cwd": "/work" }
                }
            });
            let (cmd, cwd) = extract_command_and_cwd(&ev, default_cwd);
            assert_eq!(cmd.as_deref(), Some("git reset --hard"), "tool={tool}");
            assert_eq!(cwd, PathBuf::from("/work"), "tool={tool}");
        }
        for tool in ["eval", "omp_eval"] {
            let ev = json!({
                "event": {
                    "toolName": tool,
                    "input": { "code": "sh('git push --force')", "cwd": "/eval-work" }
                }
            });
            let (code, cwd) = extract_command_and_cwd(&ev, default_cwd);
            assert_eq!(code.as_deref(), Some("sh('git push --force')"), "tool={tool}");
            assert_eq!(cwd, PathBuf::from("/eval-work"), "tool={tool}");
        }
    }
}
