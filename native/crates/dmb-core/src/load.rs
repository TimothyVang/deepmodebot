//! Shares the processor cores of this machine between the heavy commands of every terminal and
//! repository. A command holds an operating-system file lock while it waits and runs, so its cores
//! are free again as soon as it ends, however it ends.

mod cpu;
mod turn;

use std::collections::HashMap;
use std::fs::{self, File, OpenOptions, TryLockError};
use std::io;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode};
use std::sync::OnceLock;
use std::thread;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use serde::{Deserialize, Serialize};

use crate::crypto::random_hex;
use crate::paths::{atomic_write_text, deepmodebot_home};
use crate::windows_job::JobGuard;
pub use cpu::busy;
pub use turn::{may_start, Machine};

const LOOK_EVERY: Duration = Duration::from_millis(500);
/// Set for a command that already holds cores, so that a heavy command inside it does not wait for itself.
const INSIDE: &str = "DMB_LOAD_JOB";

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Kind {
    Normal,
    /// The last check before a merge. It starts before all waiting normal work.
    Landing,
    /// A measurement that needs the machine to itself.
    Alone,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Entry {
    pub id: String,
    pub who: String,
    pub kind: Kind,
    pub cores: usize,
    pub running: bool,
    /// Milliseconds since 1970 at which it began to wait.
    pub since: u64,
}

fn now_ms() -> u64 {
    SystemTime::now().duration_since(UNIX_EPOCH).map_or(0, |elapsed| elapsed.as_millis() as u64)
}

fn lock_file(path: &Path) -> io::Result<File> {
    OpenOptions::new().create(true).truncate(false).read(true).write(true).open(path)
}

fn is_held(path: &Path) -> io::Result<bool> {
    match lock_file(path)?.try_lock() {
        Ok(()) => Ok(false),
        Err(TryLockError::WouldBlock) => Ok(true),
        Err(TryLockError::Error(error)) => Err(error),
    }
}

/// The list of heavy commands, readable and changeable by one process at a time.
struct Turn<'a> {
    dir: &'a Path,
    _only: File,
}

impl<'a> Turn<'a> {
    fn take(dir: &'a Path) -> io::Result<Self> {
        fs::create_dir_all(dir)?;
        let only = lock_file(&dir.join("turn"))?;
        only.lock()?;
        Ok(Self { dir, _only: only })
    }

    /// Everyone still alive. Forgets commands whose process has ended.
    fn entries(&self) -> io::Result<Vec<Entry>> {
        let mut alive = Vec::new();
        for file in fs::read_dir(self.dir)? {
            let path = file?.path();
            if path.extension().is_none_or(|extension| extension != "lock") { continue; }
            let about = path.with_extension("json");
            if is_held(&path)? {
                let text = fs::read_to_string(&about)?;
                alive.push(serde_json::from_str(&text).map_err(io::Error::other)?);
            } else {
                for old in [path, about] {
                    match fs::remove_file(old) {
                        Err(error) if error.kind() != io::ErrorKind::NotFound => return Err(error),
                        _ => {}
                    }
                }
            }
        }
        Ok(alive)
    }

    fn write(&self, entry: &Entry) -> io::Result<()> {
        let text = serde_json::to_string(entry).map_err(io::Error::other)?;
        atomic_write_text(&self.dir.join(&entry.id).with_extension("json"), &text)
    }
}

/// Cores held by this process until it is dropped.
pub struct Held {
    pub entry: Entry,
    dir: PathBuf,
    lock: Option<File>,
}

/// The heavy command of this process, taken once, with what its children must be told.
static OF_PROCESS: OnceLock<(Option<Held>, Vec<(&'static str, String)>)> = OnceLock::new();

/// Waits, the first time, until this process may use a quarter of the machine, and returns the
/// environment for its children. Inside another heavy command it returns at once with nothing.
pub fn hold_for_process(who: &str) -> &'static [(&'static str, String)] {
    &OF_PROCESS.get_or_init(|| {
        if std::env::var_os(INSIDE).is_some() { return (None, Vec::new()); }
        let machine = Machine::this();
        let held = take(&directory(), &machine, Kind::Normal, (machine.cores / 4).max(1), who,
            |entry| eprintln!("load: {} waits for {} cores (dmb load show)", entry.who, entry.cores))
            .and_then(|held| held.outlive().map(|()| held));
        match held {
            Ok(held) => {
                let mut told = vec![(INSIDE, held.entry.id.clone()), ("CARGO_BUILD_JOBS", held.entry.cores.to_string())];
                told.extend(["RUST_TEST_THREADS", "RAYON_NUM_THREADS"].into_iter()
                    .filter(|limit| std::env::var_os(limit).is_none()).map(|limit| (limit, held.entry.cores.to_string())));
                (Some(held), told)
            }
            // Work that cannot be counted still has to be done.
            Err(error) => { eprintln!("load: running uncounted: {error}"); (None, Vec::new()) }
        }
    }).1
}

impl Held {
    /// Limits `child` to these cores. The child also keeps them if this process is killed before it.
    pub fn give_to(&self, child: &mut Command) -> io::Result<()> {
        child.env(INSIDE, &self.entry.id);
        for limit in ["CARGO_BUILD_JOBS", "RUST_TEST_THREADS", "RAYON_NUM_THREADS"] {
            if std::env::var_os(limit).is_none() { child.env(limit, self.entry.cores.to_string()); }
        }
        self.outlive()
    }

    /// Lets every child inherit the lock, so that the cores stay taken until the last one ends.
    fn outlive(&self) -> io::Result<()> {
        #[cfg(unix)]
        if let Some(lock) = &self.lock {
            use std::os::fd::AsRawFd;
            // The lock belongs to the open file, so it lasts until every process that inherited it ends.
            // On Windows the child ends with this process instead.
            if unsafe { libc::fcntl(lock.as_raw_fd(), libc::F_SETFD, 0) } != 0 { return Err(io::Error::last_os_error()); }
        }
        Ok(())
    }
}

impl Drop for Held {
    fn drop(&mut self) {
        let _turn = Turn::take(&self.dir);
        self.lock = None;
        for extension in ["lock", "json"] {
            let _ = fs::remove_file(self.dir.join(&self.entry.id).with_extension(extension));
        }
    }
}

fn enter(dir: &Path, machine: &Machine, kind: Kind, cores: usize, who: &str) -> io::Result<Held> {
    let turn = Turn::take(dir)?;
    let cores = if kind == Kind::Alone { machine.cores } else { cores.clamp(1, machine.budget()) };
    let entry = Entry { id: random_hex(8), who: who.into(), kind, cores, running: false, since: now_ms() };
    let lock = lock_file(&dir.join(&entry.id).with_extension("lock"))?;
    lock.lock()?;
    let held = Held { entry, dir: dir.into(), lock: Some(lock) };
    let written = turn.write(&held.entry);
    drop(turn);
    written.map(|()| held)
}

/// Starts `held` if it is its turn now.
fn try_start(held: &mut Held, machine: &Machine, busy: f64) -> io::Result<bool> {
    let turn = Turn::take(&held.dir)?;
    if !may_start(&held.entry, &turn.entries()?, machine, busy, now_ms()) { return Ok(false); }
    held.entry.running = true;
    turn.write(&held.entry)?;
    Ok(true)
}

/// Waits until `cores` cores are this command's to use. `waiting` is called once, if it has to wait.
pub fn take(dir: &Path, machine: &Machine, kind: Kind, cores: usize, who: &str, waiting: impl FnOnce(&Entry)) -> io::Result<Held> {
    let mut held = enter(dir, machine, kind, cores, who)?;
    let mut waiting = Some(waiting);
    loop {
        if try_start(&mut held, machine, busy(LOOK_EVERY))? { return Ok(held); }
        if let Some(waiting) = waiting.take() { waiting(&held.entry); }
        thread::sleep(LOOK_EVERY);
    }
}

pub fn entries(dir: &Path) -> io::Result<Vec<Entry>> {
    let mut entries = Turn::take(dir)?.entries()?;
    entries.sort_by_key(|entry| (!entry.running, entry.since));
    Ok(entries)
}

/// The one list of this machine.
pub fn directory() -> PathBuf {
    deepmodebot_home().join("load")
}

const USAGE: &str = "Usage: dmb load <command>

  show [--json]             Who uses how many cores, and who waits
  run [OPTIONS] -- COMMAND  Run a heavy command when its cores are free

Options of run:
  --cores N   Cores the command may use (default: a quarter of the machine). Cargo gets this limit too.
  --who NAME  Name in the list (default: the program)
  --land      The last check before a merge: starts before all waiting work
  --alone     A measurement: waits until nothing else runs, and nothing else starts meanwhile";

struct Request {
    kind: Kind,
    cores: usize,
    who: String,
    command: Vec<String>,
}

fn request(args: &[String], machine: &Machine) -> Result<Request, String> {
    let split = args.iter().position(|arg| arg == "--").ok_or("put -- before the command to run")?;
    let command = args[split + 1..].to_vec();
    let program = command.first().ok_or("name a command to run after --")?;
    let mut request = Request { kind: Kind::Normal, cores: (machine.cores / 4).max(1), who: program.clone(), command: command.clone() };
    let mut flags = args[..split].iter();
    while let Some(flag) = flags.next() {
        let mut value = || flags.next().ok_or(format!("{flag} needs a value"));
        match flag.as_str() {
            "--land" if request.kind == Kind::Normal => request.kind = Kind::Landing,
            "--alone" if request.kind == Kind::Normal => request.kind = Kind::Alone,
            "--who" => request.who = value()?.clone(),
            "--cores" => request.cores = value()?.parse().ok().filter(|cores| *cores > 0).ok_or("--cores must be a whole number above 0")?,
            _ => return Err(format!("unexpected argument {flag}")),
        }
    }
    Ok(request)
}

/// Runs the command and ends its whole process tree if this process is ended.
fn run(command: &[String], held: Option<&Held>) -> io::Result<ExitCode> {
    let program = crate::process::which(&command[0]).unwrap_or_else(|| PathBuf::from(&command[0]));
    let mut child = Command::new(program);
    child.args(&command[1..]);
    if let Some(held) = held { held.give_to(&mut child)?; }
    let tree = JobGuard::new_kill_on_close()?;
    let mut child = child.spawn()?;
    tree.assign_pid(child.id())?;
    let status = child.wait()?;
    Ok(ExitCode::from(status.code().and_then(|code| u8::try_from(code).ok()).unwrap_or(1)))
}

fn show(dir: &Path, machine: &Machine, as_json: bool) -> io::Result<()> {
    let entries = entries(dir)?;
    if as_json {
        let used: usize = entries.iter().filter(|entry| entry.running).map(|entry| entry.cores).sum();
        println!("{}", serde_json::json!({ "cores": machine.cores, "budget": machine.budget(), "used": used, "jobs": entries }));
        return Ok(());
    }
    let state: HashMap<bool, &str> = [(true, "runs with"), (false, "waits for")].into();
    println!("{} of {} cores may be shared out. The processor is {:.0}% busy.", machine.budget(), machine.cores, busy(LOOK_EVERY) * 100.0);
    for entry in &entries {
        let minutes = now_ms().saturating_sub(entry.since) / 60_000;
        println!("  {:<24} {} {} cores, {minutes} min", entry.who, state[&entry.running], entry.cores);
    }
    if entries.is_empty() { println!("  Nobody runs or waits."); }
    Ok(())
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let machine = Machine::this();
    let dir = directory();
    let words: Vec<&str> = args.iter().map(String::as_str).collect();
    let result = match words.as_slice() {
        [] | ["show"] => show(&dir, &machine, false),
        ["show", "--json"] => show(&dir, &machine, true),
        ["--help" | "-h" | "help"] | [_, "--help" | "-h"] => { println!("{USAGE}"); Ok(()) }
        ["run", ..] => {
            let request = match request(&args[1..], &machine) {
                Ok(request) => request,
                Err(error) => { eprintln!("load: {error}\n{USAGE}"); return ExitCode::from(2); }
            };
            let held = if std::env::var_os(INSIDE).is_some() { Ok(None) } else {
                take(&dir, &machine, request.kind, request.cores, &request.who,
                    |entry| eprintln!("load: {} waits for {} cores (dmb load show)", entry.who, entry.cores)).map(Some)
            };
            match held.and_then(|held| run(&request.command, held.as_ref())) {
                Ok(code) => return code,
                Err(error) => Err(error),
            }
        }
        _ => { eprintln!("load: unknown command {}\n{USAGE}", words.join(" ")); return ExitCode::from(2); }
    };
    match result {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => { eprintln!("load: {error}"); ExitCode::FAILURE }
    }
}
