//! Lends running copies of the app under test. A copy stays up between tests, so a test costs a reset
//! instead of a start, and it belongs to one test at a time. The lease is an operating-system file
//! lock, so a killed test gives its copy back.

mod cli;
mod copy;
mod process;

use std::fs::{self, File, OpenOptions, TryLockError};
use std::io;
use std::path::{Path, PathBuf};
use std::thread;
use std::time::Duration;

use serde::Deserialize;

pub use cli::run_cli;
use copy::Copy;

const LOOK_EVERY: Duration = Duration::from_millis(200);

fn default_seconds() -> u64 { 60 }

/// `.deepmodebot/world.json`. In every command and address `{port}`, `{slot}` and `{world}` are filled in.
#[derive(Clone, Debug, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Settings {
    /// How many copies may run at once.
    pub slots: u16,
    /// Port of the first copy. The others follow it.
    pub port: u16,
    /// Starts one copy and keeps running.
    pub start: String,
    /// Address that answers with success once a copy is ready. Without it an open port is enough.
    pub ready: Option<String>,
    #[serde(default = "default_seconds")]
    pub ready_seconds: u64,
    /// Puts a running copy back to the wanted world. Without it a copy is started anew for each test.
    pub reset: Option<String>,
    /// The app picks up changed sources by itself, so a change needs no new start.
    #[serde(default)]
    pub live: bool,
}

impl Settings {
    pub fn read(root: &Path) -> Result<Self, String> {
        let file = root.join(".deepmodebot").join("world.json");
        let text = fs::read_to_string(&file).map_err(|error| format!("{}: {error}", file.display()))?;
        Self::parse(&text).map_err(|error| format!("{}: {error}", file.display()))
    }

    fn parse(text: &str) -> Result<Self, String> {
        let settings: Self = serde_json::from_str(text).map_err(|error| error.to_string())?;
        if settings.slots == 0 { return Err("slots must be at least 1".into()); }
        if settings.port < 1024 || settings.port.checked_add(settings.slots - 1).is_none() { return Err("the ports must be between 1024 and 65535".into()); }
        if settings.slots > 1 && !settings.start.contains("{port}") { return Err("start must contain {port}, or all copies would use the same one".into()); }
        if settings.ready.as_ref().is_some_and(|ready| copy::address(ready).is_none()) { return Err("ready must be an http:// address on 127.0.0.1 or localhost".into()); }
        Ok(settings)
    }
}

/// A copy lent to one test until this is dropped.
pub struct Lease {
    pub copy: Copy,
    _lock: File,
}

fn lock_file(path: &Path) -> io::Result<File> {
    OpenOptions::new().create(true).truncate(false).read(true).write(true).open(path)
}

fn try_lock(path: &Path) -> Result<Option<File>, String> {
    let file = lock_file(path).map_err(|error| format!("{}: {error}", path.display()))?;
    match file.try_lock() {
        Ok(()) => Ok(Some(file)),
        Err(TryLockError::WouldBlock) => Ok(None),
        Err(TryLockError::Error(error)) => Err(format!("{}: {error}", path.display())),
    }
}

pub struct Pool {
    root: PathBuf,
    dir: PathBuf,
    settings: Settings,
}

impl Pool {
    pub fn open(root: &Path) -> Result<Self, String> {
        let root = dmb_core::paths::real_path(root);
        let settings = Settings::read(&root)?;
        let dir = dmb_core::paths::ensure_scratch_dir(&root).map_err(|error| error.to_string())?.join("world");
        fs::create_dir_all(&dir).map_err(|error| format!("{}: {error}", dir.display()))?;
        Ok(Self { root, dir, settings })
    }

    fn copy(&self, slot: u16) -> Copy { Copy::new(&self.root, &self.dir, &self.settings, slot) }

    fn lock_path(&self, slot: u16) -> PathBuf { self.dir.join(format!("slot{slot}.lock")) }

    /// A free copy, a running one first. `None` when all are lent.
    fn free(&self) -> Result<Option<Lease>, String> {
        let mut slots: Vec<u16> = (0..self.settings.slots).collect();
        slots.sort_by_key(|slot| !self.copy(*slot).answers());
        for slot in slots {
            if let Some(lock) = try_lock(&self.lock_path(slot))? { return Ok(Some(Lease { copy: self.copy(slot), _lock: lock })); }
        }
        Ok(None)
    }

    /// Waits for a copy and puts it into the wanted world.
    pub fn lend(&self, world: &str, waiting: impl FnOnce()) -> Result<Lease, String> {
        let mut waiting = Some(waiting);
        loop {
            if let Some(lease) = self.free()? {
                lease.copy.prepare(world, &lease._lock)?;
                return Ok(lease);
            }
            if let Some(waiting) = waiting.take() { waiting(); }
            thread::sleep(LOOK_EVERY);
        }
    }

    /// Every slot as `(slot, port, runs, lent)`.
    pub fn slots(&self) -> Result<Vec<(u16, u16, bool, bool)>, String> {
        (0..self.settings.slots).map(|slot| {
            let copy = self.copy(slot);
            Ok((slot, copy.port, copy.answers(), try_lock(&self.lock_path(slot))?.is_none()))
        }).collect()
    }

    /// Ends all copies that no test uses. Returns how many ended and how many are lent.
    pub fn stop(&self) -> Result<(usize, usize), String> {
        let (mut ended, mut lent) = (0, 0);
        for slot in 0..self.settings.slots {
            match try_lock(&self.lock_path(slot))? {
                Some(_lock) => ended += usize::from(self.copy(slot).stop()?),
                None => lent += 1,
            }
        }
        Ok((ended, lent))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn settings_that_cannot_work_are_refused_with_the_reason() {
        let good = r#"{"slots":2,"port":4100,"start":"serve {port}","ready":"http://127.0.0.1:{port}/up"}"#;
        assert_eq!(Settings::parse(good).unwrap().ready_seconds, 60);
        for (from, to, reason) in [
            ("\"slots\":2", "\"slots\":0", "at least 1"),
            ("4100", "80", "between 1024"),
            ("4100", "65535", "between 1024"),
            ("serve {port}", "serve", "{port}"),
            ("127.0.0.1", "example.com", "127.0.0.1"),
            ("\"slots\"", "\"slot\"", "slot"),
        ] {
            let error = Settings::parse(&good.replace(from, to)).unwrap_err();
            assert!(error.contains(reason), "{error}");
        }
    }
}
