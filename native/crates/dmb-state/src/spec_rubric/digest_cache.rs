//! Content digests for the tree fingerprint, reused across calls while a file's stat is unchanged.
//!
//! Every per-turn hook fingerprints the whole tree; hashing every byte made a stop cost seconds on
//! multi-GB repositories. Cached digests are keyed by size, mtime and (on Unix) ctime, inode and
//! device, so the fingerprint stays byte-identical to a full hash. A digest is cached only when
//! the file last changed more than `RACY_NS` before the fingerprint started, so a same-size rewrite
//! inside the filesystem's timestamp granularity cannot keep a stale entry (git's racy-clean rule).
//!
//! The cache is off unless the thread opts in (`enable`), and `full_content_hash` bypasses it for
//! ship checks: a rewrite that restores a file's old mtime can fool a stat key, never a full hash.

use super::{file_digest, rubric_dir, worktree_mode};
use dmb_core::crypto::sha256_hex;
use dmb_core::paths::atomic_write_text;
use std::cell::Cell;
use std::collections::{BTreeMap, HashMap};
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::OnceLock;
use std::thread;
use std::time::{SystemTime, UNIX_EPOCH};

const CACHE_FILE: &str = "digest-cache.tsv";
const HEADER: &str = "dmb-digest-cache-v1";
const RACY_NS: u128 = 3_000_000_000;
const MAX_HASH_THREADS: usize = 8;

thread_local! {
    static ENABLED: Cell<bool> = const { Cell::new(false) };
    static STRICT: Cell<bool> = const { Cell::new(false) };
    static RACY_WINDOW_NS: Cell<u128> = const { Cell::new(RACY_NS) };
}

/// Tests cannot backdate a Unix ctime, so they shrink the settle window instead.
#[cfg(test)]
pub(super) fn set_racy_window_ns(ns: u128) {
    RACY_WINDOW_NS.with(|w| w.set(ns));
}

/// Lets fingerprints on this thread reuse and record cached digests.
pub fn enable() {
    ENABLED.with(|e| e.set(true));
}

/// Runs `f` with every file hashed from disk; refreshed digests are still recorded.
pub fn full_content_hash<T>(f: impl FnOnce() -> T) -> T {
    let prev = STRICT.with(|s| s.replace(true));
    let out = f();
    STRICT.with(|s| s.set(prev));
    out
}

struct Stat {
    key: String,
    changed_ns: Option<u128>,
}

fn nanos(t: SystemTime) -> Option<u128> {
    t.duration_since(UNIX_EPOCH).ok().map(|d| d.as_nanos())
}

impl Stat {
    fn of(meta: &fs::Metadata) -> Stat {
        let mtime = meta.modified().ok().and_then(nanos);
        let mtime_txt = mtime.map_or_else(|| "?".to_string(), |n| n.to_string());
        #[cfg(unix)]
        {
            use std::os::unix::fs::MetadataExt;
            let ctime = u128::try_from(meta.ctime()).ok().map(|s| s * 1_000_000_000 + meta.ctime_nsec() as u128);
            Stat {
                key: format!("{}:{mtime_txt}:{}.{}:{}:{}", meta.len(), meta.ctime(), meta.ctime_nsec(), meta.ino(), meta.dev()),
                changed_ns: mtime.zip(ctime).map(|(m, c)| m.max(c)),
            }
        }
        #[cfg(windows)]
        {
            use std::os::windows::fs::MetadataExt;
            Stat { key: format!("{}:{mtime_txt}:{}", meta.len(), meta.creation_time()), changed_ns: mtime }
        }
        #[cfg(not(any(unix, windows)))]
        {
            Stat { key: format!("{}:{mtime_txt}", meta.len()), changed_ns: mtime }
        }
    }
}

struct Cache {
    file: PathBuf,
    entries: HashMap<String, (String, String)>,
}

impl Cache {
    fn load(root: &Path) -> Option<Cache> {
        if !ENABLED.with(Cell::get) {
            return None;
        }
        let file = rubric_dir(root).ok()?.join(CACHE_FILE);
        let entries = fs::read_to_string(&file).map(|text| parse_entries(&text)).unwrap_or_default();
        Some(Cache { file, entries })
    }

    fn lookup(&self, path: &str, key: &str) -> Option<&str> {
        if STRICT.with(Cell::get) {
            return None;
        }
        self.entries.get(path).filter(|(k, _)| k == key).map(|(_, d)| d.as_str())
    }

    fn save(&self, store: &[(String, String, String)]) {
        let changed = store.len() != self.entries.len()
            || store.iter().any(|(path, key, digest)| {
                self.entries.get(path).is_none_or(|(k, d)| k != key || d != digest)
            });
        if !changed {
            return;
        }
        let mut text = String::with_capacity(store.len() * 160);
        text.push_str(HEADER);
        for (path, key, digest) in store {
            text.push('\n');
            text.push_str(key);
            text.push('\t');
            text.push_str(digest);
            text.push('\t');
            text.push_str(path);
        }
        let _ = atomic_write_text(&self.file, &text);
    }
}

/// `path -> (stat key, digest)` from `<key>\t<digest>\t<path>` rows; empty for another format.
fn parse_entries(text: &str) -> HashMap<String, (String, String)> {
    let mut lines = text.split('\n');
    if lines.next() != Some(HEADER) {
        return HashMap::new();
    }
    lines
        .filter_map(|line| {
            let mut cols = line.splitn(3, '\t');
            let (key, digest, path) = (cols.next()?, cols.next()?, cols.next()?);
            Some((path.to_string(), (key.to_string(), digest.to_string())))
        })
        .collect()
}

struct Miss {
    path: String,
    mode: String,
    stat: Stat,
}

/// `<mode> <digest>` for each listed path still on disk: `120000 <target digest>` for symlinks,
/// `nonfile` for anything that is not a regular file.
pub(super) fn content_entries(root: &Path, modes: BTreeMap<String, Option<String>>) -> BTreeMap<String, String> {
    let started = nanos(SystemTime::now()).unwrap_or(0);
    let cache = Cache::load(root);
    let mut out = BTreeMap::new();
    let mut store = Vec::new();
    let mut misses = Vec::new();
    for (path, index_mode) in modes {
        let abs = root.join(&path);
        let Ok(meta) = fs::symlink_metadata(&abs) else {
            continue;
        };
        if meta.file_type().is_symlink() {
            let Ok(target) = fs::read_link(&abs) else {
                continue;
            };
            out.insert(path, format!("120000 {}", sha256_hex(target.to_string_lossy().as_bytes())));
            continue;
        }
        if !meta.is_file() {
            out.insert(path, "nonfile".to_string());
            continue;
        }
        let mode = worktree_mode(&meta, index_mode.as_deref());
        let stat = Stat::of(&meta);
        match cache.as_ref().and_then(|c| c.lookup(&path, &stat.key)) {
            Some(digest) => {
                out.insert(path.clone(), format!("{mode} {digest}"));
                store.push((path, stat.key, digest.to_string()));
            }
            None => misses.push(Miss { path, mode, stat }),
        }
    }
    let digests = hash_files(root, &misses);
    for (miss, digest) in misses.into_iter().zip(digests) {
        let window = RACY_WINDOW_NS.with(Cell::get);
        let settled = miss.stat.changed_ns.is_some_and(|ns| ns + window < started);
        let entry = format!("{} {digest}", miss.mode);
        if settled && digest != "missing" && digest != "nonfile" && !miss.path.contains('\n') {
            store.push((miss.path.clone(), miss.stat.key, digest));
        }
        out.insert(miss.path, entry);
    }
    if let Some(cache) = cache {
        cache.save(&store);
    }
    out
}

fn hash_files(root: &Path, misses: &[Miss]) -> Vec<String> {
    let threads = thread::available_parallelism().map_or(1, |n| n.get()).min(MAX_HASH_THREADS).min(misses.len());
    if threads <= 1 {
        return misses.iter().map(|m| file_digest(&root.join(&m.path))).collect();
    }
    let next = AtomicUsize::new(0);
    let slots: Vec<OnceLock<String>> = misses.iter().map(|_| OnceLock::new()).collect();
    thread::scope(|scope| {
        for _ in 0..threads {
            scope.spawn(|| loop {
                let i = next.fetch_add(1, Ordering::Relaxed);
                let Some(miss) = misses.get(i) else { break };
                let _ = slots[i].set(file_digest(&root.join(&miss.path)));
            });
        }
    });
    slots.into_iter().map(|s| s.into_inner().unwrap_or_else(|| "missing".to_string())).collect()
}
