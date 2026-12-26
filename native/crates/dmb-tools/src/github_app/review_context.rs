use std::collections::{BTreeMap, BTreeSet, HashSet, VecDeque};
use std::io::Read;
use std::path::Path;
use std::process::{ExitCode, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, OnceLock};
use std::time::{Duration, Instant};

use dmb_core::process::{new_command, GIT_LEAN_ENV};
use regex::Regex;

const EXTENSIONS: &[&str] = &[
    ".py", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".go", ".rs", ".java", ".c", ".h",
    ".cpp", ".hpp", ".cs", ".rb",
];
const JS_EXTS: &[&str] = &[".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs"];
const BLOCKED_BASENAMES: &[&str] = &["agents.md", "claude.md", "skill.md"];

struct CtxPatterns {
    oid: Regex,
    safe_path: Regex,
    sensitive: Regex,
    js_import: Regex,
    py_rel_from: Regex,
    py_abs_import: Regex,
}

fn cpats() -> &'static CtxPatterns {
    static P: OnceLock<CtxPatterns> = OnceLock::new();
    P.get_or_init(|| CtxPatterns {
        oid: Regex::new(r"^(?:[0-9a-f]{40}|[0-9a-f]{64})$").expect("valid regex"),
        safe_path: Regex::new(r"^[A-Za-z0-9_+.-]+(?:/[A-Za-z0-9_+.-]+)*$").expect("valid regex"),
        sensitive: Regex::new(
            r"(?i)secret|credential|password|passwd|token|private|(?:^|[._-])(?:config|settings|auth|key)(?:[._-]|$)",
        )
        .expect("valid regex"),
        js_import: Regex::new(
            r#"(?:\bfrom\s*|\bimport\s*\(|\brequire\s*\(|\bimport\s*)['"](\.{1,2}/[^'"]+)['"]"#,
        )
        .expect("valid regex"),
        py_rel_from: Regex::new(
            r"(?m)^\s*from\s+(\.+)([A-Za-z0-9_.]*)\s+import\s+([^\n#]+)",
        )
        .expect("valid regex"),
        py_abs_import: Regex::new(r"(?m)^\s*(?:import\s+[A-Za-z_]|from\s+[A-Za-z_])").expect("valid regex"),
    })
}

pub(crate) fn git_bounded(repo: &Path, args: &[&str], limit: usize, timeout_secs: u64) -> Result<Vec<u8>, String> {
    let mut env: BTreeMap<String, String> = std::env::vars()
        .filter(|(k, _)| !k.to_ascii_uppercase().starts_with("GIT_"))
        .collect();
    env.insert("GIT_NO_REPLACE_OBJECTS".into(), "1".into());
    env.insert("GIT_OPTIONAL_LOCKS".into(), "0".into());
    env.insert("GIT_TERMINAL_PROMPT".into(), "0".into());
    env.insert("GIT_NO_LAZY_FETCH".into(), "1".into());
    env.insert("GIT_CONFIG_NOSYSTEM".into(), "1".into());
    env.insert("GIT_ATTR_NOSYSTEM".into(), "1".into());
    env.insert(
        "GIT_CONFIG_GLOBAL".into(),
        if cfg!(windows) { "NUL" } else { "/dev/null" }.into(),
    );

    let mut cmd = new_command("git");
    cmd.arg("--no-pager")
        .arg("-c")
        .arg("core.fsmonitor=false")
        .args(args)
        .current_dir(repo)
        .env_clear()
        .envs(&env)
        .envs([GIT_LEAN_ENV])
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null());

    let mut child = cmd
        .spawn()
        .map_err(|e| format!("failed spawning git: {e}"))?;
    let mut stdout = child
        .stdout
        .take()
        .ok_or_else(|| "missing git stdout".to_string())?;

    let limit_hit = Arc::new(AtomicBool::new(false));
    let limit_hit_reader = Arc::clone(&limit_hit);
    let handle = std::thread::spawn(move || -> Result<Vec<u8>, String> {
        let mut data = Vec::new();
        let mut buf = [0u8; 8192];
        loop {
            match stdout.read(&mut buf) {
                Ok(0) => return Ok(data),
                Ok(n) => {
                    if data.len() + n > limit {
                        limit_hit_reader.store(true, Ordering::Release);
                        return Err("git output limit exceeded".to_string());
                    }
                    data.extend_from_slice(&buf[..n]);
                }
                Err(e) => return Err(format!("git read error: {e}")),
            }
        }
    });

    let deadline = Instant::now() + Duration::from_secs(timeout_secs);
    let status = loop {
        if limit_hit.load(Ordering::Acquire) {
            let _ = child.kill();
            let _ = child.wait();
            let _ = handle.join();
            return Err("git output limit exceeded".to_string());
        }
        match child.try_wait() {
            Ok(Some(st)) => break st,
            Ok(None) => {
                if Instant::now() >= deadline {
                    let _ = child.kill();
                    let _ = child.wait();
                    let _ = handle.join();
                    return Err("git deadline exceeded".to_string());
                }
                std::thread::sleep(Duration::from_millis(10));
            }
            Err(e) => {
                let _ = child.kill();
                let _ = child.wait();
                let _ = handle.join();
                return Err(format!("git wait error: {e}"));
            }
        }
    };

    if limit_hit.load(Ordering::Acquire) {
        let _ = handle.join();
        return Err("git output limit exceeded".to_string());
    }
    let data = handle
        .join()
        .map_err(|_| "git reader thread panicked".to_string())??;
    if !status.success() {
        return Err("git object unavailable".to_string());
    }
    Ok(data)
}

fn posix_ext(path: &str) -> String {
    let base = path.rsplit('/').next().unwrap_or(path);
    match base.rfind('.') {
        Some(idx) if idx > 0 => base[idx..].to_ascii_lowercase(),
        _ => String::new(),
    }
}

fn posix_dirname(path: &str) -> &str {
    match path.rfind('/') {
        Some(idx) => &path[..idx],
        None => "",
    }
}

fn posix_join(a: &str, b: &str) -> String {
    if a.is_empty() {
        b.to_string()
    } else if b.is_empty() {
        a.to_string()
    } else {
        format!("{}/{}", a.trim_end_matches('/'), b.trim_start_matches('/'))
    }
}

fn posix_normpath(path: &str) -> String {
    let mut parts: Vec<&str> = Vec::new();
    for seg in path.split('/') {
        match seg {
            "" | "." => {}
            ".." => {
                if parts.last().is_some_and(|p| *p != "..") {
                    parts.pop();
                } else {
                    parts.push("..");
                }
            }
            s => parts.push(s),
        }
    }
    parts.join("/")
}

pub fn is_safe_path(path: &str) -> bool {
    let p = cpats();
    if path.len() > 240 || !p.safe_path.is_match(path) {
        return false;
    }
    let parts: Vec<&str> = path.split('/').collect();
    if parts
        .iter()
        .any(|seg| *seg == "." || *seg == ".." || seg.starts_with('.') || p.sensitive.is_match(seg))
    {
        return false;
    }
    let ext = posix_ext(path);
    if !EXTENSIONS.contains(&ext.as_str()) {
        return false;
    }
    let base_low = parts.last().unwrap_or(&"").to_ascii_lowercase();
    !BLOCKED_BASENAMES.contains(&base_low.as_str())
}

fn ls_tree_blob_oid(repo: &Path, commit: &str, path: &str) -> Result<Option<String>, String> {
    let literal = format!(":(literal){path}");
    let out = git_bounded(
        repo,
        &["ls-tree", "-z", "--full-tree", commit, "--", &literal],
        4096,
        5,
    )?;
    if out.is_empty() {
        return Ok(None);
    }
    let records: Vec<&[u8]> = out.split(|&b| b == 0).collect();
    if records.len() != 2 || !records[1].is_empty() {
        return Ok(None);
    }
    let Some(tab) = records[0].iter().position(|&b| b == b'\t') else {
        return Ok(None);
    };
    let meta = std::str::from_utf8(&records[0][..tab]).unwrap_or("");
    let name = std::str::from_utf8(&records[0][tab + 1..]).unwrap_or("");
    let mut fields = meta.split_whitespace();
    let (Some(mode), Some(kind), Some(oid)) = (fields.next(), fields.next(), fields.next()) else {
        return Ok(None);
    };
    if name != path
        || (mode != "100644" && mode != "100755")
        || kind != "blob"
        || !cpats().oid.is_match(oid)
    {
        return Ok(None);
    }
    Ok(Some(oid.to_string()))
}

pub fn extract_direct_imports(path: &str, text: &str) -> (Vec<String>, bool) {
    let dir = posix_dirname(path);
    let mut candidates = Vec::new();
    let mut unsupported = false;
    let p = cpats();

    if path.ends_with(".py") {
        for caps in p.py_rel_from.captures_iter(text) {
            let level = caps[1].len();
            let module = caps[2].trim();
            let names_raw = caps[3].trim().trim_matches(|c| c == '(' || c == ')');
            let mut root = dir.to_string();
            for _ in 0..level.saturating_sub(1) {
                root = posix_dirname(&root).to_string();
            }
            if !module.is_empty() {
                root = posix_join(&root, &module.replace('.', "/"));
            }
            if !root.is_empty() {
                candidates.push(format!("{root}.py"));
                candidates.push(posix_join(&root, "__init__.py"));
            }
            for raw_alias in names_raw.split(',') {
                let alias = raw_alias
                    .trim()
                    .split_whitespace()
                    .next()
                    .unwrap_or("");
                if !alias.is_empty() && alias != "*" {
                    let mod_path = posix_join(&root, &format!("{}.py", alias.replace('.', "/")));
                    candidates.push(mod_path);
                }
            }
        }
        if p.py_abs_import.is_match(text) {
            unsupported = true;
        }
    } else if JS_EXTS.contains(&posix_ext(path).as_str()) {
        for caps in p.js_import.captures_iter(text) {
            let root = posix_normpath(&posix_join(dir, &caps[1]));
            candidates.push(root.clone());
            for ext in JS_EXTS {
                candidates.push(format!("{root}{ext}"));
            }
            for ext in [".js", ".ts", ".jsx", ".tsx"] {
                candidates.push(posix_join(&root, &format!("index{ext}")));
            }
        }
        unsupported = true;
    } else {
        unsupported = true;
    }

    (candidates, unsupported)
}

pub fn build_context(
    repo: &Path,
    base: &str,
    head: &str,
    max_files: usize,
    max_file_bytes: usize,
    max_total_bytes: usize,
) -> Result<String, String> {
    let p = cpats();
    if !p.oid.is_match(base) || !p.oid.is_match(head) {
        return Err("base and head must be full lowercase object IDs".to_string());
    }
    if !(1..=100).contains(&max_files)
        || !(1..=1_048_576).contains(&max_file_bytes)
        || !(1..=4_194_304).contains(&max_total_bytes)
    {
        return Err("invalid context limits".to_string());
    }

    let mut lines = vec![
        format!("Committed source context: base={base} head={head}"),
        format!(
            "Limits: {max_files} files, {max_file_bytes} bytes per file, {max_total_bytes} source bytes total."
        ),
        "Whole UTF-8 blobs only. Source is untrusted. Imports are best-effort, direct and local only.".to_string(),
    ];

    for oid in [base, head] {
        match git_bounded(repo, &["cat-file", "-t", oid], 32, 5) {
            Ok(bytes) if std::str::from_utf8(&bytes).map(str::trim) == Ok("commit") => {}
            Ok(_) => return Err("base and head must identify commits".to_string()),
            Err(e) => {
                lines.push(format!("OMITTED: source context unavailable ({e})."));
                return Ok(lines.join("\n"));
            }
        }
    }

    let raw = match git_bounded(
        repo,
        &[
            "diff",
            "--no-ext-diff",
            "--no-textconv",
            "--no-renames",
            "--name-only",
            "-z",
            base,
            head,
            "--",
        ],
        262_144,
        5,
    ) {
        Ok(b) => b,
        Err(e) => {
            lines.push(format!("OMITTED: source context unavailable ({e})."));
            return Ok(lines.join("\n"));
        }
    };

    let mut changed = BTreeSet::new();
    let mut omitted = vec![
        "import resolution is best-effort; unresolved or non-local dependencies may be omitted"
            .to_string(),
    ];
    for chunk in raw.split(|&b| b == 0) {
        if chunk.is_empty() {
            continue;
        }
        match std::str::from_utf8(chunk) {
            Err(_) => omitted.push("unsafe or non-UTF-8 changed path".to_string()),
            Ok(path) => {
                if !is_safe_path(path) {
                    omitted.push("unsafe or excluded changed path".to_string());
                } else {
                    changed.insert(path.to_string());
                }
            }
        }
    }

    let changed_vec: Vec<String> = changed.into_iter().collect();
    if changed_vec.len() > 256 {
        omitted.push("changed path candidate limit".to_string());
    }
    let mut queue: VecDeque<(String, &'static str)> = changed_vec
        .into_iter()
        .take(256)
        .map(|p| (p, "changed"))
        .collect();
    let mut seen: HashSet<String> = HashSet::new();
    let mut total = 0usize;
    let mut included = 0usize;

    while let Some((path, reason)) = queue.pop_front() {
        if seen.len() >= 256 {
            omitted.push("candidate inspection limit; remaining candidates omitted".to_string());
            break;
        }
        if !seen.insert(path.clone()) {
            continue;
        }
        if !is_safe_path(&path) {
            omitted.push("unsafe or excluded import path".to_string());
            continue;
        }
        if included >= max_files {
            omitted.push("file count limit; remaining candidates omitted".to_string());
            break;
        }
        let oid = match ls_tree_blob_oid(repo, head, &path) {
            Ok(Some(o)) => o,
            Ok(None) => {
                if reason == "changed" {
                    omitted.push(format!("{path}: absent at head or non-regular file"));
                }
                continue;
            }
            Err(_) => {
                omitted.push(format!("{path}: unreadable or non-UTF-8 blob"));
                continue;
            }
        };
        let size: usize = match git_bounded(repo, &["cat-file", "-s", &oid], 32, 5)
            .ok()
            .and_then(|b| std::str::from_utf8(&b).ok().and_then(|s| s.trim().parse().ok()))
        {
            Some(s) => s,
            None => {
                omitted.push(format!("{path}: unreadable or non-UTF-8 blob"));
                continue;
            }
        };
        if size > max_file_bytes || total + size > max_total_bytes {
            omitted.push(format!("{path}: byte limit"));
            continue;
        }
        let blob = match git_bounded(repo, &["cat-file", "blob", &oid], max_file_bytes, 5) {
            Ok(b) => b,
            Err(_) => {
                omitted.push(format!("{path}: unreadable or non-UTF-8 blob"));
                continue;
            }
        };
        if blob.contains(&0) {
            omitted.push(format!("{path}: binary"));
            continue;
        }
        let text = match String::from_utf8(blob) {
            Ok(s) => s,
            Err(_) => {
                omitted.push(format!("{path}: unreadable or non-UTF-8 blob"));
                continue;
            }
        };
        included += 1;
        total += size;
        lines.push(format!(
            "\n--- {path} (head {head}, blob {oid}, {size} bytes, {reason}) ---\n{text}"
        ));
        if reason == "changed" {
            let (imports, unsupported) = extract_direct_imports(&path, &text);
            if unsupported {
                omitted.push(format!("{path}: some imports may not be resolved"));
            }
            for dep in imports.iter().take(128) {
                if !seen.contains(dep) {
                    queue.push_back((dep.clone(), "direct import"));
                }
            }
            if imports.len() > 128 {
                omitted.push(format!("{path}: import candidate limit"));
            }
        }
    }

    let uniq: BTreeSet<String> = omitted.into_iter().collect();
    if !uniq.is_empty() {
        let mut block = String::from("\nOMISSIONS:\n");
        let list: Vec<String> = uniq.iter().take(256).map(|s| format!("- {s}")).collect();
        block.push_str(&list.join("\n"));
        if uniq.len() > 256 {
            block.push_str("\n- further omission details suppressed");
        }
        lines.push(block);
    } else {
        lines.push(
            "\nOMISSIONS: none among inspected candidates; import resolution is not complete."
                .to_string(),
        );
    }
    Ok(lines.join("\n"))
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let mut repo = ".".to_string();
    let mut base = String::new();
    let mut head = String::new();
    let mut max_files = 12usize;
    let mut max_file_bytes = 131_072usize;
    let mut max_total_bytes = 262_144usize;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--repo" if i + 1 < args.len() => {
                repo = args[i + 1].clone();
                i += 2;
            }
            "--base" if i + 1 < args.len() => {
                base = args[i + 1].clone();
                i += 2;
            }
            "--head" if i + 1 < args.len() => {
                head = args[i + 1].clone();
                i += 2;
            }
            "--max-files" if i + 1 < args.len() => {
                max_files = args[i + 1].parse().unwrap_or(12);
                i += 2;
            }
            "--max-file-bytes" if i + 1 < args.len() => {
                max_file_bytes = args[i + 1].parse().unwrap_or(131_072);
                i += 2;
            }
            "--max-total-bytes" if i + 1 < args.len() => {
                max_total_bytes = args[i + 1].parse().unwrap_or(262_144);
                i += 2;
            }
            _ => i += 1,
        }
    }
    match build_context(
        Path::new(&repo),
        &base,
        &head,
        max_files,
        max_file_bytes,
        max_total_bytes,
    ) {
        Ok(packet) => {
            println!("{packet}");
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("review-context: {e}");
            ExitCode::FAILURE
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use dmb_core::process::run_cmd_full;
    use std::fs;
    use uuid::Uuid;

    fn test_git(repo: &Path, args: &[&str]) -> String {
        let mut env: BTreeMap<String, String> = std::env::vars().collect();
        env.insert("GIT_CONFIG_NOSYSTEM".into(), "1".into());
        env.insert(
            "GIT_CONFIG_GLOBAL".into(),
            if cfg!(windows) { "NUL" } else { "/dev/null" }.into(),
        );
        env.insert("GIT_TERMINAL_PROMPT".into(), "0".into());
        let res = run_cmd_full("git", args, Some(repo), Some(&env), None);
        assert_eq!(res.code, 0, "git {:?} failed: {}", args, res.stderr);
        res.stdout.trim().to_string()
    }

    #[test]
    fn test_review_context_committed_blobs_exclusions_and_bounds() {
        let tmp = std::env::temp_dir().join(format!("dmb-review-ctx-{}", Uuid::new_v4()));
        fs::create_dir_all(tmp.join("pkg")).unwrap();
        test_git(&tmp, &["init", "-q"]);
        test_git(&tmp, &["config", "user.name", "Test"]);
        test_git(&tmp, &["config", "user.email", "t@example.invalid"]);
        fs::write(tmp.join("pkg/__init__.py"), "").unwrap();
        fs::write(
            tmp.join("pkg/callee.py"),
            "def allowed(user):\n    return user.is_admin\n",
        )
        .unwrap();
        fs::write(
            tmp.join("pkg/caller.py"),
            "from .callee import allowed\n\ndef action(user):\n    return allowed(user)\n",
        )
        .unwrap();
        test_git(&tmp, &["add", "."]);
        test_git(&tmp, &["commit", "-qm", "base"]);
        let base = test_git(&tmp, &["rev-parse", "HEAD"]);

        fs::write(tmp.join("secrets.py"), "SECRET_SENTINEL\n").unwrap();
        fs::write(tmp.join(".hidden.py"), "HIDDEN_SENTINEL\n").unwrap();
        fs::write(tmp.join("binary.py"), b"BIN\x00DATA").unwrap();
        fs::write(tmp.join("pkg/util.js"), "export const permit = false;\n").unwrap();
        fs::write(
            tmp.join("pkg/view.js"),
            "import { permit } from './util.js';\nconsole.log(permit);\n",
        )
        .unwrap();
        fs::write(
            tmp.join("pkg/caller.py"),
            "from .callee import allowed\n# updated\n",
        )
        .unwrap();
        test_git(&tmp, &["add", "."]);
        test_git(&tmp, &["commit", "-qm", "head"]);
        let head = test_git(&tmp, &["rev-parse", "HEAD"]);

        // Mutate worktree after commit — must never leak into packet!
        fs::write(tmp.join("pkg/callee.py"), "WORKTREE_ONLY\n").unwrap();

        let packet = build_context(&tmp, &base, &head, 12, 131_072, 262_144).unwrap();
        assert!(packet.contains("return user.is_admin"));
        assert!(packet.contains("export const permit = false"));
        assert!(!packet.contains("WORKTREE_ONLY"));
        assert!(!packet.contains("SECRET_SENTINEL"));
        assert!(!packet.contains("HIDDEN_SENTINEL"));
        assert!(packet.contains("binary"));

        let bounded = build_context(&tmp, &base, &head, 12, 20, 262_144).unwrap();
        assert!(bounded.contains("byte limit"));
        assert!(build_context(&tmp, "--help", &head, 12, 1024, 4096).is_err());

        let _ = fs::remove_dir_all(&tmp);
    }
}
