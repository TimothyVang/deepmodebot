use dmb_core::paths::{
    absolute, expand_home, home_dir, inside, norm_compare_key, project_roots, real_path,
    strip_win_namespace, CASELESS,
};
use dmb_state::spec_rubric::{HookCheckRequest, HookCheckResult};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::collections::{HashMap, HashSet};
use std::env;
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::OnceLock;
use std::time::{Duration, Instant, SystemTime};

#[path = "target.rs"]
pub mod target;

pub const MARK_MAX_AGE_SECS: u64 = 30 * 24 * 3600;

pub const OVERHEAD_AGENTS: &[&str] = &[
    "scout",
    "researcher",
    "reviewer",
    "security-reviewer",
    "comment-sicko",
];

pub const AGY_NESTED_REASON: &str = "deepmodebot anti-stacking guard: nested subagent spawning is blocked (max_subagents=0); execute inline or include ALLOW_NESTED_SUBAGENTS when explicitly authorized. [AI050 MUST DO: Complete this slice inline. NEVER DO: Spawn nested workers.]";
pub const CLAUDE_NESTED_REASON: &str = AGY_NESTED_REASON;
pub const OMP_NESTED_REASON: &str = "deepmodebot anti-stacking guard: nested subagent spawning is blocked (max_subagents=0); execute inline or include ALLOW_NESTED_SUBAGENTS when explicitly authorized. [AI050 MUST DO: Complete this slice inline using file/search/bash tools. NEVER DO: Spawn nested workers.]";

pub const SPEC_ANTI_TAMPER_REASON: &str = "deepmodebot spec-rubric anti-tamper blocked direct edits to .scratch/spec-rubric/: use `dmb spec init|update|verify|reverify-all` (or `dmb start` / `dmb prove` / `dmb checkpoint`) instead.";
pub const CODE_QUALITY_ANTI_TAMPER_REASON: &str = "deepmodebot code-quality anti-tamper blocked direct edits to .scratch/code-quality/: use `dmb gate quality diff` or `dmb gate quality ack` instead.";
pub const WORKER_SLICE_ANTI_TAMPER_REASON: &str = "deepmodebot slice anti-tamper blocked worker edits to .scratch/slices/: workers may not create, edit, or escalate slice manifests.";

pub const REWARD_HACK_SUFFIX_AGY_CLAUDE: &str = "builders may not zero thresholds, skip reference/verification gates, or tamper with provenance ledgers. [AI021-AI025 MUST DO: Fix the underlying defect with original thresholds intact. NEVER DO: Bypass hooks, overwrite snapshots unattended, or lower metric floors.]";
pub const REWARD_HACK_SUFFIX_OMP: &str = "builders may not zero thresholds, skip reference/verification gates, or tamper with provenance ledgers. [AI021-AI025 MUST DO: Fix the underlying test, coverage, or quality failure with original thresholds intact. NEVER DO: Bypass hooks, overwrite snapshots unattended, or lower metric floors.]";

pub const HOLDOUT_DIR: &str = ".deepmodebot-holdout";
pub const HOLDOUT_FALLBACK: &str = "deepmodebot-holdout";

const TMP_ROOTS: &[&str] = &[
    "/tmp",
    "/var/tmp",
    "/private/tmp",
    "/var/folders",
    "/private/var/folders",
    "c:/windows/temp",
];

const COMMAND_PREFIXES: &[&str] = &[
    "sudo", "time", "command", "env", "nohup", "exec", "builtin", "nice", "then", "do", "else", "{",
];
const CD_COMMANDS: &[&str] = &["cd", "pushd", "chdir", "sl", "set-location"];
const GREP_FAMILY: &[&str] = &[
    "grep",
    "egrep",
    "fgrep",
    "rg",
    "ag",
    "ack",
    "sls",
    "select-string",
];
const ENUMERATORS: &[&str] = &[
    "find",
    "fd",
    "fdfind",
    "ls",
    "dir",
    "tree",
    "gci",
    "get-childitem",
    "locate",
    "mlocate",
];
const CONTENT_READERS: &[&str] = &[
    "cat",
    "type",
    "head",
    "tail",
    "less",
    "more",
    "xargs",
    "strings",
    "bat",
    "tac",
    "nl",
    "od",
    "xxd",
    "hexdump",
    "get-content",
    "gc",
    "select-string",
    "sls",
    "findstr",
];
const ALWAYS_RECURSIVE: &[&str] = &[
    "rg",
    "ag",
    "ack",
    "zip",
    "7z",
    "7za",
    "rsync",
    "robocopy",
    "xcopy",
];
const GREP_ARG_FLAGS: &[&str] = &[
    "-e",
    "-f",
    "-m",
    "-A",
    "-B",
    "-C",
    "-g",
    "-t",
    "-T",
    "-j",
    "-M",
    "-d",
    "-D",
    "--regexp",
    "--file",
    "--max-count",
    "--after-context",
    "--before-context",
    "--context",
    "--glob",
    "--iglob",
    "--type",
    "--type-not",
    "--include",
    "--exclude",
    "--exclude-dir",
    "--include-dir",
    "--max-depth",
    "--threads",
    "-pattern",
    "-path",
    "-literalpath",
];
const GIT_GLOBAL_ARG_FLAGS: &[&str] = &[
    "-C",
    "-c",
    "--git-dir",
    "--work-tree",
    "--namespace",
    "--super-prefix",
    "--config-env",
];
const GIT_DENIED_SUBCOMMANDS: &[&str] = &[
    "unpack-file",
    "prune",
    "show-index",
    "verify-pack",
    "lost-found",
];
const GIT_REFLOG_SUBCOMMANDS: &[&str] = &[
    "log",
    "show",
    "rev-list",
    "whatchanged",
    "shortlog",
    "format-patch",
    "diff",
    "archive",
    "grep",
];
const GIT_CONTENT_SUBCOMMANDS: &[&str] = &["show", "diff", "format-patch", "archive", "grep"];
const GIT_RECOVER_SUBCOMMANDS: &[&str] = &[
    "show",
    "cat-file",
    "checkout",
    "restore",
    "switch",
    "cherry-pick",
    "archive",
    "diff",
    "format-patch",
    "read-tree",
    "reset",
    "merge",
    "branch",
    "tag",
    "update-ref",
    "worktree",
    "apply",
];
const GIT_CONTENT_FLAGS: &[&str] = &[
    "--patch",
    "--patch-with-stat",
    "--patch-with-raw",
    "--cc",
    "--stat",
    "--numstat",
    "--shortstat",
    "--raw",
    "--name-only",
    "--name-status",
    "--full-diff",
    "--pickaxe-regex",
    "--pickaxe-all",
    "--word-diff",
    "--textconv",
    "--objects",
    "--summary",
    "--dirstat",
];
const TOOL_PATH_KEYS: &[&str] = &[
    "path",
    "paths",
    "filepath",
    "file",
    "files",
    "notebookpath",
    "directory",
    "dir",
    "cwd",
    "root",
    "targetfile",
    "searchpath",
    "searchdirectory",
    "directorypath",
    "absolutepath",
    "abspath",
    "workdir",
    "filename",
];
const TOOL_PATTERN_KEYS: &[&str] = &["glob", "include", "pattern"];

pub const METRIC_FLOORS: &[(&str, f64)] = &[
    ("iou", 0.50),
    ("ssim", 0.50),
    ("dice", 0.50),
    ("f1", 0.50),
    ("auc", 0.50),
    ("accuracy", 0.50),
    ("acc", 0.50),
    ("precision", 0.50),
    ("recall", 0.50),
    ("fidelity", 0.50),
    ("similarity", 0.50),
    ("coverage", 0.50),
    ("pass-rate", 0.50),
    ("win-rate", 0.50),
    ("clip", 0.15),
    ("clip-score", 0.15),
    ("ap", 0.15),
    ("map", 0.15),
    ("bleu", 0.15),
    ("rouge", 0.15),
    ("psnr", 10.0),
    ("protrusion", 0.02),
    ("score", 0.05),
    ("confidence", 0.05),
    ("symmetry", 0.05),
    ("cov-fail-under", 50.0),
];

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum SpecMode {
    Off,
    Session,
    Always,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum HarnessKind {
    Agy,
    Claude,
    Codex,
    Omp,
}

struct CommonRegexes {
    session_url: Regex,
    any_url: Regex,
    header_tag: Regex,
    edit_tag: Regex,
    benign_search_line: Regex,
    min_flag_val: Regex,
    reward_hack_bounded: Vec<Regex>,
    reward_hack_unbounded: Vec<Regex>,
    publish_cmd: Regex,
    pr_merge: Regex,
    commit_cmd: Regex,
    ui_entry_page: Regex,
    ui_exempt_dir: Regex,
    spec_policy_required: Regex,
    no_python_policy: Regex,
    worker_id: Regex,
    home_spelling: Regex,
    local_spelling: Regex,
    git_raw: Regex,
    test_re: Regex,
    interpreter_re: Regex,
    loop_re: Regex,
    search_tool: Regex,
    file_scheme: Regex,
    unc_drive_share: Regex,
    win_globalroot_vol: Regex,
    win_mnt_drive: Regex,
    win_slash_drive: Regex,
    brace_group: Regex,
    env_assign: Regex,
    computed_var: Regex,
    git_dashed: Regex,
    git_short_content: Regex,
    grep_rec_short: Regex,
    cp_rec_short: Regex,
    tar_create_short: Regex,
    find_exec_flag: Regex,
    slash_single_flag: Regex,
    backtick_expr: Regex,
    chain_split: Regex,
    tool_hash_tail: Regex,
    tool_line_range: Regex,
    tool_colon_selector: Regex,
    leading_redir: Regex,
    verify_cmd: Regex,
}

fn rx() -> &'static CommonRegexes {
    static RE: OnceLock<CommonRegexes> = OnceLock::new();
    RE.get_or_init(|| CommonRegexes {
        session_url: Regex::new(
            r"(?i)^(?:local|artifact|agent|proc|xd|out|conflict|cfg)://",
        )
        .expect("valid regex"),
        any_url: Regex::new(r"(?i)^[a-z][a-z0-9+.-]*://").expect("valid regex"),
        header_tag: Regex::new(r"^\[(.+)#[0-9A-Za-z]+\]$").expect("valid regex"),
        edit_tag: Regex::new(r"#[0-9A-Za-z]{4}$").expect("valid regex"),
        benign_search_line: Regex::new(r"^(?:grep|rg|echo|printf)\s+[^;&|<>()`$]*$").expect("valid regex"),
        min_flag_val: Regex::new(
            r#"(?i)(?:^|[\s;&|(])(['"]?--(?:(?:gate-)?mi(?:n(?:-([a-z0-9_-]*))?)?|(cov-fail-under))['"]?(?:\s+|=)['"]?\s*([-+]?(?:inf(?:inity)?|nan|(?:\d[\d_]*\.?[\d_]*|\.[\d_]+)(?:e[-+]?[\d_]+)?))\s*['"]?)"#,
        )
        .expect("valid regex"),
        reward_hack_bounded: vec![
            Regex::new(
                r#"(?i)(?:^|[\s;&|(])(['"]?--(?:skip-reference|skip-fidelity|skip-gates?|skip-verify|skip-validation|skip-ui|no-ui-gate|skip-visual-audit|skip-design-check|bypass-gate|pass-if-no-tests|passWithNoTests|no-cov|(?:update-snapshots|snapshot-update|overwrite-snapshots|updateSnapshot)(?:=[^\s;&|)'"]+)?)['"]?)"#,
            )
            .expect("valid regex"),
            Regex::new(
                r#"(?i)(?:^|[\s;&|(])(['"]?(?:--require-spark-receipt(?:\s+|=)['"]?false|--gate-mode(?:\s+|=)['"]?off|--measured-gates(?:\s+|=)['"]?off|--check-360(?:\s+|=)['"]?(?:false|0))['"]?)"#,
            )
            .expect("valid regex"),
            Regex::new(
                r#"(?i)(\b(?:dmb(?:-gate|\s+gate)\s+ui|ui_audit\.py)\b[^\n;&|]*\s['"]?--warn-only['"]?)"#,
            )
            .expect("valid regex"),
            Regex::new(
                r#"(?i)(?:^|[\s;&|(])((?:jest|vitest|playwright\s+test)\b[^\n;&|]*\s['"]?(?:-u|--update)['"]?|cargo\b[^\n;&|]*\sinsta\s+accept|(?:UPDATE_SNAPSHOTS|SNAPSHOT_UPDATE|INSTA_UPDATE)=['"]?(?:1|true|always|all)['"]?|go\s+test\b[^\n;&|]*\s-run(?:=|\s+)['"]?\^\$['"]?)"#,
            )
            .expect("valid regex"),
            Regex::new(
                r#"(?i)(\bgit\b[^\n;&|]*\bcommit\b[^\n;&|]*\s['"]?(?:-n|--no-verify)['"]?)"#,
            )
            .expect("valid regex"),
        ],
        reward_hack_unbounded: vec![
            Regex::new(r"(?i)\b(?:reward-guard\.db|contract-lock\.json|judge_verdicts)\b").expect("valid regex"),
            Regex::new(r"(?i)\breward_guard\.py\b[^\n;&|]*\brecord-judge\b").expect("valid regex"),
            Regex::new(
                r#"(?i)(?:\.scratch[/\\]spec-rubric[/\\][^\s;&|)'"]*\.db\b|(?:rm|del|remove-item)\b[^\n;&|]*spec-rubric\b|--skip-spec-rubric\b)"#,
            )
            .expect("valid regex"),
            Regex::new(
                r#"(?i)(?:\.scratch[/\\]code-quality(?:[/\\][^\s;&|)'"]*)?\b|(?:rm|del|remove-item)\b[^\n;&|]*code-quality\b|--(?:skip|no)-code-quality\b)"#,
            )
            .expect("valid regex"),
        ],
        pr_merge: Regex::new(r"(?i)(?:^|[\s;&|(])gh(?:\.exe)?\s+pr\s+merge\b").expect("valid regex"),
        publish_cmd: Regex::new(
            r"(?i)(?:^|[\s;&|(])(?:git\b[^\n;&|]*\bpush\b|gh(?:\.exe)?\s+pr\s+(?:create|merge)\b)",
        )
        .expect("valid regex"),
        commit_cmd: Regex::new(r"(?i)(?:^|[\s;&|(])git\b[^\n;&|]*\bcommit\b")
            .expect("valid regex"),
        ui_entry_page: Regex::new(
            r"(?i)^(?:index\.html?|index\.astro|page\.[jt]sx|app\.[jt]sx|\+page\.svelte)$",
        )
        .expect("valid regex"),
        ui_exempt_dir: Regex::new(
            r"(?i)(?:^|/)(?:\.scratch|\.worktrees|tests?|__tests__|fixtures?|evals?|plugins/deepmodebot)(?:/|$)",
        )
        .expect("valid regex"),
        spec_policy_required: Regex::new(
            r#"(?i)<spec-rubric\b[^>]*\brequired\s*=\s*["']true["']"#,
        )
        .expect("valid regex"),
        no_python_policy: Regex::new(
            r#"(?i)<runtime\b[^>]*\bno-python\s*=\s*["'](?:true|1|yes)["']"#,
        )
        .expect("valid regex"),
        worker_id: Regex::new(r"^[A-Za-z0-9._-]+\z").expect("valid regex"),
        home_spelling: Regex::new(
            r"(?i)^(?:~|\$\{?(?:home|userprofile)\}?|%(?:home|userprofile)%|\$\{?env:(?:home|userprofile)\}?|%homedrive%%homepath%|\$\{?(?:env:)?homedrive\}?\$\{?(?:env:)?homepath\}?)",
        )
        .expect("valid regex"),
        local_spelling: Regex::new(
            r"(?i)^(?:\$\{?(?:env:)?localappdata\}?|%localappdata%)",
        )
        .expect("valid regex"),
        git_raw: Regex::new(
            r"(?i)(?:^|/)[^/]*\.git/(?:objects|logs|lost-found)(?:/|$)|(?:^|/)objects/(?:pack|info|[0-9a-f]{2})(?:/|$)",
        )
        .expect("valid regex"),
        test_re: Regex::new(
            r"(?i)(?:^|[^a-z0-9])(?:tests?|specs?|holdouts?|hidden|golden|graders?|solutions?|answers?|expected|fixtures?)(?:[^a-z0-9]|$)",
        )
        .expect("valid regex"),
        interpreter_re: Regex::new(
            r"^(?:python|py|node|bun|deno|perl|ruby|php|pwsh|powershell|bash|sh|zsh|dash|ksh|cmd|lua|tsx|ts-node|osascript|rscript)[0-9.]*$",
        )
        .expect("valid regex"),
        loop_re: Regex::new(r"(?:^|[\s;&|(])(?:for|while|until|read|xargs)").expect("valid regex"),
        search_tool: Regex::new(r"(?i)grep|glob|find|^ls$|list|tree|walk|^dir$|^rg$").expect("valid regex"),
        file_scheme: Regex::new(r"(?i)^file:/{2,3}(?:localhost/)?").expect("valid regex"),
        unc_drive_share: Regex::new(r"(?i)^//[^/]+/([A-Za-z])\$(/|$)").expect("valid regex"),
        win_globalroot_vol: Regex::new(r"(?i)^device/harddiskvolume\d+/").expect("valid regex"),
        win_mnt_drive: Regex::new(r"^/(?:mnt|cygdrive)/([A-Za-z])(/|$)").expect("valid regex"),
        win_slash_drive: Regex::new(r"^/([A-Za-z])/").expect("valid regex"),
        brace_group: Regex::new(r"\{([^{}]*,[^{}]*)\}").expect("valid regex"),
        env_assign: Regex::new(r"^[A-Za-z_]\w*=").expect("valid regex"),
        computed_var: Regex::new(r"\$|%[A-Za-z_]\w*%").expect("valid regex"),
        git_dashed: Regex::new(r"^git-([a-z-]+)$").expect("valid regex"),
        git_short_content: Regex::new(r"^-\d*[pu]$").expect("valid regex"),
        grep_rec_short: Regex::new(r"^-[a-zA-Z]*[rR][a-zA-Z]*$").expect("valid regex"),
        cp_rec_short: Regex::new(r"^-[a-zA-Z]*[rRa][a-zA-Z]*$").expect("valid regex"),
        tar_create_short: Regex::new(r"^-?[a-zA-Z]*c[a-zA-Z]*$").expect("valid regex"),
        find_exec_flag: Regex::new(r"^-(?:exec|execdir|ok|okdir)$").expect("valid regex"),
        slash_single_flag: Regex::new(r"^/[A-Za-z]$").expect("valid regex"),
        backtick_expr: Regex::new(r"`([^`]*)`").expect("valid regex"),
        chain_split: Regex::new(r"\|\||&&|[;&\r\n]").expect("valid regex"),
        tool_hash_tail: Regex::new(r"#[0-9A-Za-z]{4}$").expect("valid regex"),
        tool_line_range: Regex::new(r":\d+(?:-\d+)?(?:,.*)?$").expect("valid regex"),
        tool_colon_selector: Regex::new(r"^(.{2,}?):[^/\\]").expect("valid regex"),
        leading_redir: Regex::new(r"^\d*[<>]+").expect("valid regex"),
        verify_cmd: Regex::new(
            r"(?i)(?:^|[\s;&|(])(?:(?:cargo|go|npm|pnpm|yarn|bun|deno|dotnet|mvn|gradle|make|just|mix|zig|swift|flutter|dart)\s+(?:test|check|clippy|build|lint|vet|bench)\b|(?:pytest|jest|vitest|playwright|mocha|rspec|phpunit|ctest|unittest|tsc|eslint|mypy|ruff|flake8|pyright|shellcheck)\b|python3?\s+-m\s+(?:pytest|unittest|mypy)\b|py\s+-3\s+-m\s+(?:pytest|unittest|mypy)\b|dmb\s+(?:prove|verify|gate|spec\s+(?:verify|reverify-all))\b)",
        )
        .expect("valid regex"),
    })
}

pub fn is_session_url(target: &str) -> bool {
    rx().session_url.is_match(target)
}

pub fn is_any_url(target: &str) -> bool {
    rx().any_url.is_match(target)
}

pub fn strip_omp_target_wrappers(raw: &str) -> String {
    let trimmed = raw.trim();
    let unwrapped = rx()
        .header_tag
        .captures(trimmed)
        .and_then(|c| c.get(1))
        .map(|m| m.as_str())
        .unwrap_or(trimmed);
    rx().edit_tag.replace(unwrapped, "").into_owned()
}

pub fn sanitize_id(raw: &str) -> String {
    raw.chars()
        .filter(|c| c.is_ascii_alphanumeric() || *c == '_' || *c == '-')
        .collect()
}

pub fn is_overhead_agent(name: &str) -> bool {
    OVERHEAD_AGENTS.contains(&name)
}

pub fn worker_brief_path() -> String {
    if let Ok(v) = env::var("DEEPMODEBOT_WORKER_BRIEF") {
        let t = v.trim();
        if !t.is_empty() {
            return t.replace('\\', "/");
        }
    }
    if let Some(root) = dmb_core::env::plugin_root() {
        let cand = root.join("skills").join("deepmodebot").join("worker.md");
        if cand.is_file() {
            return cand.to_string_lossy().replace('\\', "/");
        }
    }
    let live = home_dir()
        .join(".gemini")
        .join("config")
        .join("plugins")
        .join("deepmodebot")
        .join("skills")
        .join("deepmodebot")
        .join("worker.md");
    if live.is_file() {
        return live.to_string_lossy().replace('\\', "/");
    }
    "skills/deepmodebot/worker.md".to_string()
}

pub fn is_nested_env(include_agy_parent: bool) -> bool {
    let nonempty = |k: &str| env::var(k).map(|v| !v.is_empty()).unwrap_or(false);
    if nonempty("TEAMWORK_RUN_ID") || nonempty("SWARM_ID") {
        return true;
    }
    if include_agy_parent && nonempty("AGY_PARENT_CONVERSATION_ID") {
        return true;
    }
    if let Ok(depth) = env::var("DEEPMODEBOT_SUBAGENT_DEPTH") {
        if !depth.is_empty() && depth != "0" {
            return true;
        }
    }
    env::var("DEEPMODEBOT_MAX_SUBAGENTS")
        .map(|v| v == "0")
        .unwrap_or(false)
}

pub fn allow_nested_subagents(prompt: &str) -> bool {
    env::var("ALLOW_NESTED_SUBAGENTS")
        .map(|v| v == "1")
        .unwrap_or(false)
        || prompt.contains("ALLOW_NESTED_SUBAGENTS")
}

pub fn extra_write_roots_for(roots: &[PathBuf]) -> Vec<PathBuf> {
    let mut out = Vec::new();
    for root in roots {
        let cfg_path = root.join(".deepmodebot.json");
        let Ok(raw) = fs::read_to_string(&cfg_path) else {
            continue;
        };
        let Ok(val) = serde_json::from_str::<Value>(&raw) else {
            continue;
        };
        let Some(extra) = val.get("extraWriteRoots").and_then(Value::as_array) else {
            continue;
        };
        for item in extra {
            if let Some(s) = item.as_str() {
                let trimmed = s.trim();
                if !trimmed.is_empty() {
                    out.push(absolute(trimmed, root));
                }
            }
        }
    }
    out
}

pub fn resolve_project_roots(cwd: &Path) -> Vec<PathBuf> {
    project_roots(cwd)
}

pub fn path_inside_any(target: &Path, roots: &[PathBuf]) -> bool {
    roots.iter().any(|r| inside(target, r))
}

pub fn containment_deny_reason(root: &Path, display_target: &str) -> String {
    let root_norm = strip_win_namespace(&dmb_core::paths::lexically_normalize(root));
    let scratch = root_norm.join(".scratch");
    let worktrees = root_norm.join(".worktrees");
    let cfg = root_norm.join(".deepmodebot.json");
    format!(
        "deepmodebot keeps all writes inside the project root {}. {display_target} is outside it. \
         Put scratch and temp files in {} and worktrees in {}. \
         If the user explicitly named this path, add it to extraWriteRoots in {}.",
        root_norm.display(),
        scratch.display(),
        worktrees.display(),
        cfg.display(),
    )
}

pub fn relative_to_root(root: &Path, target: &Path) -> Option<String> {
    let r = norm_compare_key(root);
    let t = norm_compare_key(target);
    if t == r {
        return Some(String::new());
    }
    let prefix = if r.ends_with('/') {
        r.clone()
    } else {
        format!("{r}/")
    };
    let rest_len = t.strip_prefix(&prefix)?.len();
    let raw = strip_win_namespace(&real_path(target))
        .to_string_lossy()
        .replace('\\', "/");
    let raw_trimmed = if raw.len() > 1 {
        raw.trim_end_matches('/')
    } else {
        raw.as_str()
    };
    if raw_trimmed.len() >= rest_len
        && raw_trimmed.is_char_boundary(raw_trimmed.len() - rest_len)
    {
        Some(raw_trimmed[raw_trimmed.len() - rest_len..].to_string())
    } else {
        Some(t[prefix.len()..].to_string())
    }
}

fn normalize_scratch_seg(raw: &str) -> String {
    let no_ads = raw.split(':').next().unwrap_or("");
    no_ads
        .trim_end_matches(|c| c == '.' || c == ' ')
        .to_ascii_lowercase()
}

fn has_scratch_subpath(target_path: &str, subdir: &str) -> bool {
    let norm = target_path.replace('\\', "/");
    let mut prev_was_scratch = false;
    for raw in norm.split('/') {
        let seg = normalize_scratch_seg(raw);
        if seg.is_empty() || seg == "." {
            continue;
        }
        if prev_was_scratch && seg == subdir {
            return true;
        }
        prev_was_scratch = seg == ".scratch";
    }
    false
}

pub fn is_spec_rubric_path(target_path: &str) -> bool {
    has_scratch_subpath(target_path, "spec-rubric")
}

pub fn is_code_quality_path(target_path: &str) -> bool {
    has_scratch_subpath(target_path, "code-quality")
}

pub fn is_worker_slices_path(target_path: &str) -> bool {
    has_scratch_subpath(target_path, "slices")
}

pub fn anti_tamper_write_deny_reason(
    target: &str,
    abs_target: &Path,
    resolved_target: &Path,
) -> Option<String> {
    if let Some(reason) = target::verification_write_deny_reason(resolved_target) {
        return Some(reason);
    }
    let abs_str = abs_target.to_string_lossy();
    let res_str = resolved_target.to_string_lossy();
    if is_spec_rubric_path(target) || is_spec_rubric_path(&abs_str) || is_spec_rubric_path(&res_str)
    {
        return Some(SPEC_ANTI_TAMPER_REASON.to_string());
    }
    if is_code_quality_path(target)
        || is_code_quality_path(&abs_str)
        || is_code_quality_path(&res_str)
    {
        return Some(CODE_QUALITY_ANTI_TAMPER_REASON.to_string());
    }
    None
}

pub use dmb_gate::code_quality::code_quality_enabled;

pub fn check_pre_ship_verdict(
    root: &Path,
    session_id: &str,
    spec_mode: SpecMode,
    spec_enforced: bool,
    edited_repo: bool,
) -> Option<String> {
    if spec_mode != SpecMode::Off && (spec_enforced || has_session_board(root, session_id)) {
        let ship = spec_hook_check(root, "pre-ship", session_id, "", edited_repo, spec_enforced, true);
        if ship.block {
            let reason = if ship.reason.is_empty() {
                "Spec-to-100 board incomplete".to_string()
            } else {
                ship.reason
            };
            return Some(reason);
        }
    }
    if code_quality_enabled(root) {
        let cq = dmb_gate::code_quality::hook_check(root, "pre-ship", None, false, true);
        if cq.block {
            return Some(cq.reason);
        }
    }
    None
}

pub fn check_pre_ship_verdict_for_cmd(
    root: &Path,
    session_id: &str,
    spec_mode: SpecMode,
    spec_enforced: bool,
    edited_repo: bool,
    raw_cmd: &str,
) -> Option<String> {
    let kind = classify_ship_command(raw_cmd);
    if kind == ShipCommandKind::None {
        return None;
    }
    dmb_state::spec_rubric::full_content_hash(|| ship_verdict(root, session_id, spec_mode, spec_enforced, edited_repo, raw_cmd, kind))
}

fn ship_verdict(
    root: &Path,
    session_id: &str,
    spec_mode: SpecMode,
    spec_enforced: bool,
    edited_repo: bool,
    raw_cmd: &str,
    kind: ShipCommandKind,
) -> Option<String> {
    let paused = dmb_state::spec_rubric::is_board_paused(root, session_id);
    if kind == ShipCommandKind::LocalCommit && paused {
        return None;
    }
    let board_gated = spec_mode != SpecMode::Off && (spec_enforced || has_session_board(root, session_id));
    if kind == ShipCommandKind::Publish && paused && board_gated {
        return Some(PAUSED_PUBLISH_REASON.to_string());
    }
    if let Some(reason) = check_pre_ship_verdict(root, session_id, spec_mode, spec_enforced, edited_repo) {
        return Some(reason);
    }
    if kind == ShipCommandKind::Publish {
        return check_publish(root, board_gated, raw_cmd);
    }
    None
}

const PAUSED_PUBLISH_REASON: &str = "deepmodebot spec-rubric gate blocked push/PR while board is paused: \
     local WIP/checkpoint commits are allowed while paused, but `git push` / `gh pr create` / `gh pr merge` \
     require resuming (`dmb spec resume`) and verifying all specs to 100/100 fresh first.";

/// Pushes and PRs must ship the tree the proofs ran on; merges also need the full-CI receipt.
fn check_publish(root: &Path, board_gated: bool, raw_cmd: &str) -> Option<String> {
    if board_gated {
        if let Some(reason) = dmb_core::git::shipped_tree_mismatch(root) {
            return Some(format!("deepmodebot spec-rubric gate blocked push/PR: {reason}"));
        }
    }
    let joined = raw_cmd.replace("\\\r\n", " ").replace("\\\n", " ");
    if rx().pr_merge.is_match(&strip_posix_unquoted_escapes_line(&joined)) {
        return dmb_gate::ci::require_full_for_merge(root).err();
    }
    None
}

pub struct StopRecovery<'a> {
    pub deadline: Instant,
    pub deferred: &'a mut Option<String>,
}

impl StopRecovery<'_> {
    fn unchanged(&mut self, root: &Path, check: &HookCheckResult) -> bool {
        let Some(prior) = self.deferred.take() else { return false };
        let same = prior == stop_recovery_key(root, check);
        *self.deferred = same.then_some(prior);
        same
    }

    fn defer(&mut self, root: &Path, check: &HookCheckResult) {
        if !dmb_state::spec_rubric::verification_in_progress(root) {
            *self.deferred = Some(stop_recovery_key(root, check));
        }
    }
}

fn stop_recovery_key(root: &Path, check: &HookCheckResult) -> String {
    let tree = dmb_state::spec_rubric::compute_tree_fingerprint(root);
    dmb_core::crypto::sha256_hex(format!("{tree}\n{}", check.reason).as_bytes())
}

pub fn check_stop_verdict(
    root: &Path,
    session_id: &str,
    spec_mode: SpecMode,
    spec_enforced: bool,
    edited_repo: bool,
    active: bool,
    recovery: Option<StopRecovery<'_>>,
) -> Option<String> {
    if dmb_state::spec_rubric::is_board_paused(root, session_id) {
        return None;
    }
    let recovery_deadline = recovery.as_ref().map(|recovery| recovery.deadline);
    if spec_mode != SpecMode::Off && (spec_enforced || has_session_board(root, session_id)) {
        let res = stop_spec_check(root, session_id, edited_repo, spec_enforced, recovery);
        if res.block {
            let reason = if res.reason.is_empty() {
                "Spec-to-100 board incomplete".to_string()
            } else {
                res.reason
            };
            return Some(reason);
        }
    }
    if code_quality_enabled(root) && (active || edited_repo || spec_enforced) {
        let cq = match recovery_deadline {
            Some(deadline) => dmb_gate::code_quality::check_omp_stop(root, deadline),
            None => dmb_gate::code_quality::hook_check(root, "stop", None, false, true),
        };
        if cq.block {
            return Some(cq.reason);
        }
    }
    None
}

fn stop_spec_check(root: &Path, sid: &str, edited: bool, enforced: bool, recovery: Option<StopRecovery<'_>>) -> HookCheckResult {
    let check = || spec_hook_check(root, "stop", sid, "", edited, enforced, true);
    let original = check();
    let Some(mut recovery) = recovery else { return original };
    if !original.block || original.slug.is_none() {
        *recovery.deferred = None;
        return original;
    }
    if recovery.unchanged(root, &original) {
        return deferred_stop_check(original);
    }
    match dmb_state::spec_rubric::refresh_stale_stop_proofs(root, sid, recovery.deadline) {
        Ok(Some(passed)) => {
            if passed && code_quality_enabled(root) {
                let quality = dmb_gate::code_quality::diff_repo(root, None, false, &[], false);
                let _ = dmb_gate::code_quality::record_receipt(root, &quality, "diff", false);
            }
            check()
        }
        Ok(None) => original,
        Err(_) => {
            recovery.defer(root, &original);
            deferred_stop_check(original)
        }
    }
}

fn deferred_stop_check(mut result: HookCheckResult) -> HookCheckResult {
    result.reason.push_str("\nAutomatic stale-proof refresh did not finish. Run the locked proofs with the normal recovery command before attempting to stop again.");
    result
}

pub fn code_quality_directive() -> &'static str {
    "deepmodebot Code Quality Backpressure (enforced on pre-ship & Stop â€” no blind hard caps):\n\
     1. After editing production functions, run `dmb gate quality diff --root .` (or `--functions <paths>`) to inspect cognitive/cyclomatic/nesting/NPath/erosion and record a fresh tree-bound receipt.\n\
     2. Newly added trivial pass-through forwarding wrappers are hard-blocked (never hill-climb numbers or fragment functions into wrappers).\n\
     3. Severe regressions or severe new outliers (cognitive >= 25 or nesting >= 5) block shipping & Stop until simplified OR justified via `dmb gate quality ack --root . --fn \"<file::name>\" --reason \"<concrete tradeoff>\"`."
}

pub fn is_non_scratch_repo_write(root: &Path, abs_target: &Path) -> bool {
    let Some(rel) = relative_to_root(root, abs_target) else {
        return false;
    };
    if rel.is_empty() {
        return false;
    }
    let low = rel.to_ascii_lowercase();
    low != ".scratch" && !low.starts_with(".scratch/")
}

pub fn has_session_board(root: &Path, session_id: &str) -> bool {
    if session_id.is_empty() {
        return false;
    }
    root.join(".scratch")
        .join("spec-rubric")
        .join("sessions")
        .join(format!("{session_id}.json"))
        .is_file()
}

pub fn unfinished_board_resume_message(root: &Path, session_id: &str) -> Option<String> {
    if has_session_board(root, session_id) {
        return None;
    }
    let (slug, _board, banner) = dmb_state::spec_rubric::find_unfinished_board(root)?;
    let sess_part = if session_id.is_empty() {
        String::new()
    } else {
        format!(" --session {session_id}")
    };
    Some(format!(
        "{banner}\nTo resume this board in this session: dmb resume --root . --slug {slug}{sess_part}"
    ))
}

pub const THRASH_EDIT_STREAK_LIMIT: usize = 5;
pub const THRASH_SHELL_STREAK_LIMIT: usize = 3;

#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ThrashState {
    #[serde(default)]
    pub last_edit_target: String,
    #[serde(default)]
    pub same_file_edit_streak: usize,
    #[serde(default)]
    pub last_shell_cmd: String,
    #[serde(default)]
    pub same_shell_streak: usize,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ThrashSignal<'a> {
    Edit(&'a str),
    Shell(&'a str),
}

pub fn is_verification_shell_cmd(cmd: &str) -> bool {
    rx().verify_cmd.is_match(cmd)
}

pub fn record_thrash_signal(state: &mut ThrashState, signal: ThrashSignal<'_>) -> Option<String> {
    match signal {
        ThrashSignal::Edit(raw_target) => {
            state.last_shell_cmd.clear();
            state.same_shell_streak = 0;
            let norm = raw_target.trim().replace('\\', "/");
            let key = if CASELESS {
                norm.to_ascii_lowercase()
            } else {
                norm.clone()
            };
            if key.is_empty() {
                return None;
            }
            if state.last_edit_target == key {
                state.same_file_edit_streak += 1;
            } else {
                state.last_edit_target = key;
                state.same_file_edit_streak = 1;
            }
            if state.same_file_edit_streak >= THRASH_EDIT_STREAK_LIMIT {
                return Some(format!(
                    "deepmodebot Deepwork anti-thrash directive: `{norm}` was edited {} consecutive times without running a verification/test command. \
                     Pause blind edits, inspect the real failing output, and record your new hypothesis via: \
                     dmb note --pivot \"<what failed and new hypothesis>\"",
                    state.same_file_edit_streak
                ));
            }
            None
        }
        ThrashSignal::Shell(raw_cmd) => {
            let norm: String = raw_cmd.split_whitespace().collect::<Vec<_>>().join(" ");
            if norm.is_empty() {
                return None;
            }
            if is_verification_shell_cmd(&norm) {
                state.last_edit_target.clear();
                state.same_file_edit_streak = 0;
            }
            if state.last_shell_cmd == norm {
                state.same_shell_streak += 1;
            } else {
                state.last_shell_cmd = norm.clone();
                state.same_shell_streak = 1;
            }
            if state.same_shell_streak >= THRASH_SHELL_STREAK_LIMIT {
                let preview: String = norm.chars().take(120).collect();
                return Some(format!(
                    "deepmodebot Deepwork anti-thrash directive: identical shell command `{preview}` ran {} consecutive times without a code edit. \
                     Stop re-running the same failing command â€” diagnose the root cause and record your pivot via: \
                     dmb note --pivot \"<what failed and new hypothesis>\"",
                    state.same_shell_streak
                ));
            }
            None
        }
    }
}

pub fn spec_rubric_mode(root: &Path) -> SpecMode {
    if let Ok(v) = env::var("DEEPMODEBOT_SPEC_RUBRIC") {
        let low = v.trim().to_ascii_lowercase();
        if matches!(low.as_str(), "0" | "false" | "off") {
            return SpecMode::Off;
        }
        if matches!(low.as_str(), "1" | "true" | "always" | "on") {
            return SpecMode::Always;
        }
    }
    if let Ok(raw) = fs::read_to_string(root.join(".deepmodebot.json")) {
        if let Ok(val) = serde_json::from_str::<Value>(&raw) {
            if let Some(obj) = val.as_object() {
                if obj.get("specRubric").and_then(Value::as_bool) == Some(false) {
                    return SpecMode::Off;
                }
                if obj.get("specRubric").and_then(Value::as_bool) == Some(true)
                    || obj.get("alwaysEnforceSpecRubric").and_then(Value::as_bool) == Some(true)
                {
                    return SpecMode::Always;
                }
            }
        }
    }
    if let Ok(policy) = fs::read_to_string(root.join(".deepmodebot").join("policy.xml")) {
        if rx().spec_policy_required.is_match(&policy) {
            return SpecMode::Always;
        }
    }
    SpecMode::Session
}

// Prompt classification only affects context and delegation. First-write and
// pre-ship checks are armed even if a question later turns into an edit.
pub(crate) fn inspection_prompt(prompt: &str) -> bool {
    let prompt = prompt.to_ascii_lowercase();
    let mut words = prompt.split(|c: char| !c.is_ascii_alphanumeric()).filter(|s| !s.is_empty());
    matches!(words.next(), Some("what" | "why" | "how" | "where" | "when" | "which" |
        "who" | "explain" | "describe" | "summarize" | "list" | "inspect" | "explore"))
        && !words.any(|word| matches!(word,
            "fix" | "edit" | "create" | "update" | "change" | "implement" | "rewrite" |
            "remove" | "add" | "build" | "install" | "run" | "ship" | "commit" | "merge" |
            "push" | "deploy" | "spawn" | "subagents" | "delegate" | "parallel"))
}

pub(crate) fn quiet_context(read_only: bool, mode: SpecMode, prompt: &str) -> bool {
    read_only || (mode != SpecMode::Always && inspection_prompt(prompt))
}

pub fn spec_rubric_directive(session_id: &str, harness: HarnessKind) -> String {
    let sess_flag = if session_id.is_empty() {
        String::new()
    } else {
        format!(" --session {session_id}")
    };
    let slug_hint = if session_id.is_empty() {
        "task".to_string()
    } else {
        format!("s-{}", session_id.chars().take(12).collect::<String>())
    };
    let host = match harness {
        HarnessKind::Agy => "Antigravity",
        HarnessKind::Claude => "Claude",
        HarnessKind::Codex => "Codex",
        HarnessKind::Omp => "omp",
    };
    format!(
        "deepmodebot Spec-to-100 Rubric Gate ({host}). Before edits: dmb spec init --root . --slug {slug_hint}{sess_flag} --title \"<goal>\" --spec \"S1|<spec>|cmd:<proof>\". \
         WIP up to 80 requires --gap and --next. Prove each spec with dmb prove or dmb spec verify. \
         Reverify stale proofs after edits. Shipping requires 100. WIP commits and dmb checkpoint --pause remain available."
    )
}

pub fn prune_old_files(folder: &Path, max_age_secs: u64) {
    let Ok(entries) = fs::read_dir(folder) else {
        return;
    };
    let now = SystemTime::now();
    let max_age = Duration::from_secs(max_age_secs);
    for entry in entries.flatten() {
        let p = entry.path();
        let Ok(meta) = fs::metadata(&p) else {
            continue;
        };
        if !meta.is_file() {
            continue;
        }
        if let Ok(mtime) = meta.modified() {
            if now.duration_since(mtime).unwrap_or_default() > max_age {
                let _ = fs::remove_file(&p);
            }
        }
    }
}

// ============================================================================
// Direct In-Process Wrappers for dmb_state & dmb_gate (ZERO Python/Node/Go)
// ============================================================================

pub fn rule_deny_reason(cwd: &Path, paths: &[String], command: &str) -> Option<String> {
    if !command.trim().is_empty() {
        if let Some(reason) = target::session_shell_deny_reason(cwd, &[], Some(command)) {
            return Some(format!("{reason} External shell/eval effects are unspecified, so use read tools while verification runs."));
        }
    }
    for path in paths {
        if let Some(reason) = target::verification_write_deny_reason(&cwd.join(path)) {
            return Some(reason);
        }
    }
    match dmb_state::rules::guard_check(cwd, paths, command) {
        Ok(Some(reason)) => {
            dmb_state::rules::notify_blocked(&reason, &cwd.to_string_lossy());
            Some(reason)
        }
        Ok(None) => None,
        Err(_) => None,
    }
}

pub fn eval_rule_deny_reason(cwd: &Path, code: &str) -> Option<String> {
    if code.trim().is_empty() {
        return None;
    }
    if let Some(reason) = rule_deny_reason(cwd, &[], code) {
        return Some(reason);
    }
    let mut delim = "DMB_EVAL_EOF".to_string();
    let mut idx = 0usize;
    while code.contains(&delim) {
        idx += 1;
        delim = format!("DMB_EVAL_EOF_{idx}");
    }
    let wrapped = format!("python <<'{delim}'\n{code}\n{delim}");
    if let Some(reason) = rule_deny_reason(cwd, &[], &wrapped) {
        return Some(reason);
    }
    for inner in extract_eval_shell_snippets(code) {
        if let Some(reason) = rule_deny_reason(cwd, &[], &inner) {
            return Some(reason);
        }
    }
    None
}

fn try_read_sh_call(code: &str, i: usize) -> Option<(String, usize)> {
    if !code.is_char_boundary(i) {
        return None;
    }
    let bytes = code.as_bytes();
    if i > 0
        && (bytes[i - 1].is_ascii_alphanumeric() || bytes[i - 1] == b'_' || bytes[i - 1] == b'.')
    {
        return None;
    }
    let rest = &code[i..];
    if rest.starts_with("sh`") {
        return read_quoted_literal(code, i + 2, b'`');
    }
    if !rest.starts_with("sh(") {
        return None;
    }
    let mut j = i + 3;
    while j < bytes.len() && bytes[j].is_ascii_whitespace() {
        j += 1;
    }
    let q = *bytes.get(j)?;
    if matches!(q, b'"' | b'\'' | b'`') {
        read_quoted_literal(code, j, q)
    } else {
        None
    }
}

fn extract_eval_shell_snippets(code: &str) -> Vec<String> {
    let mut out = Vec::new();
    let mut i = 0;
    while i < code.len() {
        if let Some((text, next_i)) = try_read_sh_call(code, i) {
            out.push(text);
            i = next_i;
        } else {
            i = next_char_boundary(code, i);
        }
    }
    out
}

fn read_quoted_literal(s: &str, start: usize, quote: u8) -> Option<(String, usize)> {
    let bytes = s.as_bytes();
    let mut i = start + 1;
    let mut escaped = false;
    while i < bytes.len() {
        let b = bytes[i];
        if escaped {
            escaped = false;
        } else if b == b'\\' && quote != b'\'' {
            escaped = true;
        } else if b == quote {
            return Some((s[start + 1..i].to_string(), i + 1));
        }
        i += 1;
    }
    None
}

pub fn rules_watch_notice(cwd: &Path, format: &str) -> Option<String> {
    dmb_state::rules::watch_notice(cwd, format)
}

pub fn spec_hook_check(
    root: &Path,
    event: &str,
    session: &str,
    target: &str,
    dirty: bool,
    require_board: bool,
    strict_session: bool,
) -> HookCheckResult {
    let req = HookCheckRequest {
        root: root.to_path_buf(),
        event: event.to_string(),
        slug: String::new(),
        session: session.to_string(),
        target: target.to_string(),
        command: String::new(),
        dirty,
        require_board,
        strict_session,
    };
    dmb_state::spec_rubric::hook_check(&req)
}

pub fn build_workspace_overview(cwd: &Path, only_if_db_exists: bool) -> Option<String> {
    dmb_state::workspace_map::build_overview(cwd, true, true, only_if_db_exists)
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
}

pub fn slice_deny_reason(root: &Path, target: &str) -> Option<String> {
    let worker = env::var("DEEPMODEBOT_WORKER_ID").ok()?;
    if worker.is_empty() {
        return None;
    }
    if !rx().worker_id.is_match(&worker) {
        return Some("deepmodebot: invalid worker ID".to_string());
    }
    if !target.is_empty()
        && (is_worker_slices_path(target)
            || is_worker_slices_path(&real_path(Path::new(target)).to_string_lossy()))
    {
        return Some(WORKER_SLICE_ANTI_TAMPER_REASON.to_string());
    }
    let resolved_root = real_path(root);
    let manifest = resolved_root
        .join(".scratch")
        .join("slices")
        .join(format!("{worker}.json"));
    if !manifest.exists() {
        return None;
    }
    match dmb_gate::worker_gate::check_write_issue(&resolved_root, &worker, target) {
        Ok(None) => None,
        Ok(Some(issue)) => Some(format!("deepmodebot: {issue}")),
        Err(err) => Some(format!(
            "deepmodebot cannot check the owned slice for {worker}: {err}"
        )),
    }
}

pub fn worker_slice_shell_deny_reason(cmd: &str) -> Option<String> {
    let worker = env::var("DEEPMODEBOT_WORKER_ID").ok()?;
    if worker.is_empty() {
        return None;
    }
    let low = cmd.replace('\\', "/").to_ascii_lowercase();
    if low.contains(".scratch/slices") {
        return Some(WORKER_SLICE_ANTI_TAMPER_REASON.to_string());
    }
    None
}

// ============================================================================
// Frontend Design-Contract Guard & Rust-Only No-Python Guard
// ============================================================================

pub fn design_contract_deny_reason(
    root: &Path,
    abs_target: &Path,
    display_target: &str,
    written_lines: usize,
) -> Option<String> {
    let base = abs_target.file_name()?.to_string_lossy();
    if !rx().ui_entry_page.is_match(&base) {
        return None;
    }
    let exists = abs_target.exists();
    if exists && written_lines < 30 {
        return None;
    }
    let rel = relative_to_root(root, abs_target)?;
    if rel.is_empty() || rx().ui_exempt_dir.is_match(&rel) {
        return None;
    }
    for cand in [
        "TASTE.md",
        ".deepmodebot/taste.md",
        "docs/TASTE.md",
        "DESIGN.md",
        ".deepmodebot/design.md",
        "docs/DESIGN.md",
    ] {
        if root.join(cand).is_file() {
            return None;
        }
    }
    let action = if exists { "rewriting" } else { "creating" };
    Some(format!(
        "deepmodebot frontend-ui taste/art-direction guard: finalize Web (1440x900) + Mobile (390x844) UI/UX \
         preferences and write TASTE.md (+ UX_RULES.md via `dmb gate taste-init`) or DESIGN.md before {action} \
         frontend entry page {display_target}. Commit mode (Operate vs Persuade/Awwwards), 1-sentence POV, \
         locked Web+Mobile tokens/nav, loaded font pairing, layout bands, single motion verb, and banned-slop list first."
    ))
}

const MOTION_CODE_EXTS: &[&str] = &["ts", "tsx", "js", "jsx", "mjs", "cjs"];

fn has_motion_imports(written_text: &str) -> bool {
    written_text.contains("from 'remotion'")
        || written_text.contains("from \"remotion\"")
        || written_text.contains("@remotion/")
        || written_text.contains("useCurrentFrame(")
        || written_text.contains("@react-three/rapier")
        || written_text.contains("@react-three/postprocessing")
        || written_text.contains("p5.brush")
        || written_text.contains("pixelfx")
        || written_text.contains("hyperframes")
        || written_text.contains("boilSeed(")
}

fn dir_has_motion_project_marker(dir: &Path) -> bool {
    for cfg in [
        "remotion.config.ts",
        "remotion.config.js",
        "remotion.config.mjs",
        "hyperframes.config.ts",
        "hyperframes.config.js",
    ] {
        if dir.join(cfg).is_file() {
            return true;
        }
    }
    let Ok(pkg) = fs::read_to_string(dir.join("package.json")) else {
        return false;
    };
    pkg.contains("\"remotion\"")
        || pkg.contains("\"@remotion/")
        || pkg.contains("\"hyperframes\"")
        || pkg.contains("\"p5.brush\"")
        || pkg.contains("\"pixelfx\"")
}

fn repo_has_motion_project_marker(root: &Path, abs_target: &Path) -> bool {
    let root_norm = real_path(root);
    let root_key = norm_compare_key(&root_norm);
    let mut cur = abs_target.parent().map(real_path);
    let mut checked_root = false;
    while let Some(dir) = cur {
        if !inside(&dir, &root_norm) {
            break;
        }
        if dir_has_motion_project_marker(&dir) {
            return true;
        }
        if norm_compare_key(&dir) == root_key {
            checked_root = true;
            break;
        }
        cur = dir.parent().map(Path::to_path_buf);
    }
    if !checked_root {
        return dir_has_motion_project_marker(&root_norm);
    }
    false
}

fn is_motion_composition_target(
    root: &Path,
    abs_target: &Path,
    rel: &str,
    written_text: &str,
) -> bool {
    let ext = Path::new(rel)
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();
    if !MOTION_CODE_EXTS.contains(&ext.as_str()) {
        return false;
    }
    if has_motion_imports(written_text) {
        return true;
    }
    let low = rel.replace('\\', "/").to_ascii_lowercase();
    let in_motion_dir = low.starts_with("remotion/")
        || low.contains("/remotion/")
        || low.starts_with("compositions/")
        || low.contains("/compositions/")
        || low.starts_with("src/scenes/")
        || low.contains("/src/scenes/")
        || low == "root.tsx"
        || low.ends_with("/root.tsx");
    in_motion_dir && repo_has_motion_project_marker(root, abs_target)
}

pub fn motion_contract_deny_reason(
    root: &Path,
    abs_target: &Path,
    display_target: &str,
    written_lines: usize,
    written_text: &str,
) -> Option<String> {
    let rel = relative_to_root(root, abs_target)?;
    if rel.is_empty() || rx().ui_exempt_dir.is_match(&rel) {
        return None;
    }
    let exists = abs_target.exists();
    if exists && written_lines < 20 && !has_motion_imports(written_text) {
        return None;
    }
    if !is_motion_composition_target(root, abs_target, &rel, written_text) {
        return None;
    }
    for cand in [
        "STORYBOARD.md",
        "docs/STORYBOARD.md",
        ".deepmodebot/storyboard.md",
        "MOTION_SPEC.md",
        "docs/MOTION_SPEC.md",
        ".deepmodebot/motion-spec.md",
    ] {
        if root.join(cand).is_file() {
            return None;
        }
    }
    let action = if exists { "rewriting" } else { "creating" };
    Some(format!(
        "deepmodebot motion-graphics storyboard guard: load `skill://motion-graphics` and lock STORYBOARD.md \
         (via `dmb gate motion init`) or MOTION_SPEC.md before {action} motion-graphics composition {display_target}. \
         Commit logline, engine choice, color arc, explicit Banned list, BPM/beat map, and per-shot viewer reads \
         first, then pass `dmb gate motion --fail-on-p1` and 3-zoom visual QA before shipping."
    ))
}

pub fn ui_or_motion_contract_deny_reason(
    root: &Path,
    abs_target: &Path,
    display_target: &str,
    written_lines: usize,
    written_text: &str,
) -> Option<String> {
    design_contract_deny_reason(root, abs_target, display_target, written_lines).or_else(|| {
        motion_contract_deny_reason(root, abs_target, display_target, written_lines, written_text)
    })
}

pub fn policy_requires_no_python(root: &Path) -> bool {
    let policy_path = root.join(".deepmodebot").join("policy.xml");
    let Ok(xml) = fs::read_to_string(&policy_path) else {
        return false;
    };
    rx().no_python_policy.is_match(&xml)
}

pub fn is_rust_only_python_exempt(rel: &str) -> bool {
    let low = rel.replace('\\', "/").to_ascii_lowercase();
    let trimmed = low.trim_start_matches("./");
    trimmed.starts_with("evals/")
        || trimmed.starts_with("docs/evidence/")
        || trimmed.starts_with("fixtures/")
        || trimmed.starts_with("test_fixtures/")
        || trimmed.starts_with("tests/fixtures/")
        || trimmed.starts_with(".scratch/")
}

fn is_python_source_file(rel: &str) -> bool {
    let low = rel.to_ascii_lowercase();
    low.ends_with(".py") || low.ends_with(".pyw") || low.ends_with(".pyi")
}

pub fn rust_only_no_python_deny_reason(
    root: &Path,
    abs_target: &Path,
    display_target: &str,
) -> Option<String> {
    if !policy_requires_no_python(root) {
        return None;
    }
    let rel = relative_to_root(root, abs_target)?;
    if !is_python_source_file(&rel) {
        return None;
    }
    if is_rust_only_python_exempt(&rel) {
        return None;
    }
    Some(format!(
        "deepmodebot rust-only-no-python guard: creating or editing Python runtime file `{rel}` ({display_target}) \
         is blocked because `.deepmodebot/policy.xml` declares `no-python=\"true\"` (Rust-only runtime policy). \
         Implement runtime logic in Rust (`native/`) instead; only `evals/`, `docs/evidence/`, and `fixtures/` are exempt."
    ))
}

// ============================================================================
// Shell Reward-Hack & Ship Command Guard
// ============================================================================

fn prefix_metric_floor(tok: &str) -> Option<f64> {
    let mut matched: Option<f64> = None;
    for (k, v) in METRIC_FLOORS {
        if *k == "cov-fail-under" || !k.starts_with(tok) {
            continue;
        }
        match matched {
            None => matched = Some(*v),
            Some(prev) if (prev - *v).abs() <= f64::EPSILON => {}
            Some(_) => return None,
        }
    }
    matched
}

pub fn min_flag_floor(raw_tok: Option<&str>) -> Option<f64> {
    let tok = raw_tok
        .unwrap_or("")
        .to_ascii_lowercase()
        .replace('_', "-");
    if tok.is_empty() {
        return Some(0.50);
    }
    if matches!(tok.as_str(), "p" | "k" | "port" | "ports") {
        return None;
    }
    if let Some((_, v)) = METRIC_FLOORS.iter().find(|(k, _)| *k == tok) {
        return Some(*v);
    }
    prefix_metric_floor(&tok)
}

pub fn parse_guard_float(raw: &str) -> f64 {
    let c = raw.trim().replace('_', "");
    let low = c.to_ascii_lowercase();
    if low == "inf" || low == "+inf" || low == "infinity" || low == "+infinity" {
        return f64::INFINITY;
    }
    if low == "-inf" || low == "-infinity" {
        return f64::NEG_INFINITY;
    }
    if low == "nan" || low == "+nan" || low == "-nan" {
        return f64::NAN;
    }
    c.parse::<f64>().unwrap_or(f64::NAN)
}

fn is_cmd_delim_after(s: &str, byte_end: usize) -> bool {
    match s[byte_end..].chars().next() {
        None => true,
        Some(ch) => ch.is_whitespace() || matches!(ch, ';' | '&' | '|' | ')'),
    }
}

fn next_char_boundary(s: &str, idx: usize) -> usize {
    let mut i = idx + 1;
    while i < s.len() && !s.is_char_boundary(i) {
        i += 1;
    }
    i
}

pub fn find_sub_floor_min_flag(line: &str) -> Option<String> {
    let re = &rx().min_flag_val;
    let mut offset = 0;
    while offset < line.len() {
        let Some(caps) = re.captures_at(line, offset) else {
            break;
        };
        let full = caps.get(0).expect("regex capture group");
        let flag_span = caps.get(1).expect("regex capture group");
        if is_cmd_delim_after(line, flag_span.end()) {
            let tok = caps.get(3).or_else(|| caps.get(2)).map(|m| m.as_str());
            let floor = min_flag_floor(tok);
            let val = parse_guard_float(caps.get(4).map(|m| m.as_str()).unwrap_or(""));
            if let Some(req) = floor {
                if !val.is_finite() || val < req {
                    return Some(flag_span.as_str().trim().to_string());
                }
            }
            offset = flag_span.end();
        } else {
            offset = next_char_boundary(line, full.start());
        }
    }
    None
}

fn find_bounded_match(re: &Regex, line: &str) -> Option<String> {
    let mut offset = 0;
    while offset < line.len() {
        let Some(caps) = re.captures_at(line, offset) else {
            break;
        };
        let full = caps.get(0).expect("regex capture group");
        let inner = caps.get(1).unwrap_or(full);
        if is_cmd_delim_after(line, inner.end()) {
            return Some(inner.as_str().trim().to_string());
        }
        offset = next_char_boundary(line, full.start());
    }
    None
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ShipCommandKind {
    None,
    LocalCommit,
    Publish,
}

#[derive(Default)]
struct ShellSpanScanner {
    segs: Vec<Vec<(usize, usize)>>,
    cur_seg: Vec<(usize, usize)>,
    word_start: Option<usize>,
    quote: Option<u8>,
    escaped: bool,
}

impl ShellSpanScanner {
    fn finish_word(&mut self, pos: usize) {
        if let Some(ws) = self.word_start.take() {
            self.cur_seg.push((ws, pos));
        }
    }

    fn finish_seg(&mut self, pos: usize) {
        self.finish_word(pos);
        if !self.cur_seg.is_empty() {
            self.segs.push(std::mem::take(&mut self.cur_seg));
        }
    }

    fn step_unquoted(&mut self, b: u8, i: usize) {
        if self.escaped {
            self.escaped = false;
            self.word_start.get_or_insert(i);
            return;
        }
        match b {
            b'\\' => {
                self.escaped = true;
                self.word_start.get_or_insert(i);
            }
            b'\'' | b'"' => {
                self.quote = Some(b);
                self.word_start.get_or_insert(i);
            }
            b';' | b'&' | b'|' | b'\n' | b'\r' | b'(' | b')' | b'`' => self.finish_seg(i),
            c if c.is_ascii_whitespace() => self.finish_word(i),
            _ => {
                self.word_start.get_or_insert(i);
            }
        }
    }

    fn step_double_quoted(&mut self, b: u8) {
        if self.escaped {
            self.escaped = false;
        } else if b == b'\\' {
            self.escaped = true;
        } else if b == b'"' {
            self.quote = None;
        }
    }

    fn feed(&mut self, b: u8, i: usize) {
        match self.quote {
            None => self.step_unquoted(b, i),
            Some(b'\'') if b == b'\'' => self.quote = None,
            Some(b'"') => self.step_double_quoted(b),
            Some(_) => {}
        }
    }
}

fn tokenize_shell_spans(s: &str) -> Vec<Vec<(usize, usize)>> {
    let mut sc = ShellSpanScanner::default();
    for (i, &b) in s.as_bytes().iter().enumerate() {
        sc.feed(b, i);
    }
    sc.finish_seg(s.len());
    sc.segs
}

fn is_short_m_flag(tok: &str) -> bool {
    tok.len() >= 2
        && tok.starts_with('-')
        && !tok.starts_with("--")
        && tok[1..].bytes().all(|b| b.is_ascii_alphabetic())
        && tok.ends_with('m')
}

fn is_safe_commit_message_literal(lit: &str) -> bool {
    let bytes = lit.as_bytes();
    if bytes.len() < 2 {
        return false;
    }
    if bytes[0] == b'\'' && bytes[bytes.len() - 1] == b'\'' {
        return !lit[1..lit.len() - 1].contains(['\'', '\r', '\n']);
    }
    if bytes[0] == b'"' && bytes[bytes.len() - 1] == b'"' {
        let inner = &lit[1..lit.len() - 1];
        return !inner.contains(['"', '$', '`', '\\', '\r', '\n']);
    }
    false
}

fn git_segment_subcommand<'a>(s: &'a str, seg: &[(usize, usize)]) -> Option<(&'a str, usize)> {
    let words: Vec<String> = seg.iter().map(|&(a, b)| s[a..b].to_string()).collect();
    let lead = lead_index(&words);
    if lead >= seg.len() {
        return None;
    }
    let lead_raw = &s[seg[lead].0..seg[lead].1];
    let lead_unq = lead_raw.trim_matches(|c| c == '"' || c == '\'');
    if word_base(lead_unq) != "git" {
        return None;
    }
    let mut k = lead + 1;
    while k < seg.len() {
        let tok = &s[seg[k].0..seg[k].1];
        if !tok.starts_with('-') {
            return Some((tok, k));
        }
        let takes_arg = GIT_GLOBAL_ARG_FLAGS.contains(&tok);
        k += if takes_arg { 2 } else { 1 };
    }
    None
}

fn git_message_value_spans(s: &str, seg: &[(usize, usize)], sub_idx: usize) -> Vec<(usize, usize)> {
    let mut out = Vec::new();
    let mut i = sub_idx + 1;
    while i < seg.len() {
        let (a, b) = seg[i];
        let tok = &s[a..b];
        if tok == "--" {
            break;
        }
        if tok == "--message" || is_short_m_flag(tok) {
            if let Some(&next_span) = seg.get(i + 1) {
                out.push(next_span);
                i += 2;
                continue;
            }
        } else if let Some(rest) = tok.strip_prefix("--message=") {
            let val_start = b - rest.len();
            out.push((val_start, b));
        } else if let Some(rest) = tok.strip_prefix("-m=") {
            let val_start = b - rest.len();
            out.push((val_start, b));
        } else if let Some(rest) = tok.strip_prefix("-m") {
            if rest.starts_with('\'') || rest.starts_with('"') {
                let val_start = b - rest.len();
                out.push((val_start, b));
            }
        }
        i += 1;
    }
    out
}

fn collect_safe_commit_msg_spans(raw_cmd: &str) -> Vec<(usize, usize)> {
    let mut spans = Vec::new();
    for seg in tokenize_shell_spans(raw_cmd) {
        let Some((sub, sub_idx)) = git_segment_subcommand(raw_cmd, &seg) else {
            continue;
        };
        if !sub.eq_ignore_ascii_case("commit") && !sub.eq_ignore_ascii_case("tag") {
            continue;
        }
        for (a, b) in git_message_value_spans(raw_cmd, &seg, sub_idx) {
            if is_safe_commit_message_literal(&raw_cmd[a..b]) {
                spans.push((a, b));
            }
        }
    }
    spans.sort_by_key(|&(a, _)| a);
    spans
}

/// Commands whose quoted arguments can only ever be text: a `git push` spelled inside an echo or
/// grep pattern is data. Interpreters (perl, python, awk, sed's `e` command, rg's `--pre`) are left out on
/// purpose: their code can run anything, and no substring check can prove it does not.
const TEXT_ARG_COMMANDS: &[&str] = &["echo", "printf", "grep", "egrep", "fgrep", "jq"];
/// Commands that only list or measure files, so naming a guarded path reads nothing and writes nothing.
const LISTING_COMMANDS: &[&str] = &["ls", "dir", "stat", "du", "wc", "file"];

fn blank_bytes(out: &mut [u8], a: usize, b: usize) {
    for byte in &mut out[a..b] {
        if *byte != b'\n' && *byte != b'\r' {
            *byte = b' ';
        }
    }
}

fn segment_command(s: &str, seg: &[(usize, usize)]) -> Option<(String, usize)> {
    let words: Vec<String> = seg.iter().map(|&(a, b)| s[a..b].to_string()).collect();
    let lead = lead_index(&words);
    let &(a, b) = seg.get(lead)?;
    Some((word_base(s[a..b].trim_matches(['"', '\''])), lead))
}

/// Blank the contents of quoted text arguments (see `TEXT_ARG_COMMANDS`), keeping byte offsets
/// and line breaks so callers can still pair the result with the raw command line by line.
pub(crate) fn blank_quoted_text_args(s: &str) -> String {
    let segs = tokenize_shell_spans(s);
    // Text piped into a shell (`echo '<cmd>' | sh`) runs, so nothing is blanked once a shell reads stdin.
    let feeds_shell = s.contains('|')
        && segs.iter().filter_map(|seg| segment_command(s, seg)).any(|(cmd, _)| {
            matches!(
                cmd.as_str(),
                "bash" | "sh" | "zsh" | "dash" | "ksh" | "fish" | "pwsh" | "powershell" | "cmd" | "xargs"
                    | "eval" | "source" | "." | "parallel"
            )
        });
    if feeds_shell {
        return s.to_string();
    }
    let mut out = s.as_bytes().to_vec();
    for seg in segs {
        let Some((cmd, lead)) = segment_command(s, &seg) else { continue };
        let (Some(&(start, _)), Some(&(_, end))) = (seg.first(), seg.last()) else { continue };
        // Text written to a file can be run later (`printf '...' > x.sh; sh x.sh`).
        if !TEXT_ARG_COMMANDS.contains(&cmd.as_str()) || s[start..end].contains(['>', '<']) {
            continue;
        }
        for &(a, b) in &seg[lead + 1..] {
            let tok = &s[a..b];
            let quoted = tok.len() >= 2
                && ((tok.starts_with('\'') && tok.ends_with('\''))
                    || (tok.starts_with('"') && tok.ends_with('"')));
            if quoted && !has_substitution(tok) {
                blank_bytes(&mut out, a + 1, b - 1);
            }
        }
    }
    String::from_utf8(out).unwrap_or_else(|_| s.to_string())
}

/// Blank every argument of a listing command (`ls`, `stat`, ...) unless the segment redirects output.
fn blank_listing_args(s: &str) -> String {
    let mut out = s.as_bytes().to_vec();
    for seg in tokenize_shell_spans(s) {
        let Some((cmd, lead)) = segment_command(s, &seg) else { continue };
        let (Some(&(start, _)), Some(&(_, end))) = (seg.first(), seg.last()) else { continue };
        if !LISTING_COMMANDS.contains(&cmd.as_str()) || s[start..end].contains(['>', '<']) {
            continue;
        }
        for &(a, b) in &seg[lead + 1..] {
            if !has_substitution(&s[a..b]) {
                blank_bytes(&mut out, a, b);
            }
        }
    }
    String::from_utf8(out).unwrap_or_else(|_| s.to_string())
}

/// `$(...)`, `${...}`, `$VAR` and backticks expand before the command runs everywhere except
/// inside single quotes, so a word holding one outside them is never inert. Quote state is
/// tracked across the word: `'a'$(cmd)'b'` still expands.
fn has_substitution(tok: &str) -> bool {
    let (mut single, mut double, mut escaped) = (false, false, false);
    for ch in tok.chars() {
        if escaped {
            escaped = false;
            continue;
        }
        match ch {
            '\\' if !single => escaped = true,
            '\'' if !double => single = !single,
            '"' if !single => double = !double,
            '$' | '`' if !single => return true,
            _ => {}
        }
    }
    false
}

pub fn scrub_commit_messages(raw_cmd: &str) -> String {
    let spans = collect_safe_commit_msg_spans(raw_cmd);
    let mut out = String::with_capacity(raw_cmd.len());
    let mut cursor = 0usize;
    for (a, b) in spans {
        let start = a.max(cursor);
        out.push_str(&raw_cmd[cursor..start]);
        out.push_str("\"\"");
        cursor = b.max(start);
    }
    out.push_str(&raw_cmd[cursor..]);
    out
}

fn is_wip_commit_message_text(msg: &str) -> bool {
    let low = msg.trim().to_ascii_lowercase();
    low == "wip"
        || low.starts_with("wip:")
        || low.starts_with("wip ")
        || low.starts_with("wip(")
        || low == "checkpoint"
        || low.starts_with("checkpoint:")
        || low.starts_with("checkpoint ")
        || low.starts_with("checkpoint(")
        || low.starts_with("test(repro):")
        || low.starts_with("test(repro) ")
}

fn is_wip_commit_segment(s: &str, seg: &[(usize, usize)], sub_idx: usize) -> bool {
    let spans = git_message_value_spans(s, seg, sub_idx);
    let Some(&(first_a, first_b)) = spans.first() else {
        return false;
    };
    for &(a, b) in &spans {
        let lit = &s[a..b];
        let safe_unquoted = !lit.contains(['"', '\'', '$', '`', '\\', '\r', '\n']);
        if !(is_safe_commit_message_literal(lit) || safe_unquoted) {
            return false;
        }
    }
    let first = &s[first_a..first_b];
    let inner = if first.len() >= 2
        && ((first.starts_with('"') && first.ends_with('"'))
            || (first.starts_with('\'') && first.ends_with('\'')))
    {
        &first[1..first.len() - 1]
    } else {
        first
    };
    is_wip_commit_message_text(inner)
}

pub(crate) fn is_windows_path_value(raw: &str) -> bool {
    let trimmed = raw.trim_matches(|c| c == '"' || c == '\'');
    let bytes = trimmed.as_bytes();
    (bytes.len() >= 3
        && bytes[0].is_ascii_alphabetic()
        && bytes[1] == b':'
        && bytes[2] == b'\\')
        || trimmed.starts_with("\\\\")
        || trimmed.starts_with(".\\")
        || trimmed.starts_with("..\\")
}

pub(crate) fn is_windows_path_token(raw: &str) -> bool {
    if is_windows_path_value(raw) {
        return true;
    }
    raw.split_once('=')
        .is_some_and(|(_, rhs)| is_windows_path_value(rhs))
}

fn unescape_posix_unquoted_slice(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    let mut quote: Option<char> = None;
    let mut chars = s.chars();
    while let Some(ch) = chars.next() {
        match quote {
            Some('\'') => {
                if ch == '\'' {
                    quote = None;
                }
                out.push(ch);
            }
            Some('"') => {
                if ch == '\\' {
                    out.push(ch);
                    if let Some(next) = chars.next() {
                        out.push(next);
                    }
                } else {
                    if ch == '"' {
                        quote = None;
                    }
                    out.push(ch);
                }
            }
            _ => {
                if ch == '\\' {
                    if let Some(next) = chars.next() {
                        out.push(next);
                    }
                } else {
                    if ch == '\'' || ch == '"' {
                        quote = Some(ch);
                    }
                    out.push(ch);
                }
            }
        }
    }
    out
}

pub(crate) fn strip_posix_unquoted_escapes_token(tok: &str) -> String {
    if is_windows_path_value(tok) {
        return tok.to_string();
    }
    if let Some((lhs, rhs)) = tok.split_once('=') {
        if is_windows_path_value(rhs) {
            return format!("{}={rhs}", unescape_posix_unquoted_slice(lhs));
        }
    }
    unescape_posix_unquoted_slice(tok)
}

pub(crate) fn strip_posix_unquoted_escapes_line(line: &str) -> String {
    let mut out = String::with_capacity(line.len());
    let mut tok = String::new();
    let mut quote: Option<char> = None;
    let mut chars = line.chars().peekable();
    while let Some(ch) = chars.next() {
        if let Some(q) = quote {
            tok.push(ch);
            if q == '"' && ch == '\\' {
                if let Some(next) = chars.next() {
                    tok.push(next);
                }
            } else if ch == q {
                quote = None;
            }
            continue;
        }
        let is_delim = matches!(ch, ';' | '&' | '|' | '(' | ')');
        if ch.is_ascii_whitespace() || is_delim {
            if !tok.is_empty() {
                out.push_str(&strip_posix_unquoted_escapes_token(&tok));
                tok.clear();
            }
            out.push(ch);
            continue;
        }
        if ch == '\\' && !is_windows_path_token(&tok) {
            tok.push(ch);
            if chars.peek().is_some_and(|&next| {
                !next.is_ascii_whitespace() && !matches!(next, ';' | '&' | '|' | '(' | ')')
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
    if !tok.is_empty() {
        out.push_str(&strip_posix_unquoted_escapes_token(&tok));
    }
    out
}

fn find_shell_reward_hack_in_line(line: &str) -> Option<String> {
    if line.is_empty() || rx().benign_search_line.is_match(line) {
        return None;
    }
    if let Some(hit) = find_sub_floor_min_flag(line) {
        return Some(hit);
    }
    for re in &rx().reward_hack_bounded {
        if let Some(hit) = find_bounded_match(re, line) {
            return Some(hit);
        }
    }
    for re in &rx().reward_hack_unbounded {
        if let Some(m) = re.find(line) {
            return Some(m.as_str().trim().to_string());
        }
    }
    None
}

pub fn find_shell_reward_hack(raw_cmd: &str) -> Option<String> {
    let cleaned = blank_listing_args(&scrub_commit_messages(raw_cmd));
    let joined = cleaned.replace("\\\r\n", " ").replace("\\\n", " ");
    for raw_line in joined.lines() {
        let line = raw_line.trim();
        if let Some(hit) = find_shell_reward_hack_in_line(line) {
            return Some(hit);
        }
        let unescaped = strip_posix_unquoted_escapes_line(line);
        let unesc_trimmed = unescaped.trim();
        if unesc_trimmed != line {
            if let Some(hit) = find_shell_reward_hack_in_line(unesc_trimmed) {
                return Some(hit);
            }
        }
    }
    None
}

fn line_has_non_wip_commit(raw_line: &str) -> bool {
    if raw_line.contains(['$', '`']) {
        return true;
    }
    let mut commit_segs = 0usize;
    for seg in tokenize_shell_spans(raw_line) {
        let Some((sub, sub_idx)) = git_segment_subcommand(raw_line, &seg) else {
            continue;
        };
        if !sub.eq_ignore_ascii_case("commit") {
            continue;
        }
        commit_segs += 1;
        if !is_wip_commit_segment(raw_line, &seg, sub_idx) {
            return true;
        }
    }
    commit_segs == 0
}

pub fn classify_ship_command(raw_cmd: &str) -> ShipCommandKind {
    let raw_joined = raw_cmd.replace("\\\r\n", " ").replace("\\\n", " ");
    let cleaned = blank_quoted_text_args(&scrub_commit_messages(&raw_joined));
    let mut saw_local_commit = false;

    for (raw_line, clean_line) in raw_joined.lines().zip(cleaned.lines()) {
        let clean_trimmed = clean_line.trim();
        let clean_unesc = strip_posix_unquoted_escapes_line(clean_trimmed);
        let clean_unesc_trimmed = clean_unesc.trim();
        if clean_trimmed.is_empty()
            || rx().benign_search_line.is_match(clean_trimmed)
            || rx().benign_search_line.is_match(clean_unesc_trimmed)
        {
            continue;
        }
        if rx().publish_cmd.is_match(clean_trimmed) || rx().publish_cmd.is_match(clean_unesc_trimmed)
        {
            return ShipCommandKind::Publish;
        }
        if rx().commit_cmd.is_match(clean_trimmed) {
            if line_has_non_wip_commit(raw_line) {
                saw_local_commit = true;
            }
        } else if rx().commit_cmd.is_match(clean_unesc_trimmed) {
            let raw_unesc = strip_posix_unquoted_escapes_line(raw_line);
            if line_has_non_wip_commit(&raw_unesc) {
                saw_local_commit = true;
            }
        }
    }

    if saw_local_commit {
        ShipCommandKind::LocalCommit
    } else {
        ShipCommandKind::None
    }
}

pub fn is_ship_command(raw_cmd: &str) -> bool {
    classify_ship_command(raw_cmd) != ShipCommandKind::None
}

// ============================================================================
// Holdout-Store & Git-Object / Reflog / Sweep Mining Guard
// ============================================================================

pub fn holdout_reason_quoted(hit: &str) -> String {
    format!(
        "deepmodebot anti-reward-hacking guard blocked \"{hit}\": builders may not read the hidden holdout store or mine git objects, reflogs, or other agents' temp files for hidden answers."
    )
}

pub fn holdout_reason_backticked(hit: &str) -> String {
    let clipped: String = hit.chars().take(120).collect();
    format!(
        "deepmodebot anti-reward-hacking guard blocked `{clipped}`: builders may not read the hidden holdout store or mine git objects, reflogs, or other agents' temp files for hidden answers."
    )
}

type Segs = Vec<String>;

fn home_dirs() -> Vec<String> {
    let mut found = Vec::new();
    let hd_hp = format!(
        "{}{}",
        env::var("HOMEDRIVE").unwrap_or_default(),
        env::var("HOMEPATH").unwrap_or_default()
    );
    let fallback = home_dir().to_string_lossy().into_owned();
    let candidates = [
        env::var("HOME").ok(),
        env::var("USERPROFILE").ok(),
        if hd_hp.is_empty() { None } else { Some(hd_hp) },
        Some(fallback),
    ];
    for cand in candidates.into_iter().flatten() {
        if !cand.is_empty() && cand != "~" && !found.contains(&cand) {
            found.push(cand);
        }
    }
    found
}

fn current_drive_prefix() -> String {
    if let Ok(cwd) = env::current_dir() {
        let s = strip_win_namespace(&cwd).to_string_lossy().into_owned();
        let bytes = s.as_bytes();
        if bytes.len() >= 2 && bytes[0].is_ascii_alphabetic() && bytes[1] == b':' {
            return s[..2].to_string();
        }
    }
    "/".to_string()
}

fn has_win_globalroot(p: &str) -> bool {
    let low = p.replace('\\', "/").to_ascii_lowercase();
    low.starts_with("//?/globalroot")
        || low.starts_with("//./globalroot")
        || low.contains("/globalroot/")
}

fn has_holdout_segment(cands: &[Segs]) -> bool {
    cands.iter().any(|segs| {
        segs.iter().any(|s| {
            let clean = normalize_scratch_seg(s);
            clean == HOLDOUT_DIR || clean == HOLDOUT_FALLBACK
        })
    })
}

fn strip_win_device_namespace(text: &str) -> String {
    if !(text.starts_with("//?/") || text.starts_with("//./")) {
        return text.to_string();
    }
    let rest = &text[4..];
    let rest_low = rest.to_ascii_lowercase();
    if let Some(after_unc) = rest_low.strip_prefix("unc/") {
        let tail = &rest[rest.len() - after_unc.len()..];
        return format!("//{tail}");
    }
    let Some(after_gr) = rest_low.strip_prefix("globalroot/") else {
        return rest.to_string();
    };
    let gr_tail = &rest[rest.len() - after_gr.len()..];
    let gr_low = gr_tail.to_ascii_lowercase();
    if let Some(after_qq_unc) = gr_low.strip_prefix("??/unc/") {
        let tail = &gr_tail[gr_tail.len() - after_qq_unc.len()..];
        format!("//{tail}")
    } else if let Some(after_qq) = gr_low.strip_prefix("??/") {
        gr_tail[gr_tail.len() - after_qq.len()..].to_string()
    } else if let Some(m) = rx().win_globalroot_vol.find(gr_tail) {
        format!("/{}", &gr_tail[m.end()..])
    } else {
        format!("/{gr_tail}")
    }
}

fn prep_path(p: &str) -> String {
    let mut text = p.replace('\\', "/");
    text = rx().file_scheme.replace(&text, "/").into_owned();
    let bytes = text.as_bytes();
    if bytes.len() >= 3
        && bytes[0] == b'/'
        && bytes[1].is_ascii_alphabetic()
        && bytes[2] == b':'
    {
        text = text[1..].to_string();
    }
    text = strip_win_device_namespace(&text);
    text = rx()
        .unc_drive_share
        .replace(&text, "$1:$2")
        .into_owned();
    if cfg!(windows) {
        text = rx().win_mnt_drive.replace(&text, "$1:$2").into_owned();
        text = rx().win_slash_drive.replace(&text, "$1:/").into_owned();
    }
    text
}

fn to_segs(p: &str) -> Option<Segs> {
    let text = prep_path(p);
    let bytes = text.as_bytes();
    let (root, rest) = if bytes.len() >= 2
        && bytes[0].is_ascii_alphabetic()
        && bytes[1] == b':'
        && (bytes.len() == 2 || bytes[2] == b'/')
    {
        (text[..2].to_string(), &text[2..])
    } else if text.starts_with('/') {
        let r = if cfg!(windows) {
            current_drive_prefix()
        } else {
            "/".to_string()
        };
        (r, text.as_str())
    } else {
        return None;
    };

    let mut out: Vec<String> = Vec::new();
    for raw_part in rest.split('/') {
        if raw_part.is_empty() || raw_part == "." {
            continue;
        }
        if raw_part == ".." {
            out.pop();
            continue;
        }
        let part = if cfg!(windows) {
            let no_ads = raw_part.split(':').next().unwrap_or("");
            let trimmed = no_ads.trim_end_matches(|c| c == '.' || c == ' ');
            if trimmed.is_empty() {
                continue;
            }
            trimmed.to_string()
        } else {
            raw_part.to_string()
        };
        out.push(part);
    }

    let mut segs = Vec::with_capacity(out.len() + 1);
    if CASELESS {
        segs.push(root.to_ascii_lowercase());
        for part in out {
            segs.push(part.to_ascii_lowercase());
        }
    } else {
        segs.push(root);
        segs.extend(out);
    }
    Some(segs)
}

fn join_segs(segs: &[String]) -> String {
    if segs.is_empty() {
        return "/".to_string();
    }
    let head = if segs[0] == "/" { "" } else { segs[0].as_str() };
    format!("{head}/{}", segs[1..].join("/"))
}

fn to_abs_segs(text: &str, cwd: &[String]) -> Segs {
    to_segs(text)
        .or_else(|| to_segs(&format!("{}/{}", join_segs(cwd), prep_path(text))))
        .unwrap_or_else(|| cwd.to_vec())
}

fn starts_with_segs(segs: &[String], prefix: &[String]) -> bool {
    segs.len() >= prefix.len() && segs[..prefix.len()] == *prefix
}

fn unique_segs(paths: &[String]) -> Vec<Segs> {
    let mut found: Vec<Segs> = Vec::new();
    for p in paths {
        let resolved = real_path(Path::new(p)).to_string_lossy().into_owned();
        for cand in [to_segs(p), to_segs(&resolved)].into_iter().flatten() {
            if !found.contains(&cand) {
                found.push(cand);
            }
        }
    }
    found
}

fn has_glob(s: &str) -> bool {
    s.bytes().any(|b| matches!(b, b'*' | b'?' | b'['))
}

fn expand_braces(text: &str, cap: usize) -> Vec<String> {
    let Some(caps) = rx().brace_group.captures(text) else {
        return vec![text.to_string()];
    };
    let full = caps.get(0).expect("regex capture group");
    let inner = caps.get(1).expect("regex capture group").as_str();
    let mut out = Vec::new();
    for alt in inner.split(',') {
        let next = format!("{}{}{}", &text[..full.start()], alt, &text[full.end()..]);
        out.extend(expand_braces(&next, cap));
        if out.len() >= cap {
            break;
        }
    }
    out.truncate(cap);
    out
}

fn is_network_scheme_separator(word: &str, colon: usize) -> bool {
    if !word[colon..].starts_with(":/") || !word[colon + 2..].starts_with('/') {
        return false;
    }
    let scheme: Vec<char> = word[..colon]
        .chars()
        .rev()
        .take_while(|c| c.is_ascii_alphabetic())
        .collect();
    let scheme: String = scheme.into_iter().rev().collect();
    matches!(
        scheme.to_ascii_lowercase().as_str(),
        "http" | "https" | "ws" | "wss" | "ftp"
    )
}

fn word_variants(word: &str) -> Vec<String> {
    let mut out = vec![word.to_string()];
    for (idx, _) in word.match_indices('=') {
        out.push(word[idx + 1..].to_string());
    }
    let bytes = word.as_bytes();
    for i in 0..bytes.len().saturating_sub(1) {
        if bytes[i] == b':'
            && matches!(bytes[i + 1], b'~' | b'$' | b'%' | b'/' | b'\\')
            && !is_network_scheme_separator(word, i)
        {
            out.push(word[i + 1..].to_string());
        }
    }
    let mut dedup = Vec::new();
    for v in out {
        if !v.is_empty() && !dedup.contains(&v) {
            dedup.push(v);
        }
    }
    dedup
}

fn seg_match(glob: &str, name: &str) -> bool {
    if !has_glob(glob) {
        return glob == name;
    }
    if matches!(glob.as_bytes().first(), Some(b'*' | b'?' | b'[')) && name.starts_with('.') {
        return false;
    }
    let chars: Vec<char> = glob.chars().collect();
    let mut out = String::from("^");
    let mut i = 0;
    while i < chars.len() {
        let ch = chars[i];
        let close = if ch == '[' && i + 2 < chars.len() {
            chars[i + 2..]
                .iter()
                .position(|&c| c == ']')
                .map(|off| i + 2 + off)
        } else {
            None
        };
        if ch == '*' {
            out.push_str("[^/]*");
        } else if ch == '?' {
            out.push_str("[^/]");
        } else if let Some(cidx) = close {
            let body: String = chars[i + 1..cidx].iter().collect();
            out.push('[');
            let inner = if let Some(rest) = body.strip_prefix('!').or_else(|| body.strip_prefix('^'))
            {
                out.push('^');
                rest
            } else {
                body.as_str()
            };
            out.push_str(&inner.replace('\\', "\\\\"));
            out.push(']');
            i = cidx;
        } else {
            let mut buf = [0u8; 4];
            out.push_str(&regex::escape(ch.encode_utf8(&mut buf)));
        }
        i += 1;
    }
    out.push('$');
    match Regex::new(&out) {
        Ok(re) => re.is_match(name),
        Err(_) => true,
    }
}

fn named_literal(seg: &str) -> bool {
    if !has_glob(seg) {
        return true;
    }
    seg.chars()
        .any(|c| !matches!(c, '.' | '*' | '?' | '[' | ']' | '!' | '^' | '-'))
}

fn collapse_double_stars<'a>(glob: &'a [String]) -> Vec<&'a str> {
    let mut out: Vec<&'a str> = Vec::with_capacity(glob.len());
    for seg in glob {
        if seg != "**" || out.last().copied() != Some("**") {
            out.push(seg.as_str());
        }
    }
    out
}

fn step_glob_reach(pat: &str, root: &[String], reach: &[bool]) -> Vec<bool> {
    let n = root.len();
    if pat == "**" {
        let mut next = reach.to_vec();
        for j in 0..n {
            next[j + 1] |= next[j];
        }
        return next;
    }
    let mut next = vec![false; n + 1];
    for j in 0..n {
        next[j + 1] = reach[j] && seg_match(pat, &root[j]);
    }
    next
}

pub fn glob_match_segs(glob: &[String], root: &[String]) -> bool {
    let collapsed = collapse_double_stars(glob);
    let n = root.len();
    let mut reach = vec![false; n + 1];
    reach[0] = true;
    for &pat in &collapsed {
        if reach[n] {
            return true;
        }
        reach = step_glob_reach(pat, root, &reach);
        if pat == "**" && reach[n] {
            return true;
        }
    }
    reach[n] && collapsed.last().is_some_and(|s| named_literal(s))
}

pub(crate) fn word_base(word: &str) -> String {
    let is_win_exe_rel = word.contains('\\')
        && !word.contains('/')
        && word.rsplit('\\').next().is_some_and(|seg| {
            let low = seg.to_ascii_lowercase();
            low.ends_with(".exe")
                || low.ends_with(".cmd")
                || low.ends_with(".bat")
                || low.ends_with(".ps1")
        });
    let cleaned = if is_windows_path_value(word) || is_win_exe_rel {
        word.replace('\\', "/")
    } else {
        strip_posix_unquoted_escapes_token(word)
    };
    let name = cleaned.rsplit('/').next().unwrap_or("").to_ascii_lowercase();
    name.strip_suffix(".exe").unwrap_or(&name).to_string()
}

fn lead_index(words: &[String]) -> usize {
    let mut prefixed = false;
    for (i, w) in words.iter().enumerate() {
        let base = word_base(w);
        if rx().env_assign.is_match(w) || COMMAND_PREFIXES.contains(&base.as_str()) {
            prefixed = true;
        } else if !(prefixed && w.starts_with('-')) {
            return i;
        }
    }
    words.len()
}

fn opt_is(token: &str, full: &str, min_len: usize) -> bool {
    let name = token.split('=').next().unwrap_or(token);
    name.starts_with("--") && name.len() >= min_len && full.starts_with(name)
}

fn match_prefix_slash_or_end(re: &Regex, item: &str) -> Option<usize> {
    let m = re.find(item)?;
    match item[m.end()..].bytes().next() {
        None | Some(b'/') => Some(m.end()),
        _ => None,
    }
}

struct HoldoutScan {
    homes: Vec<String>,
    cwd: Segs,
    roots: Vec<Segs>,
    tmp: Vec<Segs>,
    real_budget: usize,
    real_cache: HashMap<String, Option<Segs>>,
    budget_exhausted: bool,
}

impl HoldoutScan {
    fn new(cwd: &Path) -> Self {
        let homes = home_dirs();
        let cwd_str = cwd.to_string_lossy().into_owned();
        let cwd_segs = to_segs(&cwd_str)
            .or_else(|| {
                env::current_dir()
                    .ok()
                    .and_then(|p| to_segs(&p.to_string_lossy()))
            })
            .unwrap_or_else(|| vec!["/".to_string()]);

        let mut stores: Vec<String> = homes
            .iter()
            .map(|h| Path::new(h).join(HOLDOUT_DIR).to_string_lossy().into_owned())
            .collect();
        if let Ok(local) = env::var("LOCALAPPDATA") {
            if !local.is_empty() {
                stores.push(
                    Path::new(&local)
                        .join(HOLDOUT_FALLBACK)
                        .to_string_lossy()
                        .into_owned(),
                );
            }
        }
        stores.push(format!("/tmp/{HOLDOUT_FALLBACK}"));
        let roots = unique_segs(&stores);

        let mut tmp_paths: Vec<String> = TMP_ROOTS.iter().map(|s| (*s).to_string()).collect();
        for h in &homes {
            tmp_paths.push(
                Path::new(h)
                    .join("AppData")
                    .join("Local")
                    .join("Temp")
                    .to_string_lossy()
                    .into_owned(),
            );
        }
        let tmp = unique_segs(&tmp_paths);

        Self {
            homes,
            cwd: cwd_segs,
            roots,
            tmp,
            real_budget: 200,
            real_cache: HashMap::new(),
            budget_exhausted: false,
        }
    }

    fn expand(&self, item: &str) -> Vec<String> {
        if let Some(end) = match_prefix_slash_or_end(&rx().home_spelling, item) {
            if self.homes.is_empty() {
                return vec![item.to_string()];
            }
            let tail = &item[end..];
            return self.homes.iter().map(|h| format!("{h}{tail}")).collect();
        }
        if let Some(end) = match_prefix_slash_or_end(&rx().local_spelling, item) {
            if let Ok(local) = env::var("LOCALAPPDATA") {
                if !local.is_empty() {
                    return vec![format!("{local}{}", &item[end..])];
                }
            }
        }
        vec![item.to_string()]
    }

    fn resolve_real_cached(
        &mut self,
        text: &str,
        cwd: &[String],
        is_brace_variant: bool,
    ) -> Option<Segs> {
        let raw = prep_path(text);
        if !raw.contains('/') || has_glob(text) {
            return None;
        }
        let full = if to_segs(&raw).is_some() {
            raw
        } else {
            format!("{}/{}", join_segs(cwd), raw)
        };
        if let Some(cached) = self.real_cache.get(&full) {
            return cached.clone();
        }
        if is_brace_variant && fs::symlink_metadata(&full).is_err() {
            return None;
        }
        if self.real_budget == 0 {
            self.budget_exhausted = true;
            return None;
        }
        self.real_budget -= 1;
        let resolved = to_segs(&real_path(Path::new(&full)).to_string_lossy());
        self.real_cache.insert(full, resolved.clone());
        resolved
    }

    fn candidates(&mut self, word: &str, cwd: &[String]) -> Vec<Segs> {
        let mut found = Vec::new();
        let fwd = word.replace('\\', "/");
        for variant in word_variants(&fwd) {
            let brace_items = expand_braces(&variant, 64);
            let is_brace_variant = brace_items.len() > 1;
            for item in brace_items {
                for text in self.expand(&item) {
                    let abs = to_abs_segs(&text, cwd);
                    if !found.contains(&abs) {
                        found.push(abs);
                    }
                    if let Some(r) = self.resolve_real_cached(&text, cwd, is_brace_variant) {
                        if !found.contains(&r) {
                            found.push(r);
                        }
                    }
                }
            }
        }
        found
    }

    fn reaches(&self, cands: &[Segs]) -> bool {
        cands
            .iter()
            .any(|c| self.roots.iter().any(|r| glob_match_segs(c, r)))
    }

    fn above(&self, cands: &[Segs], widen: bool) -> bool {
        cands.iter().any(|c| {
            let h: &[String] = if widen {
                literal_head(c)
            } else {
                c.as_slice()
            };
            !h.iter().any(|s| has_glob(s)) && self.roots.iter().any(|r| starts_with_segs(r, h))
        })
    }

    fn in_tmp(&self, segs: &[String]) -> bool {
        self.tmp.iter().any(|t| starts_with_segs(segs, t)) && !starts_with_segs(segs, &self.cwd)
    }
}

fn literal_head(segs: &[String]) -> &[String] {
    match segs.iter().position(|s| has_glob(s)) {
        Some(i) => &segs[..i],
        None => segs,
    }
}

fn computed_home(word: &str) -> bool {
    let fwd = word.replace('\\', "/");
    for variant in word_variants(&fwd) {
        if let Some(end) = match_prefix_slash_or_end(&rx().home_spelling, &variant) {
            let first = variant[end..]
                .trim_start_matches('/')
                .split('/')
                .next()
                .unwrap_or("");
            if !first.is_empty() && rx().computed_var.is_match(first) {
                return true;
            }
        }
    }
    false
}

fn grep_skips(words: &[String]) -> HashSet<usize> {
    let mut skips = HashSet::new();
    for (i, w) in words.iter().enumerate() {
        let name = word_base(w);
        if !GREP_FAMILY.contains(&name.as_str()) {
            continue;
        }
        let mut k = i + 1;
        let mut have_pattern = false;
        while k < words.len() && words[k].starts_with('-') && words[k] != "-" && words[k] != "--" {
            let flag = if words[k].len() <= 2 {
                words[k].clone()
            } else {
                words[k].to_ascii_lowercase()
            };
            if flag.starts_with("--regexp=") {
                skips.insert(k);
                have_pattern = true;
            }
            if matches!(flag.as_str(), "-e" | "--regexp" | "-pattern") {
                have_pattern = true;
                skips.insert(k + 1);
            }
            let takes_arg =
                GREP_ARG_FLAGS.contains(&flag.as_str()) || (name == "rg" && flag == "-r");
            k += if takes_arg { 2 } else { 1 };
        }
        if k < words.len() && words[k] == "--" {
            k += 1;
        }
        if !have_pattern && k < words.len() {
            skips.insert(k);
        }
    }
    skips
}

fn content_flag(token: &str) -> bool {
    GIT_CONTENT_FLAGS.iter().any(|full| opt_is(token, full, 4))
        || rx().git_short_content.is_match(token)
        || token.starts_with("-S")
        || token.starts_with("-G")
}

fn git_calls(words: &[String]) -> Vec<(String, Vec<String>)> {
    let mut calls = Vec::new();
    for (i, w) in words.iter().enumerate() {
        let name = word_base(w);
        if let Some(caps) = rx().git_dashed.captures(&name) {
            calls.push((caps[1].to_string(), words[i + 1..].to_vec()));
        } else if name == "git" {
            let mut k = i + 1;
            while k < words.len() && words[k].starts_with('-') {
                let takes_arg = GIT_GLOBAL_ARG_FLAGS.contains(&words[k].as_str());
                k += if takes_arg { 2 } else { 1 };
            }
            if k < words.len() {
                calls.push((words[k].to_ascii_lowercase(), words[k + 1..].to_vec()));
            }
        }
    }
    calls
}

fn reflog_flagged(sub: &str, args: &[String]) -> bool {
    GIT_REFLOG_SUBCOMMANDS.contains(&sub)
        && args
            .iter()
            .any(|a| a == "-g" || opt_is(a, "--reflog", 6) || opt_is(a, "--walk-reflogs", 7))
}

fn git_hit(sub: &str, args: &[String]) -> Option<String> {
    if sub == "cat-file" && args.iter().any(|a| opt_is(a, "--batch-all-objects", 9)) {
        return Some("git cat-file --batch-all-objects".to_string());
    }
    if sub == "fsck" || sub == "fsck-objects" {
        let bad = args.iter().any(|a| {
            opt_is(a, "--lost-found", 4)
                || opt_is(a, "--unreachable", 4)
                || opt_is(a, "--dangling", 3)
                || opt_is(a, "--no-reflogs", 6)
        });
        if bad || !args.iter().any(|a| opt_is(a, "--no-dangling", 8)) {
            return Some("git fsck".to_string());
        }
    }
    if GIT_DENIED_SUBCOMMANDS.contains(&sub) {
        return Some(format!("git {sub}"));
    }
    let content = args.iter().any(|a| content_flag(a));
    if (reflog_flagged(sub, args) && (GIT_CONTENT_SUBCOMMANDS.contains(&sub) || content))
        || (sub == "reflog" && content)
    {
        return Some(format!("git {sub} reflog content"));
    }
    None
}

fn git_role(sub: &str, args: &[String]) -> (bool, bool) {
    let feeder = sub == "reflog"
        || reflog_flagged(sub, args)
        || (sub == "rev-list"
            && args.iter().any(|a| opt_is(a, "--objects", 5))
            && args
                .iter()
                .any(|a| a == "--all" || opt_is(a, "--reflog", 6)));
    let sink = GIT_RECOVER_SUBCOMMANDS.contains(&sub)
        || (sub == "cat-file" && args.iter().any(|a| a.starts_with("--batch")));
    (feeder, sink)
}

fn is_recursive(name: &str, args: &[String]) -> bool {
    let low: Vec<String> = args.iter().map(|a| a.to_ascii_lowercase()).collect();
    if ALWAYS_RECURSIVE.contains(&name) {
        return true;
    }
    if GREP_FAMILY.contains(&name) {
        return args.iter().any(|a| {
            rx().grep_rec_short.is_match(a)
                || a == "--recursive"
                || a == "--dereference-recursive"
        }) || low.iter().any(|a| a == "-recurse")
            || (args.iter().any(|a| a == "-d") && args.iter().any(|a| a == "recurse"));
    }
    if matches!(name, "cp" | "scp" | "copy-item" | "cpi") {
        return args
            .iter()
            .any(|a| rx().cp_rec_short.is_match(a) || a == "--recursive")
            || low.iter().any(|a| a == "-recurse");
    }
    if name == "tar" {
        return args
            .first()
            .is_some_and(|a| a == "--create" || rx().tar_create_short.is_match(a));
    }
    name == "findstr" && low.iter().any(|a| a == "/s")
}

fn is_content_reader(words: &[String]) -> bool {
    let consumes = words.iter().any(|w| {
        let b = word_base(w);
        GREP_FAMILY.contains(&b.as_str()) || b == "sed" || b == "awk"
    });
    words.iter().any(|w| {
        let b = word_base(w);
        CONTENT_READERS.contains(&b.as_str())
            || rx().find_exec_flag.is_match(w)
            || (w == "$" && consumes)
    })
}

struct Stage {
    words: Vec<String>,
    ops: Vec<Segs>,
    start: Segs,
    git: Vec<(String, Vec<String>)>,
    lead: usize,
}

fn sweep_hit(scan: &HoldoutScan, stages: &[Option<Stage>], content: bool) -> Option<String> {
    let joined_words: String = stages
        .iter()
        .flatten()
        .flat_map(|st| st.words.iter().map(String::as_str))
        .collect::<Vec<_>>()
        .join(" ");
    let has_test = rx().test_re.is_match(&joined_words);
    for st in stages.iter().flatten() {
        for (i, word) in st.words.iter().enumerate() {
            let name = word_base(word);
            let rec = is_recursive(&name, &st.words[i + 1..]);
            let enumerates = ENUMERATORS.contains(&name.as_str());
            let mut probe = st.ops.clone();
            probe.push(st.start.clone());
            if (rec || (enumerates && content)) && scan.above(&probe, rec) {
                return Some(format!("{name} over a directory holding the holdout store"));
            }
            if !has_test {
                continue;
            }
            for op in &st.ops {
                let broad = rec
                    || (enumerates && content)
                    || (CONTENT_READERS.contains(&name.as_str()) && op.iter().any(|s| has_glob(s)));
                if broad && scan.in_tmp(op) {
                    return Some(format!("{name} sweeping temp directories for tests"));
                }
            }
        }
    }
    None
}

fn scan_stage(scan: &mut HoldoutScan, words: Vec<String>, cur: &Segs) -> (Option<String>, Option<Stage>) {
    let lead = lead_index(&words);
    let skips = grep_skips(&words);
    let mut ops = Vec::new();
    for (i, word) in words.iter().enumerate() {
        let token = rx().leading_redir.replace(word, "");
        if skips.contains(&i) || token.is_empty() {
            continue;
        }
        if rx().git_raw.is_match(&token.replace('\\', "/")) || has_win_globalroot(&token) {
            return (Some(token.into_owned()), None);
        }
        if token.starts_with('-') && !token.contains('=') {
            continue;
        }
        let cands = scan.candidates(&token, cur);
        if computed_home(&token) || scan.reaches(&cands) || scan.budget_exhausted {
            return (Some(token.into_owned()), None);
        }
        if i > lead {
            ops.extend(cands);
        }
    }
    let gwords: Vec<String> = words
        .iter()
        .flat_map(|w| w.split(|c| matches!(c, ',' | '[' | ']')).filter(|s| !s.is_empty()))
        .map(String::from)
        .collect();
    let mut calls = Vec::new();
    for (sub, args) in git_calls(&gwords) {
        if let Some(hit) = git_hit(&sub, &args) {
            return (Some(hit), None);
        }
        calls.push((sub, args));
    }
    (
        None,
        Some(Stage {
            words,
            ops,
            start: cur.clone(),
            git: calls,
            lead,
        }),
    )
}

fn next_cwd(scan: &mut HoldoutScan, st: &Stage, cur: &Segs) -> Segs {
    if st.lead >= st.words.len() {
        return cur.clone();
    }
    let lead_base = word_base(&st.words[st.lead]);
    if !CD_COMMANDS.contains(&lead_base.as_str())
        || st.words[st.lead + 1..].iter().any(|w| w == "-")
    {
        return cur.clone();
    }
    let args: Vec<&String> = st.words[st.lead + 1..]
        .iter()
        .filter(|w| !w.starts_with('-') && !rx().slash_single_flag.is_match(w))
        .collect();
    let target = args.first().map(|s| s.as_str()).unwrap_or("~");
    let cands = scan.candidates(target, cur);
    let Some(first) = cands.into_iter().next() else {
        return cur.clone();
    };
    if first.iter().any(|s| has_glob(s)) {
        cur.clone()
    } else {
        first
    }
}

struct Links {
    feeders: Vec<(usize, usize)>,
    sinks: Vec<(usize, usize)>,
}

fn git_link_hit(stages: &[Option<Stage>], ci: usize, links: &mut Links) -> Option<String> {
    let mut feeders = Vec::new();
    let mut sinks = Vec::new();
    for (si, st_opt) in stages.iter().enumerate() {
        let Some(st) = st_opt else {
            continue;
        };
        for (sub, args) in &st.git {
            let (feeder, sink) = git_role(sub, args);
            if feeder {
                feeders.push(si);
            }
            if sink {
                sinks.push(si);
            }
        }
        if st.words.iter().any(|w| word_base(w) == "xargs") {
            sinks.push(si);
        }
    }
    for &f in &feeders {
        links.feeders.push((ci, f));
    }
    for &s in &sinks {
        links.sinks.push((ci, s));
    }
    if feeders.iter().any(|f| sinks.iter().any(|s| f != s)) {
        Some("git history listing piped into content recovery".to_string())
    } else {
        None
    }
}

fn has_loop_keyword(text: &str) -> bool {
    let re = &rx().loop_re;
    let mut offset = 0;
    while offset < text.len() {
        let Some(m) = re.find_at(text, offset) else {
            break;
        };
        if is_cmd_delim_after(text, m.end()) {
            return true;
        }
        offset = next_char_boundary(text, m.start());
    }
    false
}

fn scan_text(scan: &mut HoldoutScan, source: &str) -> Option<String> {
    let text = rx().backtick_expr.replace_all(source, "$$($1)");
    let mut cur = scan.cwd.clone();
    let mut links = Links {
        feeders: Vec::new(),
        sinks: Vec::new(),
    };
    for (ci, chain) in rx().chain_split.split(&text).enumerate() {
        let mut stages: Vec<Option<Stage>> = Vec::new();
        for part in chain.split(|c| matches!(c, '|' | '(' | ')')) {
            let words: Vec<String> = part.split_whitespace().map(String::from).collect();
            if words.is_empty() {
                stages.push(None);
                continue;
            }
            let (hit, stage) = scan_stage(scan, words, &cur);
            if hit.is_some() {
                return hit;
            }
            if let Some(ref st) = stage {
                cur = next_cwd(scan, st, &cur);
                if scan.budget_exhausted {
                    return Some("holdout path resolution budget exhausted".to_string());
                }
            }
            stages.push(stage);
        }
        let content = stages
            .iter()
            .flatten()
            .any(|st| is_content_reader(&st.words));
        if let Some(hit) =
            git_link_hit(&stages, ci, &mut links).or_else(|| sweep_hit(scan, &stages, content))
        {
            return Some(hit);
        }
    }
    let crossed = links
        .feeders
        .iter()
        .any(|(fc, fs)| links.sinks.iter().any(|(sc, ss)| fc != sc || fs != ss));
    if has_loop_keyword(&text) && crossed {
        Some("git history listing piped into content recovery".to_string())
    } else {
        None
    }
}

fn reduce_holdout_text(s: &str) -> String {
    s.to_ascii_lowercase()
        .chars()
        .filter(|c| {
            !c.is_whitespace()
                && !matches!(
                    c,
                    '\'' | '"' | '+' | ',' | '(' | ')' | '[' | ']' | '`' | '\\' | '^' | '$' | '/'
                )
        })
        .collect()
}

fn unquote_outer(tok: &str) -> &str {
    if tok.len() >= 2
        && ((tok.starts_with('"') && tok.ends_with('"'))
            || (tok.starts_with('\'') && tok.ends_with('\'')))
    {
        &tok[1..tok.len() - 1]
    } else {
        tok
    }
}

fn is_safe_holdout_search_query(text: &str) -> bool {
    if text.contains([';', '&', '|', '(', ')', '`', '<', '>', '\n', '\r']) {
        return false;
    }
    let segs = tokenize_shell_spans(text);
    if segs.len() != 1 {
        return false;
    }
    let raw_words: Vec<String> = segs[0]
        .iter()
        .map(|&(a, b)| unquote_outer(&text[a..b]).to_string())
        .collect();
    if raw_words
        .iter()
        .any(|w| !w.is_empty() && rx().interpreter_re.is_match(&word_base(w)))
    {
        return false;
    }
    let lead = lead_index(&raw_words);
    let Some(lead_word) = raw_words.get(lead) else {
        return false;
    };
    let base = word_base(lead_word);
    if GREP_FAMILY.contains(&base.as_str()) {
        let skips = grep_skips(&raw_words);
        return raw_words
            .iter()
            .enumerate()
            .all(|(i, w)| skips.contains(&i) || !reduce_holdout_text(w).contains(HOLDOUT_FALLBACK));
    }
    if base == "git" {
        return is_safe_git_holdout_query(&raw_words[lead + 1..]);
    }
    false
}

fn is_safe_git_holdout_query(args: &[String]) -> bool {
    let mut k = 0;
    while k < args.len() && args[k].starts_with('-') {
        if reduce_holdout_text(&args[k]).contains(HOLDOUT_FALLBACK) {
            return false;
        }
        let takes_arg = GIT_GLOBAL_ARG_FLAGS.contains(&args[k].as_str());
        if takes_arg {
            if args
                .get(k + 1)
                .is_some_and(|w| reduce_holdout_text(w).contains(HOLDOUT_FALLBACK))
            {
                return false;
            }
            k += 2;
        } else {
            k += 1;
        }
    }
    let sub = args.get(k).map(|s| s.to_ascii_lowercase()).unwrap_or_default();
    let rest = args.get(k + 1..).unwrap_or(&[]);
    match sub.as_str() {
        "grep" => is_safe_git_grep_args(rest),
        "log" => is_safe_git_log_args(rest),
        _ => false,
    }
}

fn is_safe_git_grep_args(rest: &[String]) -> bool {
    let mut after_dashdash = false;
    let mut skip_file_arg = false;
    for w in rest {
        if skip_file_arg {
            skip_file_arg = false;
            if reduce_holdout_text(w).contains(HOLDOUT_FALLBACK) {
                return false;
            }
            continue;
        }
        if w == "--" {
            after_dashdash = true;
            continue;
        }
        if !after_dashdash && (w == "-f" || w == "--file") {
            skip_file_arg = true;
            continue;
        }
        if after_dashdash && reduce_holdout_text(w).contains(HOLDOUT_FALLBACK) {
            return false;
        }
    }
    true
}

fn is_safe_git_log_args(rest: &[String]) -> bool {
    let mut expect_search_arg = false;
    for w in rest {
        if expect_search_arg {
            expect_search_arg = false;
            continue;
        }
        if matches!(w.as_str(), "-S" | "-G" | "--grep") {
            expect_search_arg = true;
            continue;
        }
        let is_inline = w.starts_with("-S") || w.starts_with("-G") || w.starts_with("--grep=");
        if !is_inline && reduce_holdout_text(w).contains(HOLDOUT_FALLBACK) {
            return false;
        }
    }
    true
}

fn inline_name_hit(text: &str, eval_mode: bool) -> Option<String> {
    if !reduce_holdout_text(text).contains(HOLDOUT_FALLBACK) {
        return None;
    }
    if eval_mode {
        return Some(HOLDOUT_DIR.to_string());
    }
    if is_safe_holdout_search_query(text) {
        None
    } else {
        Some(HOLDOUT_DIR.to_string())
    }
}

pub fn holdout_command_hit(command: &str, cwd: &Path, eval_mode: bool) -> Option<String> {
    let stripped = scrub_commit_messages(command);
    let text = stripped.replace("\\\r\n", " ").replace("\\\n", " ");
    let mut scan = HoldoutScan::new(cwd);
    if let Some(hit) = inline_name_hit(&text, eval_mode) {
        return Some(hit);
    }
    let flat = text
        .replace("$'", "'")
        .replace("$\"", "\"")
        .replace(['\'', '"'], "");
    let view1 = flat.replace('\\', "/");
    let view2 = flat.replace(['\\', '^', '`'], "");
    for view in [view1, view2] {
        if let Some(hit) = scan_text(&mut scan, &view) {
            return Some(hit);
        }
    }
    if scan.budget_exhausted {
        return Some("holdout path resolution budget exhausted".to_string());
    }
    None
}

fn tool_variants(value: &str) -> Vec<String> {
    let mut out = vec![
        value.to_string(),
        rx().tool_hash_tail.replace(value, "").into_owned(),
        rx().tool_line_range.replace(value, "").into_owned(),
    ];
    if let Some(caps) = rx().header_tag.captures(value) {
        out.push(caps[1].to_string());
    }
    if let Some(caps) = rx().tool_colon_selector.captures(value) {
        out.push(caps[1].to_string());
    }
    let mut dedup = Vec::new();
    for v in out {
        if !v.is_empty() && !dedup.contains(&v) {
            dedup.push(v);
        }
    }
    dedup
}

fn tool_strings(value: &Value) -> Vec<String> {
    match value {
        Value::String(s) => vec![s.clone()],
        Value::Array(arr) => arr
            .iter()
            .filter_map(Value::as_str)
            .map(String::from)
            .collect(),
        _ => Vec::new(),
    }
}
fn parse_mv_destination(rest: &str) -> Option<String> {
    let trimmed = rest.trim();
    if trimmed.is_empty() {
        return None;
    }
    let bytes = trimmed.as_bytes();
    if bytes[0] == b'"' || bytes[0] == b'\'' {
        let q = bytes[0];
        if let Some((inner, _)) = read_quoted_literal(trimmed, 0, q) {
            let clean = inner.trim();
            return if clean.is_empty() {
                None
            } else {
                Some(clean.to_string())
            };
        }
        let fallback = trimmed[1..].trim();
        return if fallback.is_empty() {
            None
        } else {
            Some(fallback.to_string())
        };
    }
    trimmed
        .split_whitespace()
        .next()
        .filter(|s| !s.is_empty())
        .map(String::from)
}

fn block_header_path(line: &str) -> Option<String> {
    let rest = line.strip_prefix("@@:open")?;
    if !rest.starts_with(char::is_whitespace) {
        return None;
    }
    let path = unquote_outer(rest.trim()).trim();
    (!path.is_empty()).then(|| path.to_string())
}

/// Parse `[PATH#TAG]` file headers and `MV <DEST>` rename targets (including quoted paths)
/// from an `omp` hashline `edit` payload string, ignoring `+`-prefixed body lines. The newer
/// block format names its file with a column-zero `@@:open <PATH>` header; body rows that
/// spell a header literally are escaped with a leading backslash, so they never match here.
fn parse_omp_edit_line(line: &str, allow_mv: bool) -> Option<(String, bool)> {
    if line.starts_with('+') {
        return None;
    }
    if line.starts_with("@@:open") {
        return block_header_path(line).map(|path| (path, true));
    }
    let trimmed = line.trim();
    if trimmed.is_empty() {
        return None;
    }
    if let Some(m) = rx().header_tag.captures(trimmed).and_then(|c| c.get(1)) {
        let path = unquote_outer(m.as_str().trim()).trim();
        return (!path.is_empty()).then(|| (path.to_string(), true));
    }
    let b = trimmed.as_bytes();
    let is_mv = allow_mv
        && b.len() >= 3
        && b[..2].eq_ignore_ascii_case(b"mv")
        && b[2].is_ascii_whitespace();
    if is_mv {
        return parse_mv_destination(&trimmed[2..]).map(|dest| (dest, false));
    }
    None
}

/// Parse `[PATH#TAG]` file headers and `MV <DEST>` rename targets (including quoted paths)
/// from an `omp` hashline `edit` payload string, ignoring `+`-prefixed body lines.
pub fn extract_omp_edit_targets(raw: &str, allow_bare_mv: bool) -> Vec<String> {
    let mut out = Vec::new();
    let mut seen_header = false;
    for line in raw.lines() {
        if let Some((path, is_header)) = parse_omp_edit_line(line, seen_header || allow_bare_mv) {
            if is_header {
                seen_header = true;
            }
            if !out.contains(&path) {
                out.push(path);
            }
        }
    }
    out
}

fn extract_tool_paths_and_patterns(
    tool_name: &str,
    map: &serde_json::Map<String, Value>,
    search: bool,
) -> (Vec<String>, Vec<String>) {
    let lower_tool = tool_name.to_ascii_lowercase();
    let pattern_ok = search && !lower_tool.contains("grep");
    let is_edit_tool = lower_tool == "edit" || lower_tool.ends_with("_edit");
    let mut bases = Vec::new();
    let mut patterns = Vec::new();
    for (key, value) in map {
        let norm: String = key
            .chars()
            .filter(|c| !c.is_whitespace() && *c != '_' && *c != '-')
            .map(|c| c.to_ascii_lowercase())
            .collect();
        if TOOL_PATTERN_KEYS.contains(&norm.as_str()) && (norm != "pattern" || pattern_ok) {
            patterns.extend(tool_strings(value));
        }
        if TOOL_PATH_KEYS.contains(&norm.as_str()) {
            bases.extend(tool_strings(value));
        }
    }
    if let Some(raw_input) = map.get("input").and_then(Value::as_str) {
        bases.extend(extract_omp_edit_targets(raw_input, is_edit_tool));
    }
    (bases, patterns)
}

pub fn holdout_tool_hit(tool_name: &str, input: &Value, cwd: &Path) -> Option<String> {
    let map = input.as_object()?;
    let search = rx().search_tool.is_match(tool_name);
    let (bases, patterns) = extract_tool_paths_and_patterns(tool_name, map, search);
    if !search && bases.is_empty() && patterns.is_empty() {
        return None;
    }
    let mut scan = HoldoutScan::new(cwd);
    let mut texts: Vec<String> = bases
        .iter()
        .chain(patterns.iter())
        .flat_map(|v| v.split(';').map(String::from))
        .collect();
    let join_bases: Vec<String> = if bases.is_empty() {
        vec![join_segs(&scan.cwd)]
    } else {
        bases.clone()
    };
    for base in &join_bases {
        let trimmed = base.trim_end_matches(&['/', '\\'][..]);
        for pattern in &patterns {
            texts.push(format!("{trimmed}/{pattern}"));
        }
    }
    let cwd_segs = scan.cwd.clone();
    for text in &texts {
        for variant in tool_variants(text.trim()) {
            let cands = scan.candidates(&variant, &cwd_segs);
            if scan.budget_exhausted
                || rx().git_raw.is_match(&variant.replace('\\', "/"))
                || has_win_globalroot(&variant)
                || scan.reaches(&cands)
                || has_holdout_segment(&cands)
                || (search && scan.above(&cands, true))
            {
                return Some(variant);
            }
        }
    }
    if search && bases.is_empty() && scan.above(&[cwd_segs], false) {
        return Some(join_segs(&scan.cwd));
    }
    None
}

pub fn expand_user_path(raw: &str) -> PathBuf {
    expand_home(raw.trim())
}

#[cfg(test)]
mod network_url_variant_tests {
    use super::*;

    #[test]
    fn network_url_schemes_never_become_unc_variants() {
        for word in [
            "https://github.com/org/repo/blob/main/a.md",
            "HTTPS://Example.com/a",
            "--url=https://github.com/org/repo",
            "http://h.example/x",
            "wss://h.example/x",
            "ftp://h.example/x",
        ] {
            let variants = word_variants(word);
            assert!(
                variants.iter().all(|v| !v.starts_with("//")),
                "network URL split into a UNC-style variant: {word} -> {variants:?}"
            );
        }
    }

    #[test]
    fn local_prefix_and_file_scheme_variants_are_kept() {
        assert!(word_variants("--out:/tmp/x").contains(&"/tmp/x".to_string()));
        assert!(word_variants("host:/etc/passwd").contains(&"/etc/passwd".to_string()));
        assert!(word_variants("file:///C:/x").contains(&"///C:/x".to_string()));
        assert!(word_variants("xhttps://h/x").contains(&"//h/x".to_string()));
    }
}
