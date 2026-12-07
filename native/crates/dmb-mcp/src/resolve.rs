//! Skill discovery, `skill://` URI resolution with path-traversal containment,
//! and secret-redacted MCP server inspection for `omp_resolve`.

use crate::exec::{inspect_omp_cli, resolve_path_from_str, ServerEnv};
use serde::Serialize;
use serde_json::{json, Value};
use std::collections::{BTreeMap, HashSet};
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};

pub const MAX_SKILL_FILE_BYTES: u64 = 2 * 1024 * 1024;

fn read_bounded_regular_file(path: &Path, max_bytes: u64) -> Result<String, String> {
    let meta = fs::metadata(path).map_err(|e| e.to_string())?;
    if !meta.is_file() {
        return Err("not a regular file".to_string());
    }
    let file = fs::File::open(path).map_err(|e| e.to_string())?;
    let open_meta = file.metadata().map_err(|e| e.to_string())?;
    if !open_meta.is_file() {
        return Err("not a regular file".to_string());
    }
    let mut buf = Vec::new();
    file.take(max_bytes.saturating_add(1))
        .read_to_end(&mut buf)
        .map_err(|e| e.to_string())?;
    if buf.len() as u64 > max_bytes {
        return Err(format!("file exceeds maximum size of {max_bytes} bytes"));
    }
    String::from_utf8(buf).map_err(|e| format!("invalid UTF-8: {e}"))
}
#[derive(Debug, Clone)]
pub struct DiscoveredSkill {
    pub name: String,
    pub source: String,
    pub dir: PathBuf,
    pub description: String,
}

#[derive(Debug, Clone)]
pub enum SkillUriResult {
    File {
        uri: String,
        source: String,
        resolved_path: String,
        content: String,
    },
    Directory {
        uri: String,
        source: String,
        resolved_path: String,
        entries: Vec<String>,
    },
    Error {
        error: String,
        available_skills: Option<Vec<String>>,
    },
}

#[derive(Debug, Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct McpServerSummary {
    pub name: String,
    pub scope: String,
    pub transport: String,
    pub disabled: bool,
    pub env_keys: Vec<String>,
    pub header_keys: Vec<String>,
}

fn strip_outer_quotes(s: &str) -> String {
    let mut chars = s.chars();
    let first = chars.next();
    let last = s.chars().next_back();
    let trimmed_start = match first {
        Some('"') | Some('\'') => &s[1..],
        _ => s,
    };
    let trimmed = if !trimmed_start.is_empty() {
        match last {
            Some('"') | Some('\'') if s.len() > 1 || trimmed_start.len() == s.len() => {
                &trimmed_start[..trimmed_start.len() - 1]
            }
            _ => trimmed_start,
        }
    } else {
        trimmed_start
    };
    trimmed.to_string()
}

pub fn parse_frontmatter_summary(text: &str) -> BTreeMap<String, String> {
    let mut out = BTreeMap::new();
    let rest = if let Some(r) = text.strip_prefix("---\r\n") {
        r
    } else if let Some(r) = text.strip_prefix("---\n") {
        r
    } else {
        return out;
    };

    let mut body_end = None;
    let bytes = rest.as_bytes();
    let mut i = 0usize;
    while i < bytes.len() {
        if bytes[i] == b'\n' {
            let after = &rest[i + 1..];
            if after.starts_with("---") {
                let end = if i > 0 && bytes[i - 1] == b'\r' {
                    i - 1
                } else {
                    i
                };
                body_end = Some(end);
                break;
            }
        }
        i += 1;
    }

    let Some(end_idx) = body_end else {
        return out;
    };
    let block = &rest[..end_idx];

    for raw_line in block.split('\n') {
        let line = raw_line.strip_suffix('\r').unwrap_or(raw_line);
        if line.starts_with(' ') || line.starts_with('\t') {
            continue;
        }
        if let Some(idx) = line.find(':') {
            if idx > 0 {
                let key = line[..idx].trim();
                let val = strip_outer_quotes(line[idx + 1..].trim());
                out.insert(key.to_string(), val);
            }
        }
    }
    out
}

pub fn ancestor_dirs(start_dir: &Path) -> Vec<PathBuf> {
    let mut dirs = Vec::new();
    let mut cur = if start_dir.is_absolute() {
        dmb_core::paths::lexically_normalize(start_dir)
    } else {
        resolve_path_from_str(&start_dir.to_string_lossy())
    };
    loop {
        dirs.push(cur.clone());
        if cur.join(".git").exists() {
            break;
        }
        match cur.parent() {
            Some(parent) if parent != cur => {
                cur = parent.to_path_buf();
            }
            _ => break,
        }
    }
    dirs
}

fn agent_dir(env: &ServerEnv) -> PathBuf {
    if let Some(v) = env.get("PI_CODING_AGENT_DIR") {
        if !v.trim().is_empty() {
            return PathBuf::from(v);
        }
    }
    env.home_dir().join(".omp").join("agent")
}

fn push_existing_skill_root(roots: &mut Vec<(PathBuf, String)>, dir: PathBuf, source: String) {
    if dir.as_os_str().is_empty() || !dir.exists() {
        return;
    }
    let resolved = if dir.is_absolute() {
        dmb_core::paths::lexically_normalize(&dir)
    } else {
        resolve_path_from_str(&dir.to_string_lossy())
    };
    roots.push((resolved, source));
}

fn add_workspace_skill_roots(cwd: Option<&Path>, roots: &mut Vec<(PathBuf, String)>) {
    let Some(cwd_path) = cwd.filter(|p| p.exists()) else {
        return;
    };
    for anc in ancestor_dirs(cwd_path) {
        for (sub, label) in [(".omp", "workspace-.omp"), (".agents", "workspace-.agents")] {
            let candidate = anc.join(sub).join("skills");
            if candidate.exists() && dmb_core::paths::inside(&candidate, &anc) {
                push_existing_skill_root(roots, candidate, label.to_string());
            }
        }
    }
}

pub fn collect_skill_roots(cwd: Option<&Path>, env: &ServerEnv) -> Vec<(PathBuf, String)> {
    let home = env.home_dir();
    let agent = agent_dir(env);
    let mut roots: Vec<(PathBuf, String)> = Vec::new();
    add_workspace_skill_roots(cwd, &mut roots);

    let mut add = |dir: PathBuf, source: String| {
        push_existing_skill_root(&mut roots, dir, source);
    };
    add(agent.join("skills"), "user-omp".to_string());
    let plug_root = env.plugin_root();
    add(plug_root.join("skills"), "plugin".to_string());
    add(
        plug_root.join(".antigravity-plugin").join("skills"),
        "plugin-antigravity".to_string(),
    );

    let node_mods = home.join(".omp").join("plugins").join("node_modules");
    if node_mods.exists() {
        if let Ok(read_dir) = fs::read_dir(&node_mods) {
            let mut entries: Vec<_> = read_dir.filter_map(Result::ok).collect();
            entries.sort_by_key(|e| e.file_name());
            for entry in entries {
                let Ok(ft) = entry.file_type() else {
                    continue;
                };
                if !ft.is_dir() && !ft.is_symlink() {
                    continue;
                }
                let name = entry.file_name().to_string_lossy().to_string();
                if name.starts_with('@') {
                    let scope_dir = node_mods.join(&name);
                    if let Ok(scope_rd) = fs::read_dir(&scope_dir) {
                        let mut pkgs: Vec<_> = scope_rd.filter_map(Result::ok).collect();
                        pkgs.sort_by_key(|e| e.file_name());
                        for pkg in pkgs {
                            let Ok(pft) = pkg.file_type() else {
                                continue;
                            };
                            if pft.is_dir() || pft.is_symlink() {
                                let pkg_name = pkg.file_name().to_string_lossy().to_string();
                                add(
                                    scope_dir.join(&pkg_name).join("skills"),
                                    format!("omp-node_modules:{name}/{pkg_name}"),
                                );
                            }
                        }
                    }
                } else {
                    add(
                        node_mods.join(&name).join("skills"),
                        format!("omp-node_modules:{name}"),
                    );
                }
            }
        }
    }

    let installed_json = home
        .join(".omp")
        .join("plugins")
        .join("installed_plugins.json");
    if installed_json.exists() {
        if let Ok(raw) = fs::read_to_string(&installed_json) {
            if let Ok(parsed) = serde_json::from_str::<Value>(&raw) {
                if let Some(plugins) = parsed.get("plugins").and_then(Value::as_object) {
                    for (plugin_key, installs) in plugins {
                        let Some(arr) = installs.as_array() else {
                            continue;
                        };
                        for item in arr {
                            if let Some(install_path) =
                                item.get("installPath").and_then(Value::as_str)
                            {
                                add(
                                    PathBuf::from(install_path).join("skills"),
                                    format!("omp-marketplace:{plugin_key}"),
                                );
                            }
                        }
                    }
                }
            }
        }
    }

    roots
}

fn load_discovered_skill(
    root_dir: &Path,
    source: &str,
    is_workspace: bool,
    entry: &fs::DirEntry,
) -> Option<DiscoveredSkill> {
    let ft = entry.file_type().ok()?;
    if !ft.is_dir() && !ft.is_symlink() {
        return None;
    }
    let entry_name = entry.file_name().to_string_lossy().to_string();
    let skill_dir = root_dir.join(&entry_name);
    if is_workspace && !dmb_core::paths::inside(&skill_dir, root_dir) {
        return None;
    }
    let skill_md = skill_dir.join("SKILL.md");
    if is_workspace && !dmb_core::paths::inside(&skill_md, &skill_dir) {
        return None;
    }
    let Ok(skill_meta) = fs::metadata(&skill_md) else {
        return None;
    };
    if !skill_meta.is_file() {
        return None;
    }
    let meta = read_bounded_regular_file(&skill_md, MAX_SKILL_FILE_BYTES)
        .map(|txt| parse_frontmatter_summary(&txt))
        .unwrap_or_default();
    let skill_name = meta
        .get("name")
        .filter(|s| !s.is_empty())
        .cloned()
        .unwrap_or(entry_name);
    let description = meta.get("description").cloned().unwrap_or_default();
    Some(DiscoveredSkill {
        name: skill_name,
        source: source.to_string(),
        dir: skill_dir,
        description,
    })
}

pub fn discover_skills(cwd: Option<&Path>, env: &ServerEnv) -> BTreeMap<String, DiscoveredSkill> {
    let mut seen: BTreeMap<String, DiscoveredSkill> = BTreeMap::new();
    for (root_dir, source) in collect_skill_roots(cwd, env) {
        let is_workspace = source.starts_with("workspace-");
        let Ok(read_dir) = fs::read_dir(&root_dir) else {
            continue;
        };
        let mut entries: Vec<_> = read_dir.filter_map(Result::ok).collect();
        entries.sort_by_key(|e| e.file_name());
        for entry in entries {
            if let Some(skill) = load_discovered_skill(&root_dir, &source, is_workspace, &entry) {
                seen.entry(skill.name.clone()).or_insert(skill);
            }
        }
    }
    seen
}

fn has_windows_drive_prefix(s: &str) -> bool {
    let bytes = s.as_bytes();
    bytes.len() >= 2 && bytes[0].is_ascii_alphabetic() && bytes[1] == b':'
}

fn json_quote(s: &str) -> String {
    serde_json::to_string(s).unwrap_or_else(|_| format!("\"{s}\""))
}

pub fn resolve_skill_uri(uri: &str, cwd: Option<&Path>, env: &ServerEnv) -> SkillUriResult {
    let trimmed = uri.trim();
    if !trimmed
        .as_bytes()
        .get(..8)
        .is_some_and(|p| p.eq_ignore_ascii_case(b"skill://"))
    {
        return SkillUriResult::Error {
            error: format!(
                "Expected a skill://<name>[/<path>] URI, got {}.",
                json_quote(uri)
            ),
            available_skills: None,
        };
    }
    let rest = trimmed[8..].trim_start_matches('/');
    if rest.is_empty() {
        return SkillUriResult::Error {
            error: "Missing skill name in `skill://` URI.".to_string(),
            available_skills: None,
        };
    }

    let (skill_name, rel_subpath) = match rest.find('/') {
        None => (rest, "SKILL.md"),
        Some(idx) => {
            let sub = &rest[idx + 1..];
            (&rest[..idx], if sub.is_empty() { "SKILL.md" } else { sub })
        }
    };

    if skill_name.is_empty()
        || skill_name == "."
        || skill_name == ".."
        || skill_name.contains('/')
        || skill_name.contains('\\')
    {
        return SkillUriResult::Error {
            error: format!("Invalid skill name {}.", json_quote(skill_name)),
            available_skills: None,
        };
    }

    if Path::new(rel_subpath).is_absolute()
        || rel_subpath.starts_with('/')
        || rel_subpath.starts_with('\\')
        || has_windows_drive_prefix(rel_subpath)
    {
        return SkillUriResult::Error {
            error: "Skill subpath must be relative.".to_string(),
            available_skills: None,
        };
    }

    let skills = discover_skills(cwd, env);
    let Some(found) = skills.get(skill_name) else {
        let mut available: Vec<String> = skills.keys().cloned().collect();
        available.sort();
        return SkillUriResult::Error {
            error: format!("Skill {} not found.", json_quote(skill_name)),
            available_skills: Some(available),
        };
    };

    // Normalize both '/' and '\' separators when joining relative subpath so traversal
    // attempts using backslashes on Unix or mixed slashes on Windows are caught cleanly.
    let joined = {
        let mut p = found.dir.clone();
        for seg in rel_subpath.split(['/', '\\']) {
            if !seg.is_empty() {
                p.push(seg);
            }
        }
        dmb_core::paths::lexically_normalize(&p)
    };

    if !dmb_core::paths::inside(&joined, &found.dir) {
        return SkillUriResult::Error {
            error: format!("Refusing path traversal outside skill://{skill_name}."),
            available_skills: None,
        };
    }

    if !joined.exists() {
        return SkillUriResult::Error {
            error: format!(
                "Path {} does not exist in skill://{skill_name}.",
                json_quote(rel_subpath)
            ),
            available_skills: None,
        };
    }

    let Ok(meta) = fs::metadata(&joined) else {
        return SkillUriResult::Error {
            error: format!(
                "Path {} does not exist in skill://{skill_name}.",
                json_quote(rel_subpath)
            ),
            available_skills: None,
        };
    };

    let resolved_path = joined.to_string_lossy().to_string();

    if meta.is_dir() {
        let mut entries: Vec<String> = fs::read_dir(&joined)
            .map(|rd| {
                rd.filter_map(Result::ok)
                    .map(|e| e.file_name().to_string_lossy().to_string())
                    .collect()
            })
            .unwrap_or_default();
        entries.sort();
        let display_sub = if rel_subpath == "SKILL.md" {
            ""
        } else {
            rel_subpath
        };
        return SkillUriResult::Directory {
            uri: format!("skill://{skill_name}/{display_sub}"),
            source: found.source.clone(),
            resolved_path,
            entries,
        };
    }
    if !meta.is_file() {
        return SkillUriResult::Error {
            error: format!(
                "Path {} is not a regular file in skill://{skill_name}.",
                json_quote(rel_subpath)
            ),
            available_skills: None,
        };
    }

    match read_bounded_regular_file(&joined, MAX_SKILL_FILE_BYTES) {
        Ok(content) => SkillUriResult::File {
            uri: format!("skill://{skill_name}/{rel_subpath}"),
            source: found.source.clone(),
            resolved_path,
            content,
        },
        Err(err) => SkillUriResult::Error {
            error: format!("Failed to read skill://{skill_name}/{rel_subpath}: {err}"),
            available_skills: None,
        },
    }
}

fn json_truthy(val: Option<&Value>) -> bool {
    match val {
        None | Some(Value::Null) => false,
        Some(Value::Bool(b)) => *b,
        Some(Value::Number(n)) => n.as_f64().map(|x| x != 0.0 && !x.is_nan()).unwrap_or(false),
        Some(Value::String(s)) => !s.is_empty(),
        Some(Value::Array(_)) | Some(Value::Object(_)) => true,
    }
}

pub fn inspect_mcp_servers(cwd: Option<&Path>, env: &ServerEnv) -> Vec<McpServerSummary> {
    let agent = agent_dir(env);
    let mut candidates: Vec<(PathBuf, &str)> = Vec::new();
    if let Some(cwd_path) = cwd {
        if cwd_path.exists() {
            candidates.push((cwd_path.join(".omp").join("mcp.json"), "workspace-.omp"));
            candidates.push((cwd_path.join(".mcp.json"), "workspace-.mcp"));
            candidates.push((cwd_path.join("mcp.json"), "workspace-mcp"));
        }
    }
    candidates.push((agent.join("mcp.json"), "user-omp"));

    let mut servers = Vec::new();
    let mut seen = HashSet::new();

    for (file, scope) in candidates {
        if !file.exists() {
            continue;
        }
        let Ok(raw) = fs::read_to_string(&file) else {
            continue;
        };
        let Ok(parsed) = serde_json::from_str::<Value>(&raw) else {
            continue;
        };
        let map = parsed
            .get("mcpServers")
            .and_then(Value::as_object)
            .or_else(|| parsed.get("servers").and_then(Value::as_object));
        let Some(map) = map else {
            continue;
        };

        for (name, cfg) in map {
            if seen.contains(name) {
                continue;
            }
            let Some(cfg_obj) = cfg.as_object() else {
                continue;
            };
            seen.insert(name.clone());

            let transport = if cfg_obj.get("command").and_then(Value::as_str).is_some() {
                "stdio"
            } else if cfg_obj.get("url").and_then(Value::as_str).is_some()
                || cfg_obj.get("serverUrl").and_then(Value::as_str).is_some()
            {
                "http"
            } else {
                "unknown"
            };

            let env_keys: Vec<String> = cfg_obj
                .get("env")
                .and_then(Value::as_object)
                .map(|m| m.keys().cloned().collect())
                .unwrap_or_default();
            let header_keys: Vec<String> = cfg_obj
                .get("headers")
                .and_then(Value::as_object)
                .map(|m| m.keys().cloned().collect())
                .unwrap_or_default();

            // Never include secret env values, header values, args, or URL query tokens.
            servers.push(McpServerSummary {
                name: name.clone(),
                scope: scope.to_string(),
                transport: transport.to_string(),
                disabled: json_truthy(cfg_obj.get("disabled")),
                env_keys,
                header_keys,
            });
        }
    }
    servers
}

pub fn handle_omp_resolve(raw_args: &serde_json::Map<String, Value>, env: &ServerEnv) -> Value {
    let cwd = raw_args
        .get("cwd")
        .and_then(Value::as_str)
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(resolve_path_from_str);

    if let Some(uri) = raw_args
        .get("uri")
        .and_then(Value::as_str)
        .map(str::trim)
        .filter(|s| !s.is_empty())
    {
        return match resolve_skill_uri(uri, cwd.as_deref(), env) {
            SkillUriResult::Error {
                error,
                available_skills,
            } => {
                let mut obj = serde_json::Map::new();
                obj.insert("error".to_string(), Value::String(error));
                if let Some(skills) = available_skills {
                    obj.insert("availableSkills".to_string(), json!(skills));
                }
                let text = serde_json::to_string_pretty(&Value::Object(obj))
                    .unwrap_or_else(|_| "{}".to_string());
                json!({
                    "isError": true,
                    "content": [{ "type": "text", "text": text }],
                })
            }
            SkillUriResult::File { content, .. } => {
                json!({
                    "isError": false,
                    "content": [{ "type": "text", "text": content }],
                })
            }
            SkillUriResult::Directory {
                uri,
                source,
                resolved_path,
                entries,
            } => {
                let payload = json!({
                    "uri": uri,
                    "source": source,
                    "resolvedPath": resolved_path,
                    "entries": entries,
                });
                let text =
                    serde_json::to_string_pretty(&payload).unwrap_or_else(|_| "{}".to_string());
                json!({
                    "isError": false,
                    "content": [{ "type": "text", "text": text }],
                })
            }
        };
    }

    let skills_map = discover_skills(cwd.as_deref(), env);
    let mut skills_list: Vec<Value> = skills_map
        .values()
        .map(|s| {
            json!({
                "name": s.name,
                "source": s.source,
                "description": s.description,
            })
        })
        .collect();
    skills_list.sort_by(|a, b| {
        let an = a.get("name").and_then(Value::as_str).unwrap_or("");
        let bn = b.get("name").and_then(Value::as_str).unwrap_or("");
        an.cmp(bn)
    });

    let cli = inspect_omp_cli(env);
    let mcp_servers = inspect_mcp_servers(cwd.as_deref(), env);
    let summary = json!({
        "omp": {
            "available": cli.available,
            "executable": cli.executable,
            "version": cli.version,
        },
        "pluginRoot": env.plugin_root().to_string_lossy(),
        "skillsCount": skills_list.len(),
        "skills": skills_list,
        "mcpServers": mcp_servers,
    });

    let text = serde_json::to_string_pretty(&summary).unwrap_or_else(|_| "{}".to_string());
    json!({
        "isError": false,
        "content": [{ "type": "text", "text": text }],
    })
}
