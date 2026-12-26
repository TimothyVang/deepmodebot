use super::*;

#[path = "incremental.rs"]
mod incremental;

pub(super) struct Snapshot {
    digest: String,
    portable: String,
    files: BTreeMap<String, String>,
}

fn frame(payload: &mut Vec<u8>, bytes: &[u8]) {
    payload.extend_from_slice(&(bytes.len() as u64).to_le_bytes());
    payload.extend_from_slice(bytes);
}

pub(super) fn file_identity(path: &Path) -> Option<String> {
    #[cfg(windows)]
    if app_alias(path) {
        let (target, alias) = dmb_core::paths::app_execution_alias(path)?;
        let metadata = fs::symlink_metadata(path).ok()?;
        let mode = u32::from(metadata.permissions().readonly());
        return Some(format!("{mode}:{alias}:{}", dmb_core::crypto::sha256_file(&target).ok()?));
    }
    let metadata = fs::metadata(path).ok()?;
    #[cfg(unix)]
    let mode = {
        use std::os::unix::fs::PermissionsExt;
        metadata.permissions().mode()
    };
    #[cfg(not(unix))]
    let mode = u32::from(metadata.permissions().readonly());
    let digest = dmb_core::crypto::sha256_file(path);
    Some(format!("{mode}:{}", digest.ok()?))
}

fn app_alias(path: &Path) -> bool {
    #[cfg(windows)]
    {
        use std::os::windows::fs::MetadataExt;
        fs::symlink_metadata(path).is_ok_and(|m| m.file_attributes() & 0x400 != 0)
            && dmb_core::paths::app_execution_alias(path).is_some()
    }
    #[cfg(not(windows))]
    { let _ = path; false }
}

fn installed_dependency(rel: &str) -> bool {
    rel.split('/').any(|part| matches!(part, "node_modules" | ".venv" | "venv" | "site-packages"))
}

fn generated(rel: &str, name: &str) -> bool {
    dmb_gate_base::util::SKIP_DIRS.contains(&name) && !installed_dependency(rel)
}

fn scan_source(root: &Path, dir: &Path, payload: &mut Vec<u8>) -> Option<()> {
    let mut entries = fs::read_dir(dir).ok()?.collect::<Result<Vec<_>, _>>().ok()?;
    entries.sort_by_key(|entry| entry.file_name());
    for entry in entries {
        let path = entry.path();
        let rel = normalize_rel(root, &path);
        let kind = entry.file_type().ok()?;
        let name = entry.file_name();
        let name = name.to_str()?;
        if matches!(name, ".scratch" | ".git") && !installed_dependency(&rel) { continue; }
        let editor_file = name.ends_with('~') || name.ends_with(".swp")
            || name.ends_with(".swo") || name.ends_with(".tmp") || name.ends_with(".temp")
            || name == ".DS_Store" || name.starts_with(".#");
        if editor_file && !installed_dependency(&rel) { continue; }
        if kind.is_dir() && generated(&rel, name) {
            continue;
        }
        let alias = !kind.is_dir() && (!kind.is_file() || kind.is_symlink()) && app_alias(&path);
        if kind.is_symlink() && !alias { return None; }
        frame(payload, rel.as_bytes());
        if kind.is_dir() {
            frame(payload, b"directory");
            scan_source(root, &path, payload)?;
        } else if kind.is_file() || alias {
            frame(payload, b"file");
            frame(payload, file_identity(&path)?.as_bytes());
        } else { return None; }
    }
    Some(())
}

fn collect_inputs(root: &Path, dir: &Path, wf: &Workflow, files: &mut BTreeMap<String, String>, cache: &mut incremental::Cache) -> Option<()> {
    let mut entries = fs::read_dir(dir).ok()?.collect::<Result<Vec<_>, _>>().ok()?;
    entries.sort_by_key(|entry| entry.file_name());
    for entry in entries {
        let path = entry.path();
        let rel = normalize_rel(root, &path);
        let name = entry.file_name();
        let name = name.to_str()?;
        let kind = entry.file_type().ok()?;
        if matches!(name, ".git" | ".scratch" | ".worktrees") && !installed_dependency(&rel) { continue; }
        if kind.is_dir() && generated(&rel, name)
            && !wf.jobs.values().flat_map(|job| &job.inputs)
                .any(|pattern| pattern.strip_prefix(rel.as_str()).is_some_and(|rest| rest.starts_with('/'))) {
            continue;
        }
        let alias = !kind.is_dir() && (!kind.is_file() || kind.is_symlink()) && app_alias(&path);
        if kind.is_symlink() && !alias { return None; }
        if kind.is_dir() { collect_inputs(root, &path, wf, files, cache)?; }
        else if kind.is_file() || alias {
            let identity = if installed_dependency(&rel) { cache.identity(&path, &rel)? } else { file_identity(&path)? };
            files.insert(rel, identity);
        }
        else { return None; }
    }
    Some(())
}

fn shared_config(rel: &str) -> bool {
    let name = rel.rsplit('/').next().unwrap_or(rel);
    installed_dependency(rel) || rel.starts_with(".deepmodebot/") || name.starts_with('.')
        || matches!(name, "Cargo.toml" | "Cargo.lock" | "package.json" | "package-lock.json"
            | "pnpm-lock.yaml" | "yarn.lock" | "pyproject.toml" | "poetry.lock" | "uv.lock"
            | "requirements.txt" | "go.mod" | "go.sum" | "pom.xml" | "build.gradle"
            | "settings.gradle" | "tsconfig.json" | "Makefile" | "Dockerfile")
}

impl Snapshot {
    pub fn capture(root: &Path, wf: &Workflow) -> Option<Self> {
        let mut payload = b"ci-selective-v5".to_vec();
        frame(&mut payload, std::env::consts::OS.as_bytes());
        frame(&mut payload, std::env::consts::ARCH.as_bytes());
        let mut env = std::env::vars_os().collect::<Vec<_>>();
        env.sort();
        for (key, value) in env {
            frame(&mut payload, key.to_str()?.as_bytes());
            frame(&mut payload, value.to_str()?.as_bytes());
        }
        let exe = std::env::current_exe().ok()?;
        frame(&mut payload, file_identity(&exe)?.as_bytes());
        frame(&mut payload, super::build_pool::receipt_identity(root).ok()?.as_bytes());
        let mut files = BTreeMap::new();
        let mut cache = incremental::Cache::load(root);
        collect_inputs(root, root, wf, &mut files, &mut cache)?;
        cache.save();
        // Across worktrees require the entire observed input set, including other jobs' inputs.
        let mut portable = sha256_hex(&payload).into_bytes();
        frame(&mut payload, root.to_str()?.as_bytes());
        for (rel, identity) in &files {
            frame(&mut portable, rel.as_bytes());
            frame(&mut portable, identity.as_bytes());
            let declared = wf.jobs.values().any(|job| job.inputs.iter().any(|pattern| glob_match(pattern, rel)));
            if shared_config(rel) || !declared {
                frame(&mut payload, rel.as_bytes());
                frame(&mut payload, identity.as_bytes());
            }
        }
        Some(Self { digest: sha256_hex(&payload), portable: sha256_hex(&portable), files })
    }

    fn hashes(&self, root: &Path, wf: &Workflow, waves: &[Vec<String>], shared: Option<&shared::Session>) -> BTreeMap<String, String> {
        let mut hashes = BTreeMap::new();
        for id in waves.iter().flatten() {
            let job = &wf.jobs[id];
            if job.inputs.is_empty() || job.inputs.iter().any(|pattern| {
                pattern.starts_with('/') || pattern.contains("..") || pattern.contains('\\')
                    || !self.files.keys().any(|file| glob_match(pattern, file))
            }) { continue; }
            let Some(tools) = tool_signature(root, job) else { continue; };
            let mut payload = self.digest.as_bytes().to_vec();
            if let Some(session) = shared.filter(|s| s.jobs.contains(id)) {
                payload = self.portable.as_bytes().to_vec();
                frame(&mut payload, session.tree.as_bytes());
            }
            frame(&mut payload, id.as_bytes());
            frame(&mut payload, tools.as_bytes());
            frame(&mut payload, format!("{job:?};soft={}", wf.allow_soft_fail).as_bytes());
            for (rel, identity) in &self.files {
                if job.inputs.iter().any(|pattern| glob_match(pattern, rel)) {
                    frame(&mut payload, rel.as_bytes());
                    frame(&mut payload, identity.as_bytes());
                }
            }
            let mut complete = true;
            for dep in &job.needs {
                if let Some(hash) = hashes.get(dep) {
                    frame(&mut payload, dep.as_bytes());
                    frame(&mut payload, String::as_bytes(hash));
                } else { complete = false; break; }
            }
            if complete { hashes.insert(id.clone(), sha256_hex(&payload)); }
        }
        hashes
    }
}

pub(super) fn resolve_tool(root: &Path, token: &str) -> Option<PathBuf> {
    let candidate = Path::new(token);
    if candidate.is_absolute() || token.contains(['/', '\\']) {
        let path = root.join(candidate);
        return (path.is_file() || app_alias(&path)).then_some(path);
    }
    let path = std::env::var_os("PATH")?;
    let extensions = if cfg!(windows) {
        std::env::var("PATHEXT").unwrap_or_else(|_| ".COM;.EXE;.BAT;.CMD".into())
            .split(';').map(str::to_owned).collect::<Vec<_>>()
    } else { Vec::new() };
    for dir in std::env::split_paths(&path) {
        for extension in std::iter::once("").chain(extensions.iter().map(String::as_str)) {
            let path = dir.join(format!("{token}{extension}"));
            if path.is_file() || app_alias(&path) { return Some(path); }
        }
    }
    None
}

fn tool_signature(root: &Path, job: &Job) -> Option<String> {
    let shell = if cfg!(windows) { "cmd" } else { "sh" };
    let mut tools = BTreeMap::new();
    let path = resolve_tool(root, shell)?;
    tools.insert(path.clone(), file_identity(&path)?);
    for step in &job.steps {
        // Dynamic shell evaluation and external state cannot be captured as file inputs.
        if step.run.contains(['$', '`', '%']) || step.run.contains(".scratch") || step.run.contains(".git") {
            return None;
        }
        for command in step.run.split(['\n', ';', '&', '|']) {
            let Some(token) = command.split_whitespace().next() else { continue; };
            let token = token.trim_matches(['\'', '"', '(', ')']);
            if matches!(token, "curl" | "wget" | "git" | "ssh" | "scp" | "date" | "time") { return None; }
            if matches!(token, "echo" | "true" | "false" | "test" | ":" | "cd" | "exit" | "set" | "if" | "then" | "else" | "fi") {
                continue;
            }
            let path = resolve_tool(root, token)?;
            tools.insert(path.clone(), file_identity(&path)?);
        }
        for token in step.run.split_whitespace() {
            let token = token.trim_matches(['\'', '"', '(', ')', ';']);
            if let Some(path) = resolve_tool(root, token) {
                let key = path.strip_prefix(root).unwrap_or(&path);
                tools.insert(key.to_owned(), file_identity(&path)?);
            }
        }
    }
    Some(format!("{tools:?}"))
}

pub(super) fn source_digest(root: &Path) -> Option<String> {
    let mut payload = Vec::new();
    scan_source(root, root, &mut payload)?;
    Some(sha256_hex(&payload))
}

#[cfg(test)]
pub(super) fn reusable_hashes(root: &Path, wf: &Workflow, waves: &[Vec<String>]) -> BTreeMap<String, String> {
    scoped_hashes(root, wf, waves, None)
}

pub(super) fn scoped_hashes(root: &Path, wf: &Workflow, waves: &[Vec<String>], shared: Option<&shared::Session>) -> BTreeMap<String, String> {
    // Key on the canonical root so every alias of one repository (symlink, 8.3 name) shares a cache.
    let root = dmb_core::paths::real_path(root);
    Snapshot::capture(&root, wf).map_or_else(BTreeMap::new, |snapshot| snapshot.hashes(&root, wf, waves, shared))
}

pub(super) fn update(cache: &mut BTreeMap<String, String>, results: &[JobResult], after: &BTreeMap<String, String>) {
    for result in results {
        cache.remove(&result.id);
        if !matches!(result.status, "passed" | "cached") { continue; }
        if let Some(hash) = result.hash.as_ref().filter(|hash| after.get(&result.id) == Some(hash)) {
            cache.insert(result.id.clone(), hash.clone());
        }
    }
}
