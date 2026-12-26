//! Disposable directories for the tests of the gate crates.

use std::path::PathBuf;
use std::sync::atomic::{AtomicUsize, Ordering};

pub struct TestRepo(pub PathBuf);

impl TestRepo {
    pub fn new(name: &str) -> Self {
        static NEXT: AtomicUsize = AtomicUsize::new(0);
        let path = std::env::temp_dir().join(format!(
            "dmb-gate-test-{name}-{}-{}", std::process::id(), NEXT.fetch_add(1, Ordering::Relaxed)
        ));
        std::fs::create_dir(&path).expect("create disposable test directory");
        Self(path)
    }
}

impl Drop for TestRepo {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}
