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
    parallel_map_limited(items, usize::MAX, f)
}

/// [`parallel_map`] on at most `max_threads` threads, for work that holds a child process each.
pub fn parallel_map_limited<T, R, F>(items: &[T], max_threads: usize, f: F) -> Vec<R>
where
    T: Sync,
    R: Send,
    F: Fn(&T) -> R + Sync,
{
    if items.is_empty() {
        return Vec::new();
    }
    let n_threads = worker_count(items.len()).min(max_threads);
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
                if !allowed.contains(&ext.as_str()) {
                    continue;
                }
            }
            out.push(path);
        }
    }
    out.sort();
    out
}

fn match_char_class(p: &[char], start: usize, ch: char) -> Option<(usize, bool)> {
    let mut i = start + 1;
    let mut negated = false;
    if i < p.len() && matches!(p[i], '!' | '^') {
        negated = true;
        i += 1;
    }
    let content_start = i;
    let mut matched = false;
    while i < p.len() {
        if i > content_start && p[i] == ']' {
            return Some((i + 1, if negated { !matched } else { matched }));
        }
        if i + 2 < p.len() && p[i + 1] == '-' && p[i + 2] != ']' {
            if p[i] <= ch && ch <= p[i + 2] {
                matched = true;
            }
            i += 3;
        } else {
            if p[i] == ch {
                matched = true;
            }
            i += 1;
        }
    }
    None
}

fn step_single_token(p: &[char], pi: usize, ch: char) -> Option<usize> {
    if pi >= p.len() {
        return None;
    }
    if p[pi] == '[' {
        return match match_char_class(p, pi, ch) {
            Some((next_pi, true)) => Some(next_pi),
            Some((_, false)) => None,
            None => (ch == '[').then_some(pi + 1),
        };
    }
    (p[pi] == '?' || p[pi] == ch).then_some(pi + 1)
}

pub fn glob_match(pattern: &str, text: &str) -> bool {
    let p: Vec<char> = pattern.replace('\\', "/").chars().collect();
    let t: Vec<char> = text.replace('\\', "/").chars().collect();
    let (mut pi, mut ti) = (0usize, 0usize);
    let mut star_pi: Option<usize> = None;
    let mut star_ti = 0usize;
    while ti < t.len() {
        if let Some(next_pi) = step_single_token(&p, pi, t[ti]) {
            pi = next_pi;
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

    #[test]
    fn glob_match_supports_posix_char_classes_and_malformed_brackets() {
        assert!(glob_match("[A]GENTS.md", "AGENTS.md"));
        assert!(!glob_match("[A]GENTS.md", "BGENTS.md"));
        assert!(glob_match("[abc]at", "bat"));
        assert!(!glob_match("[abc]at", "dat"));
        assert!(glob_match("[a-z][0-9].rs", "k7.rs"));
        assert!(!glob_match("[a-z][0-9].rs", "K7.rs"));
        assert!(glob_match("[!0-9]*.txt", "a1.txt"));
        assert!(!glob_match("[!0-9]*.txt", "5a.txt"));
        assert!(glob_match("[^a-z]*.md", "AGENTS.md"));
        assert!(!glob_match("[^a-z]*.md", "agents.md"));
        assert!(glob_match("*[a-z].rs", "foo12z.rs"));
        assert!(glob_match("[]a]", "]"));
        // Malformed unclosed '[' falls back to literal '['
        assert!(glob_match("[abc", "[abc"));
        assert!(!glob_match("[abc", "a"));
        assert!(glob_match("file[1.txt", "file[1.txt"));
        assert!(glob_match("[!", "[!"));
    }
}
