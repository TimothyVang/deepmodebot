use std::collections::BTreeMap;
use std::ffi::OsStr;
use std::io::{self, Read, Write};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError};
use std::time::{Duration, Instant};

#[cfg(windows)]
use std::os::windows::process::CommandExt;

#[cfg(windows)]
pub const CREATE_NO_WINDOW: u32 = 0x0800_0000;

#[derive(Debug, Clone)]
pub struct CmdResult {
    pub code: i32,
    pub stdout: String,
    pub stderr: String,
    pub out: String,
}

impl CmdResult {
    pub fn err(msg: impl Into<String>) -> Self {
        let s = msg.into();
        Self {
            code: 1,
            stdout: String::new(),
            stderr: s.clone(),
            out: s,
        }
    }
}

/// Git for Windows linked mimalloc until mid-2026, which commits 32 MB up front in every process.
/// Callers that clear the environment must pass this on to `git` themselves.
pub const GIT_LEAN_ENV: (&str, &str) = ("MIMALLOC_EAGER_COMMIT", "0");

/// `<Git>\cmd\git.exe` only starts `<Git>\mingw64\bin\git.exe` as a second process and waits for it.
#[cfg(windows)]
fn git_behind_launcher(launcher: &Path) -> Option<PathBuf> {
    let install = launcher.parent()?.parent()?;
    ["mingw64", "clangarm64", "mingw32"]
        .iter()
        .map(|arch| install.join(arch).join("bin").join("git.exe"))
        .find(|exe| exe.is_file())
}

#[cfg(windows)]
fn git_command(program: &str) -> Option<Command> {
    static ON_PATH: std::sync::LazyLock<Option<PathBuf>> =
        std::sync::LazyLock::new(|| git_behind_launcher(&which("git")?));
    let direct = if program == "git" {
        ON_PATH.clone()
    } else if Path::new(program).file_name()?.eq_ignore_ascii_case("git.exe") {
        git_behind_launcher(Path::new(program))
    } else {
        return None;
    };
    let mut cmd = direct.map_or_else(|| Command::new(program), Command::new);
    cmd.env(GIT_LEAN_ENV.0, GIT_LEAN_ENV.1);
    Some(cmd)
}

pub fn new_command(program: &str) -> Command {
    #[cfg(windows)]
    {
        let mut cmd = git_command(program).unwrap_or_else(|| Command::new(program));
        cmd.creation_flags(CREATE_NO_WINDOW);
        cmd
    }
    #[cfg(not(windows))]
    Command::new(program)
}

/// Runs `cmd` to completion and reports its peak memory in bytes: on Windows the memory committed
/// by its whole process tree, elsewhere the resident size of the largest process in that tree.
pub fn status_with_peak_memory(cmd: &mut Command) -> io::Result<(std::process::ExitStatus, u64)> {
    #[cfg(windows)]
    {
        let job = crate::windows_job::JobGuard::new_tracking()?;
        let status = job.spawn_owned(cmd)?.wait()?;
        Ok((status, job.peak_memory()?))
    }
    #[cfg(unix)]
    {
        use std::os::unix::process::ExitStatusExt;
        let pid = cmd.spawn()?.id() as libc::pid_t;
        let mut status = 0;
        let mut usage: libc::rusage = unsafe { std::mem::zeroed() };
        while unsafe { libc::wait4(pid, &mut status, 0, &mut usage) } < 0 {
            let error = io::Error::last_os_error();
            if error.kind() != io::ErrorKind::Interrupted {
                return Err(error);
            }
        }
        let unit = if cfg!(target_os = "macos") { 1 } else { 1024 };
        Ok((std::process::ExitStatus::from_raw(status), usage.ru_maxrss as u64 * unit))
    }
}

pub fn is_win_batch_script(path: &Path) -> bool {
    path.extension()
        .and_then(|e| e.to_str())
        .is_some_and(|e| e.eq_ignore_ascii_case("cmd") || e.eq_ignore_ascii_case("bat"))
}

/// BatBadBut-safe (CVE-2024-24576) command-line builder for Windows `cmd.exe /d /s /c`.
/// Rejects `\r`, `\n`, and `\0` in executable and arguments, tracks `cmd.exe` quote parity
/// across the entire command line, neutralizes `%VAR%` expansion, and double-pass caret-escapes
/// metacharacters whenever `cmd.exe` leaves quote mode.
fn append_win_cmd_arg(out: &mut String, in_q: &mut bool, arg: &str, force_quote: bool) {
    let need_quote = force_quote
        || arg.is_empty()
        || arg.chars().any(|c| {
            c.is_whitespace()
                || matches!(
                    c,
                    '"' | '&' | '|' | '<' | '>' | '^' | '(' | ')' | '%' | '!' | ';' | ',' | '='
                )
        });
    if !need_quote {
        out.push_str(arg);
        return;
    }
    out.push('"');
    *in_q = !*in_q;
    let mut bs = 0usize;
    for ch in arg.chars() {
        if ch == '\\' {
            bs += 1;
            continue;
        }
        if ch == '"' {
            for _ in 0..(bs * 2 + 1) {
                out.push('\\');
            }
            out.push('"');
            bs = 0;
            *in_q = !*in_q;
            continue;
        }
        if bs > 0 {
            for _ in 0..bs {
                out.push('\\');
            }
            bs = 0;
        }
        if ch == '%' {
            if *in_q {
                out.push_str("\"^%\"");
            } else {
                out.push_str("^^^%");
            }
        } else if !*in_q && matches!(ch, '&' | '|' | '<' | '>' | '^' | '(' | ')' | '!') {
            out.push_str("^^^");
            out.push(ch);
        } else {
            out.push(ch);
        }
    }
    if bs > 0 {
        for _ in 0..(bs * 2) {
            out.push('\\');
        }
    }
    out.push('"');
    *in_q = !*in_q;
}

pub fn quote_win_cmd_cmdline(exe: &Path, args: &[&str]) -> Result<String, String> {
    let exe_str = exe.to_string_lossy();
    if exe_str.chars().any(|c| matches!(c, '\r' | '\n' | '\0')) {
        return Err("refusing .cmd/.bat execution with control character in executable path".into());
    }
    for a in args {
        if a.chars().any(|c| matches!(c, '\r' | '\n' | '\0')) {
            return Err("refusing .cmd/.bat execution with newline or NUL in argument".into());
        }
    }

    let mut out = String::with_capacity(exe_str.len() + args.len() * 16 + 8);
    out.push('"');
    let mut in_q = false;
    append_win_cmd_arg(&mut out, &mut in_q, &exe_str, true);
    for a in args {
        out.push(' ');
        append_win_cmd_arg(&mut out, &mut in_q, a, false);
    }
    out.push('"');
    Ok(out)
}

fn is_executable_file(path: &Path) -> bool {
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        std::fs::metadata(path)
            .map(|m| m.is_file() && (m.permissions().mode() & 0o111) != 0)
            .unwrap_or(false)
    }
    #[cfg(not(unix))]
    {
        path.is_file()
    }
}

fn has_pathext_extension(path: &Path, pathext_env: Option<&str>) -> bool {
    let Some(ext) = path.extension().and_then(|e| e.to_str()) else {
        return false;
    };
    let dotted = format!(".{ext}");
    let raw = pathext_env
        .filter(|s| !s.trim().is_empty())
        .unwrap_or(".EXE;.CMD;.BAT;.COM");
    raw.split(';')
        .map(str::trim)
        .filter(|e| !e.is_empty())
        .any(|e| e.eq_ignore_ascii_case(&dotted))
}

fn which_in_path(bin: &str, path_var: &OsStr, pathext_val: Option<&str>) -> Option<PathBuf> {
    let p = Path::new(bin);
    if p.components().count() > 1 {
        return is_executable_file(p).then(|| p.to_path_buf());
    }
    let exts: &[&str] = if cfg!(windows) && !has_pathext_extension(p, pathext_val) {
        &[".exe", ".cmd", ".bat", ".com", ""]
    } else {
        &[""]
    };
    for dir in std::env::split_paths(path_var) {
        for ext in exts {
            let cand = dir.join(format!("{bin}{ext}"));
            if is_executable_file(&cand) {
                return Some(cand);
            }
        }
    }
    None
}

#[cfg(windows)]
fn which_in_env(bin: &str, env: Option<&BTreeMap<String, String>>) -> Option<PathBuf> {
    let p = Path::new(bin);
    if p.components().count() > 1 {
        return is_executable_file(p).then(|| p.to_path_buf());
    }
    let Some(map) = env else {
        return which(bin).or_else(|| is_executable_file(p).then(|| p.to_path_buf()));
    };
    let path_val = map
        .iter()
        .find(|(k, _)| k.eq_ignore_ascii_case("PATH"))
        .map(|(_, v)| v.as_str());
    let pathext_val = map
        .iter()
        .find(|(k, _)| k.eq_ignore_ascii_case("PATHEXT"))
        .map(|(_, v)| v.as_str());
    if let Some(path_str) = path_val {
        if let Some(found) = which_in_path(bin, OsStr::new(path_str), pathext_val) {
            return Some(found);
        }
    }
    is_executable_file(p).then(|| p.to_path_buf())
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

pub fn run_cmd(program: &str, args: &[&str]) -> CmdResult {
    run_cmd_full(program, args, None, None, None)
}

pub fn run_cmd_in(program: &str, args: &[&str], cwd: &Path) -> CmdResult {
    run_cmd_full(program, args, Some(cwd), None, None)
}

fn command_for(program: &str, args: &[&str], env: Option<&BTreeMap<String, String>>) -> io::Result<Command> {
    #[cfg(not(windows))]
    let _ = env;
    #[cfg(windows)]
    let cmd = {
        let resolved = which_in_env(program, env);
        let batch_target = resolved
            .as_deref()
            .filter(|p| is_win_batch_script(p))
            .or_else(|| {
                let raw = Path::new(program);
                if is_win_batch_script(raw) {
                    Some(raw)
                } else {
                    None
                }
            });
        if let Some(script_path) = batch_target {
            let cmd_line = quote_win_cmd_cmdline(script_path, args)
                .map_err(|e| io::Error::new(io::ErrorKind::InvalidInput, e))?;
            let comspec = comspec_for_env(env);
            let mut c = new_command(&comspec);
            c.args(["/d", "/s", "/c"]);
            c.raw_arg(&cmd_line);
            c
        } else if let Some(ref exe) = resolved {
            let mut c = new_command(&exe.to_string_lossy());
            c.args(args);
            c
        } else {
            let mut c = new_command(program);
            c.args(args);
            c
        }
    };
    #[cfg(not(windows))]
    let cmd = {
        let mut c = new_command(program);
        c.args(args);
        c
    };
    Ok(cmd)
}

pub fn run_cmd_full(
    program: &str,
    args: &[&str],
    cwd: Option<&Path>,
    env: Option<&BTreeMap<String, String>>,
    stdin_bytes: Option<&[u8]>,
) -> CmdResult {
    let mut cmd = match command_for(program, args, env) {
        Ok(cmd) => cmd,
        Err(error) => return CmdResult::err(error.to_string()),
    };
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

    let mut child = match cmd.spawn() {
        Ok(c) => c,
        Err(e) => return CmdResult::err(e.to_string()),
    };
    let stdin_writer = stdin_bytes.and_then(|bytes| {
        child.stdin.take().map(|mut sin| {
            let owned = bytes.to_vec();
            std::thread::spawn(move || {
                let _ = sin.write_all(&owned);
            })
        })
    });
    let output_res = child.wait_with_output();
    if let Some(handle) = stdin_writer {
        let _ = handle.join();
    }
    match output_res {
        Ok(o) => captured_result(o.status.code().unwrap_or(1), o.stdout, o.stderr),
        Err(e) => CmdResult::err(e.to_string()),
    }
}

fn captured_result(code: i32, stdout: Vec<u8>, stderr: Vec<u8>) -> CmdResult {
    let stdout = String::from_utf8(stdout).unwrap_or_else(|e| String::from_utf8_lossy(e.as_bytes()).into_owned());
    let stderr = String::from_utf8(stderr).unwrap_or_else(|e| String::from_utf8_lossy(e.as_bytes()).into_owned());
    let out = format!("{stdout}{stderr}");
    CmdResult { code, stdout, stderr, out }
}

pub fn run_cmd_with_timeout(program: &str, args: &[&str], timeout: Duration) -> io::Result<CmdResult> {
    let deadline = Instant::now() + timeout;
    let mut cmd = command_for(program, args, None)?;
    cmd.stdin(Stdio::null()).stdout(Stdio::piped()).stderr(Stdio::piped());
    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        cmd.process_group(0);
    }
    #[cfg(windows)]
    let job = crate::windows_job::JobGuard::new_kill_on_close()?;
    #[cfg(windows)]
    let mut child = job.spawn_owned(&mut cmd)?;
    #[cfg(not(windows))]
    let mut child = cmd.spawn()?;
    let result = (|| {
        let (send, receive) = mpsc::channel();
        capture_pipe(child.stdout.take().expect("stdout is piped"), Stream::Stdout, send.clone())?;
        capture_pipe(child.stderr.take().expect("stderr is piped"), Stream::Stderr, send)?;
        wait_for_capture(&mut child, receive, deadline)
    })();
    if result.is_err() {
        #[cfg(windows)]
        job.terminate(1);
        #[cfg(unix)]
        unsafe {
            libc::kill(-(child.id() as libc::pid_t), libc::SIGKILL);
        }
        reap_killed(&mut child);
    }
    result
}

fn reap_killed(child: &mut Child) {
    if child.kill().is_ok() {
        let _ = child.wait();
    }
}

#[derive(Clone, Copy)]
enum Stream { Stdout, Stderr }

type Capture = (Stream, io::Result<Vec<u8>>);

fn capture_pipe(
    mut pipe: impl Read + Send + 'static,
    stream: Stream,
    send: mpsc::Sender<Capture>,
) -> io::Result<()> {
    std::thread::Builder::new().spawn(move || {
        let _ = send.send((stream, read_probe_output(&mut pipe, stream)));
    })?;
    Ok(())
}

fn read_probe_output(pipe: &mut impl Read, stream: Stream) -> io::Result<Vec<u8>> {
    const LIMIT: u64 = 4 * 1024 * 1024;
    let mut data = Vec::new();
    match stream {
        Stream::Stdout => {
            if pipe.take(LIMIT + 1).read_to_end(&mut data)? as u64 > LIMIT {
                return Err(io::Error::new(io::ErrorKind::InvalidData, "command stdout exceeded 4 MiB"));
            }
        }
        Stream::Stderr => {
            pipe.take(64 * 1024).read_to_end(&mut data)?;
            io::copy(pipe, &mut io::sink())?;
        }
    }
    Ok(data)
}

fn wait_for_capture(
    child: &mut Child,
    receive: Receiver<Capture>,
    deadline: Instant,
) -> io::Result<CmdResult> {
    let remaining = || deadline.saturating_duration_since(Instant::now());
    let mut stdout = Vec::new();
    let mut stderr = Vec::new();
    for _ in 0..2 {
        let (stream, data) = receive.recv_timeout(remaining()).map_err(|error| match error {
            RecvTimeoutError::Timeout => io::ErrorKind::TimedOut.into(),
            RecvTimeoutError::Disconnected => io::Error::other("command output unavailable"),
        })?;
        match stream {
            Stream::Stdout => stdout = data?,
            Stream::Stderr => stderr = data?,
        }
    }
    let status = loop {
        if let Some(status) = child.try_wait()? {
            break status;
        }
        let wait = remaining().min(Duration::from_millis(25));
        if wait.is_zero() {
            return Err(io::ErrorKind::TimedOut.into());
        }
        std::thread::sleep(wait);
    };
    Ok(captured_result(status.code().unwrap_or(1), stdout, stderr))
}

pub fn which(bin: &str) -> Option<PathBuf> {
    let p = Path::new(bin);
    if p.components().count() > 1 {
        return is_executable_file(p).then(|| p.to_path_buf());
    }
    let path_var = std::env::var_os("PATH")?;
    let pathext_val = std::env::var("PATHEXT").ok();
    which_in_path(bin, &path_var, pathext_val.as_deref())
}

/// A command line for the shell of the system, without a window.
pub fn shell(command: &str) -> Command {
    #[cfg(windows)]
    {
        let mut shell = new_command("cmd");
        shell.raw_arg(format!("/d /s /c \"{command}\""));
        shell
    }
    #[cfg(not(windows))]
    {
        let mut shell = new_command("sh");
        shell.args(["-c", command]);
        shell
    }
}

/// Keeps the output of this process from children that stay up after it. On Windows every child
/// inherits it otherwise, and whoever reads it would wait until the last child ends.
pub fn keep_own_output() -> io::Result<()> {
    #[cfg(windows)]
    {
        const INHERIT: u32 = 1;
        #[link(name = "kernel32")]
        extern "system" {
            fn GetStdHandle(which: u32) -> isize;
            fn SetHandleInformation(handle: isize, mask: u32, flags: u32) -> i32;
        }
        const INPUT_OUTPUT_ERROR: [u32; 3] = [-10i32 as u32, -11i32 as u32, -12i32 as u32];
        for which in INPUT_OUTPUT_ERROR {
            let handle = unsafe { GetStdHandle(which) };
            if handle != 0 && handle != -1 && unsafe { SetHandleInformation(handle, INHERIT, 0) } == 0 { return Err(io::Error::last_os_error()); }
        }
    }
    Ok(())
}

pub fn kill_process_tree(pid: u32) {
    #[cfg(windows)]
    {
        let pid_s = pid.to_string();
        let _ = run_cmd("taskkill", &["/T", "/F", "/PID", &pid_s]);
    }
    #[cfg(unix)]
    if let Ok(pid @ 2..) = libc::pid_t::try_from(pid) {
        if unsafe { libc::kill(-pid, libc::SIGKILL) } == -1 {
            unsafe { libc::kill(pid, libc::SIGKILL); }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn bounded_capture_preserves_nonzero_exit_and_separate_streams() {
        let result = run_cmd_with_timeout("node", &["-e", "process.stdout.write('out'); process.stderr.write('err'); process.exitCode = 124"], Duration::from_secs(10)).unwrap();
        assert_eq!((result.code, result.stdout.as_str(), result.stderr.as_str()), (124, "out", "err"));
    }

    #[test]
    fn bounded_capture_rejects_incomplete_stdout_instead_of_parsing_a_prefix() {
        let script = "process.stdout.write('x'.repeat(4*1024*1024+1)); setTimeout(() => {}, 20000)";
        let error = run_cmd_with_timeout("node", &["-e", script], Duration::from_secs(10)).unwrap_err();
        assert_eq!(error.kind(), io::ErrorKind::InvalidData);
        assert!(error.to_string().contains("stdout"));
    }

    #[test]
    fn bounded_capture_times_out_while_the_command_is_running() {
        let result = run_cmd_with_timeout("node", &["-e", "setTimeout(() => {}, 15000)"], Duration::from_secs(2));
        assert_eq!(result.unwrap_err().kind(), io::ErrorKind::TimedOut);
    }

    #[cfg(unix)]
    #[test]
    fn bounded_capture_times_out_if_an_exited_launcher_leaves_a_pipe_open() {
        let result = run_cmd_with_timeout("/bin/sh", &["-c", "sleep 15 &"], Duration::from_secs(2));
        assert_eq!(result.unwrap_err().kind(), io::ErrorKind::TimedOut);
    }

    #[test]
    fn win_cmd_quoting_rejects_control_chars() {
        let exe = Path::new(r"C:\tools\demo.cmd");
        assert!(quote_win_cmd_cmdline(exe, &["ok\nbad"]).is_err());
        assert!(quote_win_cmd_cmdline(exe, &["ok\rbad"]).is_err());
        assert!(quote_win_cmd_cmdline(exe, &["ok\0bad"]).is_err());
        assert!(quote_win_cmd_cmdline(Path::new("bad\n.cmd"), &["ok"]).is_err());
        let ok = quote_win_cmd_cmdline(exe, &["hello world", r#"a" & echo PWNED"#]).unwrap();
        assert!(ok.starts_with('"') && ok.ends_with('"'));
        assert!(ok.contains("^^^&"));
    }

    #[cfg(windows)]
    #[test]
    fn run_cmd_executes_cmd_shim_via_path_and_blocks_batbadbut() {
        let dir = std::env::temp_dir().join(format!(
            "dmb-core-proc-{}",
            crate::crypto::random_hex(6)
        ));
        std::fs::create_dir_all(&dir).unwrap();
        let shim = dir.join("dmbtestshim.cmd");
        std::fs::write(&shim, "@echo off\r\necho OK:%~1\r\n").unwrap();

        // Resolve bare name via custom PATH in env map (case-insensitive .CMD test too)
        let mut env_map = BTreeMap::new();
        for (k, v) in std::env::vars() {
            env_map.insert(k, v);
        }
        let orig_path = env_map
            .iter()
            .find(|(k, _)| k.eq_ignore_ascii_case("PATH"))
            .map(|(k, v)| (k.clone(), v.clone()));
        if let Some((pk, pv)) = orig_path {
            env_map.insert(pk, format!("{};{}", dir.display(), pv));
        } else {
            env_map.insert("PATH".to_string(), dir.display().to_string());
        }

        let res = run_cmd_full("dmbtestshim", &["hello world"], None, Some(&env_map), None);
        assert_eq!(res.code, 0, "stderr={}", res.stderr);
        assert!(res.stdout.contains("OK:hello world"), "stdout={}", res.stdout);

        // Newline injection rejected cleanly without executing shim
        let bad = run_cmd_full("dmbtestshim", &["ok\necho PWNED"], None, Some(&env_map), None);
        assert_ne!(bad.code, 0);
        assert!(!bad.stdout.contains("PWNED"));

        // BatBadBut metachar injection does NOT run injected command
        let marker = dir.join("pwned.txt");
        let payload = format!("a\" & echo X > \"{}\" & \"b", marker.display());
        let _ = run_cmd_full("dmbtestshim", &[&payload], None, Some(&env_map), None);
        assert!(!marker.exists(), "BatBadBut command injection succeeded!");

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn pathext_detection_allows_dotted_binaries_like_python3_11() {
        assert!(!has_pathext_extension(Path::new("python3.11"), None));
        assert!(!has_pathext_extension(Path::new("node.v22"), Some(".EXE;.CMD;.BAT;.COM")));
        assert!(!has_pathext_extension(Path::new("plain"), None));
        assert!(has_pathext_extension(Path::new("python3.11.exe"), None));
        assert!(has_pathext_extension(Path::new("tool.CMD"), None));
        assert!(has_pathext_extension(Path::new("script.bat"), None));
        assert!(has_pathext_extension(Path::new("legacy.COM"), None));
    }

    #[cfg(windows)]
    #[test]
    fn which_and_which_in_env_find_dotted_windows_binaries() {
        let dir = std::env::temp_dir().join(format!(
            "dmb-core-which-{}",
            crate::crypto::random_hex(6)
        ));
        std::fs::create_dir_all(&dir).unwrap();
        let py = dir.join("python3.11.exe");
        let cmd = dir.join("tool2.7.cmd");
        std::fs::write(&py, b"stub").unwrap();
        std::fs::write(&cmd, "@echo off\r\n").unwrap();

        let mut env_map = BTreeMap::new();
        env_map.insert("PATH".to_string(), dir.display().to_string());
        env_map.insert("PATHEXT".to_string(), ".EXE;.CMD;.BAT;.COM".to_string());

        assert_eq!(which_in_env("python3.11", Some(&env_map)), Some(py.clone()));
        assert_eq!(which_in_env("python3.11.exe", Some(&env_map)), Some(py.clone()));
        assert_eq!(which_in_env("tool2.7", Some(&env_map)), Some(cmd.clone()));
        assert_eq!(
            which_in_path("python3.11", dir.as_os_str(), Some(".EXE;.CMD;.BAT;.COM")),
            Some(py)
        );

        let _ = std::fs::remove_dir_all(&dir);
    }

    #[cfg(unix)]
    #[test]
    fn which_requires_unix_executable_bit() {
        use std::os::unix::fs::PermissionsExt;
        let dir = std::env::temp_dir().join(format!(
            "dmb-core-which-unix-{}",
            crate::crypto::random_hex(6)
        ));
        std::fs::create_dir_all(&dir).unwrap();
        let nonexec = dir.join("notexec");
        let exec = dir.join("runme");
        std::fs::write(&nonexec, "#!/bin/sh\n").unwrap();
        std::fs::write(&exec, "#!/bin/sh\n").unwrap();
        std::fs::set_permissions(&nonexec, std::fs::Permissions::from_mode(0o644)).unwrap();
        std::fs::set_permissions(&exec, std::fs::Permissions::from_mode(0o755)).unwrap();

        assert_eq!(which_in_path("notexec", dir.as_os_str(), None), None);
        assert_eq!(which_in_path("runme", dir.as_os_str(), None), Some(exec));
        assert_eq!(which(&nonexec.to_string_lossy()), None);

        let _ = std::fs::remove_dir_all(&dir);
    }
}
