use std::fs;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::thread;

pub const SKIP_DIRS: &[&str] = &[
    ".git",
    ".worktrees",
    ".scratch",
    "node_modules",
    "target",
    "dist",
    "build",
    "__pycache__",
    ".venv",
    "venv",
    ".pytest_cache",
    ".next",
    ".lake",
    ".playwright-mcp",
    ".turbo",
    "coverage",
    ".cache",
    "out",
    ".nuxt",
    ".svelte-kit",
];

pub fn worker_count(items: usize) -> usize {
    if items <= 1 {
        return 1;
    }
    let cpus = thread::available_parallelism().map(|n| n.get()).unwrap_or(4);
    cpus.min(items).max(1)
}

pub fn parallel_map<T, R, F>(items: &[T], f: F) -> Vec<R>
where
    T: Sync,
    R: Send,
    F: Fn(&T) -> R + Sync,
{
    if items.is_empty() {
        return Vec::new();
    }
    let n_threads = worker_count(items.len());
    if n_threads == 1 {
        return items.iter().map(f).collect();
    }
    let next = AtomicUsize::new(0);
    let mut slots: Vec<Option<R>> = (0..items.len()).map(|_| None).collect();
    let f_ref = &f;
    let next_ref = &next;
    let buckets: Vec<Vec<(usize, R)>> = thread::scope(|s| {
        let mut handles = Vec::with_capacity(n_threads);
        for _ in 0..n_threads {
            handles.push(s.spawn(move || {
                let mut local = Vec::new();
                loop {
                    let idx = next_ref.fetch_add(1, Ordering::Relaxed);
                    if idx >= items.len() {
                        break;
                    }
                    local.push((idx, f_ref(&items[idx])));
                }
                local
            }));
        }
        handles
            .into_iter()
            .map(|h| h.join().unwrap_or_default())
            .collect()
    });
    for chunk in buckets {
        for (idx, val) in chunk {
            slots[idx] = Some(val);
        }
    }
    slots.into_iter().flatten().collect()
}

pub fn walk_files(root: &Path, exts: Option<&[&str]>, skip_dirs: &[&str]) -> Vec<PathBuf> {
    let mut out = Vec::new();
    let mut stack = vec![root.to_path_buf()];
    while let Some(dir) = stack.pop() {
        let Ok(entries) = fs::read_dir(&dir) else {
            continue;
        };
        for entry in entries.flatten() {
            let path = entry.path();
            let Ok(ft) = entry.file_type() else {
                continue;
            };
            if ft.is_symlink() {
                continue;
            }
            let name = entry.file_name();
            let name_s = name.to_string_lossy();
            if ft.is_dir() {
                if !skip_dirs.iter().any(|s| *s == name_s.as_ref()) {
                    stack.push(path);
                }
                continue;
            }
            if !ft.is_file() {
                continue;
            }
            if let Some(allowed) = exts {
                let ext = path
                    .extension()
                    .and_then(|e| e.to_str())
                    .map(|s| s.to_ascii_lowercase())
                    .unwrap_or_default();
                if !allowed.iter().any(|a| *a == ext.as_str()) {
                    continue;
                }
            }
            out.push(path);
        }
    }
    out.sort();
    out
}

pub fn glob_match(pattern: &str, text: &str) -> bool {
    let p: Vec<char> = pattern.replace('\\', "/").chars().collect();
    let t: Vec<char> = text.replace('\\', "/").chars().collect();
    let (mut pi, mut ti) = (0usize, 0usize);
    let mut star_pi: Option<usize> = None;
    let mut star_ti = 0usize;
    while ti < t.len() {
        if pi < p.len() && (p[pi] == '?' || p[pi] == t[ti]) {
            pi += 1;
            ti += 1;
        } else if pi < p.len() && p[pi] == '*' {
            while pi < p.len() && p[pi] == '*' {
                pi += 1;
            }
            star_pi = Some(pi);
            star_ti = ti;
        } else if let Some(sp) = star_pi {
            star_ti += 1;
            ti = star_ti;
            pi = sp;
        } else {
            return false;
        }
    }
    while pi < p.len() && p[pi] == '*' {
        pi += 1;
    }
    pi == p.len()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn glob_match_linear_without_exponential_backtracking() {
        assert!(glob_match("src/**/*.rs", "src/a/b/main.rs"));
        assert!(glob_match("*.rs", "foo.rs"));
        assert!(glob_match("a?c", "abc"));
        assert!(!glob_match("a?c", "ac"));
        // Exponential ReDoS pattern for naive recursion: completes instantly in O(M*N)
        assert!(!glob_match(
            "*a*a*a*a*a*a*a*a*a*a*a*a*b",
            &"a".repeat(60)
        ));
    }
}
