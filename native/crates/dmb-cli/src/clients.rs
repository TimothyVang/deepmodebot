use crate::tree::{mirror, tree_diffs};
use dmb_core::process::CmdResult;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::fs;
use std::path::{Path, PathBuf};

pub const MARKETPLACE: &str = "deepmodebot";
pub const PLUGIN: &str = "deepmodebot";
pub const PLUGIN_ID: &str = "deepmodebot@deepmodebot";

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ClientResult {
    pub id: String,
    pub ok: bool,
    pub detail: String,
}

#[derive(Debug, Clone, Copy)]
pub struct ClientMeta {
    pub id: &'static str,
    pub label: &'static str,
    pub bin: &'static str,
}

pub const CLIENTS: &[ClientMeta] = &[
    ClientMeta { id: "claude", label: "Claude Code", bin: "claude" },
    ClientMeta { id: "omp", label: "omp", bin: "omp" },
    ClientMeta { id: "codex", label: "Codex", bin: "codex" },
    ClientMeta { id: "agy", label: "Google Antigravity", bin: "agy" },
];

pub fn client_by_id(id: &str) -> Option<ClientMeta> {
    CLIENTS.iter().copied().find(|c| c.id == id)
}

pub fn prune_stale_omp_shadows(skills_dir: &Path) -> Vec<String> {
    let mut removed = Vec::new();
    for name in [PLUGIN, "deep-mode"] {
        let p = skills_dir.join(name);
        if p.exists() {
            let _ = fs::remove_dir_all(&p);
            removed.push(name.to_string());
        }
    }
    removed
}

pub fn install_omp_contain_extension(pkg_root: &Path, home: &Path) -> bool {
    let src = pkg_root
        .join("plugins")
        .join(PLUGIN)
        .join("skills")
        .join(PLUGIN)
        .join("assets")
        .join("contain")
        .join("omp-contain-link.ts");
    let ext_dir = home.join(".omp").join("agent").join("extensions");
    if !src.is_file() || !ext_dir.is_dir() {
        return false;
    }
    let dst = ext_dir.join("omp-contain-link.ts");
    if ext_dir.join("omp-contain-link.ts.disabled").exists() && !dst.exists() {
        return false;
    }
    let Ok(src_bytes) = fs::read(&src) else {
        return false;
    };
    if fs::read(&dst).ok().as_deref() == Some(src_bytes.as_slice()) {
        return false;
    }
    dmb_core::paths::atomic_write_bytes(&dst, &src_bytes).is_ok()
}

fn cache_dirs_for_client(id: &str, version: &str, home: &Path) -> Vec<PathBuf> {
    match id {
        "claude" => vec![home.join(".claude/plugins/cache").join(MARKETPLACE).join(PLUGIN).join(version)],
        "codex" => vec![home.join(".codex/plugins/cache").join(MARKETPLACE).join(PLUGIN).join(version)],
        "omp" => vec![
            home.join(".omp/plugins/cache/plugins").join(format!("{MARKETPLACE}___{PLUGIN}___{version}")),
            home.join(".omp/agent/plugins/cache/plugins").join(format!("{MARKETPLACE}___{PLUGIN}___{version}")),
        ],
        _ => Vec::new(),
    }
}

fn sync_client_cache(id: &str, pkg_root: &Path, version: &str, home: &Path) -> Result<usize, String> {
    let src = pkg_root.join("plugins").join(PLUGIN);
    if !src.is_dir() {
        return Err(format!("plugin source missing: {}", src.display()));
    }
    let mut updated = 0;
    for dir in cache_dirs_for_client(id, version, home) {
        if !dir.exists() {
            continue;
        }
        let nested = dir.join("plugins").join(PLUGIN);
        let dst = if nested.exists() { nested } else { dir };
        if !tree_diffs(&src, &dst, 5).is_empty() {
            mirror(&src, &dst).map_err(|e| format!("cannot sync {}: {e}", dst.display()))?;
            let differences = tree_diffs(&src, &dst, 1);
            if !differences.is_empty() {
                return Err(format!("cache mismatch after sync at {}: {}", dst.display(), differences[0]));
            }
            updated += 1;
        }
    }
    Ok(updated)
}

fn inventory_runtime_paths<'a>(id: &str, plugin: Option<&'a Value>) -> Result<Vec<&'a Path>, &'static str> {
    let field = match id {
        "agy" => "path",
        "claude" | "omp" => "installPath",
        _ => return Ok(Vec::new()),
    };
    let absolute = |value: &'a Value| value.as_str().map(Path::new).filter(|path| path.is_absolute());
    let plugin = plugin.ok_or("installed plugin not listed")?;
    let path = plugin.get(field).and_then(absolute).ok_or("inventory did not provide an absolute plugin path")?;
    let mut paths = vec![path];
    if id == "claude" {
        if let Some(folder) = plugin.get("readFromFolder") {
            let folder = absolute(folder).ok_or("inventory did not provide an absolute readFromFolder path")?;
            if path != folder {
                paths.push(folder);
            }
        }
    }
    Ok(paths)
}

pub fn runtime_diffs(id: &str, pkg_root: &Path, version: &str, home: &Path, plugin: Option<&Value>) -> Vec<String> {
    let src = pkg_root.join("plugins").join(PLUGIN);
    let active = match inventory_runtime_paths(id, plugin) {
        Ok(paths) => paths,
        Err(error) => return vec![error.into()],
    };
    if !active.is_empty() {
        return active.into_iter().flat_map(|dst| {
            tree_diffs(&src, dst, 5).into_iter().map(move |diff| format!("{}: {diff}", dst.display()))
        }).collect();
    }
    let mut diffs = Vec::new();
    let dirs = cache_dirs_for_client(id, version, home);
    if !dirs.is_empty() && !dirs.iter().any(|dir| dir.exists()) {
        diffs.push("managed cache not found".to_string());
    }
    for dir in dirs {
        if dir.exists() {
            let nested = dir.join("plugins").join(PLUGIN);
            let dst = if nested.exists() { nested } else { dir };
            for diff in tree_diffs(&src, &dst, 5) {
                diffs.push(format!("{}: {diff}", dst.display()));
            }
        }
    }
    diffs
}

fn norm(p: &Path) -> String {
    dmb_core::paths::real_path(p)
        .to_string_lossy()
        .replace('\\', "/")
        .trim_end_matches('/')
        .to_ascii_lowercase()
}

fn mentions(val: &Value, pkg_root: &Path) -> bool {
    let s = serde_json::to_string(val)
        .unwrap_or_default()
        .replace("\\\\", "/")
        .to_ascii_lowercase();
    s.contains(&norm(pkg_root))
}

fn fail(id: &str, step: &str, r: &CmdResult) -> ClientResult {
    let lines: Vec<&str> = r.out.split('\n').collect();
    let tail = lines
        .iter()
        .rev()
        .take(3)
        .copied()
        .collect::<Vec<_>>()
        .into_iter()
        .rev()
        .collect::<Vec<_>>()
        .join(" ");
    let clipped: String = tail.chars().take(300).collect();
    ClientResult {
        id: id.to_string(),
        ok: false,
        detail: format!("{step} failed ({}): {clipped}", r.code),
    }
}

fn parse_json(text: &str) -> Option<Value> {
    dmb_core::json::parse_value(text)
}

fn run_json<F: Fn(&str, &[&str]) -> CmdResult>(run: &F, bin: &str, args: &[&str]) -> Option<Value> {
    let r = run(bin, args);
    if r.code != 0 {
        return None;
    }
    parse_json(&r.stdout)
}

pub fn installed_plugins<'a>(id: &'a str, inventory: &'a Value) -> Result<impl Iterator<Item = &'a Value> + Clone, &'static str> {
    let entries = match id {
        "claude" | "agy" => inventory.as_array(),
        "omp" => inventory.get("marketplace").and_then(Value::as_array),
        "codex" => inventory.get("installed").and_then(Value::as_array),
        _ => None,
    }.ok_or("unexpected plugin inventory format")?;
    let (key, identity) = match id {
        "agy" => ("name", PLUGIN),
        "codex" => ("pluginId", PLUGIN_ID),
        _ => ("id", PLUGIN_ID),
    };
    let found = entries.iter().filter(move |p| p.get(key).and_then(Value::as_str) == Some(identity));
    let omp_entries = |plugin: &'a Value| plugin.get("entries").and_then(Value::as_array);
    if id == "omp" && found.clone().any(|plugin| omp_entries(plugin).is_none()) {
        return Err("unexpected omp plugin entries format");
    }
    Ok(found.flat_map(move |plugin| {
        if id == "omp" {
            omp_entries(plugin).map(Vec::as_slice).unwrap_or_default()
        } else {
            std::slice::from_ref(plugin)
        }
    }))
}

pub fn installed_version<F: Fn(&str, &[&str]) -> CmdResult>(id: &str, run: &F) -> Option<String> {
    let client = client_by_id(id)?;
    let inventory = run_json(run, client.bin, &["plugin", "list", "--json"])?;
    let plugin = if id == "omp" {
        let group = inventory.get("marketplace")?.as_array()?.iter()
            .find(|entry| entry.get("id").and_then(Value::as_str) == Some(PLUGIN_ID))?;
        group.get("entries")?.as_array()?.first()?
    } else {
        installed_plugins(id, &inventory).ok()?.next()?
    };
    plugin.get("version")?.as_str().map(str::to_string)
}

fn marketplace_source<F: Fn(&str, &[&str]) -> CmdResult>(id: &str, run: &F) -> Option<Value> {
    match id {
        "claude" => {
            let v = run_json(run, "claude", &["plugin", "marketplace", "list", "--json"])?;
            v.as_array()?
                .iter()
                .find(|m| m.get("name").and_then(Value::as_str) == Some(MARKETPLACE))
                .cloned()
        }
        "omp" => {
            let r = run("omp", &["plugin", "marketplace", "list"]);
            if r.code != 0 {
                return None;
            }
            for line in r.stdout.lines() {
                let trimmed = line.trim();
                if let Some(rest) = trimmed.strip_prefix("deepmodebot") {
                    if rest.starts_with(char::is_whitespace) {
                        return Some(Value::String(rest.trim().to_string()));
                    }
                }
            }
            None
        }
        "codex" => {
            let v = run_json(run, "codex", &["plugin", "marketplace", "list", "--json"])?;
            v.get("marketplaces")?
                .as_array()?
                .iter()
                .find(|m| m.get("name").and_then(Value::as_str) == Some(MARKETPLACE))
                .cloned()
        }
        _ => None,
    }
}

pub fn ensure_client<F: Fn(&str, &[&str]) -> CmdResult>(
    id: &str,
    run: &F,
    pkg_root: &Path,
    version: &str,
    home: &Path,
) -> ClientResult {
    if id == "agy" {
        return ensure_agy(run, pkg_root, version, home);
    }
    let Some(meta) = client_by_id(id) else {
        return ClientResult {
            id: id.to_string(),
            ok: false,
            detail: format!("unknown client: {id}"),
        };
    };
    let source = marketplace_source(id, run);
    let points_here = source.as_ref().map(|v| mentions(v, pkg_root)).unwrap_or(false);
    if source.is_some() && !points_here {
        let r = run(meta.bin, &["plugin", "marketplace", "remove", MARKETPLACE]);
        if r.code != 0 {
            return fail(id, "remove old marketplace", &r);
        }
    }
    let pkg_s = pkg_root.to_string_lossy().to_string();
    if !points_here {
        let r = run(meta.bin, &["plugin", "marketplace", "add", &pkg_s]);
        if r.code != 0 {
            return fail(id, "add marketplace", &r);
        }
    } else if id == "claude" || id == "omp" {
        let r = run(meta.bin, &["plugin", "marketplace", "update", MARKETPLACE]);
        if r.code != 0 {
            return fail(id, "refresh marketplace", &r);
        }
    }
    let before = installed_version(id, run);
    if before.as_deref() != Some(version) {
        let args: &[&str] = match (id, before.is_none()) {
            ("claude", true) => &["plugin", "install", PLUGIN_ID],
            ("claude", false) => &["plugin", "update", PLUGIN_ID],
            ("omp", true) => &["plugin", "install", PLUGIN_ID],
            ("omp", false) => &["plugin", "upgrade", PLUGIN],
            ("codex", _) => &["plugin", "add", PLUGIN_ID],
            _ => &[],
        };
        let step = if before.is_none() { "install" } else { "update" };
        let r = run(meta.bin, args);
        if r.code != 0 {
            return fail(id, step, &r);
        }
    }
    let after = installed_version(id, run);
    if after.as_deref() != Some(version) {
        return ClientResult {
            id: id.to_string(),
            ok: false,
            detail: format!(
                "installed version is {}, expected {version}",
                after.as_deref().unwrap_or("none")
            ),
        };
    }
    let synced = match sync_client_cache(id, pkg_root, version, home) {
        Ok(count) => count,
        Err(detail) => return ClientResult { id: id.to_string(), ok: false, detail },
    };
    let base = if before.as_deref() == Some(version) {
        format!("already {}", after.as_deref().unwrap_or(version))
    } else {
        format!(
            "{} -> {}",
            before.as_deref().unwrap_or("none"),
            after.as_deref().unwrap_or(version)
        )
    };
    let mut detail = if synced > 0 && before.as_deref() == Some(version) {
        format!("{base} (cache synced)")
    } else {
        base
    };
    if id == "omp" {
        let pruned = prune_stale_omp_shadows(&home.join(".omp/agent/skills"));
        if !pruned.is_empty() {
            detail = format!("{detail} (removed stale shadow: {})", pruned.join(", "));
        }
        if install_omp_contain_extension(pkg_root, home) {
            detail = format!("{detail} (omp-contain-link.ts installed)");
        }
    }
    ClientResult {
        id: id.to_string(),
        ok: true,
        detail,
    }
}

fn ensure_agy<F: Fn(&str, &[&str]) -> CmdResult>(
    run: &F,
    pkg_root: &Path,
    version: &str,
    home: &Path,
) -> ClientResult {
    let src = pkg_root.join("plugins").join(PLUGIN);
    let info = run_json(run, "agy", &["plugin", "list", "--json"]).and_then(|v| {
        v.as_array()?
            .iter()
            .find(|p| p.get("name").and_then(Value::as_str) == Some(PLUGIN))
            .cloned()
    });
    let dst = info
        .as_ref()
        .and_then(|p| p.get("path").and_then(Value::as_str))
        .map(PathBuf::from)
        .unwrap_or_else(|| home.join(".gemini/config/plugins").join(PLUGIN));
    if tree_diffs(&src, &dst, 5).is_empty() {
        return ClientResult {
            id: "agy".to_string(),
            ok: true,
            detail: format!("already {version} (files verified)"),
        };
    }
    let src_s = src.to_string_lossy().to_string();
    let r = run("agy", &["plugin", "install", &src_s]);
    let mut method = "agy plugin install";
    if r.code != 0 {
        let low = r.out.to_ascii_lowercase();
        let locked = low.contains("being used by another process")
            || low.contains("access is denied")
            || low.contains("ebusy")
            || low.contains("eperm");
        if !locked || !dst.exists() {
            return fail("agy", "agy plugin install", &r);
        }
        if let Err(e) = mirror(&src, &dst) {
            return ClientResult {
                id: "agy".to_string(),
                ok: false,
                detail: format!("agy is running and holds plugin files ({e}); close agy and it retries next hour"),
            };
        }
        method = "in-place copy (agy was running)";
    }
    let left = tree_diffs(&src, &dst, 5);
    if !left.is_empty() {
        return ClientResult {
            id: "agy".to_string(),
            ok: false,
            detail: format!(
                "files still differ after {method} ({}); retries next hour",
                left.join(", ")
            ),
        };
    }
    ClientResult {
        id: "agy".to_string(),
        ok: true,
        detail: format!("installed {version} via {method} (files verified)"),
    }
}

fn format_uninstall_failure(r1: &CmdResult, r2: &CmdResult) -> String {
    let d1: String = r1.out.trim().chars().take(160).collect();
    let d2: String = r2.out.trim().chars().take(160).collect();
    match (d1.is_empty(), d2.is_empty()) {
        (false, false) => format!("plugin uninstall failed ({d1}); marketplace remove failed ({d2})"),
        (false, true) => format!("plugin uninstall failed ({d1})"),
        (true, false) => format!("marketplace remove failed ({d2})"),
        (true, true) => format!(
            "plugin uninstall exited {} and marketplace remove exited {}",
            r1.code, r2.code
        ),
    }
}

pub fn uninstall_client<F: Fn(&str, &[&str]) -> CmdResult>(id: &str, run: &F) -> ClientResult {
    match id {
        "agy" => {
            let r = run("agy", &["plugin", "uninstall", PLUGIN]);
            let detail = if r.code == 0 {
                "removed plugin".to_string()
            } else {
                let trimmed = r.out.trim();
                if trimmed.is_empty() {
                    format!("agy plugin uninstall exited {}", r.code)
                } else {
                    trimmed.chars().take(200).collect()
                }
            };
            ClientResult {
                id: id.to_string(),
                ok: r.code == 0,
                detail,
            }
        }
        "claude" | "omp" | "codex" => {
            let meta = client_by_id(id).expect("checked invariant");
            let u_args: &[&str] = if id == "codex" {
                &["plugin", "remove", PLUGIN_ID]
            } else {
                &["plugin", "uninstall", PLUGIN_ID]
            };
            let r1 = run(meta.bin, u_args);
            let r2 = run(meta.bin, &["plugin", "marketplace", "remove", MARKETPLACE]);
            let ok = r1.code == 0 || r2.code == 0;
            let detail = if ok {
                "removed plugin and marketplace".to_string()
            } else {
                format_uninstall_failure(&r1, &r2)
            };
            ClientResult {
                id: id.to_string(),
                ok,
                detail,
            }
        }
        _ => ClientResult {
            id: id.to_string(),
            ok: false,
            detail: format!("unknown client: {id}"),
        },
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::cell::RefCell;

    #[test]
    fn doctor_checks_later_omp_groups_without_changing_installer_selection() {
        let inventory = serde_json::json!({"marketplace": [
            {"id": PLUGIN_ID, "entries": []},
            {"id": PLUGIN_ID, "entries": [{"version": "0.11.9"}]},
        ]});
        let run = |_: &str, _: &[&str]| ok_res(inventory.to_string());
        assert_eq!(installed_version("omp", &run), None);
        assert_eq!(installed_plugins("omp", &inventory).unwrap().next().unwrap()["version"], "0.11.9");
    }

    fn ok_res(out: impl Into<String>) -> CmdResult {
        let s = out.into();
        CmdResult { code: 0, stdout: s.clone(), stderr: String::new(), out: s }
    }

    #[test]
    fn claude_replaces_github_marketplace_and_updates() {
        let pkg = std::env::temp_dir().join(format!("dmb-fake-pkg-{}", dmb_core::crypto::random_hex(8)));
        fs::create_dir_all(pkg.join("plugins").join(PLUGIN)).unwrap();
        let calls = RefCell::new(Vec::<String>::new());
        let source = RefCell::new(Some(serde_json::json!({"source":"github","repo":"TimothyVang/deepmodebot"})));
        let installed = RefCell::new(Some("0.8.1".to_string()));
        let run = |_bin: &str, args: &[&str]| {
            let line = args.join(" ");
            calls.borrow_mut().push(line.clone());
            if line == "plugin marketplace list --json" {
                let arr = match &*source.borrow() {
                    Some(v) => {
                        let mut m = v.as_object().unwrap().clone();
                        m.insert("name".into(), Value::String("deepmodebot".into()));
                        Value::Array(vec![Value::Object(m)])
                    }
                    None => Value::Array(vec![]),
                };
                return ok_res(arr.to_string());
            }
            if line == "plugin list --json" {
                let arr = match &*installed.borrow() {
                    Some(v) => serde_json::json!([{"id": PLUGIN_ID, "version": v}]),
                    None => Value::Array(vec![]),
                };
                return ok_res(arr.to_string());
            }
            if line == "plugin marketplace remove deepmodebot" {
                *source.borrow_mut() = None;
            } else if line.starts_with("plugin marketplace add ") {
                *source.borrow_mut() = Some(serde_json::json!({"source":"directory","path": args.last().copied().unwrap_or("")}));
            } else if line == format!("plugin update {PLUGIN_ID}") {
                *installed.borrow_mut() = Some("0.9.0".to_string());
            }
            ok_res("")
        };
        let home = std::env::temp_dir().join(format!("dmb-home-claude-{}", std::process::id()));
        let res = ensure_client("claude", &run, &pkg, "0.9.0", &home);
        assert!(res.ok, "{}", res.detail);
        assert_eq!(res.detail, "0.8.1 -> 0.9.0");
        assert!(calls.borrow().iter().any(|c| c == "plugin marketplace remove deepmodebot"));
        assert!(calls.borrow().iter().any(|c| c == &format!("plugin update {PLUGIN_ID}")));
        fs::remove_dir_all(pkg).unwrap();
    }

    #[test]
    fn autonomy_install_cache_sync_reports_failed_copy() {
        let tmp = std::env::temp_dir().join(format!("dmb-cache-{}", dmb_core::crypto::random_hex(8)));
        let pkg = tmp.join("pkg");
        let src = pkg.join("plugins").join(PLUGIN).join("blocked");
        let home = tmp.join("home");
        let cache = cache_dirs_for_client("claude", "1.0", &home).remove(0);
        fs::create_dir_all(&src).unwrap();
        fs::write(src.join("runtime"), "new").unwrap();
        fs::create_dir_all(&cache).unwrap();
        fs::write(cache.join("blocked"), "existing file").unwrap();
        assert!(sync_client_cache("claude", &pkg, "1.0", &home).is_err());
        assert_eq!(fs::read_to_string(cache.join("blocked")).unwrap(), "existing file");
        fs::remove_dir_all(tmp).unwrap();
    }

    #[test]
    fn agy_falls_back_to_inplace_mirror_when_locked() {
        let tmp = std::env::temp_dir().join(format!("dmb-agy-lock-{}", std::process::id()));
        let _ = fs::remove_dir_all(&tmp);
        let pkg = tmp.join("pkg");
        let installed = tmp.join("installed");
        fs::create_dir_all(pkg.join("plugins/deepmodebot/skills")).unwrap();
        fs::write(pkg.join("plugins/deepmodebot/skills/a.md"), "new").unwrap();
        fs::create_dir_all(installed.join("skills")).unwrap();
        fs::write(installed.join("skills/a.md"), "old").unwrap();

        let run = |_bin: &str, args: &[&str]| {
            if args.get(1) == Some(&"list") {
                return ok_res(
                    serde_json::json!([{"name":"deepmodebot","version":"0.8.1","path": installed.to_string_lossy()}])
                        .to_string(),
                );
            }
            CmdResult {
                code: 1,
                stdout: String::new(),
                stderr: String::new(),
                out: "The process cannot access the file because it is being used by another process.".into(),
            }
        };
        let res = ensure_client("agy", &run, &pkg, "0.9.0", &tmp);
        assert!(res.ok, "{}", res.detail);
        assert!(res.detail.contains("in-place copy"));
        assert!(tree_diffs(&pkg.join("plugins/deepmodebot"), &installed, 5).is_empty());
        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn json_queries_use_stdout_only_and_require_exit_zero() {
        let polluted_ok = |_bin: &str, _args: &[&str]| CmdResult {
            code: 0,
            stdout: serde_json::json!([{"id": PLUGIN_ID, "version": "1.2.3"}]).to_string(),
            stderr: "WARN: noisy stderr banner\n".into(),
            out: "WARN: noisy stderr banner\n[{\"id\":\"deepmodebot@deepmodebot\",\"version\":\"1.2.3\"}]".into(),
        };
        assert_eq!(
            installed_version("claude", &polluted_ok).as_deref(),
            Some("1.2.3")
        );

        let nonzero = |_bin: &str, _args: &[&str]| CmdResult {
            code: 1,
            stdout: serde_json::json!([{"id": PLUGIN_ID, "version": "1.2.3"}]).to_string(),
            stderr: "boom".into(),
            out: "boom".into(),
        };
        assert_eq!(installed_version("claude", &nonzero), None);
    }

    #[test]
    fn omp_setup_installs_contain_extension_when_extensions_dir_exists() {
        let tmp = std::env::temp_dir().join(format!("dmb-omp-ext-{}", std::process::id()));
        let _ = fs::remove_dir_all(&tmp);
        let pkg = tmp.join("pkg");
        let home = tmp.join("home");
        let contain_src = pkg.join("plugins/deepmodebot/skills/deepmodebot/assets/contain");
        fs::create_dir_all(&contain_src).unwrap();
        fs::write(contain_src.join("omp-contain-link.ts"), "export default {};\n").unwrap();
        fs::create_dir_all(home.join(".omp/agent/extensions")).unwrap();

        let pkg_s = pkg.to_string_lossy().to_string();
        let run = |_bin: &str, args: &[&str]| {
            let line = args.join(" ");
            if line == "plugin marketplace list" {
                return ok_res(format!("deepmodebot  {pkg_s}\n"));
            }
            if line == "plugin list --json" {
                return ok_res(
                    serde_json::json!({"marketplace": [{"id": PLUGIN_ID, "entries": [{"version": "1.0.0"}]}]})
                        .to_string(),
                );
            }
            ok_res("")
        };
        let res = ensure_client("omp", &run, &pkg, "1.0.0", &home);
        assert!(res.ok, "{}", res.detail);
        let installed = home.join(".omp/agent/extensions/omp-contain-link.ts");
        assert!(installed.is_file(), "expected omp-contain-link.ts to be installed");
        assert_eq!(fs::read_to_string(&installed).unwrap(), "export default {};\n");

        fs::rename(&installed, installed.with_extension("ts.disabled")).unwrap();
        let res = ensure_client("omp", &run, &pkg, "1.0.0", &home);
        assert!(res.ok, "{}", res.detail);
        assert!(!installed.exists(), "a hook the user disabled is not reinstalled");
        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn uninstall_client_reports_real_error_details_when_commands_fail() {
        let fail_both = |_bin: &str, args: &[&str]| {
            let msg = if args.contains(&"marketplace") {
                "marketplace locked"
            } else {
                "plugin busy"
            };
            CmdResult {
                code: 1,
                stdout: String::new(),
                stderr: msg.into(),
                out: msg.into(),
            }
        };
        let claude_res = uninstall_client("claude", &fail_both);
        assert!(!claude_res.ok);
        assert!(claude_res.detail.contains("plugin busy"), "{}", claude_res.detail);
        assert!(claude_res.detail.contains("marketplace locked"), "{}", claude_res.detail);

        let fail_empty = |_bin: &str, _args: &[&str]| CmdResult {
            code: 2,
            stdout: String::new(),
            stderr: String::new(),
            out: String::new(),
        };
        let codex_res = uninstall_client("codex", &fail_empty);
        assert!(!codex_res.ok);
        assert!(codex_res.detail.contains("exited 2"), "{}", codex_res.detail);

        let agy_res = uninstall_client("agy", &fail_empty);
        assert!(!agy_res.ok);
        assert!(agy_res.detail.contains("exited 2"), "{}", agy_res.detail);
    }
}
