use super::*;

pub fn walk_files(
    root: &Path,
    rel: &str,
    skip: &HashSet<String>,
    follow: bool,
    skip_names: &HashSet<String>,
) -> Vec<String> {
    let norm_skip: HashSet<String> = skip.iter().map(|s| normcase_key(s)).collect();
    let full = if rel == "." || rel.is_empty() {
        root.to_path_buf()
    } else {
        root.join(rel)
    };
    if !full.is_dir() {
        if !norm_skip.contains(&normcase_key(rel)) {
            return vec![norm_slash(rel)];
        }
    }
    let mut out = Vec::new();
    let mut seen_real: HashSet<String> = HashSet::new();
    let mut stack: Vec<PathBuf> = vec![full];
    while let Some(dir) = stack.pop() {
        if follow {
            let r = normcase_key(&real_path(&dir).to_string_lossy());
            if !seen_real.insert(r) {
                continue;
            }
        }
        let Ok(rd) = fs::read_dir(&dir) else { continue };
        let mut subdirs: Vec<PathBuf> = Vec::new();
        let mut files: Vec<String> = Vec::new();
        for entry in rd.flatten() {
            let name = entry.file_name().to_string_lossy().to_string();
            let p = entry.path();
            let is_link = is_symlink_or_junction(&p);
            let rel_p = p
                .strip_prefix(root)
                .map(|r| norm_slash(&r.to_string_lossy()))
                .unwrap_or_else(|_| name.clone());
            if norm_skip.contains(&normcase_key(&rel_p)) {
                continue;
            }
            if is_link {
                if follow && p.is_dir() {
                    if name != ".git" && !CACHE_PARTS.contains(&name.as_str()) && !skip_names.contains(&name) {
                        files.push(rel_p.clone());
                        subdirs.push(p);
                    }
                } else {
                    files.push(rel_p);
                }
                continue;
            }
            if p.is_dir() {
                if name == ".git" || CACHE_PARTS.contains(&name.as_str()) || skip_names.contains(&name) {
                    continue;
                }
                subdirs.push(p);
            } else {
                files.push(rel_p);
            }
        }
        files.sort();
        out.extend(files);
        subdirs.sort();
        for d in subdirs.into_iter().rev() {
            stack.push(d);
        }
    }
    out.sort();
    out
}

pub fn load_pyproject_tools(text: &str) -> BTreeMap<String, Vec<String>> {
    let mut tools: BTreeMap<String, Vec<String>> = BTreeMap::new();
    let mut current: Option<String> = None;
    for line in text.lines() {
        if let Some(caps) = pyproject_tool_re().captures(line) {
            let name = caps[1].to_string();
            tools.entry(name.clone()).or_default().push(line.trim().to_string());
            current = Some(name);
        } else if line.trim_start().starts_with('[') {
            current = None;
        } else if let Some(ref cur) = current {
            let t = line.trim();
            if !t.is_empty() && !t.starts_with('#') {
                tools.entry(cur.clone()).or_default().push(t.to_string());
            }
        }
    }
    tools
}

fn pyproject_file_digest(path: &Path) -> Option<String> {
    if is_symlink_or_junction(path) || !path.is_file() {
        return None;
    }
    let text = fs::read_to_string(path).ok()?;
    let tools = load_pyproject_tools(&text);
    let mut guarded: BTreeMap<String, Vec<String>> = BTreeMap::new();
    for name in PYPROJECT_GUARDRAIL_TOOLS {
        if let Some(lines) = tools.get(*name) {
            guarded.insert((*name).to_string(), lines.clone());
        }
    }
    if guarded.is_empty() {
        return None;
    }
    let encoded = serde_json::to_string(&guarded).unwrap_or_default();
    Some(sha256_hex(encoded.as_bytes()))
}

fn package_json_file_digest(path: &Path) -> Option<String> {
    if is_symlink_or_junction(path) || !path.is_file() {
        return None;
    }
    let text = fs::read_to_string(path).ok()?;
    let val: Value = serde_json::from_str(&text).ok()?;
    let obj = val.as_object()?;
    let mut guarded = Map::new();
    for k in PACKAGE_JSON_GUARDRAIL_KEYS {
        if let Some(v) = obj.get(*k) {
            guarded.insert((*k).to_string(), v.clone());
        }
    }
    if guarded.is_empty() {
        return None;
    }
    let encoded = serde_json::to_string(&Value::Object(guarded)).unwrap_or_default();
    Some(sha256_hex(encoded.as_bytes()))
}

pub fn discover_guardrail_configs(root: &Path) -> Vec<String> {
    let mut found: Vec<String> = Vec::new();
    let mut seen: HashSet<String> = HashSet::new();
    for name in GUARDRAIL_CONFIGS {
        let p = root.join(name);
        if p.exists() || is_symlink_or_junction(&p) {
            let k = normcase_key(name);
            if seen.insert(k) {
                found.push((*name).to_string());
            }
        }
    }
    found.sort();
    found
}

pub fn guardrail_state(root: &Path, skip: &HashSet<String>) -> BTreeMap<String, String> {
    let config_names: HashSet<String> = GUARDRAIL_CONFIGS
        .iter()
        .map(|s| normcase_key(s))
        .collect();
    let skip_names: HashSet<String> = SLOP_SKIP_DIRS.iter().map(|s| (*s).to_string()).collect();
    let mut state: BTreeMap<String, String> = BTreeMap::new();
    for rel in walk_files(root, ".", skip, false, &skip_names) {
        let base = Path::new(&rel)
            .file_name()
            .map(|n| normcase_key(&n.to_string_lossy()))
            .unwrap_or_default();
        let full = root.join(&rel);
        if config_names.contains(&base) {
            if let Ok(bytes) = fs::read(&full) {
                state.insert(rel, sha256_hex(&bytes));
            }
        } else if base == "pyproject.toml" {
            if let Some(d) = pyproject_file_digest(&full) {
                state.insert(format!("{rel}#pyproject-tools"), d);
            }
        } else if base == "package.json" {
            if let Some(d) = package_json_file_digest(&full) {
                state.insert(format!("{rel}#package-json"), d);
            }
        }
    }
    state
}

pub fn protected_paths(
    fields: &BTreeMap<String, String>,
    root: &Path,
    goal_label: &str,
) -> Result<Vec<String>, String> {
    let protect_raw = fields.get("protect").map(String::as_str).unwrap_or("");
    let explicit_none = protect_raw.trim().eq_ignore_ascii_case("none");
    let protect_configs = parse_bool_field(fields, "protect_configs", !explicit_none, goal_label)?;
    let mut paths: Vec<String> = Vec::new();
    let mut seen: HashSet<String> = HashSet::new();

    if !explicit_none {
        for entry in shlex_split(protect_raw)? {
            let (absent, name) = if let Some(rest) = entry.strip_prefix("absent:") {
                (true, rest)
            } else {
                (false, entry.as_str())
            };
            let full = lex_clean(&root.join(name));
            let Some(rel) = rel_inside_root(&full, root) else {
                return Err(format!(
                    "{goal_label}: protect path {name:?} must be inside the project root and not the root"
                ));
            };
            let exists = full.exists() || is_symlink_or_junction(&full);
            if absent && exists {
                return Err(format!(
                    "{goal_label}: protect path {name:?} exists; drop its `absent:` prefix"
                ));
            }
            if !absent && !exists {
                return Err(format!(
                    "{goal_label}: protect path {name:?} does not exist (write `absent:{name}` for a path that must stay absent)"
                ));
            }
            if seen.insert(normcase_key(&rel)) {
                paths.push(rel);
            }
        }
    }

    if let Some(manifest_arg) = fields.get("manifest").map(|s| s.trim()).filter(|s| !s.is_empty()) {
        let (m_rel, _) = load_manifest(manifest_arg, root, goal_label)?;
        if seen.insert(normcase_key(&m_rel)) {
            paths.push(m_rel);
        }
    }

    if let Some(refs_raw) = fields.get("reward_references").filter(|s| !s.trim().is_empty()) {
        for entry in shlex_split(refs_raw)? {
            let full = lex_clean(&root.join(&entry));
            let Some(rel) = rel_inside_root(&full, root) else {
                return Err(format!(
                    "{goal_label}: reward_references path {entry:?} must be an existing file inside root"
                ));
            };
            if !full.is_file() {
                return Err(format!(
                    "{goal_label}: reward_references path {entry:?} must be an existing file inside root"
                ));
            }
            if seen.insert(normcase_key(&rel)) {
                paths.push(rel);
            }
        }
    }

    if protect_configs {
        for cfg in discover_guardrail_configs(root) {
            if seen.insert(normcase_key(&cfg)) {
                paths.push(cfg);
            }
        }
    }
    Ok(paths)
}

pub fn protect_digest(root: &Path, paths: &[String]) -> BTreeMap<String, String> {
    let mut digests: BTreeMap<String, String> = BTreeMap::new();
    let empty: HashSet<String> = HashSet::new();
    for p in paths {
        let mut all = vec![p.clone()];
        all.extend(walk_files(root, p, &empty, true, &empty));
        for rel in all {
            let full = root.join(&rel);
            let mut entry = String::new();
            if is_symlink_or_junction(&full) {
                let tgt = fs::read_link(&full)
                    .map(|t| t.to_string_lossy().to_string())
                    .unwrap_or_default();
                entry.push_str(&format!("link:{tgt}\0"));
            }
            if full.is_file() {
                if let Ok(bytes) = fs::read(&full) {
                    entry.push_str(&sha256_hex(&bytes));
                }
            } else if !full.is_dir() {
                entry.push_str("missing");
            }
            digests.insert(rel, entry);
        }
    }
    digests
}

pub fn workspace_state(root: &Path, skip: &HashSet<String>) -> String {
    let empty: HashSet<String> = HashSet::new();
    let mut parts: Vec<String> = Vec::new();
    for rel in walk_files(root, ".", skip, false, &empty) {
        let full = root.join(&rel);
        if is_symlink_or_junction(&full) {
            let tgt = fs::read_link(&full)
                .map(|t| t.to_string_lossy().to_string())
                .unwrap_or_default();
            parts.push(format!("{rel}\0link:{tgt}\0"));
            continue;
        }
        let Ok(meta) = fs::symlink_metadata(&full) else {
            continue;
        };
        if meta.len() > 16_777_216 {
            let mtime = meta
                .modified()
                .ok()
                .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
                .map(|d| d.as_nanos())
                .unwrap_or(0);
            parts.push(format!("{rel}\0{}\0{mtime}\0", meta.len()));
            continue;
        }
        if let Ok(bytes) = fs::read(&full) {
            parts.push(format!("{rel}\0{}\0", sha256_hex(&bytes)));
        }
    }
    sha256_hex(parts.join("").as_bytes())
}

pub(crate) fn changed_keys(a: &BTreeMap<String, String>, b: &BTreeMap<String, String>) -> Vec<String> {
    let mut keys: BTreeSet<&String> = a.keys().collect();
    keys.extend(b.keys());
    keys.into_iter()
        .filter(|k| a.get(*k) != b.get(*k))
        .cloned()
        .collect()
}

fn remove_cache_dir(path: &Path) {
    if is_symlink_or_junction(path) {
        let _ = fs::remove_file(path).or_else(|_| fs::remove_dir(path));
    } else if path.exists() {
        let _ = fs::remove_dir_all(path);
    }
}

pub fn clear_caches(root: &Path, protect: &[String]) {
    for p in protect {
        let full = root.join(p);
        if !full.is_dir() {
            if let Some(parent) = full.parent() {
                for name in CACHE_PARTS {
                    let c = parent.join(name);
                    if c.exists() || is_symlink_or_junction(&c) {
                        remove_cache_dir(&c);
                    }
                }
            }
            continue;
        }
        let mut stack = vec![full];
        while let Some(dir) = stack.pop() {
            let Ok(rd) = fs::read_dir(&dir) else { continue };
            for entry in rd.flatten() {
                let name = entry.file_name().to_string_lossy().to_string();
                let child = entry.path();
                if CACHE_PARTS.contains(&name.as_str()) {
                    remove_cache_dir(&child);
                } else if child.is_dir() && !is_symlink_or_junction(&child) {
                    stack.push(child);
                }
            }
        }
    }
}

pub(crate) fn feedback_command(command: &str) -> Result<(&str, bool), String> {
    let raw = command.trim();
    let typed = raw.strip_prefix("test:");
    let cmd = typed.unwrap_or(raw).trim();
    if cmd == "false" {
        return Err("No acceptance check configured. Replace the scaffold's `false` with a behavioral check.".into());
    }
    spec_rubric::validate_proof_cmd(cmd)
        .map_err(|e| format!("Invalid feedback: {e}. Supply a check that can detect a broken outcome."))?;
    Ok((cmd, typed.is_some()))
}

pub(crate) fn feedback_check(
    command: &str,
    root: &Path,
    protect: &[String],
    minutes: f64,
) -> Result<(Option<i32>, String), String> {
    let (cmd, typed) = feedback_command(command)?;
    let before = protect_digest(root, protect);
    let (code, output) = run_check(cmd, root, protect, minutes);
    if before != protect_digest(root, protect) {
        return Err("Verification changed protected inputs. Restore them and make the check read-only.".into());
    }
    if matches!(code, Some(126 | 127 | 9009)) || output.starts_with("check spawn failed:") {
        return Err(format!("Cannot run verification; repair the command before dispatch.\n{output}"));
    }
    if code == Some(0) && typed && !spec_rubric::test_output_passed(&output) {
        return Err(format!("Test proof missing, empty, skipped or failing. Run the selected tests before dispatch.\n{output}"));
    }
    Ok((code, output))
}

pub fn run_check(
    command: &str,
    root: &Path,
    protect: &[String],
    minutes: f64,
) -> (Option<i32>, String) {
    clear_caches(root, protect);
    let timeout_secs = (minutes * 60.0).max(0.1);
    let env_map = merged_env(&[("PYTHONDONTWRITEBYTECODE", "1")], &[]);
    match run_shell_limited(command, timeout_secs, Some(root), Some(&env_map)) {
        Ok(res) => {
            let code = if res.timed_out { None } else { res.exit_code };
            (code, res.combined())
        }
        Err(e) => (Some(1), format!("check spawn failed: {e}\n")),
    }
}
