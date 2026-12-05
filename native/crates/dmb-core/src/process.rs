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
    let mut cmd = new_command(program);
    cmd.args(args);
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
    if let Some(bytes) = stdin_bytes {
        if let Some(mut sin) = child.stdin.take() {
            let _ = sin.write_all(bytes);
        }
    }
    match child.wait_with_output() {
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
