use std::collections::VecDeque;
use std::env;
use std::ffi::OsString;
use std::fs::{self, OpenOptions};
use std::io::{self, Write};
use std::path::{Component, Path, PathBuf};
use std::thread;
use std::time::Duration;

pub const CASELESS: bool = cfg!(any(target_os = "windows", target_os = "macos"));
const MAX_SYMLINK_HOPS: usize = 40;

#[cfg(windows)]
pub fn app_execution_alias(path: &Path) -> Option<(PathBuf, String)> {
    use std::os::windows::{ffi::OsStringExt, fs::OpenOptionsExt, io::AsRawHandle};
    use windows_sys::Win32::System::IO::DeviceIoControl;
    const OPEN_REPARSE_POINT: u32 = 0x0020_0000;
    const GET_REPARSE_POINT: u32 = 0x0009_00a8;
    const APP_EXEC_LINK: u32 = 0x8000_001b;

    let file = OpenOptions::new().access_mode(0).custom_flags(OPEN_REPARSE_POINT).open(path).ok()?;
    let mut data = [0u8; 16 * 1024];
    let mut returned = 0;
    // The synchronous call borrows the open file and writes at most data.len() bytes.
    let ok = unsafe {
        DeviceIoControl(file.as_raw_handle(), GET_REPARSE_POINT, std::ptr::null(), 0,
            data.as_mut_ptr().cast(), data.len() as u32, &mut returned, std::ptr::null_mut())
    };
    let bytes = data.get(..returned as usize)?;
    if ok == 0 || bytes.get(..4)? != APP_EXEC_LINK.to_le_bytes() {
        return None;
    }
    let len = u16::from_le_bytes(bytes.get(4..6)?.try_into().ok()?) as usize;
    let fields = bytes.get(12..8 + len)?;
    if fields.len() % 2 != 0 {
        return None;
    }
    let units = fields.chunks_exact(2).map(|u| u16::from_le_bytes([u[0], u[1]])).collect::<Vec<_>>();
    let target = PathBuf::from(OsString::from_wide(units.split(|u| *u == 0).nth(2)?));
    if !target.is_absolute() || !target.is_file() {
        return None;
    }
    Some((target, crate::crypto::sha256_hex(bytes)))
}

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
    let mut stack: Vec<Component<'_>> = Vec::new();
    for comp in path.components() {
        match comp {
            Component::CurDir => {}
            Component::Prefix(_) => {
                stack.clear();
                stack.push(comp);
            }
            Component::RootDir => {
                if !matches!(stack.last(), Some(Component::Prefix(_))) {
                    stack.clear();
                }
                stack.push(comp);
            }
            Component::Normal(_) => {
                stack.push(comp);
            }
            Component::ParentDir => match stack.last() {
                Some(Component::Normal(_)) => {
                    stack.pop();
                }
                Some(Component::RootDir | Component::Prefix(_)) => {
                    // Clamp traversal at root/prefix boundary.
                }
                Some(Component::ParentDir) | None => {
                    stack.push(Component::ParentDir);
                }
                Some(Component::CurDir) => {
                    stack.pop();
                    stack.push(Component::ParentDir);
                }
            },
        }
    }
    let mut out = PathBuf::new();
    for c in stack {
        out.push(c.as_os_str());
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

#[derive(Clone, Debug)]
enum OwnedComp {
    Prefix(OsString),
    RootDir,
    CurDir,
    ParentDir,
    Normal(OsString),
}

fn owned_components(path: &Path) -> Vec<OwnedComp> {
    path.components()
        .map(|c| match c {
            Component::Prefix(p) => OwnedComp::Prefix(p.as_os_str().to_os_string()),
            Component::RootDir => OwnedComp::RootDir,
            Component::CurDir => OwnedComp::CurDir,
            Component::ParentDir => OwnedComp::ParentDir,
            Component::Normal(s) => OwnedComp::Normal(s.to_os_string()),
        })
        .collect()
}

fn stack_to_path(stack: &[OwnedComp]) -> PathBuf {
    let mut out = PathBuf::new();
    for c in stack {
        match c {
            OwnedComp::Prefix(s) | OwnedComp::Normal(s) => out.push(s),
            OwnedComp::RootDir => out.push(std::path::MAIN_SEPARATOR_STR),
            OwnedComp::CurDir => out.push("."),
            OwnedComp::ParentDir => out.push(".."),
        }
    }
    out
}

/// Resolve symlinks component-by-component (including dangling symlinks, up to 40 hops)
/// before applying subsequent `..` components, then canonicalize the longest existing prefix.
pub fn real_path(p: &Path) -> PathBuf {
    if p.as_os_str().is_empty() {
        return PathBuf::new();
    }
    let stripped = strip_win_namespace(p);
    let initial = if !stripped.is_absolute() && !stripped.has_root() {
        env::current_dir()
            .map(|cwd| strip_win_namespace(&cwd).join(&stripped))
            .unwrap_or(stripped)
    } else {
        stripped
    };

    let mut queue: VecDeque<OwnedComp> = owned_components(&initial).into();
    let mut stack: Vec<OwnedComp> = Vec::new();
    let mut hops: usize = 0;

    while let Some(comp) = queue.pop_front() {
        match comp {
            OwnedComp::CurDir => {}
            OwnedComp::Prefix(pre) => {
                stack.clear();
                stack.push(OwnedComp::Prefix(pre));
            }
            OwnedComp::RootDir => {
                if !matches!(stack.last(), Some(OwnedComp::Prefix(_))) {
                    stack.clear();
                }
                stack.push(OwnedComp::RootDir);
            }
            OwnedComp::ParentDir => match stack.last() {
                Some(OwnedComp::Normal(_)) => {
                    stack.pop();
                }
                Some(OwnedComp::RootDir | OwnedComp::Prefix(_)) => {}
                Some(OwnedComp::ParentDir) | None => {
                    stack.push(OwnedComp::ParentDir);
                }
                Some(OwnedComp::CurDir) => {
                    stack.pop();
                    stack.push(OwnedComp::ParentDir);
                }
            },
            OwnedComp::Normal(seg) => {
                let mut cand = stack_to_path(&stack);
                cand.push(&seg);
                let is_link = fs::symlink_metadata(&cand)
                    .map(|m| m.file_type().is_symlink())
                    .unwrap_or(false);
                if is_link && hops < MAX_SYMLINK_HOPS {
                    if let Ok(raw_target) = fs::read_link(&cand) {
                        hops += 1;
                        let target = strip_win_namespace(&raw_target);
                        let target_comps = owned_components(&target);
                        if matches!(target_comps.first(), Some(OwnedComp::Prefix(_))) {
                            stack.clear();
                        } else if matches!(target_comps.first(), Some(OwnedComp::RootDir)) {
                            if let Some(OwnedComp::Prefix(pre)) = stack.first().cloned() {
                                stack.clear();
                                stack.push(OwnedComp::Prefix(pre));
                            } else {
                                stack.clear();
                            }
                        }
                        for tc in target_comps.into_iter().rev() {
                            queue.push_front(tc);
                        }
                        continue;
                    }
                }
                stack.push(OwnedComp::Normal(seg));
            }
        }
    }

    let resolved = stack_to_path(&stack);
    if hops < MAX_SYMLINK_HOPS {
        if let Ok(canon) = fs::canonicalize(&resolved) {
            return strip_win_namespace(&canon);
        }
        for k in (1..stack.len()).rev() {
            let prefix = stack_to_path(&stack[..k]);
            if let Ok(canon) = fs::canonicalize(&prefix) {
                let mut base = strip_win_namespace(&canon);
                for tail_comp in &stack[k..] {
                    match tail_comp {
                        OwnedComp::Normal(s) => base.push(s),
                        OwnedComp::ParentDir => base.push(".."),
                        _ => {}
                    }
                }
                return lexically_normalize(&base);
            }
        }
    }
    resolved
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

/// Pure-filesystem git root & worktree common-root discovery (zero subprocess spawns).
pub fn git_project_roots(cwd: &Path) -> Option<Vec<PathBuf>> {
    let mut cur = real_path(cwd);
    if cur.is_file() {
        cur.pop();
    }
    loop {
        let dot_git = cur.join(".git");
        if let Ok(meta) = fs::metadata(&dot_git) {
            if meta.is_dir() {
                return Some(vec![cur]);
            }
            if meta.is_file() {
                let mut roots = vec![cur.clone()];
                if let Ok(txt) = fs::read_to_string(&dot_git) {
                    for line in txt.lines() {
                        let trimmed = line.trim();
                        if let Some(rest) = trimmed
                            .strip_prefix("gitdir:")
                            .or_else(|| trimmed.strip_prefix("GITDIR:"))
                        {
                            let gd_raw = Path::new(rest.trim());
                            let gitdir = if gd_raw.is_absolute() {
                                real_path(gd_raw)
                            } else {
                                real_path(&cur.join(gd_raw))
                            };
                            let common_dir = if let Ok(ct) =
                                fs::read_to_string(gitdir.join("commondir"))
                            {
                                let c_trim = ct.trim();
                                if !c_trim.is_empty() {
                                    let cp = Path::new(c_trim);
                                    if cp.is_absolute() {
                                        real_path(cp)
                                    } else {
                                        real_path(&gitdir.join(cp))
                                    }
                                } else {
                                    gitdir.clone()
                                }
                            } else {
                                gitdir.clone()
                            };
                            if common_dir
                                .file_name()
                                .and_then(|n| n.to_str())
                                .is_some_and(|n| n.eq_ignore_ascii_case(".git"))
                            {
                                if let Some(main_root) = common_dir.parent() {
                                    let main_real = real_path(main_root);
                                    if norm_compare_key(&main_real) != norm_compare_key(&cur) {
                                        roots.push(main_real);
                                    }
                                }
                            }
                            break;
                        }
                    }
                }
                return Some(roots);
            }
        }
        if !cur.pop() {
            return None;
        }
    }
}

pub fn project_roots(cwd: &Path) -> Vec<PathBuf> {
    git_project_roots(cwd).unwrap_or_else(|| vec![real_path(cwd)])
}

fn strip_trailing_separators(p: &Path) -> PathBuf {
    let s = p.to_string_lossy();
    let trimmed = s.trim_end_matches(['/', '\\']);
    if trimmed.is_empty() || (cfg!(windows) && trimmed.len() == 2 && trimmed.ends_with(':')) {
        p.to_path_buf()
    } else {
        PathBuf::from(trimmed)
    }
}

pub fn validate_root(root: &Path) -> io::Result<PathBuf> {
    let probe = strip_trailing_separators(root);
    if fs::symlink_metadata(&probe)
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
            format!(
                "refusing filesystem root as project root: {}",
                resolved.display()
            ),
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
    if fs::symlink_metadata(&gi).is_err() {
        if let Ok(mut f) = OpenOptions::new().write(true).create_new(true).open(&gi) {
            let _ = f.write_all(b"*\n");
        }
    }
    Ok(scratch)
}

/// Another process, such as a virus scanner, holds the file for a moment.
pub fn is_transient_file_lock(error: &io::Error) -> bool {
    const ERROR_SHARING_VIOLATION: i32 = 32;
    const ERROR_LOCK_VIOLATION: i32 = 33;
    cfg!(windows)
        && (matches!(
            error.kind(),
            io::ErrorKind::PermissionDenied | io::ErrorKind::AlreadyExists
        ) || matches!(
            error.raw_os_error(),
            Some(ERROR_SHARING_VIOLATION | ERROR_LOCK_VIOLATION)
        ))
}

pub fn atomic_write_bytes(path: &Path, data: &[u8]) -> io::Result<()> {
    if let Some(parent) = path.parent() {
        if !parent.as_os_str().is_empty() {
            fs::create_dir_all(parent)?;
        }
    }
    let name = path
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or("tmp");
    let suffix = crate::crypto::random_hex(6);
    let tmp = path.with_file_name(format!(".{name}.{suffix}.tmp"));
    {
        let mut file = OpenOptions::new().write(true).create_new(true).open(&tmp)?;
        file.write_all(data)?;
        file.sync_all()?;
    }
    let mut last_err = None;
    let max_attempts = if cfg!(windows) { 8 } else { 1 };
    for attempt in 0..max_attempts {
        match fs::rename(&tmp, path) {
            Ok(()) => {
                #[cfg(unix)]
                if let Some(parent) = path.parent() {
                    if !parent.as_os_str().is_empty() {
                        if let Ok(dir) = fs::File::open(parent) {
                            let _ = dir.sync_all();
                        }
                    }
                }
                return Ok(());
            }
            Err(e) => {
                let retryable = is_transient_file_lock(&e);
                last_err = Some(e);
                if !retryable || attempt + 1 >= max_attempts {
                    break;
                }
                thread::sleep(Duration::from_millis(10u64 << attempt));
            }
        }
    }
    let _ = fs::remove_file(&tmp);
    Err(last_err.unwrap_or_else(|| io::Error::other("atomic rename failed")))
}

pub fn atomic_write_text(path: &Path, text: &str) -> io::Result<()> {
    atomic_write_bytes(path, text.as_bytes())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::crypto::random_hex;

    #[test]
    fn lexically_normalize_preserves_leading_parent_and_clamps_root() {
        assert_eq!(
            lexically_normalize(Path::new("../../a")),
            PathBuf::from("../../a")
        );
        assert_eq!(
            lexically_normalize(Path::new("../../../a/b/../c")),
            PathBuf::from("../../../a/c")
        );
        assert_eq!(
            lexically_normalize(Path::new("a/b/../../..")),
            PathBuf::from("..")
        );
        assert_eq!(
            lexically_normalize(Path::new("/../etc/passwd")),
            PathBuf::from("/etc/passwd")
        );
        assert_eq!(
            lexically_normalize(Path::new("/a/b/../../../../etc")),
            PathBuf::from("/etc")
        );
        #[cfg(windows)]
        {
            assert_eq!(
                lexically_normalize(Path::new(r"C:\..\Windows\System32")),
                PathBuf::from(r"C:\Windows\System32")
            );
        }
    }

    #[test]
    fn inside_handles_boundaries_and_parent_traversal() {
        let tmp = env::temp_dir().join(format!("dmb-core-paths-{}", random_hex(6)));
        let _ = fs::remove_dir_all(&tmp);
        fs::create_dir_all(tmp.join("sub")).unwrap();
        assert!(inside(&tmp.join("sub").join("a.rs"), &tmp));
        assert!(inside(&tmp, &tmp));
        assert!(!inside(&tmp.join("..").join("other.rs"), &tmp));
        assert!(!inside(&tmp.join("sub").join("..").join("..").join("other.rs"), &tmp));
        assert!(!inside(
            &PathBuf::from(format!("{}-sibling/a.rs", tmp.display())),
            &tmp
        ));
        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn real_path_handles_dangling_symlinks_and_escapes() {
        let base = env::temp_dir().join(format!("dmb-core-sym-{}", random_hex(6)));
        let ws = base.join("ws");
        let outside = base.join("outside");
        fs::create_dir_all(&ws).unwrap();
        fs::create_dir_all(&outside).unwrap();

        // Non-existent relative traversal inside ws must resolve outside ws.
        let escaped = ws.join("missing").join("..").join("..").join("outside").join("secret.txt");
        assert!(!inside(&escaped, &ws));

        // Try creating a real dangling symlink; verify real_path resolves it outside ws.
        let dangling_target = outside.join("nonexistent_target.txt");
        let link_path = ws.join("dangling_link");
        #[cfg(unix)]
        let created = std::os::unix::fs::symlink(&dangling_target, &link_path).is_ok();
        #[cfg(windows)]
        let created = std::os::windows::fs::symlink_file(&dangling_target, &link_path).is_ok();
        if created {
            let resolved = real_path(&link_path);
            assert!(
                !inside(&link_path, &ws),
                "dangling symlink must not pass inside(): resolved={}",
                resolved.display()
            );
            assert!(inside(&resolved, &outside));
        }

        // On Windows, NTFS junctions work without elevated privileges and must also be caught.
        #[cfg(windows)]
        {
            let junc = ws.join("junc_out");
            let mk = crate::process::run_cmd(
                "cmd",
                &[
                    "/d",
                    "/c",
                    "mklink",
                    "/J",
                    &junc.to_string_lossy(),
                    &outside.to_string_lossy(),
                ],
            );
            if mk.code == 0 {
                let via_junc = junc.join("new_missing_file.txt");
                assert!(
                    !inside(&via_junc, &ws),
                    "NTFS junction to outside dir must not pass inside()"
                );
                let _ = fs::remove_dir(&junc);
            }
        }

        let _ = fs::remove_dir_all(&base);
    }

    #[test]
    fn git_project_roots_pure_fs_normal_and_worktree() {
        let base = env::temp_dir().join(format!("dmb-core-gitroots-{}", random_hex(6)));
        let main_repo = base.join("main-repo");
        let wt_repo = base.join("wt-feature");
        let sub_in_wt = wt_repo.join("src").join("nested");
        let plain_dir = base.join("not-a-repo");

        fs::create_dir_all(main_repo.join(".git").join("worktrees").join("wt-feature")).unwrap();
        fs::create_dir_all(&sub_in_wt).unwrap();
        fs::create_dir_all(&plain_dir).unwrap();

        let wt_gitdir = main_repo.join(".git").join("worktrees").join("wt-feature");
        fs::write(wt_gitdir.join("commondir"), "../..\n").unwrap();
        fs::write(
            wt_repo.join(".git"),
            format!("gitdir: {}\n", wt_gitdir.display()),
        )
        .unwrap();

        // Normal repo
        let main_roots = git_project_roots(&main_repo).expect("main repo roots");
        assert_eq!(main_roots.len(), 1);
        assert_eq!(norm_compare_key(&main_roots[0]), norm_compare_key(&main_repo));

        // Worktree from nested subdirectory resolves BOTH [worktree_root, main_repo]
        let wt_roots = git_project_roots(&sub_in_wt).expect("worktree roots");
        assert_eq!(wt_roots.len(), 2, "got roots: {wt_roots:?}");
        assert_eq!(norm_compare_key(&wt_roots[0]), norm_compare_key(&wt_repo));
        assert_eq!(norm_compare_key(&wt_roots[1]), norm_compare_key(&main_repo));

        // Non-git directory returns None (unless temp_dir itself is inside a git repo)
        if find_git_root(&base).is_none() {
            assert!(git_project_roots(&plain_dir).is_none());
        }

        let _ = fs::remove_dir_all(&base);
    }

    #[cfg(windows)]
    #[test]
    fn atomic_write_outlasts_a_scanner_holding_either_file() {
        use std::os::windows::fs::OpenOptionsExt;
        const SHARE_READ_ONLY: u32 = 1;
        let hold = |path: &Path| {
            OpenOptions::new()
                .read(true)
                .share_mode(SHARE_READ_ONLY)
                .open(path)
                .unwrap()
        };
        let dir = std::env::temp_dir().join(format!("dmb-atomic-held-{}", random_hex(6)));
        fs::create_dir_all(&dir).unwrap();
        let (source, target) = (dir.join("source"), dir.join("report.json"));
        fs::write(&source, "new").unwrap();
        fs::write(&target, "old").unwrap();

        let scanner = hold(&source);
        let error = fs::rename(&source, &target).unwrap_err();
        assert!(is_transient_file_lock(&error), "{error:?}");
        drop(scanner);

        let scanner = hold(&target);
        let release = thread::spawn(move || {
            thread::sleep(Duration::from_millis(500));
            drop(scanner);
        });
        atomic_write_text(&target, "updated").unwrap();
        release.join().unwrap();
        assert_eq!(fs::read_to_string(&target).unwrap(), "updated");
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn atomic_write_replaces_existing_file() {
        let tmp = env::temp_dir().join(format!("dmb-core-atomic-{}.txt", random_hex(6)));
        atomic_write_text(&tmp, "first").unwrap();
        assert_eq!(fs::read_to_string(&tmp).unwrap(), "first");
        atomic_write_text(&tmp, "second").unwrap();
        assert_eq!(fs::read_to_string(&tmp).unwrap(), "second");
        let _ = fs::remove_file(&tmp);
    }
}
