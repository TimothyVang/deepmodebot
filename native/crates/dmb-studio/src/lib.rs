pub mod api;
pub mod arena;
pub mod autostart;
pub mod cli_runner;
pub mod config;
pub mod evals;
pub mod guard;
pub mod harness;
pub mod ingest;
pub mod mcpclient;
pub mod orchestrator;
pub mod providers;
pub mod sandbox;
pub mod store;

use std::process::{Command, ExitCode};
use std::sync::{Arc, RwLock};
use std::time::Duration;
use url::Url;

pub const VERSION: &str = dmb_core::VERSION;

fn resolve_effective_repo_root(explicit_repo: &str, fallback_root: &str, loaded_root: &str) -> String {
    let chosen = if !explicit_repo.trim().is_empty() {
        explicit_repo
    } else if !loaded_root.trim().is_empty() && std::path::Path::new(loaded_root).is_dir() {
        loaded_root
    } else {
        fallback_root
    };
    dmb_core::paths::real_path(std::path::Path::new(chosen))
        .to_string_lossy()
        .to_string()
}

pub fn boot(repo_root: &str) -> Result<Arc<api::Server>, String> {
    let root = if repo_root.is_empty() {
        std::env::current_dir()
            .map(|p| p.to_string_lossy().to_string())
            .unwrap_or_else(|_| ".".to_string())
    } else {
        repo_root.to_string()
    };
    let mut cfg = config::RuntimeConfig::load(&root);
    cfg.repo_root = resolve_effective_repo_root(repo_root, &root, &cfg.repo_root);
    boot_with_config(cfg)
}

pub fn boot_with_config(cfg: config::RuntimeConfig) -> Result<Arc<api::Server>, String> {
    config::validate_bind_auth(&cfg.bind_addr, &cfg.auth_token)?;
    let st = Arc::new(store::Store::open(&cfg.db_path)?);
    let reg = Arc::new(providers::Registry::load(&cfg.omp_agent_dir)?);
    let http_client = cfg.http_client(Duration::from_secs(120));
    let pool = Arc::new(providers::Pool::new(
        reg,
        Some(st.clone()),
        &cfg.omp_agent_dir,
        http_client,
    ));
    let oa = Arc::new(providers::OAuthManager::new(pool.clone()));

    let deepmode_root = cfg.deepmode_root.clone();
    let max_rejections = cfg.max_rejections;
    let stall_limit = cfg.stall_limit;
    let worktrees_dir = cfg.worktrees_dir.clone();

    let cfg_lock = Arc::new(RwLock::new(cfg));
    let hm = Arc::new(harness::Manager::new(cfg_lock.clone(), Some(pool.clone())));
    let mut ge_raw = guard::Engine::new(&deepmode_root, max_rejections, stall_limit);
    ge_raw.pool = Some(pool.clone());
    let ge = Arc::new(ge_raw);
    let sm = Arc::new(sandbox::Manager::with_config(&worktrees_dir, cfg_lock.clone()));
    let orch = Arc::new(orchestrator::Engine::new(
        cfg_lock.clone(),
        st.clone(),
        hm.clone(),
        ge.clone(),
        sm.clone(),
    ));
    let ev = Arc::new(evals::Runner::new(st.clone(), hm.clone()));
    Ok(api::Server::new(
        cfg_lock, st, pool, oa, hm, ge, sm, orch, ev,
    ))
}

fn dispatch_runner_subcommand(sub: &str, rest: &[String]) -> Option<ExitCode> {
    match sub {
        "run" => Some(cli_runner::cmd_run(rest)),
        "status" => Some(cli_runner::cmd_status(rest)),
        "attach" => Some(cli_runner::cmd_attach(rest, None)),
        "threads" => Some(cli_runner::cmd_threads(rest)),
        "cancel" => Some(cli_runner::cmd_cancel(rest)),
        _ => None,
    }
}

pub fn run_cli(args: &[String]) -> ExitCode {
    if args.is_empty() {
        print_help();
        return ExitCode::SUCCESS;
    }
    let sub = args[0].as_str();
    let rest = &args[1..];
    if let Some(rc) = dispatch_runner_subcommand(sub, rest) {
        return rc;
    }
    let res = match sub {
        "-h" | "--help" | "help" => {
            print_help();
            Ok(())
        }
        "-V" | "--version" | "version" => {
            println!("dmb-studio {VERSION}");
            Ok(())
        }
        "serve" => cmd_serve(rest, false),
        "studio" => cmd_serve(rest, true),
        "providers" => cmd_providers(rest),
        "harnesses" => cmd_harnesses(rest),
        "autostart" => cmd_autostart(rest),
        "env" => {
            cmd_env(rest);
            Ok(())
        }
        other => {
            eprintln!("dmb-studio: unknown command \"{other}\"");
            print_help();
            return ExitCode::from(2);
        }
    };
    if let Err(e) = res {
        eprintln!("dmb-studio {sub}: {e}");
        return ExitCode::from(1);
    }
    ExitCode::SUCCESS
}

fn print_help() {
    println!(
        r#"dmb-studio {VERSION} — Self-hosted LangSmith + Managed Deep Agents + Subscription Runtime in Rust
Usage:
  dmb-studio studio    [--addr 127.0.0.1:8765] [--no-open]   Start local server + open Deepmode Studio UI
  dmb-studio serve     [--addr 127.0.0.1:8765] [--stdio]     Headless daemon (LangSmith + LangGraph + Sandbox + /v1 + /mcp)
  dmb-studio providers [list|login <id>|apikey <id> <key>]   Inspect/connect all 109 omp OAuth + models.yml providers
  dmb-studio harnesses [--json]                              Detect installed subscription CLIs (agy, claude, codex, omp, direct)
  dmb-studio run       [options] <prompt>                    Run a guarded durable turn locally (streaming + fail-closed)
  dmb-studio status    [thread-id] [--repo DIR] [--json]     Show harnesses, daemon status, threads, and gate verdicts
  dmb-studio attach    [thread-id] [-f|--prompt TEXT]        Inspect, follow live, or continue a durable thread
  dmb-studio threads   [list|show <id>|delete <id>] [--json] List, inspect, or delete local durable threads
  dmb-studio cancel    <thread-id> [--force-local] [--json]  Cancel an active run or recover a stale busy thread
  dmb-studio autostart [on|off|status] [--addr 127.0.0.1:8765] Auto-run Studio on logon and start detached now
  dmb-studio env       [--addr 127.0.0.1:8765]               Print keyless LANGSMITH_ENDPOINT / OPENAI_BASE_URL exports"#
    );
}

fn take_flag_value(args: &[String], idx: &mut usize, flag: &str) -> Result<String, String> {
    if let Some((_, val)) = args[*idx].split_once('=') {
        return Ok(val.to_string());
    }
    if *idx + 1 >= args.len() {
        return Err(format!("flag {flag} requires a value"));
    }
    *idx += 1;
    Ok(args[*idx].clone())
}

fn verify_running_studio_repo(bind_check: &str, repo: &str, auth_token: &str) -> Result<(), String> {
    if repo.trim().is_empty() {
        return Ok(());
    }
    let want = dmb_core::paths::real_path(std::path::Path::new(repo));
    let client = reqwest::blocking::Client::builder()
        .timeout(Duration::from_secs(2))
        .build()
        .map_err(|e| format!("probe running Studio on http://{bind_check}: {e}"))?;
    let mut req = client.get(format!("http://{bind_check}/api/studio/config"));
    if !auth_token.is_empty() {
        req = req.header("Authorization", format!("Bearer {auth_token}"));
    }
    let resp = req
        .send()
        .map_err(|e| format!("failed to verify running Studio workspace on http://{bind_check}: {e}"))?;
    if !resp.status().is_success() {
        return Err(format!(
            "Deepmode Studio on http://{bind_check} rejected workspace probe (HTTP {}); refusing to reuse an unverified workspace.",
            resp.status()
        ));
    }
    let payload = resp
        .json::<serde_json::Value>()
        .map_err(|e| format!("invalid Studio config response from http://{bind_check}: {e}"))?;
    let active_repo = payload["repo_root"].as_str().unwrap_or("").trim();
    if active_repo.is_empty() {
        return Err(format!(
            "Deepmode Studio on http://{bind_check} did not report a repo_root; refusing to reuse an unverified workspace."
        ));
    }
    if dmb_core::paths::real_path(std::path::Path::new(active_repo)) != want {
        return Err(format!(
            "Deepmode Studio on http://{bind_check} is serving `{active_repo}`, not `{}`. Pass a different --addr or restart Studio for this workspace.",
            want.display()
        ));
    }
    Ok(())
}

fn cmd_serve(args: &[String], open_ui: bool) -> Result<(), String> {
    if args.first().map(String::as_str) == Some("autostart") {
        return cmd_autostart(&args[1..]);
    }
    let mut addr = String::new();
    let mut repo = String::new();
    let mut stdio = false;
    let mut no_open = false;
    let mut if_not_running = false;

    let mut i = 0;
    while i < args.len() {
        let a = args[i].as_str();
        if a == "--addr" || a == "-addr" || a.starts_with("--addr=") || a.starts_with("-addr=") {
            addr = take_flag_value(args, &mut i, "--addr")?;
        } else if a == "--repo"
            || a == "-repo"
            || a.starts_with("--repo=")
            || a.starts_with("-repo=")
        {
            repo = take_flag_value(args, &mut i, "--repo")?;
        } else if a == "--stdio" || a == "-stdio" {
            stdio = true;
        } else if a == "--no-open" || a == "-no-open" {
            no_open = true;
        } else if a == "--if-not-running" || a == "-if-not-running" {
            if_not_running = true;
        } else if a == "-h" || a == "--help" || a == "help" {
            print_help();
            return Ok(());
        } else {
            return Err(format!("unknown flag \"{a}\""));
        }
        i += 1;
    }

    // Ultra-low-RAM single-threaded runtime for `serve --stdio` (runs concurrently in 7+ agent terminals!)
    // Zero HTTP router allocation, zero eager SQLite/catalog/TLS init until first `tools/call`.
    if stdio {
        let rt = tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()
            .map_err(|e| format!("build current_thread runtime: {e}"))?;
        let repo_owned = repo;
        return rt.block_on(async move {
            let reader = tokio::io::BufReader::new(tokio::io::stdin());
            let writer = tokio::io::stdout();
            api::sandbox_mcp::serve_stdio_mcp_lazy(reader, writer, move || boot(&repo_owned)).await
        });
    }

    let bind_check = if addr.is_empty() {
        "127.0.0.1:8765".to_string()
    } else {
        addr.clone()
    };
    let probe_token = config::RuntimeConfig::load(if repo.is_empty() { "." } else { &repo }).auth_token;
    if if_not_running && autostart::is_healthy(&bind_check) {
        verify_running_studio_repo(&bind_check, &repo, &probe_token)?;
        return Ok(());
    }
    if open_ui && autostart::is_healthy(&bind_check) {
        verify_running_studio_repo(&bind_check, &repo, &probe_token)?;
        if !no_open {
            open_browser(&format!("http://{bind_check}"));
        }
        println!("Deepmode Studio is already running at http://{bind_check}");
        return Ok(());
    }

    if !addr.is_empty() {
        let Some((h, p)) = addr.rsplit_once(':') else {
            return Err(format!("invalid --addr \"{addr}\""));
        };
        if h.is_empty() || p.parse::<u16>().is_err() {
            return Err(format!("invalid --addr \"{addr}\""));
        }
    }

    let rt = tokio::runtime::Builder::new_multi_thread()
        .worker_threads(2)
        .enable_all()
        .build()
        .map_err(|e| format!("build multi_thread runtime: {e}"))?;

    rt.block_on(async move {
        let root = if repo.is_empty() {
            std::env::current_dir()
                .map(|p| p.to_string_lossy().to_string())
                .unwrap_or_else(|_| ".".to_string())
        } else {
            repo.clone()
        };
        let mut cfg = config::RuntimeConfig::load(&root);
        cfg.repo_root = resolve_effective_repo_root(&repo, &root, &cfg.repo_root);
        if !addr.is_empty() {
            cfg.bind_addr = addr.clone();
        }
        config::validate_bind_auth(&cfg.bind_addr, &cfg.auth_token)?;
        let bind_addr = cfg.bind_addr.clone();
        let db_path = cfg.db_path.clone();
        let srv = boot_with_config(cfg)?;
        let listener = tokio::net::TcpListener::bind(&bind_addr)
            .await
            .map_err(|e| format!("bind {bind_addr}: {e}"))?;
        let effective_bind_addr = listener
            .local_addr()
            .map(|local| api::apply_bound_local_addr(&bind_addr, local))
            .unwrap_or_else(|_| bind_addr.clone());
        {
            let mut cfg_w = srv.cfg.write().unwrap_or_else(|e| e.into_inner());
            cfg_w.bind_addr = effective_bind_addr.clone();
        }

        let url = format!("http://{effective_bind_addr}");
        println!("Deepmode Studio v{VERSION} listening on {url}");
        println!(
            "  LangSmith Endpoint (keyless): LANGSMITH_ENDPOINT={url} LANGSMITH_TRACING=true"
        );
        println!("  OpenAI Provider Gateway:      OPENAI_BASE_URL={url}/v1");
        println!("  MCP Endpoint:                 {url}/mcp");
        println!("  SQLite DB:                    {db_path}");
        println!(
            "  omp Providers Catalog:        {} providers (agent.db={})",
            srv.providers.registry.provider_count(),
            !srv.providers.omp_db_path.is_empty()
        );

        if open_ui && !no_open {
            open_browser(&url);
        }

        // Start background cron scheduler and passive CLI session auto-ingestor.
        let sched = Arc::new(orchestrator::Scheduler::new(srv.orchestrator.clone()));
        let sched_handle = sched.start();
        let watcher = Arc::new(ingest::Watcher::new(srv.store.clone()));
        let watcher_handle = watcher.start();

        let app = srv.router();
        let res = axum::serve(listener, app)
            .with_graceful_shutdown(shutdown_signal())
            .await
            .map_err(|e| format!("http serve: {e}"));

        sched_handle.abort();
        watcher_handle.abort();
        res
    })
}

pub(crate) async fn shutdown_signal() {
    let ctrl_c = async {
        let _ = tokio::signal::ctrl_c().await;
    };
    #[cfg(unix)]
    let terminate = async {
        if let Ok(mut sig) =
            tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())
        {
            sig.recv().await;
        }
    };
    #[cfg(not(unix))]
    let terminate = std::future::pending::<()>();
    tokio::select! {
        _ = ctrl_c => {},
        _ = terminate => {},
    }
}

fn cmd_providers(args: &[String]) -> Result<(), String> {
    let (sub, rest) = if let Some(first) = args.first() {
        if !first.starts_with('-') {
            (first.as_str(), &args[1..])
        } else {
            ("list", args)
        }
    } else {
        ("list", args)
    };

    let rt = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|e| format!("build runtime: {e}"))?;

    rt.block_on(async move {
        let srv = boot("")?;
        match sub {
            "list" => {
                let mut conn_only = false;
                let mut as_json = false;
                for a in rest {
                    match a.as_str() {
                        "--connected" | "-connected" => conn_only = true,
                        "--json" | "-json" => as_json = true,
                        _ => {}
                    }
                }
                let list = srv.providers.list_summaries(conn_only);
                if as_json {
                    println!(
                        "{}",
                        serde_json::to_string_pretty(&list).unwrap_or_else(|_| "[]".to_string())
                    );
                    return Ok(());
                }
                for p in list {
                    let mark = if p.connected { "*" } else { " " };
                    println!("[{mark}] {:<24} {:<12} {}", p.id, p.login_kind, p.name);
                }
                Ok(())
            }
            "login" => {
                let Some(provider_id) = rest.first() else {
                    return Err("usage: dmb-studio providers login <provider-id>".to_string());
                };
                let sess = srv.oauth.start_login(provider_id).await?;
                println!("Provider: {} ({})", sess.provider_name, sess.flow_kind);
                if !sess.user_code.is_empty() {
                    println!("User Code: {}", sess.user_code);
                }
                println!("Open URL: {}", sess.auth_url);
                if !sess.instructions.is_empty() {
                    println!("{}", sess.instructions);
                }
                open_browser(&sess.auth_url);
                println!("Waiting for OAuth completion...");
                for _ in 0..300 {
                    tokio::time::sleep(Duration::from_secs(1)).await;
                    if let Some(cur) = srv.oauth.get(&sess.session_id) {
                        if cur.status == "complete" {
                            println!("Connected successfully!");
                            return Ok(());
                        }
                        if cur.status == "error" {
                            return Err(format!("login failed: {}", cur.error));
                        }
                    }
                }
                Err("login timed out".to_string())
            }
            "apikey" => {
                if rest.len() < 2 {
                    return Err("usage: dmb-studio providers apikey <provider-id> <key>".to_string());
                }
                srv.oauth.save_api_key(&rest[0], &rest[1])?;
                println!("Saved local API key for {}", rest[0]);
                Ok(())
            }
            other => Err(format!("unknown providers subcommand \"{other}\"")),
        }
    })
}

fn cmd_harnesses(args: &[String]) -> Result<(), String> {
    let as_json = args.iter().any(|a| a == "--json" || a == "-json");
    let srv = boot("")?;
    let list = srv.harness.detect_all();
    if as_json {
        println!(
            "{}",
            serde_json::to_string_pretty(&list).unwrap_or_else(|_| "[]".to_string())
        );
        return Ok(());
    }
    for h in list {
        let mut state = if h.installed {
            "ready".to_string()
        } else {
            "missing".to_string()
        };
        if !h.allowed {
            state.push_str(" (disabled)");
        }
        println!("{:<8} {:<18} {:<18} {}", h.id, state, h.mode, h.label);
    }
    Ok(())
}

fn cmd_env(args: &[String]) {
    let mut addr = "127.0.0.1:8765".to_string();
    let mut i = 0;
    while i < args.len() {
        let a = args[i].as_str();
        if a == "--addr" || a == "-addr" || a.starts_with("--addr=") || a.starts_with("-addr=") {
            if let Ok(v) = take_flag_value(args, &mut i, "--addr") {
                addr = v;
            }
        }
        i += 1;
    }
    let u = format!("http://{addr}");
    if cfg!(windows) {
        println!(
            "$env:LANGSMITH_ENDPOINT = \"{u}\"\n$env:LANGSMITH_TRACING = \"true\"\n$env:OPENAI_BASE_URL = \"{u}/v1\""
        );
    } else {
        println!(
            "export LANGSMITH_ENDPOINT=\"{u}\"\nexport LANGSMITH_TRACING=true\nexport OPENAI_BASE_URL=\"{u}/v1\""
        );
    }
}

fn cmd_autostart(args: &[String]) -> Result<(), String> {
    let (sub, rest) = if let Some(first) = args.first() {
        if !first.starts_with('-') {
            (first.to_lowercase(), &args[1..])
        } else {
            ("status".to_string(), args)
        }
    } else {
        ("status".to_string(), args)
    };
    let mut addr = "127.0.0.1:8765".to_string();
    let mut as_json = false;
    let mut i = 0;
    while i < rest.len() {
        let a = rest[i].as_str();
        if a == "--addr" || a == "-addr" || a.starts_with("--addr=") || a.starts_with("-addr=") {
            addr = take_flag_value(rest, &mut i, "--addr")?;
        } else if a == "--json" || a == "-json" {
            as_json = true;
        }
        i += 1;
    }
    match sub.as_str() {
        "on" | "enable" | "start" => {
            let msg = autostart::enable(&addr)?;
            println!("Deepmode Studio autostart: {msg}");
            Ok(())
        }
        "off" | "disable" => {
            println!("Deepmode Studio autostart: {}", autostart::disable());
            Ok(())
        }
        "status" => {
            let st = autostart::status(&addr);
            if as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&st).unwrap_or_else(|_| "{}".to_string())
                );
                return Ok(());
            }
            println!(
                "registered={} running={} url={} binary={}",
                st.get("registered").and_then(|v| v.as_bool()).unwrap_or(false),
                st.get("running").and_then(|v| v.as_bool()).unwrap_or(false),
                st.get("url").and_then(|v| v.as_str()).unwrap_or(""),
                st.get("stable_binary")
                    .and_then(|v| v.as_str())
                    .unwrap_or(""),
            );
            Ok(())
        }
        _ => Err("usage: dmb-studio autostart [on|off|status] [--addr 127.0.0.1:8765]".to_string()),
    }
}

fn open_browser(raw_url: &str) {
    let Ok(u) = Url::parse(raw_url.trim()) else {
        return;
    };
    if (u.scheme() != "http" && u.scheme() != "https") || u.host_str().is_none() {
        return;
    }
    let safe_url = u.to_string();
    let _ = if cfg!(windows) {
        Command::new("rundll32")
            .args(["url.dll,FileProtocolHandler", &safe_url])
            .spawn()
    } else if cfg!(target_os = "macos") {
        Command::new("open").arg(&safe_url).spawn()
    } else {
        Command::new("xdg-open").arg(&safe_url).spawn()
    };
}
