use crate::common::{find_sub_floor_min_flag, scrub_commit_messages};
use dmb_core::paths::lexically_normalize;
use dmb_core::process::new_command;
use regex::Regex;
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
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +(checkout|restore)( +[^ ;&|]+)* +(\.|"\."|'\.')( |;|&|\||\)|$)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +stash +(clear|drop)
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +worktree +remove( +[^ ;&|]+)* +(-f|--force)

# Deletes branches or rewrites history
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +branch( +[^ ;&|]+)* +(-[a-zA-Z]*D[a-zA-Z]*|-[a-zA-Z]*d[a-zA-Z]*f[a-zA-Z]*|-[a-zA-Z]*f[a-zA-Z]*d[a-zA-Z]*|(--delete|-[a-zA-Z]*d[a-zA-Z]*)( +[^ ;&|]+)* +(--force|-[a-zA-Z]*f[a-zA-Z]*)|(--force|-[a-zA-Z]*f[a-zA-Z]*)( +[^ ;&|]+)* +(--delete|-[a-zA-Z]*d[a-zA-Z]*))( |;|&|\||\)|$)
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
git( +(-[cC]|--git-dir|--work-tree|--namespace) +("[^"]*"|'[^']*'|[^ "'-])("[^"]*"|'[^']*'|[^ "'])*| +-("[^"]*"|'[^']*'|[^ "';&|])+)* +push( +[^ ;&|]+)* +["']?([^ ;&|'"]*:)?(refs/heads/)?(main|master|trunk)["']?( |;|&|\||\)|$)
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
}

struct GitGuardRegexes {
    branch_rule: Regex,
    benign_search: Regex,
    cd_re: Regex,
    git_c_re: Regex,
    git_destructive_prefix: Regex,
    reward_hack_hint: Regex,
}

fn grx() -> &'static GitGuardRegexes {
    static RE: OnceLock<GitGuardRegexes> = OnceLock::new();
    RE.get_or_init(|| GitGuardRegexes {
        branch_rule: Regex::new(r"^@branch +([^ ]+) +(.+)$").expect("valid regex"),
        benign_search: Regex::new(r"^ *(grep|rg|echo|printf) +[^;&|<>()`$]*$").expect("valid regex"),
        cd_re: Regex::new(r#"(?:^|[;&|(\s])cd +(?:(?:-L|-P) +)*("[^"]*"|'[^']*'|[^ ;&|)]+)"#)
            .expect("valid regex"),
        git_c_re: Regex::new(r#"\bgit\b(?: +[^ ;&|]+)*? +-C +("[^"]*"|'[^']*'|[^ ;&|]+)"#)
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
        if let Some(caps) = grx().branch_rule.captures(trimmed) {
            let branch_re = Regex::new(&format!("^({})$", &caps[1]))
                .map_err(|e| format!("invalid @branch regex: {e}"))?;
            let cmd_re = Regex::new(&format!("(?m){}", &caps[2]))
                .map_err(|e| format!("invalid branch command regex: {e}"))?;
            rules.push(Rule {
                command: cmd_re,
                branch: Some(branch_re),
            });
        } else {
            let cmd_re = Regex::new(&format!("(?m){line}"))
                .map_err(|e| format!("invalid git-guard regex: {e}"))?;
            rules.push(Rule {
                command: cmd_re,
                branch: None,
            });
        }
    }
    Ok(rules)
}

fn default_rules() -> &'static Vec<Rule> {
    static RULES: OnceLock<Vec<Rule>> = OnceLock::new();
    RULES.get_or_init(|| {
        parse_rules(DEFAULT_GIT_GUARD_PATTERNS).expect("valid embedded git-guard-patterns")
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

fn resolve_effective_cwd(line: &str, match_start: usize, match_text: &str, base_cwd: &Path) -> PathBuf {
    let mut cwd = if base_cwd.is_absolute() {
        lexically_normalize(base_cwd)
    } else {
        let cur = env::current_dir().unwrap_or_else(|_| PathBuf::from("."));
        lexically_normalize(&cur.join(base_cwd))
    };
    let before = &line[..match_start];
    for caps in grx().cd_re.captures_iter(before) {
        let target = unquote(&caps[1]);
        if !target.is_empty() && target != "-" {
            let p = Path::new(target);
            cwd = if p.is_absolute() {
                lexically_normalize(p)
            } else {
                lexically_normalize(&cwd.join(p))
            };
        }
    }
    for caps in grx().git_c_re.captures_iter(match_text) {
        let target = unquote(&caps[1]);
        if !target.is_empty() {
            let p = Path::new(target);
            cwd = if p.is_absolute() {
                lexically_normalize(p)
            } else {
                lexically_normalize(&cwd.join(p))
            };
        }
    }
    cwd
}

fn checked_out_branch(cwd: &Path) -> Option<String> {
    let mut cmd = new_command("git");
    cmd.args(["symbolic-ref", "--short", "-q", "HEAD"])
        .current_dir(cwd);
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

fn check_with_rules(command: &str, base_cwd: &Path, rules: &[Rule]) -> Option<String> {
    if command.is_empty() {
        return None;
    }
    let normalized = command
        .replace("\\\r\n", " ")
        .replace("\\\n", " ")
        .replace('\t', " ");
    let lines: Vec<String> = normalized
        .lines()
        .map(|raw| raw.trim_end_matches('\r').to_string())
        .collect();

    for raw_line in &lines {
        let line = scrub_commit_messages(raw_line);
        if grx().benign_search.is_match(&line) {
            continue;
        }
        if let Some(min_hit) = find_sub_floor_min_flag(&line) {
            return Some(format!(
                "Blocked by anti-reward-hacking guard: \"{min_hit}\" sets a quality threshold below its metric floor."
            ));
        }
    }

    let mut branch_cache: HashMap<PathBuf, Option<String>> = HashMap::new();
    for rule in rules {
        for raw_line in &lines {
            let line = scrub_commit_messages(raw_line);
            if grx().benign_search.is_match(&line) {
                continue;
            }
            let Some(hit) = rule.command.find(&line) else {
                continue;
            };
            if let Some(ref branch_re) = rule.branch {
                let target_cwd =
                    resolve_effective_cwd(&line, hit.start(), hit.as_str(), base_cwd);
                let branch = branch_cache
                    .entry(target_cwd.clone())
                    .or_insert_with(|| checked_out_branch(&target_cwd));
                let Some(ref b) = branch else {
                    continue;
                };
                if !branch_re.is_match(b) {
                    continue;
                }
            }
            let matched = hit.as_str();
            let is_reward_hack = !grx().git_destructive_prefix.is_match(matched)
                && grx().reward_hack_hint.is_match(matched);
            if is_reward_hack {
                return Some(format!(
                    "Blocked by anti-reward-hacking guard: \"{}\" weakens a test/fidelity gate, skips verification, or tampers with provenance ledgers.",
                    matched.trim()
                ));
            }
            return Some(format!(
                "Blocked by the git guard: \"{matched}\" can destroy work or rewrite shared history. \
                 Use a safe form instead (git stash, a new branch, git push --force-with-lease to your own feature branch, \
                 a PR for the default branch), or ask the user to run it themselves."
            ));
        }
    }

    None
}

/// Checks whether a shell command should be blocked by the git guardrails / metric floor rules.
/// Returns `Some(reason)` if blocked, `None` if allowed.
pub fn check_git_command(command: &str, base_cwd: &Path) -> Option<String> {
    if let Ok(override_path) = env::var("DEEPMODEBOT_GIT_GUARD_PATTERNS") {
        let trimmed = override_path.trim();
        if !trimmed.is_empty() {
            match fs::read_to_string(trimmed) {
                Ok(text) => match parse_rules(&text) {
                    Ok(custom_rules) => return check_with_rules(command, base_cwd, &custom_rules),
                    Err(e) => {
                        return Some(format!(
                            "git guard: invalid pattern file {trimmed} ({e}); blocking until it is restored."
                        ));
                    }
                },
                Err(_) => {
                    return Some(format!(
                        "git guard: cannot read {trimmed}; blocking until it is restored."
                    ));
                }
            }
        }
    }
    check_with_rules(command, base_cwd, default_rules())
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
            if tool_name == "bash" {
                return (
                    inp.get("command").and_then(Value::as_str).map(String::from),
                    cwd,
                );
            }
            if tool_name == "eval" {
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

    let (command, eff_cwd) = if let Some(cmd) = cmd_arg {
        (Some(cmd), default_cwd)
    } else {
        let mut raw = String::new();
        let _ = io::stdin().read_to_string(&mut raw);
        let trimmed = raw.trim();
        if trimmed.is_empty() {
            (None, default_cwd)
        } else if let Ok(val) = serde_json::from_str::<Value>(trimmed) {
            extract_command_and_cwd(&val, &default_cwd)
        } else {
            (Some(raw), default_cwd)
        }
    };

    let blocked = command
        .as_deref()
        .and_then(|c| check_git_command(c, &eff_cwd));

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
