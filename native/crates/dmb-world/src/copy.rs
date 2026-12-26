//! One running copy of the app.

use std::fs;
use std::io::{Read, Write};
use std::net::{SocketAddr, TcpStream};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::thread;
use std::time::{Duration, Instant};

use dmb_core::crypto::{sha256_file, sha256_hex};
use dmb_core::git::git_stdout;
use dmb_core::leased::LeasedChild;
use dmb_core::process::{keep_own_output, kill_process_tree, shell};
use serde::{Deserialize, Serialize};

use crate::process::{inspect, Process};
use crate::Settings;

const ANSWER_WITHIN: Duration = Duration::from_millis(500);

/// Path of an `http://` address on this machine. Its host and port are the copy's own.
pub(crate) fn address(url: &str) -> Option<&str> {
    let rest = url.strip_prefix("http://")?;
    let (host, path) = rest.find('/').map_or((rest, "/"), |at| rest.split_at(at));
    matches!(host.split(':').next(), Some("127.0.0.1" | "localhost")).then_some(path)
}

#[derive(Serialize, Deserialize)]
struct Started {
    pid: u32,
    identity: Option<String>,
    /// The command and the state of the sources it was started with.
    from: Option<String>,
}

impl Started {
    fn process(&self) -> Result<Option<Process>, String> {
        let Some(identity) = &self.identity else { return Ok(None) };
        if !(2..=i32::MAX as u32).contains(&self.pid) { return Ok(None); }
        let process = inspect(self.pid).map_err(|error| format!("cannot verify process {}: {error}", self.pid))?;
        Ok(process.filter(|process| process.identity == *identity))
    }
}

pub struct Copy {
    pub slot: u16,
    pub port: u16,
    root: PathBuf,
    dir: PathBuf,
    settings: Settings,
}

/// A shell command in the root of the project. It outlives this process.
fn command(line: &str, root: &Path) -> Command {
    let mut command = shell(line);
    #[cfg(unix)]
    std::os::unix::process::CommandExt::process_group(&mut command, 0);
    command.current_dir(root).stdin(Stdio::null());
    command
}

fn snapshot_dir(root: &Path, dir: &Path, state: &mut String) -> Option<()> {
    let mut entries = fs::read_dir(dir).ok()?.collect::<Result<Vec<_>, _>>().ok()?;
    entries.sort_by_cached_key(|entry| entry.file_name());
    for entry in entries {
        let path = entry.path();
        let relative = path.strip_prefix(root).ok()?.to_str()?;
        if matches!(relative, ".git" | ".scratch") { continue; }
        let kind = entry.file_type().ok()?;
        state.push_str(relative);
        state.push('\0');
        if kind.is_dir() {
            state.push('d');
            snapshot_dir(root, &path, state)?;
        } else if kind.is_file() {
            state.push('f');
            state.push_str(&sha256_file(&path).ok()?);
        } else {
            return None;
        }
    }
    Some(())
}

fn snapshot(root: &Path, state: &mut String) -> Option<()> {
    let head = root.join(".git").exists().then(|| git_stdout(root, &["rev-parse", "HEAD"])).flatten();
    let Some(head) = head else {
        state.push_str("\0files\0");
        return snapshot_dir(root, root, state);
    };
    state.push_str("\0git\0");
    state.push_str(&head);
    state.push_str(&git_stdout(root, &["diff", "HEAD", "--binary", "--no-ext-diff"])?);
    let others = git_stdout(root, &["ls-files", "--others", "--exclude-standard", "-z"])?;
    for file in others.split_terminator('\0') {
        state.push('\0');
        state.push_str(file);
        state.push('\0');
        state.push_str(&sha256_file(&root.join(file)).ok()?);
    }
    Some(())
}

impl Copy {
    pub(crate) fn new(root: &Path, dir: &Path, settings: &Settings, slot: u16) -> Self {
        Self { slot, port: settings.port + slot, root: root.into(), dir: dir.into(), settings: settings.clone() }
    }

    fn fill(&self, text: &str, world: &str) -> String {
        text.replace("{port}", &self.port.to_string()).replace("{slot}", &self.slot.to_string()).replace("{world}", world)
    }

    fn file(&self, extension: &str) -> PathBuf { self.dir.join(format!("slot{}.{extension}", self.slot)) }

    pub fn log(&self) -> PathBuf { self.file("log") }

    fn connect(&self) -> Option<TcpStream> {
        TcpStream::connect_timeout(&SocketAddr::from(([127, 0, 0, 1], self.port)), ANSWER_WITHIN).ok()
    }

    pub fn answers(&self) -> bool { self.connect().is_some() }

    fn ready(&self) -> bool {
        let Some(path) = self.settings.ready.as_deref().and_then(address) else { return self.answers() };
        let Some(mut stream) = self.connect() else { return false };
        let _ = stream.set_read_timeout(Some(Duration::from_secs(5)));
        let request = format!("GET {} HTTP/1.1\r\nHost: 127.0.0.1:{}\r\nConnection: close\r\n\r\n", self.fill(path, ""), self.port);
        let mut status = [0u8; 12];
        stream.write_all(request.as_bytes()).is_ok() && stream.read_exact(&mut status).is_ok()
            && status.starts_with(b"HTTP/1.") && matches!(status[9], b'2' | b'3')
    }

    /// What a running copy was started from. Another value means that it is out of date.
    fn source(&self) -> Option<String> {
        self.settings.reset.as_ref()?;
        let mut state = self.fill(&self.settings.start, "");
        if !self.settings.live { snapshot(&self.root, &mut state)?; }
        Some(sha256_hex(state.as_bytes()))
    }

    fn started(&self) -> Option<Started> { serde_json::from_str(&fs::read_to_string(self.file("json")).ok()?).ok() }

    /// Ends the copy if this pool started it. Returns whether one ran.
    pub(crate) fn stop(&self) -> Result<bool, String> {
        let Some(started) = self.started() else { return Ok(false) };
        let process = started.process()?;
        if let Some(owner) = &process {
            owner.terminate(started.pid).map_err(|error| format!("cannot stop process {}: {error}", started.pid))?;
            let end = Instant::now() + Duration::from_secs(10);
            while started.process()?.is_some() {
                if Instant::now() > end { return Err(format!("process {} does not end", started.pid)); }
                thread::sleep(Duration::from_millis(50));
            }
        }
        fs::remove_file(self.file("json")).map_err(|error| error.to_string())?;
        Ok(process.is_some())
    }

    /// Waits until the listener of a copy that was just ended is gone. Its group leader can vanish while
    /// other members of the group still hold the port. Another program on the port stays and is reported
    /// by the caller.
    fn await_released(&self) {
        let end = Instant::now() + Duration::from_secs(10);
        while self.answers() && Instant::now() < end { thread::sleep(Duration::from_millis(50)); }
    }

    fn record(&self, pid: u32, from: Option<String>) -> std::io::Result<()> {
        let owner = inspect(pid)?.ok_or_else(|| std::io::Error::other("app process is no longer running"))?;
        let started = Started { pid, identity: Some(owner.identity), from };
        dmb_core::paths::atomic_write_bytes(&self.file("json"), &serde_json::to_vec(&started)?)
    }

    fn start(&self, world: &str, from: Option<String>) -> Result<(), String> {
        if self.stop()? { self.await_released(); }
        if self.answers() { return Err(format!("port {} is in use by another program", self.port)); }
        let log = fs::File::create(self.log()).map_err(|error| error.to_string())?;
        let errors = log.try_clone().map_err(|error| error.to_string())?;
        keep_own_output().map_err(|error| error.to_string())?;
        let mut child = command(&self.fill(&self.settings.start, world), &self.root).stdout(log).stderr(errors).spawn()
            .map_err(|error| format!("cannot start the app: {error}"))?;
        let recorded = self.record(child.id(), from);
        let end = Instant::now() + Duration::from_secs(self.settings.ready_seconds);
        loop {
            let ready = recorded.is_ok() && self.ready();
            let what = if let Some(status) = child.try_wait().map_err(|error| error.to_string())? {
                format!("ended at once ({status})")
            } else if let Err(error) = recorded {
                kill_process_tree(child.id());
                let _ = child.wait();
                return Err(format!("cannot record the app process: {error}"));
            } else if ready {
                return Ok(());
            } else if Instant::now() > end {
                kill_process_tree(child.id());
                let _ = child.wait();
                format!("is not ready after {} s", self.settings.ready_seconds)
            } else {
                thread::sleep(Duration::from_millis(50));
                continue;
            };
            let log = fs::read_to_string(self.log()).unwrap_or_default();
            let last: Vec<&str> = log.lines().rev().take(15).collect();
            return Err(format!("the app on port {} {what}\n{}", self.port, last.into_iter().rev().collect::<Vec<_>>().join("\n")));
        }
    }

    /// Runs the reset under the lease, so that its process tree ends before the slot is given back.
    fn reset(&self, world: &str, lock: &fs::File) -> Result<(), String> {
        let Some(reset) = &self.settings.reset else { return Ok(()) };
        let path = self.file("reset.log");
        let log = fs::File::create(&path).map_err(|error| format!("cannot run the reset: {error}"))?;
        let errors = log.try_clone().map_err(|error| format!("cannot run the reset: {error}"))?;
        let root = self.root.clone();
        let line = shell(&self.fill(reset, world));
        let child = LeasedChild::spawn(lock, line, move |cmd| {
            cmd.current_dir(root).stdin(Stdio::null()).stdout(log).stderr(errors);
        }).map_err(|error| format!("cannot run the reset: {error}"))?;
        let status = child.wait().map_err(|error| format!("cannot run the reset: {error}"))?;
        if status.success() { return Ok(()); }
        Err(format!("the reset to {world} failed: {}", fs::read_to_string(&path).unwrap_or_default()))
    }

    /// Makes the copy run the current sources in the wanted world. A copy that cannot be reset is
    /// started anew once.
    pub(crate) fn prepare(&self, world: &str, lock: &fs::File) -> Result<(), String> {
        let from = self.source();
        if let Some(started) = self.started().filter(|started| from.is_some() && started.from == from) {
            if started.process()?.is_some() && self.ready() && self.reset(world, lock).is_ok() { return Ok(()); }
        }
        self.start(world, from)?;
        self.reset(world, lock)
    }
}
