mod autoupdate;
mod clients;
mod concise;
mod deepwork;
mod frontdoor;
mod state;
mod tree;
mod version;
use dmb_core::paths::{deepmodebot_home, find_git_root, home_dir};
use dmb_core::process::{run_cmd, run_cmd_with_timeout, which};
use std::env;
use std::fs;
use std::io::{self, Write};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::Duration;

const PKG: &str = "deepmodebot";
const DOCTOR_PROBE_TIMEOUT: Duration = Duration::from_secs(8);

fn print_help() {
    println!(
        "deepmodebot {} (pure Rust multi-call binary `dmb` / `deepmode`) — install, enforce, and run deepmodebot with minimal RAM.\n\n\
         Usage: dmb <command> [args...]   (or: deepmode \"<prompt>\" | deepmode <command>)\n\n\
           run            Run a guarded durable turn via agy/claude/codex/omp/direct (streaming, --route, --sandbox, --dry-run)\n\
           watch-pr       Wait for checks on a pinned GitHub PR and report once\n\
           compact        Summarize a log from stdin, keeping failures and the final lines\n\
           status         Cockpit status: harnesses, Studio daemon, active/recent threads, and gate verdicts\n\
           attach         Inspect, follow live (-f), or send a follow-up prompt to a durable thread\n\
           threads        List, inspect (show), or delete local durable threads and worktrees\n\
           cancel         Cancel an active Studio run or recover a stale busy thread (--force-local)\n\
           start          Start or resume a Deepwork session (spec init/resume + workspace map + memory recall)\n\
           note           Log a typed hypothesis/probe/refuted/pivot entry into the active board journal\n\
           prove          Verify Spec-to-100 proof command(s) and refresh the code-quality diff receipt\n\
           checkpoint     Print Deepwork status + code-quality summary, or --pause to unblock WIP commits & Stop\n\
           resume         Attach session (if given), clear paused state, and print <=10-line resume banner\n\
           research       Adversarial research engine (search|sources|route|guard|cache-stats|init-research|add-question|update-question|record-claim|curate-claim|record-contradiction|record-gap|status|check-citations|verify-research)\n\
           setup          Install the plugin into detected tools (claude, omp, codex, agy), PATH bin, auto-update, and bootstrap repo\n\
           init           Bootstrap a project (.deepmodebot/ci.yml, policy.xml, memory DB, AGENTS.md/CLAUDE.md)\n\
           gate [sub]     Parallel Rust gate engine (slop|guardrails|reward|spec|quality|sim|ci|perf|bench|ui|taste-init|visual-gate|motion|motion-diff|seo|docs|sec|cleanup|agents|skill-check|map|guard|gap|rules|worker|f2p|mutate|arena)\n\
           sim [sub]      Self-Improvement Memory (init|read|propose|record|transfer|status|check)\n\
           rules [sub]    Owner rule approval ledger & watcher (init|status|review|log|approve|reject|propose|check|guard|watch)\n\
           spec [sub]     Spec-to-100 proof-gated rubric (init|add-spec|update|verify|block|reverify-all|status|verdict|pause|resume|attach|note|hook-check) [alias: spec-rubric]\n\
           board [sub]    Work board shared by every worktree: who does what, what clashes, what is free (show|add|claim|beat|built|back|landed|park|unpark)\n\
           load [sub]     Traffic light for heavy commands: shares this machine's cores between all terminals (show|run)\n\
           footage        Faults over time in recorded play: freeze, black, flicker, single wrong frames, silence, clipping (--good, --look)\n\
           land           Merge queue: tests finished board jobs together, merges the good ones, sends the rest back, undoes a bad merge (--watch)\n\
           work           AI workers that do the jobs of the work board until all have landed (--agent COMMAND)\n\
           world [sub]    Running copies of the app for tests: kept warm, reset and lent to one test at a time (run|show|stop)\n\
           map [sub]      Workspace map SQLite index (build|overview|query|status|symbols|worktrees|prs|prune)\n\
           memory [sub]   Project memory SQLite WAL+FTS5 (init|put|recall|compact|stats|scan)\n\
           model-setup    Inspect/plan/write model tier configs\n\
           hook <kind>    Cross-harness lifecycle hooks (agy|claude|omp|git) — zero Python/Node subprocesses\n\
           mcp <kind>     Native stdio MCP servers (omp|studio)\n\
           net [sub]      Async Tokio network/API engine (research|sources|trending|pr-overlap|fetch-papers|webhook)\n\
           studio [args]  Self-hosted Deepmode Studio (LangSmith + LangGraph + Sandbox + 109 omp OAuth + Web UI)\n\
           serve [args]   Headless Deepmode Studio daemon (--addr, --stdio MCP)\n\
           providers      List or OAuth-login 109 omp / custom models.yml providers\n\
           harnesses      Detect installed subscription CLIs (agy, claude, codex, omp, direct)\n\
           autoroute      Semantic playbook & skill router (menu|verify|route|reroute)\n\
           self-grill     Confession + Adaptive Hotspot Prosecutor (init|bundle|answer|check-diff|sieve|verdict)\n\
           prompt         Prompt & gap tools (clarify|upgrade|suggest)\n\
           quota          Quota guard & trace-audit\n\
           tournament     Receipt-verified tournament bracket\n\
           loop           Goal loop, 3-stage improve-loop, planner, and scope manifest\n\
           e2e            Full-video E2E rehearsal gate & review\n\
           verify-proof   Lean/Rocq/TLA+/SMT/Claim-DAG proof verifier\n\
           gen-ui         A2UI / cockpit HTML generator\n\
           pr-agent       Local PR review & diff-coverage\n\
           pr-thread      PR/issue bot thread viewer & arena TUI\n\
           github-app     GitHub App bot, auth, install & workspace cleanup\n\
           scrape         YouTube metadata & transcript enricher\n\
           dev            Repo tools (trending|pr-overlap|sync-roadmap|check|eval-routing|whitelabel|llms-full|media|verify-control|dl|check-agy)\n\
           build-native   Compile release Rust workspace binary & install aliases into ~/.deepmodebot/bin\n\
           update         Upgrade & re-sync configured tools (--quiet for hourly task)\n\
           doctor         Check each tool's installed version next to this binary\n\
           uninstall      Remove plugin from configured tools and stop auto-update\n\
           version        Print version",
        dmb_core::VERSION
    );
}

fn flag(args: &[String], name: &str) -> bool {
    let long = format!("--{name}");
    args.iter().any(|a| a == &long)
}

fn option(args: &[String], name: &str) -> Option<String> {
    let long = format!("--{name}");
    let eq = format!("--{name}=");
    for (i, a) in args.iter().enumerate() {
        if a == &long {
            return args.get(i + 1).cloned();
        }
        if let Some(v) = a.strip_prefix(&eq) {
            return Some(v.to_string());
        }
    }
    None
}

fn is_valid_pkg_root(path: &Path) -> bool {
    path.join("package.json").is_file() && path.join("plugins").join("deepmodebot").is_dir()
}

fn resolve_verified_pkg_root_from(
    env_root: Option<PathBuf>,
    exe: Option<PathBuf>,
    state_root: Option<&str>,
    cwd: Option<PathBuf>,
    npm_root: Option<PathBuf>,
) -> Result<PathBuf, String> {
    if let Some(sr) = state_root.map(str::trim).filter(|s| !s.is_empty()) {
        let p = PathBuf::from(sr);
        if is_valid_pkg_root(&p) {
            return Ok(dmb_core::paths::real_path(&p));
        }
    }
    if let Some(r) = env_root {
        if is_valid_pkg_root(&r) {
            return Ok(dmb_core::paths::real_path(&r));
        }
    }
    if let Some(exe_p) = exe {
        for anc in exe_p.ancestors() {
            if is_valid_pkg_root(anc) {
                return Ok(dmb_core::paths::real_path(anc));
            }
        }
    }
    if let Some(cwd_p) = cwd {
        if is_valid_pkg_root(&cwd_p) {
            return Ok(dmb_core::paths::real_path(&cwd_p));
        }
        if let Some(gr) = find_git_root(&cwd_p) {
            if is_valid_pkg_root(&gr) {
                return Ok(dmb_core::paths::real_path(&gr));
            }
        }
    }
    if let Some(nr) = npm_root {
        if is_valid_pkg_root(&nr) {
            return Ok(dmb_core::paths::real_path(&nr));
        }
    }
    Err(
        "cannot locate a verified deepmodebot package root containing plugins/deepmodebot; \
         run `dmb setup` from a deepmodebot checkout or set DMB_DEEPMODE_ROOT (or DEEPMODE_REPO_ROOT)"
            .to_string(),
    )
}

fn resolve_verified_pkg_root(st: Option<&state::InstallState>) -> Result<PathBuf, String> {
    resolve_verified_pkg_root_with(st, discover_global_npm_pkg_root)
}

fn resolve_verified_pkg_root_with(
    st: Option<&state::InstallState>,
    find_npm: impl FnOnce() -> Option<PathBuf>,
) -> Result<PathBuf, String> {
    let state_root = st.and_then(|s| s.pkg_root.as_deref());
    let env_root = dmb_core::env::deepmode_repo_root();
    let exe = env::current_exe().ok();
    let cwd = env::current_dir().ok();
    if let Ok(found) = resolve_verified_pkg_root_from(env_root.clone(), exe.clone(), state_root, cwd.clone(), None) {
        return Ok(found);
    }
    resolve_verified_pkg_root_from(env_root, exe, state_root, cwd, find_npm())
}

fn pkg_root() -> PathBuf {
    let st = state::read_state();
    resolve_verified_pkg_root(Some(&st))
        .unwrap_or_else(|_| env::current_dir().unwrap_or_else(|_| PathBuf::from(".")))
}

fn pkg_version(root: &Path) -> String {
    fs::read_to_string(root.join("package.json"))
        .ok()
        .and_then(|s| serde_json::from_str::<serde_json::Value>(&s).ok())
        .and_then(|v| v.get("version").and_then(|x| x.as_str()).map(str::to_string))
        .unwrap_or_else(|| dmb_core::VERSION.to_string())
}

fn runtime_fingerprint(root: &Path) -> Result<String, String> {
    fn collect(root: &Path, dir: &Path, entries: &mut Vec<(String, String)>) -> Result<(), String> {
        for entry in fs::read_dir(dir).map_err(|e| format!("{}: {e}", dir.display()))? {
            let entry = entry.map_err(|e| e.to_string())?;
            let path = entry.path();
            let kind = entry.file_type().map_err(|e| e.to_string())?;
            if kind.is_symlink() {
                return Err(format!("runtime contains symlink: {}", path.display()));
            } else if kind.is_dir() {
                collect(root, &path, entries)?;
            } else if kind.is_file() {
                let relative = path.strip_prefix(root).map_err(|e| e.to_string())?
                    .to_string_lossy().replace('\\', "/");
                let hash = dmb_core::crypto::sha256_file(&path).map_err(|e| e.to_string())?;
                entries.push((relative, hash));
            }
        }
        Ok(())
    }
    let plugin = root.join("plugins").join(PKG);
    let mut entries = Vec::new();
    collect(&plugin, &plugin, &mut entries)?;
    entries.sort_unstable();
    let encoded = serde_json::to_vec(&entries).map_err(|e| e.to_string())?;
    Ok(dmb_core::crypto::sha256_hex(&encoded))
}

fn executable_fingerprint(path: &Path) -> Result<String, String> {
    dmb_core::crypto::sha256_file(path).map_err(|e| format!("{}: {e}", path.display()))
}

fn confirm(question: &str, auto_yes: bool) -> bool {
    if auto_yes {
        return true;
    }
    print!("{question} [Y/n] ");
    let _ = io::stdout().flush();
    let mut line = String::new();
    if io::stdin().read_line(&mut line).is_err() {
        return true;
    }
    let ans = line.trim().to_ascii_lowercase();
    ans.is_empty() || ans == "y" || ans == "yes"
}

fn detect_clients(only: Option<&str>) -> Result<Vec<clients::ClientMeta>, String> {
    let wanted: Vec<&str> = match only {
        Some(s) => s.split(',').map(str::trim).filter(|x| !x.is_empty()).collect(),
        None => clients::CLIENTS.iter().map(|c| c.id).collect(),
    };
    let mut out = Vec::new();
    let mut unknown = Vec::new();
    for id in wanted {
        match clients::client_by_id(id) {
            Some(c) => {
                if which(c.bin).is_some() {
                    out.push(c);
                }
            }
            None => unknown.push(id),
        }
    }
    if !unknown.is_empty() {
        return Err(format!(
            "unknown client(s): {} (use claude, omp, codex, agy)",
            unknown.join(", ")
        ));
    }
    Ok(out)
}

fn sync_clients(ids: &[String], root: &Path, ver: &str) -> Vec<clients::ClientResult> {
    let home = home_dir();
    let mut results = Vec::new();
    for id in ids {
        let Some(c) = clients::client_by_id(id) else {
            results.push(clients::ClientResult {
                id: id.clone(),
                ok: false,
                detail: "unknown client".into(),
            });
            continue;
        };
        if which(c.bin).is_none() {
            results.push(clients::ClientResult {
                id: id.clone(),
                ok: false,
                detail: "not on PATH, skipped".into(),
            });
            continue;
        }
        results.push(clients::ensure_client(id, &run_cmd, root, ver, &home));
    }
    results
}

fn report(results: &[clients::ClientResult], quiet: bool) -> bool {
    if !quiet {
        for r in results {
            let label = clients::client_by_id(&r.id).map(|c| c.label).unwrap_or(&r.id);
            println!("  {} {label}: {}", if r.ok { "ok  " } else { "FAIL" }, r.detail);
        }
    }
    results.iter().all(|r| r.ok)
}

const RETIRED_PREFIX: &str = ".dmb-retired-";

/// Frees `path` for reuse. Windows refuses to delete a file a running process executes but allows renaming it,
/// so an in-use file moves aside under a retired name that `sweep_retired` deletes once the process exits.
fn vacate(path: &Path) -> io::Result<()> {
    let err = match fs::remove_file(path) {
        Ok(()) => return Ok(()),
        Err(e) if e.kind() == io::ErrorKind::NotFound => return Ok(()),
        Err(e) => e,
    };
    let (Some(parent), Some(name)) = (path.parent(), path.file_name()) else { return Err(err) };
    if !cfg!(windows) || err.kind() != io::ErrorKind::PermissionDenied {
        return Err(err);
    }
    let retired = parent.join(format!("{RETIRED_PREFIX}{}-{}", dmb_core::crypto::random_hex(12), name.to_string_lossy()));
    fs::rename(path, retired)
}

fn sweep_retired(dir: &Path) {
    let Ok(entries) = fs::read_dir(dir) else { return };
    for entry in entries.flatten() {
        if entry.file_name().to_string_lossy().starts_with(RETIRED_PREFIX) {
            let _ = fs::remove_file(entry.path());
        }
    }
}

fn retain_previous_alias(dst: &Path, backup: &Path) -> Result<(), String> {
    vacate(backup).map_err(|e| format!("previous alias still in use {}: {e}", backup.display()))?;
    fs::hard_link(dst, backup).or_else(|_| fs::copy(dst, backup).map(|_| ()))
        .map_err(|e| format!("failed retaining {}: {e}", dst.display()))
}

fn copy_binary_file(src: &Path, dst: &Path) -> Result<(), String> {
    if dmb_core::paths::norm_compare_key(dst) == dmb_core::paths::norm_compare_key(src) {
        return Ok(());
    }
    let parent = dst.parent().ok_or_else(|| format!("invalid binary destination {}", dst.display()))?;
    let suffix = dmb_core::crypto::random_hex(12);
    let staged = parent.join(format!(".dmb-stage-{suffix}"));
    let alias = dst.file_name().ok_or("missing binary alias name")?.to_string_lossy();
    let backup = parent.join(format!(".dmb-previous-{alias}"));
    let result = (|| -> Result<(), String> {
        fs::copy(src, &staged).map_err(|e| format!("failed staging {}: {e}", dst.display()))?;
        let staged_hash = executable_fingerprint(&staged)?;
        if executable_fingerprint(src)? != staged_hash {
            return Err(format!("staged binary differs from {}", src.display()));
        }
        if dst.exists() {
            if executable_fingerprint(dst)? == staged_hash {
                return Ok(());
            }
            retain_previous_alias(dst, &backup)?;
        }
        let mut moved = false;
        let replace = fs::rename(&staged, dst).or_else(|err| {
            if !cfg!(windows) || err.kind() != io::ErrorKind::PermissionDenied || !backup.is_file() {
                return Err(err);
            }
            vacate(&backup)?;
            fs::rename(dst, &backup)?;
            moved = true;
            fs::rename(&staged, dst)
        });
        if let Err(e) = replace {
            if moved {
                fs::rename(&backup, dst).map_err(|restore| {
                    format!("failed installing {}: {e}; restore from {} failed: {restore}", dst.display(), backup.display())
                })?;
            }
            return Err(format!("failed installing {}: {e}", dst.display()));
        }
        Ok(())
    })();
    let _ = fs::remove_file(staged);
    sweep_retired(parent);
    result
}

fn install_bin_aliases(bin_dir: &Path) -> Result<PathBuf, String> {
    let ext = if cfg!(windows) { ".exe" } else { "" };
    let cur = env::current_exe().map_err(|e| format!("cannot locate current executable: {e}"))?;
    fs::create_dir_all(bin_dir)
        .map_err(|e| format!("failed creating {}: {e}", bin_dir.display()))?;
    for alias in frontdoor::BIN_ALIASES {
        let dst = bin_dir.join(format!("{alias}{ext}"));
        copy_binary_file(&cur, &dst)?;
    }
    Ok(bin_dir.join(format!("dmb{ext}")))
}

fn find_active_user_path_bin_dir(
    home: &Path,
    path_env: Option<&std::ffi::OsStr>,
    primary_bin_dir: &Path,
) -> Option<PathBuf> {
    let path_val = path_env?;
    let primary_key = dmb_core::paths::norm_compare_key(primary_bin_dir);
    let active_keys: std::collections::HashSet<String> = env::split_paths(path_val)
        .map(|entry| dmb_core::paths::norm_compare_key(&entry))
        .collect();
    let mut candidates: Vec<PathBuf> = Vec::new();
    if let Some(cargo_home) = env::var_os("CARGO_HOME") {
        candidates.push(PathBuf::from(cargo_home).join("bin"));
    }
    candidates.push(home.join(".cargo").join("bin"));
    candidates.push(home.join(".local").join("bin"));
    candidates.push(home.join("bin"));
    for cand in candidates {
        if !cand.is_dir() {
            continue;
        }
        let key = dmb_core::paths::norm_compare_key(&cand);
        if key == primary_key {
            continue;
        }
        if active_keys.contains(&key) {
            return Some(cand);
        }
    }
    None
}

fn mirror_dmb_binary(src: &Path, target_dir: &Path) -> Result<PathBuf, String> {
    let ext = if cfg!(windows) { ".exe" } else { "" };
    let dst = target_dir.join(format!("dmb{ext}"));
    copy_binary_file(src, &dst)?;
    let _ = copy_binary_file(src, &target_dir.join(format!("deepmode{ext}")));
    Ok(dst)
}

fn ensure_bin_dir_on_user_path(bin_dir: &Path) -> (bool, String) {
    let dir_str = bin_dir.to_string_lossy().into_owned();
    let dir_key = dmb_core::paths::norm_compare_key(bin_dir);
    let in_proc_path = env::var_os("PATH")
        .map(|p| {
            env::split_paths(&p)
                .any(|entry| dmb_core::paths::norm_compare_key(&entry) == dir_key)
        })
        .unwrap_or(false);

    if cfg!(windows) {
        let script = r#"$entry = $env:DMB_ADD_PATH_DIR
$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if ($null -eq $userPath) { $userPath = '' }
$parts = @($userPath -split ';' | Where-Object { $_ -and $_.Trim() -ne '' })
$normEntry = $entry.TrimEnd('\').ToLowerInvariant()
$exists = $false
foreach ($p in $parts) {
  if ($p.TrimEnd('\').ToLowerInvariant() -eq $normEntry) { $exists = $true; break }
}
if (-not $exists) {
  $next = (@($entry) + $parts) -join ';'
  [Environment]::SetEnvironmentVariable('Path', $next, 'User')
  Write-Output 'ADDED'
} else {
  Write-Output 'PRESENT'
}"#;
        let mut env_map: std::collections::BTreeMap<String, String> = env::vars().collect();
        env_map.insert("DMB_ADD_PATH_DIR".to_string(), dir_str.clone());
        let res = dmb_core::process::run_cmd_full(
            "powershell",
            &["-NoProfile", "-NonInteractive", "-Command", script],
            None,
            Some(&env_map),
            None,
        );
        if res.code == 0 {
            let status = if res.stdout.trim().contains("ADDED") {
                format!("added {dir_str} to Windows User PATH")
            } else {
                format!("{dir_str} already on Windows User PATH")
            };
            return (true, status);
        }
        return (
            in_proc_path,
            format!(
                "could not update Windows User PATH ({}); add {dir_str} manually",
                res.out.trim().chars().take(180).collect::<String>()
            ),
        );
    }

    if in_proc_path {
        (true, format!("{dir_str} already on PATH"))
    } else {
        (
            true,
            format!("add to your shell rc: export PATH=\"{dir_str}:$PATH\""),
        )
    }
}
fn setup_user_bin_and_path(quiet: bool) -> bool {
    let bin_dir = deepmodebot_home().join("bin");
    match install_bin_aliases(&bin_dir) {
        Ok(p) => {
            let mut mirror_note = String::new();
            if let Ok(cur) = env::current_exe() {
                if let Some(active_dir) =
                    find_active_user_path_bin_dir(&home_dir(), env::var_os("PATH").as_deref(), &bin_dir)
                {
                    match mirror_dmb_binary(&cur, &active_dir) {
                        Ok(mirrored) => {
                            mirror_note = format!("; mirrored {}", mirrored.display());
                        }
                        Err(e) => {
                            if !quiet {
                                println!("  WARN active-PATH mirror ({}): {e}", active_dir.display());
                            }
                        }
                    }
                }
            }
            let (path_ok, path_detail) = ensure_bin_dir_on_user_path(&bin_dir);
            let reachable = p.is_file() || which("dmb").is_some();
            if !quiet {
                println!(
                    "  {} PATH / bin: {path_detail}{mirror_note} (dmb binary {})",
                    if path_ok && reachable { "ok  " } else { "WARN" },
                    if reachable { "verified" } else { "not found" }
                );
            }
            reachable
        }
        Err(e) => {
            if !quiet {
                println!("  WARN bin install: {e}");
            }
            which("dmb").is_some()
        }
    }
}


fn install_options(command: &str, args: &[String]) -> Result<(), ExitCode> {
    let usage = match command {
        "setup" => " [--clients LIST] [--no-init] [--no-auto-update] [--yes] [--quiet] [--dry-run]",
        "update" => " [--no-self-update] [--quiet] [--dry-run]",
        _ => "",
    };
    let mut seen = std::collections::HashSet::new();
    let mut iter = args.iter().map(String::as_str);
    while let Some(arg) = iter.next() {
        if matches!(arg, "--help" | "-h") {
            println!("Usage: dmb {command}{usage}");
            return Err(ExitCode::SUCCESS);
        }
        let (key, value) = arg.split_once('=').map_or((arg, None), |(k, v)| (k, Some(v)));
        let valid = match (command, key) {
            ("setup", "--clients") => value.or_else(|| iter.next()).is_some_and(|v| !v.is_empty() && !v.starts_with('-')),
            ("setup", "--yes" | "--no-auto-update" | "--no-init")
            | ("update", "--no-self-update")
            | ("setup" | "update", "--dry-run" | "--quiet") => value.is_none(),
            _ => false,
        };
        if !valid || !seen.insert(key) {
            eprintln!("{command}: unexpected or incomplete argument {arg}\nUsage: dmb {command}{usage}");
            return Err(ExitCode::from(2));
        }
    }
    Ok(())
}

fn cmd_setup(args: &[String]) -> ExitCode {
    state::with_lock(|| {
        if flag(args, "dry-run") {
            match state::read_journal() {
                Ok(None) => return cmd_setup_locked(args),
                Ok(Some(_)) => { eprintln!("deepmodebot setup: pending upgrade recovery; run without --dry-run"); return ExitCode::from(1); }
                Err(e) => { eprintln!("deepmodebot setup: cannot read upgrade journal: {e}"); return ExitCode::from(1); }
            }
        }
        if let Err(e) = recover_upgrade() {
            eprintln!("deepmodebot setup: {e}");
            return ExitCode::from(1);
        }
        cmd_setup_locked(args)
    }).unwrap_or_else(|| {
        eprintln!("deepmodebot setup: another installation is running");
        ExitCode::from(1)
    })
}

fn cmd_setup_locked(args: &[String]) -> ExitCode {
    let quiet = flag(args, "quiet");
    let prev_state = state::read_state();
    let root = match resolve_verified_pkg_root(Some(&prev_state)) {
        Ok(r) => r,
        Err(e) => {
            eprintln!("deepmodebot setup: {e}");
            return ExitCode::from(1);
        }
    };
    let ver = pkg_version(&root);
    let detected = match detect_clients(option(args, "clients").as_deref()) {
        Ok(c) => c,
        Err(e) => {
            eprintln!("deepmodebot: {e}");
            return ExitCode::from(1);
        }
    };
    if detected.is_empty() {
        println!("No supported tool found on PATH (claude, omp, codex, agy).");
        return ExitCode::from(1);
    }
    let cwd = env::current_dir().unwrap_or_else(|_| PathBuf::from("."));
    let git_root = find_git_root(&cwd);
    let do_init = git_root.is_some() && !flag(args, "no-init");
    let auto = !flag(args, "no-auto-update");
    if !quiet {
        println!("deepmodebot {ver} from {}", root.display());
        println!("Plan:");
        for c in &detected {
            println!("  - {}: install or update the deepmodebot plugin", c.label);
        }
        println!(
            "  - install `dmb` aliases in {} and ensure it is on User PATH",
            deepmodebot_home().join("bin").display()
        );
        if auto {
            println!("  - turn on hourly auto-update (dmb update --quiet)");
        }
        if let Some(gr) = git_root.as_ref().filter(|_| do_init) {
            println!(
                "  - bootstrap {} (.deepmodebot/ci.yml, policy.xml, memory DB, AGENTS.md, CLAUDE.md)",
                gr.display()
            );
        }
    }
    if flag(args, "dry-run") {
        return ExitCode::SUCCESS;
    }
    if !confirm("Apply?", flag(args, "yes")) {
        return ExitCode::from(1);
    }
    let bin_installed = setup_user_bin_and_path(quiet);

    let ids: Vec<String> = detected.iter().map(|c| c.id.to_string()).collect();
    let results = sync_clients(&ids, &root, &ver);
    let mut ok = report(&results, quiet) && bin_installed;
    let mut st = state::InstallState {
        clients: ids,
        auto_update: auto,
        version: Some(ver.clone()),
        last_result: serde_json::to_value(&results).ok(),
        last_update: Some(dmb_core::time::now_iso8601_ms()),
        pkg_root: Some(dmb_core::paths::real_path(&root).to_string_lossy().into_owned()),
        executable_sha256: env::current_exe().ok().and_then(|p| executable_fingerprint(&p).ok()),
        runtime_sha256: runtime_fingerprint(&root).ok(),
    };
    if auto {
        let exe = dmb_core::env::resolve_dmb_binary();
        let (aok, detail) = autoupdate::enable_auto_update(run_cmd, &exe);
        if !quiet {
            println!("  {} auto-update: {detail}", if aok { "ok  " } else { "FAIL" });
        }
        st.auto_update = aok;
    }
    if let Err(e) = state::write_state(&st) {
        eprintln!("deepmodebot setup: cannot save installation state: {e}");
        ok = false;
    }
    if let Some(gr) = git_root.filter(|_| do_init) {
        let init_args = vec!["--root".to_string(), gr.to_string_lossy().to_string()];
        if dmb_state::setup::run_project_setup_cli(&init_args) != ExitCode::SUCCESS {
            ok = false;
            if !quiet {
                eprintln!("  FAIL repo bootstrap ({}): exited non-zero", gr.display());
            }
        }
    }
    if !quiet {
        println!(
            "{}",
            if ok {
                "Done. Restart open tools to load the new version."
            } else {
                "Some tools failed; the hourly update retries them."
            }
        );
    }
    if ok { ExitCode::SUCCESS } else { ExitCode::from(1) }
}

fn parse_init_args(args: &[String]) -> Option<(Option<String>, Vec<String>)> {
    if args.iter().any(|a| matches!(a.as_str(), "-h" | "--help"))
        || args.first().map(String::as_str) == Some("help")
    {
        return None;
    }
    let mut pass = Vec::new();
    let mut target: Option<String> = None;
    let mut i = 0;
    while i < args.len() {
        let a = &args[i];
        if a == "--root" {
            if let Some(v) = args.get(i + 1) {
                target = Some(v.clone());
                i += 2;
                continue;
            }
        } else if let Some(v) = a.strip_prefix("--root=") {
            target = Some(v.to_string());
        } else if a.starts_with('-') {
            pass.push(a.clone());
        } else if target.is_none() {
            target = Some(a.clone());
        } else {
            pass.push(a.clone());
        }
        i += 1;
    }
    Some((target, pass))
}

fn seed_folder_structure(root: &str) -> ExitCode {
    match dmb_gate_rules::structure::seed_required(Path::new(root)) {
        Ok(actions) if actions.is_empty() => ExitCode::SUCCESS,
        Ok(actions) => {
            eprintln!(
                "folder structure: {}. Replace each {{one job}} in AGENTS.md; `dmb gate structure` shows what is left.",
                actions.join(", ")
            );
            ExitCode::SUCCESS
        }
        Err(error) => {
            eprintln!("folder structure: {error}");
            ExitCode::from(1)
        }
    }
}

fn cmd_init(args: &[String]) -> ExitCode {
    let Some((target, pass)) = parse_init_args(args) else {
        println!(
            "Usage: dmb init [DIR] [--root DIR|--root=DIR] [--check] [--force] [--json]\n\n\
             Bootstrap a project with .deepmodebot/ci.yml, policy.xml, memory DB, AGENTS.md, and CLAUDE.md."
        );
        return ExitCode::SUCCESS;
    };
    let root = target.unwrap_or_else(|| {
        env::current_dir()
            .unwrap_or_else(|_| PathBuf::from("."))
            .to_string_lossy()
            .to_string()
    });
    let writes = !pass.iter().any(|arg| matches!(arg.as_str(), "--check" | "--verify-bootstrap-tests"));
    let mut final_args = vec!["--root".to_string(), root.clone()];
    final_args.extend(pass);
    let code = dmb_state::setup::run_project_setup_cli(&final_args);
    if writes && code == ExitCode::SUCCESS { seed_folder_structure(&root) } else { code }
}

fn run_slop_secondary_rule_check(rest: &[String]) -> ExitCode {
    if rest.iter().any(|a| matches!(a.as_str(), "-h" | "--help")) {
        return ExitCode::SUCCESS;
    }
    let root = option(rest, "root")
        .map(PathBuf::from)
        .unwrap_or_else(|| env::current_dir().unwrap_or_else(|_| PathBuf::from(".")));
    let ledger = root.join(".deepmodebot").join("rules").join("ledger.json");
    if !ledger.exists() {
        return ExitCode::SUCCESS;
    }
    let staged = flag(rest, "staged");
    let base = option(rest, "base");
    if flag(rest, "json") {
        let rule_root = dmb_state::rules::project_root(&root);
        let res = dmb_state::rules::check(&rule_root, staged, base.as_deref());
        let ok = res["ok"].as_bool().unwrap_or(false);
        if res["enabled"].as_bool().unwrap_or(false) {
            let findings = res["findings"].as_array().cloned().unwrap_or_default();
            eprintln!(
                "rule-gate [{}]: {} finding(s)",
                if ok { "OK" } else { "BLOCKED" },
                findings.len()
            );
            for f in findings {
                eprintln!(
                    "  {} [{}:{}] {} -> {}",
                    f["file"].as_str().unwrap_or(""),
                    f["severity"].as_str().unwrap_or(""),
                    f["rule"].as_str().unwrap_or(""),
                    f["message"].as_str().unwrap_or(""),
                    f["fix"].as_str().unwrap_or(""),
                );
            }
        }
        return if ok { ExitCode::SUCCESS } else { ExitCode::from(1) };
    }
    let mut rule_args = vec![
        "check".to_string(),
        "--root".to_string(),
        root.to_string_lossy().to_string(),
    ];
    if staged {
        rule_args.push("--staged".to_string());
    }
    if let Some(b) = base {
        rule_args.push("--base".to_string());
        rule_args.push(b);
    }
    dmb_state::rules::run_ledger_cli(&rule_args)
}

fn cmd_gate(args: &[String]) -> ExitCode {
    if matches!(args.first().map(String::as_str), Some("--help" | "-h" | "help")) {
        return dmb_gate::run_cli(args);
    }
    let sub = args
        .first()
        .filter(|a| !a.starts_with('-'))
        .map(String::as_str)
        .unwrap_or("slop");
    let rest: Vec<String> = if args.first().map(String::as_str) == Some(sub) {
        args[1..].to_vec()
    } else {
        args.to_vec()
    };

    match sub {
        "spec" | "spec-rubric" => {
            let mut forwarded = rest;
            let known = [
                "init",
                "add-spec",
                "update",
                "verify",
                "block",
                "reverify-all",
                "status",
                "verdict",
                "pause",
                "resume",
                "attach",
                "note",
                "hook-check",
            ];
            if forwarded.first().map(|s| !known.contains(&s.as_str())).unwrap_or(true) {
                forwarded.insert(0, "verdict".to_string());
            }
            dmb_state::spec_rubric::run_cli(&forwarded)
        }
        "rules" => {
            let mut forwarded = rest;
            if forwarded.first().map(String::as_str) != Some("check") {
                forwarded.insert(0, "check".to_string());
            }
            dmb_state::rules::run_ledger_cli(&forwarded)
        }
        "perf" => {
            let mut forwarded = Vec::with_capacity(rest.len() + 2);
            forwarded.push("perf".to_string());
            let mut advisory = false;
            for a in rest {
                if a == "--advisory" {
                    advisory = true;
                } else {
                    forwarded.push(a);
                }
            }
            if !advisory && !forwarded.iter().any(|a| a == "--fail-on-high") {
                forwarded.push("--fail-on-high".to_string());
            }
            dmb_gate::run_cli(&forwarded)
        }
        "sec" => {
            let mut forwarded = Vec::with_capacity(rest.len() + 2);
            forwarded.push("sec".to_string());
            let mut advisory = false;
            for a in rest {
                if a == "--advisory" {
                    advisory = true;
                } else {
                    forwarded.push(a);
                }
            }
            if !advisory && !forwarded.iter().any(|a| a == "--strict") {
                forwarded.push("--strict".to_string());
            }
            dmb_gate::run_cli(&forwarded)
        }
        "slop" => {
            let mut forwarded = Vec::with_capacity(rest.len() + 1);
            forwarded.push("slop".to_string());
            forwarded.extend(rest.iter().cloned());
            let slop_rc = dmb_gate::run_cli(&forwarded);
            let rule_rc = run_slop_secondary_rule_check(&rest);
            if rule_rc != ExitCode::SUCCESS {
                return rule_rc;
            }
            slop_rc
        }
        _ => {
            let mut forwarded = Vec::with_capacity(rest.len() + 1);
            forwarded.push(sub.to_string());
            forwarded.extend(rest);
            dmb_gate::run_cli(&forwarded)
        }
    }
}

fn build_rules_watch_args(watch_args: &[String], cwd: &str) -> Vec<String> {
    let mut forwarded = watch_args.to_vec();
    let is_help = forwarded
        .first()
        .is_some_and(|a| matches!(a.as_str(), "-h" | "--help" | "help"));
    let has_cwd = forwarded
        .iter()
        .any(|a| a == "--cwd" || a.starts_with("--cwd="));
    if !is_help && !has_cwd {
        forwarded.push("--cwd".to_string());
        forwarded.push(cwd.to_string());
    }
    forwarded
}

fn cmd_rules(args: &[String]) -> ExitCode {
    if args.first().map(String::as_str) == Some("watch") {
        let cwd = env::current_dir()
            .unwrap_or_else(|_| PathBuf::from("."))
            .to_string_lossy()
            .to_string();
        let forwarded = build_rules_watch_args(&args[1..], &cwd);
        return dmb_state::rules::run_watch_cli(&forwarded);
    }
    let forwarded = if args.is_empty() {
        vec!["status".to_string()]
    } else {
        args.to_vec()
    };
    dmb_state::rules::run_ledger_cli(&forwarded)
}

fn cmd_build_native() -> ExitCode {
    let root = pkg_root();
    let manifest = root.join("native").join("Cargo.toml");
    if !manifest.exists() {
        eprintln!("deepmodebot: native/Cargo.toml not found at {}", manifest.display());
        return ExitCode::from(1);
    }
    let m_s = manifest.to_string_lossy().to_string();
    let res = run_cmd("cargo", &["build", "--release", "--manifest-path", &m_s]);
    if !res.out.trim().is_empty() {
        println!("{}", res.out.trim());
    }
    if res.code != 0 {
        return ExitCode::from(res.code as u8);
    }
    let ext = if cfg!(windows) { ".exe" } else { "" };
    let target_dir = env::var_os("CARGO_TARGET_DIR")
        .map(PathBuf::from)
        .unwrap_or_else(|| root.join("native").join("target"));
    let built = target_dir.join("release").join(format!("dmb{ext}"));
    if !built.is_file() {
        eprintln!("deepmodebot: expected built binary at {}", built.display());
        return ExitCode::from(1);
    }
    let bin_dir = deepmodebot_home().join("bin");
    if let Err(e) = fs::create_dir_all(&bin_dir) {
        eprintln!("deepmodebot: failed creating {}: {e}", bin_dir.display());
        return ExitCode::from(1);
    }
    for alias in frontdoor::BIN_ALIASES {
        let dst = bin_dir.join(format!("{alias}{ext}"));
        if let Err(e) = copy_binary_file(&built, &dst) {
            eprintln!("deepmodebot: {e}");
            return ExitCode::from(1);
        }
    }
    println!("Installed native Rust binaries to {}", bin_dir.display());
    ExitCode::SUCCESS
}

fn discover_global_npm_pkg_root() -> Option<PathBuf> {
    npm_pkg_root(run_cmd("npm", &["root", "-g"]))
}

fn npm_pkg_root(res: dmb_core::process::CmdResult) -> Option<PathBuf> {
    if res.code != 0 {
        return None;
    }
    let cand = PathBuf::from(res.stdout.trim()).join(PKG);
    if cand.join("package.json").is_file() && cand.join("plugins").join("deepmodebot").is_dir() {
        Some(cand)
    } else {
        None
    }
}

enum SelfUpdateOutcome {
    NoChange,
    DryRunDone,
    Upgraded(PathBuf, String, PathBuf),
    Failed,
}

fn perform_self_update(ver: &str, quiet: bool, dry_run: bool) -> SelfUpdateOutcome {
    if which("npm").is_none() {
        return SelfUpdateOutcome::NoChange;
    }
    let view = run_cmd(
        "npm",
        &["view", &format!("{PKG}@latest"), "name", "version", "bin", "--json"],
    );
    if view.code != 0 {
        return SelfUpdateOutcome::NoChange;
    }
    let Some(latest) = dmb_core::json::parse_value(&view.stdout) else {
        return SelfUpdateOutcome::NoChange;
    };
    let dec = version::upgrade_decision(ver, &latest, PKG);
    if !quiet {
        println!("self-update check: {}", dec.reason);
    }
    if !dec.install {
        return SelfUpdateOutcome::NoChange;
    }
    let target_ver = latest
        .get("version")
        .and_then(|v| v.as_str())
        .unwrap_or("latest");
    let spec = format!("{PKG}@{target_ver}");
    if dry_run {
        if !quiet {
            println!("self-update dry-run: would stage {spec} in a versioned runtime and sync clients");
        }
        return SelfUpdateOutcome::DryRunDone;
    }
    state::log(&format!("installing upgrade: {spec} ({})", dec.reason));
    let versions = deepmodebot_home().join("versions");
    let stage = versions.join(format!("stage-{}", dmb_core::crypto::random_hex(12)));
    if let Err(e) = fs::create_dir_all(&versions).and_then(|_| fs::create_dir(&stage)) {
        if !quiet { eprintln!("self-update: cannot create staging directory: {e}"); }
        return SelfUpdateOutcome::Failed;
    }
    match stage_upgrade(&stage, &spec, target_ver) {
        Ok((root, binary)) => {
            state::log(&format!("staged {spec} at {}", root.display()));
            SelfUpdateOutcome::Upgraded(root, target_ver.to_string(), binary)
        }
        Err(e) => {
            let _ = fs::remove_dir_all(&stage);
            state::log(&format!("upgrade failed: {e}"));
            if !quiet { eprintln!("self-update: {e}"); }
            SelfUpdateOutcome::Failed
        }
    }
}

fn stage_upgrade(stage: &Path, spec: &str, version: &str) -> Result<(PathBuf, PathBuf), String> {
    let stage_arg = stage.to_string_lossy();
    let install = run_cmd("npm", &["install", "--prefix", &stage_arg, "--no-save", spec]);
    if install.code != 0 {
        return Err(format!("npm install failed ({}): {}", install.code, install.out.trim().chars().take(300).collect::<String>()));
    }
    let root = stage.join("node_modules").join(PKG);
    if !is_valid_pkg_root(&root) || pkg_version(&root) != version {
        return Err("staged package is invalid or has an unexpected version".into());
    }
    runtime_fingerprint(&root)?;
    let binary = release_binary(&root, stage, version)?;
    let probe = run_cmd(&binary.to_string_lossy(), &["--version"]);
    if probe.code != 0 || probe.stdout.trim() != version {
        return Err("staged binary reports an unexpected version".into());
    }
    Ok((root, binary))
}

fn release_binary(root: &Path, stage: &Path, version: &str) -> Result<PathBuf, String> {
    let platform = match (env::consts::OS, env::consts::ARCH) {
        ("windows", "x86_64") => Some(("win32-x64", "dmb.exe")),
        ("linux", "x86_64") => Some(("linux-x64", "dmb")),
        ("macos", "aarch64") => Some(("darwin-arm64", "dmb")),
        _ => None,
    };
    let binary = if let Some((target, name)) = platform {
        let path = root.join("prebuilt").join(target).join(name);
        let metadata = fs::read_to_string(root.join("prebuilt").join("manifest.json"))
            .map_err(|e| format!("cannot read prebuilt manifest: {e}"))?;
        let metadata: serde_json::Value = serde_json::from_str(&metadata)
            .map_err(|e| format!("invalid prebuilt manifest: {e}"))?;
        if metadata.get("version").and_then(|v| v.as_str()) != Some(version) {
            return Err("prebuilt manifest version mismatch".into());
        }
        let expected = metadata.get("sha256").and_then(|v| v.get(target)).and_then(|v| v.as_str())
            .ok_or("missing prebuilt digest")?;
        if executable_fingerprint(&path)? != expected {
            return Err("prebuilt integrity check failed".into());
        }
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mut permissions = fs::metadata(&path).map_err(|e| e.to_string())?.permissions();
            permissions.set_mode(permissions.mode() | 0o111);
            fs::set_permissions(&path, permissions).map_err(|e| e.to_string())?;
        }
        path
    } else {
        let manifest = root.join("native").join("Cargo.toml");
        let target = stage.join("native-target");
        let build = run_cmd("cargo", &["build", "--release", "--locked", "--manifest-path",
            &manifest.to_string_lossy(), "--target-dir", &target.to_string_lossy()]);
        let binary = target.join("release").join(if cfg!(windows) { "dmb.exe" } else { "dmb" });
        if build.code != 0 || !binary.is_file() {
            return Err(format!("staged native build failed: {}", build.out.trim()));
        }
        binary
    };
    Ok(binary)
}

fn recover_upgrade() -> Result<(), String> {
    let Some(journal) = state::read_journal()? else { return Ok(()); };
    restore_upgrade_binaries(&journal.binaries)?;
    let previous = &journal.previous;
    let root = previous.pkg_root.as_deref().map(PathBuf::from)
        .filter(|p| is_valid_pkg_root(p))
        .ok_or_else(|| "upgrade recovery needs the previous package root".to_string())?;
    let version = previous.version.as_deref()
        .ok_or_else(|| "upgrade recovery needs the previous version".to_string())?;
    let results = sync_clients(&previous.clients, &root, version);
    if !report(&results, false) {
        return Err("upgrade recovery failed; journal retained for retry".to_string());
    }
    state::write_state(previous)?;
    state::clear_journal()
}

fn restore_upgrade_binaries(binaries: &[state::BinaryBackup]) -> Result<(), String> {
    for binary in binaries {
        match &binary.backup {
            Some(backup) => copy_binary_file(backup, &binary.destination)?,
            None => match fs::remove_file(&binary.destination) {
                Ok(()) => {},
                Err(e) if e.kind() == io::ErrorKind::NotFound => {},
                Err(e) => return Err(format!("cannot remove {}: {e}", binary.destination.display())),
            },
        }
    }
    Ok(())
}

fn prepare_upgrade_journal(previous: &state::InstallState, backup_dir: &Path) -> Result<state::UpgradeJournal, String> {
    fs::create_dir_all(backup_dir).map_err(|e| e.to_string())?;
    let ext = if cfg!(windows) { ".exe" } else { "" };
    let bin_dir = deepmodebot_home().join("bin");
    fs::create_dir_all(&bin_dir).map_err(|e| e.to_string())?;
    let mut destinations: Vec<PathBuf> = frontdoor::BIN_ALIASES.iter()
        .map(|alias| bin_dir.join(format!("{alias}{ext}"))).collect();
    if let Some(active) = find_active_user_path_bin_dir(&home_dir(), env::var_os("PATH").as_deref(), &bin_dir) {
        for alias in ["dmb", "deepmode"] {
            destinations.push(active.join(format!("{alias}{ext}")));
        }
    }
    let mut binaries = Vec::new();
    for (index, destination) in destinations.into_iter().enumerate() {
        let backup = if destination.exists() {
            let backup = backup_dir.join(format!("{index}.bin"));
            fs::copy(&destination, &backup).map_err(|e| format!("cannot back up {}: {e}", destination.display()))?;
            Some(backup)
        } else {
            None
        };
        binaries.push(state::BinaryBackup { destination, backup });
    }
    Ok(state::UpgradeJournal { previous: previous.clone(), binaries })
}

fn execute_update_sync(
    st: &state::InstallState,
    root: &Path,
    ver: &str,
    no_self_update: bool,
    quiet: bool,
    dry_run: bool,
) -> ExitCode {
    let mut effective_root = root.to_path_buf();
    let mut effective_ver = ver.to_string();
    let mut staged_binary = None;
    if !no_self_update {
        match perform_self_update(ver, quiet, dry_run) {
            SelfUpdateOutcome::NoChange => {}
            SelfUpdateOutcome::DryRunDone => return ExitCode::SUCCESS,
            SelfUpdateOutcome::Failed => return ExitCode::from(1),
            SelfUpdateOutcome::Upgraded(r, v, binary) => {
                effective_root = r;
                effective_ver = v;
                staged_binary = Some(binary);
            }
        }
    }
    if !is_valid_pkg_root(&effective_root) {
        if !quiet {
            eprintln!(
                "deepmodebot update: refusing to sync from invalid package root {} (missing plugins/deepmodebot)",
                effective_root.display()
            );
        }
        return ExitCode::from(1);
    }
    if dry_run {
        if !quiet {
            println!("dry-run: would sync clients {:?}", st.clients);
        }
        return ExitCode::SUCCESS;
    }
    let mut journaled = false;
    let transaction = (|| -> Result<(Vec<clients::ClientResult>, bool), String> {
        let journal = if let Some(binary) = &staged_binary {
            let stage = binary.parent().and_then(Path::parent).and_then(Path::parent)
                .ok_or("invalid staged binary path")?;
            let mut previous = st.clone();
            previous.pkg_root = Some(dmb_core::paths::real_path(root).to_string_lossy().into_owned());
            previous.version = Some(ver.to_string());
            let journal = prepare_upgrade_journal(&previous, &stage.join("previous-binaries"))?;
            state::write_journal(&journal)?;
            journaled = true;
            Some(journal)
        } else {
            None
        };
        let results = sync_clients(&st.clients, &effective_root, &effective_ver);
        let ok = report(&results, quiet);
        if !ok && journaled {
            return Err("client synchronization failed".into());
        }
        if let (Some(binary), Some(journal)) = (&staged_binary, &journal) {
            for entry in &journal.binaries {
                copy_binary_file(binary, &entry.destination)?;
            }
        }
        let next = state::InstallState {
            clients: st.clients.clone(),
            auto_update: st.auto_update,
            version: Some(effective_ver.clone()),
            last_result: serde_json::to_value(&results).ok(),
            last_update: Some(dmb_core::time::now_iso8601_ms()),
            pkg_root: Some(dmb_core::paths::real_path(&effective_root).to_string_lossy().into_owned()),
            executable_sha256: match &staged_binary {
                Some(binary) => Some(executable_fingerprint(binary)?),
                None => st.executable_sha256.clone(),
            },
            runtime_sha256: Some(runtime_fingerprint(&effective_root)?),
        };
        state::write_state(&next)?;
        if journaled {
            state::clear_journal()?;
            journaled = false;
            if let Some(stage) = staged_binary.as_deref().and_then(Path::parent).and_then(Path::parent).and_then(Path::parent) {
                for name in ["previous-binaries", "native-target"] {
                    if let Err(e) = fs::remove_dir_all(stage.join(name)) {
                        state::log(&format!("retained upgrade scratch {name}: {e}"));
                    }
                }
            }
        }
        Ok((results, ok))
    })();
    let (results, ok) = match transaction {
        Ok(result) => result,
        Err(e) => {
            eprintln!("deepmodebot update: {e}");
            if journaled {
                if let Err(rollback) = recover_upgrade() {
                    eprintln!("deepmodebot update: rollback incomplete: {rollback}");
                }
            }
            return ExitCode::from(1);
        }
    };
    let summary = results
        .iter()
        .map(|r| format!("{}={} ({})", r.id, if r.ok { "ok" } else { "FAIL" }, r.detail))
        .collect::<Vec<_>>()
        .join("; ");
    state::log(&format!("{effective_ver}: {summary}"));
    let _ = dmb_state::rules::run_watch_cli(&[
        "check".to_string(),
        "--notify".to_string(),
        "toast,orca".to_string(),
    ]);
    if ok { ExitCode::SUCCESS } else { ExitCode::from(1) }
}

fn cmd_update(args: &[String]) -> ExitCode {
    let quiet = flag(args, "quiet");
    let dry_run = flag(args, "dry-run");
    let no_self_update = flag(args, "no-self-update");
    let run_sync = || {
        if dry_run {
            match state::read_journal() {
                Ok(None) => {}
                Ok(Some(_)) => { eprintln!("deepmodebot update: pending upgrade recovery; run without --dry-run"); return ExitCode::from(1); }
                Err(e) => { eprintln!("deepmodebot update: cannot read upgrade journal: {e}"); return ExitCode::from(1); }
            }
        } else if let Err(e) = recover_upgrade() {
            eprintln!("deepmodebot update: {e}");
            return ExitCode::from(1);
        }
        let st = state::read_state();
        if st.clients.is_empty() {
            println!("Nothing configured yet. Run: dmb setup");
            return ExitCode::from(1);
        }
        let root = match resolve_verified_pkg_root(Some(&st)) {
            Ok(r) => r,
            Err(e) => {
                if !quiet { eprintln!("deepmodebot update: {e}"); }
                return ExitCode::from(1);
            }
        };
        let ver = pkg_version(&root);
        execute_update_sync(&st, &root, &ver, no_self_update, quiet, dry_run)
    };
    match state::with_lock(run_sync) {
        Some(rc) => rc,
        None => {
            if !quiet {
                eprintln!("Another installation is running or the update lock is unavailable.");
            }
            ExitCode::from(1)
        }
    }
}

fn doctor_command(program: &str, args: &[&str]) -> Result<dmb_core::process::CmdResult, String> {
    run_cmd_with_timeout(program, args, DOCTOR_PROBE_TIMEOUT).map_err(|err| {
        if err.kind() == io::ErrorKind::TimedOut {
            format!("timed out after {}s", DOCTOR_PROBE_TIMEOUT.as_secs())
        } else {
            err.to_string()
        }
    })
}

fn doctor_inventory(client: clients::ClientMeta) -> Result<Option<serde_json::Value>, String> {
    let Some(exe) = which(client.bin) else { return Ok(None) };
    let result = doctor_command(&exe.to_string_lossy(), &["plugin", "list", "--json"])?;
    if result.code != 0 {
        return Err(format!("plugin list exited with code {}", result.code));
    }
    dmb_core::json::parse_value(&result.stdout).map(Some)
        .ok_or_else(|| "invalid plugin inventory JSON".into())
}

fn doctor_npm_root() -> Option<PathBuf> {
    match doctor_command("npm", &["root", "-g"]) {
        Ok(result) => npm_pkg_root(result),
        Err(error) => {
            eprintln!("deepmodebot doctor: npm package lookup {error}");
            None
        }
    }
}

fn report_doctor_client(
    client: clients::ClientMeta,
    managed: bool,
    inventory: Result<Option<serde_json::Value>, String>,
    root: &Path,
    expected: &str,
    home: &Path,
) -> bool {
    let failure_tag = if managed { "FAIL" } else { "-   " };
    let plugins = match &inventory {
        Ok(Some(value)) => clients::installed_plugins(client.id, value),
        Ok(None) => Err("not on PATH"),
        Err(error) => Err(error.as_str()),
    };
    let mut plugins = match plugins {
        Ok(plugins) => plugins,
        Err(error) => {
            println!("  {failure_tag} {}: {error}", client.label);
            return !managed;
        }
    };
    let Some(first) = plugins.next() else {
        println!("  {failure_tag} {}: not installed", client.label);
        return !managed;
    };
    let records = std::iter::once(first).chain(plugins);
    let mut ok = true;
    for plugin in records {
        let version = plugin.get("version").and_then(serde_json::Value::as_str);
        let diffs = if managed { clients::runtime_diffs(client.id, root, expected, home, Some(plugin)) } else { Vec::new() };
        let good = version == Some(expected) && diffs.is_empty();
        for diff in diffs { eprintln!("  FAIL {} runtime mismatch: {diff}", client.label); }
        let tag = if good { "ok  " } else { failure_tag };
        println!("  {tag} {}: {}{}", client.label, version.unwrap_or("version unavailable"),
            if managed { "" } else { " (not managed by setup)" });
        ok &= good || !managed;
    }
    ok
}

fn doctor_clients(st: &state::InstallState, root: &Path, expected: &str) -> bool {
    std::thread::scope(|scope| {
        let probes: Vec<_> = clients::CLIENTS.iter().copied()
            .map(|client| (client, scope.spawn(move || doctor_inventory(client)))).collect();
        let home = home_dir();
        let mut ok = true;
        for (client, probe) in probes {
            let managed = st.clients.iter().any(|id| id == client.id);
            ok &= report_doctor_client(client, managed, probe.join().expect("doctor inventory worker"), root, expected, &home);
        }
        ok
    })
}

fn cmd_doctor() -> ExitCode {
    let st = state::read_state();
    let root = match resolve_verified_pkg_root_with(Some(&st), doctor_npm_root) {
        Ok(r) => r,
        Err(e) => {
            eprintln!("deepmodebot doctor: {e}");
            return ExitCode::from(1);
        }
    };
    let ver = pkg_version(&root);
    println!("deepmodebot {} (pure Rust) at {}", ver, root.display());
    println!(
        "auto-update: {}{}",
        if st.auto_update { "on" } else { "off" },
        st.last_update
            .as_deref()
            .map(|u| format!(", last run {u}"))
            .unwrap_or_default()
    );
    let running_path = env::current_exe();
    let executable = running_path.as_ref().map_err(|e| e.to_string())
        .and_then(|p| executable_fingerprint(p));
    let mut ok = true;
    if let (Ok(path), Ok(hash), Some(path_bin)) = (&running_path, &executable, which("dmb")) {
        let same_path = matches!((path.canonicalize(), path_bin.canonicalize()), (Ok(a), Ok(b)) if a == b);
        if !same_path && executable_fingerprint(&path_bin).as_deref() != Ok(hash.as_str()) {
            eprintln!("  FAIL dmb on PATH differs from running executable");
            ok = false;
        }
    }
    for (name, result, expected) in [
        ("executable", executable, st.executable_sha256.as_deref()),
        ("runtime", runtime_fingerprint(&root), st.runtime_sha256.as_deref()),
    ] {
        match result {
            Ok(hash) => {
                println!("{name} SHA-256: {hash}");
                if expected != Some(hash.as_str()) {
                    eprintln!("  FAIL {name} differs from setup fingerprint (or fingerprint is missing)");
                    ok = false;
                }
            }
            Err(e) => { eprintln!("  FAIL {name} fingerprint: {e}"); ok = false; }
        }
    }
    ok &= doctor_clients(&st, &root, &ver);
    if ok { ExitCode::SUCCESS } else { ExitCode::from(1) }
}

fn cmd_uninstall() -> ExitCode {
    state::with_lock(|| {
        if let Err(e) = recover_upgrade() {
            eprintln!("deepmodebot uninstall: {e}");
            return ExitCode::from(1);
        }
        cmd_uninstall_locked()
    }).unwrap_or_else(|| {
        eprintln!("deepmodebot uninstall: another installation is running");
        ExitCode::from(1)
    })
}

fn cmd_uninstall_locked() -> ExitCode {
    let st = state::read_state();
    let mut failed = Vec::new();
    for id in &st.clients {
        if let Some(c) = clients::client_by_id(id) {
            if which(c.bin).is_some() {
                let r = clients::uninstall_client(id, &run_cmd);
                println!("  {} {}: {}", if r.ok { "ok  " } else { "FAIL" }, c.label, r.detail);
                if !r.ok {
                    failed.push(id.clone());
                }
            }
        }
    }
    autoupdate::disable_auto_update(run_cmd);
    if failed.is_empty() {
        state::clear_state();
        println!("Removed. To remove the package itself: npm uninstall -g {PKG}");
        ExitCode::SUCCESS
    } else {
        let next = state::InstallState {
            clients: failed.clone(),
            auto_update: false,
            ..st
        };
        if let Err(e) = state::write_state(&next) {
            eprintln!("deepmodebot uninstall: cannot save installation state: {e}");
        }
        eprintln!(
            "deepmodebot uninstall: failed to remove {} (kept in state for retry).",
            failed.join(", ")
        );
        ExitCode::from(1)
    }
}

fn cmd_mcp(rest: &[String]) -> ExitCode {
    match rest.first().map(String::as_str) {
        None | Some("-h" | "--help" | "help") => {
            println!("Usage: dmb mcp <omp|studio> [args...]");
            ExitCode::SUCCESS
        }
        Some("omp") => dmb_mcp::run_omp_mcp_stdio(),
        Some("studio") => {
            let mut forwarded = vec!["serve".to_string(), "--stdio".to_string()];
            forwarded.extend(rest[1..].iter().cloned());
            dmb_studio::run_cli(&forwarded)
        }
        Some(other) => {
            eprintln!("deepmodebot mcp: unknown server {other:?} (expected `omp` or `studio`)");
            ExitCode::from(2)
        }
    }
}

const RESEARCH_HELP: &str = "Usage: dmb research <subcommand> [options]

Discovery (dmb-net):
  search                Concurrent multi-source search (--query, --preset, --sources, --university, --peer-reviewed, --since, --limit,
                        --auto-route, --no-cache, --cache-ttl, --cache-dir, --no-guard, --api-base)
  sources               Browse the curated source catalog (--query, --domain, --university-only, --live-only, --peer-reviewed-only)
  route                 Map a query to source domains and adapters (--query)
  guard                 Scan fetched text for prompt-injection payloads (--path FILE | --text TEXT, --strict)
  cache-stats           Inspect or maintain the research cache (--cache-dir, --prune, --clear)

Ledger (dmb-gate gap; address a ledger with --dir DIR or --root ROOT --slug SLUG):
  init-research         Create .scratch/research/<slug>/ledger.json + repo gap baseline (--question, --sources, --scope-entities)
  add-question          Add a question-bank entry (--question, --id, --priority high|medium|low, --discovered-by, --force)
  update-question       Update a question (--id, --status pending|in_progress|resolved|failed|discarded, --priority, --error)
  record-claim          Record a receipt-backed claim (--id, --claim, --evidence-tier, --primary-receipt, --disconfirmation-probe,
                        --disconfirmation-result, --caveat, --question-id, --curation, --tags, --counterfactual, --specific-to-source)
  curate-claim          Set curation status/tags (--id, --status raw|curated|discarded, --tags)
  record-contradiction  Record a claim conflict (--claim-a, --claim-b, --summary, --id, --status open|resolved, --resolution, --resolution-question)
  record-gap            Record a SOTA-vs-repo gap row (--id, --capability, --source-ref, --repo-state, --repo-evidence, --priority, --leverage)
  status                Readiness digest: questions, claims, contradictions, gaps, uncovered scope, blockers
  check-citations       Audit a report's [n] citations against canonical receipts (--file, --repair, --strict)
  verify-research       Gate the ledger (--strict, --require-gap-matrix, --min-support, --render [OUT.md])

All subcommands accept --json.";

fn cmd_research(rest: &[String]) -> ExitCode {
    match rest.first().map(String::as_str) {
        None | Some("-h" | "--help" | "help") => {
            println!("{RESEARCH_HELP}");
            ExitCode::SUCCESS
        }
        Some("search") => {
            let mut net_args = Vec::with_capacity(rest.len());
            net_args.push("research".to_string());
            net_args.extend(rest[1..].iter().cloned());
            dmb_net::run_cli(&net_args)
        }
        Some("sources" | "route" | "guard" | "cache-stats") => dmb_net::run_cli(rest),
        Some(_) => {
            let mut forwarded = Vec::with_capacity(rest.len() + 1);
            forwarded.push("gap".to_string());
            forwarded.extend(rest.iter().cloned());
            dmb_gate::run_cli(&forwarded)
        }
    }
}

fn dispatch_deepwork(first: &str, rest: &[String]) -> Option<ExitCode> {
    match first {
        "start" => Some(deepwork::cmd_start(rest)),
        "note" => Some(deepwork::cmd_note(rest)),
        "prove" => Some(deepwork::cmd_prove(rest)),
        "checkpoint" => Some(deepwork::cmd_checkpoint(rest)),
        "resume" => Some(deepwork::cmd_resume(rest)),
        "research" => Some(cmd_research(rest)),
        _ => None,
    }
}

fn invoked_stem() -> String {
    if let Ok(over) = env::var("DMB_INVOKED_AS") {
        let trimmed = over.trim().to_ascii_lowercase();
        if !trimmed.is_empty() {
            return trimmed;
        }
    }
    let argv0 = env::args().next().unwrap_or_default();
    Path::new(&argv0)
        .file_stem()
        .and_then(|s| s.to_str())
        .unwrap_or("dmb")
        .to_ascii_lowercase()
}

fn dispatch_deepmode_frontdoor(args: &[String]) -> Option<ExitCode> {
    match frontdoor::resolve_deepmode_frontdoor(args) {
        frontdoor::FrontdoorAction::Help => {
            frontdoor::print_deepmode_help();
            Some(ExitCode::SUCCESS)
        }
        frontdoor::FrontdoorAction::RunShorthand(run_args) => Some(
            frontdoor::run_task(&run_args),
        ),
        frontdoor::FrontdoorAction::UnknownSingleToken(tok) => {
            eprintln!(
                "Unknown command: {tok}\nHint: to run a single-word prompt use `deepmode run \"{tok}\"` or `deepmode -- \"{tok}\"`.\n"
            );
            frontdoor::print_deepmode_help();
            Some(ExitCode::from(2))
        }
        frontdoor::FrontdoorAction::Subcommand => {
            if matches!(args.first().map(String::as_str), Some("-h" | "--help" | "help")) {
                frontdoor::print_deepmode_help();
                return Some(ExitCode::SUCCESS);
            }
            None
        }
    }
}

fn dispatch_install(first: &str, rest: &[String]) -> Option<ExitCode> {
    let run: fn(&[String]) -> ExitCode = match first {
        "setup" => cmd_setup,
        "update" => cmd_update,
        "doctor" => |_| cmd_doctor(),
        "uninstall" => |_| cmd_uninstall(),
        "build-native" => |_| cmd_build_native(),
        _ => return None,
    };
    Some(match install_options(first, rest) {
        Ok(()) => run(rest),
        Err(rc) => rc,
    })
}

fn dispatch_multicall_stem(stem: &str, args: &[String]) -> Option<ExitCode> {
    match stem {
        #[cfg(unix)]
        _ if args.first().is_some_and(|arg| arg == "__leased") => {
            Some(dmb_core::leased::supervise(&args[1..]).unwrap_or_else(|error| {
                eprintln!("leased command: {error}");
                ExitCode::from(2)
            }))
        }
        "dmb-gate" => Some(dmb_gate::run_cli(args)),
        "dmb-net" => Some(dmb_net::run_cli(args)),
        "dmb-studio" => Some(dmb_studio::run_cli(args)),
        "deepmode" => dispatch_deepmode_frontdoor(args),
        _ => None,
    }
}

fn main() -> ExitCode {
    // BusyBox-style multi-call dispatch based on argv[0] basename so ONE shared binary
    // serves dmb, deepmode, deepmodebot, dmb-gate, dmb-net, and dmb-studio.
    let stem = invoked_stem();
    let args: Vec<String> = env::args().skip(1).collect();
    dmb_gate_ci::BEFORE_WORK.get_or_init(|| || dmb_core::load::hold_for_process("gate ci"));
    if let Some(rc) = dispatch_multicall_stem(&stem, &args) {
        return rc;
    }

    if args.is_empty() {
        print_help();
        return ExitCode::SUCCESS;
    }
    let first = args[0].as_str();
    let rest = &args[1..];

    if let Some(rc) = dispatch_install(first, rest) {
        return rc;
    }
    match first {
        "-V" | "--version" | "version" => {
            println!("{}", dmb_core::VERSION);
            ExitCode::SUCCESS
        }
        "-h" | "--help" | "help" => {
            print_help();
            ExitCode::SUCCESS
        }
        "start" | "note" | "prove" | "checkpoint" | "resume" | "research" => {
            dispatch_deepwork(first, rest).unwrap_or(ExitCode::from(2))
        }
        "watch-pr" => concise::watch_pr(rest),
        "compact" => concise::compact(rest),
        "init" => cmd_init(rest),
        "gate" => cmd_gate(rest),
        "sim" => {
            let mut forwarded = vec!["sim".to_string()];
            if rest.is_empty() {
                forwarded.push("status".to_string());
            } else {
                forwarded.extend(rest.iter().cloned());
            }
            dmb_gate::run_cli(&forwarded)
        }
        "rules" => cmd_rules(rest),
        "spec" | "spec-rubric" => dmb_state::spec_rubric::run_cli(rest),
        "quality" | "codequality" | "code-quality" => {
            let mut forwarded = vec!["quality".to_string()];
            forwarded.extend(rest.iter().cloned());
            dmb_gate::run_cli(&forwarded)
        }
        "board" => dmb_state::board::run_cli(rest),
        "load" => dmb_core::load::run_cli(rest),
        "footage" => dmb_footage::run_cli(rest),
        "land" => dmb_state::landing::run_cli(rest),
        "work" => dmb_state::work::run_cli(rest),
        "world" => dmb_world::run_cli(rest),
        "map" | "workspace-map" => dmb_state::workspace_map::run_cli(rest),
        "memory" | "project-memory" => dmb_state::memory::run_cli(rest),
        "lessons" | "red-lessons" => dmb_state::lessons::run_cli(rest),
        "project-setup" => dmb_state::setup::run_project_setup_cli(rest),
        "model-setup" => dmb_state::setup::run_model_setup_cli(rest),
        "hook" => dmb_hooks::run_cli(rest),
        "mcp" => cmd_mcp(rest),
        "net" => dmb_net::run_cli(rest),
        "run" => frontdoor::run_task(rest),
        "attach" => dmb_studio::cli_runner::cmd_attach(rest, Some(&frontdoor::build_autoroute_context)),
        "studio" | "serve" | "providers" | "harnesses" | "status" | "threads" | "cancel"
        | "autostart" | "env" => dmb_studio::run_cli(&args),
        "autoroute" | "self-grill" | "grill" | "prompt" | "quota" | "trace-audit"
        | "tournament" | "loop" | "improve-loop" | "plan" | "e2e" | "verify-proof" | "proof"
        | "gen-ui" => dmb_orchestrate::run_cli(&args),
        "pr-agent" | "diff-coverage" | "pr-thread" | "show-thread" | "arena-tui" | "github-app"
        | "scrape" | "yt-meta" | "yt-enrich" | "trending" | "pr-overlap" | "sync-roadmap"
        | "check" | "eval-routing" | "whitelabel" | "llms-full" | "media" | "verify-control"
        | "dl" | "check-agy" => dmb_tools::run_cli(&args),
        "dev" => dmb_tools::run_cli(rest),
        other => {
            eprintln!("Unknown command: {other}\n");
            print_help();
            ExitCode::from(2)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn doctor_distinguishes_missing_and_malformed_inventory() {
        use serde_json::json;
        assert!(clients::installed_plugins("codex", &json!({"installed": []})).unwrap().next().is_none());
        assert!(clients::installed_plugins("codex", &json!({})).is_err());
        assert!(clients::installed_plugins("omp", &json!({"marketplace": [{"id": "deepmodebot@deepmodebot"}]})).is_err());
        let agy = json!([{"name":"deepmodebot", "version":"0.11.8", "path":"custom/plugins/deepmodebot"}]);
        assert_eq!(clients::installed_plugins("agy", &agy).unwrap().next().unwrap()["path"], "custom/plugins/deepmodebot");
    }

    #[test]
    fn autonomy_install_rejects_unsafe_typos_and_mutating_help() {
        for (command, arg) in [("uninstall", "--dry-run"), ("setup", "--clients"), ("update", "--dryrun")] {
            assert_eq!(install_options(command, &[arg.into()]), Err(ExitCode::from(2)));
            assert_eq!(install_options(command, &["--help".into()]), Err(ExitCode::SUCCESS));
        }
    }

    #[test]
    fn autonomy_install_fingerprints_detect_same_version_content_changes() {
        let tmp = std::env::temp_dir().join(format!("dmb-install-{}", dmb_core::crypto::random_hex(8)));
        let plugin = tmp.join("plugins").join(PKG);
        fs::create_dir_all(&plugin).unwrap();
        fs::write(plugin.join("runtime.js"), b"first").unwrap();
        let first = runtime_fingerprint(&tmp).unwrap();
        fs::write(plugin.join("runtime.js"), b"other").unwrap();
        assert_ne!(first, runtime_fingerprint(&tmp).unwrap());
        let binary = tmp.join("dmb");
        fs::write(&binary, b"binary-one").unwrap();
        let first = executable_fingerprint(&binary).unwrap();
        fs::write(&binary, b"binary-two").unwrap();
        assert_ne!(first, executable_fingerprint(&binary).unwrap());
        fs::remove_dir_all(tmp).unwrap();
    }

    #[test]
    fn autonomy_install_interrupted_binary_upgrade_restores_and_is_repeatable() {
        let tmp = std::env::temp_dir().join(format!("dmb-install-{}", dmb_core::crypto::random_hex(8)));
        fs::create_dir_all(&tmp).unwrap();
        let destination = tmp.join("dmb");
        let backup = tmp.join("previous");
        let created = tmp.join("new-alias");
        fs::write(&destination, b"new").unwrap();
        fs::write(&backup, b"old").unwrap();
        fs::write(&created, b"new").unwrap();
        let journal = vec![
            state::BinaryBackup { destination: destination.clone(), backup: Some(backup) },
            state::BinaryBackup { destination: created.clone(), backup: None },
        ];
        restore_upgrade_binaries(&journal).unwrap();
        restore_upgrade_binaries(&journal).unwrap();
        assert_eq!(fs::read(destination).unwrap(), b"old");
        assert!(!created.exists());
        fs::remove_dir_all(tmp).unwrap();
    }

    #[test]
    fn autonomy_install_binary_replacement_retains_previous_bytes() {
        let tmp = std::env::temp_dir().join(format!("dmb-install-{}", dmb_core::crypto::random_hex(8)));
        fs::create_dir_all(&tmp).unwrap();
        let source = tmp.join("source");
        let destination = tmp.join("dmb");
        fs::write(&source, b"new executable").unwrap();
        fs::write(&destination, b"old executable").unwrap();
        copy_binary_file(&source, &destination).unwrap();
        assert_eq!(fs::read(&destination).unwrap(), b"new executable");
        let backups: Vec<_> = fs::read_dir(&tmp).unwrap().map(|entry| entry.unwrap().path())
            .filter(|path| path.file_name().unwrap().to_string_lossy().starts_with(".dmb-previous-"))
            .collect();
        assert_eq!(backups.len(), 1);
        assert_eq!(fs::read(&backups[0]).unwrap(), b"old executable");
        fs::write(&source, b"next executable").unwrap();
        copy_binary_file(&source, &destination).unwrap();
        assert_eq!(fs::read(&destination).unwrap(), b"next executable");
        assert_eq!(fs::read(&backups[0]).unwrap(), b"new executable");
        assert_eq!(fs::read_dir(&tmp).unwrap().count(), 3);
        fs::remove_dir_all(tmp).unwrap();
    }

    #[cfg(windows)]
    #[test]
    fn autonomy_install_replaces_running_binary_whose_previous_alias_is_in_use() {
        let tmp = std::env::temp_dir().join(format!("dmb-install-{}", dmb_core::crypto::random_hex(8)));
        fs::create_dir_all(&tmp).unwrap();
        let destination = tmp.join("dmb.exe");
        let system_root = std::env::var_os("SystemRoot").unwrap();
        fs::copy(Path::new(&system_root).join("System32").join("PING.EXE"), &destination).unwrap();
        let mut running = std::process::Command::new(&destination)
            .args(["-n", "30", "127.0.0.1"])
            .stdout(std::process::Stdio::null())
            .spawn()
            .unwrap();
        fs::rename(&destination, tmp.join(".dmb-previous-dmb.exe")).unwrap();
        fs::write(&destination, b"current executable").unwrap();
        let source = tmp.join("source");
        fs::write(&source, b"new executable").unwrap();
        let result = copy_binary_file(&source, &destination);
        let _ = running.kill();
        let _ = running.wait();
        result.unwrap();
        assert_eq!(fs::read(&destination).unwrap(), b"new executable");
        fs::write(&source, b"next executable").unwrap();
        copy_binary_file(&source, &destination).unwrap();
        assert_eq!(fs::read(&destination).unwrap(), b"next executable");
        let leftovers: Vec<_> = fs::read_dir(&tmp).unwrap().map(|entry| entry.unwrap().file_name().to_string_lossy().into_owned())
            .filter(|name| name.starts_with(".dmb-retired-"))
            .collect();
        assert!(leftovers.is_empty(), "retired aliases not cleaned up once free: {leftovers:?}");
        fs::remove_dir_all(tmp).unwrap();
    }

    #[test]
    fn autonomy_install_state_root_precedes_old_executable_package() {
        let tmp = std::env::temp_dir().join(format!("dmb-install-{}", dmb_core::crypto::random_hex(8)));
        let old = tmp.join("old");
        let new = tmp.join("new");
        for root in [&old, &new] {
            fs::create_dir_all(root.join("plugins").join(PKG)).unwrap();
            fs::write(root.join("package.json"), "{}").unwrap();
        }
        let result = resolve_verified_pkg_root_from(None, Some(old.join("dmb")), Some(new.to_str().unwrap()), None, None).unwrap();
        assert_eq!(dmb_core::paths::norm_compare_key(&result), dmb_core::paths::norm_compare_key(&new));
        fs::remove_dir_all(tmp).unwrap();
    }

    #[test]
    fn verified_pkg_root_rejects_cwd_without_plugin_and_uses_state() {
        let tmp = std::env::temp_dir().join(format!("dmb-cli-pkgroot-{}", std::process::id()));
        let _ = fs::remove_dir_all(&tmp);
        let bad_cwd = tmp.join("unrelated-repo");
        let good_root = tmp.join("deepmodebot-checkout");
        fs::create_dir_all(&bad_cwd).unwrap();
        let init = std::process::Command::new("git").args(["init", "-q"]).current_dir(&bad_cwd).status().unwrap();
        assert!(init.success(), "fixture must have its own repository boundary");
        fs::create_dir_all(good_root.join("plugins").join("deepmodebot")).unwrap();
        fs::write(good_root.join("package.json"), r#"{"name":"deepmodebot","version":"1.0.0"}"#).unwrap();

        let rejected = resolve_verified_pkg_root_from(None, None, None, Some(bad_cwd.clone()), None);
        assert!(rejected.is_err(), "must refuse fallback cwd lacking plugins/deepmodebot");

        let good_s = good_root.to_string_lossy().to_string();
        let from_state =
            resolve_verified_pkg_root_from(None, None, Some(&good_s), Some(bad_cwd), None).unwrap();
        assert_eq!(
            dmb_core::paths::norm_compare_key(&from_state),
            dmb_core::paths::norm_compare_key(&good_root)
        );
        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn active_user_path_bin_mirror_selects_active_dir_and_copies_binary() {
        let tmp = std::env::temp_dir().join(format!("dmb-cli-pathmirror-{}", std::process::id()));
        let _ = fs::remove_dir_all(&tmp);
        let home = tmp.join("home");
        let primary = home.join(".deepmodebot").join("bin");
        let local_bin = home.join(".local").join("bin");
        fs::create_dir_all(&primary).unwrap();
        fs::create_dir_all(&local_bin).unwrap();
        let fake_src = tmp.join("dmb-src.bin");
        fs::write(&fake_src, b"fake-dmb-binary").unwrap();

        let path_env = env::join_paths([local_bin.as_path()]).unwrap();
        let found = find_active_user_path_bin_dir(&home, Some(path_env.as_os_str()), &primary);
        assert_eq!(
            found.as_deref().map(dmb_core::paths::norm_compare_key),
            Some(dmb_core::paths::norm_compare_key(&local_bin))
        );

        let mirrored = mirror_dmb_binary(&fake_src, &local_bin).unwrap();
        assert!(mirrored.is_file());
        assert_eq!(fs::read(&mirrored).unwrap(), b"fake-dmb-binary");

        let only_primary = env::join_paths([primary.as_path()]).unwrap();
        assert!(
            find_active_user_path_bin_dir(&home, Some(only_primary.as_os_str()), &primary).is_none()
        );
        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn parse_init_args_supports_help_and_root_equals() {
        assert!(parse_init_args(&["--help".into()]).is_none());
        assert!(parse_init_args(&["-h".into()]).is_none());
        assert!(parse_init_args(&["help".into()]).is_none());
        assert_eq!(cmd_init(&["--help".into()]), ExitCode::SUCCESS);

        let (target, pass) = parse_init_args(&["--root=/tmp/proj".into(), "--check".into()]).unwrap();
        assert_eq!(target.as_deref(), Some("/tmp/proj"));
        assert_eq!(pass, vec!["--check".to_string()]);

        let (target2, pass2) = parse_init_args(&["--root".into(), "/tmp/p2".into(), "--json".into()]).unwrap();
        assert_eq!(target2.as_deref(), Some("/tmp/p2"));
        assert_eq!(pass2, vec!["--json".to_string()]);
    }

    #[test]
    fn build_rules_watch_args_preserves_subcommands_and_cwd() {
        assert_eq!(
            build_rules_watch_args(&["blocked".into(), "--reason".into(), "denied".into()], "/repo"),
            vec!["blocked", "--reason", "denied", "--cwd", "/repo"]
        );
        assert_eq!(
            build_rules_watch_args(&["--cwd".into(), "/other".into()], "/repo"),
            vec!["--cwd", "/other"]
        );
        assert_eq!(
            build_rules_watch_args(&["--cwd=/other".into(), "--format".into(), "json".into()], "/repo"),
            vec!["--cwd=/other", "--format", "json"]
        );
        assert_eq!(
            build_rules_watch_args(&["--help".into()], "/repo"),
            vec!["--help"]
        );
    }

    #[test]
    fn cmd_mcp_handles_help_and_rejects_unknown_server() {
        assert_eq!(cmd_mcp(&[]), ExitCode::SUCCESS);
        assert_eq!(cmd_mcp(&["--help".into()]), ExitCode::SUCCESS);
        assert_eq!(cmd_mcp(&["-h".into()]), ExitCode::SUCCESS);
        assert_eq!(cmd_mcp(&["help".into()]), ExitCode::SUCCESS);
        assert_eq!(cmd_mcp(&["bogus".into()]), ExitCode::from(2));
    }

    #[test]
    fn verified_pkg_root_error_mentions_dmb_deepmode_root() {
        let err = resolve_verified_pkg_root_from(None, None, None, None, None).unwrap_err();
        assert!(err.contains("DMB_DEEPMODE_ROOT"), "{err}");
    }
}
