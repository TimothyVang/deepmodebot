use crate::process::run_cmd;
use std::env;
use std::fs;
use std::io;
use std::path::{Component, Path, PathBuf};

pub const CASELESS: bool = cfg!(any(target_os = "windows", target_os = "macos"));

pub fn home_dir() -> PathBuf {
    for key in ["HOME", "USERPROFILE"] {
        if let Ok(v) = env::var(key) {
            if !v.trim().is_empty() {
                return PathBuf::from(v);
            }
        }
    }
    if let (Ok(drive), Ok(path)) = (env::var("HOMEDRIVE"), env::var("HOMEPATH")) {
        let joined = format!("{drive}{path}");
        if !joined.trim().is_empty() {
            return PathBuf::from(joined);
        }
    }
    PathBuf::from(".")
}

pub fn deepmodebot_home() -> PathBuf {
    if let Ok(v) = env::var("DEEPMODEBOT_HOME") {
        let t = v.trim();
        if !t.is_empty() {
            return PathBuf::from(t);
        }
    }
    home_dir().join(".deepmodebot")
}

pub fn expand_home(p: &str) -> PathBuf {
    if p == "~" {
        return home_dir();
    }
    if let Some(rest) = p.strip_prefix("~/").or_else(|| p.strip_prefix("~\\")) {
        return home_dir().join(rest);
    }
    PathBuf::from(p)
}

pub fn strip_win_namespace(p: &Path) -> PathBuf {
    if cfg!(windows) {
        let s = p.to_string_lossy();
        if let Some(stripped) = s.strip_prefix(r"\\?\UNC\") {
            return PathBuf::from(format!(r"\\{stripped}"));
        }
        if let Some(stripped) = s.strip_prefix(r"\\?\") {
            return PathBuf::from(stripped);
        }
    }
    p.to_path_buf()
}

pub fn lexically_normalize(path: &Path) -> PathBuf {
    let mut out = PathBuf::new();
    for comp in path.components() {
        match comp {
            Component::CurDir => {}
            Component::ParentDir => {
                if !out.pop() {
                    out.push(comp.as_os_str());
                }
            }
            other => out.push(other.as_os_str()),
        }
    }
    out
}

pub fn absolute(p: &str, cwd: &Path) -> PathBuf {
    let expanded = expand_home(p);
    if expanded.is_absolute() {
        lexically_normalize(&expanded)
    } else {
        lexically_normalize(&cwd.join(expanded))
    }
}

pub fn real_path(p: &Path) -> PathBuf {
    if let Ok(canon) = fs::canonicalize(p) {
        return strip_win_namespace(&canon);
    }
    let mut tail = Vec::new();
    let mut cur = p.to_path_buf();
    loop {
        if let Ok(canon) = fs::canonicalize(&cur) {
            let mut base = strip_win_namespace(&canon);
            for seg in tail.into_iter().rev() {
                base.push(seg);
            }
            return lexically_normalize(&base);
        }
        let Some(name) = cur.file_name().map(|s| s.to_os_string()) else {
            return lexically_normalize(p);
        };
        tail.push(name);
        if !cur.pop() {
            return lexically_normalize(p);
        }
    }
}

pub fn norm_compare_key(p: &Path) -> String {
    let s = strip_win_namespace(&real_path(p))
        .to_string_lossy()
        .replace('\\', "/");
    let trimmed = if s.len() > 1 {
        s.trim_end_matches('/')
    } else {
        s.as_str()
    };
    if CASELESS {
        trimmed.to_ascii_lowercase()
    } else {
        trimmed.to_string()
    }
}

pub fn inside(target: &Path, root: &Path) -> bool {
    let t = norm_compare_key(target);
    let r = norm_compare_key(root);
    if t == r {
        return true;
    }
    let prefix = if r.ends_with('/') {
        r
    } else {
        format!("{r}/")
    };
    t.starts_with(&prefix)
}

pub fn normalize_rel(root: &Path, path: &Path) -> String {
    let rel = path.strip_prefix(root).unwrap_or(path);
    rel.to_string_lossy().replace('\\', "/")
}

pub fn find_git_root(start: &Path) -> Option<PathBuf> {
    let mut cur = real_path(start);
    if cur.is_file() {
        cur.pop();
    }
    loop {
        if cur.join(".git").exists() {
            return Some(cur);
        }
        if !cur.pop() {
            return None;
        }
    }
}

pub fn git_project_roots(cwd: &Path) -> Option<Vec<PathBuf>> {
    let cwd_s = cwd.to_string_lossy().to_string();
    let res = run_cmd(
        "git",
        &[
            "-C",
            &cwd_s,
            "rev-parse",
            "--path-format=absolute",
            "--show-toplevel",
            "--git-common-dir",
        ],
    );
    if res.code != 0 {
        return None;
    }
    let lines: Vec<String> = res
        .stdout
        .lines()
        .map(|l| l.trim().trim_end_matches(&['/', '\\'][..]).to_string())
        .filter(|l| !l.is_empty())
        .collect();
    if lines.len() < 2 {
        return None;
    }
    let toplevel = PathBuf::from(&lines[0]);
    let common = PathBuf::from(&lines[1]);
    let mut roots = vec![toplevel.clone()];
    if common.file_name().and_then(|n| n.to_str()) == Some(".git") {
        if let Some(main_root) = common.parent() {
            if norm_compare_key(main_root) != norm_compare_key(&toplevel) {
                roots.push(main_root.to_path_buf());
            }
        }
    }
    Some(roots)
}

pub fn project_roots(cwd: &Path) -> Vec<PathBuf> {
    git_project_roots(cwd).unwrap_or_else(|| vec![real_path(cwd)])
}

pub fn validate_root(root: &Path) -> io::Result<PathBuf> {
    if fs::symlink_metadata(root)
        .map(|m| m.file_type().is_symlink())
        .unwrap_or(false)
    {
        return Err(io::Error::new(
            io::ErrorKind::InvalidInput,
            format!("project root cannot be a symlink: {}", root.display()),
        ));
    }
    let resolved = real_path(root);
    if !resolved.is_dir() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("project root does not exist: {}", resolved.display()),
        ));
    }
    if resolved.parent().is_none() {
        return Err(io::Error::new(
            io::ErrorKind::InvalidInput,
            format!("refusing filesystem root as project root: {}", resolved.display()),
        ));
    }
    Ok(resolved)
}

pub fn ensure_scratch_dir(root: &Path) -> io::Result<PathBuf> {
    let scratch = root.join(".scratch");
    if fs::symlink_metadata(&scratch)
        .map(|m| m.file_type().is_symlink())
        .unwrap_or(false)
    {
        return Err(io::Error::new(
            io::ErrorKind::InvalidInput,
            format!("refusing symlinked .scratch dir: {}", scratch.display()),
        ));
    }
    fs::create_dir_all(&scratch)?;
    let gi = scratch.join(".gitignore");
    if !gi.exists() {
        let _ = fs::write(&gi, "*\n");
    }
    Ok(scratch)
}

pub fn atomic_write_bytes(path: &Path, data: &[u8]) -> io::Result<()> {
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent)?;
    }
    let name = path
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or("tmp");
    let suffix = crate::crypto::random_hex(6);
    let tmp = path.with_file_name(format!(".{name}.{suffix}.tmp"));
    fs::write(&tmp, data)?;
    if let Err(e) = fs::rename(&tmp, path) {
        if cfg!(windows) {
            let _ = fs::remove_file(path);
            if fs::rename(&tmp, path).is_ok() {
                return Ok(());
            }
        }
        let _ = fs::remove_file(&tmp);
        return Err(e);
    }
    Ok(())
}

pub fn atomic_write_text(path: &Path, text: &str) -> io::Result<()> {
    atomic_write_bytes(path, text.as_bytes())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn inside_handles_boundaries_and_parent_traversal() {
        let tmp = env::temp_dir().join(format!("dmb-core-paths-{}", std::process::id()));
        let _ = fs::remove_dir_all(&tmp);
        fs::create_dir_all(tmp.join("sub")).unwrap();
        assert!(inside(&tmp.join("sub").join("a.rs"), &tmp));
        assert!(inside(&tmp, &tmp));
        assert!(!inside(&tmp.join("..").join("other.rs"), &tmp));
        assert!(!inside(&PathBuf::from(format!("{}-sibling/a.rs", tmp.display())), &tmp));
        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn atomic_write_replaces_existing_file() {
        let tmp = env::temp_dir().join(format!("dmb-core-atomic-{}.txt", std::process::id()));
        atomic_write_text(&tmp, "first").unwrap();
        assert_eq!(fs::read_to_string(&tmp).unwrap(), "first");
        atomic_write_text(&tmp, "second").unwrap();
        assert_eq!(fs::read_to_string(&tmp).unwrap(), "second");
        let _ = fs::remove_file(&tmp);
    }
}
