//! Child-process execution, subscription env stripping, Windows cmd quoting,
//! streaming NDJSON parsing, and process-tree timeout enforcement.

use crate::protocol::{
    DEFAULT_TIMEOUT_SECONDS, MAX_CONTENT_LENGTH, MAX_TIMEOUT_SECONDS, MIN_TIMEOUT_SECONDS,
};
use serde_json::Value;
use std::collections::BTreeMap;
use std::env;
use std::fs;
use std::io::{self, BufRead, BufReader, Read, Write};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::{Duration, Instant};

#[cfg(unix)]
use std::os::unix::process::CommandExt;
#[cfg(windows)]
use std::os::windows::process::CommandExt;

pub const MAX_STDERR_CHARS: usize = 64 * 1024;
pub const MAX_NON_JSON_CHARS: usize = 256 * 1024;

/// Environment source for server operations.
/// Production uses `ServerEnv::Process` (live OS environment); tests can pass
/// `ServerEnv::Custom` for parallel isolation without mutating process env.
#[derive(Debug, Clone, Default)]
pub enum ServerEnv {
    #[default]
    Process,
    Custom(BTreeMap<String, String>),
}

impl ServerEnv {
    pub fn get(&self, key: &str) -> Option<String> {
        match self {
            ServerEnv::Process => env::var(key).ok(),
            ServerEnv::Custom(map) => {
                if let Some(v) = map.get(key) {
                    return Some(v.clone());
                }
                if cfg!(windows) {
                    map.iter()
                        .find(|(k, _)| k.eq_ignore_ascii_case(key))
                        .map(|(_, v)| v.clone())
                } else {
                    None
                }
            }
        }
    }

    pub fn get_ci(&self, key: &str) -> Option<String> {
        match self {
            ServerEnv::Process => {
                if let Ok(v) = env::var(key) {
                    return Some(v);
                }
                env::vars()
                    .find(|(k, _)| k.eq_ignore_ascii_case(key))
                    .map(|(_, v)| v)
            }
            ServerEnv::Custom(map) => {
                if let Some(v) = map.get(key) {
                    return Some(v.clone());
                }
                map.iter()
                    .find(|(k, _)| k.eq_ignore_ascii_case(key))
                    .map(|(_, v)| v.clone())
            }
        }
    }

    pub fn snapshot(&self) -> BTreeMap<String, String> {
        match self {
            ServerEnv::Process => env::vars().collect(),
            ServerEnv::Custom(map) => map.clone(),
        }
    }

    pub fn home_dir(&self) -> PathBuf {
        for key in ["HOME", "USERPROFILE"] {
            if let Some(v) = self.get(key) {
                if !v.trim().is_empty() {
                    return PathBuf::from(v);
                }
            }
        }
        if let (Some(drive), Some(path)) = (self.get("HOMEDRIVE"), self.get("HOMEPATH")) {
            let joined = format!("{drive}{path}");
            if !joined.trim().is_empty() {
                return PathBuf::from(joined);
            }
        }
        dmb_core::paths::home_dir()
    }

    pub fn plugin_root(&self) -> PathBuf {
        if let Some(v) = self.get("PLUGIN_ROOT") {
            if !v.trim().is_empty() {
                return PathBuf::from(v);
            }
        }
        if let Some(p) = dmb_core::env::plugin_root() {
            return p;
        }
        env::current_dir().unwrap_or_else(|_| PathBuf::from("."))
    }
}

pub fn resolve_path_from_str(raw: &str) -> PathBuf {
    let p = PathBuf::from(raw);
    if p.is_absolute() {
        dmb_core::paths::lexically_normalize(&p)
    } else {
        let base = env::current_dir().unwrap_or_else(|_| PathBuf::from("."));
        dmb_core::paths::lexically_normalize(&base.join(p))
    }
}

pub fn get_path_env(env_map: &BTreeMap<String, String>) -> String {
    if let Some(p) = env_map.get("PATH") {
        if !p.is_empty() {
            return p.clone();
        }
    }
    for (k, v) in env_map {
        if k.eq_ignore_ascii_case("PATH") && !v.is_empty() {
            return v.clone();
        }
    }
    String::new()
}

pub fn resolve_omp_executable(env_map: &BTreeMap<String, String>) -> Option<PathBuf> {
    let omp_bin = env_map.get("OMP_BIN").cloned().or_else(|| {
        if cfg!(windows) {
            env_map
                .iter()
                .find(|(k, _)| k.eq_ignore_ascii_case("OMP_BIN"))
                .map(|(_, v)| v.clone())
        } else {
            None
        }
    });
    if let Some(bin) = omp_bin {
        let trimmed = bin.trim();
        if !trimmed.is_empty() {
            let p = PathBuf::from(trimmed);
            if p.is_file() {
                return Some(resolve_path_from_str(trimmed));
            }
        }
    }

    let path_str = get_path_env(env_map);
    if path_str.is_empty() {
        return None;
    }

    let candidates: &[&str] = if cfg!(windows) {
        &["omp.exe", "omp.cmd", "omp.bat", "omp"]
    } else {
        &["omp"]
    };

    for dir in env::split_paths(&path_str) {
        if dir.as_os_str().is_empty() {
            continue;
        }
        for name in candidates {
            let full = dir.join(name);
            if full.is_file() {
                return Some(full);
            }
        }
    }
    None
}

fn push_backslashes(out: &mut String, count: usize) {
    for _ in 0..count {
        out.push('\\');
    }
}

fn push_win_cmd_char(out: &mut String, ch: char, in_q: bool) {
    if ch == '%' {
        out.push_str(if in_q { "\"^%\"" } else { "^^^%" });
    } else if ch == '!' {
        out.push_str(if in_q { "\"^^!\"" } else { "^^^!" });
    } else if !in_q
        && (ch.is_whitespace()
            || matches!(ch, '&' | '|' | '<' | '>' | '^' | '(' | ')' | ';' | ',' | '='))
    {
        out.push_str("^^^");
        out.push(ch);
    } else {
        out.push(ch);
    }
}

pub fn quote_win_cmd_arg(arg: &str) -> String {
    let clean: String = arg
        .chars()
        .filter(|c| !matches!(c, '\r' | '\n' | '\0'))
        .collect();
    let need_quote = clean.is_empty()
        || clean.chars().any(|c| {
            c.is_whitespace()
                || matches!(
                    c,
                    '"' | '&' | '|' | '<' | '>' | '^' | '(' | ')' | '%' | '!' | ';' | ',' | '='
                )
        });
    if !need_quote {
        return clean;
    }
    let mut out = String::with_capacity(clean.len() + 8);
    out.push('"');
    let mut in_q = true;
    let mut bs = 0usize;
    for ch in clean.chars() {
        if ch == '\\' {
            bs += 1;
            continue;
        }
        if ch == '"' {
            push_backslashes(&mut out, bs * 2 + 1);
            out.push('"');
            bs = 0;
            in_q = !in_q;
            continue;
        }
        push_backslashes(&mut out, bs);
        bs = 0;
        push_win_cmd_char(&mut out, ch, in_q);
    }
    push_backslashes(&mut out, bs * 2);
    out.push('"');
    out
}

fn set_env_dedup(map: &mut BTreeMap<String, String>, key: &str, value: String) {
    if cfg!(windows) {
        let stale: Vec<String> = map
            .keys()
            .filter(|k| k.as_str() != key && k.eq_ignore_ascii_case(key))
            .cloned()
            .collect();
        for k in stale {
            map.remove(&k);
        }
    }
    map.insert(key.to_string(), value);
}

pub fn build_child_env(
    server_env: &ServerEnv,
    use_subscription: bool,
    cwd: Option<&Path>,
) -> BTreeMap<String, String> {
    let mut out = match server_env {
        ServerEnv::Process => dmb_core::env::build_subscription_env(use_subscription, cwd),
        ServerEnv::Custom(base) => {
            let mut m = BTreeMap::new();
            for (k, v) in base {
                if use_subscription
                    && dmb_core::env::STRIPPED_API_KEYS
                        .iter()
                        .any(|s| s.eq_ignore_ascii_case(k))
                {
                    continue;
                }
                m.insert(k.clone(), v.clone());
            }
            set_env_dedup(&mut m, "PYTHONDONTWRITEBYTECODE", "1".to_string());
            if let Some(dir) = cwd {
                if dir.exists() {
                    let scratch = dir.join(".scratch");
                    let tmp = scratch.join("tmp");
                    if fs::create_dir_all(&tmp).is_ok() {
                        let gi = scratch.join(".gitignore");
                        if !gi.exists() {
                            let _ = fs::write(&gi, "*\n");
                        }
                        let tmp_s = tmp.to_string_lossy().to_string();
                        set_env_dedup(&mut m, "TMPDIR", tmp_s.clone());
                        set_env_dedup(&mut m, "TMP", tmp_s.clone());
                        set_env_dedup(&mut m, "TEMP", tmp_s);
                    }
                }
            }
            m
        }
    };

    // On Windows, `BTreeMap` iteration orders `"TEMP"` before `"Temp"`, which
    // would let an inherited mixed-case `"Temp"` overwrite `"TEMP"` in `Command::envs`.
    if cfg!(windows) {
        if let Some(val) = out.get("PYTHONDONTWRITEBYTECODE").cloned() {
            set_env_dedup(&mut out, "PYTHONDONTWRITEBYTECODE", val);
        }
        if let Some(dir) = cwd {
            let tmp = dir.join(".scratch").join("tmp");
            if tmp.is_dir() {
                let tmp_s = tmp.to_string_lossy().to_string();
                set_env_dedup(&mut out, "TMPDIR", tmp_s.clone());
                set_env_dedup(&mut out, "TMP", tmp_s.clone());
                set_env_dedup(&mut out, "TEMP", tmp_s);
            }
        }
    }
    out
}

pub fn parse_timeout_seconds(raw_value: Option<&Value>) -> Result<f64, String> {
    match raw_value {
        None | Some(Value::Null) => Ok(DEFAULT_TIMEOUT_SECONDS),
        Some(Value::Number(n)) => {
            let Some(v) = n.as_f64() else {
                return Err("`timeoutSeconds` must be a positive finite number.".to_string());
            };
            if !v.is_finite() || v <= 0.0 {
                return Err("`timeoutSeconds` must be a positive finite number.".to_string());
            }
            Ok(v.clamp(MIN_TIMEOUT_SECONDS, MAX_TIMEOUT_SECONDS))
        }
        Some(_) => Err("`timeoutSeconds` must be a positive finite number.".to_string()),
    }
}

fn is_win_script(exe: &Path) -> bool {
    if !cfg!(windows) {
        return false;
    }
    exe.extension()
        .and_then(|e| e.to_str())
        .map(|ext| ext.eq_ignore_ascii_case("cmd") || ext.eq_ignore_ascii_case("bat"))
        .unwrap_or(false)
}

fn comspec_from_env(env_map: &BTreeMap<String, String>) -> String {
    env_map
        .get("ComSpec")
        .or_else(|| env_map.get("COMSPEC"))
        .or_else(|| {
            env_map
                .iter()
                .find(|(k, _)| k.eq_ignore_ascii_case("COMSPEC"))
                .map(|(_, v)| v)
        })
        .cloned()
        .unwrap_or_else(|| "cmd.exe".to_string())
}

fn build_omp_command(
    exe: &Path,
    args: &[String],
    cwd: Option<&Path>,
    env_map: &BTreeMap<String, String>,
) -> Result<Command, String> {
    for arg in args {
        if arg.chars().any(|c| matches!(c, '\r' | '\n' | '\0')) {
            return Err("Refusing to invoke omp with control characters in CLI arguments.".into());
        }
    }
    let mut cmd = if is_win_script(exe) {
        let arg_refs: Vec<&str> = args.iter().map(String::as_str).collect();
        let cmd_line = dmb_core::process::quote_win_cmd_cmdline(exe, &arg_refs)?;
        let comspec = comspec_from_env(env_map);
        let mut c = dmb_core::process::new_command(&comspec);
        c.args(["/d", "/s", "/c"]);
        #[cfg(windows)]
        c.raw_arg(&cmd_line);
        #[cfg(not(windows))]
        c.arg(&cmd_line);
        c
    } else {
        let mut c = dmb_core::process::new_command(&exe.to_string_lossy());
        c.args(args);
        #[cfg(unix)]
        c.process_group(0);
        c
    };

    if let Some(dir) = cwd {
        cmd.current_dir(dir);
    }
    cmd.env_clear();
    cmd.envs(env_map);
    Ok(cmd)
}

#[derive(Debug, Clone, Default)]
pub struct ParsedNdjson {
    pub assistant_text: String,
    pub stop_reason: Option<String>,
    pub error_message: Option<String>,
    pub model: Option<String>,
    pub provider: Option<String>,
    pub usage: Option<Value>,
}

#[derive(Debug, Default)]
pub struct NdjsonParser {
    assistant_text: String,
    stop_reason: Option<String>,
    error_message: Option<String>,
    model: Option<String>,
    provider: Option<String>,
    usage: Option<Value>,
    remainder: String,
    non_json_lines: Vec<String>,
    non_json_chars: usize,
}

impl NdjsonParser {
    pub fn new() -> Self {
        Self::default()
    }

    fn process_line(&mut self, raw_line: &str) {
        let line = raw_line.trim();
        if line.is_empty() {
            return;
        }
        let event: Value = match serde_json::from_str(line) {
            Ok(v) => v,
            Err(_) => {
                if self.non_json_chars < MAX_NON_JSON_CHARS {
                    let room = MAX_NON_JSON_CHARS - self.non_json_chars;
                    let slice: String = raw_line.chars().take(room).collect();
                    let taken = slice.chars().count();
                    self.non_json_lines.push(slice);
                    self.non_json_chars += taken;
                }
                return;
            }
        };
        let Some(obj) = event.as_object() else {
            return;
        };

        let event_type = obj.get("type").and_then(Value::as_str).unwrap_or("");
        if event_type == "message_end" {
            if let Some(msg) = obj.get("message").and_then(Value::as_object) {
                if msg.get("role").and_then(Value::as_str) == Some("assistant") {
                    if let Some(content) = msg.get("content") {
                        match content {
                            Value::Array(parts) => {
                                let mut combined = String::new();
                                for part in parts {
                                    if let Some(po) = part.as_object() {
                                        if po.get("type").and_then(Value::as_str) == Some("text") {
                                            match po.get("text") {
                                                Some(Value::String(s)) => combined.push_str(s),
                                                Some(Value::Null) | None => {}
                                                Some(other) => {
                                                    combined.push_str(&other.to_string());
                                                }
                                            }
                                        }
                                    }
                                }
                                self.assistant_text = combined;
                            }
                            Value::String(s) => {
                                self.assistant_text = s.clone();
                            }
                            _ => {}
                        }
                    }
                    if let Some(sr) = msg.get("stopReason").and_then(value_to_opt_string) {
                        self.stop_reason = Some(sr);
                    }
                    if let Some(em) = msg.get("errorMessage").and_then(value_to_opt_string) {
                        self.error_message = Some(em);
                    }
                    if let Some(m) = msg.get("model").and_then(value_to_opt_string) {
                        self.model = Some(m);
                    }
                    if let Some(p) = msg.get("provider").and_then(value_to_opt_string) {
                        self.provider = Some(p);
                    }
                    if let Some(u) = msg.get("usage") {
                        if !u.is_null() {
                            self.usage = Some(u.clone());
                        }
                    }
                }
            }
        } else if event_type == "result" && self.assistant_text.is_empty() {
            if let Some(res) = obj.get("result").and_then(Value::as_str) {
                self.assistant_text = res.to_string();
            }
        }
    }

    pub fn push_line(&mut self, raw_line: &str) {
        let stripped = raw_line.strip_suffix('\r').unwrap_or(raw_line);
        self.process_line(stripped);
    }

    pub fn push_str(&mut self, chunk: &str) {
        self.remainder.push_str(chunk);
        let mut start = 0usize;
        let bytes = self.remainder.as_bytes();
        let mut lines = Vec::new();
        while let Some(rel) = bytes[start..].iter().position(|&b| b == b'\n') {
            let idx = start + rel;
            let end = if idx > start && bytes[idx - 1] == b'\r' {
                idx - 1
            } else {
                idx
            };
            lines.push(self.remainder[start..end].to_string());
            start = idx + 1;
        }
        if start > 0 {
            self.remainder.drain(..start);
        }
        for line in lines {
            self.process_line(&line);
        }
    }

    pub fn finish(mut self) -> ParsedNdjson {
        if !self.remainder.is_empty() {
            let rem = std::mem::take(&mut self.remainder);
            let stripped = rem.strip_suffix('\r').unwrap_or(&rem);
            self.process_line(stripped);
        }
        if self.assistant_text.is_empty() && !self.non_json_lines.is_empty() {
            self.assistant_text = self.non_json_lines.join("\n").trim().to_string();
        }
        ParsedNdjson {
            assistant_text: self.assistant_text,
            stop_reason: self.stop_reason,
            error_message: self.error_message,
            model: self.model,
            provider: self.provider,
            usage: self.usage,
        }
    }
}

fn value_to_opt_string(v: &Value) -> Option<String> {
    match v {
        Value::Null => None,
        Value::String(s) => Some(s.clone()),
        other => Some(other.to_string()),
    }
}

pub fn parse_ndjson_output(stdout: &str) -> ParsedNdjson {
    let mut parser = NdjsonParser::new();
    parser.push_str(stdout);
    parser.finish()
}

#[derive(Debug, Clone)]
pub struct OmpExecResult {
    pub ok: bool,
    pub exit_code: i32,
    pub timed_out: bool,
    pub response: String,
    pub stop_reason: Option<String>,
    pub error_message: Option<String>,
    pub model: Option<String>,
    pub provider: Option<String>,
    pub usage: Option<Value>,
    pub stderr: String,
}

fn read_bounded_stdout_line<R: BufRead>(
    reader: &mut R,
    buf: &mut Vec<u8>,
    max_bytes: usize,
) -> io::Result<Option<bool>> {
    buf.clear();
    let mut overflowed = false;
    loop {
        let available = match reader.fill_buf() {
            Ok(slice) => slice,
            Err(err) if err.kind() == io::ErrorKind::Interrupted => continue,
            Err(err) => return Err(err),
        };
        if available.is_empty() {
            return if buf.is_empty() && !overflowed {
                Ok(None)
            } else {
                Ok(Some(overflowed))
            };
        }
        if let Some(pos) = available.iter().position(|&b| b == b'\n') {
            let take = pos + 1;
            if !overflowed && buf.len() + take <= max_bytes {
                buf.extend_from_slice(&available[..take]);
            } else {
                overflowed = true;
                buf.clear();
            }
            reader.consume(take);
            return Ok(Some(overflowed));
        }
        let len = available.len();
        if !overflowed && buf.len() + len <= max_bytes {
            buf.extend_from_slice(available);
        } else {
            overflowed = true;
            buf.clear();
        }
        reader.consume(len);
    }
}

fn read_stdout_ndjson<R: Read>(stdout: R) -> ParsedNdjson {
    let mut reader = BufReader::with_capacity(8192, stdout);
    let mut parser = NdjsonParser::new();
    let mut buf = Vec::new();
    loop {
        match read_bounded_stdout_line(&mut reader, &mut buf, MAX_CONTENT_LENGTH) {
            Ok(None) => break,
            Ok(Some(true)) => continue,
            Ok(Some(false)) => {
                if buf.last() == Some(&b'\n') {
                    buf.pop();
                }
                if buf.last() == Some(&b'\r') {
                    buf.pop();
                }
                let line = String::from_utf8_lossy(&buf);
                parser.push_line(&line);
            }
            Err(_) => break,
        }
    }
    parser.finish()
}

fn read_stderr_capped<R: Read>(mut stderr: R) -> (String, bool) {
    let mut acc = String::new();
    let mut char_count = 0usize;
    let mut truncated = false;
    let mut buf = [0u8; 8192];
    loop {
        match stderr.read(&mut buf) {
            Ok(0) => break,
            Ok(n) => {
                let piece = String::from_utf8_lossy(&buf[..n]);
                char_count += piece.chars().count();
                acc.push_str(&piece);
                if char_count > MAX_STDERR_CHARS {
                    let excess = char_count - MAX_STDERR_CHARS;
                    if let Some((byte_idx, _)) = acc.char_indices().nth(excess) {
                        acc.drain(..byte_idx);
                    } else {
                        acc.clear();
                    }
                    char_count = MAX_STDERR_CHARS;
                    truncated = true;
                }
            }
            Err(err) if err.kind() == io::ErrorKind::Interrupted => continue,
            Err(_) => break,
        }
    }
    (acc, truncated)
}

pub fn execute_omp(
    args: &[String],
    cwd: &Path,
    use_subscription: bool,
    prompt_stdin: &str,
    timeout_seconds: f64,
    server_env: &ServerEnv,
) -> OmpExecResult {
    if cwd.as_os_str().is_empty() || !cwd.exists() {
        return OmpExecResult {
            ok: false,
            exit_code: 2,
            timed_out: false,
            response: String::new(),
            stop_reason: None,
            error_message: None,
            model: None,
            provider: None,
            usage: None,
            stderr: format!("Working directory does not exist: {}", cwd.display()),
        };
    }

    let base_env = server_env.snapshot();
    let Some(exe) = resolve_omp_executable(&base_env) else {
        return OmpExecResult {
            ok: false,
            exit_code: 127,
            timed_out: false,
            response: String::new(),
            stop_reason: None,
            error_message: None,
            model: None,
            provider: None,
            usage: None,
            stderr: "omp executable not found on PATH.".to_string(),
        };
    };
    let env_map = build_child_env(server_env, use_subscription, Some(cwd));
    let mut cmd = match build_omp_command(&exe, args, Some(cwd), &env_map) {
        Ok(c) => c,
        Err(msg) => {
            return OmpExecResult {
                ok: false,
                exit_code: 2,
                timed_out: false,
                response: String::new(),
                stop_reason: None,
                error_message: Some(msg.clone()),
                model: None,
                provider: None,
                usage: None,
                stderr: msg,
            };
        }
    };
    cmd.stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    let mut child = match cmd.spawn() {
        Ok(c) => c,
        Err(err) => {
            return OmpExecResult {
                ok: false,
                exit_code: 1,
                timed_out: false,
                response: String::new(),
                stop_reason: None,
                error_message: None,
                model: None,
                provider: None,
                usage: None,
                stderr: format!("Failed to spawn omp: {err}"),
            };
        }
    };

    let pid = child.id();
    let job = dmb_core::windows_job::JobGuard::new_kill_on_close().ok();
    if let Some(ref j) = job {
        let _ = j.assign_pid(pid);
    }

    let stdin_pipe = child.stdin.take();
    let stdout_pipe = child.stdout.take();
    let stderr_pipe = child.stderr.take();

    let timeout_ms = (timeout_seconds * 1000.0).round().max(50.0) as u64;
    let deadline = Instant::now() + Duration::from_millis(timeout_ms);

    let (parsed, (stderr_raw, stderr_truncated), timed_out, exit_code) =
        std::thread::scope(|scope| {
            let stdin_handle = stdin_pipe.map(|mut sin| {
                scope.spawn(move || {
                    if !prompt_stdin.is_empty() {
                        let _ = sin.write_all(prompt_stdin.as_bytes());
                    }
                    let _ = sin.flush();
                    drop(sin);
                })
            });

            let stdout_handle = stdout_pipe.map(|sout| scope.spawn(move || read_stdout_ndjson(sout)));
            let stderr_handle = stderr_pipe.map(|serr| scope.spawn(move || read_stderr_capped(serr)));

            let mut timed_out = false;
            let mut sleep_ms = 2u64;
            let exit_status = loop {
                match child.try_wait() {
                    Ok(Some(status)) => break Some(status),
                    Ok(None) => {
                        let now = Instant::now();
                        if now >= deadline {
                            timed_out = true;
                            if let Some(ref j) = job {
                                j.terminate(124);
                            }
                            dmb_core::process::kill_process_tree(pid);
                            let _ = child.kill();
                            let _ = child.wait();
                            break None;
                        }
                        let rem = deadline.saturating_duration_since(now);
                        let pause = Duration::from_millis(sleep_ms).min(rem);
                        std::thread::sleep(pause);
                        sleep_ms = (sleep_ms * 2).min(15);
                    }
                    Err(_) => break None,
                }
            };

            // Drop job guard after process exits/is terminated.
            drop(job);

            if let Some(h) = stdin_handle {
                let _ = h.join();
            }
            let parsed = stdout_handle
                .and_then(|h| h.join().ok())
                .unwrap_or_default();
            let stderr_res = stderr_handle
                .and_then(|h| h.join().ok())
                .unwrap_or_default();
            let code = exit_status.and_then(|s| s.code()).unwrap_or(1);

            (parsed, stderr_res, timed_out, code)
        });

    let trimmed_stderr = stderr_raw.trim();
    let clean_stderr = if stderr_truncated {
        format!("[stderr truncated]\n{trimmed_stderr}")
    } else {
        trimmed_stderr.to_string()
    };

    if timed_out {
        let timeout_msg =
            format!("omp timed out after {timeout_seconds}s and its process tree was terminated.");
        let combined_stderr = if clean_stderr.is_empty() {
            timeout_msg.clone()
        } else {
            format!("{clean_stderr}\n{timeout_msg}")
        };
        return OmpExecResult {
            ok: false,
            exit_code: 124,
            timed_out: true,
            response: parsed.assistant_text,
            stop_reason: Some("timeout".to_string()),
            error_message: Some(timeout_msg),
            model: parsed.model,
            provider: parsed.provider,
            usage: parsed.usage,
            stderr: combined_stderr,
        };
    }

    let ok = exit_code == 0 && parsed.stop_reason.as_deref() != Some("error");
    OmpExecResult {
        ok,
        exit_code,
        timed_out: false,
        response: parsed.assistant_text,
        stop_reason: parsed.stop_reason,
        error_message: parsed.error_message,
        model: parsed.model,
        provider: parsed.provider,
        usage: parsed.usage,
        stderr: clean_stderr,
    }
}

#[derive(Debug, Clone)]
pub struct OmpCliStatus {
    pub available: bool,
    pub executable: Option<String>,
    pub version: Option<String>,
}

pub fn inspect_omp_cli(server_env: &ServerEnv) -> OmpCliStatus {
    let env_map = server_env.snapshot();
    let Some(exe) = resolve_omp_executable(&env_map) else {
        return OmpCliStatus {
            available: false,
            executable: None,
            version: None,
        };
    };
    let exe_str = exe.to_string_lossy().to_string();
    let args = vec!["--version".to_string()];
    let Ok(mut cmd) = build_omp_command(&exe, &args, None, &env_map) else {
        return OmpCliStatus {
            available: false,
            executable: Some(exe_str),
            version: None,
        };
    };
    cmd.stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null());
    let Ok(mut child) = cmd.spawn() else {
        return OmpCliStatus {
            available: false,
            executable: Some(exe_str),
            version: None,
        };
    };

    let pid = child.id();
    let job = dmb_core::windows_job::JobGuard::new_kill_on_close().ok();
    if let Some(ref j) = job {
        let _ = j.assign_pid(pid);
    }

    let stdout_pipe = child.stdout.take();
    let deadline = Instant::now() + Duration::from_secs(20);

    let (stdout_text, ok) = std::thread::scope(|scope| {
        let out_handle = stdout_pipe.map(|sout| {
            scope.spawn(move || {
                let mut buf = Vec::new();
                let _ = sout.take(64 * 1024).read_to_end(&mut buf);
                String::from_utf8_lossy(&buf).into_owned()
            })
        });

        let mut sleep_ms = 2u64;
        let status = loop {
            match child.try_wait() {
                Ok(Some(st)) => break Some(st),
                Ok(None) => {
                    let now = Instant::now();
                    if now >= deadline {
                        if let Some(ref j) = job {
                            j.terminate(124);
                        }
                        dmb_core::process::kill_process_tree(pid);
                        let _ = child.kill();
                        let _ = child.wait();
                        break None;
                    }
                    let rem = deadline.saturating_duration_since(now);
                    std::thread::sleep(Duration::from_millis(sleep_ms).min(rem));
                    sleep_ms = (sleep_ms * 2).min(20);
                }
                Err(_) => break None,
            }
        };
        drop(job);
        let text = out_handle
            .and_then(|h| h.join().ok())
            .unwrap_or_default();
        (text, status.map(|s| s.success()).unwrap_or(false))
    });

    let version_line = stdout_text
        .lines()
        .map(str::trim)
        .rfind(|s| !s.is_empty())
        .map(ToOwned::to_owned);

    OmpCliStatus {
        available: ok,
        executable: Some(exe_str),
        version: version_line,
    }
}
