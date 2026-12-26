use super::*;
use dmb_core::git::git_stdout;
use dmb_core::paths::{atomic_write_text, real_path};
use std::time::Duration;

// Only direct test invocations can be reused elsewhere. A setup or build step
// may produce files that have to exist in the current worktree.
fn portable(job: &Job) -> bool {
    !job.inputs.is_empty() && !job.allow_soft_fail && !job.steps.is_empty()
        && job.steps.iter().all(|step| {
            let words = step.run.split_whitespace().collect::<Vec<_>>();
            !step.continue_on_error && !step.allow_zero_tests
                && step.run.bytes().all(|b| b.is_ascii_alphanumeric() || b" -_./".contains(&b))
                && words.iter().all(|w| !w.starts_with('/') && !w.contains(".."))
                && test_runner(&words).is_some()
        })
}

fn repository(root: &Path) -> Option<(PathBuf, String)> {
    if ["GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"].iter()
        .any(|key| std::env::var_os(key).is_some()) { return None; }
    let info = git_stdout(root, &["rev-parse", "--path-format=absolute", "--show-toplevel",
        "--git-common-dir", "--absolute-git-dir", "HEAD^{tree}"])?;
    let lines = info.lines().collect::<Vec<_>>();
    let [top, common, admin, tree] = lines.as_slice() else { return None; };
    let common = Path::new(common);
    let admin = Path::new(admin);
    if real_path(Path::new(top)) != root || common != real_path(common)
        || !common.ends_with(".git") || !matches!(tree.len(), 40 | 64)
        || !tree.bytes().all(|b| b.is_ascii_hexdigit()) { return None; }
    // A .git pointer alone cannot enroll an arbitrary checkout into another repo's cache.
    if admin == common {
        if root.join(".git") != common { return None; }
    } else {
        let back = fs::read_to_string(admin.join("gitdir")).ok()?;
        if admin.parent()? != common.join("worktrees") || real_path(admin) != admin
            || Path::new(back.trim_end()) != root.join(".git") { return None; }
    }
    git_stdout(root, &["diff", "--cached", "--quiet", "--no-ext-diff", "HEAD", "--"])?;
    Some((common.to_owned(), tree.to_string()))
}

pub(super) struct Session {
    pub jobs: HashSet<String>,
    /// The committed files. A merge that only makes a new commit of them keeps every result.
    pub tree: String,
    common: PathBuf,
    path: PathBuf,
    lock: fs::File,
}

impl Drop for Session {
    fn drop(&mut self) {
        let _ = self.lock.unlock();
    }
}

impl Session {
    pub fn open(root: &Path, wf: &Workflow, waves: &[Vec<String>]) -> Option<Self> {
        if wf.allow_soft_fail { return None; }
        let mut jobs = HashSet::new();
        for id in waves.iter().flatten() {
            let job = &wf.jobs[id];
            if portable(job) && job.needs.iter().all(|dep| jobs.contains(dep)) {
                jobs.insert(id.clone());
            }
        }
        if jobs.is_empty() { return None; }
        let (common, tree) = repository(root)?;
        let dir = build_pool::directory(&common, "dmb-test-cache-v1").ok()?;
        let path = dir.join(format!("{tree}.kv"));
        let lock_path = path.with_extension("lock");
        if fs::symlink_metadata(&lock_path).is_ok_and(|m| !m.is_file()) { return None; }
        let lock = fs::OpenOptions::new().read(true).write(true).create(true).truncate(false)
            .open(lock_path).ok()?;
        // Wait for the producing process, then snapshot again under the lock.
        // Bound the wait so recursively launched CI cannot deadlock.
        let start = Instant::now();
        loop {
            match lock.try_lock() {
                Ok(()) => break,
                Err(fs::TryLockError::WouldBlock) if start.elapsed() < Duration::from_secs(60) =>
                    thread::sleep(Duration::from_millis(100)),
                Err(_) => return None,
            }
        }
        let session = Self { jobs, tree, common, path, lock };
        session.current(root).then_some(session)
    }

    fn current(&self, root: &Path) -> bool {
        repository(root).is_some_and(|(common, tree)| common == self.common && tree == self.tree)
    }

    pub fn load(&self, cache: &mut BTreeMap<String, String>) {
        cache.retain(|key, _| !self.jobs.contains(key));
        if fs::symlink_metadata(&self.path).is_ok_and(|m| m.is_file()) {
            cache.extend(load_cache(&self.path).into_iter().filter(|(key, _)| self.jobs.contains(key)));
        }
    }

    pub fn finish(self, root: &Path, cache: &BTreeMap<String, String>) {
        if !self.current(root) || fs::symlink_metadata(&self.path).is_ok_and(|m| !m.is_file()) { return; }
        let mut records = load_cache(&self.path);
        for id in &self.jobs {
            records.remove(id);
            if let Some(hash) = cache.get(id) { records.insert(id.clone(), hash.clone()); }
        }
        let data = records.iter().map(|(k,v)| format!("{k}={v}\n")).collect::<String>();
        let _ = atomic_write_text(&self.path, &data);
    }
}
