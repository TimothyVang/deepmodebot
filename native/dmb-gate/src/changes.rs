use dmb_core::git::{git, git_stdout};
use std::collections::{HashMap, HashSet};
use std::path::Path;
use std::sync::{Arc, Mutex, OnceLock};

/// One scan's view of what changed. Every gate that scans the same files shares it, so git is asked
/// once per file instead of once per question.
pub struct Changes<'a> {
    pub root: &'a Path,
    pub staged: bool,
    base: Option<&'a str>,
    has_head: OnceLock<bool>,
    tracked: OnceLock<HashSet<String>>,
    in_base: OnceLock<HashSet<String>>,
    diffs: Mutex<HashMap<String, Option<Arc<str>>>>,
}

fn path_set(root: &Path, args: &[&str]) -> HashSet<String> {
    git_stdout(root, args)
        .map(|out| out.split_terminator('\0').map(str::to_owned).collect())
        .unwrap_or_default()
}

impl<'a> Changes<'a> {
    pub fn new(root: &'a Path, staged: bool, base: Option<&'a str>) -> Self {
        Self {
            root,
            staged,
            base,
            has_head: OnceLock::new(),
            tracked: OnceLock::new(),
            in_base: OnceLock::new(),
            diffs: Mutex::default(),
        }
    }

    pub fn has_head(&self) -> bool {
        *self.has_head.get_or_init(|| git(self.root, &["rev-parse", "--verify", "HEAD"]).code == 0)
    }

    pub fn is_tracked(&self, rel: &str) -> bool {
        self.tracked.get_or_init(|| path_set(self.root, &["ls-files", "-z"])).contains(rel)
    }

    /// Whether the base commit already had `rel`; `false` when the scan has no base.
    pub fn in_base(&self, rel: &str) -> bool {
        let Some(base) = self.base else { return false };
        self.in_base
            .get_or_init(|| path_set(self.root, &["ls-tree", "-r", "-z", "--name-only", "--full-tree", base]))
            .contains(rel)
    }

    /// Zero-context diff of one file against the index, the base, or HEAD; `None` when git fails.
    pub fn diff(&self, rel: &str) -> Option<Arc<str>> {
        if let Some(known) = self.diffs.lock().expect("no panic while held").get(rel) {
            return known.clone();
        }
        let against = if self.staged { "--cached" } else { self.base.unwrap_or("HEAD") };
        let diff = git_stdout(self.root, &["diff", against, "-U0", "--", rel]).map(Arc::from);
        self.diffs.lock().expect("no panic while held").insert(rel.to_owned(), diff.clone());
        diff
    }
}
