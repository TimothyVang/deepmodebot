//! Starts a new worktree with the Rust builds that another worktree already finished. Cargo trusts a
//! build while no source is newer than it, so sources that are identical in both worktrees also take
//! over their timestamps. A source that differs keeps its own and is built again.

use std::collections::HashSet;
use std::fs::{self, File, FileTimes};
use std::io;
use std::path::{Path, PathBuf};
use std::time::SystemTime;

use dmb_core::git::git_stdout;
use dmb_core::walk::parallel_map_limited;

const COPIERS: usize = 8;

fn at(path: &Path) -> impl Fn(io::Error) -> String + '_ {
    move |error| format!("{}: {error}", path.display())
}

/// Packages whose source is in the workspace. All others come from a registry and never change.
fn own_packages(lock: &str) -> HashSet<&str> {
    lock.split("[[package]]").skip(1).filter(|package| !package.contains("\nsource = "))
        .filter_map(|package| package.split("name = \"").nth(1)?.split('"').next()).collect()
}

fn folders(dir: &Path) -> io::Result<Vec<PathBuf>> {
    fs::read_dir(dir)?.map(|entry| entry.map(|entry| entry.path())).filter(|path| path.as_ref().map_or(true, |path| path.is_dir())).collect()
}

/// When Cargo last finished a program or library here, if it stores each package in its own folder.
fn last_build(target: &Path) -> Option<SystemTime> {
    let first = folders(&target.join("debug/build")).ok()?.into_iter().next()?;
    folders(&first).ok()?.first().filter(|unit| unit.join("fingerprint").is_dir())?;
    fs::read_dir(target.join("debug")).ok()?.flatten()
        .filter_map(|entry| entry.metadata().ok().filter(fs::Metadata::is_file)?.modified().ok()).max()
}

/// Keeps Cargo from changing the finished builds while they are read. `None` when it is building now.
fn hold(target: &Path) -> Option<Vec<File>> {
    let mut held = Vec::new();
    for entry in fs::read_dir(target.join("debug")).ok()?.flatten() {
        let name = entry.file_name();
        if name.to_string_lossy().starts_with(".cargo-") {
            let lock = File::open(entry.path()).ok()?;
            lock.try_lock_shared().ok()?;
            held.push(lock);
        }
    }
    Some(held)
}

/// Builds that contain the folder they were made in, or that a build script made.
fn tied_to_its_worktree(unit: &Path) -> bool {
    let mut open = vec![unit.to_path_buf()];
    while let Some(dir) = open.pop() {
        for entry in fs::read_dir(&dir).into_iter().flatten().flatten() {
            let path = entry.path();
            if path.is_dir() {
                if path.file_name().is_some_and(|name| name == "run") { return true; }
                open.push(path);
            } else if path.extension().is_some_and(|extension| extension == "d")
                && fs::read_to_string(&path).map_or(true, |text| text.contains("env-dep:CARGO_MANIFEST_DIR") || text.contains("env-dep:OUT_DIR")) {
                return true;
            }
        }
    }
    false
}

fn set_modified(path: &Path, modified: SystemTime) -> io::Result<()> {
    File::options().write(true).open(path)?.set_times(FileTimes::new().set_modified(modified))
}

fn carry(from: &Path, to: &Path, shared: bool) -> Result<(), String> {
    fs::create_dir_all(to).map_err(at(to))?;
    for entry in fs::read_dir(from).map_err(at(from))? {
        let source = entry.map_err(at(from))?.path();
        let target = to.join(source.file_name().unwrap_or_default());
        if source.is_dir() {
            carry(&source, &target, shared)?;
        } else if !shared || fs::hard_link(&source, &target).is_err() {
            fs::copy(&source, &target).map_err(at(&source))?;
            let modified = fs::metadata(&source).and_then(|data| data.modified()).map_err(at(&source))?;
            set_modified(&target, modified).map_err(at(&target))?;
        }
    }
    Ok(())
}

/// Registry packages are linked because nothing writes to them again; the workspace's own are copied.
fn carry_builds(from: &Path, to: &Path, own: &HashSet<&str>) -> Result<(), String> {
    let mut units = Vec::new();
    for package in folders(&from.join("debug/build")).map_err(at(from))? {
        let shared = !own.contains(package.file_name().unwrap_or_default().to_string_lossy().as_ref());
        units.extend(folders(&package).map_err(at(&package))?.into_iter().map(|unit| (unit, shared)));
    }
    parallel_map_limited(&units, COPIERS, |(unit, shared)| {
        if !shared && tied_to_its_worktree(unit) { return Ok(()); }
        carry(unit, &to.join(unit.strip_prefix(from).map_err(|error| error.to_string())?), *shared)
    }).into_iter().collect()
}

fn take_over_timestamps(from: &Path, to: &Path) -> Result<(), String> {
    let files = git_stdout(to, &["ls-files", "-z"]).ok_or("cannot list the files of the new worktree")?;
    let files: Vec<&str> = files.split_terminator('\0').collect();
    parallel_map_limited(&files, COPIERS, |file| {
        let (old, new) = (from.join(file), to.join(file));
        let (Ok(before), Ok(after)) = (fs::symlink_metadata(&old), fs::symlink_metadata(&new)) else { return Ok(()) };
        if !before.is_file() || !after.is_file() || before.len() != after.len() { return Ok(()); }
        let (Ok(modified), Ok(a), Ok(b)) = (before.modified(), fs::read(&old), fs::read(&new)) else { return Ok(()) };
        if a == b { set_modified(&new, modified).map_err(at(&new)) } else { Ok(()) }
    }).into_iter().collect()
}

/// Gives every Cargo workspace of a new worktree the newest builds of the repository's other
/// worktrees. Leaves a workspace cold when there are none.
pub fn warm(new: &Path) -> Result<(), String> {
    let locks = git_stdout(new, &["ls-files", "-z", "--", "Cargo.lock", "**/Cargo.lock"]).unwrap_or_default();
    let listed = git_stdout(new, &["worktree", "list", "--porcelain"]).unwrap_or_default();
    let others: Vec<&Path> = listed.lines().filter_map(|line| line.strip_prefix("worktree ")).map(Path::new)
        .filter(|other| fs::canonicalize(other).ok() != fs::canonicalize(new).ok()).collect();
    for lock in locks.split_terminator('\0') {
        let workspace = Path::new(lock).parent().unwrap_or(Path::new(""));
        let target = new.join(workspace).join("target");
        if target.exists() { continue; }
        let mut built: Vec<_> = others.iter()
            .filter_map(|other| Some((last_build(&other.join(workspace).join("target"))?, *other))).collect();
        built.sort();
        let Some((_held, from)) = built.iter().rev().find_map(|(_, other)| Some((hold(&other.join(workspace).join("target"))?, *other))) else { continue };
        let packages = fs::read_to_string(new.join(lock)).map_err(at(new))?;
        if let Err(error) = carry_builds(&from.join(workspace).join("target"), &target, &own_packages(&packages))
            .and_then(|()| take_over_timestamps(from, new)) {
            fs::remove_dir_all(&target).map_err(at(&target))?;
            return Err(error);
        }
    }
    Ok(())
}
