use dmb_core::git::{git, git_stdout};
use std::collections::{HashMap, HashSet};
use std::ops::Range;
use std::path::Path;
use std::sync::OnceLock;

/// The diffs of all changed files, kept as the one text git printed.
struct FileDiffs {
    text: String,
    by_path: HashMap<String, Range<usize>>,
}

impl FileDiffs {
    fn read(root: &Path, against: &str) -> Option<Self> {
        // Without --no-renames a moved file would show only its edits; diffed alone it shows whole.
        let names = git_stdout(root, &["diff", against, "--no-renames", "--name-only", "-z"])?;
        let names: Vec<&str> = names.split_terminator('\0').collect();
        let text = git_stdout(root, &["diff", against, "--no-renames", "-U0"])?;
        Self::split(text, &names).or_else(|| Self::one_by_one(root, against, &names))
    }

    /// `None` unless the text holds exactly one section per name, in order. Type changes print two,
    /// and submodules, external diff tools and quoted names print something else.
    fn split(text: String, names: &[&str]) -> Option<Self> {
        const HEADER: &str = "diff --git ";
        let mut starts = Vec::with_capacity(names.len() + 1);
        let mut offset = 0;
        for line in text.split_inclusive('\n') {
            if line.starts_with(HEADER) {
                let name = names.get(starts.len())?;
                if !line.trim_end_matches(['\r', '\n']).ends_with(&format!("/{name}")) {
                    return None;
                }
                starts.push(offset);
            }
            offset += line.len();
        }
        if starts.len() != names.len() || starts.first().is_some_and(|&first| first != 0) {
            return None;
        }
        starts.push(text.len());
        let by_path = names.iter().zip(starts.windows(2)).map(|(name, w)| (name.to_string(), w[0]..w[1])).collect();
        Some(Self { text, by_path })
    }

    fn one_by_one(root: &Path, against: &str, names: &[&str]) -> Option<Self> {
        let mut all = Self { text: String::new(), by_path: HashMap::with_capacity(names.len()) };
        for name in names {
            let start = all.text.len();
            all.text.push_str(&git_stdout(root, &["--literal-pathspecs", "diff", against, "-U0", "--", name])?);
            all.by_path.insert(name.to_string(), start..all.text.len());
        }
        Some(all)
    }
}

/// One scan's view of what changed. Every gate that scans the same files shares it, so git is asked
/// once per scan instead of once per file and question.
pub struct Changes<'a> {
    pub root: &'a Path,
    pub staged: bool,
    base: Option<&'a str>,
    has_head: OnceLock<bool>,
    tracked: OnceLock<HashSet<String>>,
    in_base: OnceLock<HashSet<String>>,
    diffs: OnceLock<Option<FileDiffs>>,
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
            diffs: OnceLock::new(),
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
    pub fn diff(&self, rel: &str) -> Option<&str> {
        let against = if self.staged { "--cached" } else { self.base.unwrap_or("HEAD") };
        let diffs = self.diffs.get_or_init(|| FileDiffs::read(self.root, against)).as_ref()?;
        Some(diffs.by_path.get(rel).map_or("", |range| &diffs.text[range.clone()]))
    }

    /// The text of a file before the change.
    pub fn before(&self, rel: &str) -> Option<String> {
        let base = self.base.filter(|_| !self.staged).unwrap_or("HEAD");
        git_stdout(self.root, &["show", &format!("{base}:{rel}")])
    }

    /// The changed files with what the change did to their lines.
    pub fn edits(&self) -> Vec<(&str, Vec<Edit<'_>>)> {
        if self.diff("").is_none() {
            return Vec::new();
        }
        let Some(diffs) = self.diffs.get().and_then(Option::as_ref) else { return Vec::new() };
        diffs.by_path.iter().map(|(rel, range)| (rel.as_str(), edits_of(&diffs.text[range.clone()]))).collect()
    }
}

/// One changed line, trimmed.
pub enum Edit<'a> {
    /// With its line number before the change.
    Removed(usize, &'a str),
    Added(&'a str),
}

fn edits_of(section: &str) -> Vec<Edit<'_>> {
    let mut old_line = None;
    section.lines().filter_map(|line| {
        match (line.as_bytes().first()?, old_line) {
            (b'@', _) => old_line = line.strip_prefix("@@ -").and_then(|rest| rest.split([',', ' ']).next()?.parse::<usize>().ok()),
            (b'd', _) => old_line = None,
            (b'-', Some(number)) => {
                old_line = Some(number + 1);
                return Some(Edit::Removed(number, line[1..].trim()));
            }
            (b'+', Some(_)) => return Some(Edit::Added(line[1..].trim())),
            _ => {}
        }
        None
    }).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn whole_diff_matches_per_file_diffs_for_moves_brackets_binaries_and_type_changes() {
        let root = std::env::temp_dir().join(format!("dmb-gate-changes-{}", dmb_core::crypto::random_hex(6)));
        std::fs::create_dir_all(root.join("app")).unwrap();
        let run = |args: &[&str]| assert_eq!(git(&root, args).code, 0, "{args:?}");
        run(&["init", "-q", "-b", "main"]);
        run(&["config", "user.email", "t@example.com"]);
        run(&["config", "user.name", "T"]);
        run(&["config", "core.autocrlf", "false"]);
        for (name, body) in [
            ("app/[slug].ts", "one\ntwo\n"), ("app/s.ts", "s\n"), ("moved.txt", "same\nbody\nhere\n"),
            ("gone.txt", "bye\n"), ("with space.txt", "a\n"), ("kind", "target\n"), ("same.txt", "same\n"),
        ] {
            std::fs::write(root.join(name), body).unwrap();
        }
        std::fs::write(root.join("bin"), [0u8, 1, 2]).unwrap();
        run(&["add", "-A"]);
        run(&["commit", "-q", "-m", "base"]);

        std::fs::write(root.join("app/[slug].ts"), "one\ndiff --git a/x b/x\n").unwrap();
        std::fs::write(root.join("app/s.ts"), "changed\n").unwrap();
        run(&["mv", "moved.txt", "renamed.txt"]);
        std::fs::remove_file(root.join("gone.txt")).unwrap();
        std::fs::write(root.join("with space.txt"), "b").unwrap();
        std::fs::write(root.join("bin"), [0u8, 9]).unwrap();
        run(&["add", "-A"]);

        let expected = |rel: &str| git_stdout(&root, &["--literal-pathspecs", "diff", "--cached", "-U0", "--", rel]);
        let paths = ["app/[slug].ts", "app/s.ts", "moved.txt", "renamed.txt", "gone.txt", "with space.txt", "bin", "same.txt", "never-existed"];
        let changes = Changes::new(&root, true, None);
        for rel in paths {
            assert_eq!(changes.diff(rel).map(str::to_owned), expected(rel), "{rel}");
        }
        assert!(changes.diff("app/[slug].ts").unwrap().contains("+diff --git a/x b/x"));

        // A file that becomes a symlink prints two sections, which forces the per-file path.
        run(&["update-index", "--cacheinfo", &format!("120000,{},kind", git_stdout(&root, &["rev-parse", "HEAD:kind"]).unwrap().trim())]);
        let changes = Changes::new(&root, true, None);
        assert_eq!(changes.diff("kind").unwrap().matches("diff --git ").count(), 2);
        for rel in paths {
            assert_eq!(changes.diff(rel).map(str::to_owned), expected(rel), "{rel}");
        }
        let _ = std::fs::remove_dir_all(&root);
    }

    #[test]
    fn diff_is_unavailable_when_the_base_does_not_exist() {
        let root = std::env::temp_dir().join(format!("dmb-gate-nobase-{}", dmb_core::crypto::random_hex(6)));
        std::fs::create_dir_all(&root).unwrap();
        assert_eq!(git(&root, &["init", "-q"]).code, 0);
        assert_eq!(Changes::new(&root, false, None).diff("a.txt"), None);
        let _ = std::fs::remove_dir_all(&root);
    }
}
