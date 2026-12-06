use std::collections::{BTreeMap, BTreeSet};
use std::fs::{self, File};
use std::io::Read;
use std::path::{Path, PathBuf};

const NEVER_PRUNE_DIRS: &[&str] = &["node_modules"];
const IGNORED: &[&str] = &["__pycache__", ".pytest_cache", "node_modules", "bun.lock"];
const CHUNK_BYTES: usize = 64 * 1024;

fn is_ignored_file(name: &str) -> bool {
    IGNORED.contains(&name)
        || name.ends_with(".pyc")
        || name.contains(".bak")
        || (name.ends_with(".py") && (name.starts_with("test_") || name.ends_with("_test.py")))
}

fn list_files(root: &Path, include_ignored: bool) -> BTreeMap<String, PathBuf> {
    let mut out = BTreeMap::new();
    if !root.exists() {
        return out;
    }
    let mut stack = vec![root.to_path_buf()];
    while let Some(dir) = stack.pop() {
        let Ok(entries) = fs::read_dir(&dir) else {
            continue;
        };
        for entry in entries.flatten() {
            let name = entry.file_name();
            let name_s = name.to_string_lossy();
            if NEVER_PRUNE_DIRS.contains(&name_s.as_ref()) {
                continue;
            }
            if !include_ignored && is_ignored_file(&name_s) {
                continue;
            }
            let p = entry.path();
            let Ok(meta) = fs::symlink_metadata(&p) else {
                continue;
            };
            if meta.file_type().is_symlink() {
                continue;
            }
            if meta.is_dir() {
                stack.push(p);
            } else if meta.is_file() {
                if let Ok(rel) = p.strip_prefix(root) {
                    let key = rel.to_string_lossy().replace('\\', "/");
                    out.insert(key, p);
                }
            }
        }
    }
    out
}

fn files_equal(pa: &Path, pb: &Path, size: u64) -> bool {
    if size == 0 {
        return true;
    }
    let (Ok(mut fa), Ok(mut fb)) = (File::open(pa), File::open(pb)) else {
        return false;
    };
    let cap = (size as usize).min(CHUNK_BYTES);
    let mut ba = vec![0u8; cap];
    let mut bb = vec![0u8; cap];
    loop {
        let na = fa.read(&mut ba).unwrap_or(0);
        let nb = fb.read(&mut bb).unwrap_or(0);
        if na != nb || ba[..na] != bb[..nb] {
            return false;
        }
        if na == 0 {
            return true;
        }
    }
}

fn prune_empty_dirs(dir: &Path, root: &Path) {
    if !dir.exists() {
        return;
    }
    let Ok(entries) = fs::read_dir(dir) else {
        return;
    };
    for entry in entries.flatten() {
        let p = entry.path();
        if let Ok(meta) = fs::symlink_metadata(&p) {
            if !meta.file_type().is_symlink() && meta.is_dir() {
                prune_empty_dirs(&p, root);
            }
        }
    }
    if dir != root {
        let is_empty = fs::read_dir(dir)
            .map(|mut it| it.next().is_none())
            .unwrap_or(false);
        if is_empty {
            let _ = fs::remove_dir_all(dir);
        }
    }
}

pub fn tree_diffs(src: &Path, dst: &Path, limit: usize) -> Vec<String> {
    if !dst.exists() {
        return vec!["<not installed>".to_string()];
    }
    let a = list_files(src, false);
    let b = list_files(dst, false);
    let mut keys = BTreeSet::new();
    keys.extend(a.keys().cloned());
    keys.extend(b.keys().cloned());
    let mut diffs = Vec::new();
    for rel in keys {
        match (a.get(&rel), b.get(&rel)) {
            (Some(pa), Some(pb)) => {
                let sa = fs::metadata(pa).map(|m| m.len()).unwrap_or(u64::MAX);
                let sb = fs::metadata(pb).map(|m| m.len()).unwrap_or(u64::MAX);
                if sa != sb || !files_equal(pa, pb, sa) {
                    diffs.push(rel);
                }
            }
            _ => diffs.push(rel),
        }
        if diffs.len() >= limit {
            break;
        }
    }
    diffs
}

pub fn mirror(src: &Path, dst: &Path) -> std::io::Result<()> {
    fs::create_dir_all(dst)?;
    let keep = list_files(src, false);
    for (rel, src_file) in &keep {
        let dst_file = dst.join(rel);
        if let Some(parent) = dst_file.parent() {
            fs::create_dir_all(parent)?;
        }
        fs::copy(src_file, &dst_file)?;
    }
    for (rel, dst_file) in list_files(dst, true) {
        if !keep.contains_key(&rel) {
            let _ = fs::remove_file(&dst_file);
        }
    }
    prune_empty_dirs(dst, dst);
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn write_tree(root: &Path, files: &[(&str, &str)]) {
        for (rel, body) in files {
            let p = root.join(rel);
            if let Some(parent) = p.parent() {
                fs::create_dir_all(parent).unwrap();
            }
            fs::write(p, body).unwrap();
        }
    }

    #[test]
    fn tree_diffs_and_mirror_handle_ignores_and_pruning() {
        let tmp = std::env::temp_dir().join(format!("dmb-cli-tree-{}", std::process::id()));
        let _ = fs::remove_dir_all(&tmp);
        let a = tmp.join("a");
        let b = tmp.join("b");
        write_tree(
            &a,
            &[("x.md", "1"), ("sub/y.md", "2"), ("__pycache__/z.pyc", "c")],
        );
        write_tree(&b, &[("x.md", "1"), ("sub/y.md", "CHANGED"), ("extra.md", "e")]);
        assert_eq!(tree_diffs(&a, &b, 5), vec!["extra.md", "sub/y.md"]);
        assert_eq!(tree_diffs(&a, &tmp.join("missing"), 5), vec!["<not installed>"]);

        let src = tmp.join("prune-src");
        let dst = tmp.join("prune-dst");
        write_tree(&src, &[("a.md", "ok"), ("test_foo.py", "skip"), ("bun.lock", "skip")]);
        write_tree(
            &dst,
            &[
                ("a.md", "old"),
                ("test_old.py", "stale"),
                ("bun.lock", "stale"),
                ("obsolete/nested/old.md", "gone"),
                ("node_modules/pkg/index.js", "keep"),
            ],
        );
        mirror(&src, &dst).unwrap();
        assert!(tree_diffs(&src, &dst, 5).is_empty());
        assert!(!dst.join("test_old.py").exists());
        assert!(!dst.join("bun.lock").exists());
        assert!(!dst.join("obsolete").exists());
        assert!(dst.join("node_modules/pkg/index.js").is_file());
        let _ = fs::remove_dir_all(&tmp);
    }
}
