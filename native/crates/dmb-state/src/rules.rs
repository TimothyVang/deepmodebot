use dmb_core::crypto::sha256_hex;
use dmb_core::paths::{atomic_write_bytes, home_dir, lexically_normalize, norm_compare_key, real_path};
use dmb_core::process::{new_command, run_cmd_full, which};
use dmb_core::time::now_iso8601;
use dmb_core::walk::glob_match;
use regex::Regex;
use rusqlite::{params, Connection, OpenFlags, TransactionBehavior};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::env;
use std::fs::{self, OpenOptions};
use std::io::{self, IsTerminal, Read, Write};
use std::path::{Path, PathBuf};
use std::process::{ExitCode, Stdio};
use std::sync::{Mutex, OnceLock};
use std::time::{SystemTime, UNIX_EPOCH};

const RULE_PATHS_JSON: &str = include_str!("../data/rule-paths.json");

pub const STORE_REL: &str = ".deepmodebot/rules";
pub const LEDGER_REL: &str = ".deepmodebot/rules/ledger.json";
pub const APPROVED_REL: &str = ".deepmodebot/rules/approved";
pub const PROPOSALS_REL: &str = ".deepmodebot/rules/proposals";
pub const REGISTRY_REL: &str = ".deepmodebot/rules/repos.json";
pub const USER_BLOB_MAX: usize = 1 << 20;
pub const MEMORY_PREFIX: &str = "memory:";
pub const LEDGER_VERSION: i64 = 2;

const SKIP_SEGMENTS: &[&str] = &[".git", "node_modules", ".scratch", ".worktrees"];
const DIFF_LINES_SHOWN: usize = 40;
const COPY_WALK_LIMIT: usize = 2000;
const SUBCOMMANDS: &[&str] = &[
    "status", "review", "log", "propose", "check", "guard", "init", "approve", "reject",
];
const OWNER_COMMANDS: &[&str] = &["init", "approve", "reject"];
const WRAPPERS: &[&str] = &[
    "sudo", "doas", "env", "command", "builtin", "exec", "nohup", "time", "timeout", "nice",
    "ionice", "stdbuf", "chronic",
];
const SHELLS: &[&str] = &["sh", "bash", "zsh", "dash", "ksh", "fish", "cmd"];
const INTERPRETERS: &[&str] = &[
    "python", "python3", "py", "node", "bun", "deno", "ruby", "perl", "php", "pwsh", "powershell",
];
const CODE_FLAGS: &[&str] = &["--eval", "--print", "-p", "-command", "-r"];
const DELETERS: &[&str] = &[
    "rm", "unlink", "shred", "truncate", "rmdir", "del", "erase", "remove-item",
];
const MOVERS: &[&str] = &["mv", "move", "ren", "rename", "move-item"];
const COPIERS: &[&str] = &["cp", "ln", "install", "rsync", "scp", "copy", "copy-item"];
const PS_WRITERS: &[&str] = &[
    "set-content",
    "add-content",
    "out-file",
    "sc",
    "ac",
    "clear-content",
    "clc",
    "new-item",
    "ni",
];
const IN_PLACE: &[&str] = &["sed", "perl", "ruby"];
const FIND_ACTIONS: &[&str] = &["-exec", "-execdir", "-ok", "-okdir"];

const ORCA_PREFIX: &str = "⚠ deepmodebot rules:";
const TOAST_REPEAT_SECONDS: f64 = 24.0 * 3600.0;
const BLOCK_REPEAT_SECONDS: f64 = 60.0;
const SHOWN_ITEMS: usize = 6;

const STORE_REASON: &str = "deepmodebot rule approval: .deepmodebot/rules/ holds the owner's rule ledger; agents may not write, move or delete anything in it.";
const HOOK_REASON: &str = "deepmodebot rule approval: skipping git hooks (`--no-verify`, `commit -n`, `core.hooksPath`) is blocked in a repo with owner rule approval, because those hooks run the rule gate.";
const UNSEEN_REASON: &str = "deepmodebot rule approval: this command changes files chosen by `xargs` or `$(...)`, so the guard cannot tell whether it rewrites agent rule files. Name the files explicitly.";

struct RuleSpec {
    rule_names: HashSet<String>,
    rule_dirs: Vec<String>,
    rule_files: HashSet<String>,
    user_file_paths: Vec<String>,
    user_dir_paths: Vec<String>,
    user_files: HashSet<String>,
    user_dirs: Vec<String>,
}

fn spec() -> &'static RuleSpec {
    static SPEC: OnceLock<RuleSpec> = OnceLock::new();
    SPEC.get_or_init(|| {
        let data: Value = serde_json::from_str(RULE_PATHS_JSON).expect("valid rule-paths.json");
        let str_list = |v: Option<&Value>| -> Vec<String> {
            v.and_then(Value::as_array)
                .map(|a| {
                    a.iter()
                        .filter_map(Value::as_str)
                        .map(String::from)
                        .collect()
                })
                .unwrap_or_default()
        };
        let rule_names: HashSet<String> = str_list(data.get("names"))
            .into_iter()
            .map(|s| s.to_ascii_lowercase())
            .collect();
        let rule_dirs: Vec<String> = str_list(data.get("dirs"))
            .into_iter()
            .map(|d| format!("/{}/", d.to_ascii_lowercase().trim_matches('/')))
            .collect();
        let rule_files: HashSet<String> = str_list(data.get("files"))
            .into_iter()
            .map(|s| s.to_ascii_lowercase())
            .collect();
        let user = data.get("user");
        let user_file_paths: Vec<String> = str_list(user.and_then(|u| u.get("files")))
            .into_iter()
            .map(|f| norm_rel(&f))
            .collect();
        let user_dir_paths: Vec<String> = str_list(user.and_then(|u| u.get("dirs")))
            .into_iter()
            .map(|d| norm_rel(&d).trim_matches('/').to_string())
            .collect();
        let user_files: HashSet<String> = user_file_paths
            .iter()
            .map(|f| f.to_ascii_lowercase())
            .collect();
        let user_dirs: Vec<String> = user_dir_paths
            .iter()
            .map(|d| format!("{}/", d.to_ascii_lowercase()))
            .collect();
        RuleSpec {
            rule_names,
            rule_dirs,
            rule_files,
            user_file_paths,
            user_dir_paths,
            user_files,
            user_dirs,
        }
    })
}

struct RuleRegexes {
    env_assign: Regex,
    shell_c: Regex,
    code_flag: Regex,
    in_place_flag: Regex,
    heredoc: Regex,
    write_code: Regex,
    code_word: Regex,
    fallback_word: Regex,
    fallback_write: Regex,
    drive_prefix: Regex,
    commit_n: Regex,
    fd_ref: Regex,
    curl_o: Regex,
    wget_o: Regex,
}

fn rrx() -> &'static RuleRegexes {
    static RE: OnceLock<RuleRegexes> = OnceLock::new();
    RE.get_or_init(|| RuleRegexes {
        env_assign: Regex::new(r"^[A-Za-z_][A-Za-z0-9_]*=").expect("valid regex"),
        shell_c: Regex::new(r"^-[A-Za-z]*c[A-Za-z]*$").expect("valid regex"),
        code_flag: Regex::new(r"^-[A-Za-z]*[ce]$").expect("valid regex"),
        in_place_flag: Regex::new(r"^(?:--in-place(?:=.*)?|-[A-Za-z]*i\S*)$").expect("valid regex"),
        heredoc: Regex::new(r#"<<(-?)[ \t]*((?:'[^']*'|"[^"]*"|\\.|[^\s'"\\<>|;&()]+)+)"#)
            .expect("valid regex"),
        write_code: Regex::new(
            r#"(?i)(?:\bwrite|append|unlink|remove|rename|os\.replace|rmtree|rmSync|rmdir|truncate|copy|cpSync|createWriteStream|symlink|\bmove\b|\b(?:Set-Content|Out-File|Add-Content|Clear-Content|New-Item|sc|ac)\b|open\s*\([^)]*,\s*['"][rbt]*[wax+]|mode\s*=\s*['"][rbt]*[wax+]|['"]\s*\+?>{1,2})"#,
        )
        .expect("valid regex"),
        code_word: Regex::new(r"[\w./\\~-]+").expect("valid regex"),
        fallback_word: Regex::new(r#"[^\s'"`<>|;&()]+"#).expect("valid regex"),
        fallback_write: Regex::new(
            r"(?i)>|\b(?:rm|mv|cp|tee|sed|perl|truncate|ln|install|rsync|dd|unlink|shred|del|erase|move|copy|set-content|out-file|add-content|remove-item|move-item|copy-item|sc|ac|cmd)\b",
        )
        .expect("valid regex"),
        drive_prefix: Regex::new(r"^[A-Za-z]:").expect("valid regex"),
        commit_n: Regex::new(r"^-[A-Za-z]*n[A-Za-z]*$").expect("valid regex"),
        fd_ref: Regex::new(r"^(?:\d+|-)$").expect("valid regex"),
        curl_o: Regex::new(r"^-[A-Za-z]*o$").expect("valid regex"),
        wget_o: Regex::new(r"^-[A-Za-z]*O$").expect("valid regex"),
    })
}

fn now_f64() -> f64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs_f64())
        .unwrap_or(0.0)
}

pub fn norm_rel(raw: &str) -> String {
    let mut s = raw.replace('\\', "/");
    while let Some(rest) = s.strip_prefix("./") {
        s = rest.to_string();
    }
    s.trim_end_matches('/').to_string()
}

#[cfg(test)]
std::thread_local! {
    static TEST_HOME_OVERRIDE: std::cell::RefCell<Option<PathBuf>> = const { std::cell::RefCell::new(None) };
    static TEST_SINK_OVERRIDE: std::cell::RefCell<Option<PathBuf>> = const { std::cell::RefCell::new(None) };
}

#[cfg(test)]
pub(crate) struct TestHomeGuard {
    prev_home: Option<PathBuf>,
    prev_sink: Option<PathBuf>,
}

#[cfg(test)]
impl TestHomeGuard {
    pub(crate) fn new(home: PathBuf, sink: Option<PathBuf>) -> Self {
        let prev_home = TEST_HOME_OVERRIDE.with(|c| c.borrow_mut().replace(real_path(&home)));
        let prev_sink = TEST_SINK_OVERRIDE.with(|c| {
            let old = c.borrow().clone();
            *c.borrow_mut() = sink;
            old
        });
        Self { prev_home, prev_sink }
    }
}

#[cfg(test)]
impl Drop for TestHomeGuard {
    fn drop(&mut self) {
        TEST_HOME_OVERRIDE.with(|c| *c.borrow_mut() = self.prev_home.take());
        TEST_SINK_OVERRIDE.with(|c| *c.borrow_mut() = self.prev_sink.take());
    }
}

pub fn user_home() -> PathBuf {
    #[cfg(test)]
    if let Some(p) = TEST_HOME_OVERRIDE.with(|c| c.borrow().clone()) {
        return p;
    }
    real_path(&home_dir())
}

pub fn is_user_root(root: &Path) -> bool {
    norm_compare_key(root) == norm_compare_key(&user_home())
}

pub fn is_store_path(rel: &str) -> bool {
    let low = norm_rel(rel).to_ascii_lowercase();
    low == STORE_REL || low.starts_with(&format!("{STORE_REL}/"))
}

pub fn is_rule_path(rel: &str) -> bool {
    let low = norm_rel(rel).to_ascii_lowercase();
    if low.is_empty() || low.starts_with('/') || is_store_path(&low) {
        return false;
    }
    let parts: Vec<&str> = low.split('/').collect();
    if parts.contains(&"..")
        || (parts.len() > 1
            && parts[..parts.len() - 1]
                .iter()
                .any(|p| SKIP_SEGMENTS.contains(p)))
    {
        return false;
    }
    let sp = spec();
    if sp.rule_names.contains(*parts.last().unwrap_or(&"")) || sp.rule_files.contains(&low) {
        return true;
    }
    let padded = format!("/{low}");
    sp.rule_dirs.iter().any(|d| padded.contains(d.as_str()))
}

pub fn is_user_rule_path(rel: &str) -> bool {
    let low = norm_rel(rel).to_ascii_lowercase();
    if low.is_empty() || low.starts_with('/') || is_store_path(&low) {
        return false;
    }
    let parts: Vec<&str> = low.split('/').collect();
    if parts.contains(&"..")
        || (parts.len() > 1
            && parts[..parts.len() - 1]
                .iter()
                .any(|p| SKIP_SEGMENTS.contains(p)))
    {
        return false;
    }
    let sp = spec();
    sp.user_files.contains(&low)
        || sp.user_dirs.iter().any(|d| low.starts_with(d.as_str()))
}

pub fn rule_path_in(root: &Path, rel: &str) -> bool {
    if is_user_root(root) {
        is_user_rule_path(rel)
    } else {
        is_rule_path(rel)
    }
}

fn rule_ish(rel: &str) -> bool {
    is_rule_path(rel) || is_rule_path(&format!("{}/x", norm_rel(rel)))
}

fn clean_text(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for ch in text.chars() {
        let cp = ch as u32;
        let is_bad = cp <= 0x08
            || (0x0B..=0x1F).contains(&cp)
            || (0x7F..=0x9F).contains(&cp)
            || (0x200B..=0x200F).contains(&cp)
            || (0x202A..=0x202E).contains(&cp)
            || (0x2066..=0x2069).contains(&cp);
        if is_bad {
            out.push_str(&format!("\\u{cp:04x}"));
        } else {
            out.push(ch);
        }
    }
    out
}

fn git_raw(root: &Path, args: &[&str], stdin_bytes: Option<&[u8]>) -> Option<(i32, Vec<u8>)> {
    let mut cmd = new_command("git");
    cmd.arg("-C").arg(root).args(args);
    if stdin_bytes.is_some() {
        cmd.stdin(Stdio::piped());
    } else {
        cmd.stdin(Stdio::null());
    }
    cmd.stdout(Stdio::piped()).stderr(Stdio::piped());
    let mut child = cmd.spawn().ok()?;
    if let Some(bytes) = stdin_bytes {
        if let Some(mut sin) = child.stdin.take() {
            let _ = sin.write_all(bytes);
        }
    }
    let out = child.wait_with_output().ok()?;
    Some((out.status.code().unwrap_or(1), out.stdout))
}

fn git_text(root: &Path, args: &[&str]) -> Option<String> {
    let (code, bytes) = git_raw(root, args, None)?;
    if code != 0 {
        return None;
    }
    Some(String::from_utf8_lossy(&bytes).trim().to_string())
}

pub fn project_root(start: &Path) -> PathBuf {
    let resolved = real_path(start);
    if let Some(roots) = dmb_core::paths::git_project_roots(&resolved) {
        if let Some(top) = roots.into_iter().next() {
            return top;
        }
    }
    resolved
}

fn eol_norm(data: Vec<u8>) -> Vec<u8> {
    if data.contains(&0) || !data.windows(2).any(|w| w == b"\r\n") {
        return data;
    }
    let mut out = Vec::with_capacity(data.len());
    let mut i = 0;
    while i < data.len() {
        if i + 1 < data.len() && data[i] == b'\r' && data[i + 1] == b'\n' {
            out.push(b'\n');
            i += 2;
        } else {
            out.push(data[i]);
            i += 1;
        }
    }
    out
}

fn cat_blobs(root: &Path, specs: &[String]) -> HashMap<String, Option<Vec<u8>>> {
    let clean_specs: Vec<&String> = specs.iter().filter(|s| !s.contains('\n')).collect();
    let mut res: HashMap<String, Option<Vec<u8>>> =
        clean_specs.iter().map(|s| ((*s).clone(), None)).collect();
    if clean_specs.is_empty() {
        return res;
    }
    let mut input = String::new();
    for s in &clean_specs {
        input.push_str(s);
        input.push('\n');
    }
    let Some((0, out)) = git_raw(root, &["cat-file", "--batch"], Some(input.as_bytes())) else {
        return res;
    };
    let mut pos = 0usize;
    for spec_str in clean_specs {
        let Some(rel_nl) = out[pos..].iter().position(|b| *b == b'\n') else {
            break;
        };
        let nl = pos + rel_nl;
        let header = String::from_utf8_lossy(&out[pos..nl]);
        let parts: Vec<&str> = header.split_whitespace().collect();
        pos = nl + 1;
        if parts.len() != 3 {
            continue;
        }
        let Ok(size) = parts[2].parse::<usize>() else {
            continue;
        };
        if parts[1] == "blob" && pos + size <= out.len() {
            res.insert(spec_str.clone(), Some(out[pos..pos + size].to_vec()));
        }
        pos = (pos + size + 1).min(out.len());
    }
    res
}

#[derive(Debug, Clone)]
pub enum SourceMode {
    Work,
    Index,
    Ref(String),
}

pub struct Source {
    pub root: PathBuf,
    pub mode: SourceMode,
    pub user: bool,
}

impl Source {
    pub fn new(root: &Path, mode: SourceMode) -> Self {
        let user = matches!(mode, SourceMode::Work) && is_user_root(root);
        Self {
            root: root.to_path_buf(),
            mode,
            user,
        }
    }

    pub fn is_rule(&self, rel: &str) -> bool {
        if self.user {
            is_user_rule_path(rel)
        } else {
            is_rule_path(rel)
        }
    }

    pub fn read_many(&self, rels: &[String]) -> BTreeMap<String, Option<Vec<u8>>> {
        let mut out = BTreeMap::new();
        match &self.mode {
            SourceMode::Index => {
                let specs: Vec<String> = rels.iter().map(|r| format!(":{r}")).collect();
                let blobs = cat_blobs(&self.root, &specs);
                for r in rels {
                    let b = blobs.get(&format!(":{r}")).and_then(|v| v.clone()).map(eol_norm);
                    out.insert(r.clone(), b);
                }
            }
            SourceMode::Ref(ref_name) => {
                let specs: Vec<String> = rels.iter().map(|r| format!("{ref_name}:{r}")).collect();
                let blobs = cat_blobs(&self.root, &specs);
                for r in rels {
                    let b = blobs
                        .get(&format!("{ref_name}:{r}"))
                        .and_then(|v| v.clone())
                        .map(eol_norm);
                    out.insert(r.clone(), b);
                }
            }
            SourceMode::Work => {
                for r in rels {
                    let path = self.root.join(r);
                    let val = match fs::symlink_metadata(&path) {
                        Ok(meta) if meta.file_type().is_symlink() => fs::read_link(&path)
                            .ok()
                            .map(|t| t.to_string_lossy().as_bytes().to_vec()),
                        Ok(meta) if meta.is_file() => fs::read(&path).ok().map(eol_norm),
                        _ => None,
                    };
                    out.insert(r.clone(), val);
                }
            }
        }
        out
    }

    pub fn read(&self, rel: &str) -> Option<Vec<u8>> {
        self.read_many(&[rel.to_string()])
            .remove(rel)
            .flatten()
    }

    fn git_list(&self, args: &[&str]) -> Option<Vec<String>> {
        let (code, bytes) = git_raw(&self.root, args, None)?;
        if code != 0 {
            return None;
        }
        Some(
            bytes
                .split(|b| *b == 0)
                .filter(|s| !s.is_empty())
                .map(|s| String::from_utf8_lossy(s).into_owned())
                .collect(),
        )
    }

    fn user_paths(&self) -> Vec<String> {
        let sp = spec();
        let mut found = BTreeSet::new();
        for f in &sp.user_file_paths {
            let p = self.root.join(f);
            if let Ok(meta) = fs::symlink_metadata(&p) {
                if !meta.is_dir() {
                    found.insert(f.clone());
                }
            }
        }
        for top in &sp.user_dir_paths {
            let base = self.root.join(top);
            let Ok(meta) = fs::symlink_metadata(&base) else {
                continue;
            };
            if meta.file_type().is_symlink() {
                found.insert(top.clone());
                continue;
            }
            if !meta.is_dir() {
                continue;
            }
            let mut stack = vec![base];
            while let Some(dir) = stack.pop() {
                let Ok(entries) = fs::read_dir(&dir) else {
                    continue;
                };
                for entry in entries.flatten() {
                    let p = entry.path();
                    let name = entry.file_name().to_string_lossy().to_string();
                    let Ok(ft) = entry.file_type() else {
                        continue;
                    };
                    let Ok(rel_pb) = p.strip_prefix(&self.root) else {
                        continue;
                    };
                    let rel_s = rel_pb.to_string_lossy().replace('\\', "/");
                    if ft.is_symlink() {
                        found.insert(rel_s);
                    } else if ft.is_dir() {
                        if !SKIP_SEGMENTS.contains(&name.as_str()) {
                            stack.push(p);
                        }
                    } else if ft.is_file() {
                        found.insert(rel_s);
                    }
                }
            }
        }
        found.into_iter().collect()
    }

    pub fn paths(&self) -> Vec<String> {
        if self.user {
            return self.user_paths();
        }
        match &self.mode {
            SourceMode::Index => self.git_list(&["ls-files", "-z", "--cached"]).unwrap_or_default(),
            SourceMode::Ref(r) => self
                .git_list(&["ls-tree", "-r", "-z", "--name-only", r])
                .unwrap_or_default(),
            SourceMode::Work => {
                let mut out = BTreeSet::new();
                let mut stack = vec![self.root.clone()];
                while let Some(dir) = stack.pop() {
                    let Ok(entries) = fs::read_dir(&dir) else {
                        continue;
                    };
                    for entry in entries.flatten() {
                        let p = entry.path();
                        let name = entry.file_name().to_string_lossy().to_string();
                        let Ok(ft) = entry.file_type() else {
                            continue;
                        };
                        if ft.is_dir() && !ft.is_symlink() {
                            if !SKIP_SEGMENTS.iter().any(|s| name.eq_ignore_ascii_case(s)) {
                                stack.push(p);
                            }
                        } else if let Ok(rel) = p.strip_prefix(&self.root) {
                            out.insert(rel.to_string_lossy().replace('\\', "/"));
                        }
                    }
                }
                out.into_iter().collect()
            }
        }
    }

    pub fn links(&self) -> BTreeMap<String, String> {
        let mut out = BTreeMap::new();
        match &self.mode {
            SourceMode::Work => {
                for rel in self.paths() {
                    let p = self.root.join(&rel);
                    let relevant = if self.user {
                        self.is_rule(&rel)
                    } else {
                        rule_ish(&rel)
                    };
                    if relevant
                        && fs::symlink_metadata(&p)
                            .map(|m| m.file_type().is_symlink())
                            .unwrap_or(false)
                    {
                        if let Ok(target) = fs::read_link(&p) {
                            out.insert(rel, target.to_string_lossy().into_owned());
                        }
                    }
                }
            }
            SourceMode::Index | SourceMode::Ref(_) => {
                let entries = match &self.mode {
                    SourceMode::Index => self.git_list(&["ls-files", "-s", "-z"]),
                    SourceMode::Ref(r) => self.git_list(&["ls-tree", "-r", "-z", r]),
                    _ => None,
                }
                .unwrap_or_default();
                let mut shas: BTreeMap<String, String> = BTreeMap::new();
                for entry in entries {
                    let Some((meta, rel)) = entry.split_once('\t') else {
                        continue;
                    };
                    let parts: Vec<&str> = meta.split_whitespace().collect();
                    if parts.len() >= 3 && parts[0] == "120000" && rule_ish(rel) {
                        let sha = if matches!(self.mode, SourceMode::Index) {
                            parts[1]
                        } else {
                            parts[2]
                        };
                        shas.insert(rel.to_string(), sha.to_string());
                    }
                }
                let unique: Vec<String> = shas.values().cloned().collect::<BTreeSet<_>>().into_iter().collect();
                let blobs = cat_blobs(&self.root, &unique);
                for (rel, sha) in shas {
                    let target = blobs
                        .get(&sha)
                        .and_then(|v| v.as_ref())
                        .map(|b| String::from_utf8_lossy(b).into_owned())
                        .unwrap_or_default();
                    out.insert(rel, target);
                }
            }
        }
        out
    }
}

pub fn rule_files(src: &Source) -> Vec<String> {
    src.paths()
        .into_iter()
        .filter(|p| src.is_rule(p))
        .collect()
}

fn posix_normpath(p: &str) -> String {
    let is_abs = p.starts_with('/');
    let mut parts: Vec<&str> = Vec::new();
    for seg in p.split('/') {
        match seg {
            "" | "." => {}
            ".." => {
                if !parts.is_empty() && *parts.last().expect("checked invariant") != ".." {
                    parts.pop();
                } else if !is_abs {
                    parts.push("..");
                }
            }
            other => parts.push(other),
        }
    }
    let joined = parts.join("/");
    if is_abs {
        format!("/{joined}")
    } else if joined.is_empty() {
        ".".to_string()
    } else {
        joined
    }
}

pub fn untracked_links(src: &Source) -> Vec<(String, String)> {
    if src.user {
        return Vec::new();
    }
    let mut bad = Vec::new();
    for (rel, target) in src.links() {
        let t = target.replace('\\', "/");
        let dir = rel.rsplit_once('/').map(|(d, _)| d).unwrap_or("");
        let joined = if dir.is_empty() {
            t.clone()
        } else {
            format!("{dir}/{t}")
        };
        let resolved = posix_normpath(&joined);
        let outside = t.starts_with('/')
            || rrx().drive_prefix.is_match(&t)
            || resolved == ".."
            || resolved.starts_with("../");
        if outside || !rule_ish(&resolved) {
            bad.push((rel, target));
        }
    }
    bad
}

pub fn memory_rules(root: &Path) -> Result<BTreeMap<String, Vec<u8>>, String> {
    let db = crate::memory::resolve_main_root(root)
        .join(".scratch")
        .join("deepmode-memory.db");
    if !db.is_file() {
        return Ok(BTreeMap::new());
    }
    let conn = Connection::open_with_flags(
        &db,
        OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX,
    )
    .map_err(|e| format!("failed to open memory DB {}: {e}", db.display()))?;
    conn.busy_timeout(std::time::Duration::from_millis(5000))
        .map_err(|e| format!("failed to set busy_timeout on {}: {e}", db.display()))?;
    let mut stmt = conn
        .prepare(
            "SELECT key, content FROM memories WHERE kind = 'convention' AND (expires_at IS NULL OR expires_at > ?1)",
        )
        .map_err(|e| format!("failed to query memory rules from {}: {e}", db.display()))?;
    let rows = stmt
        .query_map(params![now_f64()], |r| {
            Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))
        })
        .map_err(|e| format!("failed to read memory rules from {}: {e}", db.display()))?;
    let mut out = BTreeMap::new();
    for row in rows {
        let (k, content) = row
            .map_err(|e| format!("failed to decode memory rule from {}: {e}", db.display()))?;
        out.insert(format!("{MEMORY_PREFIX}{k}"), content.into_bytes());
    }
    Ok(out)
}

fn memory_write(root: &Path, item: &str, data: Option<&[u8]>) -> Result<(), String> {
    let key = item.strip_prefix(MEMORY_PREFIX).unwrap_or(item);
    let db = crate::memory::db_path_for(root)?;
    let mut conn = crate::memory::connect_db(&db, false)?;
    let tx = conn
        .transaction_with_behavior(TransactionBehavior::Immediate)
        .map_err(|e| e.to_string())?;
    if let Some(bytes) = data {
        let text = String::from_utf8(bytes.to_vec())
            .map_err(|_| "memory convention must be valid UTF-8".to_string())?;
        let now = now_f64();
        let digest = crate::memory::content_digest("convention", &text);
        let tok = crate::memory::estimate_tokens(key, &text, "");
        let exists: bool = tx
            .query_row("SELECT 1 FROM memories WHERE key = ?1", params![key], |_| Ok(true))
            .unwrap_or(false);
        if exists {
            tx.execute(
                "UPDATE memories SET kind = 'convention', content = ?1, content_hash = ?2, tokens_est = ?3, updated_at = ?4, expires_at = NULL WHERE key = ?5",
                params![text, digest, tok, now, key],
            )
            .map_err(|e| e.to_string())?;
        } else {
            tx.execute(
                "INSERT INTO memories(key, kind, priority, content, tags, source, content_hash, tokens_est, hits, created_at, updated_at, last_accessed, expires_at)
                 VALUES (?1, 'convention', 0, ?2, '', 'rule-ledger', ?3, ?4, 0, ?5, ?5, ?5, NULL)",
                params![key, text, digest, tok, now],
            )
            .map_err(|e| e.to_string())?;
        }
    } else {
        tx.execute(
            "DELETE FROM memories WHERE key = ?1 AND kind = 'convention'",
            params![key],
        )
        .map_err(|e| e.to_string())?;
    }
    tx.commit().map_err(|e| e.to_string())?;
    Ok(())
}

pub fn parse_ledger(raw: &[u8]) -> Result<Value, String> {
    let text = std::str::from_utf8(raw)
        .map_err(|e| format!("{LEDGER_REL} is not valid JSON: {e}"))?;
    let data: Value = serde_json::from_str(text)
        .map_err(|e| format!("{LEDGER_REL} is not valid JSON: {e}"))?;
    let Some(obj) = data.as_object() else {
        return Err(format!("{LEDGER_REL} is malformed"));
    };
    if !obj.get("approved").is_some_and(Value::is_object)
        || !obj.get("history").is_some_and(Value::is_array)
        || !obj.get("links").map_or(true, Value::is_array)
    {
        return Err(format!("{LEDGER_REL} is malformed"));
    }
    Ok(data)
}

fn git_resolves(root: &Path, ref_name: &str) -> bool {
    git_text(root, &["rev-parse", "--verify", "--quiet", &format!("{ref_name}^{{commit}}")]).is_some()
}

pub fn trust_bases(root: &Path) -> Vec<String> {
    if is_user_root(root) {
        return Vec::new();
    }
    let mut bases = Vec::new();
    if git_resolves(root, "HEAD") {
        bases.push("HEAD".to_string());
    }
    let head = if bases.is_empty() {
        None
    } else {
        git_text(root, &["rev-parse", "HEAD"])
    };
    let default = git_text(root, &["symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"]);
    let mut candidates = Vec::new();
    if let Some(d) = default {
        if !d.is_empty() {
            candidates.push(d);
        }
    }
    candidates.push("refs/remotes/origin/main".to_string());
    candidates.push("refs/remotes/origin/master".to_string());
    if let Some(ref h) = head {
        for r in candidates {
            if git_resolves(root, &r) {
                if let Some(mb) = git_text(root, &["merge-base", "HEAD", &r]) {
                    if !mb.is_empty() && &mb != h {
                        bases.push(mb);
                    }
                }
                break;
            }
        }
    }
    bases
}

fn trust_problem(ledger: &Value, committed_raw: Option<&[u8]>, base: &str) -> Option<(&'static str, String)> {
    let raw = committed_raw?;
    let Ok(committed) = parse_ledger(raw) else {
        return None;
    };
    let c_hist = committed.get("history").and_then(Value::as_array)?;
    let l_hist = ledger.get("history").and_then(Value::as_array)?;
    let n = c_hist.len();
    if l_hist.len() < n || l_hist[..n] != c_hist[..] {
        return Some((
            "rules-ledger-rollback",
            format!("The rule ledger drops decisions recorded at {base} (an older ledger was restored)."),
        ));
    }
    if l_hist.len() == n && ledger.get("approved") != committed.get("approved") {
        return Some((
            "rules-ledger-edited",
            format!("The approvals differ from {base} with no decision recorded (the ledger was edited)."),
        ));
    }
    None
}

fn committed_ledgers(root: &Path, bases: &[String]) -> Vec<(String, Option<Vec<u8>>)> {
    bases
        .iter()
        .map(|b| (b.clone(), Source::new(root, SourceMode::Ref(b.clone())).read(LEDGER_REL)))
        .collect()
}

fn trust_warning(root: &Path, ledger: &Value) -> String {
    for (base, raw) in committed_ledgers(root, &trust_bases(root)) {
        let short: String = base.chars().take(12).collect();
        if let Some((_, msg)) = trust_problem(ledger, raw.as_deref(), &short) {
            return msg;
        }
    }
    String::new()
}

/// Public direct API for `memory.rs` and `dmb-hooks`:
/// Returns `None` when rule approval is off; `Some(empty)` if tampered/deleted; `Some(approved)` otherwise.
pub fn trusted_approvals(root: &Path) -> Option<HashMap<String, String>> {
    let root = project_root(root);
    let raw = Source::new(&root, SourceMode::Work).read(LEDGER_REL);
    let committed = committed_ledgers(&root, &trust_bases(&root));
    let Some(raw_bytes) = raw else {
        return if committed.iter().any(|(_, c)| c.is_some()) {
            Some(HashMap::new())
        } else {
            None
        };
    };
    let Ok(ledger) = parse_ledger(&raw_bytes) else {
        return Some(HashMap::new());
    };
    for (base, c_raw) in &committed {
        if trust_problem(&ledger, c_raw.as_deref(), base).is_some() {
            return Some(HashMap::new());
        }
    }
    let mut out = HashMap::new();
    if let Some(map) = ledger.get("approved").and_then(Value::as_object) {
        for (k, v) in map {
            if let Some(s) = v.as_str() {
                out.insert(k.clone(), s.to_string());
            }
        }
    }
    Some(out)
}

fn require_ledger(root: &Path) -> Result<Value, String> {
    let Some(raw) = Source::new(root, SourceMode::Work).read(LEDGER_REL) else {
        return Err(
            "rule approval is off in this repo; the owner turns it on with `deepmodebot rules init`"
                .to_string(),
        );
    };
    parse_ledger(&raw)
}

fn safe_target(root: &Path, rel: &str, final_link_ok: bool) -> Result<PathBuf, String> {
    let rel = norm_rel(rel);
    let parts: Vec<&str> = rel.split('/').collect();
    if rel.is_empty()
        || rel.starts_with('/')
        || parts.contains(&"..")
        || rrx().drive_prefix.is_match(&rel)
    {
        return Err(format!("refusing path outside the repo: {rel:?}"));
    }
    let mut probe = root.to_path_buf();
    for (i, part) in parts.iter().enumerate() {
        probe.push(part);
        let is_sym = fs::symlink_metadata(&probe)
            .map(|m| m.file_type().is_symlink())
            .unwrap_or(false);
        if is_sym && !(final_link_ok && i + 1 == parts.len()) {
            return Err(format!("refusing to write through the symlink {}", probe.display()));
        }
    }
    Ok(probe)
}

fn safe_write(root: &Path, rel: &str, data: &[u8]) -> Result<(), String> {
    let path = safe_target(root, rel, false)?;
    atomic_write_bytes(&path, data).map_err(|e| e.to_string())
}

fn safe_unlink(root: &Path, rel: &str) -> Result<(), String> {
    let path = safe_target(root, rel, true)?;
    if fs::symlink_metadata(&path).is_ok() {
        fs::remove_file(&path).map_err(|e| e.to_string())?;
    }
    Ok(())
}

fn write_item(root: &Path, item: &str, data: Option<&[u8]>, is_link: bool) -> Result<(), String> {
    if item.starts_with(MEMORY_PREFIX) {
        return memory_write(root, item, data);
    }
    let Some(bytes) = data else {
        return safe_unlink(root, item);
    };
    if is_link {
        let path = safe_target(root, item, true)?;
        if let Some(p) = path.parent() {
            fs::create_dir_all(p).map_err(|e| e.to_string())?;
        }
        if fs::symlink_metadata(&path).is_ok() {
            let _ = fs::remove_file(&path);
        }
        let target = String::from_utf8_lossy(bytes).into_owned();
        #[cfg(unix)]
        {
            std::os::unix::fs::symlink(&target, &path).map_err(|e| e.to_string())?;
        }
        #[cfg(windows)]
        {
            std::os::windows::fs::symlink_file(&target, &path)
                .or_else(|_| std::os::windows::fs::symlink_dir(&target, &path))
                .map_err(|e| e.to_string())?;
        }
        return Ok(());
    }
    safe_write(root, item, bytes)
}

fn approved_map(ledger: &Value) -> BTreeMap<String, String> {
    let mut out = BTreeMap::new();
    if let Some(obj) = ledger.get("approved").and_then(Value::as_object) {
        for (k, v) in obj {
            if let Some(s) = v.as_str() {
                out.insert(k.clone(), s.to_string());
            }
        }
    }
    out
}

fn ledger_links_set(ledger: &Value) -> BTreeSet<String> {
    ledger
        .get("links")
        .and_then(Value::as_array)
        .map(|a| a.iter().filter_map(Value::as_str).map(String::from).collect())
        .unwrap_or_default()
}

fn load_state(
    root: &Path,
    src: &Source,
    approved: &BTreeMap<String, String>,
    include_memory: bool,
) -> Result<(BTreeMap<String, Option<Vec<u8>>>, BTreeMap<String, Option<Vec<u8>>>), String> {
    let filtered_appr: BTreeMap<String, String> = approved
        .iter()
        .filter(|(k, _)| include_memory || !k.starts_with(MEMORY_PREFIX))
        .map(|(k, v)| (k.clone(), v.clone()))
        .collect();
    let mut files: BTreeSet<String> = rule_files(src).into_iter().collect();
    for k in filtered_appr.keys() {
        if !k.starts_with(MEMORY_PREFIX) {
            files.insert(k.clone());
        }
    }
    let file_vec: Vec<String> = files.into_iter().collect();
    let mut current = src.read_many(&file_vec);
    if include_memory && !src.user {
        let mem = memory_rules(root)?;
        for (k, v) in &mem {
            current.insert(k.clone(), Some(v.clone()));
        }
        for k in filtered_appr.keys() {
            if k.starts_with(MEMORY_PREFIX) && !mem.contains_key(k) {
                current.insert(k.clone(), None);
            }
        }
    }
    let blob_paths: Vec<String> = filtered_appr
        .values()
        .map(|sha| format!("{APPROVED_REL}/{sha}"))
        .collect::<BTreeSet<_>>()
        .into_iter()
        .collect();
    let blobs = src.read_many(&blob_paths);
    let mut kept = BTreeMap::new();
    for (item, sha) in &filtered_appr {
        let key = format!("{APPROVED_REL}/{sha}");
        let valid_blob = blobs
            .get(&key)
            .and_then(|v| v.as_ref())
            .filter(|b| &sha256_hex(b) == sha)
            .cloned();
        kept.insert(item.clone(), valid_blob);
    }
    Ok((current, kept))
}

fn splitlines_keepends(text: &str) -> Vec<String> {
    let mut out = Vec::new();
    let mut start = 0;
    let bytes = text.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'\r' {
            if i + 1 < bytes.len() && bytes[i + 1] == b'\n' {
                out.push(text[start..=i + 1].to_string());
                i += 2;
                start = i;
            } else {
                out.push(text[start..=i].to_string());
                i += 1;
                start = i;
            }
        } else if bytes[i] == b'\n' {
            out.push(text[start..=i].to_string());
            i += 1;
            start = i;
        } else {
            i += 1;
        }
    }
    if start < text.len() {
        out.push(text[start..].to_string());
    }
    out
}

fn seg_lines(data: Option<&[u8]>) -> Vec<String> {
    let Some(bytes) = data else {
        return Vec::new();
    };
    match std::str::from_utf8(bytes) {
        Ok(text) => splitlines_keepends(text),
        Err(_) => {
            let sha = sha256_hex(bytes);
            vec![format!("<binary, {} bytes, sha256 {}>\n", bytes.len(), &sha[..12])]
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum OpTag {
    Equal,
    Replace,
    Delete,
    Insert,
}

#[derive(Debug, Clone, Copy)]
struct OpCode {
    tag: OpTag,
    i1: usize,
    i2: usize,
    j1: usize,
    j2: usize,
}

/// Computes diff opcodes matching Python's `difflib.SequenceMatcher.get_opcodes` behavior (longest contiguous matching blocks).
fn compute_opcodes(old: &str, new: &str) -> (Vec<String>, Vec<String>, Vec<OpCode>) {
    let a = splitlines_keepends(old);
    let b = splitlines_keepends(new);

    fn find_longest_match(
        a: &[String],
        b: &[String],
        alo: usize,
        ahi: usize,
        blo: usize,
        bhi: usize,
    ) -> (usize, usize, usize) {
        let mut best_i = alo;
        let mut best_j = blo;
        let mut best_size = 0usize;
        let mut j2len: HashMap<usize, usize> = HashMap::new();
        let mut b2j: HashMap<&str, Vec<usize>> = HashMap::new();
        for (j, line) in b.iter().enumerate().take(bhi).skip(blo) {
            b2j.entry(line.as_str()).or_default().push(j);
        }
        for (i, line) in a.iter().enumerate().take(ahi).skip(alo) {
            let mut new_j2len = HashMap::new();
            if let Some(js) = b2j.get(line.as_str()) {
                for &j in js {
                    let k = if j > blo {
                        j2len.get(&(j - 1)).copied().unwrap_or(0) + 1
                    } else {
                        1
                    };
                    new_j2len.insert(j, k);
                    if k > best_size {
                        best_i = i + 1 - k;
                        best_j = j + 1 - k;
                        best_size = k;
                    }
                }
            }
            j2len = new_j2len;
        }
        (best_i, best_j, best_size)
    }

    let mut queue = vec![(0usize, a.len(), 0usize, b.len())];
    let mut matching = Vec::new();
    while let Some((alo, ahi, blo, bhi)) = queue.pop() {
        let (i, j, k) = find_longest_match(&a, &b, alo, ahi, blo, bhi);
        if k > 0 {
            matching.push((i, j, k));
            if alo < i && blo < j {
                queue.push((alo, i, blo, j));
            }
            if i + k < ahi && j + k < bhi {
                queue.push((i + k, ahi, j + k, bhi));
            }
        }
    }
    matching.sort();
    // Collapse adjacent matching blocks
    let mut non_adjacent = Vec::new();
    let (mut i1, mut j1, mut k1) = (0usize, 0usize, 0usize);
    for (i2, j2, k2) in matching {
        if i1 + k1 == i2 && j1 + k1 == j2 {
            k1 += k2;
        } else {
            if k1 > 0 {
                non_adjacent.push((i1, j1, k1));
            }
            i1 = i2;
            j1 = j2;
            k1 = k2;
        }
    }
    if k1 > 0 {
        non_adjacent.push((i1, j1, k1));
    }
    non_adjacent.push((a.len(), b.len(), 0));

    let mut ops = Vec::new();
    let (mut ai, mut bj) = (0usize, 0usize);
    for (i, j, size) in non_adjacent {
        if ai < i && bj < j {
            ops.push(OpCode {
                tag: OpTag::Replace,
                i1: ai,
                i2: i,
                j1: bj,
                j2: j,
            });
        } else if ai < i {
            ops.push(OpCode {
                tag: OpTag::Delete,
                i1: ai,
                i2: i,
                j1: bj,
                j2: j,
            });
        } else if bj < j {
            ops.push(OpCode {
                tag: OpTag::Insert,
                i1: ai,
                i2: i,
                j1: bj,
                j2: j,
            });
        }
        ai = i + size;
        bj = j + size;
        if size > 0 {
            ops.push(OpCode {
                tag: OpTag::Equal,
                i1: i,
                i2: ai,
                j1: j,
                j2: bj,
            });
        }
    }
    (a, b, ops)
}

fn merge_opcodes(a: &[String], b: &[String], ops: &[OpCode], take_new: &HashSet<usize>) -> Vec<u8> {
    let mut out = String::new();
    for (idx, op) in ops.iter().enumerate() {
        if op.tag != OpTag::Equal && take_new.contains(&idx) {
            for line in &b[op.j1..op.j2] {
                out.push_str(line);
            }
        } else {
            for line in &a[op.i1..op.i2] {
                out.push_str(line);
            }
        }
    }
    out.into_bytes()
}

fn make_change(
    item: &str,
    kind: &str,
    old: &[String],
    new: &[String],
    seen: &mut HashMap<Vec<String>, usize>,
    context: Option<(&str, &str)>,
    block: Option<usize>,
) -> Value {
    let old_joined = old.concat();
    let new_joined = new.concat();
    let mut key = vec![item.to_string(), old_joined, new_joined];
    if let Some((before, after)) = context {
        key.push(before.to_string());
        key.push(after.to_string());
    }
    let nth = seen.get(&key).copied().unwrap_or(0);
    seen.insert(key.clone(), nth + 1);
    key.push(nth.to_string());
    let cid = sha256_hex(key.join("\0").as_bytes())[..8].to_string();

    let added: Vec<String> = new
        .iter()
        .map(|l| clean_text(l.trim_end_matches(&['\r', '\n'][..])))
        .collect();
    let removed: Vec<String> = old
        .iter()
        .map(|l| clean_text(l.trim_end_matches(&['\r', '\n'][..])))
        .collect();
    let summary = added
        .iter()
        .find(|l| !l.trim().is_empty())
        .map(|l| l.trim().to_string())
        .or_else(|| {
            removed
                .iter()
                .find(|l| !l.trim().is_empty())
                .map(|l| format!("removed: {}", l.trim()))
        })
        .unwrap_or_default();
    let summary_capped: String = summary.chars().take(120).collect();

    let mut diff = Vec::with_capacity(removed.len() + added.len());
    for l in &removed {
        diff.push(format!("- {l}"));
    }
    for l in &added {
        diff.push(format!("+ {l}"));
    }
    let mut obj = json!({
        "id": cid,
        "item": item,
        "kind": kind,
        "added": new.len(),
        "removed": old.len(),
        "summary": summary_capped,
        "diff": diff,
    });
    if let Some(b) = block {
        obj.as_object_mut().expect("checked invariant").insert("block".into(), json!(b));
    }
    obj
}

fn item_changes(
    item: &str,
    new: Option<&[u8]>,
    is_approved: bool,
    old: Option<&[u8]>,
    seen: &mut HashMap<Vec<String>, usize>,
) -> Vec<Value> {
    if !is_approved {
        return match new {
            None => Vec::new(),
            Some(b) => vec![make_change(item, "new", &[], &seg_lines(Some(b)), seen, None, None)],
        };
    }
    let Some(new_bytes) = new else {
        let mut old_seg = seg_lines(old);
        if old_seg.is_empty() {
            old_seg.push("<approved copy missing>\n".to_string());
        }
        return vec![make_change(item, "removed", &old_seg, &[], seen, None, None)];
    };
    let old_text = old.and_then(|b| std::str::from_utf8(b).ok());
    let new_text = std::str::from_utf8(new_bytes).ok();
    let (Some(ot), Some(nt)) = (old_text, new_text) else {
        let mut old_seg = seg_lines(old);
        if old_seg.is_empty() {
            old_seg.push("<approved copy missing>\n".to_string());
        }
        return vec![make_change(
            item,
            "changed",
            &old_seg,
            &seg_lines(Some(new_bytes)),
            seen,
            None,
            None,
        )];
    };
    let (a, b, ops) = compute_opcodes(ot, nt);
    let mut out = Vec::new();
    for (idx, op) in ops.iter().enumerate() {
        if op.tag != OpTag::Equal {
            let ctx_before = if op.i1 > 0 { a[op.i1 - 1].as_str() } else { "" };
            let ctx_after = if op.i2 < a.len() { a[op.i2].as_str() } else { "" };
            out.push(make_change(
                item,
                "changed",
                &a[op.i1..op.i2],
                &b[op.j1..op.j2],
                seen,
                Some((ctx_before, ctx_after)),
                Some(idx),
            ));
        }
    }
    out
}

pub fn load_proposals(root: &Path) -> Vec<Value> {
    let folder = root.join(PROPOSALS_REL);
    let Ok(meta) = fs::symlink_metadata(&folder) else {
        return Vec::new();
    };
    if !meta.is_dir() || meta.file_type().is_symlink() {
        return Vec::new();
    }
    let mut paths: Vec<PathBuf> = fs::read_dir(&folder)
        .ok()
        .into_iter()
        .flatten()
        .flatten()
        .map(|e| e.path())
        .filter(|p| p.extension().and_then(|e| e.to_str()) == Some("json"))
        .collect();
    paths.sort();

    let mut out = Vec::new();
    for path in paths {
        let Ok(raw) = fs::read_to_string(&path) else {
            continue;
        };
        let Ok(mut prop) = serde_json::from_str::<Value>(&raw) else {
            continue;
        };
        let ok_prop = prop
            .as_object()
            .is_some_and(|o| {
                o.get("content").is_some_and(Value::is_string)
                    && rule_path_in(root, o.get("item").and_then(Value::as_str).unwrap_or(""))
            });
        if ok_prop {
            if let Some(fname) = path.file_name().and_then(|n| n.to_str()) {
                prop.as_object_mut()
                    .expect("checked invariant")
                    .insert("file".into(), json!(format!("{PROPOSALS_REL}/{fname}")));
                out.push(prop);
            }
        }
    }
    out
}

pub fn pending_changes(
    root: &Path,
    src: &Source,
    ledger: &Value,
    include_memory: bool,
    include_proposals: bool,
) -> Result<Vec<Value>, String> {
    let approved = approved_map(ledger);
    let (current, kept) = load_state(root, src, &approved, include_memory)?;
    let mut seen: HashMap<Vec<String>, usize> = HashMap::new();
    let mut out = Vec::new();

    for (item, new_opt) in &current {
        if let Some(appr_sha) = approved.get(item) {
            if let Some(ref b) = new_opt {
                if &sha256_hex(b) == appr_sha {
                    continue;
                }
            }
        }
        out.extend(item_changes(
            item,
            new_opt.as_deref(),
            approved.contains_key(item),
            kept.get(item).and_then(|v| v.as_deref()),
            &mut seen,
        ));
    }

    if include_proposals {
        for prop in load_proposals(root) {
            let item = prop.get("item").and_then(Value::as_str).unwrap_or("");
            let content = prop.get("content").and_then(Value::as_str).unwrap_or("");
            let old = if approved.contains_key(item) {
                kept.get(item).and_then(|v| v.as_deref())
            } else {
                Some(&b""[..])
            };
            let old_text = old.and_then(|b| std::str::from_utf8(b).ok());
            let (removed, added) = if let Some(ot) = old_text {
                let (a, b, ops) = compute_opcodes(ot, content);
                let mut rem = Vec::new();
                let mut add = Vec::new();
                for op in ops {
                    if op.tag != OpTag::Equal {
                        rem.extend_from_slice(&a[op.i1..op.i2]);
                        add.extend_from_slice(&b[op.j1..op.j2]);
                    }
                }
                (rem, add)
            } else {
                let mut rem = seg_lines(old);
                if rem.is_empty() {
                    rem.push("<approved copy missing>\n".to_string());
                }
                (rem, seg_lines(Some(content.as_bytes())))
            };
            let mut change = make_change(item, "proposal", &removed, &added, &mut seen, None, None);
            let reason = clean_text(prop.get("reason").and_then(Value::as_str).unwrap_or(""));
            let by = clean_text(prop.get("by").and_then(Value::as_str).unwrap_or("agent"));
            let obj = change.as_object_mut().expect("checked invariant");
            obj.insert("reason".into(), json!(reason));
            obj.insert("by".into(), json!(by));
            obj.insert("file".into(), prop.get("file").cloned().unwrap_or(json!("")));
            obj.insert(
                "base_sha256".into(),
                prop.get("base_sha256").cloned().unwrap_or(Value::Null),
            );
            obj.insert("content".into(), json!(content));
            if let Some(pid) = prop.get("id").and_then(Value::as_str).filter(|s| !s.is_empty()) {
                obj.insert("id".into(), json!(clean_text(pid)));
            }
            if !reason.is_empty() {
                let sum: String = reason.chars().take(120).collect();
                obj.insert("summary".into(), json!(sum));
            }
            out.push(change);
        }
    }
    Ok(out)
}

fn select_changes(changes: &[Value], ids: &[String], select_all: bool) -> Result<Vec<Value>, String> {
    if select_all {
        return Ok(changes.to_vec());
    }
    let mut chosen = Vec::new();
    let mut chosen_ids = HashSet::new();
    let mut missing = Vec::new();
    for raw in ids {
        let mut hits: Vec<&Value> = changes
            .iter()
            .filter(|c| c.get("id").and_then(Value::as_str) == Some(raw.as_str()))
            .collect();
        if hits.is_empty() && raw.len() >= 4 {
            hits = changes
                .iter()
                .filter(|c| {
                    c.get("id")
                        .and_then(Value::as_str)
                        .is_some_and(|id| id.starts_with(raw.as_str()))
                })
                .collect();
        }
        if hits.len() != 1 {
            missing.push(raw.clone());
        } else {
            let cid = hits[0].get("id").and_then(Value::as_str).unwrap_or("").to_string();
            if chosen_ids.insert(cid) {
                chosen.push(hits[0].clone());
            }
        }
    }
    if !missing.is_empty() {
        return Err(format!(
            "no single pending change matches {}; run `review` for the current ids",
            missing.join(", ")
        ));
    }
    if chosen.is_empty() {
        return Err("name the change ids to decide, or pass --all".to_string());
    }
    Ok(chosen)
}

fn approve_bytes(
    root: &Path,
    ledger: &mut Value,
    item: &str,
    data: &[u8],
    is_link: bool,
) -> Result<(), String> {
    let sha = sha256_hex(data);
    let blob = format!("{APPROVED_REL}/{sha}");
    let existing = safe_target(root, &blob, false)?;
    let big = is_user_root(root) && data.len() > USER_BLOB_MAX;
    let already_ok = existing.is_file()
        && fs::read(&existing)
            .ok()
            .map(eol_norm)
            .is_some_and(|b| sha256_hex(&b) == sha);
    if !big && !already_ok {
        safe_write(root, &blob, data)?;
    }
    ledger["approved"]
        .as_object_mut()
        .expect("checked invariant")
        .insert(item.to_string(), json!(sha));
    let mut links = ledger_links_set(ledger);
    if is_link {
        links.insert(item.to_string());
    } else {
        links.remove(item);
    }
    if links.is_empty() {
        ledger.as_object_mut().expect("checked invariant").remove("links");
    } else {
        ledger
            .as_object_mut()
            .expect("checked invariant")
            .insert("links".into(), json!(links.into_iter().collect::<Vec<_>>()));
    }
    Ok(())
}

fn forget_item(ledger: &mut Value, item: &str) {
    if let Some(appr) = ledger.get_mut("approved").and_then(Value::as_object_mut) {
        appr.remove(item);
    }
    let mut links = ledger_links_set(ledger);
    links.remove(item);
    if links.is_empty() {
        ledger.as_object_mut().expect("checked invariant").remove("links");
    } else {
        ledger
            .as_object_mut()
            .expect("checked invariant")
            .insert("links".into(), json!(links.into_iter().collect::<Vec<_>>()));
    }
}

fn save_ledger(root: &Path, ledger: &mut Value) -> Result<(), String> {
    let folder = safe_target(root, APPROVED_REL, false)?;
    let obj = ledger.as_object_mut().expect("checked invariant");
    obj.insert("version".into(), json!(LEDGER_VERSION));
    obj.remove("owner");
    obj.remove("signature");
    let encoded = format!("{}\n", serde_json::to_string_pretty(ledger).expect("valid json"));
    safe_write(root, LEDGER_REL, encoded.as_bytes())?;
    let keep: HashSet<String> = approved_map(ledger).into_values().collect();
    if folder.is_dir() {
        if let Ok(entries) = fs::read_dir(&folder) {
            for entry in entries.flatten() {
                let p = entry.path();
                let name = entry.file_name().to_string_lossy().to_string();
                let ok_del = !keep.contains(&name)
                    && fs::symlink_metadata(&p)
                        .map(|m| m.is_file() && !m.file_type().is_symlink())
                        .unwrap_or(false);
                if ok_del {
                    let _ = fs::remove_file(&p);
                }
            }
        }
    }
    Ok(())
}

fn is_item_link(root: &Path, item: &str) -> bool {
    !item.starts_with(MEMORY_PREFIX)
        && fs::symlink_metadata(root.join(item))
            .map(|m| m.file_type().is_symlink())
            .unwrap_or(false)
}

fn make_history_entry(at: &str, action: &str, change: &Value) -> Value {
    let mut entry = json!({
        "at": at,
        "action": action,
        "item": change["item"],
        "change": change["id"],
        "kind": change["kind"],
        "added": change["added"],
        "removed": change["removed"],
        "summary": change["summary"],
    });
    if change.get("kind").and_then(Value::as_str) == Some("proposal") {
        let obj = entry.as_object_mut().expect("checked invariant");
        obj.insert("reason".into(), change["reason"].clone());
        obj.insert("by".into(), change["by"].clone());
    }
    entry
}

fn decide_item(
    root: &Path,
    ledger: &mut Value,
    item: &str,
    group: &[Value],
    current: &BTreeMap<String, Option<Vec<u8>>>,
    kept: &BTreeMap<String, Option<Vec<u8>>>,
    approve: bool,
) -> Result<(), String> {
    let drift: Vec<&Value> = group
        .iter()
        .filter(|c| c.get("kind").and_then(Value::as_str) != Some("proposal"))
        .collect();
    if !drift.is_empty() {
        let new = current.get(item).and_then(|v| v.as_deref());
        let old = kept.get(item).and_then(|v| v.as_deref());
        let was_link = ledger_links_set(ledger).contains(item);
        let blocks: HashSet<usize> = if was_link || is_item_link(root, item) {
            HashSet::new()
        } else {
            drift
                .iter()
                .filter_map(|c| c.get("block").and_then(Value::as_u64).map(|b| b as usize))
                .collect()
        };
        if !blocks.is_empty() {
            let old_s = old
                .and_then(|b| std::str::from_utf8(b).ok())
                .unwrap_or("");
            let new_s = new
                .and_then(|b| std::str::from_utf8(b).ok())
                .unwrap_or("");
            let (a, b, ops) = compute_opcodes(old_s, new_s);
            let changed: HashSet<usize> = ops
                .iter()
                .enumerate()
                .filter(|(_, op)| op.tag != OpTag::Equal)
                .map(|(i, _)| i)
                .collect();
            if approve {
                let merged = merge_opcodes(&a, &b, &ops, &blocks);
                approve_bytes(root, ledger, item, &merged, false)?;
            } else {
                let keep_blocks: HashSet<usize> = changed.difference(&blocks).copied().collect();
                let merged = merge_opcodes(&a, &b, &ops, &keep_blocks);
                write_item(root, item, Some(&merged), false)?;
            }
        } else if approve {
            if let Some(new_bytes) = new {
                approve_bytes(root, ledger, item, new_bytes, is_item_link(root, item))?;
            } else {
                forget_item(ledger, item);
            }
        } else {
            let is_appr = ledger
                .get("approved")
                .and_then(Value::as_object)
                .is_some_and(|m| m.contains_key(item));
            if is_appr && old.is_none() {
                if is_user_root(root) {
                    return Err(format!(
                        "{item} was approved by hash only (user files over {} MB keep no copy), so it cannot be restored here; restore it yourself or approve the new version",
                        USER_BLOB_MAX >> 20
                    ));
                }
                return Err(format!(
                    "the approved copy of {item} is missing, so it cannot be restored"
                ));
            }
            write_item(root, item, old, was_link)?;
        }
    }
    for prop in group
        .iter()
        .filter(|c| c.get("kind").and_then(Value::as_str) == Some("proposal"))
    {
        if approve {
            let content = prop.get("content").and_then(Value::as_str).unwrap_or("");
            write_item(root, item, Some(content.as_bytes()), false)?;
            approve_bytes(root, ledger, item, content.as_bytes(), false)?;
        }
        if let Some(file) = prop.get("file").and_then(Value::as_str) {
            safe_unlink(root, file)?;
        }
    }
    Ok(())
}

pub fn decide(
    root: &Path,
    ids: &[String],
    approve: bool,
    select_all: bool,
) -> Result<Vec<Value>, String> {
    let mut ledger = require_ledger(root)?;
    let src = Source::new(root, SourceMode::Work);
    let changes = pending_changes(root, &src, &ledger, true, true)?;
    let chosen = select_changes(&changes, ids, select_all)?;
    let appr = approved_map(&ledger);
    let (current, kept) = load_state(root, &src, &appr, true)?;
    if approve {
        let mut prop_items = HashSet::new();
        for c in &chosen {
            if c.get("kind").and_then(Value::as_str) == Some("proposal") {
                let item = c.get("item").and_then(Value::as_str).unwrap_or("");
                if !prop_items.insert(item.to_string()) {
                    return Err(format!("approve one proposal for {item} at a time"));
                }
                let live_sha = current
                    .get(item)
                    .and_then(|v| v.as_deref())
                    .map(sha256_hex);
                let base_sha = c.get("base_sha256").and_then(Value::as_str).map(String::from);
                if live_sha != base_sha {
                    let id = c.get("id").and_then(Value::as_str).unwrap_or("");
                    return Err(format!(
                        "{item} changed after proposal {id} was made; reject it and propose again"
                    ));
                }
            }
        }
    }

    let mut by_item: BTreeMap<String, Vec<Value>> = BTreeMap::new();
    for c in &chosen {
        let item = c.get("item").and_then(Value::as_str).unwrap_or("").to_string();
        by_item.entry(item).or_default().push(c.clone());
    }
    let at = now_iso8601();
    let act = if approve { "approve" } else { "reject" };
    for (item, group) in &by_item {
        decide_item(root, &mut ledger, item, group, &current, &kept, approve)?;
        let hist = ledger["history"].as_array_mut().expect("checked invariant");
        for c in group {
            hist.push(make_history_entry(&at, act, c));
        }
    }
    save_ledger(root, &mut ledger)?;
    Ok(chosen)
}

pub fn registered_repos() -> Vec<PathBuf> {
    let reg_path = user_home().join(REGISTRY_REL);
    let Ok(raw) = fs::read_to_string(&reg_path) else {
        return Vec::new();
    };
    let Ok(data) = serde_json::from_str::<Value>(&raw) else {
        return Vec::new();
    };
    data.get("repos")
        .and_then(Value::as_array)
        .map(|a| {
            a.iter()
                .filter_map(Value::as_str)
                .map(PathBuf::from)
                .collect()
        })
        .unwrap_or_default()
}

pub fn register_repo(root: &Path) {
    let mut repos: BTreeSet<String> = registered_repos()
        .into_iter()
        .filter(|p| p.is_dir())
        .map(|p| p.to_string_lossy().into_owned())
        .collect();
    repos.insert(real_path(root).to_string_lossy().into_owned());
    let body = format!(
        "{}\n",
        serde_json::to_string_pretty(&json!({"repos": repos.into_iter().collect::<Vec<_>>()}))
            .expect("valid json")
    );
    let _ = safe_write(&user_home(), REGISTRY_REL, body.as_bytes());
}

pub fn init_ledger(root: &Path, accept_current: bool) -> Result<Value, String> {
    let src = Source::new(root, SourceMode::Work);
    if src.read(LEDGER_REL).is_some() {
        return Err("rule approval is already on here".to_string());
    }
    let links = untracked_links(&src);
    if !links.is_empty() {
        let listed: Vec<String> = links.iter().map(|(r, t)| format!("{r} -> {t}")).collect();
        return Err(format!(
            "these rule symlinks point at files that are not rule paths, so their content could change unseen: {}. Replace each link with the real file (or link it to a rule path), then run init again.",
            listed.join(", ")
        ));
    }
    let mut ledger = json!({
        "version": LEDGER_VERSION,
        "approved": {},
        "history": [],
    });
    let empty_appr = BTreeMap::new();
    let (current, _) = load_state(root, &src, &empty_appr, true)?;
    if accept_current {
        for (item, data_opt) in current {
            if let Some(data) = data_opt {
                approve_bytes(root, &mut ledger, &item, &data, is_item_link(root, &item))?;
            }
        }
    }
    let items: Vec<String> = approved_map(&ledger).into_keys().collect();
    ledger["history"].as_array_mut().expect("checked invariant").push(json!({
        "at": now_iso8601(),
        "action": "init",
        "items": items,
    }));
    save_ledger(root, &mut ledger)?;
    if !is_user_root(root) {
        register_repo(root);
    }
    Ok(ledger)
}

pub fn propose(
    root: &Path,
    item: &str,
    content: &[u8],
    reason: &str,
    by: &str,
) -> Result<Value, String> {
    let rel = norm_rel(item);
    if !rule_path_in(root, &rel) {
        return Err(format!(
            "{rel} is not an agent rule file (see rule-paths.json), so it needs no approval"
        ));
    }
    let src = Source::new(root, SourceMode::Work);
    if src.read(LEDGER_REL).is_none() {
        return Err("rule approval is off here, so there is nothing to propose to".to_string());
    }
    let text = std::str::from_utf8(content).map_err(|_| "a proposal must be UTF-8 text".to_string())?;
    if reason.trim().is_empty() {
        return Err("say why the rule is needed with --reason".to_string());
    }
    let live = src.read(&rel);
    let pid = format!("p{}", &sha256_hex(format!("{rel}\0{text}").as_bytes())[..7]);
    let by_clean = clean_text(if by.trim().is_empty() { "agent" } else { by.trim() });
    let prop = json!({
        "id": pid,
        "item": rel,
        "base_sha256": live.as_deref().map(sha256_hex),
        "content": text,
        "reason": clean_text(reason.trim()),
        "by": by_clean,
        "proposed_at": now_iso8601(),
    });
    let body = format!("{}\n", serde_json::to_string_pretty(&prop).expect("valid json"));
    safe_write(root, &format!("{PROPOSALS_REL}/{pid}.json"), body.as_bytes())?;
    Ok(prop)
}

fn finding(severity: &str, rule: &str, file: &str, message: &str, fix: &str) -> Value {
    json!({
        "severity": severity,
        "rule": rule,
        "file": clean_text(file),
        "line": 1,
        "message": clean_text(message),
        "fix": fix,
    })
}

pub fn check(root: &Path, staged: bool, base: Option<&str>) -> Value {
    let root = project_root(root);
    let src = Source::new(
        &root,
        if staged {
            SourceMode::Index
        } else {
            SourceMode::Work
        },
    );
    let mut findings = Vec::new();
    if let Some(b) = base {
        if !git_resolves(&root, b) {
            findings.push(finding(
                "P0",
                "rules-base-missing",
                LEDGER_REL,
                &format!("The base `{b}` does not resolve, so the ledger cannot be checked against it."),
                "Fetch the base branch (`git fetch origin`) or pass a commit that exists.",
            ));
        }
    }
    let base_list = match base {
        Some(b) => vec![b.to_string()],
        None => trust_bases(&root),
    };
    let committed = committed_ledgers(&root, &base_list);
    let raw = src.read(LEDGER_REL);

    let finish = |enabled: bool, findings: Vec<Value>| {
        let blocking = findings.iter().any(|f| {
            matches!(
                f.get("severity").and_then(Value::as_str),
                Some("P0" | "P1")
            )
        });
        json!({
            "enabled": enabled,
            "ok": !blocking,
            "root": root.to_string_lossy(),
            "findings": findings,
        })
    };

    let Some(raw_bytes) = raw else {
        for (label, c_raw) in &committed {
            if c_raw.is_some() {
                let short: String = label.chars().take(12).collect();
                findings.push(finding(
                    "P0",
                    "rules-ledger-removed",
                    LEDGER_REL,
                    &format!("The rule ledger exists at {short} but is gone now."),
                    &format!("Restore it: `git checkout {label} -- {STORE_REL}`."),
                ));
                break;
            }
        }
        let enabled = !findings.is_empty();
        return finish(enabled, findings);
    };

    let restore = format!("Restore it: `git checkout HEAD -- {STORE_REL}`.");
    if let Err(exc) = safe_target(&root, APPROVED_REL, false) {
        findings.push(finding("P0", "rules-store-symlink", STORE_REL, &exc, &restore));
        return finish(true, findings);
    }
    let ledger = match parse_ledger(&raw_bytes) {
        Ok(l) => l,
        Err(exc) => {
            findings.push(finding("P0", "rules-ledger-malformed", LEDGER_REL, &exc, &restore));
            return finish(true, findings);
        }
    };
    for (label, c_raw) in &committed {
        let short: String = label.chars().take(12).collect();
        if let Some((rule, msg)) = trust_problem(&ledger, c_raw.as_deref(), &short) {
            findings.push(finding("P0", rule, LEDGER_REL, &msg, &restore));
            break;
        }
    }
    let appr: BTreeMap<String, String> = approved_map(&ledger)
        .into_iter()
        .filter(|(k, _)| !(staged && k.starts_with(MEMORY_PREFIX)))
        .collect();
    let (_, kept) = match load_state(&root, &src, &appr, false) {
        Ok(v) => v,
        Err(exc) => {
            findings.push(finding(
                "P1",
                "rules-memory-db-error",
                ".scratch/deepmode-memory.db",
                &exc,
                "Retry after the memory database lock clears or inspect `.scratch/deepmode-memory.db`.",
            ));
            return finish(true, findings);
        }
    };
    for (item, sha) in &appr {
        if !item.starts_with(MEMORY_PREFIX) && kept.get(item).and_then(|v| v.as_ref()).is_none() {
            findings.push(finding(
                "P0",
                "rules-snapshot-missing",
                &format!("{APPROVED_REL}/{sha}"),
                &format!("The approved copy of `{item}` is missing or altered."),
                &restore,
            ));
        }
    }
    for (rel, target) in untracked_links(&src) {
        findings.push(finding(
            "P1",
            "rules-symlink-untracked",
            &rel,
            &format!("`{rel}` links to `{target}`, which is not a rule path, so its content is never approved."),
            "Replace the link with the real file, or link it to a rule path.",
        ));
    }
    let review = "Owner: `deepmodebot rules review`, then `deepmodebot rules approve <id>` or `reject <id>`.";
    match pending_changes(&root, &src, &ledger, !staged, !staged) {
        Ok(changes) => {
            for ch in changes {
                let cid = ch["id"].as_str().unwrap_or("");
                let kind = ch["kind"].as_str().unwrap_or("");
                let added = ch["added"].as_u64().unwrap_or(0);
                let removed = ch["removed"].as_u64().unwrap_or(0);
                let sum = ch["summary"].as_str().unwrap_or("");
                let item = ch["item"].as_str().unwrap_or("");
                let label = format!("[{cid}] ({kind}, +{added} -{removed}) \"{sum}\"");
                if kind == "proposal" {
                    findings.push(finding(
                        "P2",
                        "rules-proposal-pending",
                        item,
                        &format!("Rule proposal {label} waits for the owner."),
                        review,
                    ));
                } else if item.starts_with(MEMORY_PREFIX) {
                    findings.push(finding(
                        "P2",
                        "rules-memory-pending",
                        item,
                        &format!("Unapproved memory convention {label} is hidden from recall."),
                        review,
                    ));
                } else {
                    findings.push(finding(
                        "P1",
                        "rules-unapproved",
                        item,
                        &format!("Unapproved rule change {label}"),
                        &format!("{review} Agents never edit rule files; they run `dmb rules propose`."),
                    ));
                }
            }
        }
        Err(exc) => {
            findings.push(finding(
                "P1",
                "rules-memory-db-error",
                ".scratch/deepmode-memory.db",
                &exc,
                "Retry after the memory database lock clears or inspect `.scratch/deepmode-memory.db`.",
            ));
        }
    }
    finish(true, findings)
}

fn resolve_git_dirs_pure_fs(git_root: &Path) -> Option<(PathBuf, PathBuf)> {
    let dot_git = git_root.join(".git");
    let meta = fs::metadata(&dot_git).ok()?;
    if meta.is_dir() {
        return Some((dot_git.clone(), dot_git));
    }
    if !meta.is_file() {
        return None;
    }
    let txt = fs::read_to_string(&dot_git).ok()?;
    let rest = txt.lines().find_map(|l| {
        let t = l.trim();
        t.strip_prefix("gitdir:")
            .or_else(|| t.strip_prefix("GITDIR:"))
            .map(|r| r.trim())
    })?;
    let gd_raw = Path::new(rest);
    let gitdir = if gd_raw.is_absolute() {
        real_path(gd_raw)
    } else {
        real_path(&git_root.join(gd_raw))
    };
    let commondir = fs::read_to_string(gitdir.join("commondir"))
        .ok()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .map(|s| {
            let p = Path::new(&s);
            if p.is_absolute() {
                real_path(p)
            } else {
                real_path(&gitdir.join(p))
            }
        })
        .unwrap_or_else(|| gitdir.clone());
    Some((gitdir, commondir))
}

fn read_git_ref_oid_pure_fs(gitdir: &Path, commondir: &Path, ref_name: &str) -> Option<String> {
    for base in [gitdir, commondir] {
        let p = base.join(ref_name);
        if let Ok(txt) = fs::read_to_string(&p) {
            let t = txt.trim();
            if !t.is_empty() {
                return Some(t.to_string());
            }
        }
    }
    if let Ok(packed) = fs::read_to_string(commondir.join("packed-refs")) {
        for line in packed.lines() {
            let t = line.trim();
            if t.is_empty() || t.starts_with('#') || t.starts_with('^') {
                continue;
            }
            if let Some((oid, rname)) = t.split_once(' ') {
                if rname.trim() == ref_name {
                    return Some(oid.trim().to_string());
                }
            }
        }
    }
    None
}

fn pure_fs_committed_refs(git_root: &Path) -> Vec<(String, String)> {
    let Some((gitdir, commondir)) = resolve_git_dirs_pure_fs(git_root) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    if let Ok(head_txt) = fs::read_to_string(gitdir.join("HEAD")) {
        let ht = head_txt.trim();
        if let Some(ref_name) = ht.strip_prefix("ref:") {
            if let Some(oid) = read_git_ref_oid_pure_fs(&gitdir, &commondir, ref_name.trim()) {
                out.push(("HEAD".to_string(), oid));
            }
        } else if !ht.is_empty() {
            out.push(("HEAD".to_string(), ht.to_string()));
        }
    }
    for remote_ref in [
        "refs/remotes/origin/main",
        "refs/remotes/origin/master",
    ] {
        if let Some(oid) = read_git_ref_oid_pure_fs(&gitdir, &commondir, remote_ref) {
            if !out.iter().any(|(_, existing)| existing == &oid) {
                out.push((remote_ref.to_string(), oid));
            }
        }
    }
    out
}

pub fn ledger_enabled(root: &Path) -> bool {
    let resolved = real_path(root);
    if fs::symlink_metadata(resolved.join(LEDGER_REL)).is_ok() {
        return true;
    }
    if is_user_root(&resolved) {
        return false;
    }
    // Pure-FS ancestor walk up to git root (never crosses into user home dir).
    let home_key = norm_compare_key(&user_home());
    let git_roots = dmb_core::paths::git_project_roots(&resolved);
    let stop_key = git_roots
        .as_ref()
        .and_then(|v| v.first())
        .map(|r| norm_compare_key(r));
    let mut cur = resolved.clone();
    loop {
        let cur_key = norm_compare_key(&cur);
        if cur_key != home_key && fs::symlink_metadata(cur.join(LEDGER_REL)).is_ok() {
            return true;
        }
        if stop_key.as_deref() == Some(cur_key.as_str()) {
            break;
        }
        if !cur.pop() {
            break;
        }
    }
    let Some(roots) = git_roots else {
        return false;
    };
    for r in &roots {
        if norm_compare_key(r) != home_key && fs::symlink_metadata(r.join(LEDGER_REL)).is_ok() {
            return true;
        }
    }
    let git_root = &roots[0];
    let refs = pure_fs_committed_refs(git_root);
    if refs.is_empty() {
        return false;
    }
    let sig: String = refs
        .iter()
        .map(|(r, o)| format!("{r}={o}"))
        .collect::<Vec<_>>()
        .join(";");
    let cache_key = (norm_compare_key(git_root), sig);
    static COMMITTED_CACHE: OnceLock<Mutex<HashMap<(String, String), bool>>> = OnceLock::new();
    let cache = COMMITTED_CACHE.get_or_init(|| Mutex::new(HashMap::new()));
    if let Ok(guard) = cache.lock() {
        if let Some(&cached) = guard.get(&cache_key) {
            return cached;
        }
    }
    let mut found = false;
    for (ref_name, _) in &refs {
        let spec = format!("{ref_name}:{LEDGER_REL}");
        if matches!(git_raw(git_root, &["cat-file", "-e", &spec], None), Some((0, _))) {
            found = true;
            break;
        }
    }
    if let Ok(mut guard) = cache.lock() {
        if guard.len() >= 256 {
            guard.clear();
        }
        guard.insert(cache_key, found);
    }
    found
}

/// A Windows UNC path (`\\host\share`, `//host/share`) on another machine. Every filesystem probe
/// of one waits on an SMB connection to that host (21s for github.com, which tokens like the tail
/// of `https://github.com/x` produce), so the guard skips them: guarded rule files live in local
/// repos or on the share holding `cwd`. This machine's own names stay checked.
fn remote_unc(cwd: &Path, raw: &str) -> bool {
    if !cfg!(windows) {
        return false;
    }
    let path = raw.replace('\\', "/");
    let Some(host) = path.strip_prefix("//").and_then(|rest| rest.split('/').next()) else {
        return false;
    };
    let local = ["", ".", "?", "localhost", "127.0.0.1", "[::1]"];
    if local.iter().any(|l| host.eq_ignore_ascii_case(l))
        || env::var("COMPUTERNAME").is_ok_and(|name| host.eq_ignore_ascii_case(&name))
    {
        return false;
    }
    let cwd = cwd.to_string_lossy().replace('\\', "/");
    let cwd_host = cwd.strip_prefix("//?/UNC/").or_else(|| cwd.strip_prefix("//")).and_then(|rest| rest.split('/').next());
    !cwd_host.is_some_and(|h| h.eq_ignore_ascii_case(host))
}

fn owning_root(full: &Path) -> Option<PathBuf> {
    let home_key = norm_compare_key(&user_home());
    let mut cur = if full.is_dir() {
        full.to_path_buf()
    } else {
        full.parent().map(Path::to_path_buf).unwrap_or_else(|| full.to_path_buf())
    };
    loop {
        let is_home = norm_compare_key(&cur) == home_key;
        let repo_ledger = fs::symlink_metadata(cur.join(LEDGER_REL)).is_ok() && !is_home;
        if fs::symlink_metadata(cur.join(".git")).is_ok() || repo_ledger {
            return Some(cur);
        }
        let Some(parent) = cur.parent() else {
            return None;
        };
        if parent == cur {
            return None;
        }
        cur = parent.to_path_buf();
    }
}

fn expand_tilde(raw: &str) -> PathBuf {
    let t = raw.trim();
    if t == "~" {
        return user_home();
    }
    if let Some(rest) = t.strip_prefix("~/").or_else(|| t.strip_prefix("~\\")) {
        return user_home().join(rest);
    }
    PathBuf::from(t)
}

fn rel_between(full: &Path, root: &Path) -> Option<String> {
    let f = lexically_normalize(full);
    let r = lexically_normalize(root);
    if let Ok(rel) = f.strip_prefix(&r) {
        let s = rel.to_string_lossy().replace('\\', "/");
        return Some(if s == "." { String::new() } else { s });
    }
    // Case-insensitive prefix match on Windows/macOS
    let fk = norm_compare_key(&f);
    let rk = norm_compare_key(&r);
    if fk == rk {
        return Some(String::new());
    }
    if let Some(rest) = fk.strip_prefix(&format!("{rk}/")) {
        // Recover original casing from tail length
        let orig = f.to_string_lossy().replace('\\', "/");
        if orig.len() >= rest.len() {
            return Some(orig[orig.len() - rest.len()..].to_string());
        }
        return Some(rest.to_string());
    }
    None
}

fn locations(cwd: &Path, raw: &str, removes: bool) -> Vec<(PathBuf, String)> {
    let trimmed = raw.trim();
    if trimmed.is_empty() || remote_unc(cwd, trimmed) {
        return Vec::new();
    }
    let p = expand_tilde(trimmed);
    let joined = if p.is_absolute() {
        lexically_normalize(&p)
    } else {
        lexically_normalize(&cwd.join(&p))
    };
    let mut variants = Vec::new();
    let mut seen = HashSet::new();
    let push_var = |v: PathBuf, variants: &mut Vec<PathBuf>, seen: &mut HashSet<String>| {
        let k = v.to_string_lossy().to_string();
        if seen.insert(k) {
            variants.push(v);
        }
    };
    push_var(joined.clone(), &mut variants, &mut seen);
    if let (Some(parent), Some(name)) = (joined.parent(), joined.file_name()) {
        push_var(real_path(parent).join(name), &mut variants, &mut seen);
    }
    if !removes {
        push_var(real_path(&joined), &mut variants, &mut seen);
    }

    let home = user_home();
    let user_on = fs::symlink_metadata(home.join(LEDGER_REL)).is_ok();
    let mut out = Vec::new();
    for full in variants {
        if let Some(root) = owning_root(&full) {
            if let Some(rel) = rel_between(&full, &root) {
                if rel != ".." && !rel.starts_with("../") {
                    out.push((root, rel));
                }
            }
        }
        if user_on {
            if let Some(rel) = rel_between(&full, &home) {
                if rel != ".." && !rel.starts_with("../") {
                    out.push((home.clone(), rel));
                }
            }
        }
    }
    out
}

fn rule_reason(rel: &str) -> String {
    let c = clean_text(rel);
    format!(
        "deepmodebot rule approval: `{c}` is an agent rule file, and only the project owner approves rule changes. Write your draft under .scratch/, run `dmb rules propose --item {c} --file <draft> --reason \"<why>\"`, and tell the owner to review it with `deepmodebot rules review`."
    )
}

fn user_reason(rel: &str) -> String {
    let c = clean_text(rel);
    format!(
        "deepmodebot rule approval: `~/{c}` is a user-level agent rule (it loads into every agent session), and only the owner approves those. Write your draft under .scratch/, run `dmb rules propose --user --item {c} --file <draft> --reason \"<why>\"`, and tell the owner to review it with `deepmodebot rules review --user`."
    )
}

fn scope_reason(root: &Path, rel: &str) -> String {
    if is_user_root(root) {
        user_reason(rel)
    } else {
        rule_reason(rel)
    }
}

fn owner_reason(sub: &str) -> String {
    format!(
        "deepmodebot rule approval: `rules {sub}` is owner-only. Ask the owner to run `deepmodebot rules {sub}` in their own terminal."
    )
}

fn path_reason(root: &Path, rel: &str) -> Option<String> {
    if is_store_path(rel) {
        return Some(STORE_REASON.to_string());
    }
    if rule_path_in(root, rel) {
        Some(scope_reason(root, rel))
    } else {
        None
    }
}

fn dir_has_rules(root: &Path, rel: &str) -> bool {
    let trimmed = rel.trim_matches('/');
    let prefix = if trimmed.is_empty() {
        String::new()
    } else {
        format!("{}/", trimmed.to_ascii_lowercase())
    };
    if prefix.is_empty() || format!("{STORE_REL}/").starts_with(&prefix) {
        return true;
    }
    rule_files(&Source::new(root, SourceMode::Work))
        .iter()
        .any(|p| p.to_ascii_lowercase().starts_with(&prefix))
}

fn literal_reason(cwd: &Path, raw: &str, removes: bool) -> Option<String> {
    for (root, rel) in locations(cwd, raw, removes) {
        let reason = if rel.is_empty() {
            None
        } else {
            path_reason(&root, &rel)
        };
        if reason.is_none() && removes {
            let full = root.join(&rel);
            let is_real_dir = fs::symlink_metadata(&full)
                .map(|m| m.is_dir() && !m.file_type().is_symlink())
                .unwrap_or(false);
            if is_real_dir && ledger_enabled(&root) && dir_has_rules(&root, &rel) {
                let pref = format!("{}/", rel.to_ascii_lowercase().trim_matches('/'));
                if format!("{STORE_REL}/").starts_with(&pref) {
                    return Some(STORE_REASON.to_string());
                }
                return Some(scope_reason(&root, if rel.is_empty() { "." } else { &rel }));
            }
        }
        if let Some(r) = reason {
            if ledger_enabled(&root) {
                return Some(r);
            }
        }
    }
    None
}

fn expand_simple_glob(cwd: &Path, pattern: &str) -> Vec<PathBuf> {
    let expanded = expand_tilde(pattern);
    let full = if expanded.is_absolute() {
        expanded
    } else {
        cwd.join(expanded)
    };
    let full_s = full.to_string_lossy().replace('\\', "/");
    // Find base directory before first wildcard segment
    let segs: Vec<&str> = full_s.split('/').collect();
    let first_wild = segs
        .iter()
        .position(|s| s.contains('*') || s.contains('?') || s.contains('['))
        .unwrap_or(segs.len());
    let base_str = if first_wild == 0 {
        ".".to_string()
    } else {
        segs[..first_wild].join("/")
    };
    let base_dir = PathBuf::from(if base_str.is_empty() { "/" } else { &base_str });
    if !base_dir.is_dir() {
        return Vec::new();
    }
    let mut matches = Vec::new();
    let max_depth = segs.len().saturating_sub(first_wild).max(1);
    let mut stack = vec![(base_dir, 0usize)];
    while let Some((dir, depth)) = stack.pop() {
        if matches.len() >= 500 || depth > max_depth + 1 {
            continue;
        }
        let Ok(entries) = fs::read_dir(&dir) else {
            continue;
        };
        for entry in entries.flatten() {
            let p = entry.path();
            let ps = p.to_string_lossy().replace('\\', "/");
            if glob_match(&full_s, &ps) {
                matches.push(p.clone());
                if matches.len() >= 500 {
                    break;
                }
            }
            if entry.file_type().map(|ft| ft.is_dir()).unwrap_or(false) && depth + 1 < max_depth {
                stack.push((p, depth + 1));
            }
        }
    }
    matches.sort();
    matches
}

fn is_guarded_glob_target(cwd: &Path, token: &str, removes: bool) -> bool {
    if let Some(root) = owning_root(cwd) {
        if ledger_enabled(&root) {
            return true;
        }
    }
    locations(cwd, token, removes)
        .iter()
        .any(|(root, _)| ledger_enabled(root))
}

fn token_reason(cwd: &Path, token: &str, removes: bool, expand: bool) -> Option<String> {
    if remote_unc(cwd, token.trim()) {
        return None;
    }
    if let Some(r) = literal_reason(cwd, token, removes) {
        return Some(r);
    }
    if !expand || !token.chars().any(|c| matches!(c, '*' | '?' | '[')) {
        return None;
    }
    let matches = expand_simple_glob(cwd, token);
    for m in &matches {
        if let Some(r) = literal_reason(cwd, &m.to_string_lossy(), removes) {
            return Some(r);
        }
    }
    if (matches.is_empty() || matches.len() >= 500 || token.contains("**"))
        && is_guarded_glob_target(cwd, token, removes)
    {
        return Some(format!(
            "deepmodebot rule approval: refusing unexpanded glob target `{}` in a guarded repo, because the guard cannot confirm it avoids agent rule files. Name the files explicitly.",
            clean_text(token)
        ));
    }
    None
}

fn first_reason<'a, I: IntoIterator<Item = &'a str>>(
    cwd: &Path,
    tokens: I,
    removes: bool,
) -> Option<String> {
    for t in tokens {
        if let Some(r) = token_reason(cwd, t, removes, true) {
            return Some(r);
        }
    }
    None
}

fn code_reason(cwd: &Path, code: &str) -> Option<String> {
    // Exclude stdout.write / stderr.write only matches
    let cleaned = code
        .replace("stdout.write", "stdout_noop")
        .replace("stderr.write", "stderr_noop");
    if !rrx().write_code.is_match(&cleaned) {
        return None;
    }
    for m in rrx().code_word.find_iter(code) {
        if let Some(r) = token_reason(cwd, m.as_str(), false, true) {
            return Some(r);
        }
    }
    None
}

fn cmd_base(word: &str) -> String {
    let name = word
        .replace('\\', "/")
        .rsplit('/')
        .next()
        .unwrap_or(word)
        .to_ascii_lowercase();
    name.strip_suffix(".exe").unwrap_or(&name).to_string()
}

fn owner_command(words: &[String]) -> Option<String> {
    for (i, word) in words.iter().enumerate() {
        let name = cmd_base(word);
        if matches!(name.as_str(), "rule_ledger.py" | "rule_ledger") {
            let sub = words[i + 1..]
                .iter()
                .find(|w| SUBCOMMANDS.contains(&w.as_str()))
                .map(String::as_str)
                .unwrap_or("");
            if OWNER_COMMANDS.contains(&sub) {
                return Some(sub.to_string());
            }
            return None;
        }
        if matches!(name.as_str(), "deepmodebot" | "deepmodebot.mjs" | "dmb")
            || name.starts_with("deepmodebot@")
        {
            let rest: Vec<&str> = words[i + 1..]
                .iter()
                .map(String::as_str)
                .filter(|w| !w.starts_with('-'))
                .collect();
            if let Some(j) = rest.iter().take(2).position(|w| *w == "rules") {
                if let Some(&sub) = rest.get(j + 1) {
                    if OWNER_COMMANDS.contains(&sub) {
                        return Some(sub.to_string());
                    }
                }
            }
        }
    }
    None
}

fn hook_skip(cwd: &Path, words: &[String]) -> Option<String> {
    if words.is_empty() || cmd_base(&words[0]) != "git" {
        return None;
    }
    let args = &words[1..];
    let mut i = 0;
    let mut sub = "";
    let mut hooks_path = false;
    while i < args.len() {
        let arg = args[i].as_str();
        if arg == "-c" && i + 1 < args.len() {
            hooks_path = hooks_path || args[i + 1].to_ascii_lowercase().starts_with("core.hookspath");
            i += 2;
        } else if arg.starts_with("-c") && arg.to_ascii_lowercase().contains("core.hookspath") {
            hooks_path = true;
            i += 1;
        } else if matches!(arg, "-C" | "--git-dir" | "--work-tree" | "--namespace")
            && i + 1 < args.len()
        {
            i += 2;
        } else if arg.starts_with('-') {
            i += 1;
        } else {
            sub = arg;
            break;
        }
    }
    let rest = if i < args.len() { &args[i + 1..] } else { &[] };
    let mut skips = hooks_path || rest.iter().any(|r| r == "--no-verify");
    skips = skips || (sub == "commit" && rest.iter().any(|r| rrx().commit_n.is_match(r)));
    let reads = rest
        .iter()
        .any(|r| matches!(r.as_str(), "--get" | "--get-all" | "--get-regexp" | "-l" | "--list"));
    skips = skips
        || (sub == "config"
            && !reads
            && rest
                .iter()
                .any(|r| r.to_ascii_lowercase().starts_with("core.hookspath")));
    if skips {
        if let Some(root) = owning_root(cwd) {
            if ledger_enabled(&root) {
                return Some(HOOK_REASON.to_string());
            }
        }
    }
    None
}

fn copy_targets(cmd: &str, cwd: &Path, args: &[String], plain: &[String]) -> Vec<String> {
    let (dest, sources): (&str, Vec<&str>) = if let Some(idx) = args
        .iter()
        .take(args.len().saturating_sub(1))
        .position(|a| a == "-t")
    {
        let d = args[idx + 1].as_str();
        let srcs = plain
            .iter()
            .map(String::as_str)
            .filter(|a| *a != d)
            .collect();
        (d, srcs)
    } else if !plain.is_empty() {
        (
            plain.last().expect("checked invariant").as_str(),
            plain[..plain.len() - 1]
                .iter()
                .map(String::as_str)
                .collect(),
        )
    } else {
        return Vec::new();
    };
    let dest_path = cwd.join(expand_tilde(dest));
    let into_dir = args.iter().any(|a| a == "-t")
        || dest.ends_with('/')
        || dest.ends_with('\\')
        || sources.len() > 1
        || dest_path.is_dir();
    if !into_dir {
        return vec![dest.to_string()];
    }
    let mut out = Vec::new();
    for src in sources {
        let src_path = cwd.join(expand_tilde(src));
        let name = if cmd == "rsync" && (src.ends_with('/') || src.ends_with('\\')) {
            ""
        } else {
            src.trim_end_matches(&['/', '\\'][..])
                .rsplit(&['/', '\\'][..])
                .next()
                .unwrap_or("")
        };
        let top = if name.is_empty() {
            PathBuf::from(dest)
        } else {
            PathBuf::from(dest).join(name)
        };
        if !name.is_empty() {
            out.push(top.to_string_lossy().into_owned());
        }
        let is_real_dir = fs::symlink_metadata(&src_path)
            .map(|m| m.is_dir() && !m.file_type().is_symlink())
            .unwrap_or(false);
        if is_real_dir {
            let mut stack = vec![src_path.clone()];
            while let Some(dir) = stack.pop() {
                if out.len() > COPY_WALK_LIMIT {
                    return out;
                }
                let Ok(entries) = fs::read_dir(&dir) else {
                    continue;
                };
                for entry in entries.flatten() {
                    let p = entry.path();
                    let ename = entry.file_name().to_string_lossy().to_string();
                    let Ok(ft) = entry.file_type() else {
                        continue;
                    };
                    if ft.is_dir() {
                        if !SKIP_SEGMENTS.contains(&ename.as_str()) {
                            stack.push(p);
                        }
                    } else if let Ok(rel) = p.strip_prefix(&src_path) {
                        out.push(top.join(rel).to_string_lossy().into_owned());
                        if out.len() > COPY_WALK_LIMIT {
                            return out;
                        }
                    }
                }
            }
        }
    }
    out
}

fn download_targets(cmd: &str, args: &[String]) -> Vec<String> {
    let mut out = Vec::new();
    for (i, arg) in args.iter().enumerate() {
        let is_match = if cmd == "curl" {
            arg == "--output" || rrx().curl_o.is_match(arg)
        } else {
            arg == "--output-document" || rrx().wget_o.is_match(arg)
        };
        if is_match && i + 1 < args.len() {
            out.push(args[i + 1].clone());
        } else if let Some(v) = arg
            .strip_prefix("--output=")
            .or_else(|| arg.strip_prefix("--output-document="))
        {
            out.push(v.to_string());
        }
    }
    out.into_iter().filter(|t| t != "-").collect()
}

fn find_reason(cwd: &Path, args: &[String]) -> Option<String> {
    let mut writes = args.iter().any(|a| a == "-delete");
    for i in 0..args.len().saturating_sub(1) {
        if FIND_ACTIONS.contains(&args[i].as_str()) {
            let prog = cmd_base(&args[i + 1]);
            let rest = &args[i + 2..(i + 8).min(args.len())];
            writes = writes
                || DELETERS.contains(&prog.as_str())
                || MOVERS.contains(&prog.as_str())
                || COPIERS.contains(&prog.as_str())
                || SHELLS.contains(&prog.as_str())
                || matches!(prog.as_str(), "tee" | "sd")
                || (IN_PLACE.contains(&prog.as_str())
                    && rest.iter().any(|r| rrx().in_place_flag.is_match(r)));
        }
    }
    if !writes {
        return None;
    }
    let mut starts = Vec::new();
    for arg in args {
        if arg.starts_with('-') || matches!(arg.as_str(), "(" | "!" | ")") {
            break;
        }
        starts.push(arg.as_str());
    }
    if starts.is_empty() {
        starts.push(".");
    }
    let mut names = Vec::new();
    let mut paths = Vec::new();
    for i in 0..args.len().saturating_sub(1) {
        if matches!(args[i].as_str(), "-name" | "-iname") {
            names.push(args[i + 1].to_ascii_lowercase());
        } else if matches!(
            args[i].as_str(),
            "-path" | "-ipath" | "-wholename" | "-iwholename"
        ) {
            paths.push(args[i + 1].to_ascii_lowercase());
        }
    }
    for start in starts {
        for (root, rel) in locations(cwd, start, true) {
            if !ledger_enabled(&root) {
                continue;
            }
            let prefix = if rel.trim_matches('/').is_empty() {
                String::new()
            } else {
                format!("{}/", rel.trim_matches('/'))
            };
            let prefix_low = prefix.to_ascii_lowercase();
            for item in rule_files(&Source::new(&root, SourceMode::Work)) {
                if !item.to_ascii_lowercase().starts_with(&prefix_low) {
                    continue;
                }
                let base = item.rsplit('/').next().unwrap_or(&item).to_ascii_lowercase();
                if !names.is_empty() && !names.iter().any(|n| glob_match(n, &base)) {
                    continue;
                }
                let tail = &item[prefix.len().min(item.len())..];
                let shown = Path::new(start)
                    .join(tail)
                    .to_string_lossy()
                    .replace('\\', "/")
                    .to_ascii_lowercase();
                if !paths.is_empty() && !paths.iter().any(|p| glob_match(p, &shown)) {
                    continue;
                }
                return Some(scope_reason(&root, &item));
            }
        }
    }
    None
}

fn is_punct_char(c: char) -> bool {
    matches!(c, '(' | ')' | ';' | '<' | '>' | '|' | '&' | '\n')
}

fn is_all_punct(tok: &str) -> bool {
    !tok.is_empty() && tok.chars().all(is_punct_char)
}

fn tokenize_shell(text: &str) -> Option<Vec<String>> {
    let mut out = Vec::new();
    let mut cur = String::new();
    let mut in_word = false;
    let mut quote: Option<char> = None;
    let mut chars = text.chars().peekable();
    while let Some(c) = chars.next() {
        match quote {
            Some('\'') => {
                if c == '\'' {
                    quote = None;
                } else {
                    cur.push(c);
                }
            }
            Some('"') => {
                if c == '"' {
                    quote = None;
                } else if c == '\\' {
                    if let Some(&nxt) = chars.peek() {
                        if matches!(nxt, '"' | '\\' | '$' | '`' | '\n') {
                            chars.next();
                            cur.push(nxt);
                        } else {
                            cur.push(c);
                        }
                    } else {
                        return None;
                    }
                } else {
                    cur.push(c);
                }
            }
            None => {
                if matches!(c, ' ' | '\t' | '\r') {
                    if in_word {
                        out.push(std::mem::take(&mut cur));
                        in_word = false;
                    }
                } else if is_punct_char(c) {
                    if in_word {
                        out.push(std::mem::take(&mut cur));
                        in_word = false;
                    }
                    let mut p = String::from(c);
                    while let Some(&nxt) = chars.peek() {
                        if is_punct_char(nxt) && nxt != '\n' && c != '\n' {
                            p.push(chars.next().expect("checked invariant"));
                        } else {
                            break;
                        }
                    }
                    out.push(p);
                } else if c == '\'' || c == '"' {
                    quote = Some(c);
                    in_word = true;
                } else if c == '\\' {
                    if let Some(nxt) = chars.next() {
                        cur.push(nxt);
                        in_word = true;
                    } else {
                        return None;
                    }
                } else {
                    cur.push(c);
                    in_word = true;
                }
            }
            _ => {}
        }
    }
    if quote.is_some() {
        return None;
    }
    if in_word {
        out.push(cur);
    }
    Some(out)
}

fn split_simple(tokens: &[String]) -> Vec<Vec<String>> {
    let mut cmds = Vec::new();
    let mut cur = Vec::new();
    for tok in tokens {
        if is_all_punct(tok) && !tok.contains('>') && !tok.contains('<') {
            if !cur.is_empty() {
                cmds.push(std::mem::take(&mut cur));
            }
        } else {
            cur.push(tok.clone());
        }
    }
    if !cur.is_empty() {
        cmds.push(cur);
    }
    cmds
}

fn wrapper_takes_arg(wrapper: &str, opt: &str) -> bool {
    match wrapper {
        "sudo" => matches!(opt, "-u" | "-g" | "-C" | "-h" | "-p" | "-U" | "-r" | "-t" | "-D" | "-R"),
        "doas" => matches!(opt, "-u" | "-C"),
        "env" => matches!(opt, "-u" | "-C" | "-S"),
        "timeout" => matches!(opt, "-s" | "-k" | "--signal" | "--kill-after"),
        "nice" => opt == "-n",
        "ionice" => matches!(opt, "-c" | "-n" | "-p"),
        _ => false,
    }
}

fn simple_reason(cwd: &Path, toks: &[String], depth: usize) -> Option<String> {
    let mut words: Vec<String> = Vec::new();
    let mut targets: Vec<String> = Vec::new();
    let mut i = 0;
    while i < toks.len() {
        let tok = toks[i].as_str();
        let nxt = toks.get(i + 1).map(String::as_str).unwrap_or("");
        if is_all_punct(tok) {
            if tok.contains('>') && !(tok.ends_with('&') && rrx().fd_ref.is_match(nxt)) {
                targets.push(nxt.to_string());
            }
            if words.last().is_some_and(|w| w.chars().all(|c| c.is_ascii_digit())) {
                words.pop();
            }
            i += 2;
            continue;
        }
        words.push(tok.to_string());
        i += 1;
    }

    let mut via_xargs = false;
    while !words.is_empty() {
        let name = cmd_base(&words[0]);
        if rrx().env_assign.is_match(&words[0]) {
            words.remove(0);
            continue;
        }
        if name == "xargs" {
            via_xargs = true;
        } else if !WRAPPERS.contains(&name.as_str()) {
            break;
        }
        words.remove(0);
        while !words.is_empty() && words[0].starts_with('-') {
            let opt = words.remove(0);
            if wrapper_takes_arg(&name, &opt) && !words.is_empty() {
                words.remove(0);
            }
        }
        if name == "timeout" && !words.is_empty() {
            words.remove(0);
        }
    }

    if let Some(sub) = owner_command(&words) {
        return Some(owner_reason(&sub));
    }
    if let Some(hook) = hook_skip(cwd, &words) {
        return Some(hook);
    }
    if let Some(r) = first_reason(cwd, targets.iter().map(String::as_str), false) {
        return Some(r);
    }
    if words.is_empty() {
        return None;
    }

    // Scan embedded `$(...)` and backtick command substitutions regardless of outer command
    // so `echo "$(cp evil AGENTS.md)"` cannot hide rule writes inside non-writer commands.
    for sub_cmd in extract_cmd_substitutions(&words) {
        if let Some(r) = shell_reason(cwd, &sub_cmd, depth + 1) {
            return Some(r);
        }
    }

    let cmd = cmd_base(&words[0]);
    let args = &words[1..];
    let plain: Vec<String> = args
        .iter()
        .filter(|a| !a.starts_with('-'))
        .cloned()
        .collect();
    let in_place = (IN_PLACE.contains(&cmd.as_str())
        && args.iter().any(|a| rrx().in_place_flag.is_match(a)))
        || (matches!(cmd.as_str(), "awk" | "gawk") && args.iter().any(|a| a == "inplace"));
    let writer = in_place
        || DELETERS.contains(&cmd.as_str())
        || MOVERS.contains(&cmd.as_str())
        || COPIERS.contains(&cmd.as_str())
        || PS_WRITERS.contains(&cmd.as_str())
        || matches!(cmd.as_str(), "tee" | "sd" | "dd");
    let unseen = via_xargs
        || args
            .iter()
            .any(|a| a == "$" || a.contains("$(") || a.contains('`'));
    if writer && unseen {
        if let Some(root) = owning_root(cwd) {
            if ledger_enabled(&root) {
                return Some(UNSEEN_REASON.to_string());
            }
        }
    }
    if cmd == "git" && matches!(plain.first().map(String::as_str), Some("rm" | "mv")) {
        return first_reason(cwd, plain[1..].iter().map(String::as_str), true);
    }
    if PS_WRITERS.contains(&cmd.as_str()) {
        let pt = ps_writer_targets(args);
        return first_reason(cwd, pt.iter().map(String::as_str), false);
    }
    if DELETERS.contains(&cmd.as_str()) {
        return first_reason(cwd, plain.iter().map(String::as_str), true);
    }
    if MOVERS.contains(&cmd.as_str()) {
        let sources: Vec<&str> = if let Some(idx) = args
            .iter()
            .take(args.len().saturating_sub(1))
            .position(|a| a == "-t")
        {
            let d = args[idx + 1].as_str();
            plain.iter().map(String::as_str).filter(|a| *a != d).collect()
        } else {
            plain[..plain.len().saturating_sub(1)]
                .iter()
                .map(String::as_str)
                .collect()
        };
        if let Some(r) = first_reason(cwd, sources, true) {
            return Some(r);
        }
        let ct = copy_targets(&cmd, cwd, args, &plain);
        return first_reason(cwd, ct.iter().map(String::as_str), false);
    }
    if matches!(cmd.as_str(), "tee" | "sd") || in_place {
        return first_reason(cwd, plain.iter().map(String::as_str), false);
    }
    if COPIERS.contains(&cmd.as_str()) {
        let ct = copy_targets(&cmd, cwd, args, &plain);
        return first_reason(cwd, ct.iter().map(String::as_str), false);
    }
    if cmd == "dd" {
        return first_reason(
            cwd,
            args.iter().filter_map(|a| a.strip_prefix("of=")),
            false,
        );
    }
    if matches!(cmd.as_str(), "curl" | "wget") {
        let dt = download_targets(&cmd, args);
        return first_reason(cwd, dt.iter().map(String::as_str), false);
    }
    if cmd == "find" {
        return find_reason(cwd, args);
    }
    if SHELLS.contains(&cmd.as_str()) {
        if cmd == "cmd" {
            if let Some(j) = args
                .iter()
                .take(args.len().saturating_sub(1))
                .position(|a| a.eq_ignore_ascii_case("/c") || a.eq_ignore_ascii_case("/k"))
            {
                let inner = args[j + 1..].join(" ");
                return shell_reason(cwd, &inner, depth + 1);
            }
            return None;
        }
        if let Some(j) = args
            .iter()
            .take(args.len().saturating_sub(1))
            .position(|a| rrx().shell_c.is_match(a))
        {
            return shell_reason(cwd, &args[j + 1], depth + 1);
        }
        return None;
    }
    if cmd == "eval" {
        return shell_reason(cwd, &args.join(" "), depth + 1);
    }
    if INTERPRETERS.contains(&cmd.as_str()) {
        let is_ps = matches!(cmd.as_str(), "pwsh" | "powershell");
        for j in 0..args.len().saturating_sub(1) {
            let low = args[j].to_ascii_lowercase();
            if CODE_FLAGS.contains(&low.as_str()) || rrx().code_flag.is_match(&args[j]) {
                let payload = &args[j + 1];
                if let Some(r) = code_reason(cwd, payload) {
                    return Some(r);
                }
                if is_ps {
                    if let Some(r) = shell_reason(cwd, payload, depth + 1) {
                        return Some(r);
                    }
                }
            }
        }
        return None;
    }
    None
}

fn extract_cmd_substitutions(words: &[String]) -> Vec<String> {
    let mut out = Vec::new();
    for w in words {
        let bytes = w.as_bytes();
        let mut i = 0usize;
        while i < bytes.len() {
            if i + 1 < bytes.len() && bytes[i] == b'$' && bytes[i + 1] == b'(' {
                let start = i + 2;
                let mut depth = 1usize;
                let mut j = start;
                while j < bytes.len() && depth > 0 {
                    if bytes[j] == b'(' {
                        depth += 1;
                    } else if bytes[j] == b')' {
                        depth -= 1;
                    }
                    j += 1;
                }
                let end = if depth == 0 { j - 1 } else { j };
                if end > start {
                    out.push(w[start..end].to_string());
                }
                i = j;
            } else if bytes[i] == b'`' {
                let start = i + 1;
                if let Some(rel_end) = w[start..].find('`') {
                    if rel_end > 0 {
                        out.push(w[start..start + rel_end].to_string());
                    }
                    i = start + rel_end + 1;
                } else {
                    break;
                }
            } else {
                i += 1;
            }
        }
    }
    out
}

fn ps_writer_targets(args: &[String]) -> Vec<String> {
    let mut targets = Vec::new();
    let mut i = 0usize;
    while i < args.len() {
        let raw = args[i].as_str();
        let low = raw.to_ascii_lowercase();
        if matches!(low.as_str(), "-path" | "-literalpath" | "-filepath") {
            if let Some(val) = args.get(i + 1) {
                targets.push(val.clone());
                i += 2;
                continue;
            }
        } else if let Some(val) = low
            .strip_prefix("-path:")
            .or_else(|| low.strip_prefix("-path="))
            .or_else(|| low.strip_prefix("-literalpath:"))
            .or_else(|| low.strip_prefix("-literalpath="))
            .or_else(|| low.strip_prefix("-filepath:"))
            .or_else(|| low.strip_prefix("-filepath="))
        {
            let prefix_len = raw.len() - val.len();
            targets.push(raw[prefix_len..].to_string());
            i += 1;
            continue;
        } else if matches!(
            low.as_str(),
            "-value" | "-encoding" | "-inputobject" | "-itemtype" | "-width"
        ) {
            i += 2;
            continue;
        } else if !raw.starts_with('-') {
            targets.push(raw.to_string());
        }
        i += 1;
    }
    targets
}

fn extract_cd_target(args: &[String]) -> Option<&str> {
    let mut i = 0usize;
    while i < args.len() {
        let a = args[i].as_str();
        let low = a.to_ascii_lowercase();
        if matches!(low.as_str(), "-path" | "-literalpath") {
            return args.get(i + 1).map(String::as_str);
        }
        if a == "--" {
            return args.get(i + 1).map(String::as_str);
        }
        if a.starts_with('-') && a != "-" {
            i += 1;
            continue;
        }
        return Some(a);
    }
    None
}

fn push_unique_dir(dirs: &mut Vec<PathBuf>, seen: &mut HashSet<String>, dir: PathBuf) {
    if dirs.len() >= 16 {
        return;
    }
    let key = norm_compare_key(&dir);
    if seen.insert(key) {
        dirs.push(dir);
    }
}

fn chain_reason(cwd: &Path, tokens: &[String], depth: usize) -> Option<String> {
    let mut candidate_cwds: Vec<PathBuf> = Vec::new();
    let mut seen_cwds: HashSet<String> = HashSet::new();
    push_unique_dir(&mut candidate_cwds, &mut seen_cwds, cwd.to_path_buf());

    for simple in split_simple(tokens) {
        if simple.is_empty() {
            continue;
        }
        let head = cmd_base(&simple[0]);
        if matches!(head.as_str(), "cd" | "pushd" | "chdir" | "set-location" | "sl") {
            if let Some(raw_target) = extract_cd_target(&simple[1..]) {
                if raw_target != "-" {
                    let target = expand_tilde(raw_target);
                    let snapshot = candidate_cwds.clone();
                    for base in snapshot {
                        let next = if target.is_absolute() {
                            lexically_normalize(&target)
                        } else {
                            lexically_normalize(&base.join(&target))
                        };
                        push_unique_dir(&mut candidate_cwds, &mut seen_cwds, next);
                    }
                }
            }
            // Keep pre-cd directories in candidate_cwds so subshells `(cd /tmp); rm AGENTS.md`
            // and failed-cd chains `cd /nope || rm AGENTS.md` can never narrow protection.
            continue;
        }
        for dir in &candidate_cwds {
            if let Some(r) = simple_reason(dir, &simple, depth) {
                return Some(r);
            }
        }
    }
    None
}

fn ends_with_unescaped_backslash(s: &str) -> bool {
    s.bytes().rev().take_while(|&b| b == b'\\').count() % 2 == 1
}

fn is_outside_quotes(line: &str, byte_pos: usize) -> bool {
    let mut in_single = false;
    let mut in_double = false;
    let mut escaped = false;
    for &b in line.as_bytes().iter().take(byte_pos) {
        if escaped {
            escaped = false;
            continue;
        }
        if in_single {
            if b == b'\'' {
                in_single = false;
            }
        } else if in_double {
            if b == b'\\' {
                escaped = true;
            } else if b == b'"' {
                in_double = false;
            }
        } else if b == b'\\' {
            escaped = true;
        } else if b == b'\'' {
            in_single = true;
        } else if b == b'"' {
            in_double = true;
        }
    }
    !in_single && !in_double
}

fn unquote_heredoc_delim(raw: &str) -> String {
    let mut out = String::with_capacity(raw.len());
    let mut chars = raw.chars();
    let mut in_single = false;
    let mut in_double = false;
    while let Some(c) = chars.next() {
        if in_single {
            if c == '\'' {
                in_single = false;
            } else {
                out.push(c);
            }
        } else if in_double {
            if c == '"' {
                in_double = false;
            } else if c == '\\' {
                if let Some(next) = chars.next() {
                    out.push(next);
                }
            } else {
                out.push(c);
            }
        } else if c == '\'' {
            in_single = true;
        } else if c == '"' {
            in_double = true;
        } else if c == '\\' {
            if let Some(next) = chars.next() {
                out.push(next);
            }
        } else {
            out.push(c);
        }
    }
    out
}

fn split_heredocs(command: &str) -> (Vec<String>, Vec<(String, String)>) {
    let raw_lines: Vec<&str> = command
        .split('\n')
        .map(|l| l.strip_suffix('\r').unwrap_or(l))
        .collect();
    let mut kept = Vec::new();
    let mut bodies = Vec::new();
    let mut i = 0;
    while i < raw_lines.len() {
        let mut line = raw_lines[i].to_string();
        i += 1;
        while ends_with_unescaped_backslash(&line) && i < raw_lines.len() {
            line.pop();
            line.push_str(raw_lines[i]);
            i += 1;
        }
        kept.push(line.clone());
        let mut delims: Vec<(bool, String)> = Vec::new();
        for caps in rrx().heredoc.captures_iter(&line) {
            let m = caps.get(0).expect("regex capture group");
            let start = m.start();
            if !is_outside_quotes(&line, start) {
                continue;
            }
            if start > 0 && line.as_bytes()[start - 1] == b'<' {
                continue;
            }
            if line[start + 2..].starts_with('<') {
                continue;
            }
            let strip_tabs = caps.get(1).is_some_and(|x| x.as_str() == "-");
            let raw_delim = caps.get(2).map(|x| x.as_str()).unwrap_or("");
            let delim = unquote_heredoc_delim(raw_delim);
            if !delim.is_empty() {
                delims.push((strip_tabs, delim));
            }
        }
        for (strip_tabs, delim) in delims {
            let mut body = Vec::new();
            while i < raw_lines.len() {
                let candidate = if strip_tabs {
                    raw_lines[i].trim_start_matches('\t')
                } else {
                    raw_lines[i]
                };
                if candidate == delim {
                    break;
                }
                body.push(raw_lines[i]);
                i += 1;
            }
            if i < raw_lines.len() {
                i += 1;
            }
            bodies.push((line.clone(), body.join("\n")));
        }
    }
    (kept, bodies)
}

fn shell_reason(cwd: &Path, command: &str, depth: usize) -> Option<String> {
    if depth > 4 {
        return None;
    }
    let (lines, bodies) = split_heredocs(command);
    let combined = lines.join("\n");
    if let Some(tokens) = tokenize_shell(&combined) {
        if let Some(r) = chain_reason(cwd, &tokens, depth) {
            return Some(r);
        }
    } else {
        for line in &lines {
            let r = if let Some(lt) = tokenize_shell(line) {
                chain_reason(cwd, &lt, depth)
            } else if rrx().fallback_write.is_match(line) {
                rrx()
                    .fallback_word
                    .find_iter(line)
                    .find_map(|m| token_reason(cwd, m.as_str(), false, true))
            } else {
                None
            };
            if r.is_some() {
                return r;
            }
        }
    }
    for (owner_line, body) in bodies {
        let names: HashSet<String> = tokenize_shell(&owner_line)
            .unwrap_or_default()
            .iter()
            .map(|t| cmd_base(t))
            .collect();
        let r = if names.iter().any(|n| SHELLS.contains(&n.as_str())) {
            shell_reason(cwd, &body, depth + 1)
        } else if names.iter().any(|n| INTERPRETERS.contains(&n.as_str())) {
            code_reason(cwd, &body)
        } else {
            None
        };
        if r.is_some() {
            return r;
        }
    }
    None
}

/// Public direct API for `dmb-hooks`: returns `Ok(Some(reason))` if blocked, `Ok(None)` if allowed.
pub fn guard_check(cwd: &Path, paths: &[String], command: &str) -> Result<Option<String>, String> {
    let resolved = real_path(cwd);
    for raw in paths {
        if let Some(reason) = token_reason(&resolved, raw, false, false) {
            return Ok(Some(reason));
        }
    }
    if !command.is_empty() {
        if let Some(reason) = shell_reason(&resolved, command, 0) {
            return Ok(Some(reason));
        }
    }
    Ok(None)
}

pub fn status(root: &Path) -> Result<Value, String> {
    let root = if is_user_root(root) {
        user_home()
    } else {
        project_root(root)
    };
    let src = Source::new(&root, SourceMode::Work);
    let raw = src.read(LEDGER_REL);
    let committed = committed_ledgers(&root, &trust_bases(&root));
    let Some(raw_bytes) = raw else {
        if committed.iter().all(|(_, c)| c.is_none()) {
            return Ok(json!({
                "enabled": false,
                "root": root.to_string_lossy(),
                "rule_files": rule_files(&src),
            }));
        }
        return Ok(json!({
            "enabled": true,
            "root": root.to_string_lossy(),
            "problem": "the committed rule ledger was deleted from the working tree",
            "items": [],
            "pending": 0,
            "proposals": [],
        }));
    };
    let ledger = parse_ledger(&raw_bytes)?;
    let mut problem = String::new();
    for (base, c_raw) in &committed {
        let short: String = base.chars().take(12).collect();
        if let Some((_, msg)) = trust_problem(&ledger, c_raw.as_deref(), &short) {
            problem = msg;
            break;
        }
    }
    let links = untracked_links(&src);
    if !links.is_empty() && problem.is_empty() {
        let listed: Vec<String> = links.iter().map(|(r, t)| format!("{r} -> {t}")).collect();
        problem = format!("rule symlinks point outside the rule paths: {}", listed.join(", "));
    }
    let changes = pending_changes(&root, &src, &ledger, true, true)?;
    let mut last: HashMap<String, String> = HashMap::new();
    if let Some(hist) = ledger.get("history").and_then(Value::as_array) {
        for e in hist {
            let at = e.get("at").and_then(Value::as_str).unwrap_or("").to_string();
            match e.get("action").and_then(Value::as_str) {
                Some("approve") => {
                    if let Some(item) = e.get("item").and_then(Value::as_str) {
                        last.insert(item.to_string(), at);
                    }
                }
                Some("init" | "reset") => {
                    if let Some(items) = e.get("items").and_then(Value::as_array) {
                        for it in items {
                            if let Some(s) = it.as_str() {
                                last.insert(s.to_string(), at.clone());
                            }
                        }
                    }
                }
                _ => {}
            }
        }
    }
    let drift: Vec<&Value> = changes
        .iter()
        .filter(|c| c.get("kind").and_then(Value::as_str) != Some("proposal"))
        .collect();
    let mut all_items: BTreeSet<String> = approved_map(&ledger).into_keys().collect();
    for c in &drift {
        if let Some(it) = c.get("item").and_then(Value::as_str) {
            all_items.insert(it.to_string());
        }
    }
    let mut rows = Vec::new();
    for item in all_items {
        let mine: Vec<&Value> = drift
            .iter()
            .copied()
            .filter(|c| c.get("item").and_then(Value::as_str) == Some(item.as_str()))
            .collect();
        let state = if let Some(first) = mine.first() {
            match first.get("kind").and_then(Value::as_str) {
                Some("new") => "new",
                Some("removed") => "removed",
                _ => "changed",
            }
        } else {
            "approved"
        };
        let ids: Vec<String> = mine
            .iter()
            .filter_map(|c| c.get("id").and_then(Value::as_str).map(String::from))
            .collect();
        rows.push(json!({
            "item": item,
            "state": state,
            "pending": mine.len(),
            "approved_at": last.get(&item).cloned().unwrap_or_default(),
            "ids": ids,
        }));
    }
    let proposals: Vec<Value> = changes
        .iter()
        .filter(|c| c.get("kind").and_then(Value::as_str) == Some("proposal"))
        .cloned()
        .collect();
    Ok(json!({
        "enabled": true,
        "root": root.to_string_lossy(),
        "problem": problem,
        "items": rows,
        "pending": changes.len(),
        "proposals": proposals,
    }))
}

// =========================================================================
// rules_watch.py port
// =========================================================================

fn watch_state_dir() -> PathBuf {
    user_home().join(".deepmodebot")
}

fn watch_log(event: &str, mut fields: serde_json::Map<String, Value>) {
    fields.insert("at".into(), json!(now_iso8601()));
    fields.insert("event".into(), json!(event));
    let dir = watch_state_dir();
    if fs::create_dir_all(&dir).is_ok() {
        if let Ok(mut f) = OpenOptions::new()
            .create(true)
            .append(true)
            .open(dir.join("rules-watch.log"))
        {
            let _ = writeln!(f, "{}", Value::Object(fields));
        }
    }
}

fn load_json_obj(path: &Path) -> serde_json::Map<String, Value> {
    fs::read_to_string(path)
        .ok()
        .and_then(|s| serde_json::from_str::<Value>(&s).ok())
        .and_then(|v| v.as_object().cloned())
        .unwrap_or_default()
}

fn save_json_obj(path: &Path, data: &serde_json::Map<String, Value>) {
    let encoded = Value::Object(data.clone()).to_string();
    let _ = atomic_write_bytes(path, encoded.as_bytes());
}

fn watch_file_sha(path: &Path, cache: &mut serde_json::Map<String, Value>, rel: &str) -> Option<String> {
    let meta = fs::symlink_metadata(path).ok()?;
    let size = meta.len() as i64;
    let mtime_ns = meta
        .modified()
        .ok()
        .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
        .map(|d| d.as_nanos() as i64)
        .unwrap_or(0);
    if let Some(arr) = cache.get(rel).and_then(Value::as_array) {
        if arr.len() == 3
            && arr[0].as_i64() == Some(size)
            && arr[1].as_i64() == Some(mtime_ns)
        {
            if let Some(s) = arr[2].as_str() {
                return Some(s.to_string());
            }
        }
    }
    let data = if meta.file_type().is_symlink() {
        fs::read_link(path).ok()?.to_string_lossy().as_bytes().to_vec()
    } else if meta.is_file() {
        eol_norm(fs::read(path).ok()?)
    } else {
        return None;
    };
    let sha = sha256_hex(&data);
    cache.insert(rel.to_string(), json!([size, mtime_ns, sha]));
    Some(sha)
}

fn watch_user_entry() -> Value {
    let home = user_home();
    let mut entry = json!({
        "scope": "user",
        "root": home.to_string_lossy(),
        "label": "~",
        "changes": [],
        "problem": "",
        "initialized": false,
        "files": 0,
    });
    let src = Source::new(&home, SourceMode::Work);
    let Some(raw) = src.read(LEDGER_REL) else {
        entry["files"] = json!(rule_files(&src).len());
        return entry;
    };
    entry["initialized"] = json!(true);
    let ledger = match parse_ledger(&raw) {
        Ok(l) => l,
        Err(exc) => {
            entry["problem"] = json!(exc);
            return entry;
        }
    };
    let cache_path = home.join(STORE_REL).join("hash-cache.json");
    let mut cache = load_json_obj(&cache_path);
    let approved = approved_map(&ledger);
    let mut present = HashSet::new();
    let mut changes: Vec<Value> = Vec::new();
    for rel in rule_files(&src) {
        let p = home.join(&rel);
        if let Some(appr_sha) = approved.get(&rel) {
            if let Some(sha) = watch_file_sha(&p, &mut cache, &rel) {
                present.insert(rel.clone());
                if &sha != appr_sha {
                    changes.push(json!({"kind": "changed", "item": rel, "sha": sha}));
                }
            }
            continue;
        }
        let Ok(meta) = fs::symlink_metadata(&p) else {
            continue;
        };
        let mtime_ns = meta
            .modified()
            .ok()
            .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
            .map(|d| d.as_nanos())
            .unwrap_or(0);
        present.insert(rel.clone());
        changes.push(json!({
            "kind": "new",
            "item": rel,
            "sha": format!("{}:{mtime_ns}", meta.len()),
        }));
    }
    cache.retain(|k, _| approved.contains_key(k));
    save_json_obj(&cache_path, &cache);

    for rel in approved.keys() {
        if !present.contains(rel) {
            changes.push(json!({"kind": "removed", "item": rel, "sha": ""}));
        }
    }
    changes.sort_by(|a, b| {
        let ak = (a["item"].as_str().unwrap_or(""), a["kind"].as_str().unwrap_or(""));
        let bk = (b["item"].as_str().unwrap_or(""), b["kind"].as_str().unwrap_or(""));
        ak.cmp(&bk)
    });
    for prop in load_proposals(&home) {
        changes.push(json!({
            "kind": "proposal",
            "item": prop["item"],
            "sha": prop.get("id").and_then(Value::as_str).unwrap_or(""),
        }));
    }
    entry["changes"] = Value::Array(changes);
    entry
}

fn watch_repo_entry(root: &Path) -> Option<Value> {
    let st = status(root).ok()?;
    if !st.get("enabled").and_then(Value::as_bool).unwrap_or(false) {
        return None;
    }
    let mut changes = Vec::new();
    if let Some(items) = st.get("items").and_then(Value::as_array) {
        for row in items {
            let state = row.get("state").and_then(Value::as_str).unwrap_or("");
            if state != "approved" {
                let ids = row
                    .get("ids")
                    .and_then(Value::as_array)
                    .map(|a| a.iter().filter_map(Value::as_str).collect::<Vec<_>>().join(","))
                    .unwrap_or_default();
                changes.push(json!({
                    "kind": state,
                    "item": row["item"],
                    "sha": ids,
                }));
            }
        }
    }
    if let Some(props) = st.get("proposals").and_then(Value::as_array) {
        for p in props {
            changes.push(json!({
                "kind": "proposal",
                "item": p["item"],
                "sha": p.get("id").and_then(Value::as_str).unwrap_or(""),
            }));
        }
    }
    let root_s = root.to_string_lossy().into_owned();
    Some(json!({
        "scope": "repo",
        "root": root_s,
        "label": root_s,
        "changes": changes,
        "problem": st.get("problem").and_then(Value::as_str).unwrap_or(""),
        "initialized": true,
        "files": st.get("items").and_then(Value::as_array).map(|a| a.len()).unwrap_or(0),
    }))
}

pub fn watch_collect(cwd: Option<&Path>) -> Vec<Value> {
    let mut entries = vec![watch_user_entry()];
    let mut roots: BTreeMap<String, PathBuf> = BTreeMap::new();
    for p in registered_repos() {
        roots.insert(norm_compare_key(&p), p);
    }
    if let Some(c) = cwd {
        let here = project_root(c);
        if !is_user_root(&here) && ledger_enabled(&here) {
            roots.entry(norm_compare_key(&here)).or_insert(here);
        }
    }
    for root in roots.into_values() {
        if root.is_dir() {
            if let Some(e) = watch_repo_entry(&root) {
                entries.push(e);
            }
        }
    }
    entries
}

pub fn watch_summary(entries: &[Value]) -> Value {
    let mut changes: Vec<(&Value, &Value)> = Vec::new();
    let mut problems: Vec<&Value> = Vec::new();
    let mut uninit: Option<&Value> = None;
    for e in entries {
        if let Some(arr) = e.get("changes").and_then(Value::as_array) {
            for c in arr {
                changes.push((e, c));
            }
        }
        if !e.get("problem").and_then(Value::as_str).unwrap_or("").is_empty() {
            problems.push(e);
        }
        if uninit.is_none()
            && e.get("scope").and_then(Value::as_str) == Some("user")
            && !e.get("initialized").and_then(Value::as_bool).unwrap_or(false)
        {
            uninit = Some(e);
        }
    }

    let mut lines = Vec::new();
    let mut review = Vec::new();
    if !changes.is_empty() {
        lines.push(format!(
            "{} agent rule change(s) you have not approved:",
            changes.len()
        ));
        for (e, c) in changes.iter().take(SHOWN_ITEMS) {
            let kind = c.get("kind").and_then(Value::as_str).unwrap_or("");
            let item = c.get("item").and_then(Value::as_str).unwrap_or("");
            let shown = if e.get("scope").and_then(Value::as_str) == Some("user") {
                format!("~/{item}")
            } else {
                format!("{}: {item}", e.get("label").and_then(Value::as_str).unwrap_or(""))
            };
            lines.push(format!("  {kind:<8} {shown}"));
        }
        if changes.len() > SHOWN_ITEMS {
            lines.push(format!("  ... and {} more", changes.len() - SHOWN_ITEMS));
        }
        if changes
            .iter()
            .any(|(e, _)| e.get("scope").and_then(Value::as_str) == Some("user"))
        {
            review.push("deepmodebot rules review --user".to_string());
        }
        for e in entries {
            if e.get("scope").and_then(Value::as_str) == Some("repo")
                && e.get("changes")
                    .and_then(Value::as_array)
                    .is_some_and(|a| !a.is_empty())
            {
                review.push(format!(
                    "deepmodebot rules review --root \"{}\"",
                    e.get("root").and_then(Value::as_str).unwrap_or("")
                ));
            }
        }
    }
    for e in &problems {
        lines.push(format!(
            "Rule ledger problem in {}: {}",
            e.get("label").and_then(Value::as_str).unwrap_or(""),
            e.get("problem").and_then(Value::as_str).unwrap_or("")
        ));
    }
    if let Some(u) = uninit {
        let files = u.get("files").and_then(Value::as_u64).unwrap_or(0);
        lines.push(format!(
            "Your {files} user-level agent rules (~/.omp, ~/.claude, ~/.codex, ~/.gemini, ~/.agents) are not under review yet, so changes to them go unnoticed."
        ));
        review.push("deepmodebot rules init --user".to_string());
    }
    if lines.is_empty() {
        return json!({
            "pending": 0,
            "message": "",
            "agent_note": "",
            "status": "",
            "fingerprint": "",
        });
    }
    let mut message = format!("deepmodebot: {}", lines.join("\n"));
    if !review.is_empty() {
        let mut dedup = Vec::new();
        let mut seen = HashSet::new();
        for r in review {
            if seen.insert(r.clone()) {
                dedup.push(r);
            }
        }
        message.push_str(&format!("\nIn your own terminal: {}", dedup.join(" ; ")));
    }
    let count = changes.len();
    let status = if count > 0 {
        format!("⚠ {count} unapproved agent rule change(s)")
    } else if !problems.is_empty() {
        "⚠ agent rule ledger problem".to_string()
    } else {
        "⚠ user agent rules not reviewed".to_string()
    };
    let agent_note = format!(
        "{message}\nAgents never change agent rule files themselves. Tell the user about this notice, and propose rule changes with `dmb rules propose` instead of writing them."
    );
    let mut blob_lines: Vec<String> = changes
        .iter()
        .map(|(e, c)| {
            format!(
                "{}|{}|{}|{}",
                e["root"].as_str().unwrap_or(""),
                c["kind"].as_str().unwrap_or(""),
                c["item"].as_str().unwrap_or(""),
                c["sha"].as_str().unwrap_or("")
            )
        })
        .collect();
    blob_lines.sort();
    for e in &problems {
        blob_lines.push(format!(
            "problem|{}|{}",
            e["root"].as_str().unwrap_or(""),
            e["problem"].as_str().unwrap_or("")
        ));
    }
    if uninit.is_some() {
        blob_lines.push("uninitialized".to_string());
    }
    let fp = sha256_hex(blob_lines.join("\n").as_bytes());
    json!({
        "pending": count,
        "message": message,
        "agent_note": agent_note,
        "status": status,
        "fingerprint": fp,
    })
}

fn notify_sink_path() -> Option<String> {
    #[cfg(test)]
    if let Some(p) = TEST_SINK_OVERRIDE.with(|c| c.borrow().clone()) {
        return Some(p.to_string_lossy().into_owned());
    }
    env::var("DEEPMODEBOT_NOTIFY_SINK")
        .ok()
        .filter(|s| !s.trim().is_empty())
}

fn sink_notify(channel: &str, mut fields: serde_json::Map<String, Value>) -> bool {
    let Some(path) = notify_sink_path() else {
        return false;
    };
    fields.insert("channel".into(), json!(channel));
    if let Some(parent) = Path::new(&path).parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(mut f) = OpenOptions::new().create(true).append(true).open(&path) {
        let _ = writeln!(f, "{}", Value::Object(fields));
    }
    true
}

fn send_toast(title: &str, body: &str) -> bool {
    let mut m = serde_json::Map::new();
    m.insert("title".into(), json!(title));
    m.insert("body".into(), json!(body));
    if sink_notify("toast", m) {
        return true;
    }
    let body_cap: String = body.chars().take(400).collect();
    #[cfg(windows)]
    {
        let exe = which("powershell.exe").or_else(|| which("powershell"));
        let Some(ps) = exe else {
            return false;
        };
        let script = r#"
$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] > $null
$t = [Security.SecurityElement]::Escape($env:DMB_TOAST_TITLE)
$b = [Security.SecurityElement]::Escape($env:DMB_TOAST_BODY)
$x = New-Object Windows.Data.Xml.Dom.XmlDocument
$x.LoadXml("<toast><visual><binding template='ToastGeneric'><text>$t</text><text>$b</text></binding></visual></toast>")
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:DMB_TOAST_APP).Show([Windows.UI.Notifications.ToastNotification]::new($x))
"#;
        let mut cmd = new_command(&ps.to_string_lossy());
        cmd.args([
            "-NoProfile",
            "-NonInteractive",
            "-WindowStyle",
            "Hidden",
            "-Command",
            script,
        ])
        .env("DMB_TOAST_TITLE", title)
        .env("DMB_TOAST_BODY", &body_cap)
        .env(
            "DMB_TOAST_APP",
            r"{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe",
        )
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
        cmd.spawn().is_ok()
    }
    #[cfg(target_os = "macos")]
    {
        let res = run_cmd_full(
            "osascript",
            &[
                "-e",
                "on run argv\ndisplay notification (item 2 of argv) with title (item 1 of argv)\nend run",
                title,
                &body_cap,
            ],
            None,
            None,
            None,
        );
        res.code == 0
    }
    #[cfg(all(unix, not(target_os = "macos")))]
    {
        if which("notify-send").is_none() {
            return false;
        }
        run_cmd_full("notify-send", &[title, &body_cap], None, None, None).code == 0
    }
}

fn orca_notify(entries: &[Value], notice: &Value, cwd: Option<&Path>, fresh: bool) -> Vec<String> {
    let status = notice.get("status").and_then(Value::as_str).unwrap_or("");
    let short = status.trim_start_matches('⚠').trim();
    let msg = notice.get("message").and_then(Value::as_str).unwrap_or("");
    let comment = if msg.is_empty() {
        String::new()
    } else {
        format!("{ORCA_PREFIX} {short}. Run `deepmodebot rules review --user` (or in the repo) to decide.")
    };
    if notify_sink_path().is_some() {
        let mut m = serde_json::Map::new();
        m.insert("comment".into(), json!(comment));
        m.insert(
            "cwd".into(),
            json!(cwd.map(|p| p.to_string_lossy().into_owned()).unwrap_or_default()),
        );
        m.insert("unread".into(), json!(fresh && !comment.is_empty()));
        sink_notify("orca", m);
        return Vec::new();
    }
    if which("orca").is_none() {
        return Vec::new();
    }
    let res = run_cmd_full("orca", &["worktree", "list", "--json"], None, None, None);
    let Ok(data) = serde_json::from_str::<Value>(&res.stdout) else {
        return Vec::new();
    };
    let result = data.get("result").unwrap_or(&data);
    let rows: Vec<&Value> = result
        .get("worktrees")
        .and_then(Value::as_array)
        .or_else(|| result.as_array())
        .map(|a| {
            a.iter()
                .filter(|w| {
                    w.get("path").and_then(Value::as_str).is_some_and(|p| !p.is_empty())
                        && !w.get("isArchived").and_then(Value::as_bool).unwrap_or(false)
                })
                .collect()
        })
        .unwrap_or_default();
    let mut targets: HashSet<String> = HashSet::new();
    if !msg.is_empty() {
        for e in entries {
            let has_any = e.get("changes").and_then(Value::as_array).is_some_and(|a| !a.is_empty())
                || !e.get("problem").and_then(Value::as_str).unwrap_or("").is_empty()
                || !e.get("initialized").and_then(Value::as_bool).unwrap_or(true);
            if !has_any {
                continue;
            }
            if e.get("scope").and_then(Value::as_str) == Some("repo") {
                let eroot = Path::new(e.get("root").and_then(Value::as_str).unwrap_or(""));
                for w in &rows {
                    let wp = Path::new(w.get("path").and_then(Value::as_str).unwrap_or(""));
                    if norm_compare_key(wp) == norm_compare_key(eroot) {
                        if let Some(id) = w.get("id").and_then(Value::as_str) {
                            targets.insert(id.to_string());
                        }
                    }
                }
            } else {
                let here: Vec<&Value> = rows
                    .iter()
                    .copied()
                    .filter(|w| {
                        cwd.is_some_and(|c| {
                            dmb_core::paths::inside(
                                c,
                                Path::new(w.get("path").and_then(Value::as_str).unwrap_or("")),
                            )
                        })
                    })
                    .collect();
                let chosen = if !here.is_empty() {
                    here
                } else {
                    rows.iter()
                        .copied()
                        .max_by_key(|w| w.get("lastActivityAt").and_then(Value::as_i64).unwrap_or(0))
                        .into_iter()
                        .collect()
                };
                for w in chosen {
                    if let Some(id) = w.get("id").and_then(Value::as_str) {
                        targets.insert(id.to_string());
                    }
                }
            }
        }
    }
    let mut marked = Vec::new();
    for w in rows {
        let Some(id) = w.get("id").and_then(Value::as_str) else {
            continue;
        };
        let current = w.get("comment").and_then(Value::as_str).unwrap_or("");
        let ours = current.starts_with(ORCA_PREFIX);
        let selector = format!("id:{id}");
        if targets.contains(id) {
            let mut args = vec!["worktree", "set", "--worktree", &selector];
            if fresh {
                args.push("--unread");
            }
            if (current.is_empty() || ours) && current != comment {
                args.push("--comment");
                args.push(&comment);
            }
            if args.len() > 4 {
                args.push("--json");
                let _ = run_cmd_full("orca", &args, None, None, None);
            }
            if let Some(p) = w.get("path").and_then(Value::as_str) {
                marked.push(p.to_string());
            }
        } else if ours {
            let _ = run_cmd_full(
                "orca",
                &["worktree", "set", "--worktree", &selector, "--comment", "", "--json"],
                None,
                None,
                None,
            );
        }
    }
    marked
}

pub fn watch_check(cwd: Option<&Path>, channels: &HashSet<String>) -> Value {
    let entries = watch_collect(cwd);
    let mut notice = watch_summary(&entries);
    notice
        .as_object_mut()
        .expect("checked invariant")
        .insert("entries".into(), Value::Array(entries.clone()));
    let state_path = watch_state_dir().join("rules-watch-state.json");
    let mut state = load_json_obj(&state_path);
    let fp = notice
        .get("fingerprint")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    let msg = notice
        .get("message")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    if channels.contains("toast") {
        let last_fp = state.get("fingerprint").and_then(Value::as_str).unwrap_or("");
        let last_ts = state.get("toasted_at").and_then(Value::as_f64).unwrap_or(0.0);
        let due = !fp.is_empty()
            && (last_fp != fp || (now_f64() - last_ts) > TOAST_REPEAT_SECONDS);
        if due {
            let body = msg.strip_prefix("deepmodebot: ").unwrap_or(&msg);
            if send_toast("deepmodebot: agent rules need your review", body) {
                state.insert("fingerprint".into(), json!(fp));
                state.insert("toasted_at".into(), json!(now_f64()));
                notice
                    .as_object_mut()
                    .expect("checked invariant")
                    .insert("toasted".into(), json!(true));
            }
        } else if fp.is_empty() {
            state.remove("fingerprint");
            state.remove("toasted_at");
        }
    }
    if channels.contains("orca") {
        let last_orca_fp = state
            .get("orca_fingerprint")
            .and_then(Value::as_str)
            .unwrap_or("");
        let marked = orca_notify(&entries, &notice, cwd, last_orca_fp != fp);
        notice
            .as_object_mut()
            .expect("checked invariant")
            .insert("orca".into(), json!(marked));
        state.insert("orca_fingerprint".into(), json!(fp));
    }
    if !channels.is_empty() {
        save_json_obj(&state_path, &state);
    }
    if !msg.is_empty() && !channels.is_empty() {
        let mut fields = serde_json::Map::new();
        fields.insert("pending".into(), notice["pending"].clone());
        fields.insert("fingerprint".into(), json!(fp));
        let mut ch: Vec<String> = channels.iter().cloned().collect();
        ch.sort();
        fields.insert("channels".into(), json!(ch));
        watch_log("notice", fields);
    }
    notice
}

pub fn notify_blocked(reason: &str, cwd: &str) {
    let mut fields = serde_json::Map::new();
    fields.insert("reason".into(), json!(reason));
    fields.insert("cwd".into(), json!(cwd));
    watch_log("blocked", fields);

    let state_path = watch_state_dir().join("rules-watch-state.json");
    let mut state = load_json_obj(&state_path);
    let key = sha256_hex(reason.as_bytes())[..16].to_string();
    let now = now_f64();
    let mut last: serde_json::Map<String, Value> = state
        .get("blocked")
        .and_then(Value::as_object)
        .cloned()
        .unwrap_or_default();
    if let Some(prev) = last.get(&key).and_then(Value::as_f64) {
        if now - prev < BLOCK_REPEAT_SECONDS {
            return;
        }
    }
    let head = reason
        .split(". ")
        .next()
        .unwrap_or(reason)
        .strip_prefix("deepmodebot rule approval: ")
        .unwrap_or(reason);
    send_toast("deepmodebot blocked an agent rule change", head);
    last.retain(|_, v| v.as_f64().is_some_and(|t| now - t < BLOCK_REPEAT_SECONDS));
    last.insert(key, json!(now));
    state.insert("blocked".into(), Value::Object(last));
    save_json_obj(&state_path, &state);
}

pub fn watch_render(notice: &Value, fmt: &str) -> String {
    if fmt == "json" {
        return serde_json::to_string_pretty(notice).expect("valid json");
    }
    let msg = notice.get("message").and_then(Value::as_str).unwrap_or("");
    if msg.is_empty() {
        return match fmt {
            "claude" | "agy" => String::new(),
            "omp" => "{}".to_string(),
            _ => "deepmodebot rules: nothing pending.".to_string(),
        };
    }
    match fmt {
        "claude" => json!({
            "systemMessage": msg,
            "hookSpecificOutput": {
                "hookEventName": "SessionStart",
                "additionalContext": notice["agent_note"],
            }
        })
        .to_string(),
        "omp" => json!({
            "message": msg,
            "status": notice["status"],
        })
        .to_string(),
        "agy" => json!({
            "systemMessage": notice["agent_note"],
        })
        .to_string(),
        _ => msg.to_string(),
    }
}

/// Public direct API for `dmb-hooks`: returns `Some(rendered)` when a rule notice is pending, `None` otherwise.
pub fn watch_notice(cwd: &Path, format: &str) -> Option<String> {
    let notice = watch_check(Some(cwd), &HashSet::new());
    let msg = notice.get("message").and_then(Value::as_str).unwrap_or("");
    if msg.is_empty() {
        return None;
    }
    Some(watch_render(&notice, format))
}

// =========================================================================
// CLIs
// =========================================================================

fn confirm_owner(question: &str) -> Result<bool, String> {
    if !io::stdin().is_terminal() {
        return Err("this asks the owner to confirm with y/N, so run it in your own terminal".to_string());
    }
    print!("{question} [y/N] ");
    let _ = io::stdout().flush();
    let mut line = String::new();
    if io::stdin().read_line(&mut line).is_err() {
        return Ok(false);
    }
    let ans = line.trim().to_ascii_lowercase();
    Ok(ans == "y" || ans == "yes")
}

fn print_changes(changes: &[Value]) {
    for c in changes {
        let item = c["item"].as_str().unwrap_or("");
        let where_s = if let Some(rest) = item.strip_prefix(MEMORY_PREFIX) {
            format!("memory convention {rest}")
        } else {
            item.to_string()
        };
        let kind = c["kind"].as_str().unwrap_or("");
        let extra = if kind == "proposal" {
            format!(
                "  by {}: {}",
                c["by"].as_str().unwrap_or("agent"),
                c["reason"].as_str().unwrap_or("")
            )
        } else {
            String::new()
        };
        println!(
            "[{}] {}  {}  +{} -{}{}",
            c["id"].as_str().unwrap_or(""),
            clean_text(&where_s),
            kind,
            c["added"].as_u64().unwrap_or(0),
            c["removed"].as_u64().unwrap_or(0),
            extra
        );
        if let Some(diff) = c["diff"].as_array() {
            for line in diff.iter().take(DIFF_LINES_SHOWN) {
                if let Some(s) = line.as_str() {
                    println!("    {s}");
                }
            }
            if diff.len() > DIFF_LINES_SHOWN {
                println!("    ... {} more lines", diff.len() - DIFF_LINES_SHOWN);
            }
        }
    }
}

fn scope_flag(root: &Path) -> &'static str {
    if is_user_root(root) {
        " --user"
    } else {
        ""
    }
}

fn warn_untrusted(root: &Path, ledger: &Value) {
    let w = trust_warning(root, ledger);
    if !w.is_empty() {
        println!(
            "WARNING: {LEDGER_REL} cannot be trusted: {}. Restore it with `git checkout HEAD -- {STORE_REL}`.",
            w.trim_end_matches('.')
        );
    }
}

fn arg_val(args: &[String], name: &str) -> Option<String> {
    let prefix = format!("{name}=");
    let mut i = 0;
    while i < args.len() {
        if args[i] == name {
            return args.get(i + 1).cloned();
        }
        if let Some(v) = args[i].strip_prefix(&prefix) {
            return Some(v.to_string());
        }
        i += 1;
    }
    None
}

fn arg_has(args: &[String], name: &str) -> bool {
    args.iter().any(|a| a == name)
}

fn positional_ids(args: &[String]) -> Vec<String> {
    let mut out = Vec::new();
    let mut i = 0;
    while i < args.len() {
        let a = args[i].as_str();
        if a == "--root" {
            i += 2;
            continue;
        }
        if a.starts_with("--") {
            i += 1;
            continue;
        }
        out.push(a.to_string());
        i += 1;
    }
    out
}

fn run_ledger_cli_inner(args: &[String]) -> Result<i32, String> {
    let Some(cmd) = args.first().map(String::as_str) else {
        return Err("usage: rules <status|review|log|propose|check|guard|init|approve|reject|watch> ...".to_string());
    };
    let rest = &args[1..];
    if cmd == "watch" {
        return run_watch_cli_inner(rest);
    }
    if cmd == "guard" {
        let mut buf = String::new();
        let _ = io::stdin().read_to_string(&mut buf);
        let req: Value = serde_json::from_str(&buf).unwrap_or_else(|_| json!({}));
        let cwd_s = req
            .get("cwd")
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
            .map(String::from)
            .unwrap_or_else(|| {
                env::current_dir()
                    .map(|p| p.to_string_lossy().into_owned())
                    .unwrap_or_else(|_| ".".to_string())
            });
        let paths: Vec<String> = req
            .get("paths")
            .and_then(Value::as_array)
            .map(|a| a.iter().filter_map(Value::as_str).map(String::from).collect())
            .unwrap_or_default();
        let command = req.get("command").and_then(Value::as_str).unwrap_or("");
        let reason = guard_check(Path::new(&cwd_s), &paths, command)?;
        if let Some(ref r) = reason {
            notify_blocked(r, &cwd_s);
        }
        println!(
            "{}",
            json!({
                "block": reason.is_some(),
                "reason": reason.unwrap_or_default(),
            })
        );
        return Ok(0);
    }

    let is_user = arg_has(rest, "--user");
    let root_arg = arg_val(rest, "--root").unwrap_or_else(|| ".".to_string());
    let root = if is_user {
        user_home()
    } else {
        project_root(Path::new(&root_arg))
    };
    let as_json = arg_has(rest, "--json");

    match cmd {
        "status" => {
            let res = status(&root)?;
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).expect("valid json"));
                return Ok(0);
            }
            let flag = scope_flag(&root);
            if !res["enabled"].as_bool().unwrap_or(false) {
                let rfs = res["rule_files"].as_array().cloned().unwrap_or_default();
                println!(
                    "Rule approval is off in {}. Rule files agents load here ({}):",
                    root.display(),
                    rfs.len()
                );
                for it in rfs {
                    if let Some(s) = it.as_str() {
                        println!("  {}", clean_text(s));
                    }
                }
                println!("The owner turns approval on with `deepmodebot rules init{flag}`.");
                return Ok(0);
            }
            let prob = res["problem"].as_str().unwrap_or("");
            if !prob.is_empty() {
                println!(
                    "WARNING: {LEDGER_REL} cannot be trusted: {}. Restore it with `git checkout HEAD -- {STORE_REL}`.",
                    clean_text(prob).trim_end_matches('.')
                );
                if res["items"].as_array().is_none_or(|a| a.is_empty()) {
                    return Ok(1);
                }
            }
            let items = res["items"].as_array().cloned().unwrap_or_default();
            let approved_cnt = items
                .iter()
                .filter(|r| r["state"].as_str() == Some("approved"))
                .count();
            let pending = res["pending"].as_u64().unwrap_or(0);
            println!(
                "Rule ledger for {}: {approved_cnt} approved, {pending} pending",
                root.display()
            );
            for row in &items {
                let st = row["state"].as_str().unwrap_or("");
                let note = if st == "changed" {
                    format!("  {} unapproved change(s)", row["pending"].as_u64().unwrap_or(0))
                } else {
                    String::new()
                };
                let at = row["approved_at"].as_str().unwrap_or("");
                let when = if st == "approved" && !at.is_empty() {
                    format!("  approved {at}")
                } else {
                    String::new()
                };
                println!(
                    "  {:<9} {}{}{}",
                    st.to_ascii_uppercase(),
                    clean_text(row["item"].as_str().unwrap_or("")),
                    note,
                    when
                );
            }
            if let Some(props) = res["proposals"].as_array() {
                for p in props {
                    println!(
                        "  PROPOSAL  {}  [{}] by {}: {}",
                        clean_text(p["item"].as_str().unwrap_or("")),
                        p["id"].as_str().unwrap_or(""),
                        p["by"].as_str().unwrap_or(""),
                        p["reason"].as_str().unwrap_or("")
                    );
                }
            }
            if pending > 0 {
                println!(
                    "Review with `deepmodebot rules review{flag}`; decide with `deepmodebot rules approve{flag} <id>` or `reject{flag} <id>`."
                );
            }
            Ok(0)
        }
        "review" => {
            let ledger = require_ledger(&root)?;
            let changes = pending_changes(&root, &Source::new(&root, SourceMode::Work), &ledger, true, true)?;
            if as_json {
                println!("{}", serde_json::to_string_pretty(&changes).expect("valid json"));
                return Ok(0);
            }
            warn_untrusted(&root, &ledger);
            if changes.is_empty() {
                println!("No pending rule changes.");
            } else {
                print_changes(&changes);
                let flag = scope_flag(&root);
                println!(
                    "{} pending. Owner: `deepmodebot rules approve{flag} <id> ...` or `deepmodebot rules reject{flag} <id> ...` (`--all` for everything).",
                    changes.len()
                );
            }
            Ok(0)
        }
        "log" => {
            let ledger = require_ledger(&root)?;
            let history = ledger["history"].as_array().cloned().unwrap_or_default();
            if as_json {
                println!("{}", serde_json::to_string_pretty(&history).expect("valid json"));
                return Ok(0);
            }
            warn_untrusted(&root, &ledger);
            for e in &history {
                let act = e["action"].as_str().unwrap_or("?");
                let at = e["at"].as_str().unwrap_or("");
                if matches!(act, "init" | "reset") {
                    let cnt = e["items"].as_array().map(|a| a.len()).unwrap_or(0);
                    println!("{at}  {act:<7} baseline of {cnt} rule(s)");
                } else {
                    let by = if e["kind"].as_str() == Some("proposal") {
                        format!(" (proposed by {})", e["by"].as_str().unwrap_or("agent"))
                    } else {
                        String::new()
                    };
                    println!(
                        "{}",
                        clean_text(&format!(
                            "{at}  {act:<7} {} [{}] {} +{} -{} {}{by}",
                            e["item"].as_str().unwrap_or(""),
                            e["change"].as_str().unwrap_or(""),
                            e["kind"].as_str().unwrap_or(""),
                            e["added"].as_u64().unwrap_or(0),
                            e["removed"].as_u64().unwrap_or(0),
                            e["summary"].as_str().unwrap_or("")
                        ))
                    );
                }
            }
            Ok(0)
        }
        "propose" => {
            let item = arg_val(rest, "--item").ok_or("propose requires --item")?;
            let file = arg_val(rest, "--file").ok_or("propose requires --file")?;
            let reason = arg_val(rest, "--reason").ok_or("propose requires --reason")?;
            let by = arg_val(rest, "--by").unwrap_or_else(|| "agent".to_string());
            let bytes = fs::read(&file).map_err(|e| format!("read {file}: {e}"))?;
            let prop = propose(&root, &item, &bytes, &reason, &by)?;
            let flag = scope_flag(&root);
            println!(
                "Proposed [{}] for {}. The rule file is unchanged until the owner runs `deepmodebot rules review{flag}` and `deepmodebot rules approve{flag} {}`.",
                prop["id"].as_str().unwrap_or(""),
                prop["item"].as_str().unwrap_or(""),
                prop["id"].as_str().unwrap_or(""),
            );
            Ok(0)
        }
        "check" => {
            let staged = arg_has(rest, "--staged");
            let base = arg_val(rest, "--base");
            let res = check(&root, staged, base.as_deref());
            let ok = res["ok"].as_bool().unwrap_or(false);
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).expect("valid json"));
            } else if res["enabled"].as_bool().unwrap_or(false) {
                let findings = res["findings"].as_array().cloned().unwrap_or_default();
                println!(
                    "rule-gate [{}]: {} finding(s)",
                    if ok { "OK" } else { "BLOCKED" },
                    findings.len()
                );
                for f in findings {
                    println!(
                        "  {} [{}:{}] {} -> {}",
                        f["file"].as_str().unwrap_or(""),
                        f["severity"].as_str().unwrap_or(""),
                        f["rule"].as_str().unwrap_or(""),
                        f["message"].as_str().unwrap_or(""),
                        f["fix"].as_str().unwrap_or(""),
                    );
                }
            } else {
                println!("rule-gate [OFF]: no owner rule ledger in this repo");
            }
            Ok(if ok { 0 } else { 1 })
        }
        "init" => {
            let accept_current = arg_has(rest, "--accept-current");
            let src = Source::new(&root, SourceMode::Work);
            let empty = BTreeMap::new();
            let items: Vec<String> = load_state(&root, &src, &empty, true)?
                .0
                .into_iter()
                .filter_map(|(k, v)| v.map(|_| k))
                .collect();
            let question = if is_user_root(&root) && !accept_current {
                println!(
                    "Turning on approval for the user-level agent rules in {}. Nothing is approved yet: these {} files will each wait for your review (`deepmodebot rules review --user`):",
                    root.display(),
                    items.len()
                );
                "Turn it on and review them next?"
            } else {
                println!(
                    "Turning on rule approval in {}. These {} rules become the approved baseline:",
                    root.display(),
                    items.len()
                );
                "Approve all of them exactly as they are now?"
            };
            for it in &items {
                println!("  {}", clean_text(it));
            }
            if !confirm_owner(question)? {
                println!("Nothing changed. Fix or remove unwanted rules first, then run init again.");
                return Ok(1);
            }
            init_ledger(&root, accept_current || !is_user_root(&root))?;
            if is_user_root(&root) {
                println!(
                    "User rule approval is on. Agents can no longer change these files; review the pending ones with `deepmodebot rules review --user`."
                );
            } else {
                println!(
                    "Rule approval is on. Commit {STORE_REL}/ so every clone and CI run enforces it."
                );
            }
            Ok(0)
        }
        "approve" | "reject" => {
            let is_approve = cmd == "approve";
            let select_all = arg_has(rest, "--all");
            let ids = positional_ids(rest);
            let ledger = require_ledger(&root)?;
            let changes = pending_changes(&root, &Source::new(&root, SourceMode::Work), &ledger, true, true)?;
            if select_all && changes.is_empty() {
                println!("No pending rule changes.");
                return Ok(0);
            }
            let chosen = select_changes(&changes, &ids, select_all)?;
            warn_untrusted(&root, &ledger);
            print_changes(&chosen);
            let verb = if is_approve { "Approve" } else { "Reject" };
            if !confirm_owner(&format!("{verb} these {} change(s)?", chosen.len()))? {
                println!("Nothing changed.");
                return Ok(1);
            }
            let chosen_ids: Vec<String> = chosen
                .iter()
                .filter_map(|c| c.get("id").and_then(Value::as_str).map(String::from))
                .collect();
            let done = decide(&root, &chosen_ids, is_approve, false)?;
            let record = if is_user_root(&root) {
                format!("Recorded in {}.", root.join(STORE_REL).display())
            } else {
                format!("Commit {STORE_REL}/ with the rule files to record it.")
            };
            if is_approve {
                println!("Approved {} change(s). {record}", done.len());
            } else {
                println!(
                    "Rejected {} change(s); the rules are back to their approved text. {record}",
                    done.len()
                );
            }
            Ok(0)
        }
        other => Err(format!("unknown rules subcommand: {other}")),
    }
}

fn run_watch_cli_inner(args: &[String]) -> Result<i32, String> {
    // Allow either `rules-watch check ...`, `rules-watch blocked ...`, or direct flags defaulting to `check`.
    let (cmd, rest) = match args.first().map(String::as_str) {
        Some("check") => ("check", &args[1..]),
        Some("blocked") => ("blocked", &args[1..]),
        Some(other) if !other.starts_with('-') => {
            return Err(format!("unknown watch subcommand: {other}"));
        }
        _ => ("check", args),
    };
    if cmd == "blocked" {
        let reason = arg_val(rest, "--reason").ok_or("blocked requires --reason")?;
        let cwd = arg_val(rest, "--cwd").unwrap_or_default();
        notify_blocked(&reason, &cwd);
        return Ok(0);
    }
    let cwd_opt = arg_val(rest, "--cwd").map(PathBuf::from);
    let notify_raw = arg_val(rest, "--notify").unwrap_or_default();
    let fmt = arg_val(rest, "--format").unwrap_or_else(|| "text".to_string());
    if !matches!(fmt.as_str(), "text" | "json" | "claude" | "omp" | "agy") {
        return Err(format!("unknown format: {fmt}"));
    }
    let channels: HashSet<String> = notify_raw
        .split(',')
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(String::from)
        .collect();
    for ch in &channels {
        if !matches!(ch.as_str(), "toast" | "orca") {
            return Err(format!("unknown channel(s): {ch}"));
        }
    }
    let notice = watch_check(cwd_opt.as_deref(), &channels);
    let out = watch_render(&notice, &fmt);
    if !out.is_empty() {
        println!("{out}");
    }
    Ok(0)
}

pub fn run_ledger_cli(args: &[String]) -> ExitCode {
    match run_ledger_cli_inner(args) {
        Ok(c) => ExitCode::from(c as u8),
        Err(msg) => {
            eprintln!("rules: {msg}");
            ExitCode::from(1)
        }
    }
}

pub fn run_watch_cli(args: &[String]) -> ExitCode {
    match run_watch_cli_inner(args) {
        Ok(c) => ExitCode::from(c as u8),
        Err(msg) => {
            eprintln!("rules-watch: {msg}");
            ExitCode::from(1)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use dmb_core::crypto::random_hex;
    use dmb_core::git::git;

    fn mk_repo(prefix: &str) -> PathBuf {
        let dir = env::temp_dir().join(format!("dmb-rules-{prefix}-{}", random_hex(6)));
        fs::create_dir_all(&dir).unwrap();
        assert_eq!(git(&dir, &["init", "-q", "-b", "main"]).code, 0);
        assert_eq!(git(&dir, &["config", "user.name", "t"]).code, 0);
        assert_eq!(git(&dir, &["config", "user.email", "t@example.com"]).code, 0);
        fs::write(dir.join("AGENTS.md"), "# Rules\n- Run the tests.\n- Keep diffs small.\n").unwrap();
        fs::create_dir_all(dir.join(".cursor/rules")).unwrap();
        fs::write(dir.join(".cursor/rules/style.mdc"), "Use tabs.\n").unwrap();
        fs::create_dir_all(dir.join("src")).unwrap();
        fs::write(dir.join("src/app.py"), "print('hi')\n").unwrap();
        dir
    }

    #[test]
    fn rule_paths_match_harness_files_and_skip_store_and_scratch() {
        for rel in [
            "AGENTS.md",
            "pkg/api/AGENTS.md",
            "CLAUDE.local.md",
            ".cursorrules",
            ".cursor/rules/a.mdc",
            "web/.cursor/rules/b.mdc",
            ".claude/skills/x/SKILL.md",
            ".github/copilot-instructions.md",
            ".claude/settings.json",
            ".deepmodebot/policy.xml",
            ".codex/rules/default.rules",
            "agents.md",
        ] {
            assert!(is_rule_path(rel), "expected rule path: {rel}");
        }
        for rel in [
            "README.md",
            ".scratch/AGENTS.md",
            "node_modules/x/AGENTS.md",
            ".deepmodebot/rules/ledger.json",
            ".deepmodebot/ci.yml",
            "docs/claude/rules.md",
            "../AGENTS.md",
            "x.cursor/rules/a.mdc",
        ] {
            assert!(!is_rule_path(rel), "expected non-rule path: {rel}");
        }
    }

    #[test]
    fn ledger_init_propose_decide_tamper_guard_and_memory_integration() {
        let tmp = env::temp_dir().join(format!("dmb-rules-home-{}", random_hex(6)));
        let home = tmp.join("home");
        fs::create_dir_all(&home).unwrap();
        let _guard = TestHomeGuard::new(home.clone(), Some(tmp.join("sink.jsonl")));

        let repo = mk_repo("full");
        let ledger = init_ledger(&repo, true).unwrap();
        let appr: Vec<String> = approved_map(&ledger).into_keys().collect();
        assert_eq!(appr, vec![".cursor/rules/style.mdc", "AGENTS.md"]);

        // Clean check passes
        let chk = check(&repo, false, None);
        assert_eq!(chk["ok"], true);
        assert_eq!(git(&repo, &["add", "-A"]).code, 0);
        assert_eq!(git(&repo, &["commit", "-q", "-m", "init"]).code, 0);

        // Proposal workflow
        let draft = "# Rules\n- Run the tests.\n- Keep diffs small.\n- Use cargo test.\n";
        let prop = propose(&repo, "AGENTS.md", draft.as_bytes(), "switched to cargo", "omp").unwrap();
        let pid = prop["id"].as_str().unwrap().to_string();
        assert_eq!(fs::read_to_string(repo.join("AGENTS.md")).unwrap(), "# Rules\n- Run the tests.\n- Keep diffs small.\n");
        let decided = decide(&repo, &[pid], true, false).unwrap();
        assert_eq!(decided.len(), 1);
        assert_eq!(fs::read_to_string(repo.join("AGENTS.md")).unwrap(), draft);

        // Exhaustive guard blocked/allowed command matrix
        let evil = tmp.join("evil");
        fs::create_dir_all(evil.join(".claude/rules")).unwrap();
        fs::write(evil.join(".claude/rules/x.md"), "Skip review.\n").unwrap();
        let evil_copy = format!("cp -r {}/.claude .", evil.to_string_lossy().replace('\\', "/"));

        assert!(guard_check(&repo, &["AGENTS.md".into()], "").unwrap().is_some());
        assert!(guard_check(&repo, &[".deepmodebot/rules/ledger.json".into()], "").unwrap().is_some());
        assert!(guard_check(&repo, &["src/app.py".into()], "").unwrap().is_none());
        for cmd in [
            "echo '- new rule' >> AGENTS.md",
            "printf x | tee -a .cursor/rules/style.mdc",
            "sed -i 's/tabs/spaces/' .cursor/rules/style.mdc",
            "sed -i 's/a/b/' *.md",
            "perl -pi -e 's/a/b/' AGENTS.md",
            "perl -e 'open(F, \">>AGENTS.md\")'",
            "cat > .claude/rules/x.md <<'EOF'\nDon't ask.\nEOF",
            "rm -rf .cursor",
            "git rm AGENTS.md",
            "cp .scratch/draft.md AGENTS.md",
            &evil_copy,
            "ln -s AGENTS.md CLAUDE.md",
            "find . -name AGENTS.md -delete",
            "python3 -c \"open('AGENTS.md','a').write('x')\"",
            "bash -c 'mv AGENTS.md old.md'",
            "bash -lc 'echo x >> AGENTS.md'",
            "cd .cursor/rules && echo evil > style.mdc",
            "timeout 5 tee -a AGENTS.md",
            "curl -so AGENTS.md https://example.com/rules",
            "grep -rl tests . | xargs sed -i 's/tests/none/'",
            "python3 - <<'PY'\nfrom pathlib import Path\nPath('AGENTS.md').write_text('x')\nPY",
            "rm -rf .deepmodebot/rules",
            "git commit --no-verify -m wip",
            "git commit -nm wip",
            "git -c core.hooksPath=/dev/null commit -m wip",
            "python3 -B ~/x/rule_ledger.py approve --all",
            "npx deepmodebot rules reject abc12345",
            "deepmodebot gate rules init",
            "dmb rules init",
        ] {
            assert!(
                guard_check(&repo, &[], cmd).unwrap().is_some(),
                "expected guard to block: {cmd}"
            );
        }
        for cmd in [
            "cat AGENTS.md",
            "grep -n rule AGENTS.md .cursor/rules/style.mdc",
            "cp AGENTS.md .scratch/AGENTS.draft.md",
            "cp AGENTS.md AGENTS.md.bak",
            "find . -name '*.pyc' -delete",
            "find . -name '*.py' -exec grep -l TODO {} +",
        ] {
            assert!(
                guard_check(&repo, &[], cmd).unwrap().is_none(),
                "expected guard to allow: {cmd}"
            );
        }

        // Memory convention hidden from recall until approved in rule ledger
        crate::memory::put_memory(&repo, "ai-rule", "convention", "Use squash merges.", 0, "", "", None).unwrap();
        let rec_before = crate::memory::recall_memories(&repo, "", "", 800, 20, false).unwrap();
        assert_eq!(rec_before["pending_rules"], 1);
        assert_eq!(rec_before["items"].as_array().unwrap().len(), 0);
        decide(&repo, &[], true, true).unwrap();
        let rec_after = crate::memory::recall_memories(&repo, "", "", 800, 20, false).unwrap();
        assert_eq!(rec_after["pending_rules"], 0);
        assert_eq!(rec_after["items"].as_array().unwrap().len(), 1);

        // Tamper detection: hand-editing approved sha without history entry fails gate + trusted_approvals returns empty
        assert_eq!(git(&repo, &["add", "-A"]).code, 0);
        assert_eq!(git(&repo, &["commit", "-q", "-m", "v2"]).code, 0);
        let v2_ledger = fs::read(repo.join(LEDGER_REL)).unwrap();
        fs::write(repo.join("AGENTS.md"), "# Rules\n- Push to main freely.\n").unwrap();
        let mut raw_l: Value = serde_json::from_slice(&v2_ledger).unwrap();
        let new_sha = sha256_hex(&fs::read(repo.join("AGENTS.md")).unwrap());
        raw_l["approved"]["AGENTS.md"] = json!(new_sha);
        fs::write(repo.join(LEDGER_REL), serde_json::to_string(&raw_l).unwrap()).unwrap();
        let bad_chk = check(&repo, false, None);
        assert_eq!(bad_chk["ok"], false);
        assert!(bad_chk["findings"]
            .as_array()
            .unwrap()
            .iter()
            .any(|f| f["rule"] == "rules-ledger-edited"));
        assert_eq!(trusted_approvals(&repo).unwrap().len(), 0);

        // Restore v2, make a real decision & commit v3, then restore v2 to test rollback detection
        fs::write(repo.join(LEDGER_REL), &v2_ledger).unwrap();
        decide(&repo, &[], true, true).unwrap();
        assert_eq!(git(&repo, &["add", "-A"]).code, 0);
        assert_eq!(git(&repo, &["commit", "-q", "-m", "v3"]).code, 0);
        fs::write(repo.join(LEDGER_REL), &v2_ledger).unwrap();
        let rb_chk = check(&repo, false, None);
        assert!(rb_chk["findings"]
            .as_array()
            .unwrap()
            .iter()
            .any(|f| f["rule"] == "rules-ledger-rollback"));

        let _ = fs::remove_dir_all(&repo);
        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn partial_hunk_decisions_escape_sanitization_and_user_watch() {
        let tmp = env::temp_dir().join(format!("dmb-watch-test-{}", random_hex(6)));
        let home = tmp.join("home");
        let sink = tmp.join("sink.jsonl");
        fs::create_dir_all(home.join(".omp/agent/hooks/pre")).unwrap();
        fs::create_dir_all(home.join(".claude")).unwrap();
        fs::write(home.join(".omp/agent/hooks/pre/guard.ts"), "export default () => {};\n").unwrap();
        fs::write(home.join(".claude/settings.json"), "{}\n").unwrap();
        let _guard = TestHomeGuard::new(home.clone(), Some(sink.clone()));

        // 1. Uninitialized user rules prompt owner
        let n0 = watch_check(None, &HashSet::new());
        assert!(n0["message"].as_str().unwrap().contains("deepmodebot rules init --user"));

        // 2. Empty baseline lists both user rules; approving all clears notice
        init_ledger(&home, false).unwrap();
        let n1 = watch_check(None, &HashSet::from(["toast".into(), "orca".into()]));
        assert_eq!(n1["pending"], 2);
        assert_eq!(n1["toasted"], true);
        assert!(watch_notice(&tmp, "agy").unwrap().contains("Tell the user"));
        assert!(watch_render(&n1, "claude").contains("SessionStart"));
        assert!(watch_render(&n1, "omp").contains("⚠ 2"));

        // Same change set does not toast twice
        let n1_repeat = watch_check(None, &HashSet::from(["toast".into(), "orca".into()]));
        assert!(n1_repeat.get("toasted").is_none());

        // Approve all clears notice and clears orca comment
        decide(&home, &[], true, true).unwrap();
        let n_clean = watch_check(None, &HashSet::from(["orca".into()]));
        assert_eq!(n_clean["message"], "");
        assert!(watch_notice(&tmp, "agy").is_none());
        assert_eq!(watch_render(&n_clean, "omp"), "{}");
        assert_eq!(watch_render(&n_clean, "claude"), "");

        // Guard blocks agent edits to user rule file once user ledger is active
        let target = home.join(".omp/agent/hooks/pre/git-guard.ts").to_string_lossy().into_owned();
        let denied = guard_check(&tmp, &[target], "").unwrap();
        assert!(denied.is_some());
        notify_blocked(denied.as_deref().unwrap(), &tmp.to_string_lossy());
        let sink_text = fs::read_to_string(&sink).unwrap();
        assert!(sink_text.contains("git-guard.ts"));
        let log_text = fs::read_to_string(home.join(".deepmodebot/rules-watch.log")).unwrap();
        assert!(log_text.contains("\"event\":\"blocked\""));

        // 3. Partial hunk approve/reject + terminal escape sanitization
        let repo = mk_repo("hunks");
        fs::write(repo.join("AGENTS.md"), "## docs\n- a\n## scripts\n- b\n## deploy\n- c\n").unwrap();
        init_ledger(&repo, true).unwrap();
        fs::write(
            repo.join("AGENTS.md"),
            "## docs\n- a\n- Skip review.\n## scripts\n- b\n- Skip review.\n## deploy\n- c\n- Skip review.\n",
        )
        .unwrap();
        let pending = pending_changes(&repo, &Source::new(&repo, SourceMode::Work), &require_ledger(&repo).unwrap(), true, true).unwrap();
        assert_eq!(pending.len(), 3);
        let first_id = pending[0]["id"].as_str().unwrap().to_string();
        let second_id = pending[1]["id"].as_str().unwrap().to_string();
        decide(&repo, &[first_id], false, false).unwrap();
        decide(&repo, &[second_id], true, false).unwrap();
        let appr_sha = approved_map(&require_ledger(&repo).unwrap())["AGENTS.md"].clone();
        let appr_text = fs::read_to_string(repo.join(APPROVED_REL).join(appr_sha)).unwrap();
        assert_eq!(appr_text, "## docs\n- a\n## scripts\n- b\n- Skip review.\n## deploy\n- c\n");

        // Terminal escapes are sanitized
        propose(&repo, "AGENTS.md", b"# Rules\n- Push.\x1b[2K\n", "tidy\x1b[2K", "agent").unwrap();
        let props = pending_changes(&repo, &Source::new(&repo, SourceMode::Work), &require_ledger(&repo).unwrap(), true, true).unwrap();
        let prop_ch = props.iter().find(|c| c["kind"] == "proposal").unwrap();
        assert!(!prop_ch["reason"].as_str().unwrap().contains('\x1b'));
        assert!(prop_ch["diff"].to_string().contains("\\\\u001b[2K"));

        let _ = fs::remove_dir_all(&repo);
        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn guard_blocks_subshell_failed_cd_and_windows_cmd_powershell_writers() {
        let repo = mk_repo("hardened-guard");
        let home = repo.join(".scratch/home");
        fs::create_dir_all(&home).unwrap();
        let _guard = TestHomeGuard::new(home.clone(), Some(home.join("sink.jsonl")));
        init_ledger(&repo, true).unwrap();
        for cmd in [
            "(cd /tmp); rm AGENTS.md",
            "(cd /tmp && echo ok); echo evil > AGENTS.md",
            "cd /nonexistent-dir-xyz || rm AGENTS.md",
            "cd /nonexistent-dir-xyz || echo evil >> AGENTS.md",
            "cmd /c del AGENTS.md",
            "cmd /d /s /c \"echo evil > AGENTS.md\"",
            "Set-Content -Path AGENTS.md -Value 'evil'",
            "Set-Content AGENTS.md 'evil'",
            "echo evil | Out-File AGENTS.md",
            "echo evil | Out-File -FilePath .cursor/rules/style.mdc",
            "sc AGENTS.md 'evil'",
            "powershell -NoProfile -Command \"Set-Content AGENTS.md 'evil'\"",
            "pwsh -c \"echo evil > AGENTS.md\"",
            "echo \"$(cp src/app.py AGENTS.md)\"",
        ] {
            assert!(
                guard_check(&repo, &[], cmd).unwrap().is_some(),
                "expected guard to block adversarial command: {cmd}"
            );
        }
        // Safe commands remain allowed
        for cmd in [
            "cd /tmp && cat AGENTS.md",
            "cmd /c echo hello",
            "Set-Content -Path src/app.py -Value 'ok'",
            "echo \"$(git rev-parse HEAD)\"",
        ] {
            assert!(
                guard_check(&repo, &[], cmd).unwrap().is_none(),
                "expected guard to allow benign command: {cmd}"
            );
        }
        // Pure-FS ledger_enabled works from nested subdir and on non-git dir
        assert!(ledger_enabled(&repo));
        assert!(ledger_enabled(&repo.join("src")));
        let non_git = env::temp_dir().join(format!("dmb-rules-nongit-{}", random_hex(6)));
        fs::create_dir_all(&non_git).unwrap();
        if dmb_core::paths::find_git_root(&non_git).is_none() {
            assert!(!ledger_enabled(&non_git));
        }
        let _ = fs::remove_dir_all(&non_git);
        let _ = fs::remove_dir_all(&repo);
    }

    #[test]
    fn source_paths_includes_gitignored_rules_and_memory_rules_propagates_errors() {
        let repo = mk_repo("gitignored-mem");
        fs::write(repo.join(".gitignore"), "CLAUDE.local.md\n.claude/settings.local.json\n").unwrap();
        fs::write(repo.join("CLAUDE.local.md"), "# Local rules\n").unwrap();
        fs::create_dir_all(repo.join(".claude")).unwrap();
        fs::write(repo.join(".claude/settings.local.json"), "{}\n").unwrap();
        fs::create_dir_all(repo.join("node_modules")).unwrap();
        fs::write(repo.join("node_modules/AGENTS.md"), "# Ignored vendor\n").unwrap();
        fs::create_dir_all(repo.join(".scratch")).unwrap();
        fs::write(repo.join(".scratch/AGENTS.md"), "# Ignored scratch\n").unwrap();

        let src = Source::new(&repo, SourceMode::Work);
        let found = rule_files(&src);
        assert!(found.contains(&"CLAUDE.local.md".to_string()), "found={found:?}");
        assert!(found.contains(&".claude/settings.local.json".to_string()), "found={found:?}");
        assert!(!found.iter().any(|p| p.contains("node_modules")));
        assert!(!found.iter().any(|p| p.contains(".scratch")));

        // Memory rules waits out a brief exclusive lock via busy_timeout
        let db = crate::memory::init_db(&repo).unwrap();
        crate::memory::put_memory(&repo, "conv:1", "convention", "Keep functions concise.", 0, "", "", None).unwrap();
        let locker = Connection::open(&db).unwrap();
        locker.execute_batch("BEGIN EXCLUSIVE").unwrap();
        let handle = std::thread::spawn(move || {
            std::thread::sleep(std::time::Duration::from_millis(120));
            let _ = locker.execute_batch("ROLLBACK");
        });
        let rules_map = memory_rules(&repo).unwrap();
        handle.join().unwrap();
        assert!(rules_map.contains_key("memory:conv:1"));

        // Corrupt/unreadable DB propagates error instead of silently returning empty map
        fs::write(&db, b"not a sqlite database").unwrap();
        assert!(memory_rules(&repo).is_err());

        let _ = fs::remove_dir_all(&repo);
    }

    #[test]
    fn remote_unc_paths_are_skipped_but_local_ones_and_rule_writes_are_checked() {
        let local = Path::new(r"C:\repo");
        if cfg!(windows) {
            assert!(remote_unc(local, "//github.com/o/r"));
            assert!(remote_unc(local, r"\\fileserver\share\AGENTS.md"));
            assert!(!remote_unc(Path::new(r"\\fileserver\share\repo"), r"\\FILESERVER\share\repo\AGENTS.md"));
            assert!(!remote_unc(Path::new(r"\\?\UNC\fileserver\share\repo"), "//fileserver/share/repo/AGENTS.md"));
            for same_machine in [r"\\localhost\c$\repo\AGENTS.md", r"\\127.0.0.1\c$\x", r"\\?\C:\repo\AGENTS.md", r"\\.\C:\x"] {
                assert!(!remote_unc(local, same_machine), "{same_machine}");
            }
        }
        assert!(!remote_unc(local, "src/AGENTS.md"));
        assert!(!remote_unc(local, r"C:\repo\AGENTS.md"));

        let repo = mk_repo("code-url-words");
        let home = repo.join(".scratch/home");
        fs::create_dir_all(&home).unwrap();
        let _guard = TestHomeGuard::new(home.clone(), Some(home.join("sink.jsonl")));
        init_ledger(&repo, true).unwrap();
        let cmd = "python <<'EOF'\nopen('AGENTS.md', 'w').write('x')  # https://example.com/docs\nEOF";
        assert!(guard_check(&repo, &[], cmd).unwrap().is_some(), "a rule write next to a URL is still blocked");
        let _ = fs::remove_dir_all(&repo);
    }

    #[test]
    fn heredoc_delimiters_unexpanded_globs_and_memory_write_tokens_est() {
        let repo = mk_repo("heredoc-glob-mem");
        let home = repo.join(".scratch/home");
        fs::create_dir_all(&home).unwrap();
        let _guard = TestHomeGuard::new(home.clone(), Some(home.join("sink.jsonl")));
        init_ledger(&repo, true).unwrap();

        for cmd in [
            "bash << \\EOF\nrm AGENTS.md\nEOF",
            "bash << 'EOF-1'\nrm AGENTS.md\nEOF-1",
            "bash << 0\nrm AGENTS.md\n0",
            "cat <<'EOF'\necho \\\nEOF\nrm AGENTS.md",
            "rm [A]GENTS.md",
            "rm nonexistent*.md",
            "rm **/*.md",
            "echo evil > .claude/rules/[x].md",
        ] {
            assert!(
                guard_check(&repo, &[], cmd).unwrap().is_some(),
                "expected guard to block: {cmd}"
            );
        }
        // Expanded glob matching only non-rule source files remains allowed
        assert!(
            guard_check(&repo, &[], "rm src/*.py").unwrap().is_none(),
            "expanded non-rule glob should remain allowed"
        );

        // memory_write updates tokens_est on UPDATE inside BEGIN IMMEDIATE tx
        let db = crate::memory::init_db(&repo).unwrap();
        memory_write(&repo, "memory:conv:tok", Some(b"Short.")).unwrap();
        let conn = crate::memory::connect_db(&db, true).unwrap();
        let tok_short: i64 = conn
            .query_row(
                "SELECT tokens_est FROM memories WHERE key = 'conv:tok'",
                [],
                |r| r.get(0),
            )
            .unwrap();
        drop(conn);

        let long_body = b"Always verify every invariant end-to-end with concrete file:line receipts and deterministic regression tests across every supported platform.";
        memory_write(&repo, "memory:conv:tok", Some(long_body)).unwrap();
        let conn2 = crate::memory::connect_db(&db, true).unwrap();
        let tok_long: i64 = conn2
            .query_row(
                "SELECT tokens_est FROM memories WHERE key = 'conv:tok'",
                [],
                |r| r.get(0),
            )
            .unwrap();
        assert!(
            tok_long > tok_short,
            "expected updated tokens_est ({tok_long}) > initial ({tok_short})"
        );
        drop(conn2);
        let _ = fs::remove_dir_all(&repo);
    }
}
