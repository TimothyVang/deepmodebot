use std::fs;
use std::path::{Path, PathBuf};

use dmb_core::crypto::random_hex;
use dmb_core::git::git;
use dmb_state::board::plan::Job;

pub struct Repo(pub PathBuf);

impl Repo {
    pub fn new(name: &str) -> Self {
        let root = std::env::temp_dir().join(format!("dmb-board-{name}-{}", random_hex(6)));
        fs::create_dir_all(&root).unwrap();
        let repo = Self(root);
        assert_eq!(git(&repo.0, &["init", "-q", "-b", "main"]).code, 0);
        fs::write(repo.0.join("seed.txt"), "seed").unwrap();
        fs::write(repo.0.join(".gitignore"), ".scratch/\n.worktrees/\n").unwrap();
        repo.commit(&repo.0);
        repo
    }

    pub fn commit(&self, checkout: &Path) {
        assert_eq!(git(checkout, &["add", "-A"]).code, 0);
        let result = git(checkout, &["-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "change"]);
        assert_eq!(result.code, 0, "{}", result.stderr);
    }
}

impl Drop for Repo {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.0);
    }
}

pub fn job(id: &str, files: &[&str]) -> Job {
    Job { id: id.into(), title: id.into(), minutes: 10, files: files.iter().map(|f| f.to_string()).collect(), ..Job::default() }
}
