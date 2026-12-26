use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

use chrono::{Datelike, NaiveDate, Utc};
use dmb_core::crypto::sha256_hex;
use dmb_core::paths::atomic_write_text;
use dmb_core::process::{run_cmd_full, which};
use dmb_core::walk::walk_files;
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

use crate::github_app::ghapp::html_escape;
use crate::pr_thread::FONT_HEX;

// ============================================================================
// Constants (parity with scripts/check.py, whitelabel.py, brandlib.py)
// ============================================================================

pub const MAX_LINE_BYTES: usize = 760;
pub const CORE_LINE_BYTES: usize = 600;
pub const RULES_WINDOW_BYTES: usize = 20_000;
pub const SKILL_BODY_MAX_BYTES: usize = 24_000;
pub const STALE_AFTER_DAYS: i64 = 120;

const LOCAL_ONLY_DIRS: &[&str] = &[
    ".git",
    ".scratch",
    ".worktrees",
    "__pycache__",
    ".venv",
    "node_modules",
    "target",
];

const WHITE_LABEL_EXEMPT: &[&str] = &[
    "trending",
    "evals/workflows",
    "docs/evidence",
    "docs/research/community-skills-review.md",
    "docs/research/popular-skills-gap-audit.md",
    "plugins/deepmodebot/skills/deepmodebot/assets/repo-references.json",
    "docs/research/youtube-learning/history-recovery.md",
    "native/crates/dmb-tools/src/dev_tools.rs",
    "native/crates/dmb-tools/src/workflow_inventory.rs",
    "native/crates/dmb-tools/data/repo-references.json",
];

const LIBRARY_SKILLS: &[&str] = &[
    "agent-harnesses",
    "app-automation-relay",
    "cloud-devsecops",
    "deep-learning",
    "domain-rules",
    "frontend-ui",
    "motion-graphics",
    "office-documents",
    "secrets-and-auth",
    "seo-and-geo",
    "software-architecture",
];

const UPSTREAM_ONLY: &[&str] = &[
    "docs/images/pr-19-thread.gif",
    "docs/images/rebrand-",
];
const IMMUTABLE_EVIDENCE: &str = "docs/evidence/";
pub const BUILD_MARK: &str = "brand/.whitelabel-build";
const BUILD_MARK_TEXT: &str =
    "Built by dmb whitelabel. A rebuild into this folder replaces everything in it except .git.\n";
const INSTALL_CAST: &str = "docs/images/install.cast";
const DEMO_ALT: &str = "Illustrated walk-through of a PR conversation: kickoff, conflict merge, review, answer, re-review, a three-verifier panel, and the merge gate.";
const DEMO_CAPTION: &str = "How a PR moves through the bots. Every turn is a comment in the PR thread, and only a panel pass merges it.";

const ROLE_SKY: &str = "#38bdf8";
const ROLE_AUTHOR: &str = "#f08a5d";
const ROLE_REVIEWER: &str = "#34d399";
const ROLE_AMBER: &str = "#fbbf24";
const ROLE_ROSE: &str = "#fb7185";
const ROLE_MERGED: &str = "#8957e5";

struct DevPatterns {
    banned: Regex,
    kebab: Regex,
    ref_link: Regex,
    anchor_link: Regex,
    readme_counts: Regex,
    slash_cmds: Regex,
    agy_activation: Regex,
    quoted_slash: Regex,
    as_of: Regex,
    slug_re: Regex,
    name_re: Regex,
    env_prefix_re: Regex,
    trigger_re: Regex,
    repo_re: Regex,
    hex_re: Regex,
    own_run_claim: Regex,
    ld_json: Regex,
    slug_id_re: Regex,
    json_obj_re: Regex,
}

fn dpats() -> &'static DevPatterns {
    static P: OnceLock<DevPatterns> = OnceLock::new();
    P.get_or_init(|| DevPatterns {
        banned: Regex::new(
            r"(?i)(?:^|[^a-z0-9])([pr]stack)(?:$|[^a-z0-9])|poteto|lauren\s+tan|cursor/plugins|pocock|ras\s*mic|cloud\s*x\s*berry|greptile|code\s*rabbit|james\s+clements",
        )
        .expect("valid regex"),
        kebab: Regex::new(r"^[a-z0-9]+(-[a-z0-9]+)*$").expect("valid regex"),
        ref_link: Regex::new(r"references/[\w\-/]+\.md").expect("valid regex"),
        anchor_link: Regex::new(r"[\w\-]+\.md#[\w\-]+").expect("valid regex"),
        readme_counts: Regex::new(r"(\d+) playbooks, (\d+) principles and (\d+) techniques")
            .expect("valid regex"),
        slash_cmds: Regex::new(r"(?s)const\s+SLASH_COMMANDS\s*=\s*\[(.*?)\];").expect("valid regex"),
        agy_activation: Regex::new(
            r#"(?s)activation:\s*Regex::new\(\s*r#?"[^"]*\(\?:deepmodebot:\)\?\(\?:([a-z0-9|-]+)\)"#,
        )
        .expect("valid regex"),
        quoted_slash: Regex::new(r#""(/[^"]+)""#).expect("valid regex"),
        as_of: Regex::new(r#"(?m)^\s+as-of:\s*"?(\d{4}-\d{2}-\d{2})"?\s*$"#).expect("valid regex"),
        slug_re: Regex::new(r"^[a-z0-9][a-z0-9-]{0,22}$").expect("valid regex"),
        name_re: Regex::new(r"^[a-z0-9][a-z0-9-]*$").expect("valid regex"),
        env_prefix_re: Regex::new(r"^[A-Z][A-Z0-9_]*$").expect("valid regex"),
        trigger_re: Regex::new(r"^[@/][a-z0-9][a-z0-9-]*$").expect("valid regex"),
        repo_re: Regex::new(r"^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$").expect("valid regex"),
        hex_re: Regex::new(r"^#[0-9a-fA-F]{6}$").expect("valid regex"),
        own_run_claim: Regex::new(
            r"pull/19\b|pr-19-thread|PR #19\b|PR 19\b|real run of|real terminal recording",
        )
        .expect("valid regex"),
        ld_json: Regex::new(r#"(?s)(<script type="application/ld\+json">.*?</script>)"#).expect("valid regex"),
        slug_id_re: Regex::new(r"^[a-z][a-z0-9-]*$").expect("valid regex"),
        json_obj_re: Regex::new(r"\{[^{}]*\}").expect("valid regex"),
    })
}

fn find_repo_root(arg: Option<&str>) -> PathBuf {
    if let Some(a) = arg {
        return dmb_core::paths::real_path(Path::new(a));
    }
    let cwd = std::env::current_dir().unwrap_or_else(|_| PathBuf::from("."));
    dmb_core::paths::find_git_root(&cwd).unwrap_or(cwd)
}

fn parse_frontmatter(text: &str) -> Option<BTreeMap<String, String>> {
    let norm = text.replace("\r\n", "\n");
    let rest = norm.strip_prefix("---\n")?;
    let end = rest.find("\n---\n")?;
    let fm = &rest[..end];
    let mut fields = BTreeMap::new();
    for line in fm.lines() {
        if !line.starts_with(' ') {
            if let Some((k, v)) = line.split_once(':') {
                fields.insert(
                    k.trim().to_string(),
                    v.trim().trim_matches('"').to_string(),
                );
            }
        }
    }
    Some(fields)
}

fn rel_posix(root: &Path, p: &Path) -> String {
    p.strip_prefix(root)
        .unwrap_or(p)
        .to_string_lossy()
        .replace('\\', "/")
}

// ============================================================================
// Part 1: `check` (full native parity with scripts/check.py)
// ============================================================================

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct CheckReport {
    pub ok: bool,
    pub root: String,
    pub problems: Vec<String>,
    pub notes: Vec<String>,
    pub fixed: Vec<String>,
}

pub fn run_repo_check(root: &Path, fix: bool) -> CheckReport {
    let mut problems: Vec<String> = Vec::new();
    let mut notes: Vec<String> = Vec::new();
    let mut fixed: Vec<String> = Vec::new();
    let p = dpats();

    // 1. Marketplaces
    let mut marketplace_versions: BTreeMap<String, Vec<(String, Option<String>)>> = BTreeMap::new();
    for rel_m in [
        ".omp-plugin/marketplace.json",
        ".claude-plugin/marketplace.json",
        ".agents/plugins/marketplace.json",
    ] {
        let mpath = root.join(rel_m);
        if !mpath.is_file() {
            continue;
        }
        let Ok(raw) = fs::read_to_string(&mpath) else {
            problems.push(format!("{rel_m}: unreadable"));
            continue;
        };
        let catalog: Value = match serde_json::from_str(&raw) {
            Ok(v) => v,
            Err(e) => {
                problems.push(format!("{rel_m}: {e}"));
                continue;
            }
        };
        let meta_ver = catalog
            .get("metadata")
            .and_then(|m| m.get("version"))
            .and_then(Value::as_str)
            .map(String::from);
        if let Some(plugins) = catalog.get("plugins").and_then(Value::as_array) {
            for plugin in plugins {
                let pname = plugin.get("name").and_then(Value::as_str);
                let src_path = match plugin.get("source") {
                    Some(Value::String(s)) => Some(s.as_str()),
                    Some(Value::Object(o)) => o.get("path").and_then(Value::as_str),
                    _ => None,
                };
                if let Some(sp) = src_path {
                    if !root.join(sp).is_dir() {
                        problems.push(format!(
                            "{rel_m}: plugin {} source {sp} is missing",
                            pname.unwrap_or("?")
                        ));
                    }
                }
                if rel_m.ends_with(".agents/plugins/marketplace.json") {
                    if plugin
                        .get("policy")
                        .and_then(|po| po.get("authentication"))
                        .and_then(Value::as_str)
                        == Some("NONE")
                    {
                        problems.push(format!(
                            "{rel_m}: policy.authentication 'NONE' is rejected by codex-cli"
                        ));
                    }
                }
                if let Some(pn) = pname {
                    let entry = marketplace_versions.entry(pn.to_string()).or_default();
                    if let Some(ref mv) = meta_ver {
                        entry.push((format!("{rel_m}#metadata.version"), Some(mv.clone())));
                    }
                    entry.push((
                        format!("{rel_m}#plugins[{pn}].version"),
                        plugin
                            .get("version")
                            .and_then(Value::as_str)
                            .map(String::from),
                    ));
                }
            }
        }
    }

    // 2. Plugin JSONs & hooks & MCP configs & version sync
    let plugins_dir = root.join("plugins");
    if plugins_dir.is_dir() {
        if let Ok(entries) = fs::read_dir(&plugins_dir) {
            let mut pdirs: Vec<PathBuf> = entries
                .flatten()
                .map(|e| e.path())
                .filter(|d| d.is_dir())
                .collect();
            pdirs.sort();
            for pdir in pdirs {
                let pname_dir = pdir
                    .file_name()
                    .and_then(|s| s.to_str())
                    .unwrap_or("")
                    .to_string();
                let mut versions = marketplace_versions
                    .get(&pname_dir)
                    .cloned()
                    .unwrap_or_default();

                for sub in [
                    ".claude-plugin/plugin.json",
                    ".antigravity-plugin/plugin.json",
                    ".codex-plugin/plugin.json",
                    "hooks/hooks.json",
                    "hooks.json",
                    "mcp_config.json",
                ] {
                    let jp = pdir.join(sub);
                    if !jp.is_file() {
                        continue;
                    }
                    let rel_j = rel_posix(root, &jp);
                    let data: Value = match fs::read_to_string(&jp)
                        .map_err(|e| e.to_string())
                        .and_then(|s| serde_json::from_str(&s).map_err(|e| e.to_string()))
                    {
                        Ok(v) => v,
                        Err(e) => {
                            problems.push(format!("{rel_j}: {e}"));
                            continue;
                        }
                    };
                    let Some(obj) = data.as_object() else {
                        problems.push(format!("{rel_j}: root must be a JSON object"));
                        continue;
                    };
                    if sub == "hooks.json" {
                        if !obj.values().all(Value::is_object) {
                            problems.push(format!("{rel_j}: each top-level hook entry must be an object"));
                        }
                    } else if sub == "mcp_config.json" {
                        if !obj.get("mcpServers").is_some_and(Value::is_object) {
                            problems.push(format!("{rel_j}: mcpServers must be an object"));
                        }
                    } else if sub.ends_with("plugin.json") {
                        versions.push((
                            rel_j.clone(),
                            obj.get("version").and_then(Value::as_str).map(String::from),
                        ));
                        if sub.starts_with(".antigravity-plugin") || sub.starts_with(".codex-plugin")
                        {
                            let nm = obj.get("name").and_then(Value::as_str).unwrap_or("");
                            if !p.kebab.is_match(nm) {
                                problems.push(format!("{rel_j}: invalid or missing kebab-case name {nm:?}"));
                            } else if nm != pname_dir {
                                problems.push(format!("{rel_j}: name {nm:?} does not match folder {pname_dir:?}"));
                            }
                            for k in ["description", "version"] {
                                if obj.get(k).and_then(Value::as_str).map(str::trim).unwrap_or("").is_empty() {
                                    problems.push(format!("{rel_j}: missing {k}"));
                                }
                            }
                            if let Some(logo) = obj.get("logo") {
                                if logo.as_str().map(|l| !pdir.join(l).is_file()).unwrap_or(true) {
                                    problems.push(format!("{rel_j}: logo {logo} does not exist"));
                                }
                            }
                        }
                    }
                }

                if !versions.is_empty() {
                    let distinct: BTreeSet<Option<&str>> =
                        versions.iter().map(|(_, v)| v.as_deref()).collect();
                    if distinct.contains(&None)
                        || distinct.contains(&Some(""))
                        || distinct.len() > 1
                    {
                        let detail = versions
                            .iter()
                            .map(|(s, v)| format!("{s}={v:?}"))
                            .collect::<Vec<_>>()
                            .join(", ");
                        problems.push(format!(
                            "plugins/{pname_dir}: version mismatch across manifests ({detail})"
                        ));
                    }
                }

                // Duplicate flat vs nested agents
                let agents_dir = pdir.join("agents");
                if agents_dir.is_dir() {
                    if let Ok(ae) = fs::read_dir(&agents_dir) {
                        for entry in ae.flatten() {
                            let ep = entry.path();
                            if ep.is_file() && ep.extension().and_then(|s| s.to_str()) == Some("md")
                            {
                                if let Some(stem) = ep.file_stem().and_then(|s| s.to_str()) {
                                    let nested = agents_dir.join(stem).join("agent.md");
                                    if nested.is_file() {
                                        problems.push(format!(
                                            "{} duplicates {}",
                                            rel_posix(root, &ep),
                                            rel_posix(root, &nested)
                                        ));
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    // 3. Collect all SKILL.md directories and check frontmatter + body size + dmb_gate_base::skill_check
    let mut skill_mds: Vec<PathBuf> = Vec::new();
    let all_files = walk_files(root, None, LOCAL_ONLY_DIRS);
    for f in &all_files {
        let rel = rel_posix(root, f);
        if f.file_name().and_then(|s| s.to_str()) == Some("SKILL.md")
            && (rel.starts_with("plugins/")
                || rel.starts_with(".omp/skills/")
                || rel.starts_with(".agents/skills/"))
        {
            skill_mds.push(f.clone());
        }
    }

    let sibling_names: HashSet<String> = skill_mds
        .iter()
        .filter_map(|p| {
            p.parent()
                .and_then(|d| d.file_name())
                .and_then(|s| s.to_str())
                .map(String::from)
        })
        .collect();

    for smd in &skill_mds {
        let rel = rel_posix(root, smd);
        let Ok(raw) = fs::read_to_string(smd) else {
            continue;
        };
        let norm = raw.replace("\r\n", "\n");
        let folder = smd
            .parent()
            .and_then(|d| d.file_name())
            .and_then(|s| s.to_str())
            .unwrap_or("");
        match parse_frontmatter(&norm) {
            None => problems.push(format!("{rel}: missing frontmatter")),
            Some(fields) => {
                let nm = fields.get("name").map(String::as_str).unwrap_or("");
                let desc = fields.get("description").map(String::as_str).unwrap_or("");
                if nm.is_empty() || desc.is_empty() {
                    problems.push(format!("{rel}: frontmatter needs name and description"));
                } else if nm != folder {
                    problems.push(format!("{rel}: name {nm:?} does not match folder {folder:?}"));
                }
            }
        }
        if rel.starts_with("plugins/") {
            let body_bytes = if let Some(rest) = norm.strip_prefix("---\n") {
                if let Some(end) = rest.find("\n---\n") {
                    rest[end + 5..].len()
                } else {
                    norm.len()
                }
            } else {
                norm.len()
            };
            if body_bytes > SKILL_BODY_MAX_BYTES {
                problems.push(format!(
                    "{rel}: body is {body_bytes} bytes (max {SKILL_BODY_MAX_BYTES} under Antigravity's 24 KB limit)"
                ));
            }
            if let Some(sdir) = smd.parent() {
                for issue in dmb_gate_base::skill_check::check_one_skill(sdir, &sibling_names) {
                    if !issue.contains("not installed here") {
                        problems.push(format!("skill-check: {issue}"));
                    }
                }
            }
        }
    }

    // 4. Markdown line lengths, broken references/*.md, anchor links, and banned names
    for f in &all_files {
        let rel = rel_posix(root, f);
        let fname = f.file_name().and_then(|s| s.to_str()).unwrap_or("");
        let is_legal = fname.to_ascii_uppercase().starts_with("LICENSE")
            || fname.to_ascii_uppercase().starts_with("NOTICE");
        let is_exempt = WHITE_LABEL_EXEMPT
            .iter()
            .any(|ex| rel == *ex || rel.starts_with(&format!("{ex}/")));

        if f.extension().and_then(|s| s.to_str()) == Some("md") {
            if let Ok(text) = fs::read_to_string(f) {
                for (idx, line) in text.lines().enumerate() {
                    if line.len() > MAX_LINE_BYTES {
                        problems.push(format!(
                            "{rel}:{}: line is {} bytes (max {MAX_LINE_BYTES})",
                            idx + 1,
                            line.len()
                        ));
                    }
                }
                // Find enclosing skill dir
                let mut skill_dir = None;
                let mut cur = f.parent();
                while let Some(d) = cur {
                    if d.join("SKILL.md").is_file() {
                        skill_dir = Some(d.to_path_buf());
                        break;
                    }
                    if d == root {
                        break;
                    }
                    cur = d.parent();
                }
                if let Some(sdir) = skill_dir {
                    let mut search_roots = vec![f.parent().expect("checked invariant").to_path_buf(), sdir.clone()];
                    let mut skill_parents = Vec::new();
                    if let Some(sp) = sdir.parent() {
                        skill_parents.push(sp.to_path_buf());
                    }
                    let plugin_skills = root.join("plugins/deepmodebot/skills");
                    if plugin_skills.is_dir() {
                        skill_parents.push(plugin_skills);
                    }
                    for sp in skill_parents {
                        if let Ok(rd) = fs::read_dir(&sp) {
                            for e in rd.flatten() {
                                if e.path().join("SKILL.md").is_file() {
                                    search_roots.push(e.path());
                                }
                            }
                        }
                    }
                    for m in p.ref_link.find_iter(&text) {
                        let link = m.as_str();
                        if !search_roots.iter().any(|r| r.join(link).is_file()) {
                            problems.push(format!("{rel}: broken link {link}"));
                        }
                    }
                    for m in p.anchor_link.find_iter(&text) {
                        problems.push(format!(
                            "{rel}: anchor link {} (omp can't read anchors; link the file)",
                            m.as_str()
                        ));
                    }
                }
            }
        }

        if !is_legal && !is_exempt {
            if p.banned.is_match(&rel) {
                problems.push(format!("{rel}: banned name in path"));
            }
            if let Ok(bytes) = fs::read(f) {
                if !bytes.iter().take(4096).any(|&b| b == 0) {
                    let text = String::from_utf8_lossy(&bytes);
                    for (idx, line) in text.lines().enumerate() {
                        if let Some(m) = p.banned.find(line) {
                            problems.push(format!(
                                "{rel}:{}: banned name {:?}",
                                idx + 1,
                                m.as_str().trim()
                            ));
                        }
                    }
                }
            }
        }
    }

    // 5. Core deepmodebot skill invariants
    let skill_root = root.join("plugins/deepmodebot/skills/deepmodebot");
    if skill_root.is_dir() {
        let count_md = |sub: &str| -> usize {
            fs::read_dir(skill_root.join("references").join(sub))
                .ok()
                .map(|rd| {
                    rd.flatten()
                        .filter(|e| e.path().extension().and_then(|s| s.to_str()) == Some("md"))
                        .count()
                })
                .unwrap_or(0)
        };
        let actual = (
            count_md("playbooks"),
            count_md("principles"),
            count_md("techniques"),
        );
        if let Ok(readme) = fs::read_to_string(root.join("README.md")) {
            let matched = p.readme_counts.captures(&readme).and_then(|c| {
                Some((
                    c[1].parse::<usize>().ok()?,
                    c[2].parse::<usize>().ok()?,
                    c[3].parse::<usize>().ok()?,
                ))
            });
            if matched != Some(actual) {
                problems.push(format!(
                    "README.md: says {matched:?} playbooks, principles, techniques; folders hold {actual:?}"
                ));
            }
        }

        for kind in ["playbooks", "techniques"] {
            if let Ok(rd) = fs::read_dir(skill_root.join("references").join(kind)) {
                for e in rd.flatten() {
                    let mp = e.path();
                    if mp.extension().and_then(|s| s.to_str()) == Some("md") {
                        if let Ok(txt) = fs::read_to_string(&mp) {
                            if !txt.contains("Done when") {
                                problems.push(format!(
                                    "{}: no 'Done when' completion criterion",
                                    rel_posix(root, &mp)
                                ));
                            }
                        }
                    }
                }
            }
        }

        let catalog_p = skill_root.join("references/catalog.md");
        if !catalog_p.is_file() {
            problems.push(format!("{}: missing catalog.md", rel_posix(root, &catalog_p)));
        } else if let Ok(cat_text) = fs::read_to_string(&catalog_p) {
            for kind in ["playbooks", "principles", "techniques"] {
                if let Ok(rd) = fs::read_dir(skill_root.join("references").join(kind)) {
                    for e in rd.flatten() {
                        let mp = e.path();
                        if mp.extension().and_then(|s| s.to_str()) == Some("md") {
                            let name = mp.file_name().and_then(|s| s.to_str()).unwrap_or("");
                            let stem = mp.file_stem().and_then(|s| s.to_str()).unwrap_or("");
                            if !cat_text.contains(name) && !cat_text.contains(&format!("`{stem}`")) {
                                problems.push(format!(
                                    "{}: missing entry for {kind}/{name}",
                                    rel_posix(root, &catalog_p)
                                ));
                            }
                        }
                    }
                }
            }
        }

        // Rules window check
        if let Ok(main_skill) = fs::read_to_string(skill_root.join("SKILL.md")) {
            let norm = main_skill.replace("\r\n", "\n");
            match norm.find("\n## Routes\n") {
                Some(idx) if idx <= RULES_WINDOW_BYTES => {}
                other => problems.push(format!(
                    "plugins/deepmodebot/skills/deepmodebot/SKILL.md: '## Routes' starts at byte {other:?}; rules before it must fit in {RULES_WINDOW_BYTES} bytes"
                )),
            }
        }

        // native/crates/dmb-hooks/src/agy.rs slash-command parity check
        let plugin_root = root.join("plugins/deepmodebot");
        let agy_guard_rs = root.join("native/crates/dmb-hooks/src/agy.rs");
        if agy_guard_rs.is_file() {
            if let Ok(gtext) = fs::read_to_string(&agy_guard_rs) {
                let mut guard_cmds: HashSet<String> = p
                    .agy_activation
                    .captures(&gtext)
                    .map(|c| {
                        c[1].split('|')
                            .map(str::trim)
                            .filter(|s| !s.is_empty())
                            .map(|s| format!("/{s}"))
                            .collect()
                    })
                    .unwrap_or_default();
                if guard_cmds.is_empty() {
                    if let Some(c) = p.slash_cmds.captures(&gtext) {
                        guard_cmds = p
                            .quoted_slash
                            .captures_iter(&c[1])
                            .map(|qc| qc[1].to_string())
                            .collect();
                    }
                }
                if let Ok(rd) = fs::read_dir(plugin_root.join("commands")) {
                    for e in rd.flatten() {
                        let cp = e.path();
                        if cp.extension().and_then(|s| s.to_str()) == Some("md") {
                            let stem = cp.file_stem().and_then(|s| s.to_str()).unwrap_or("");
                            let tok = format!("/{stem}");
                            if !guard_cmds.contains(&tok) {
                                problems.push(format!(
                                    "{}: activation slash commands missing {tok:?}",
                                    rel_posix(root, &agy_guard_rs)
                                ));
                            }
                        }
                    }
                }
            }
        } else if plugin_root.join("commands").is_dir() && root.join("native").is_dir() {
            problems.push(format!(
                "{}: missing Antigravity hook guard for slash-command parity check",
                rel_posix(root, &agy_guard_rs)
            ));
        }

        // Library skills as-of date check
        let today = Utc::now().date_naive();
        for name in LIBRARY_SKILLS {
            let lp = root.join("plugins/deepmodebot/skills").join(name).join("SKILL.md");
            if let Ok(txt) = fs::read_to_string(&lp) {
                let head = txt.split("\n---\n").next().unwrap_or("");
                match p.as_of.captures(head) {
                    None => problems.push(format!(
                        "plugins/deepmodebot/skills/{name}/SKILL.md: frontmatter needs metadata.as-of: YYYY-MM-DD"
                    )),
                    Some(c) => {
                        if let Ok(d) = NaiveDate::parse_from_str(&c[1], "%Y-%m-%d") {
                            if (today - d).num_days() > STALE_AFTER_DAYS {
                                notes.push(format!(
                                    "{name} facts are as of {}, over {STALE_AFTER_DAYS} days old",
                                    &c[1]
                                ));
                            }
                        }
                    }
                }
            }
        }
    }

    // 6. docs/llms-full.txt embedded source freshness
    let llms_p = root.join("docs/llms-full.txt");
    if llms_p.is_file() {
        if let Ok(raw) = fs::read_to_string(&llms_p) {
            let norm = raw.replace("\r\n", "\n");
            let brand_repo = fs::read_to_string(root.join("brand/brand.json"))
                .ok()
                .and_then(|s| serde_json::from_str::<Value>(&s).ok())
                .and_then(|v| v.get("repo").and_then(Value::as_str).map(str::to_string))
                .map(|r| r.trim().trim_matches('/').to_string())
                .filter(|r| !r.is_empty());
            let blob_base = format!(
                "https://github.com/{}/blob/main/",
                brand_repo.as_deref().unwrap_or("TimothyVang/deepmodebot")
            );
            let split_re = Regex::new(r"\n\n---\n\nSource: (\S+)\n\n").expect("valid regex");
            let mut urls = Vec::new();
            let mut first_end = None;
            for caps in split_re.captures_iter(&norm) {
                if first_end.is_none() {
                    first_end = caps.get(0).map(|m| m.start());
                }
                urls.push(caps[1].to_string());
            }
            if let Some(head_end) = first_end {
                let mut fresh = norm[..head_end].to_string();
                let mut all_found = true;
                for url in &urls {
                    if let Some(rel) = url.strip_prefix(&blob_base) {
                        if let Ok(src_txt) = fs::read_to_string(root.join(rel)) {
                            let src_trimmed = src_txt.replace("\r\n", "\n").trim().to_string();
                            fresh.push_str(&format!(
                                "\n\n---\n\nSource: {url}\n\n{src_trimmed}\n"
                            ));
                        } else {
                            all_found = false;
                            problems.push(format!(
                                "docs/llms-full.txt: embedded source file missing: {rel}"
                            ));
                        }
                    } else {
                        all_found = false;
                        problems.push(format!(
                            "docs/llms-full.txt: Source URL does not match expected repo base {blob_base}: {url}"
                        ));
                    }
                }
                if all_found && fresh != norm {
                    if fix {
                        if atomic_write_text(&llms_p, &fresh).is_ok() {
                            fixed.push("docs/llms-full.txt".to_string());
                        }
                    } else {
                        problems.push(
                            "docs/llms-full.txt: embedded files are stale; run `dmb check --fix`"
                                .to_string(),
                        );
                    }
                }
            }
        }
    }

    // 7. Verify AGENTS.md / CLAUDE.md / .omp/RULES.md silently (never pollute --json stdout)
    if root.join("AGENTS.md").is_file() {
        let agent_issues = check_agents_blocks_silent(root);
        if !agent_issues.is_empty() {
            notes.push(format!(
                "AGENTS.md generated block may need refresh (`dmb gate agents build`): {}",
                agent_issues.join("; ")
            ));
        }
    }
    CheckReport {
        ok: problems.is_empty(),
        root: root.to_string_lossy().into_owned(),
        problems,
        notes,
        fixed,
    }
}

fn check_agents_blocks_silent(root: &Path) -> Vec<String> {
    let mut issues = Vec::new();
    match fs::read_to_string(root.join("AGENTS.md")) {
        Ok(txt) => {
            let lines = txt.lines().count();
            if lines > 200 {
                issues.push(format!("AGENTS.md has {lines} lines (> 200 budget)"));
            }
            if !txt.contains("<!-- deepmodebot:begin") || !txt.contains("<!-- deepmodebot:end -->") {
                issues.push("AGENTS.md missing managed deepmodebot block markers".to_string());
            }
        }
        Err(_) => issues.push("AGENTS.md is missing".to_string()),
    }
    match fs::read_to_string(root.join("CLAUDE.md")) {
        Ok(txt) => {
            if !txt.lines().any(|l| l.trim() == "@AGENTS.md") {
                issues.push("CLAUDE.md does not import @AGENTS.md".to_string());
            }
        }
        Err(_) => issues.push("CLAUDE.md is missing".to_string()),
    }
    match fs::read_to_string(root.join(".omp/RULES.md")) {
        Ok(txt) => {
            let lines = txt.lines().count();
            if lines > 120 {
                issues.push(format!(".omp/RULES.md has {lines} lines (> 120 budget)"));
            }
            if !txt.contains("<!-- deepmodebot:begin") || !txt.contains("<!-- deepmodebot:end -->") {
                issues.push(".omp/RULES.md missing managed deepmodebot block markers".to_string());
            }
        }
        Err(_) => issues.push(".omp/RULES.md is missing".to_string()),
    }
    issues
}

pub fn run_check(args: &[String]) -> ExitCode {
    let mut root_arg: Option<String> = None;
    let mut fix = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "-h" | "--help" => {
                println!("Usage: dmb check [--root DIR] [--fix] [--json]");
                return ExitCode::SUCCESS;
            }
            "--root" if i + 1 < args.len() => {
                root_arg = Some(args[i + 1].clone());
                i += 2;
            }
            "--fix" => {
                fix = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            other => {
                eprintln!("check: unknown option or missing value {other}");
                return ExitCode::from(2);
            }
        }
    }
    if root_arg.as_deref().is_some_and(|s| s.is_empty() || s.starts_with('-')) {
        eprintln!("check: --root requires a directory");
        return ExitCode::from(2);
    }
    let root = find_repo_root(root_arg.as_deref());
    let report = run_repo_check(&root, fix);
    if as_json {
        println!("{}", dmb_core::json::to_pretty(&report));
    } else {
        for f in &report.fixed {
            println!("fixed: {f}");
        }
        for n in &report.notes {
            println!("note: {n}");
        }
        if report.problems.is_empty() {
            println!("OK");
        } else {
            for pr in &report.problems {
                println!("{pr}");
            }
        }
    }
    if report.ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::FAILURE
    }
}

// ============================================================================
// Part 2: `eval-routing` (full parity with scripts/eval_routing.py)
// ============================================================================

const ROUTING_PROMPT: &str = "You are routing a request with the deepmodebot skill below. Do not do the work.
Answer which route the skill picks and what size it gives the work.

<skill file=\"SKILL.md\">
{skill}
</skill>

Repo context: {context}

Request: /deep {request}

Reply with one JSON line and nothing else: {\"route\": \"<name>\", \"size\": \"<S|M|L|none>\"}
- route: the name the first matching row of the Routes table names first.
  For a playbook, its file name without `.md` (for example `bug-fix`).
  For a technique, its name (for example `pr-review`). For a sibling skill, its name (for example `contribute`).
  When the Routes table sends you to the Playbooks table, the matching playbook's file name.
- size: S, M or L from the Size table, or none for read-only and discovery work (a review, an investigation, a question, a tournament, or grill).
";

pub fn normalize_route(value: &str) -> String {
    let mut r = value
        .trim()
        .trim_matches(|c| c == '`' || c == '*')
        .to_ascii_lowercase();
    if let Some(rest) = r.strip_prefix("skill://") {
        r = rest.to_string();
    }
    if let Some((_, tail)) = r.rsplit_once('/') {
        r = tail.to_string();
    }
    if let Some(stem) = r.strip_suffix(".md") {
        r = stem.to_string();
    }
    r.replace(' ', "-")
}

pub fn normalize_size(value: Option<&str>) -> String {
    let s = value
        .unwrap_or("none")
        .trim()
        .trim_matches(|c| c == '`' || c == '*');
    let up = s.to_ascii_uppercase();
    if matches!(up.as_str(), "S" | "M" | "L") {
        up
    } else {
        s.to_ascii_lowercase()
    }
}

pub fn parse_routing_answer(text: &str) -> Option<(String, String)> {
    let matches: Vec<&str> = dpats()
        .json_obj_re
        .find_iter(text)
        .map(|m| m.as_str())
        .collect();
    for blob in matches.into_iter().rev() {
        if let Ok(val) = serde_json::from_str::<Value>(blob) {
            if let Some(route) = val.get("route").and_then(Value::as_str) {
                let size = val.get("size").and_then(Value::as_str);
                return Some((normalize_route(route), normalize_size(size)));
            }
        }
    }
    None
}

pub fn parse_omp_json_events(stdout: &str) -> (String, Option<String>, f64) {
    let mut text = String::new();
    let mut model = None;
    let mut cost = 0.0f64;
    for line in stdout.lines() {
        let Ok(ev) = serde_json::from_str::<Value>(line) else {
            continue;
        };
        if ev.get("type").and_then(Value::as_str) != Some("message_end") {
            continue;
        }
        let Some(msg) = ev.get("message") else {
            continue;
        };
        if msg.get("role").and_then(Value::as_str) != Some("assistant") {
            continue;
        }
        if let (Some(prov), Some(m)) = (
            msg.get("provider").and_then(Value::as_str),
            msg.get("model").and_then(Value::as_str),
        ) {
            model = Some(format!("{prov}/{m}"));
        }
        cost += msg
            .pointer("/usage/cost/total")
            .and_then(Value::as_f64)
            .unwrap_or(0.0);
        if let Some(parts) = msg.get("content").and_then(Value::as_array) {
            text = parts
                .iter()
                .filter(|p| p.get("type").and_then(Value::as_str) == Some("text"))
                .filter_map(|p| p.get("text").and_then(Value::as_str))
                .collect();
        }
    }
    (text, model, (cost * 1_000_000.0).round() / 1_000_000.0)
}

pub fn build_routing_prompt(skill_text: &str, default_context: &str, case: &Value) -> String {
    let ctx = case
        .get("context")
        .and_then(Value::as_str)
        .unwrap_or(default_context);
    let req = case.get("request").and_then(Value::as_str).unwrap_or("");
    ROUTING_PROMPT
        .replace("{skill}", skill_text.trim())
        .replace("{context}", ctx)
        .replace("{request}", req)
}

pub fn run_eval_routing(args: &[String]) -> ExitCode {
    let root = find_repo_root(None);
    let mut skill_path = root.join("plugins/deepmodebot/skills/deepmodebot/SKILL.md");
    let mut cases_path = root.join("evals/routing/cases.json");
    let mut only: Vec<String> = Vec::new();
    let mut dry_run = false;
    let mut predictions_file: Option<String> = None;
    let mut out_file: Option<String> = None;
    let mut as_json = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "-h" | "--help" => {
                println!(
                    "Usage: dmb eval-routing [SKILL.md] [--cases evals/routing/cases.json] [--only ID ...] [--dry-run] [--predictions FILE] [--out FILE] [--json]"
                );
                return ExitCode::SUCCESS;
            }
            "--cases" if i + 1 < args.len() => {
                cases_path = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--only" if i + 1 < args.len() => {
                only.push(args[i + 1].clone());
                i += 2;
            }
            "--dry-run" => {
                dry_run = true;
                i += 1;
            }
            "--predictions" if i + 1 < args.len() => {
                predictions_file = Some(args[i + 1].clone());
                i += 2;
            }
            "--out" if i + 1 < args.len() => {
                out_file = Some(args[i + 1].clone());
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            s if !s.starts_with('-') => {
                skill_path = PathBuf::from(s);
                i += 1;
            }
            _ => i += 1,
        }
    }

    let skill_bytes = match fs::read(&skill_path) {
        Ok(b) => b,
        Err(e) => {
            eprintln!("eval-routing: cannot read {}: {e}", skill_path.display());
            return ExitCode::FAILURE;
        }
    };
    let skill_text = String::from_utf8_lossy(&skill_bytes);
    let spec: Value = match fs::read_to_string(&cases_path)
        .map_err(|e| e.to_string())
        .and_then(|s| serde_json::from_str(&s).map_err(|e| e.to_string()))
    {
        Ok(v) => v,
        Err(e) => {
            eprintln!("eval-routing: cannot read cases {}: {e}", cases_path.display());
            return ExitCode::FAILURE;
        }
    };
    let default_ctx = spec.get("context").and_then(Value::as_str).unwrap_or("");
    let all_cases = spec
        .get("cases")
        .and_then(Value::as_array)
        .cloned()
        .unwrap_or_default();
    let cases: Vec<Value> = if only.is_empty() {
        all_cases
    } else {
        all_cases
            .into_iter()
            .filter(|c| {
                c.get("id")
                    .and_then(Value::as_str)
                    .is_some_and(|id| only.iter().any(|o| o == id))
            })
            .collect()
    };

    for c in &cases {
        let sz = c.get("size").and_then(Value::as_str).unwrap_or("");
        if !matches!(sz, "S" | "M" | "L" | "none") {
            eprintln!(
                "eval-routing: case {:?} has invalid size {sz:?}",
                c.get("id")
            );
            return ExitCode::FAILURE;
        }
    }

    if dry_run || predictions_file.is_none() {
        if as_json {
            let prompts: Vec<Value> = cases
                .iter()
                .map(|c| {
                    json!({
                        "id": c.get("id"),
                        "expected": {"route": c.get("route"), "size": c.get("size")},
                        "prompt": build_routing_prompt(&skill_text, default_ctx, c),
                    })
                })
                .collect();
            println!(
                "{}",
                dmb_core::json::to_pretty(&json!({
                    "skill_sha256": sha256_hex(&skill_bytes),
                    "cases": prompts.len(),
                    "prompts": prompts,
                }))
            );
        } else {
            for c in &cases {
                println!(
                    "===== {} (expect {} {}) =====",
                    c.get("id").and_then(Value::as_str).unwrap_or(""),
                    c.get("route").and_then(Value::as_str).unwrap_or(""),
                    c.get("size").and_then(Value::as_str).unwrap_or(""),
                );
                println!("{}", build_routing_prompt(&skill_text, default_ctx, c));
            }
        }
        return ExitCode::SUCCESS;
    }

    let preds: BTreeMap<String, Value> = match fs::read_to_string(predictions_file.as_ref().expect("checked invariant"))
        .map_err(|e| e.to_string())
        .and_then(|s| serde_json::from_str(&s).map_err(|e| e.to_string()))
    {
        Ok(v) => v,
        Err(e) => {
            eprintln!("eval-routing: invalid predictions JSON: {e}");
            return ExitCode::FAILURE;
        }
    };

    let mut results = Vec::new();
    let mut route_ok_count = 0usize;
    let mut size_ok_count = 0usize;
    let mut both_ok_count = 0usize;

    for c in &cases {
        let id = c.get("id").and_then(Value::as_str).unwrap_or("").to_string();
        let exp_route = c.get("route").and_then(Value::as_str).unwrap_or("");
        let exp_size = c.get("size").and_then(Value::as_str).unwrap_or("");
        let got = preds.get(&id).and_then(|v| {
            if let Some(s) = v.as_str() {
                parse_routing_answer(s)
            } else if let Some(r) = v.get("route").and_then(Value::as_str) {
                Some((
                    normalize_route(r),
                    normalize_size(v.get("size").and_then(Value::as_str)),
                ))
            } else {
                None
            }
        });
        let (r_ok, s_ok) = match &got {
            Some((r, s)) => (r == exp_route, s == exp_size),
            None => (false, false),
        };
        if r_ok {
            route_ok_count += 1;
        }
        if s_ok {
            size_ok_count += 1;
        }
        if r_ok && s_ok {
            both_ok_count += 1;
        }
        results.push(json!({
            "id": id,
            "expected": {"route": exp_route, "size": exp_size},
            "answer": got.as_ref().map(|(r, s)| json!({"route": r, "size": s})),
            "route_ok": r_ok,
            "size_ok": s_ok,
        }));
    }

    let report = json!({
        "date": Utc::now().date_naive().format("%Y-%m-%d").to_string(),
        "skill_sha256": sha256_hex(&skill_bytes),
        "scores": {
            "cases": cases.len(),
            "route": route_ok_count,
            "size": size_ok_count,
            "both": both_ok_count,
        },
        "results": results,
    });
    if let Some(ref op) = out_file {
        let _ = atomic_write_text(Path::new(op), &format!("{}\n", dmb_core::json::to_pretty(&report)));
    }
    if as_json {
        println!("{}", dmb_core::json::to_pretty(&report));
    } else {
        println!(
            "route {route_ok_count}/{}  size {size_ok_count}/{}  both {both_ok_count}/{}",
            cases.len(),
            cases.len(),
            cases.len()
        );
    }
    ExitCode::SUCCESS
}

// ============================================================================
// Part 3: BrandSpec, Rebrand engine & `whitelabel`
// ============================================================================

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct BrandAuthor {
    pub name: String,
    pub url: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct BrandColors {
    pub primary: String,
    pub accent: String,
    pub background: String,
    pub surface: String,
    pub text: String,
    pub muted: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct BrandSpec {
    pub name: String,
    #[serde(rename = "displayName")]
    pub display_name: String,
    pub slug: String,
    #[serde(rename = "commandName")]
    pub command_name: String,
    #[serde(rename = "mainSkillName")]
    pub main_skill_name: String,
    #[serde(rename = "stackSkillName")]
    pub stack_skill_name: String,
    #[serde(rename = "envPrefix")]
    pub env_prefix: String,
    #[serde(rename = "botTrigger")]
    pub bot_trigger: String,
    pub tagline: String,
    pub description: String,
    pub author: BrandAuthor,
    pub homepage: String,
    pub repo: String,
    #[serde(rename = "supportUrl")]
    pub support_url: String,
    pub colors: BrandColors,
    pub logo: String,
    pub favicon: String,
    #[serde(skip)]
    pub owner: String,
    #[serde(skip)]
    pub logo_path: PathBuf,
    #[serde(skip)]
    pub favicon_path: PathBuf,
}

pub fn load_brand_spec(path: &Path) -> Result<BrandSpec, String> {
    let abs = dmb_core::paths::real_path(path);
    let raw = fs::read_to_string(&abs)
        .map_err(|e| format!("{}: {e}", abs.display()))?;
    let mut b: BrandSpec = serde_json::from_str(&raw)
        .map_err(|e| format!("{}: {e}", abs.display()))?;
    let p = dpats();

    if !p.slug_re.is_match(&b.slug) {
        return Err(format!(
            "slug {:?}: use 1-23 lowercase letters, digits or hyphens",
            b.slug
        ));
    }
    for (k, v) in [
        ("commandName", &b.command_name),
        ("mainSkillName", &b.main_skill_name),
        ("stackSkillName", &b.stack_skill_name),
    ] {
        if !p.name_re.is_match(v) {
            return Err(format!("{k} {v:?}: use lowercase letters, digits or hyphens"));
        }
    }
    if !p.env_prefix_re.is_match(&b.env_prefix) {
        return Err(format!(
            "envPrefix {:?}: use uppercase letters, digits or underscores",
            b.env_prefix
        ));
    }
    if !p.trigger_re.is_match(&b.bot_trigger) {
        return Err(format!(
            "botTrigger {:?}: a mention or slash command, like @acme-review or /acme-review",
            b.bot_trigger
        ));
    }
    if !p.repo_re.is_match(&b.repo) {
        return Err(format!("repo {:?}: use owner/name", b.repo));
    }
    if b.author.name.trim().is_empty() || b.author.url.trim().is_empty() {
        return Err("author: an object with name and url".into());
    }
    for (k, v) in [("homepage", &b.homepage), ("supportUrl", &b.support_url)] {
        if !v.starts_with("http://") && !v.starts_with("https://") {
            return Err(format!("{k} {v:?}: a full http(s) URL"));
        }
    }
    for (k, v) in [
        ("primary", &b.colors.primary),
        ("accent", &b.colors.accent),
        ("background", &b.colors.background),
        ("surface", &b.colors.surface),
        ("text", &b.colors.text),
        ("muted", &b.colors.muted),
    ] {
        if !p.hex_re.is_match(v) {
            return Err(format!("colors.{k}: a #rrggbb color"));
        }
    }

    let (owner, repo_name) = b.repo.split_once('/').expect("checked invariant");
    let hp_trim = b.homepage.trim_end_matches('/');
    let auth_url_trim = b.author.url.trim_end_matches('/');
    for (k, val, max_b) in [
        ("name", b.name.as_str(), 60usize),
        ("displayName", b.display_name.as_str(), 60),
        ("commandName", b.command_name.as_str(), 64),
        ("mainSkillName", b.main_skill_name.as_str(), 64),
        ("stackSkillName", b.stack_skill_name.as_str(), 64),
        ("envPrefix", b.env_prefix.as_str(), 40),
        ("botTrigger", b.bot_trigger.as_str(), 40),
        ("homepage", hp_trim, 200),
        ("supportUrl", b.support_url.as_str(), 200),
        ("author name", b.author.name.as_str(), 100),
        ("author url", auth_url_trim, 200),
        ("repo owner", owner, 39),
        ("repo name", repo_name, 100),
    ] {
        if val.len() > max_b {
            return Err(format!("{k} {val:?}: at most {max_b} bytes"));
        }
    }

    b.homepage = format!("{hp_trim}/");
    b.author.url = auth_url_trim.to_string();
    b.owner = owner.to_string();
    let dir = abs.parent().unwrap_or(Path::new("."));
    b.logo_path = dir.join(&b.logo);
    b.favicon_path = dir.join(&b.favicon);
    if !b.logo_path.is_file() {
        return Err(format!("logo: {} not found", b.logo_path.display()));
    }
    if !b.favicon_path.is_file() {
        return Err(format!("favicon: {} not found", b.favicon_path.display()));
    }
    Ok(b)
}

pub fn brand_to_json(b: &BrandSpec) -> Value {
    json!({
        "name": b.name,
        "displayName": b.display_name,
        "slug": b.slug,
        "commandName": b.command_name,
        "mainSkillName": b.main_skill_name,
        "stackSkillName": b.stack_skill_name,
        "envPrefix": b.env_prefix,
        "botTrigger": b.bot_trigger,
        "tagline": b.tagline,
        "description": b.description,
        "author": {"name": b.author.name, "url": b.author.url},
        "homepage": b.homepage,
        "repo": b.repo,
        "supportUrl": b.support_url,
        "colors": b.colors,
        "logo": "logo.svg",
        "favicon": "favicon.svg",
    })
}

#[derive(Clone, Copy)]
enum Boundary {
    Any,
    NotAlnum,
    NotWordDash,
    NotWordSlashDash,
    NotWordDotTildeSlashDash,
    NotWordDotTildeSlashColonDash,
    NotWordDotDash,
    NotWordColonDash,
    NotWordColonSlashDash,
    NotWord,
    LineStart,
    LineEnd,
    ProseBefore,
    ProseAfter,
    IdentBefore,
    IdentAfter,
}

fn is_word_ch(c: char) -> bool {
    c.is_ascii_alphanumeric() || c == '_'
}

impl Boundary {
    fn check_before(self, text: &str, pos: usize) -> bool {
        let prev = text[..pos].chars().next_back();
        match self {
            Boundary::Any => true,
            Boundary::NotAlnum => !prev.is_some_and(|c| c.is_ascii_alphanumeric()),
            Boundary::NotWordDotTildeSlashDash => {
                !prev.is_some_and(|c| is_word_ch(c) || matches!(c, '.' | '~' | '/' | '-'))
            }
            Boundary::NotWordDotTildeSlashColonDash => {
                !prev.is_some_and(|c| is_word_ch(c) || matches!(c, '.' | '~' | '/' | ':' | '-'))
            }
            Boundary::NotWordDotDash => {
                !prev.is_some_and(|c| is_word_ch(c) || matches!(c, '.' | '-'))
            }
            Boundary::LineStart => prev.is_none() || prev == Some('\n'),
            Boundary::ProseBefore => {
                prev.is_none()
                    || prev.is_some_and(|c| c.is_whitespace() || matches!(c, '(' | '*' | '>' | '|' | '"'))
            }
            Boundary::IdentBefore => {
                prev == Some('_')
                    && text[..pos.saturating_sub(1)]
                        .chars()
                        .next_back()
                        .is_some_and(|c| c.is_ascii_alphanumeric())
            }
            _ => true,
        }
    }

    fn check_after(self, text: &str, end: usize) -> bool {
        let next = text[end..].chars().next();
        match self {
            Boundary::Any => true,
            Boundary::NotAlnum => !next.is_some_and(|c| c.is_ascii_alphanumeric()),
            Boundary::NotWordDash => !next.is_some_and(|c| is_word_ch(c) || c == '-'),
            Boundary::NotWordSlashDash => {
                !next.is_some_and(|c| is_word_ch(c) || c == '/' || c == '-')
            }
            Boundary::NotWordColonDash => {
                !next.is_some_and(|c| is_word_ch(c) || c == ':' || c == '-')
            }
            Boundary::NotWordColonSlashDash => {
                !next.is_some_and(|c| is_word_ch(c) || matches!(c, ':' | '/' | '-'))
            }
            Boundary::NotWord => !next.is_some_and(is_word_ch),
            Boundary::LineEnd => {
                next.is_none() || next == Some('\n') || next == Some('\r')
            }
            Boundary::ProseAfter => match next {
                None => true,
                Some(c)
                    if c.is_whitespace()
                        || matches!(
                            c,
                            '\'' | '’' | ',' | ';' | ')' | '*' | '<' | '?' | '!' | '|' | '"'
                        ) =>
                {
                    true
                }
                Some('.' | ':') => {
                    let after_dot = text[end + 1..].chars().next();
                    after_dot.is_none() || after_dot.is_some_and(char::is_whitespace)
                }
                _ => false,
            },
            Boundary::IdentAfter => {
                next == Some('_')
                    && text[end + 1..]
                        .chars()
                        .next()
                        .is_some_and(|c| c.is_ascii_alphanumeric())
            }
            _ => true,
        }
    }
}

struct Rule {
    old: String,
    new: String,
    before: Boundary,
    after: Boundary,
    prose_only: bool,
}

pub struct Rebrand {
    pub src: BrandSpec,
    pub dst: BrandSpec,
    rules: Vec<Rule>,
    vowel_names: Vec<String>,
    src_starts_vowel: bool,
}

fn capitalize_word(w: &str) -> String {
    let mut c = w.chars();
    match c.next() {
        None => String::new(),
        Some(f) => f.to_uppercase().collect::<String>() + c.as_str(),
    }
}

impl Rebrand {
    pub fn new(src: BrandSpec, dst: BrandSpec) -> Self {
        let mut rules: Vec<Rule> = Vec::new();
        let mut add = |old: String, new: String, before: Boundary, after: Boundary, prose: bool| {
            if (!old.is_empty() && old != new) || (prose && !old.is_empty()) {
                rules.push(Rule {
                    old,
                    new,
                    before,
                    after,
                    prose_only: prose,
                });
            }
        };

        let bare = |url: &str| -> String {
            url.split_once("://")
                .map(|(_, rest)| rest.trim_end_matches('/').to_string())
                .unwrap_or_else(|| url.trim_end_matches('/').to_string())
        };

        add(
            src.homepage.trim_end_matches('/').to_string(),
            dst.homepage.trim_end_matches('/').to_string(),
            Boundary::Any,
            Boundary::Any,
            false,
        );
        add(
            bare(&src.homepage),
            bare(&dst.homepage),
            Boundary::Any,
            Boundary::Any,
            false,
        );
        add(
            src.support_url.clone(),
            dst.support_url.clone(),
            Boundary::Any,
            Boundary::NotWordSlashDash,
            false,
        );
        add(
            src.author.url.clone(),
            dst.author.url.clone(),
            Boundary::Any,
            Boundary::NotWordSlashDash,
            false,
        );
        add(
            src.repo.clone(),
            dst.repo.clone(),
            Boundary::NotAlnum,
            Boundary::NotWordDash,
            false,
        );
        add(
            src.owner.clone(),
            dst.owner.clone(),
            Boundary::NotAlnum,
            Boundary::NotAlnum,
            false,
        );
        add(
            src.owner.to_ascii_lowercase(),
            dst.owner.to_ascii_lowercase(),
            Boundary::NotAlnum,
            Boundary::NotAlnum,
            false,
        );
        add(
            src.author.name.clone(),
            dst.author.name.clone(),
            Boundary::NotAlnum,
            Boundary::NotAlnum,
            false,
        );
        add(
            format!("/{}:{}", src.slug, src.command_name),
            format!("/{}:{}", dst.slug, dst.command_name),
            Boundary::Any,
            Boundary::NotWordDash,
            false,
        );
        add(
            format!("{}:{}", src.slug, src.main_skill_name),
            format!("{}:{}", dst.slug, dst.main_skill_name),
            Boundary::NotAlnum,
            Boundary::NotWordDash,
            false,
        );
        add(
            format!("{}:{}", src.slug, src.stack_skill_name),
            format!("{}:{}", dst.slug, dst.stack_skill_name),
            Boundary::NotAlnum,
            Boundary::NotWordDash,
            false,
        );
        add(
            format!("/{}:", src.slug),
            format!("/{}:", dst.slug),
            Boundary::Any,
            Boundary::Any,
            false,
        );
        add(
            src.bot_trigger.clone(),
            dst.bot_trigger.clone(),
            Boundary::NotWordDotTildeSlashDash,
            Boundary::NotWordColonSlashDash,
            false,
        );
        add(
            format!("@{}", src.slug),
            dst.bot_trigger.clone(),
            Boundary::NotWordDotDash,
            Boundary::NotWordSlashDash,
            false,
        );
        add(
            format!("skill://{}", src.main_skill_name),
            format!("skill://{}", dst.main_skill_name),
            Boundary::Any,
            Boundary::NotWordDash,
            false,
        );
        add(
            format!("skills/{}", src.main_skill_name),
            format!("skills/{}", dst.main_skill_name),
            Boundary::NotAlnum,
            Boundary::NotWordDash,
            false,
        );
        add(
            format!("${}", src.main_skill_name),
            format!("${}", dst.main_skill_name),
            Boundary::Any,
            Boundary::NotWordColonDash,
            false,
        );
        add(
            format!("name: {}", src.main_skill_name),
            format!("name: {}", dst.main_skill_name),
            Boundary::LineStart,
            Boundary::LineEnd,
            false,
        );
        add(
            format!(".antigravity-plugin/skills/{}", src.command_name),
            format!(".antigravity-plugin/skills/{}", dst.command_name),
            Boundary::Any,
            Boundary::NotWordDash,
            false,
        );
        add(
            format!("skills/{}", src.command_name),
            format!("skills/{}", dst.command_name),
            Boundary::NotAlnum,
            Boundary::NotWordDash,
            false,
        );
        add(
            format!("name: {}", src.command_name),
            format!("name: {}", dst.command_name),
            Boundary::LineStart,
            Boundary::LineEnd,
            false,
        );
        add(
            format!("commands/{}.md", src.command_name),
            format!("commands/{}.md", dst.command_name),
            Boundary::NotAlnum,
            Boundary::Any,
            false,
        );
        add(
            format!("/{}", src.command_name),
            format!("/{}", dst.command_name),
            Boundary::NotWordDotTildeSlashColonDash,
            Boundary::NotWordDash,
            false,
        );
        add(
            src.stack_skill_name.clone(),
            dst.stack_skill_name.clone(),
            Boundary::NotAlnum,
            Boundary::NotWord,
            false,
        );
        add(
            src.env_prefix.clone(),
            dst.env_prefix.clone(),
            Boundary::NotAlnum,
            Boundary::NotAlnum,
            false,
        );

        if src.slug.contains('-') {
            add(
                src.slug.replace('-', "_"),
                dst.slug.replace('-', "_"),
                Boundary::NotAlnum,
                Boundary::NotAlnum,
                false,
            );
            add(
                src.slug.replace('-', ""),
                dst.slug.replace('-', ""),
                Boundary::NotAlnum,
                Boundary::NotAlnum,
                false,
            );
        }
        let parts: Vec<&str> = src.slug.split('-').collect();
        let slug_under = src.slug.replace('-', "_");
        for sep in ["-", " ", "_"] {
            let joined = parts.join(sep);
            let forms = [
                joined.clone(),
                parts
                    .iter()
                    .map(|p| capitalize_word(p))
                    .collect::<Vec<_>>()
                    .join(sep),
                capitalize_word(&joined),
                joined.to_ascii_uppercase(),
            ];
            for form in forms {
                if form != src.slug && form != slug_under && form != src.env_prefix {
                    let repl = if form == form.to_ascii_uppercase() {
                        dst.display_name.to_ascii_uppercase()
                    } else {
                        dst.display_name.clone()
                    };
                    add(form, repl, Boundary::NotAlnum, Boundary::NotAlnum, false);
                }
            }
        }
        for display in [&src.name, &src.display_name] {
            if display != &src.slug {
                let repl = if display == &src.display_name {
                    dst.display_name.clone()
                } else {
                    dst.name.clone()
                };
                add(
                    display.clone(),
                    repl,
                    Boundary::NotAlnum,
                    Boundary::NotAlnum,
                    false,
                );
            }
        }
        add(
            src.slug.clone(),
            dst.name.clone(),
            Boundary::ProseBefore,
            Boundary::ProseAfter,
            true,
        );
        if !src.slug.contains('-') && dst.slug.contains('-') {
            add(
                src.slug.clone(),
                dst.slug.replace('-', "_"),
                Boundary::IdentBefore,
                Boundary::NotAlnum,
                false,
            );
            add(
                src.slug.clone(),
                dst.slug.replace('-', "_"),
                Boundary::NotAlnum,
                Boundary::IdentAfter,
                false,
            );
        }
        add(
            src.slug.clone(),
            dst.slug.clone(),
            Boundary::NotAlnum,
            Boundary::NotAlnum,
            false,
        );

        // Longest token first; constrained boundaries before unconstrained; prose-specific before fallback
        rules.sort_by(|a, b| {
            b.old
                .len()
                .cmp(&a.old.len())
                .then_with(|| b.prose_only.cmp(&a.prose_only))
        });

        let mut vowel_set: BTreeSet<String> = BTreeSet::new();
        for n in [&dst.name, &dst.display_name, &dst.slug] {
            if let Some(first) = n.chars().next() {
                if matches!(first.to_ascii_lowercase(), 'a' | 'e' | 'i' | 'o' | 'u') {
                    vowel_set.insert(n.clone());
                }
            }
        }
        let src_starts_vowel = src
            .slug
            .chars()
            .next()
            .is_some_and(|c| matches!(c.to_ascii_lowercase(), 'a' | 'e' | 'i' | 'o' | 'u'));

        Self {
            src,
            dst,
            rules,
            vowel_names: vowel_set.into_iter().collect(),
            src_starts_vowel,
        }
    }

    pub fn rewrite_text_with<F>(&self, text: &str, prose: bool, esc: F) -> String
    where
        F: Fn(&str) -> String,
    {
        let mut out = String::with_capacity(text.len());
        let mut i = 0usize;
        let bytes = text.as_bytes();
        while i < bytes.len() {
            let mut matched: Option<(&Rule, usize)> = None;
            for rule in &self.rules {
                if rule.prose_only && !prose {
                    continue;
                }
                if text[i..].starts_with(&rule.old)
                    && rule.before.check_before(text, i)
                    && rule.after.check_after(text, i + rule.old.len())
                {
                    matched = Some((rule, i + rule.old.len()));
                    break;
                }
            }
            if let Some((rule, end)) = matched {
                out.push_str(&esc(&rule.new));
                i = end;
            } else {
                let ch = text[i..].chars().next().expect("checked invariant");
                out.push(ch);
                i += ch.len_utf8();
            }
        }
        if prose && !self.src_starts_vowel && !self.vowel_names.is_empty() {
            let mut res = out;
            for vn in &self.vowel_names {
                let pat = format!(
                    r"(^|[^A-Za-z0-9])([Aa]) ({})($|[^A-Za-z0-9])",
                    regex::escape(vn)
                );
                if let Ok(re) = Regex::new(&pat) {
                    res = re.replace_all(&res, "${1}${2}n ${3}${4}").into_owned();
                }
            }
            return res;
        }
        out
    }

    pub fn text(&self, text: &str, prose: bool) -> String {
        self.rewrite_text_with(text, prose, |s| s.to_string())
    }

    pub fn path(&self, rel: &str) -> String {
        self.text(rel, false)
    }

    pub fn file_text(&self, rel: &str, text: &str) -> String {
        let ext = Path::new(rel)
            .extension()
            .and_then(|s| s.to_str())
            .map(|s| s.to_ascii_lowercase())
            .unwrap_or_default();
        let prose = matches!(ext.as_str(), "md" | "html" | "txt");
        if ext == "json" {
            return self.rewrite_text_with(text, prose, json_string_inner);
        }
        if ext != "html" && ext != "svg" {
            return self.text(text, prose);
        }
        let ld_re = &dpats().ld_json;
        let mut out = String::with_capacity(text.len());
        let mut last = 0usize;
        for m in ld_re.find_iter(text) {
            out.push_str(&self.rewrite_text_with(&text[last..m.start()], prose, html_escape));
            out.push_str(&self.rewrite_text_with(m.as_str(), prose, json_string_inner));
            last = m.end();
        }
        out.push_str(&self.rewrite_text_with(&text[last..], prose, html_escape));
        out
    }
}

pub fn ld_json_str(val: &Value) -> String {
    serde_json::to_string(val)
        .unwrap_or_else(|_| "{}".into())
        .replace('<', "\\u003c")
}

fn json_string_inner(val: &str) -> String {
    let encoded = ld_json_str(&json!(val));
    encoded[1..encoded.len() - 1].to_string()
}

pub fn check_json_ld(out: &Path) -> Result<(), String> {
    let page = out.join("docs/index.html");
    if !page.is_file() {
        return Ok(());
    }
    let text = fs::read_to_string(&page)
        .map_err(|e| format!("failed reading {}: {e}", page.display()))?;
    for m in dpats().ld_json.find_iter(&text) {
        let block = m.as_str();
        if let (Some(gt), Some(lt)) = (block.find('>'), block.rfind('<')) {
            let inner = &block[gt + 1..lt];
            if let Err(e) = serde_json::from_str::<Value>(inner) {
                return Err(format!("docs/index.html: JSON-LD block does not parse: {e}"));
            }
        }
    }
    Ok(())
}

fn is_legal_rel(rel: &str) -> bool {
    let base = rel.rsplit('/').next().unwrap_or(rel).to_ascii_uppercase();
    base.starts_with("LICENSE") || base.starts_with("NOTICE")
}

fn split_brand_words(s: &str) -> Vec<String> {
    s.split(|c: char| !c.is_ascii_alphanumeric())
        .filter(|w| !w.is_empty())
        .map(String::from)
        .collect()
}

pub fn leftover_regex(src: &BrandSpec) -> Regex {
    let names = [
        &src.slug,
        &src.name,
        &src.display_name,
        &src.stack_skill_name,
        &src.owner,
        &src.author.name,
    ];
    let mut forms: Vec<String> = names
        .iter()
        .filter_map(|n| {
            let ws = split_brand_words(n);
            if ws.is_empty() {
                None
            } else {
                Some(
                    ws.iter()
                        .map(|w| regex::escape(w))
                        .collect::<Vec<_>>()
                        .join("[-_ ]?"),
                )
            }
        })
        .collect::<BTreeSet<_>>()
        .into_iter()
        .collect();
    forms.sort_by(|a, b| b.len().cmp(&a.len()));
    let pat = format!(r"(?i)(?:^|[^a-z0-9])({})(?:$|[^a-z0-9])", forms.join("|"));
    Regex::new(&pat).expect("valid regex")
}

pub fn find_leftovers(root: &Path, pat: &Regex) -> Vec<String> {
    let mut found = Vec::new();
    for path in walk_files(root, None, LOCAL_ONLY_DIRS) {
        let rel = rel_posix(root, &path);
        if rel.starts_with(IMMUTABLE_EVIDENCE) {
            continue;
        }
        if pat.is_match(&rel) {
            found.push(format!("{rel}: name in path"));
        }
        if is_legal_rel(&rel) {
            continue;
        }
        if let Ok(bytes) = fs::read(&path) {
            let text = String::from_utf8_lossy(&bytes);
            for (idx, line) in text.lines().enumerate() {
                if let Some(m) = pat.captures(line) {
                    found.push(format!("{rel}:{}: {:?}", idx + 1, &m[1]));
                }
            }
            let ext = path
                .extension()
                .and_then(|s| s.to_str())
                .map(|s| s.to_ascii_lowercase())
                .unwrap_or_default();
            if matches!(ext.as_str(), "md" | "html" | "txt" | "json" | "xml" | "svg") {
                for (idx, line) in text.lines().enumerate() {
                    if dpats().own_run_claim.is_match(line) {
                        found.push(format!(
                            "{rel}:{}: claims a real run this copy has not made",
                            idx + 1
                        ));
                    }
                }
            }
        }
    }
    found
}

fn append_line_bytes(data: &[u8], line: &str) -> Vec<u8> {
    let mut out = data.to_vec();
    if !out.ends_with(b"\n") {
        out.push(b'\n');
    }
    out.push(b'\n');
    out.extend_from_slice(line.as_bytes());
    out.push(b'\n');
    out
}

fn legal_notes(rb: &Rebrand, notice_src: &str, year: i32) -> (String, String) {
    let copyright_line = format!(
        "Copyright (c) {year} {} (the {} rebrand of this software)",
        rb.dst.author.name, rb.dst.name
    );
    let path_re = Regex::new(r"`(plugins/[^`]+)`").expect("valid regex");
    let mut moved: BTreeMap<String, String> = BTreeMap::new();
    for caps in path_re.captures_iter(notice_src) {
        let p = &caps[1];
        let trimmed = p.trim_end_matches('/');
        let segs: Vec<&str> = trimmed.split('/').collect();
        let max_len = if p.ends_with('/') {
            segs.len()
        } else {
            segs.len().saturating_sub(1)
        };
        for i in 1..=max_len {
            let old = segs[..i].join("/");
            let new = rb.path(&old);
            if new.rsplit('/').next() != Some(segs[i - 1]) {
                moved.insert(old.clone(), format!("- `{old}/` is `{new}/` here."));
            }
        }
    }
    let mut lines = vec![
        format!("## {}", rb.dst.name),
        String::new(),
        format!(
            "{} is a rebranded copy of {} (https://github.com/{}), built with its brand kit. {copyright_line}.",
            rb.dst.name, rb.src.name, rb.src.repo
        ),
        String::new(),
        "The paths above are the upstream layout. In this copy:".to_string(),
        String::new(),
    ];
    lines.extend(moved.into_values());
    (copyright_line, lines.join("\n"))
}

fn prepare_out(out: &Path, root: &Path) -> Result<(), String> {
    let out_abs = dmb_core::paths::real_path(out);
    let root_abs = dmb_core::paths::real_path(root);
    let out_in_root = out_abs.starts_with(&root_abs);
    let allowed_scratch = out_abs
        .strip_prefix(&root_abs)
        .ok()
        .and_then(|rel| rel.components().next())
        .is_some_and(|c| c.as_os_str() == ".scratch");
    if out_abs == root_abs || root_abs.starts_with(&out_abs) || (out_in_root && !allowed_scratch) {
        return Err(format!(
            "--out {}: pick a folder outside the source repo (or under its .scratch/)",
            out_abs.display()
        ));
    }
    if out_abs.exists() {
        let entries: Vec<PathBuf> = fs::read_dir(&out_abs)
            .map_err(|e| format!("cannot read {}: {e}", out_abs.display()))?
            .flatten()
            .map(|e| e.path())
            .filter(|p| p.file_name().and_then(|s| s.to_str()) != Some(".git"))
            .collect();
        if !entries.is_empty() && !out_abs.join(BUILD_MARK).is_file() {
            return Err(format!(
                "--out {}: not empty and not an earlier build (no {BUILD_MARK}); pick an empty folder",
                out_abs.display()
            ));
        }
        for p in entries {
            if p.is_dir() && !p.is_symlink() {
                let _ = fs::remove_dir_all(&p);
            } else {
                let _ = fs::remove_file(&p);
            }
        }
    }
    atomic_write_text(&out_abs.join(BUILD_MARK), BUILD_MARK_TEXT)
        .map_err(|e| format!("failed writing {BUILD_MARK}: {e}"))
}

fn update_whitelabel_manifests(out: &Path, d: &BrandSpec) {
    let repo_url = format!("https://github.com/{}", d.repo);
    let write_json = |p: &Path, val: &Value| {
        let _ = atomic_write_text(p, &format!("{}\n", dmb_core::json::to_pretty(val)));
    };
    let claude_p = out.join("plugins").join(&d.slug).join(".claude-plugin/plugin.json");
    if let Ok(raw) = fs::read_to_string(&claude_p) {
        if let Ok(mut v) = serde_json::from_str::<Value>(&raw) {
            if let Some(obj) = v.as_object_mut() {
                obj.insert("name".into(), json!(d.slug));
                obj.insert("description".into(), json!(d.description));
                obj.insert("homepage".into(), json!(d.homepage));
                obj.insert("repository".into(), json!(repo_url));
                obj.insert("author".into(), json!({"name": d.author.name, "url": d.author.url}));
            }
            write_json(&claude_p, &v);
        }
    }
    let agy_p = out.join("plugins").join(&d.slug).join(".antigravity-plugin/plugin.json");
    if let Ok(raw) = fs::read_to_string(&agy_p) {
        if let Ok(mut v) = serde_json::from_str::<Value>(&raw) {
            if let Some(obj) = v.as_object_mut() {
                obj.insert("name".into(), json!(d.slug));
                obj.insert("displayName".into(), json!(d.display_name));
                obj.insert("description".into(), json!(d.description));
                obj.insert("homepage".into(), json!(d.homepage));
                obj.insert("repository".into(), json!(repo_url));
                obj.insert("author".into(), json!({"name": d.author.name, "url": d.author.url}));
            }
            write_json(&agy_p, &v);
        }
    }
    for rel in [".omp-plugin/marketplace.json", ".claude-plugin/marketplace.json"] {
        let mp = out.join(rel);
        if let Ok(raw) = fs::read_to_string(&mp) {
            if let Ok(mut v) = serde_json::from_str::<Value>(&raw) {
                if let Some(obj) = v.as_object_mut() {
                    obj.insert("name".into(), json!(d.slug));
                    obj.insert("owner".into(), json!({"name": d.author.name}));
                    if let Some(meta) = obj.get_mut("metadata").and_then(Value::as_object_mut) {
                        meta.insert("description".into(), json!(format!("{}: {}", d.name, d.tagline)));
                    }
                    if let Some(arr) = obj.get_mut("plugins").and_then(Value::as_array_mut) {
                        for entry in arr {
                            if let Some(eo) = entry.as_object_mut() {
                                eo.insert("name".into(), json!(d.slug));
                                eo.insert("source".into(), json!(format!("./plugins/{}", d.slug)));
                                eo.insert("description".into(), json!(d.description));
                                eo.insert("homepage".into(), json!(d.homepage));
                                eo.insert("repository".into(), json!(repo_url));
                            }
                        }
                    }
                }
                write_json(&mp, &v);
            }
        }
    }
    let runtime = out
        .join("plugins")
        .join(&d.slug)
        .join("skills")
        .join(&d.main_skill_name)
        .join("assets/github-app/brand.json");
    if let Ok(raw) = fs::read_to_string(&runtime) {
        if let Ok(mut v) = serde_json::from_str::<Value>(&raw) {
            if let Some(obj) = v.as_object_mut() {
                obj.insert("name".into(), json!(d.slug));
                obj.insert("description".into(), json!(d.description));
                obj.insert("homepage".into(), json!(d.homepage));
                obj.insert("mention".into(), json!(d.bot_trigger));
                obj.insert("branchPrefix".into(), json!(d.slug));
                obj.insert("repoConfigFile".into(), json!(format!(".{}.json", d.slug)));
                obj.insert("configDirName".into(), json!(d.slug));
                obj.insert("autostartId".into(), json!(format!("{}-bot", d.slug)));
                obj.insert("repo".into(), json!(d.repo));
            }
            write_json(&runtime, &v);
        }
    }
}

fn own_run_rewrites(out: &Path, d: &BrandSpec) {
    let readme_p = out.join("README.md");
    if let Ok(mut txt) = fs::read_to_string(&readme_p) {
        txt = Regex::new(r"(?m)^!\[[^\]\n]*\]\(docs/images/pr-19-thread\.gif\)$")
            .expect("valid regex")
            .replace_all(&txt, format!("![{DEMO_ALT}](docs/images/how-it-works.gif)"))
            .into_owned();
        txt = Regex::new(r"(?m)^A real run, not a mock-up:[^\n]*$")
            .expect("valid regex")
            .replace_all(&txt, DEMO_CAPTION)
            .into_owned();
        txt = Regex::new(r"(?m)^\*\*Has it merged a real PR on its own\?\*\*[^\n]*\n\n")
            .expect("valid regex")
            .replace_all(&txt, "")
            .into_owned();
        txt = Regex::new(r"(?m)^!\[A real run of ([^\]\n]*)\]")
            .expect("valid regex")
            .replace_all(&txt, "![Example output of $1]")
            .into_owned();
        let _ = atomic_write_text(&readme_p, &txt);
    }
    let cast_p = out.join(INSTALL_CAST);
    if let Ok(mut txt) = fs::read_to_string(&cast_p) {
        txt = Regex::new(r#"("title": "(?:install\.py|dmb github-app install) --check )\([^)"]*\)"#)
            .expect("valid regex")
            .replace_all(&txt, "${1}(example output)")
            .into_owned();
        txt = Regex::new(r#"(gh logged in as )[^\\"]+"#)
            .expect("valid regex")
            .replace_all(&txt, "${1}<login>")
            .into_owned();
        txt = Regex::new(r#"(\[ok\] app )[^\\" ]+( already configured)"#)
            .expect("valid regex")
            .replace_all(&txt, format!("${{1}}{}-<login>${{2}}", d.slug))
            .into_owned();
        txt = Regex::new(r#"(installed on )[^\\"]+"#)
            .expect("valid regex")
            .replace_all(&txt, "${1}<login>")
            .into_owned();
        let _ = atomic_write_text(&cast_p, &txt);
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct WhitelabelResult {
    pub mode: String,
    pub src: String,
    pub out: String,
    pub files_planned: usize,
    pub renamed_paths: usize,
    pub leftovers: Vec<String>,
}

pub fn build_whitelabel(
    brand_file: &Path,
    out: &Path,
    src_root: &Path,
    dry_run: bool,
    render_media: bool,
) -> Result<WhitelabelResult, String> {
    let src = load_brand_spec(&src_root.join("brand/brand.json"))?;
    let dst = load_brand_spec(brand_file)?;
    let leftover = leftover_regex(&src);
    for (k, v) in [
        ("name", dst.name.as_str()),
        ("displayName", dst.display_name.as_str()),
        ("slug", dst.slug.as_str()),
        ("commandName", dst.command_name.as_str()),
        ("mainSkillName", dst.main_skill_name.as_str()),
        ("stackSkillName", dst.stack_skill_name.as_str()),
        ("envPrefix", dst.env_prefix.as_str()),
        ("botTrigger", dst.bot_trigger.as_str()),
        ("repo", dst.repo.as_str()),
        ("homepage", dst.homepage.as_str()),
        ("supportUrl", dst.support_url.as_str()),
        ("author.name", dst.author.name.as_str()),
        ("author.url", dst.author.url.as_str()),
    ] {
        if leftover.is_match(v) {
            return Err(format!("{k} {v:?} still contains the source name"));
        }
    }

    let rb = Rebrand::new(src, dst.clone());
    let src_files = walk_files(src_root, None, LOCAL_ONLY_DIRS);
    let out_abs = dmb_core::paths::real_path(out);
    let mut targets: BTreeMap<String, PathBuf> = BTreeMap::new();
    let mut renamed_paths = 0usize;

    for f in src_files {
        if f.starts_with(&out_abs) {
            continue;
        }
        let rel = rel_posix(src_root, &f);
        if UPSTREAM_ONLY.iter().any(|p| rel.starts_with(p)) {
            continue;
        }
        let new_rel = if rel.starts_with(IMMUTABLE_EVIDENCE) {
            rel.clone()
        } else {
            rb.path(&rel)
        };
        if new_rel != rel {
            renamed_paths += 1;
        }
        if let Some(prev) = targets.insert(new_rel.clone(), f) {
            return Err(format!(
                "{rel} and {} both become {new_rel}",
                rel_posix(src_root, &prev)
            ));
        }
    }

    if dry_run {
        return Ok(WhitelabelResult {
            mode: "dry-run".into(),
            src: src_root.to_string_lossy().into_owned(),
            out: out_abs.to_string_lossy().into_owned(),
            files_planned: targets.len(),
            renamed_paths,
            leftovers: Vec::new(),
        });
    }

    let logo_bytes = fs::read(&dst.logo_path)
        .map_err(|e| format!("failed reading logo: {e}"))?;
    let fav_bytes = fs::read(&dst.favicon_path)
        .map_err(|e| format!("failed reading favicon: {e}"))?;

    prepare_out(&out_abs, src_root)?;

    for (new_rel, src_file) in &targets {
        let rel = rel_posix(src_root, src_file);
        let mut data = fs::read(src_file)
            .map_err(|e| format!("failed reading {rel}: {e}"))?;
        if !is_legal_rel(&rel) && !rel.starts_with(IMMUTABLE_EVIDENCE) && !data.contains(&0) {
            if let Ok(s) = std::str::from_utf8(&data) {
                data = rb.file_text(&rel, s).into_bytes();
            }
        }
        let dest = out_abs.join(new_rel);
        if let Some(parent) = dest.parent() {
            fs::create_dir_all(parent)
                .map_err(|e| format!("mkdir failed for {new_rel}: {e}"))?;
        }
        fs::write(&dest, &data).map_err(|e| format!("write failed for {new_rel}: {e}"))?;
    }

    let year = Utc::now().date_naive().year();
    if out_abs.join("LICENSE").is_file() && out_abs.join("NOTICE.md").is_file() {
        let notice_src = fs::read_to_string(src_root.join("NOTICE.md")).unwrap_or_default();
        let (line, notice) = legal_notes(&rb, &notice_src, year);
        if let Ok(lic_bytes) = fs::read(out_abs.join("LICENSE")) {
            let _ = fs::write(out_abs.join("LICENSE"), append_line_bytes(&lic_bytes, &line));
        }
        if let Ok(not_bytes) = fs::read(out_abs.join("NOTICE.md")) {
            let _ = fs::write(
                out_abs.join("NOTICE.md"),
                append_line_bytes(&not_bytes, &notice),
            );
        }
    }

    let brand_dir = out_abs.join("brand");
    let _ = fs::create_dir_all(&brand_dir);
    let _ = atomic_write_text(
        &brand_dir.join("brand.json"),
        &format!("{}\n", dmb_core::json::to_pretty(&brand_to_json(&dst))),
    );
    let _ = fs::write(brand_dir.join("logo.svg"), &logo_bytes);
    let _ = fs::write(brand_dir.join("favicon.svg"), &fav_bytes);

    update_whitelabel_manifests(&out_abs, &dst);
    own_run_rewrites(&out_abs, &dst);
    check_json_ld(&out_abs)?;

    if out_abs.join("README.md").is_file() && out_abs.join("docs").is_dir() {
        let _ = build_llms_full(&out_abs, &dst, true);
    }
    if render_media && out_abs.join("docs").is_dir() {
        let _ = render_brand_media(&dst, &out_abs, false);
    }

    let leftovers = find_leftovers(&out_abs, &leftover);
    Ok(WhitelabelResult {
        mode: "apply".into(),
        src: src_root.to_string_lossy().into_owned(),
        out: out_abs.to_string_lossy().into_owned(),
        files_planned: targets.len(),
        renamed_paths,
        leftovers,
    })
}

pub fn run_whitelabel(args: &[String]) -> ExitCode {
    let mut brand_file: Option<String> = None;
    let mut out_dir: Option<String> = None;
    let mut src_dir: Option<String> = None;
    let mut dry_run = false;
    let mut check_only = false;
    let mut no_media = false;
    let mut as_json = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "-h" | "--help" => {
                println!(
                    "Usage: dmb whitelabel --brand FILE --out DIR [--src DIR] [--dry-run | --check | --apply] [--no-media] [--json]"
                );
                return ExitCode::SUCCESS;
            }
            "--brand" if i + 1 < args.len() => {
                brand_file = Some(args[i + 1].clone());
                i += 2;
            }
            "--out" if i + 1 < args.len() => {
                out_dir = Some(args[i + 1].clone());
                i += 2;
            }
            "--src" if i + 1 < args.len() => {
                src_dir = Some(args[i + 1].clone());
                i += 2;
            }
            "--dry-run" => {
                dry_run = true;
                i += 1;
            }
            "--check" => {
                check_only = true;
                i += 1;
            }
            "--apply" => {
                dry_run = false;
                check_only = false;
                i += 1;
            }
            "--no-media" | "--no-check" => {
                no_media = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            _ => i += 1,
        }
    }

    let src_root = find_repo_root(src_dir.as_deref());
    if check_only {
        let target = out_dir
            .as_deref()
            .map(PathBuf::from)
            .unwrap_or_else(|| src_root.clone());
        let src_spec = match load_brand_spec(&src_root.join("brand/brand.json")) {
            Ok(s) => s,
            Err(e) => {
                eprintln!("whitelabel --check: {e}");
                return ExitCode::from(2);
            }
        };
        let leftovers = find_leftovers(&target, &leftover_regex(&src_spec));
        if as_json {
            println!(
                "{}",
                dmb_core::json::to_pretty(&json!({"ok": leftovers.is_empty(), "leftovers": leftovers}))
            );
        } else if leftovers.is_empty() {
            println!("OK: 0 leftovers in {}", target.display());
        } else {
            for l in &leftovers {
                println!("{l}");
            }
        }
        return if leftovers.is_empty() {
            ExitCode::SUCCESS
        } else {
            ExitCode::FAILURE
        };
    }

    let (Some(bf), Some(od)) = (brand_file, out_dir) else {
        eprintln!("whitelabel: --brand FILE and --out DIR are required");
        return ExitCode::from(2);
    };
    match build_whitelabel(Path::new(&bf), Path::new(&od), &src_root, dry_run, !no_media) {
        Ok(res) => {
            if as_json {
                println!("{}", dmb_core::json::to_pretty(&res));
            } else if res.leftovers.is_empty() {
                println!(
                    "OK ({}): {} ({} files, {} renamed paths, 0 leftovers)",
                    res.mode, res.out, res.files_planned, res.renamed_paths
                );
            } else {
                for l in &res.leftovers {
                    println!("{l}");
                }
                eprintln!("FAILED: {} leftover(s) of the source brand", res.leftovers.len());
            }
            if res.leftovers.is_empty() {
                ExitCode::SUCCESS
            } else {
                ExitCode::FAILURE
            }
        }
        Err(e) => {
            eprintln!("whitelabel: {e}");
            ExitCode::from(2)
        }
    }
}

// ============================================================================
// Part 4: `llms-full` & `media` (SVG diagrams + pure-Rust PNG OG card)
// ============================================================================

pub fn build_llms_full(root: &Path, brand: &BrandSpec, write: bool) -> Result<(PathBuf, String, bool), String> {
    let refs = format!(
        "plugins/{}/skills/{}/references",
        brand.slug, brand.main_skill_name
    );
    let files = [
        "README.md".to_string(),
        format!("{refs}/flows.md"),
        format!("{refs}/techniques/github-app.md"),
        format!("{refs}/techniques/pr-conversation.md"),
        format!("{refs}/techniques/issue-conversation.md"),
    ];
    let repo = format!("https://github.com/{}", brand.repo);
    let mut out = format!(
        "# {}: full docs\n\n> The key {} docs concatenated as plain markdown. Source: {repo}. Site: {}\n",
        brand.name, brand.name, brand.homepage
    );
    for f in &files {
        let full = root.join(f);
        let text = fs::read_to_string(&full)
            .map_err(|e| format!("llms-full: missing {}: {e}", full.display()))?;
        let trimmed = text.replace("\r\n", "\n").trim().to_string();
        out.push_str(&format!("\n\n---\n\nSource: {repo}/blob/main/{f}\n\n{trimmed}\n"));
    }
    let dest = root.join("docs/llms-full.txt");
    let existing_norm = fs::read_to_string(&dest).ok().map(|s| s.replace("\r\n", "\n"));
    let changed = existing_norm.as_deref() != Some(out.as_str());
    if write {
        atomic_write_text(&dest, &out)
            .map_err(|e| format!("failed writing {}: {e}", dest.display()))?;
    }
    Ok((dest, out, changed))
}

fn parse_hex_rgb(hex: &str) -> [u8; 3] {
    let s = hex.trim_start_matches('#');
    if s.len() != 6 || !s.bytes().all(|b| b.is_ascii_hexdigit()) {
        return [0, 0, 0];
    }
    let r = u8::from_str_radix(&s[0..2], 16).unwrap_or(0);
    let g = u8::from_str_radix(&s[2..4], 16).unwrap_or(0);
    let b = u8::from_str_radix(&s[4..6], 16).unwrap_or(0);
    [r, g, b]
}

fn mix_hex(a: &str, b: &str, t: f64) -> String {
    let ca = parse_hex_rgb(a);
    let cb = parse_hex_rgb(b);
    let ch = |x: u8, y: u8| -> u8 {
        ((x as f64) + ((y as f64) - (x as f64)) * t)
            .round()
            .clamp(0.0, 255.0) as u8
    };
    format!("#{:02x}{:02x}{:02x}", ch(ca[0], cb[0]), ch(ca[1], cb[1]), ch(ca[2], cb[2]))
}

pub fn render_brand_svgs(brand: &BrandSpec, images_dir: &Path) -> Result<Vec<PathBuf>, String> {
    fs::create_dir_all(images_dir)
        .map_err(|e| format!("failed creating {}: {e}", images_dir.display()))?;
    let c = &brand.colors;
    let hex_re = &dpats().hex_re;
    for (field, val) in [
        ("primary", &c.primary),
        ("accent", &c.accent),
        ("background", &c.background),
        ("surface", &c.surface),
        ("text", &c.text),
        ("muted", &c.muted),
    ] {
        if !hex_re.is_match(val) {
            return Err(format!("invalid brand color {field}: {val:?} (expected #RRGGBB)"));
        }
    }
    let edge = mix_hex(&c.surface, &c.muted, 0.13);
    let panel_edge = mix_hex(&c.surface, &c.muted, 0.22);
    let slug = &brand.slug;
    let trigger = &brand.bot_trigger;

    let wrap_svg = |w: u32, h: u32, title: &str, desc: &str, body: &str| -> String {
        format!(
            "<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"{w}\" height=\"{h}\" viewBox=\"0 0 {w} {h}\" role=\"img\" aria-labelledby=\"t d\">\n\
<title id=\"t\">{}</title>\n\
<desc id=\"d\">{}</desc>\n\
<rect x=\"1\" y=\"1\" width=\"{}\" height=\"{}\" rx=\"24\" fill=\"{}\" stroke=\"{edge}\" stroke-width=\"2\"/>\n\
{body}\n</svg>\n",
            html_escape(title),
            html_escape(desc),
            w - 2,
            h - 2,
            c.background
        )
    };

    let mut written = Vec::new();
    let specs = [
        (
            "how-it-works.svg",
            1200u32,
            650u32,
            format!("How the {slug} bots work"),
            format!("A private GitHub App named {slug}-<login> posts to PR and issue threads."),
            format!(
                "<text x=\"40\" y=\"58\" font-family=\"sans-serif\" font-size=\"26\" font-weight=\"700\" fill=\"{}\">How the bots work</text>\n\
<rect x=\"50\" y=\"160\" width=\"320\" height=\"100\" rx=\"14\" fill=\"{}\" stroke=\"{panel_edge}\"/>\n\
<text x=\"70\" y=\"196\" font-family=\"sans-serif\" font-size=\"17\" font-weight=\"600\" fill=\"{}\">Your private GitHub App ({})</text>\n\
<rect x=\"520\" y=\"160\" width=\"320\" height=\"100\" rx=\"14\" fill=\"{}\" stroke=\"{ROLE_SKY}\"/>\n\
<text x=\"540\" y=\"196\" font-family=\"sans-serif\" font-size=\"17\" font-weight=\"600\" fill=\"{}\">~/.config/{}/ · coordinator gates</text>",
                c.text, c.surface, c.text, html_escape(&format!("{slug}-<login>")), c.surface, c.text, html_escape(slug)
            ),
        ),
        (
            "pr-conversation.svg",
            1200,
            940,
            format!("The {slug} PR conversation"),
            "Kickoff, review, fix loop, three-verifier panel, and deterministic merge gate.".to_string(),
            format!(
                "<text x=\"40\" y=\"58\" font-family=\"sans-serif\" font-size=\"26\" font-weight=\"700\" fill=\"{}\">A PR, talked out by bots</text>\n\
<rect x=\"40\" y=\"120\" width=\"240\" height=\"60\" rx=\"14\" fill=\"{}\" stroke=\"{ROLE_AUTHOR}\"/>\n\
<text x=\"160\" y=\"156\" text-anchor=\"middle\" font-family=\"sans-serif\" font-size=\"16\" fill=\"{}\">Author</text>\n\
<rect x=\"320\" y=\"120\" width=\"240\" height=\"60\" rx=\"14\" fill=\"{}\" stroke=\"{ROLE_REVIEWER}\"/>\n\
<text x=\"440\" y=\"156\" text-anchor=\"middle\" font-family=\"sans-serif\" font-size=\"16\" fill=\"{}\">Reviewer</text>\n\
<rect x=\"600\" y=\"120\" width=\"240\" height=\"60\" rx=\"14\" fill=\"{}\" stroke=\"{ROLE_AMBER}\"/>\n\
<text x=\"720\" y=\"156\" text-anchor=\"middle\" font-family=\"sans-serif\" font-size=\"16\" fill=\"{}\">Verifiers x3</text>\n\
<rect x=\"880\" y=\"120\" width=\"240\" height=\"60\" rx=\"14\" fill=\"{ROLE_MERGED}\"/>\n\
<text x=\"1000\" y=\"156\" text-anchor=\"middle\" font-family=\"sans-serif\" font-size=\"16\" font-weight=\"700\" fill=\"#ffffff\">Merged</text>",
                c.text, c.surface, c.text, c.surface, c.text, c.surface, c.text
            ),
        ),
        (
            "issue-flow.svg",
            1200,
            630,
            format!("The {slug} issue conversation"),
            format!("Trigger {trigger}, plan, critique, answer, branch {slug}/issue-<n>, and merge."),
            format!(
                "<text x=\"40\" y=\"58\" font-family=\"sans-serif\" font-size=\"26\" font-weight=\"700\" fill=\"{}\">An issue, from report to merged PR</text>\n\
<rect x=\"40\" y=\"150\" width=\"300\" height=\"104\" rx=\"14\" fill=\"{}\" stroke=\"{panel_edge}\"/>\n\
<text x=\"60\" y=\"196\" font-family=\"sans-serif\" font-size=\"17\" fill=\"{}\">Trigger: {}</text>\n\
<rect x=\"380\" y=\"150\" width=\"360\" height=\"104\" rx=\"14\" fill=\"{}\" stroke=\"{ROLE_ROSE}\"/>\n\
<text x=\"400\" y=\"196\" font-family=\"sans-serif\" font-size=\"17\" fill=\"{}\">Branch: {}/issue-&lt;n&gt;</text>",
                c.text, c.surface, c.text, html_escape(trigger), c.surface, c.text, html_escape(slug)
            ),
        ),
    ];

    for (name, w, h, title, desc, body) in specs {
        let p = images_dir.join(name);
        atomic_write_text(&p, &wrap_svg(w, h, &title, &desc, &body))
            .map_err(|e| format!("failed writing {name}: {e}"))?;
        written.push(p);
    }
    Ok(written)
}

// Pure-Rust PNG encoder (uncompressed deflate stored blocks + CRC32 + Adler32) with 8x8 bitmap font
fn crc32(data: &[u8]) -> u32 {
    let mut crc = 0xFFFF_FFFFu32;
    for &b in data {
        crc ^= b as u32;
        for _ in 0..8 {
            if (crc & 1) != 0 {
                crc = (crc >> 1) ^ 0xEDB8_8320;
            } else {
                crc >>= 1;
            }
        }
    }
    !crc
}

fn adler32(data: &[u8]) -> u32 {
    let mut a = 1u32;
    let mut b = 0u32;
    for &byte in data {
        a = (a + byte as u32) % 65521;
        b = (b + a) % 65521;
    }
    (b << 16) | a
}

fn png_chunk(kind: &[u8; 4], payload: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(payload.len() + 12);
    out.extend_from_slice(&(payload.len() as u32).to_be_bytes());
    out.extend_from_slice(kind);
    out.extend_from_slice(payload);
    let mut crc_in = Vec::with_capacity(4 + payload.len());
    crc_in.extend_from_slice(kind);
    crc_in.extend_from_slice(payload);
    out.extend_from_slice(&crc32(&crc_in).to_be_bytes());
    out
}

fn encode_rgb_png(w: u32, h: u32, rgb: &[u8]) -> Vec<u8> {
    let mut raw = Vec::with_capacity((w as usize * 3 + 1) * h as usize);
    for y in 0..(h as usize) {
        raw.push(0); // filter type None
        let row_start = y * w as usize * 3;
        raw.extend_from_slice(&rgb[row_start..row_start + w as usize * 3]);
    }
    // zlib stream using stored blocks (max 65535 bytes per block)
    let mut zlib = Vec::with_capacity(raw.len() + (raw.len() / 65535 + 2) * 5 + 6);
    zlib.push(0x78);
    zlib.push(0x01);
    let mut offset = 0usize;
    while offset < raw.len() {
        let len = (raw.len() - offset).min(65535);
        let is_final = if offset + len >= raw.len() { 1u8 } else { 0u8 };
        zlib.push(is_final);
        let len16 = len as u16;
        zlib.extend_from_slice(&len16.to_le_bytes());
        zlib.extend_from_slice(&(!len16).to_le_bytes());
        zlib.extend_from_slice(&raw[offset..offset + len]);
        offset += len;
    }
    zlib.extend_from_slice(&adler32(&raw).to_be_bytes());

    let mut png = Vec::new();
    png.extend_from_slice(b"\x89PNG\r\n\x1a\n");
    let mut ihdr = Vec::with_capacity(13);
    ihdr.extend_from_slice(&w.to_be_bytes());
    ihdr.extend_from_slice(&h.to_be_bytes());
    ihdr.extend_from_slice(&[8, 2, 0, 0, 0]); // 8-bit RGB
    png.extend_from_slice(&png_chunk(b"IHDR", &ihdr));
    png.extend_from_slice(&png_chunk(b"IDAT", &zlib));
    png.extend_from_slice(&png_chunk(b"IEND", &[]));
    png
}

fn load_bitmap_font() -> [[u8; 8]; 128] {
    let mut glyphs = [[0u8; 8]; 128];
    let bytes = hex::decode(FONT_HEX.trim()).unwrap_or_default();
    for ch in 0..128 {
        if (ch + 1) * 8 <= bytes.len() {
            glyphs[ch].copy_from_slice(&bytes[ch * 8..(ch + 1) * 8]);
        }
    }
    glyphs
}

pub fn render_og_png(brand: &BrandSpec, out: &Path, own_run: bool) -> Result<PathBuf, String> {
    let w = 1280u32;
    let h = 640u32;
    let bg = parse_hex_rgb(&brand.colors.background);
    let panel = parse_hex_rgb(&brand.colors.surface);
    let text = parse_hex_rgb(&brand.colors.text);
    let muted = parse_hex_rgb(&brand.colors.muted);
    let accent = parse_hex_rgb(&brand.colors.accent);
    let sky = parse_hex_rgb(ROLE_SKY);
    let reviewer = parse_hex_rgb(ROLE_REVIEWER);
    let amber = parse_hex_rgb(ROLE_AMBER);
    let author = parse_hex_rgb(ROLE_AUTHOR);

    let mut buf = vec![0u8; (w * h * 3) as usize];
    for px in buf.chunks_exact_mut(3) {
        px.copy_from_slice(&bg);
    }

    let mut fill_rect = |x0: u32, y0: u32, rw: u32, rh: u32, col: [u8; 3]| {
        for y in y0..(y0 + rh).min(h) {
            for x in x0..(x0 + rw).min(w) {
                let idx = ((y * w + x) * 3) as usize;
                buf[idx..idx + 3].copy_from_slice(&col);
            }
        }
    };

    for (i, col) in [accent, sky, reviewer, amber, author].iter().enumerate() {
        fill_rect(64 + i as u32 * 52, 70, 40, 8, *col);
    }
    fill_rect(64, 498, 1152, 86, panel);

    let font = load_bitmap_font();
    let mut draw_text = |x0: u32, y0: u32, s: &str, scale: u32, col: [u8; 3]| {
        for (ci, ch) in s.chars().enumerate() {
            let code = if (ch as u32) < 128 { ch as usize } else { b'?' as usize };
            let glyph = font[code];
            for (row, &bits) in glyph.iter().enumerate() {
                for bit in 0..8u32 {
                    if (bits & (1 << bit)) != 0 {
                        let px = x0 + (ci as u32 * 8 + bit) * scale;
                        let py = y0 + row as u32 * scale;
                        fill_rect(px, py, scale, scale, col);
                    }
                }
            }
        }
    };

    draw_text(64, 130, &brand.name, 7, text);
    draw_text(64, 220, &brand.tagline, 3, text);
    draw_text(
        64,
        280,
        "Open source (MIT). Runs on your machine and your own subscription.",
        2,
        muted,
    );
    let login = if own_run {
        brand.owner.to_ascii_lowercase()
    } else {
        "<login>".to_string()
    };
    draw_text(100, 518, &format!("{}-{login}[bot]", brand.slug), 2, text);
    let summary = if own_run {
        "Panel PASS 2/3 - Merged squash - PR #19"
    } else {
        "Panel PASS 2/3 - required checks green - squash merged"
    };
    draw_text(100, 548, summary, 2, amber);

    if let Some(p) = out.parent() {
        fs::create_dir_all(p)
            .map_err(|e| format!("failed creating {}: {e}", p.display()))?;
    }
    let png = encode_rgb_png(w, h, &buf);
    fs::write(out, png).map_err(|e| format!("failed writing {}: {e}", out.display()))?;
    Ok(out.to_path_buf())
}

pub fn render_brand_media(
    brand: &BrandSpec,
    root: &Path,
    own_run: bool,
) -> Result<Vec<PathBuf>, String> {
    let images = root.join("docs/images");
    let mut written = render_brand_svgs(brand, &images)?;
    written.push(render_og_png(brand, &images.join("og.png"), own_run)?);
    Ok(written)
}

pub fn run_llms_full(args: &[String]) -> ExitCode {
    let mut root_arg: Option<String> = None;
    let mut brand_arg: Option<String> = None;
    let mut check_only = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "-h" | "--help" => {
                println!("Usage: dmb llms-full [--brand brand/brand.json] [--root DIR] [--check] [--json]");
                return ExitCode::SUCCESS;
            }
            "--brand" if i + 1 < args.len() => {
                brand_arg = Some(args[i + 1].clone());
                i += 2;
            }
            "--root" if i + 1 < args.len() => {
                root_arg = Some(args[i + 1].clone());
                i += 2;
            }
            "--check" => {
                check_only = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            _ => i += 1,
        }
    }
    let root = find_repo_root(root_arg.as_deref());
    let bf = brand_arg
        .map(PathBuf::from)
        .unwrap_or_else(|| root.join("brand/brand.json"));
    let brand = match load_brand_spec(&bf) {
        Ok(b) => b,
        Err(e) => {
            eprintln!("llms-full: {e}");
            return ExitCode::from(2);
        }
    };
    match build_llms_full(&root, &brand, !check_only) {
        Ok((dest, text, changed)) => {
            if as_json {
                println!(
                    "{}",
                    dmb_core::json::to_pretty(&json!({
                        "path": dest.to_string_lossy(),
                        "bytes": text.len(),
                        "changed": changed,
                    }))
                );
            } else {
                println!("{}", dest.display());
            }
            if check_only && changed {
                ExitCode::FAILURE
            } else {
                ExitCode::SUCCESS
            }
        }
        Err(e) => {
            eprintln!("llms-full: {e}");
            ExitCode::FAILURE
        }
    }
}

pub fn run_media(args: &[String]) -> ExitCode {
    let mut root_arg: Option<String> = None;
    let mut brand_arg: Option<String> = None;
    let mut own_run = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "-h" | "--help" => {
                println!("Usage: dmb media [--brand brand/brand.json] [--root DIR] [--own-run] [--json]");
                return ExitCode::SUCCESS;
            }
            "--brand" if i + 1 < args.len() => {
                brand_arg = Some(args[i + 1].clone());
                i += 2;
            }
            "--root" if i + 1 < args.len() => {
                root_arg = Some(args[i + 1].clone());
                i += 2;
            }
            "--own-run" => {
                own_run = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            _ => i += 1,
        }
    }
    let root = find_repo_root(root_arg.as_deref());
    let bf = brand_arg
        .map(PathBuf::from)
        .unwrap_or_else(|| root.join("brand/brand.json"));
    let brand = match load_brand_spec(&bf) {
        Ok(b) => b,
        Err(e) => {
            eprintln!("media: {e}");
            return ExitCode::from(2);
        }
    };
    match render_brand_media(&brand, &root, own_run) {
        Ok(paths) => {
            if as_json {
                let strs: Vec<String> = paths
                    .iter()
                    .map(|p| p.to_string_lossy().into_owned())
                    .collect();
                println!("{}", dmb_core::json::to_pretty(&json!({"rendered": strs})));
            } else {
                for p in paths {
                    println!("{}", p.display());
                }
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("media: {e}");
            ExitCode::from(2)
        }
    }
}

// ============================================================================
// Part 5: `verify-control` (parity with .agents/skills/verify-deepmodebot/control.py)
// ============================================================================

pub fn verify_doctor(root: &Path) -> Value {
    let required = ["dmb", "git", "node", "cargo"];
    let optional = ["gh", "omp"];
    let mut tools = serde_json::Map::new();
    let mut missing = Vec::new();
    for name in required.iter().chain(optional.iter()) {
        let mut found = which(name);
        if *name == "dmb" && found.is_none() {
            if let Ok(cur) = std::env::current_exe() {
                let stem = cur.file_stem().map(|s| s.to_string_lossy().to_ascii_lowercase()).unwrap_or_default();
                if matches!(stem.as_str(), "dmb" | "deepmodebot") {
                    found = Some(cur);
                }
            }
        }
        if required.contains(name) && found.is_none() {
            missing.push(*name);
        }
        tools.insert(
            (*name).to_string(),
            match found {
                Some(p) => json!(p.to_string_lossy()),
                None => Value::Null,
            },
        );
    }
    let ready = missing.is_empty();
    json!({
        "root": root.to_string_lossy(),
        "engine": format!("dmb-tools {}", dmb_core::VERSION),
        "tools": tools,
        "missing_required": missing,
        "ready": ready,
        "auth": "checked by the model runner before any model call",
    })
}

fn execute_verify_target(
    target: &str,
    root: &Path,
    temp: &Path,
    extra: &[String],
) -> (i32, String, String, Vec<String>) {
    if target == "check" {
        let rep = run_repo_check(root, false);
        let out = dmb_core::json::to_pretty(&rep) + "\n";
        let code = if rep.ok { 0 } else { 1 };
        return (
            code,
            out,
            String::new(),
            vec![
                "dmb".to_string(),
                "check".to_string(),
                "--root".to_string(),
                ".".to_string(),
                "--json".to_string(),
            ],
        );
    }
    if let Some((sub, rest)) = native_route(target, extra) {
        let (code, stdout, stderr) = native_evaluator(root, sub, rest);
        let mut command = vec!["dmb".into(), "verify-control".into(), sub.into(), "--root".into(), root.to_string_lossy().into_owned()];
        command.extend_from_slice(rest);
        return (i32::from(code), stdout, stderr, command);
    }
    let actions = match target {
        "workflows" => "validate|check-live|refresh|report|prepare|capture|probe|collect",
        "outcome" => "setup|run|collect|judge|selftest|replay-seal|replay|replay-isolated",
        "review" => {
            "prepare|run|adjudicate|score|reproduce|bind-change|incremental|rereview|reliability"
        }
        "impact" => return execute_legacy_impact(root, temp, extra),
        _ => return (2, String::new(), format!("verify-control: unknown evaluator {target}\n"), Vec::new()),
    };
    let usage = format!("Usage: dmb verify-control run --id ID {target} -- <{actions}> [args...]\n");
    let command = vec!["dmb".into(), "verify-control".into(), "help".into()];
    if matches!(extra, [flag] if matches!(flag.as_str(), "--help" | "-h" | "help")) {
        (0, usage, String::new(), command)
    } else {
        (2, String::new(), usage, command)
    }
}

fn native_route<'a>(target: &str, extra: &'a [String]) -> Option<(&'static str, &'a [String])> {
    let [action, rest @ ..] = extra else { return None };
    if target == "impact" && action == "failures" && crate::impact_failures::read_route(rest) {
        return Some(("impact-failures", rest));
    }
    if target == "impact" && action == "scheduler"
        && matches!(rest.first().map(String::as_str), Some("status" | "cancel" | "validate-limits" | "plan-jobs" | "claim"))
    {
        return Some(("impact-schedule", rest));
    }
    if target == "outcome" && action == "judge"
        && !rest.iter().any(|arg| matches!(arg.as_str(), "--help" | "-h"))
    {
        if rest.iter().any(|arg| arg == "--reparse") {
            return Some(("outcome-judge-reparse", rest));
        }
        if rest.iter().any(|arg| arg == "--dry-run") {
            return Some(("outcome-judge-preview", rest));
        }
    }
    Some((native_subcommand(target, action)?, rest))
}

fn execute_legacy_impact(
    root: &Path,
    temp: &Path,
    extra: &[String],
) -> (i32, String, String, Vec<String>) {
    let script = root.join("evals/impact/run.py");
    if !script.is_file() {
        return (
            2,
            String::new(),
            format!(
                "verify-control: target runner script not found: {}\n",
                script.display()
            ),
            vec![script.to_string_lossy().into_owned()],
        );
    }
    let mut env_map: BTreeMap<String, String> = std::env::vars().collect();
    let t_s = temp.to_string_lossy().into_owned();
    env_map.insert("TMP".into(), t_s.clone());
    env_map.insert("TEMP".into(), t_s.clone());
    env_map.insert("TMPDIR".into(), t_s);

    if let Ok(executable) = std::env::current_exe() {
        env_map.insert("DMB_BIN".into(), executable.to_string_lossy().into_owned());
    }
    let script_s = script.to_string_lossy().into_owned();
    let (py_bin, mut py_args): (String, Vec<String>) = if let Some(p) = which("python3") {
        (p.to_string_lossy().into_owned(), vec![script_s.clone()])
    } else if let Some(p) = which("python") {
        (p.to_string_lossy().into_owned(), vec![script_s.clone()])
    } else if let Some(p) = which("py") {
        (
            p.to_string_lossy().into_owned(),
            vec!["-3".to_string(), script_s.clone()],
        )
    } else {
        return (
            127,
            String::new(),
            "verify-control: python3/python/py not found on PATH\n".to_string(),
            vec!["python3".to_string(), script_s],
        );
    };
    py_args.extend(extra.iter().cloned());
    let mut cmd_v = Vec::with_capacity(py_args.len() + 1);
    cmd_v.push(py_bin.clone());
    cmd_v.extend(py_args.iter().cloned());
    let arg_refs: Vec<&str> = py_args.iter().map(String::as_str).collect();
    let res = run_cmd_full(&py_bin, &arg_refs, Some(root), Some(&env_map), None);
    (res.code, res.stdout, res.stderr, cmd_v)
}

fn workflow_read(root: &Path, sub: &str) -> (u8, String, String) {
    use crate::workflow_inventory;
    let result = if sub == "workflows-report" {
        workflow_inventory::report(root).map(|report| dmb_core::json::to_pretty(&report) + "\n")
    } else {
        workflow_inventory::validate(root).map(|count| format!("{count} upstream items accounted for; evidence references valid\n"))
    };
    match result {
        Ok(stdout) => (0, stdout, String::new()),
        Err(error) => (2, String::new(), format!("error: {error}\n")),
    }
}

fn workflow_prepare(root: &Path, args: &[String]) -> (u8, String, String) {
    let parsed = match args {
        [scenario, a, first, b, second] if a == "--id" && b == "--ref" => Some((scenario, first, second)),
        [scenario, a, first, b, second] if a == "--ref" && b == "--id" => Some((scenario, second, first)),
        _ => None,
    };
    let result = parsed.ok_or_else(|| "expected SCENARIO --id ID --ref REF".into())
        .and_then(|(scenario, id, reference)| crate::workflow_inventory::prepare(root, scenario, id, reference));
    match result {
        Ok(value) => (0, dmb_core::json::to_pretty(&value) + "\n", String::new()),
        Err(error) => (2, String::new(), format!("error: {error}\n")),
    }
}

fn workflow_capture(root: &Path, args: &[String]) -> Result<(bool, Value), String> {
    use crate::workflow_inventory::{capture, PhaseRequest};
    let mut id = None;
    let mut phase = None;
    let mut model = None;
    let mut timeout = None;
    let mut rest = args;
    while let [flag, value, tail @ ..] = rest {
        if flag == "--" { break; }
        match flag.as_str() {
            "--id" if id.is_none() => id = Some(value.as_str()),
            "--model" if model.is_none() => model = Some(value.as_str()),
            "--phase" if phase.is_none() => phase = Some(value.parse::<usize>().map_err(|_| "invalid phase")?),
            "--timeout" if timeout.is_none() => timeout = Some(value.parse::<u64>().ok().filter(|n| (1..=86400).contains(n)).ok_or("timeout must be 1..=86400 seconds")?),
            _ => return Err(format!("unexpected capture option {flag}")),
        }
        rest = tail;
    }
    let [separator, argv @ ..] = rest else { return Err("expected -- COMMAND ...".into()); };
    if separator != "--" || argv.is_empty() { return Err("expected -- COMMAND ...".into()); }
    capture(root, &PhaseRequest {
        id: id.ok_or("missing --id")?, phase: phase.unwrap_or(1), model: model.ok_or("missing --model")?,
        timeout: std::time::Duration::from_secs(timeout.unwrap_or(1200)), argv,
    })
}

fn workflow_action(root: &Path, sub: &str, args: &[String]) -> (u8, String, String) {
    if sub == "workflows-prepare" { return workflow_prepare(root, args); }
    let result = if sub == "workflows-probe" {
        match args {
            [flag, id] if flag == "--id" => crate::workflow_inventory::probe(root, id, "artifact-checks"),
            [flag, id, option, name] if flag == "--id" && option == "--output-name" => crate::workflow_inventory::probe(root, id, name),
            _ => Err("expected --id ID [--output-name NAME]".into()),
        }
    } else if sub == "workflows-collect" {
        match args {
            [flag, id] if flag == "--id" => crate::workflow_inventory::collect(root, id, None),
            [flag, id, option, file] if flag == "--id" && option == "--assessment" => {
                crate::workflow_inventory::collect(root, id, Some(file))
            }
            _ => Err("expected --id ID [--assessment FILE]".into()),
        }
    } else {
        workflow_capture(root, args)
    };
    match result {
        Ok((success, value)) => (u8::from(!success), dmb_core::json::to_pretty(&value) + "\n", String::new()),
        Err(error) => (2, String::new(), format!("error: {error}\n")),
    }
}

fn review_output(root: &Path, sub: &str, args: &[String]) -> (u8, String, String) {
    if sub == "review-prepare" {
        let corpus = match args {
            [] => "evals/review/cases-v2.json",
            [flag, corpus] if flag == "--corpus" => corpus,
            _ => return (2, String::new(), "error: expected [--corpus FILE]\n".into()),
        };
        return match crate::review_score::prepare(root, corpus) {
            Ok(stdout) => (0, stdout, String::new()),
            Err(error) => (2, String::new(), format!("error: {error}\n")),
        };
    }
    if sub == "review-adjudicate" {
        return match args {
            [run, flag, output] if flag == "--out" => match crate::review_score::adjudicate(root, run, output) {
                Ok(path) => (0, format!("{}\n", path.display()), String::new()),
                Err(error) => (2, String::new(), format!("error: {error}\n")),
            },
            _ => (2, String::new(), "error: expected RUN --out OUTPUT\n".into()),
        };
    }
    let result = match args {
        [mode] if mode == "--stdin" => crate::review_score::from_stdin(),
        [run, adjudication] => crate::review_score::from_files(root, run, adjudication),
        _ => Err("expected RUN ADJUDICATION or --stdin".into()),
    };
    match result {
        Ok(value) => (0, dmb_core::json::to_pretty(&value) + "\n", String::new()),
        Err(error) => (2, String::new(), format!("error: {error}\n")),
    }
}

const NATIVE_EVALUATORS: &[(&str, &str, &str)] = &[
    ("workflows", "validate", "workflows-validate"),
    ("workflows", "check-live", "workflows-check-live"),
    ("workflows", "refresh", "workflows-refresh"),
    ("workflows", "report", "workflows-report"),
    ("workflows", "prepare", "workflows-prepare"),
    ("workflows", "capture", "workflows-capture"),
    ("workflows", "collect", "workflows-collect"),
    ("workflows", "probe", "workflows-probe"),
    ("review", "prepare", "review-prepare"),
    ("review", "run", "review-run"),
    ("review", "reproduce", "review-reproduce"),
    ("review", "score", "review-score"),
    ("review", "adjudicate", "review-adjudicate"),
    ("review", "incremental", "review-incremental"),
    ("review", "bind-change", "review-bind-change"),
    ("review", "rereview", "review-rereview"),
    ("review", "reliability", "review-reliability"),
    ("impact", "schedule", "impact-schedule"),
    ("impact", "arm-summary", "impact-arm-summary"),
    ("impact", "grade", "impact-grade"),
    ("impact", "trace", "impact-trace"),
    ("impact", "attempt", "impact-attempt"),
    ("impact", "delivery", "impact-delivery"),
    ("impact", "skill-snapshot", "impact-skill-snapshot"),
    ("outcome", "audit", "outcome-audit"),
    ("impact", "calibration", "impact-calibration"),
    ("impact", "shadow", "impact-shadow"),
    ("outcome", "parse-tap", "outcome-parse-tap"),
    ("outcome", "verdict", "outcome-verdict"),
    ("outcome", "oracle-digest", "outcome-oracle-digest"),
    ("outcome", "freeze", "outcome-freeze"),
    ("outcome", "setup", "outcome-setup"),
    ("outcome", "collect", "outcome-collect"),
    ("outcome", "run", "outcome-run"),
    ("outcome", "judge", "outcome-judge"),
    ("outcome", "selftest", "outcome-selftest"),
    ("outcome", "node-tests", "outcome-node-tests"),
    ("outcome", "grade-tree", "outcome-grade-tree"),
    ("outcome", "read-run", "outcome-read-run"),
    ("outcome", "git-state", "outcome-git-state"),
    ("outcome", "copy-deliverable", "outcome-copy-deliverable"),
    ("outcome", "blind", "outcome-blind"),
    ("outcome", "judge-scores", "outcome-judge-scores"),
    ("outcome", "judge-report", "outcome-judge-report"),
    ("outcome", "judge-score-attempts", "outcome-judge-score-attempts"),
    ("outcome", "judge-preview", "outcome-judge-preview"),
    ("outcome", "judge-reparse", "outcome-judge-reparse"),
    ("outcome", "replay-seal", "outcome-replay-seal"),
    ("outcome", "replay", "outcome-replay"),
    ("outcome", "replay-isolated", "outcome-replay-isolated"),
];

fn native_subcommand(target: &str, action: &str) -> Option<&'static str> {
    NATIVE_EVALUATORS.iter().find_map(|&(t, a, sub)| (t == target && a == action).then_some(sub))
}

fn evaluator_text(result: Result<String, String>) -> (u8, String, String) {
    match result {
        Ok(stdout) => (0, stdout, String::new()),
        Err(error) => (2, String::new(), format!("error: {error}\n")),
    }
}

fn evaluator_json(result: Result<Value, String>) -> (u8, String, String) {
    evaluator_text(result.map(|value| dmb_core::json::to_pretty(&value) + "\n"))
}

fn native_evaluator(root: &Path, sub: &str, args: &[String]) -> (u8, String, String) {
    match sub {
        "workflows-refresh" => evaluator_text(crate::workflow_inventory::refresh_sources(root, args)),
        "workflows-check-live" => match crate::workflow_inventory::check_live(root, args) {
            Ok((success, stdout)) => (u8::from(!success), stdout, String::new()),
            Err(error) => evaluator_text(Err(error)),
        },
        "workflows-validate" | "workflows-report" if args.is_empty() => workflow_read(root, sub),
        "workflows-validate" | "workflows-report" => (2, String::new(), format!("verify-control {sub}: unexpected arguments\n")),
        "review-prepare" | "review-score" | "review-adjudicate" => review_output(root, sub, args),
        "review-run" => crate::review_live::command(root, args),
        "review-reproduce" => crate::review_reproduce::command(root, args),
        "review-incremental" => evaluator_json(crate::review_score::incremental_command(root, args)),
        "review-bind-change" => evaluator_json(crate::review_score::bind_change_command(root, args)),
        "review-reliability" => evaluator_json(crate::review_score::reliability_command(root, args)),
        "review-rereview" => match crate::review_score::convergence_command(root, args) {
            Ok(value) => (u8::from(value["converged"] != true), dmb_core::json::to_pretty(&value) + "\n", String::new()),
            Err(error) => evaluator_json(Err(error)),
        },
        "outcome-selftest" => {
            let task = match args {
                [] => "billsplit",
                [flag, task] if flag == "--task" => task,
                _ => return (2, String::new(), "error: expected [--task TASK]\n".into()),
            };
            match crate::outcome_freeze::selftest(root, task) {
                Ok(stdout) => (0, stdout, String::new()),
                Err(error) => (1, String::new(), format!("error: {error}\n")),
            }
        }
        "outcome-setup" => evaluator_text(crate::outcome_setup::command(root, args)),
        "outcome-collect" => match crate::outcome_setup::collect_command(root, args) {
            Ok((stdout, stderr)) => (0, stdout, stderr),
            Err(error) => evaluator_text(Err(error)),
        },
        "outcome-run" | "outcome-judge" => crate::outcome_live::command(root, sub, args),
        "outcome-judge-preview" => evaluator_text(crate::outcome_judge_scores::preview_command(root, args)),
        "outcome-judge-reparse" => evaluator_text(crate::outcome_judge_scores::reparse_judges(root, args)),
        "outcome-finalize-judges" => evaluator_text(crate::outcome_judge_scores::finalize_judges(root, args)),
        "outcome-judge-report" => evaluator_text(crate::outcome_judge_scores::report_command(root, args)),
        "outcome-judge-score-attempts" => evaluator_text(crate::outcome_judge_scores::score_live_judges(root, args)),
        "outcome-judge-scores" => evaluator_json(crate::outcome_judge_scores::command(args)),
        "outcome-finalize-collection" => evaluator_text(crate::outcome_setup::finalize_collection(root, args)),
        "outcome-publish-collection" => match crate::outcome_setup::publish_collection(root, args) {
            Ok(warning) => (0, String::new(), warning),
            Err(error) => evaluator_text(Err(error)),
        },
        "outcome-prepare-collection" => evaluator_text(crate::outcome_setup::prepare_collection(root, args).map(|value| value.to_string() + "\n")),
        "outcome-blind" if args.is_empty() => evaluator_json(crate::outcome_setup::blind_from_stdin()),
        "outcome-blind" => evaluator_text(Err("expected a blinding packet on stdin".into())),
        "outcome-copy-deliverable" => evaluator_text(crate::outcome_freeze::copy_deliverable_command(root, args).map(|()| String::new())),
        "outcome-git-state" => evaluator_json(crate::outcome_freeze::git_state_command(root, args)),
        "outcome-read-run" => evaluator_json(crate::outcome_events::command(root, args)),
        "outcome-judge-inputs" => evaluator_text(crate::outcome_events::judge_inputs(root, args).map(|value| value.to_string() + "\n")),
        "outcome-runtime-config" => evaluator_text(crate::outcome_setup::runtime_config(root, args)),
        "outcome-local-image" => evaluator_text(crate::outcome_setup::local_image(root, args)),
        "outcome-replay-container" => evaluator_json(crate::outcome_replay::command(root, args)),
        "outcome-replay-stage" => evaluator_json(crate::outcome_replay::stage_command(root, args)),
        "outcome-replay-output-digest" if args.is_empty() => evaluator_text(crate::outcome_replay::output_digest()),
        "outcome-replay-output-digest" => evaluator_text(Err("expected a JSON string on stdin".into())),
        "outcome-replay-inventory" => evaluator_json(crate::outcome_replay::inventory_command(root, args)),
        "outcome-replay-receipt" => evaluator_json(crate::outcome_replay::receipt_command(root, args)),
        "outcome-replay-seal" => evaluator_json(crate::outcome_replay::seal_command(root, args)),
        "outcome-replay" => evaluator_json(crate::outcome_replay::replay_command(root, args)),
        "outcome-replay-isolated" => evaluator_json(crate::outcome_replay::isolated_command(root, args)),
        "outcome-replay-binding" => evaluator_json(crate::outcome_replay::binding_command(root, args)),
        "outcome-replay-attempt" if args.is_empty() => evaluator_json(crate::outcome_replay::attempt_from_stdin(root)),
        "outcome-replay-attempt" => evaluator_text(Err("expected a replay attempt packet on stdin".into())),
        "impact-trace" => evaluator_json(crate::outcome_events::impact_trace(root, args)),
        "impact-attempt" => evaluator_json(crate::outcome_live::impact_attempt(root, args)),
        "impact-delivery" => evaluator_json(crate::outcome_live::impact_delivery(root, args)),
        "impact-skill-snapshot" => evaluator_json(crate::outcome_setup::impact_skill_snapshot(root, args)),
        "outcome-audit" => evaluator_json(crate::outcome_audit::audit_packet(args)),
        "impact-schedule" => evaluator_json(crate::impact_schedule::command(root, args)),
        "impact-failures" => crate::impact_failures::command(root, args),
        "impact-shadow" if args.is_empty() => evaluator_json(crate::impact_shadow::from_stdin()),
        "impact-shadow" => evaluator_text(Err("expected a shadow comparison on stdin".into())),
        "impact-calibration" if args.is_empty() => evaluator_json(crate::impact_calibration::from_stdin()),
        "impact-calibration" => evaluator_text(Err("expected calibration rows on stdin".into())),
        "impact-arm-summary" if args.is_empty() => evaluator_json(crate::impact_summary::from_stdin(root)),
        "impact-arm-summary" => evaluator_text(Err("expected impact rows and notes on stdin".into())),
        "impact-grade" if args.is_empty() => evaluator_json(crate::impact_grade::from_stdin(root)),
        "impact-grade" => evaluator_text(Err("expected an impact grading packet on stdin".into())),
        "outcome-replay-grade" if args.is_empty() => evaluator_json(crate::outcome_replay::grade_from_stdin()),
        "outcome-replay-grade" => evaluator_text(Err("expected a replay grading packet on stdin".into())),
        "outcome-snapshot-tree" => evaluator_text(crate::outcome_freeze::snapshot_command(root, args).map(|mut stdout| { stdout.push('\n'); stdout })),
        "outcome-grade-and-stage" => evaluator_text(crate::outcome_freeze::grade_and_stage_command(root, args).map(|value| value.to_string() + "\n")),
        "outcome-grade-tree" => evaluator_json(crate::outcome_freeze::grade_command(root, args)),
        "outcome-node-tests" => evaluator_json(crate::outcome_freeze::node_tests_command(root, args)),
        "outcome-freeze" => {
            let result = match args {
                [task] => crate::outcome_freeze::freeze(root, &root.join(task)),
                _ => Err("expected TASK_DIRECTORY".into()),
            };
            evaluator_json(result)
        }
        "outcome-parse-tap" | "outcome-verdict" | "outcome-oracle-digest" => {
            if !args.is_empty() {
                return (2, String::new(), "error: expected an outcome JSON packet on stdin\n".into());
            }
            let result = match sub {
                "outcome-verdict" => crate::outcome_tap::verdict_from_stdin(),
                "outcome-oracle-digest" => crate::outcome_tap::digest_from_stdin(),
                _ => crate::outcome_tap::from_stdin(),
            };
            evaluator_json(result)
        }
        _ => workflow_action(root, sub, args),
    }
}

pub fn run_verify_control(args: &[String]) -> ExitCode {
    if args.is_empty() || matches!(args[0].as_str(), "-h" | "--help" | "help") {
        println!(
            "Usage:\n\
  dmb verify-control doctor [--root DIR]\n\
  dmb verify-control outcome-collect [--root DIR] [--task TASK] [--run-id ID]\n\
  dmb verify-control outcome-run [--root DIR] --model MODEL [--task TASK] [--run-id ID]\n\
  dmb verify-control outcome-judge [--root DIR] --judge-model MODEL --judge-model MODEL [--task TASK] [--run-id ID]\n\
  dmb verify-control outcome-judge-reparse [--root DIR] [--task TASK] [--run-id ID]\n\
  dmb verify-control review-prepare [--root DIR] [--corpus FILE]\n\
  dmb verify-control review-run [--root DIR] --model MODEL [--mode diff-only|enriched] [--split calibration|holdout]\n\
  dmb verify-control review-score [--root DIR] RUN ADJUDICATION\n\
  dmb verify-control review-reproduce [--root DIR] RUN --repo DIR --plan FILE --approve-sha256 HASH\n\
  dmb verify-control review-adjudicate [--root DIR] RUN --out OUTPUT\n\
  dmb verify-control review-incremental [--root DIR] --previous FILE --binding FILE [--findings FILE] [--out FILE]\n\
  dmb verify-control review-reliability [--root DIR] RUN ADJUDICATION [--reproduction FILE] [--out FILE]\n\
  dmb verify-control impact-schedule [--root DIR] <status|cancel> --id ID\n\
  dmb verify-control impact-failures [--root DIR] --store FILE <summary|task --task ID>\n\
  dmb verify-control impact-attempt [--root DIR] RUN_DIRECTORY --allow-model-runs < packet.json\n\
  dmb verify-control impact-delivery [--root DIR] DISPATCH_ID [--allow-model-runs] < packet.json\n\
  dmb verify-control review-rereview --stdin\n\
  dmb verify-control review-rereview [--root DIR] --previous FILE --binding FILE --findings FILE --scope PATH [--resolution FILE] [--max-rounds N] [--out FILE]\n\
  dmb verify-control review-bind-change [--root DIR] --repo DIR --base OID --head OID --dependencies FILE [--context PATH] [--file-dependencies FILE] [--out FILE]\n\
  dmb verify-control workflows-validate [--root DIR]\n\
  dmb verify-control workflows-check-live [--root DIR] [--json] [--strict] [--out FILE]\n\
  dmb verify-control workflows-refresh [--root DIR] [--out DIRECTORY]\n\
  dmb verify-control workflows-report [--root DIR]\n\
  dmb verify-control workflows-prepare [--root DIR] SCENARIO --id ID --ref REF\n\
  dmb verify-control workflows-capture [--root DIR] --id ID --model MODEL [--phase N] [--timeout SECONDS] -- COMMAND ...\n\
  dmb verify-control workflows-probe [--root DIR] --id ID [--output-name NAME]\n\
  dmb verify-control workflows-collect [--root DIR] --id ID [--assessment FILE]\n\
  dmb verify-control run --id <slug> [check|outcome|review|workflows|impact] [--root DIR] [-- args...]"
        );
        return ExitCode::SUCCESS;
    }

    let sub = args[0].as_str();
    let rest = &args[1..];
    match sub {
        _ if matches!(sub, "impact-failures" | "outcome-prepare-collection" | "outcome-finalize-collection" | "outcome-publish-collection" | "outcome-snapshot-tree" | "outcome-grade-and-stage" | "outcome-finalize-judges" | "outcome-judge-inputs" | "outcome-runtime-config" | "outcome-local-image" | "outcome-replay-container" | "outcome-replay-stage" | "outcome-replay-inventory" | "outcome-replay-output-digest" | "outcome-replay-receipt" | "outcome-replay-grade" | "outcome-replay-binding" | "outcome-replay-attempt") || NATIVE_EVALUATORS.iter().any(|&(_, _, name)| name == sub) => {
            let (root_arg, inputs) = match rest {
                [flag, dir, inputs @ ..] if flag == "--root" && !dir.is_empty() && !dir.starts_with('-') => (Some(dir.as_str()), inputs),
                [flag, ..] if flag == "--root" => {
                    eprintln!("verify-control {sub}: expected --root DIR");
                    return ExitCode::from(2);
                }
                _ => (None, rest),
            };
            let (code, stdout, stderr) = native_evaluator(&find_repo_root(root_arg), sub, inputs);
            print!("{stdout}");
            eprint!("{stderr}");
            ExitCode::from(code)
        }
        "doctor" => {
            let mut root_arg: Option<String> = None;
            let mut i = 0;
            while i < rest.len() {
                if rest[i] == "--root" && root_arg.is_none() && rest.get(i + 1).is_some_and(|v| !v.is_empty() && !v.starts_with('-')) {
                    root_arg = Some(rest[i + 1].clone());
                    i += 2;
                } else {
                    eprintln!("verify-control doctor: expected [--root DIR]");
                    return ExitCode::from(2);
                }
            }
            let root = find_repo_root(root_arg.as_deref());
            let rep = verify_doctor(&root);
            println!("{}", dmb_core::json::to_pretty(&rep));
            if rep.get("ready").and_then(Value::as_bool).unwrap_or(false) {
                ExitCode::SUCCESS
            } else {
                ExitCode::FAILURE
            }
        }
        "run" => {
            let mut id = String::new();
            let mut root_arg: Option<String> = None;
            let mut target = String::new();
            let mut extra: Vec<String> = Vec::new();
            let mut i = 0;
            while i < rest.len() {
                if rest[i] == "--" {
                    extra.extend_from_slice(&rest[i + 1..]);
                    break;
                } else if rest[i] == "--id" && id.is_empty() && i + 1 < rest.len() {
                    id = rest[i + 1].clone();
                    i += 2;
                } else if rest[i] == "--root" && root_arg.is_none() && rest.get(i + 1).is_some_and(|v| !v.is_empty() && !v.starts_with('-')) {
                    root_arg = Some(rest[i + 1].clone());
                    i += 2;
                } else if target.is_empty() && !rest[i].starts_with('-') {
                    target = rest[i].clone();
                    i += 1;
                } else {
                    eprintln!("verify-control run: invalid option {}; pass runner arguments after --", rest[i]);
                    return ExitCode::from(2);
                }
            }
            if !dpats().slug_id_re.is_match(&id) {
                eprintln!("verify-control run: --id must be a lowercase project slug");
                return ExitCode::from(2);
            }
            if target.is_empty() {
                target = "check".to_string();
            }
            if target == "check" && !extra.is_empty() {
                eprintln!("verify-control check takes no extra arguments");
                return ExitCode::from(2);
            }
            if !matches!(target.as_str(), "check" | "outcome" | "review" | "workflows" | "impact") {
                eprintln!(
                    "verify-control run: target must be one of check, outcome, review, workflows, impact"
                );
                return ExitCode::from(2);
            }
            let root = find_repo_root(root_arg.as_deref());
            let dest = root.join(".scratch/evidence").join(&id);
            if dest.exists() {
                eprintln!(
                    "verify-control run: evidence dir {} already exists",
                    dest.display()
                );
                return ExitCode::FAILURE;
            }
            if let Err(e) = fs::create_dir_all(&dest) {
                eprintln!("verify-control run: failed creating evidence dir: {e}");
                return ExitCode::FAILURE;
            }
            let temp = root.join(".scratch/tmp");
            let _ = fs::create_dir_all(&temp);

            let (code, stdout, stderr, cmd_list) =
                execute_verify_target(&target, &root, &temp, &extra);

            let _ = atomic_write_text(
                &dest.join("command.json"),
                &format!("{}\n", dmb_core::json::to_pretty(&cmd_list)),
            );
            let _ = atomic_write_text(&dest.join("stdout.txt"), &stdout);
            let _ = atomic_write_text(&dest.join("stderr.txt"), &stderr);
            let _ = atomic_write_text(
                &dest.join("result.json"),
                &format!("{}\n", serde_json::to_string(&json!({"exit": code})).expect("valid json")),
            );
            println!(
                "{}",
                serde_json::to_string(&json!({
                    "exit": code,
                    "evidence": dest.to_string_lossy(),
                }))
                .expect("valid json")
            );
            if code == 0 {
                ExitCode::SUCCESS
            } else {
                ExitCode::from((code.clamp(1, 255)) as u8)
            }
        }
        other => {
            eprintln!("verify-control: unknown subcommand {other:?}");
            ExitCode::from(2)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use uuid::Uuid;

    fn sample_brand(slug: &str, name: &str, cmd: &str, main_skill: &str, stack: &str, env_p: &str, trig: &str, repo: &str, hp: &str, author: &str, aurl: &str, supp: &str) -> BrandSpec {
        BrandSpec {
            name: name.into(),
            display_name: name.into(),
            slug: slug.into(),
            command_name: cmd.into(),
            main_skill_name: main_skill.into(),
            stack_skill_name: stack.into(),
            env_prefix: env_p.into(),
            bot_trigger: trig.into(),
            tagline: "test tagline".into(),
            description: format!("{name} bots."),
            author: BrandAuthor { name: author.into(), url: aurl.into() },
            homepage: hp.into(),
            repo: repo.into(),
            support_url: supp.into(),
            colors: BrandColors {
                primary: "#6d28d9".into(),
                accent: "#a78bfa".into(),
                background: "#0b1220".into(),
                surface: "#111b2f".into(),
                text: "#e6edf3".into(),
                muted: "#9fb0c8".into(),
            },
            logo: "logo.svg".into(),
            favicon: "favicon.svg".into(),
            owner: repo.split('/').next().unwrap().into(),
            logo_path: PathBuf::new(),
            favicon_path: PathBuf::new(),
        }
    }

    #[test]
    fn test_rebrand_token_order_prose_and_html_json_ld() {
        let mut src = sample_brand(
            "deepmodebot", "deepmodebot", "deep", "deepmodebot", "deep-stack",
            "DEEPMODEBOT", "@deepmodebot", "TimothyVang/deepmodebot",
            "https://timothyvang.github.io/deepmodebot/", "Timothy Vang",
            "https://github.com/TimothyVang", "https://github.com/TimothyVang/deepmodebot/issues",
        );
        src.display_name = "Deepmodebot".into();
        let dst = sample_brand(
            "zeta-review", "Zeta Review", "z", "zeta", "zeta-stack",
            "ZETA", "/zeta-bot", "zeta-co/zeta-review",
            "https://zeta.example/", "Zeta Inc.",
            "https://zeta.example", "https://zeta.example/help",
        );
        let rb = Rebrand::new(src, dst);

        assert_eq!(rb.text("/deepmodebot:deep fix it", false), "/zeta-review:z fix it");
        assert_eq!(rb.text("/deepmodebot:review-pr 42", false), "/zeta-review:review-pr 42");
        assert_eq!(rb.text("`$deepmodebot`", false), "`$zeta`");
        assert_eq!(rb.text("run `/deep` or /deep.", false), "run `/z` or /z.");
        assert_eq!(rb.text("comment `@deepmodebot continue`", false), "comment `/zeta-bot continue`");
        assert_eq!(rb.text("skill://deepmodebot and skill://deep-stack", false), "skill://zeta and skill://zeta-stack");
        assert_eq!(rb.text("DEEPMODEBOT_CONFIG_DIR and export_deepmodebot.py", false), "ZETA_CONFIG_DIR and export_zeta_review.py");
        assert_eq!(
            rb.text("deepmodebot is a plugin. Deepmodebot's gates win. A deep model goes deep.", true),
            "Zeta Review is a plugin. Zeta Review's gates win. A deep model goes deep."
        );
    }

    #[test]
    fn test_whitelabel_dry_run_apply_and_evidence_immutability() {
        let tmp = std::env::temp_dir().join(format!("dmb-wl-test-{}", Uuid::new_v4()));
        let src = tmp.join("src");
        let out = tmp.join("out");
        let dst_dir = tmp.join("zeta");
        fs::create_dir_all(src.join("brand")).unwrap();
        fs::create_dir_all(&dst_dir).unwrap();

        let mut src_spec = sample_brand(
            "deepmodebot", "deepmodebot", "deep", "deepmodebot", "deep-stack",
            "DEEPMODEBOT", "@deepmodebot", "TimothyVang/deepmodebot",
            "https://timothyvang.github.io/deepmodebot/", "Timothy Vang",
            "https://github.com/TimothyVang", "https://github.com/TimothyVang/deepmodebot/issues",
        );
        src_spec.display_name = "Deepmodebot".into();
        let dst_spec = sample_brand(
            "zeta-review", "Zeta Review", "z", "zeta", "zeta-stack",
            "ZETA", "/zeta-bot", "zeta-co/zeta-review",
            "https://zeta.example/", "Zeta Inc.",
            "https://zeta.example", "https://zeta.example/help",
        );

        for (dir, spec) in [(&src.join("brand"), &src_spec), (&dst_dir, &dst_spec)] {
            fs::write(dir.join("logo.svg"), "<svg></svg>\n").unwrap();
            fs::write(dir.join("favicon.svg"), "<svg></svg>\n").unwrap();
            fs::write(dir.join("brand.json"), dmb_core::json::to_pretty(&brand_to_json(spec))).unwrap();
        }
        fs::create_dir_all(src.join("plugins/deepmodebot/commands")).unwrap();
        fs::create_dir_all(src.join("docs/evidence/pilot")).unwrap();
        fs::write(src.join("LICENSE"), "MIT License\nCopyright Timothy Vang").unwrap();
        fs::write(src.join("NOTICE.md"), "# Notices\n| `plugins/deepmodebot/` | MIT |\n").unwrap();
        fs::write(src.join("README.md"), "# deepmodebot\n\nRun `/deep`. By TimothyVang.\n").unwrap();
        fs::write(src.join("plugins/deepmodebot/commands/deep.md"), "Read `skill://deepmodebot`.\n").unwrap();
        let ev_payload = b"deepmodebot: PR #19 original observation\r\n";
        fs::write(src.join("docs/evidence/pilot/observed.txt"), ev_payload).unwrap();

        let dry = build_whitelabel(&dst_dir.join("brand.json"), &out, &src, true, false).unwrap();
        assert_eq!(dry.mode, "dry-run");
        assert!(!out.exists());

        let applied = build_whitelabel(&dst_dir.join("brand.json"), &out, &src, false, true).unwrap();
        assert_eq!(applied.leftovers, Vec::<String>::new());
        assert!(out.join("plugins/zeta-review/commands/z.md").is_file());
        assert_eq!(
            fs::read(out.join("docs/evidence/pilot/observed.txt")).unwrap(),
            ev_payload
        );
        assert!(out.join("docs/images/og.png").is_file());
        assert!(fs::read(out.join("docs/images/og.png")).unwrap().starts_with(b"\x89PNG\r\n\x1a\n"));

        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn test_eval_routing_normalization_and_answer_parsing() {
        assert_eq!(normalize_route("`skill://deepmodebot/bug-fix.md`"), "bug-fix");
        assert_eq!(normalize_size(Some("`m`")), "M");
        assert_eq!(normalize_size(Some("NONE")), "none");
        let parsed = parse_routing_answer("Thinking...\n{\"route\": \"pr-review\", \"size\": \"none\"}").unwrap();
        assert_eq!(parsed, ("pr-review".into(), "none".into()));
    }

    #[test]
    fn test_repo_check_detects_banned_and_passes_clean_fixture() {
        let tmp = std::env::temp_dir().join(format!("dmb-check-test-{}", Uuid::new_v4()));
        fs::create_dir_all(tmp.join("plugins/demo/skills/demo")).unwrap();
        fs::write(
            tmp.join("plugins/demo/skills/demo/SKILL.md"),
            "---\nname: demo\ndescription: demo skill\n---\n# Demo\n",
        )
        .unwrap();
        let clean = run_repo_check(&tmp, false);
        assert!(clean.ok, "unexpected problems: {:?}", clean.problems);

        fs::write(tmp.join("bad.md"), "mentions greptile here\n").unwrap();
        let bad = run_repo_check(&tmp, false);
        assert!(!bad.ok);
        assert!(bad.problems.iter().any(|p| p.contains("banned name")));
        let _ = fs::remove_dir_all(&tmp);
    }
}
