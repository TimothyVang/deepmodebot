mod autoupdate;
mod clients;
mod deepwork;
mod frontdoor;
mod state;
mod tree;
mod version;
use dmb_core::paths::{deepmodebot_home, find_git_root, home_dir};
use dmb_core::process::{run_cmd, which};
use std::env;
use std::fs;
use std::io::{self, Write};
use std::path::{Path, PathBuf};
use std::process::ExitCode;

const PKG: &str = "deepmodebot";

fn print_help() {
    println!(
        "deepmodebot {} (pure Rust multi-call binary `dmb` / `deepmode`) — install, enforce, and run deepmodebot with minimal RAM.\n\n\
         Usage: dmb <command> [args...]   (or: deepmode \"<prompt>\" | deepmode <command>)\n\n\
           run            Run a guarded durable turn via agy/claude/codex/omp/direct (streaming, --route, --sandbox, --dry-run)\n\
           status         Cockpit status: harnesses, Studio daemon, active/recent threads, and gate verdicts\n\
           attach         Inspect, follow live (-f), or send a follow-up prompt to a durable thread\n\
           threads        List, inspect (show), or delete local durable threads and worktrees\n\
           cancel         Cancel an active Studio run or recover a stale busy thread (--force-local)\n\
           start          Start or resume a Deepwork session (spec init/resume + workspace map + memory recall)\n\
           note           Log a typed hypothesis/probe/refuted/pivot entry into the active board journal\n\
           prove          Verify Spec-to-100 proof command(s) and refresh the code-quality diff receipt\n\
           checkpoint     Print Deepwork status + code-quality summary, or --pause to unblock WIP commits & Stop\n\
           resume         Attach session (if given), clear paused state, and print <=10-line resume banner\n\
           research       Multi-source & university research (search|sources|init-research|record-claim|record-gap|verify-research)\n\
           setup          Install the plugin into detected tools (claude, omp, codex, agy), PATH bin, auto-update, and bootstrap repo\n\
           init           Bootstrap a project (.deepmodebot/ci.yml, policy.xml, memory DB, AGENTS.md/CLAUDE.md)\n\
           gate [sub]     Parallel Rust gate engine (slop|guardrails|reward|spec|quality|sim|ci|perf|bench|ui|taste-init|visual-gate|motion|motion-diff|seo|docs|sec|cleanup|agents|skill-check|map|guard|gap|rules|worker|f2p|mutate|arena)\n\
           sim [sub]      Self-Improvement Memory (init|read|propose|record|transfer|status|check)\n\
           rules [sub]    Owner rule approval ledger & watcher (init|status|review|log|approve|reject|propose|check|guard|watch)\n\
           spec [sub]     Spec-to-100 proof-gated rubric (init|add-spec|update|verify|block|reverify-all|status|verdict|pause|resume|attach|note|hook-check) [alias: spec-rubric]\n\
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
    if let Some(sr) = state_root.map(str::trim).filter(|s| !s.is_empty()) {
        let p = PathBuf::from(sr);
        if is_valid_pkg_root(&p) {
            return Ok(dmb_core::paths::real_path(&p));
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
    let state_root = st.and_then(|s| s.pkg_root.as_deref());
    let env_root = dmb_core::env::deepmode_repo_root();
    let exe = env::current_exe().ok();
    let cwd = env::current_dir().ok();
    if let Ok(found) = resolve_verified_pkg_root_from(env_root.clone(), exe.clone(), state_root, cwd.clone(), None) {
        return Ok(found);
    }
    resolve_verified_pkg_root_from(env_root, exe, state_root, cwd, discover_global_npm_pkg_root())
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

fn copy_binary_file(src: &Path, dst: &Path) -> Result<(), String> {
    let src_key = dmb_core::paths::norm_compare_key(src);
    if dmb_core::paths::norm_compare_key(dst) == src_key {
        return Ok(());
    }
    if fs::copy(src, dst).is_ok() {
        return Ok(());
    }
    if cfg!(windows) && dst.exists() {
        let old = dst.with_extension("exe.old");
        let _ = fs::remove_file(&old);
        if fs::rename(dst, &old).is_ok() {
            match fs::copy(src, dst) {
                Ok(_) => {
                    let _ = fs::remove_file(&old);
                    return Ok(());
                }
                Err(e) => {
                    let _ = fs::rename(&old, dst);
                    return Err(format!("failed copying {} -> {}: {e}", src.display(), dst.display()));
                }
            }
        }
    }
    fs::copy(src, dst)
        .map(|_| ())
        .map_err(|e| format!("failed copying {} -> {}: {e}", src.display(), dst.display()))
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


fn cmd_setup(args: &[String]) -> ExitCode {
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
        if let Some(ref gr) = git_root {
            if do_init {
                println!(
                    "  - bootstrap {} (.deepmodebot/ci.yml, policy.xml, memory DB, AGENTS.md, CLAUDE.md)",
                    gr.display()
                );
            }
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
    };
    if auto {
        let exe = dmb_core::env::resolve_dmb_binary();
        let (aok, detail) = autoupdate::enable_auto_update(run_cmd, &exe);
        if !quiet {
            println!("  {} auto-update: {detail}", if aok { "ok  " } else { "FAIL" });
        }
        st.auto_update = aok;
    }
    state::write_state(&st);
    if do_init {
        if let Some(gr) = git_root {
            let init_args = vec!["--root".to_string(), gr.to_string_lossy().to_string()];
            let init_rc = dmb_state::setup::run_project_setup_cli(&init_args);
            if init_rc != ExitCode::SUCCESS {
                ok = false;
                if !quiet {
                    eprintln!("  FAIL repo bootstrap ({}): exited non-zero", gr.display());
                }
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
    let mut final_args = vec!["--root".to_string(), root];
    final_args.extend(pass);
    dmb_state::setup::run_project_setup_cli(&final_args)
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
    let res = run_cmd("npm", &["root", "-g"]);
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
    Upgraded(PathBuf, String),
    Failed,
}

fn perform_self_update(ver: &str, root: &Path, quiet: bool, dry_run: bool) -> SelfUpdateOutcome {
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
            println!("self-update dry-run: would run `npm install -g {spec}` and sync clients");
        }
        return SelfUpdateOutcome::DryRunDone;
    }
    state::log(&format!("installing upgrade: {spec} ({})", dec.reason));
    let inst = run_cmd("npm", &["install", "-g", &spec]);
    if inst.code != 0 {
        let detail: String = inst.out.trim().chars().take(300).collect();
        state::log(&format!("upgrade failed ({}): {detail}", inst.code));
        if !quiet {
            eprintln!("self-update failed ({}): {detail}", inst.code);
        }
        return SelfUpdateOutcome::Failed;
    }
    state::log(&format!("installed {spec}"));
    if !quiet {
        println!("upgraded {PKG} to {target_ver}");
    }
    let next_root = discover_global_npm_pkg_root().unwrap_or_else(|| root.to_path_buf());
    let mut next_ver = pkg_version(&next_root);
    if next_ver == ver && target_ver != "latest" {
        next_ver = target_ver.to_string();
    }
    SelfUpdateOutcome::Upgraded(next_root, next_ver)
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
    if !no_self_update {
        match perform_self_update(ver, root, quiet, dry_run) {
            SelfUpdateOutcome::NoChange => {}
            SelfUpdateOutcome::DryRunDone => return ExitCode::SUCCESS,
            SelfUpdateOutcome::Failed => return ExitCode::from(1),
            SelfUpdateOutcome::Upgraded(r, v) => {
                effective_root = r;
                effective_ver = v;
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
    let results = sync_clients(&st.clients, &effective_root, &effective_ver);
    let ok = report(&results, quiet);
    let next = state::InstallState {
        clients: st.clients.clone(),
        auto_update: st.auto_update,
        version: Some(effective_ver.clone()),
        last_result: serde_json::to_value(&results).ok(),
        last_update: Some(dmb_core::time::now_iso8601_ms()),
        pkg_root: Some(dmb_core::paths::real_path(&effective_root).to_string_lossy().into_owned()),
    };
    state::write_state(&next);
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
    let st = state::read_state();
    if st.clients.is_empty() {
        println!("Nothing configured yet. Run: dmb setup");
        return ExitCode::from(1);
    }
    let root = match resolve_verified_pkg_root(Some(&st)) {
        Ok(r) => r,
        Err(e) => {
            if !quiet {
                eprintln!("deepmodebot update: {e}");
            }
            return ExitCode::from(1);
        }
    };
    let ver = pkg_version(&root);
    let run_sync = || execute_update_sync(&st, &root, &ver, no_self_update, quiet, dry_run);
    if no_self_update && env::var("DEEPMODEBOT_LOCK_HELD").as_deref() == Ok("1") {
        return run_sync();
    }
    match state::with_lock(run_sync) {
        Some(rc) => rc,
        None => {
            if !quiet {
                println!("Another update is running; skipped.");
            }
            ExitCode::SUCCESS
        }
    }
}

fn cmd_doctor() -> ExitCode {
    let st = state::read_state();
    let root = match resolve_verified_pkg_root(Some(&st)) {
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
    let mut ok = true;
    for c in clients::CLIENTS {
        if which(c.bin).is_none() {
            println!("  -    {}: not on PATH", c.label);
            continue;
        }
        let v = clients::installed_version(c.id, &run_cmd);
        let managed = st.clients.iter().any(|x| x == c.id);
        let good = v.as_deref() == Some(ver.as_str());
        if managed && !good {
            ok = false;
        }
        let tag = if good {
            "ok  "
        } else if managed {
            "FAIL"
        } else {
            "-   "
        };
        println!(
            "  {tag} {}: {}{}",
            c.label,
            v.as_deref().unwrap_or("not installed"),
            if managed { "" } else { " (not managed by setup)" }
        );
    }
    if ok { ExitCode::SUCCESS } else { ExitCode::from(1) }
}

fn cmd_uninstall() -> ExitCode {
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
        state::write_state(&next);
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

fn cmd_research(rest: &[String]) -> ExitCode {
    match rest.first().map(String::as_str) {
        Some("search") => {
            let mut net_args = Vec::with_capacity(rest.len());
            net_args.push("research".to_string());
            net_args.extend(rest[1..].iter().cloned());
            return dmb_net::run_cli(&net_args);
        }
        Some("sources") => {
            return dmb_net::run_cli(rest);
        }
        _ => {}
    }
    let mut forwarded = Vec::with_capacity(rest.len() + 1);
    forwarded.push("gap".to_string());
    if rest.is_empty() {
        forwarded.push("--help".to_string());
    } else {
        forwarded.extend(rest.iter().cloned());
    }
    dmb_gate::run_cli(&forwarded)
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
            dmb_studio::cli_runner::run_with_route(&run_args, Some(&frontdoor::build_autoroute_context)),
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

fn dispatch_multicall_stem(stem: &str, args: &[String]) -> Option<ExitCode> {
    match stem {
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
    if let Some(rc) = dispatch_multicall_stem(&stem, &args) {
        return rc;
    }

    if args.is_empty() {
        print_help();
        return ExitCode::SUCCESS;
    }
    let first = args[0].as_str();
    let rest = &args[1..];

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
        "setup" => cmd_setup(rest),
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
        "map" | "workspace-map" => dmb_state::workspace_map::run_cli(rest),
        "memory" | "project-memory" => dmb_state::memory::run_cli(rest),
        "project-setup" => dmb_state::setup::run_project_setup_cli(rest),
        "model-setup" => dmb_state::setup::run_model_setup_cli(rest),
        "hook" => dmb_hooks::run_cli(rest),
        "mcp" => cmd_mcp(rest),
        "net" => dmb_net::run_cli(rest),
        "run" => dmb_studio::cli_runner::run_with_route(rest, Some(&frontdoor::build_autoroute_context)),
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
        "build-native" => cmd_build_native(),
        "update" => cmd_update(rest),
        "doctor" => cmd_doctor(),
        "uninstall" => cmd_uninstall(),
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
    fn verified_pkg_root_rejects_cwd_without_plugin_and_uses_state() {
        let tmp = std::env::temp_dir().join(format!("dmb-cli-pkgroot-{}", std::process::id()));
        let _ = fs::remove_dir_all(&tmp);
        let bad_cwd = tmp.join("unrelated-repo");
        let good_root = tmp.join("deepmodebot-checkout");
        fs::create_dir_all(&bad_cwd).unwrap();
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
