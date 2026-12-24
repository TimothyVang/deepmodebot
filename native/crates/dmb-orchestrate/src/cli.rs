use dmb_core::paths::{atomic_write_bytes as core_atomic_write_bytes, home_dir, inside, norm_compare_key, real_path};
use dmb_core::process::{kill_process_tree, new_command, CmdResult};
use dmb_core::windows_job::JobGuard;
use regex::Regex;
use std::collections::BTreeMap;
use std::fs;
use std::io::{self, Read, Write};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::{mpsc, Arc, Mutex, OnceLock};
use std::thread;
use std::time::{Duration, Instant};

pub fn slug_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[a-z0-9]+(?:-[a-z0-9]+)*$").expect("slug regex"))
}

pub fn is_valid_slug(slug: &str) -> bool {
    slug_re().is_match(slug)
}

pub fn is_symlink_or_junction(path: &Path) -> bool {
    match fs::symlink_metadata(path) {
        Ok(meta) => {
            if meta.file_type().is_symlink() {
                return true;
            }
            #[cfg(windows)]
            {
                use std::os::windows::fs::MetadataExt;
                const FILE_ATTRIBUTE_REPARSE_POINT: u32 = 0x0400;
                if (meta.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
                    return true;
                }
            }
            false
        }
        Err(_) => false,
    }
}

pub fn reject_unsafe_root(root_arg: &Path) -> Result<PathBuf, String> {
    if is_symlink_or_junction(root_arg) {
        return Err(format!("project root cannot be a symlink: {}", root_arg.display()));
    }
    let resolved = real_path(root_arg);
    if !resolved.is_dir() {
        return Err(format!("project root does not exist: {}", resolved.display()));
    }
    if resolved.parent().is_none() {
        return Err(format!("refusing filesystem root as project root: {}", resolved.display()));
    }
    let resolved_key = norm_compare_key(&resolved);
    let mut forbidden = vec![
        norm_compare_key(&home_dir()),
        norm_compare_key(&std::env::temp_dir()),
    ];
    for extra in ["/tmp", "/var/tmp", "/private/tmp"] {
        let p = Path::new(extra);
        if p.exists() {
            forbidden.push(norm_compare_key(p));
        }
    }
    if forbidden.iter().any(|f| f == &resolved_key) {
        return Err(format!(
            "refusing home or system temp directory as project root: {}",
            resolved.display()
        ));
    }
    Ok(resolved)
}

pub fn ensure_contained(target: &Path, root: &Path) -> Result<PathBuf, String> {
    let resolved_root = reject_unsafe_root(root)?;
    if is_symlink_or_junction(target) {
        return Err(format!("refusing symlink path: {}", target.display()));
    }
    let resolved_target = real_path(target);
    if !inside(&resolved_target, &resolved_root) {
        return Err(format!(
            "path {} escapes project root {}",
            resolved_target.display(),
            resolved_root.display()
        ));
    }
    if let Ok(rel) = resolved_target.strip_prefix(&resolved_root) {
        let mut probe = resolved_root.clone();
        for part in rel.components() {
            probe.push(part.as_os_str());
            if is_symlink_or_junction(&probe) {
                return Err(format!(
                    "refusing symlink component inside root: {}",
                    probe.display()
                ));
            }
        }
    }
    Ok(resolved_target)
}

pub fn atomic_write_bytes_contained(target: &Path, content: &[u8], root: &Path) -> Result<(), String> {
    let safe_target = ensure_contained(target, root)?;
    if let Some(parent) = safe_target.parent() {
        let safe_parent = ensure_contained(parent, root)?;
        fs::create_dir_all(&safe_parent).map_err(|e| e.to_string())?;
    }
    core_atomic_write_bytes(&safe_target, content).map_err(|e| e.to_string())
}

pub fn atomic_write_text_contained(target: &Path, content: &str, root: &Path) -> Result<(), String> {
    atomic_write_bytes_contained(target, content.as_bytes(), root)
}

pub fn ensure_scratch_gitignore(root: &Path) -> Result<PathBuf, String> {
    let scratch = ensure_contained(&root.join(".scratch"), root)?;
    fs::create_dir_all(&scratch).map_err(|e| e.to_string())?;
    let gi = ensure_contained(&scratch.join(".gitignore"), root)?;
    if !gi.exists() {
        atomic_write_text_contained(&gi, "*\n!.gitignore\n", root)?;
    }
    Ok(scratch)
}

pub fn run_git(root: &Path, args: &[&str]) -> CmdResult {
    let mut cmd = new_command("git");
    cmd.env("GIT_OPTIONAL_LOCKS", "0");
    cmd.args(["-c", "core.quotePath=false", "-C"]);
    cmd.arg(root);
    cmd.args(args);
    cmd.stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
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

pub fn is_git_root_or_worktree(root: &Path) -> bool {
    if root.join(".git").exists() {
        return true;
    }
    let res = run_git(root, &["rev-parse", "--show-toplevel"]);
    if res.code != 0 {
        return false;
    }
    let top = PathBuf::from(res.stdout.trim());
    norm_compare_key(&top) == norm_compare_key(root)
}

pub fn count_file_lines(path: &Path) -> usize {
    let Ok(data) = fs::read(path) else {
        return 0;
    };
    if data.is_empty() || data.iter().take(8192).any(|&b| b == 0) {
        return 0;
    }
    let newlines = data.iter().filter(|&&b| b == b'\n').count();
    newlines + usize::from(!data.ends_with(b"\n"))
}

pub fn read_stdin_to_string() -> Result<String, String> {
    let mut buf = String::new();
    io::stdin()
        .read_to_string(&mut buf)
        .map_err(|e| format!("failed to read stdin: {e}"))?;
    Ok(buf)
}

pub fn shlex_split(input: &str) -> Result<Vec<String>, String> {
    let mut tokens = Vec::new();
    let mut cur = String::new();
    let mut in_token = false;
    let mut quote: Option<char> = None;
    let mut chars = input.chars().peekable();

    while let Some(ch) = chars.next() {
        match quote {
            Some('\'') => {
                if ch == '\'' {
                    quote = None;
                } else {
                    cur.push(ch);
                }
            }
            Some('"') => {
                if ch == '"' {
                    quote = None;
                } else if ch == '\\' {
                    if let Some(&next) = chars.peek() {
                        if matches!(next, '"' | '\\' | '$' | '`' | '\n') {
                            cur.push(chars.next().expect("checked invariant"));
                        } else {
                            cur.push('\\');
                        }
                    } else {
                        return Err("unterminated escape in double-quoted string".to_string());
                    }
                } else {
                    cur.push(ch);
                }
            }
            None => {
                if ch.is_whitespace() {
                    if in_token {
                        tokens.push(std::mem::take(&mut cur));
                        in_token = false;
                    }
                } else if ch == '\'' || ch == '"' {
                    quote = Some(ch);
                    in_token = true;
                } else if ch == '\\' {
                    in_token = true;
                    if let Some(next) = chars.next() {
                        if next != '\n' {
                            cur.push(next);
                        }
                    } else {
                        cur.push('\\');
                    }
                } else {
                    in_token = true;
                    cur.push(ch);
                }
            }
            Some(_) => unreachable!(),
        }
    }

    if quote.is_some() {
        return Err("unclosed quote in command string".to_string());
    }
    if in_token {
        tokens.push(cur);
    }
    Ok(tokens)
}

pub fn shlex_join(words: &[String]) -> String {
    words
        .iter()
        .map(|w| {
            if w.is_empty() {
                "''".to_string()
            } else if w
                .chars()
                .all(|c| c.is_ascii_alphanumeric() || matches!(c, '_' | '@' | '%' | '+' | '=' | ':' | ',' | '.' | '/' | '-'))
            {
                w.clone()
            } else {
                format!("'{}'", w.replace('\'', "'\"'\"'"))
            }
        })
        .collect::<Vec<_>>()
        .join(" ")
}

#[derive(Debug, Clone)]
pub struct LimitedRunOutput {
    pub exit_code: Option<i32>,
    pub timed_out: bool,
    pub stdout: String,
    pub stderr: String,
}

impl LimitedRunOutput {
    pub fn combined(&self) -> String {
        if self.stderr.is_empty() {
            self.stdout.clone()
        } else if self.stdout.is_empty() {
            self.stderr.clone()
        } else {
            format!("{}\n{}", self.stdout.trim_end(), self.stderr.trim_end())
        }
    }
}

#[cfg(windows)]
fn which_in_env(
    bin: &str,
    cwd: Option<&Path>,
    env: Option<&BTreeMap<String, String>>,
) -> Option<PathBuf> {
    let p = Path::new(bin);
    if p.components().count() > 1 {
        if p.is_file() {
            return Some(p.to_path_buf());
        }
        if let Some(dir) = cwd {
            let joined = dir.join(p);
            if joined.is_file() {
                return Some(joined);
            }
        }
        return None;
    }
    let Some(map) = env else {
        if let Some(found) = dmb_core::process::which(bin) {
            return Some(found);
        }
        if p.is_file() {
            return Some(p.to_path_buf());
        }
        return cwd.map(|d| d.join(p)).filter(|c| c.is_file());
    };
    let path_val = map
        .iter()
        .find(|(k, _)| k.eq_ignore_ascii_case("PATH"))
        .map(|(_, v)| v.as_str());
    if let Some(path_str) = path_val {
        let exts: Vec<&str> = if p.extension().is_some() {
            vec![""]
        } else {
            vec![".exe", ".cmd", ".bat", ".com", ""]
        };
        for dir in std::env::split_paths(path_str) {
            for ext in &exts {
                let cand = dir.join(format!("{bin}{ext}"));
                if cand.is_file() {
                    return Some(cand);
                }
            }
        }
    }
    if p.is_file() {
        return Some(p.to_path_buf());
    }
    cwd.map(|d| d.join(p)).filter(|c| c.is_file())
}

#[cfg(windows)]
fn comspec_for_env(env: Option<&BTreeMap<String, String>>) -> String {
    if let Some(map) = env {
        if let Some((_, v)) = map.iter().find(|(k, _)| k.eq_ignore_ascii_case("COMSPEC")) {
            if !v.trim().is_empty() {
                return v.clone();
            }
        }
    }
    std::env::var("COMSPEC")
        .ok()
        .filter(|v| !v.trim().is_empty())
        .unwrap_or_else(|| "cmd.exe".to_string())
}

fn build_limited_command(
    argv: &[String],
    cwd: Option<&Path>,
    env: Option<&BTreeMap<String, String>>,
) -> Result<Command, String> {
    let program = &argv[0];
    let rest: Vec<&str> = argv[1..].iter().map(String::as_str).collect();
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        let resolved = which_in_env(program, cwd, env);
        let batch_target = resolved
            .as_deref()
            .filter(|p| dmb_core::process::is_win_batch_script(p))
            .or_else(|| {
                let raw = Path::new(program);
                if dmb_core::process::is_win_batch_script(raw) {
                    Some(raw)
                } else {
                    None
                }
            });
        let cmd = if let Some(script_path) = batch_target {
            let cmd_line = dmb_core::process::quote_win_cmd_cmdline(script_path, &rest)?;
            let comspec = comspec_for_env(env);
            let mut c = new_command(&comspec);
            c.args(["/d", "/s", "/c"]);
            c.raw_arg(&cmd_line);
            c
        } else if let Some(ref exe) = resolved {
            let mut c = new_command(&exe.to_string_lossy());
            c.args(&rest);
            c
        } else {
            let mut c = new_command(program);
            c.args(&rest);
            c
        };
        Ok(cmd)
    }
    #[cfg(not(windows))]
    {
        let _ = (cwd, env);
        let mut cmd = new_command(program);
        cmd.args(&rest);
        Ok(cmd)
    }
}

pub fn run_cmd_limited(
    argv: &[String],
    timeout_secs: f64,
    cwd: Option<&Path>,
    env: Option<&BTreeMap<String, String>>,
    stdin_bytes: Option<&[u8]>,
) -> Result<LimitedRunOutput, String> {
    if argv.is_empty() {
        return Err("empty command".to_string());
    }
    let job = JobGuard::new_kill_on_close().ok();
    let mut cmd = build_limited_command(argv, cwd, env)?;
    if let Some(dir) = cwd {
        cmd.current_dir(dir);
    }
    if let Some(map) = env {
        cmd.env_clear();
        cmd.envs(map);
    }
    if stdin_bytes.is_some() {
        cmd.stdin(Stdio::piped());
    } else {
        cmd.stdin(Stdio::null());
    }
    cmd.stdout(Stdio::piped()).stderr(Stdio::piped());
    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        cmd.process_group(0);
    }

    let mut child = cmd
        .spawn()
        .map_err(|e| format!("failed to spawn {}: {e}", argv[0]))?;
    let pid = child.id();
    if let Some(ref guard) = job {
        let _ = guard.assign_pid(pid);
    }

    if let Some(bytes) = stdin_bytes {
        if let Some(mut sin) = child.stdin.take() {
            let owned = bytes.to_vec();
            thread::spawn(move || {
                let _ = sin.write_all(&owned);
            });
        }
    }

    let out_pipe = PipeReader::start(child.stdout.take());
    let err_pipe = PipeReader::start(child.stderr.take());

    let deadline = Instant::now() + Duration::from_secs_f64(timeout_secs.max(0.05));
    let mut exit_code: Option<i32> = None;
    let mut timed_out = false;
    loop {
        match child.try_wait() {
            Ok(Some(status)) => {
                exit_code = Some(status.code().unwrap_or(1));
                break;
            }
            Ok(None) => {
                if Instant::now() >= deadline {
                    timed_out = true;
                    if let Some(ref guard) = job {
                        guard.terminate(1);
                    }
                    kill_process_tree(pid);
                    let _ = child.kill();
                    let _ = child.wait();
                    break;
                }
                thread::sleep(Duration::from_millis(15));
            }
            Err(e) => {
                if let Some(ref guard) = job {
                    guard.terminate(1);
                }
                kill_process_tree(pid);
                let _ = child.kill();
                let _ = child.wait();
                return Err(format!("wait failed: {e}"));
            }
        }
    }

    // A background process the command left behind (a dev server, a watcher) keeps the pipes open for
    // as long as it lives, so stop it instead of waiting for it.
    let grace = Instant::now() + Duration::from_secs(2);
    if !(out_pipe.closed_by(grace) && err_pipe.closed_by(grace)) {
        if let Some(guard) = &job {
            guard.terminate(1);
        }
        kill_process_tree(pid);
        let grace = Instant::now() + Duration::from_secs(2);
        out_pipe.closed_by(grace);
        err_pipe.closed_by(grace);
    }
    Ok(LimitedRunOutput {
        exit_code,
        timed_out,
        stdout: out_pipe.text(),
        stderr: err_pipe.text(),
    })
}

/// Collects a child's output as it arrives, so what was read is kept even if the pipe never closes.
struct PipeReader {
    data: Arc<Mutex<Vec<u8>>>,
    closed: mpsc::Receiver<()>,
}

impl PipeReader {
    fn start(pipe: Option<impl Read + Send + 'static>) -> Self {
        let data = Arc::new(Mutex::new(Vec::new()));
        let (tx, closed) = mpsc::channel();
        let sink = Arc::clone(&data);
        thread::spawn(move || {
            // Dropping `tx` when this thread ends is what signals `closed`.
            let _tx = tx;
            let Some(mut pipe) = pipe else { return };
            let mut chunk = [0u8; 16 * 1024];
            while let Ok(n) = pipe.read(&mut chunk) {
                if n == 0 {
                    break;
                }
                sink.lock().expect("no panic while held").extend_from_slice(&chunk[..n]);
            }
        });
        Self { data, closed }
    }

    fn closed_by(&self, deadline: Instant) -> bool {
        let left = deadline.saturating_duration_since(Instant::now());
        self.closed.recv_timeout(left) == Err(mpsc::RecvTimeoutError::Disconnected)
    }

    fn text(&self) -> String {
        String::from_utf8_lossy(&self.data.lock().expect("no panic while held")).into_owned()
    }
}

pub fn run_shell_limited(
    command: &str,
    timeout_secs: f64,
    cwd: Option<&Path>,
    env: Option<&BTreeMap<String, String>>,
) -> Result<LimitedRunOutput, String> {
    let argv: Vec<String> = if cfg!(windows) {
        if let Some(bash) = find_bash_exe() {
            vec![bash.to_string_lossy().into_owned(), "-c".into(), command.into()]
        } else {
            vec!["cmd".into(), "/C".into(), command.into()]
        }
    } else {
        vec!["sh".into(), "-c".into(), command.into()]
    };
    run_cmd_limited(&argv, timeout_secs, cwd, env, None)
}

pub fn find_bash_exe() -> Option<PathBuf> {
    if !cfg!(windows) {
        return dmb_core::process::which("bash").or_else(|| dmb_core::process::which("sh"));
    }
    let candidates = [
        r"C:\Program Files\Git\bin\bash.exe",
        r"C:\Program Files\Git\usr\bin\bash.exe",
        r"C:\Program Files (x86)\Git\bin\bash.exe",
    ];
    for c in candidates {
        let p = Path::new(c);
        if p.is_file() {
            return Some(p.to_path_buf());
        }
    }
    if let Some(found) = dmb_core::process::which("bash") {
        let low = found.to_string_lossy().to_ascii_lowercase();
        if !low.contains("system32") && !low.contains("windowsapps") {
            return Some(found);
        }
    }
    None
}

pub fn discover_skill_dir(root_hint: Option<&Path>) -> Option<PathBuf> {
    if let Ok(env_dir) = std::env::var("DEEPMODEBOT_SKILL_DIR") {
        let p = PathBuf::from(env_dir);
        if p.join("SKILL.md").is_file() {
            return Some(p);
        }
    }
    let mut probes: Vec<PathBuf> = Vec::new();
    if let Some(r) = root_hint {
        probes.push(r.to_path_buf());
    }
    if let Ok(cwd) = std::env::current_dir() {
        probes.push(cwd);
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(parent) = exe.parent() {
            probes.push(parent.to_path_buf());
        }
    }
    if let Some(manifest) = option_env!("CARGO_MANIFEST_DIR") {
        probes.push(PathBuf::from(manifest));
    }
    for start in probes {
        let mut cur = start;
        for _ in 0..8 {
            let cand = cur.join("plugins").join("deepmodebot").join("skills").join("deepmodebot");
            if cand.join("SKILL.md").is_file() {
                return Some(cand);
            }
            let cand2 = cur.join("skills").join("deepmodebot");
            if cand2.join("SKILL.md").is_file() {
                return Some(cand2);
            }
            if !cur.pop() {
                break;
            }
        }
    }
    let home_cand = home_dir()
        .join(".gemini")
        .join("config")
        .join("plugins")
        .join("deepmodebot")
        .join("skills")
        .join("deepmodebot");
    if home_cand.join("SKILL.md").is_file() {
        return Some(home_cand);
    }
    None
}

pub fn norm_posix(path: &Path, root: &Path) -> String {
    let rel = path.strip_prefix(root).unwrap_or(path);
    rel.to_string_lossy().replace('\\', "/")
}

pub fn next_val<'a>(args: &'a [String], i: &mut usize, flag: &str) -> Result<&'a str, String> {
    *i += 1;
    args.get(*i)
        .map(String::as_str)
        .ok_or_else(|| format!("missing value for {flag}"))
}
