use std::collections::BTreeMap;
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};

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

pub fn new_command(program: &str) -> Command {
    let mut cmd = Command::new(program);
    #[cfg(windows)]
    cmd.creation_flags(CREATE_NO_WINDOW);
    cmd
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

#[cfg(windows)]
fn which_in_env(bin: &str, env: Option<&BTreeMap<String, String>>) -> Option<PathBuf> {
    let p = Path::new(bin);
    if p.components().count() > 1 {
        return if p.is_file() { Some(p.to_path_buf()) } else { None };
    }
    let Some(map) = env else {
        return which(bin).or_else(|| if p.is_file() { Some(p.to_path_buf()) } else { None });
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
        Some(p.to_path_buf())
    } else {
        None
    }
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

pub fn run_cmd_full(
    program: &str,
    args: &[&str],
    cwd: Option<&Path>,
    env: Option<&BTreeMap<String, String>>,
    stdin_bytes: Option<&[u8]>,
) -> CmdResult {
    #[cfg(windows)]
    let mut cmd = {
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
            let cmd_line = match quote_win_cmd_cmdline(script_path, args) {
                Ok(s) => s,
                Err(e) => return CmdResult::err(e),
            };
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
    let mut cmd = {
        let mut c = new_command(program);
        c.args(args);
        c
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

pub fn which(bin: &str) -> Option<PathBuf> {
    let p = Path::new(bin);
    if p.components().count() > 1 {
        if p.is_file() {
            return Some(p.to_path_buf());
        }
        return None;
    }
    let path_var = std::env::var_os("PATH")?;
    let exts: Vec<String> = if cfg!(windows) {
        if p.extension().is_some() {
            vec![String::new()]
        } else {
            vec![
                ".exe".into(),
                ".cmd".into(),
                ".bat".into(),
                ".com".into(),
                String::new(),
            ]
        }
    } else {
        vec![String::new()]
    };
    for dir in std::env::split_paths(&path_var) {
        for ext in &exts {
            let cand = dir.join(format!("{bin}{ext}"));
            if cand.is_file() {
                return Some(cand);
            }
        }
    }
    None
}

pub fn kill_process_tree(pid: u32) {
    #[cfg(windows)]
    {
        let pid_s = pid.to_string();
        let _ = run_cmd("taskkill", &["/T", "/F", "/PID", &pid_s]);
    }
    #[cfg(unix)]
    {
        let pgid = format!("-{pid}");
        let _ = run_cmd("kill", &["-9", &pgid]);
        let pid_s = pid.to_string();
        let _ = run_cmd("kill", &["-9", &pid_s]);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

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
}
