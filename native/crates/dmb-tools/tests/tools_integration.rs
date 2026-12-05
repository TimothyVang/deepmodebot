use std::collections::BTreeMap;
use std::fs;
use std::path::Path;
use std::process::ExitCode;

use chrono::NaiveDate;
use dmb_core::process::run_cmd_full;
use dmb_tools::{dev_tools, github_app, pr_agent, pr_thread, repo_ops, run_cli, scrape, skill_utils};
use serde_json::{json, Value};
use uuid::Uuid;

fn str_args(items: &[&str]) -> Vec<String> {
    items.iter().map(|s| (*s).to_string()).collect()
}

fn test_git(cwd: &Path, args: &[&str]) -> String {
    let mut env: BTreeMap<String, String> = std::env::vars().collect();
    env.insert("GIT_CONFIG_NOSYSTEM".into(), "1".into());
    env.insert(
        "GIT_CONFIG_GLOBAL".into(),
        if cfg!(windows) { "NUL" } else { "/dev/null" }.into(),
    );
    env.insert("GIT_AUTHOR_NAME".into(), "Test".into());
    env.insert("GIT_AUTHOR_EMAIL".into(), "t@example.invalid".into());
    env.insert("GIT_COMMITTER_NAME".into(), "Test".into());
    env.insert("GIT_COMMITTER_EMAIL".into(), "t@example.invalid".into());
    let res = run_cmd_full("git", args, Some(cwd), Some(&env), None);
    assert_eq!(res.code, 0, "git {:?} failed: {}", args, res.stderr);
    res.stdout.trim().to_string()
}

#[test]
fn integration_cli_help_and_all_20_subcommands_dispatch() {
    assert_eq!(run_cli(&str_args(&["--help"])), ExitCode::SUCCESS);
    assert_eq!(run_cli(&str_args(&["--version"])), ExitCode::SUCCESS);
    for sub in [
        "pr-agent",
        "diff-coverage",
        "pr-thread",
        "show-thread",
        "arena-tui",
        "github-app",
        "scrape",
        "yt-meta",
        "yt-enrich",
        "trending",
        "pr-overlap",
        "sync-roadmap",
        "check",
        "eval-routing",
        "whitelabel",
        "llms-full",
        "media",
        "verify-control",
        "dl",
        "check-agy",
    ] {
        assert_eq!(
            run_cli(&str_args(&[sub, "--help"])),
            ExitCode::SUCCESS,
            "subcommand {sub} --help failed"
        );
    }
    assert_eq!(run_cli(&str_args(&["not-a-subcommand"])), ExitCode::from(2));
}

#[test]
fn integration_diff_coverage_git_plan_verify_and_all_coverage_formats() {
    let tmp = std::env::temp_dir().join(format!("dmb-tools-int-diffcov-{}", Uuid::new_v4()));
    let repo = tmp.join("repo");
    fs::create_dir_all(repo.join("src")).unwrap();
    fs::create_dir_all(repo.join("tests")).unwrap();
    test_git(&repo, &["init", "-q", "-b", "main"]);
    fs::write(repo.join("src/app.py"), "def hello():\n    return 'hi'\n").unwrap();
    fs::write(repo.join("src/old.py"), "x = 1\n").unwrap();
    fs::write(repo.join("package-lock.json"), "{}\n").unwrap();
    test_git(&repo, &["add", "."]);
    test_git(&repo, &["commit", "-q", "-m", "init"]);

    fs::write(repo.join("src/app.py"), "def hello():\n    return 'world'\n").unwrap();
    fs::write(repo.join("src/auth.py"), "def verify(tok):\n    return bool(tok)\n").unwrap();
    fs::write(repo.join("tests/test_app.py"), "def test_ok():\n    assert True\n").unwrap();
    fs::write(repo.join("package-lock.json"), "{\"v\": 2}\n").unwrap();
    fs::remove_file(repo.join("src/old.py")).unwrap();
    test_git(&repo, &["add", "src/app.py", "src/old.py", "package-lock.json"]);

    let plan_file = tmp.join("plan.json");
    assert_eq!(
        run_cli(&str_args(&[
            "diff-coverage",
            "plan",
            &repo.to_string_lossy(),
            "--include-untracked",
            "--out",
            &plan_file.to_string_lossy(),
            "--json"
        ])),
        ExitCode::SUCCESS
    );

    let plan: pr_agent::DiffPlan =
        serde_json::from_str(&fs::read_to_string(&plan_file).unwrap()).unwrap();
    assert_eq!(plan.reviewable_count, 3);
    assert_eq!(plan.excluded_count, 2);

    assert_eq!(
        run_cli(&str_args(&[
            "diff-coverage",
            "verify",
            &plan_file.to_string_lossy(),
            "--reviewed",
            "src/app.py",
            "--json"
        ])),
        ExitCode::FAILURE
    );

    let findings = tmp.join("findings.json");
    fs::write(&findings, r#"[{"path": "src/app.py", "line": 99}]"#).unwrap();
    assert_eq!(
        run_cli(&str_args(&[
            "diff-coverage",
            "verify",
            &plan_file.to_string_lossy(),
            "--all-reviewed",
            "--findings",
            &findings.to_string_lossy(),
            "--json"
        ])),
        ExitCode::FAILURE
    );

    fs::write(
        &findings,
        r#"[{"path": "src/app.py", "start_line": 1, "end_line": 2}]"#,
    )
    .unwrap();
    assert_eq!(
        run_cli(&str_args(&[
            "diff-coverage",
            "verify",
            &plan_file.to_string_lossy(),
            "--all-reviewed",
            "--findings",
            &findings.to_string_lossy(),
            "--json"
        ])),
        ExitCode::SUCCESS
    );

    let diff_file = tmp.join("pr.diff");
    fs::write(
        &diff_file,
        "diff --git a/src/app.py b/src/app.py\n+++ b/src/app.py\n@@ -1,2 +1,3 @@\n def hello():\n-    return 'hi'\n+    x = 'world'\n+    return x\n",
    )
    .unwrap();
    let lcov_file = tmp.join("cov.info");
    fs::write(&lcov_file, "SF:src/app.py\nDA:1,1\nDA:2,1\nDA:3,0\nend_of_record\n").unwrap();
    assert_eq!(
        run_cli(&str_args(&[
            "diff-coverage",
            "report",
            "--diff",
            &diff_file.to_string_lossy(),
            "--lcov",
            &lcov_file.to_string_lossy(),
            "--min-pct",
            "50",
            "--json"
        ])),
        ExitCode::SUCCESS
    );
    // 50% < 80% threshold fails
    assert_eq!(
        run_cli(&str_args(&[
            "diff-coverage",
            "report",
            "--diff",
            &diff_file.to_string_lossy(),
            "--lcov",
            &lcov_file.to_string_lossy(),
            "--min-pct",
            "80"
        ])),
        ExitCode::FAILURE
    );

    // pr-agent offline dry-run for review, describe, improve, ask
    for cmd in ["review", "describe", "improve", "ask"] {
        assert_eq!(
            run_cli(&str_args(&[
                "pr-agent",
                "https://github.com/acme/demo/pull/42",
                cmd,
                "--diff",
                &diff_file.to_string_lossy(),
                "--dry-run",
                "--json"
            ])),
            ExitCode::SUCCESS
        );
    }

    let _ = fs::remove_dir_all(&tmp);
}

#[tokio::test]
async fn integration_pr_thread_arena_http_server_and_host_guard() {
    let meta = pr_thread::ThreadMeta {
        url: "https://github.com/acme/demo/pull/1".into(),
        repo: "acme/demo".into(),
        number: 1,
        kind: "pr".into(),
        title: "Demo PR".into(),
        state: "open".into(),
    };
    let battle = pr_thread::battle(meta, &[]);
    let data = pr_thread::build_arena_payload(&[battle], &[], true);

    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = listener.local_addr().unwrap().port();
    let app = pr_thread::arena_router(port, data);
    let handle = tokio::spawn(async move {
        let _ = axum::serve(listener, app).await;
    });

    let client = reqwest::Client::builder().no_proxy().build().unwrap();
    let ok_html = client
        .get(format!("http://127.0.0.1:{port}/"))
        .send()
        .await
        .unwrap();
    assert_eq!(ok_html.status(), reqwest::StatusCode::OK);
    let html_body = ok_html.text().await.unwrap();
    assert!(html_body.contains("Demo PR"));

    let ok_api = client
        .get(format!("http://127.0.0.1:{port}/api/threads"))
        .send()
        .await
        .unwrap();
    assert_eq!(ok_api.status(), reqwest::StatusCode::OK);
    let api_json: Value = ok_api.json().await.unwrap();
    assert_eq!(api_json["threads"][0]["number"], 1);

    // DNS rebinding Host rejection -> 403
    let bad_host = client
        .get(format!("http://127.0.0.1:{port}/api/threads"))
        .header("Host", "evil.attacker:8765")
        .send()
        .await
        .unwrap();
    assert_eq!(bad_host.status(), reqwest::StatusCode::FORBIDDEN);

    handle.abort();
}

#[test]
fn integration_local_updates_checkout_and_copy_sync() {
    let tmp = std::env::temp_dir().join(format!("dmb-tools-int-updates-{}", Uuid::new_v4()));
    let canonical_repo = tmp.join("canonical");
    let copy_dir = tmp.join("skill-copy");
    let cache_dir = tmp.join("cache");
    fs::create_dir_all(canonical_repo.join("plugins/deepmodebot/skills/demo")).unwrap();
    test_git(&canonical_repo, &["init", "-q", "-b", "main"]);
    fs::write(
        canonical_repo.join("plugins/deepmodebot/skills/demo/SKILL.md"),
        "v1\n",
    )
    .unwrap();
    test_git(&canonical_repo, &["add", "."]);
    test_git(&canonical_repo, &["commit", "-q", "-m", "v1"]);
    let sha1 = test_git(&canonical_repo, &["rev-parse", "HEAD"]);

    fs::create_dir_all(&copy_dir).unwrap();
    fs::write(copy_dir.join("SKILL.md"), "v1\n").unwrap();

    fs::write(
        canonical_repo.join("plugins/deepmodebot/skills/demo/SKILL.md"),
        "v2\n",
    )
    .unwrap();
    test_git(&canonical_repo, &["add", "."]);
    test_git(&canonical_repo, &["commit", "-q", "-m", "v2"]);
    let sha2 = test_git(&canonical_repo, &["rev-parse", "HEAD"]);

    let mut source =
        github_app::local_updates::CanonicalSource::new(canonical_repo.clone(), sha2.clone());
    assert!(source.ancestor(Some(&sha1)));
    let (dry_act, _) = github_app::local_updates::sync_copy(
        &copy_dir,
        "plugins/deepmodebot/skills/demo",
        &mut source,
        None,
        &cache_dir,
        true,
    )
    .unwrap();
    assert_eq!(dry_act, "would update");
    assert_eq!(fs::read_to_string(copy_dir.join("SKILL.md")).unwrap(), "v1\n");

    let (real_act, rec) = github_app::local_updates::sync_copy(
        &copy_dir,
        "plugins/deepmodebot/skills/demo",
        &mut source,
        None,
        &cache_dir,
        false,
    )
    .unwrap();
    assert_eq!(real_act, "updated");
    assert_eq!(rec["sha"], sha2);
    assert_eq!(fs::read_to_string(copy_dir.join("SKILL.md")).unwrap(), "v2\n");

    // Local edit must be preserved on subsequent sync
    fs::write(copy_dir.join("SKILL.md"), "user-edit\n").unwrap();
    assert!(github_app::local_updates::sync_copy(
        &copy_dir,
        "plugins/deepmodebot/skills/demo",
        &mut source,
        Some(&rec),
        &cache_dir,
        false,
    )
    .is_err());

    // Bot state & autostart launcher rendering
    let brand = github_app::load_brand();
    let st_path = tmp.join("bot-state.json");
    let mut state = github_app::bot::BotState::default();
    state.items.insert("o/r#pr:1".into(), json!({"status": "reviewed"}));
    github_app::bot::save_state(&st_path, &state).unwrap();
    let loaded = github_app::bot::load_state(&st_path);
    assert_eq!(loaded.items["o/r#pr:1"]["status"], "reviewed");

    let cmd_path = tmp.join("autostart.cmd");
    github_app::bot::write_windows_launcher(
        &cmd_path,
        &brand.autostart_id,
        &["dmb".into(), "github-app".into(), "watch".into()],
        &tmp.join("watch.log"),
    )
    .unwrap();
    let cmd_text = fs::read_to_string(&cmd_path).unwrap();
    assert!(cmd_text.contains("chcp 65001"));
    assert!(cmd_text.contains("BOT_LAUNCH_0"));

    let unit = github_app::bot::render_systemd_unit(&brand, "/usr/bin/dmb github-app watch", &tmp.join("w.log"));
    assert!(unit.contains("[Service]"));
    let plist = github_app::bot::render_launchd_plist(&brand, &["/usr/bin/dmb".into()], &tmp.join("w.log"));
    assert!(plist.contains("dev.deepmodebot-bot"));

    let _ = fs::remove_dir_all(&tmp);
}

#[test]
fn integration_scrape_repo_ops_dev_tools_and_skill_utils_end_to_end() {
    let manifest_dir = Path::new(env!("CARGO_MANIFEST_DIR"));
    let worktree_root = manifest_dir
        .parent()
        .unwrap()
        .parent()
        .unwrap()
        .parent()
        .unwrap();

    // 1. Real worktree check
    let rep = dev_tools::run_repo_check(worktree_root, false);
    assert!(rep.root.contains("feat-rust-rewrite"));

    let tmp = std::env::temp_dir().join(format!("dmb-tools-int-e2e-{}", Uuid::new_v4()));
    fs::create_dir_all(&tmp).unwrap();

    // 2. Scrape: login wall block + Atom feed XML + companion links CLI
    let blocked = scrape::parse_watch_html("L1OBRtfPS34", "<html>Sign in to confirm you're not a bot</html>");
    assert!(matches!(blocked, Err(scrape::ScrapeError::Blocked(_))));
    let atom = scrape::parse_atom_feed(
        "<feed><entry><yt:videoId>L1OBRtfPS34</yt:videoId><title>Atom Test</title><published>2026-11-11T00:00:00Z</published></entry></feed>",
    );
    assert_eq!(atom["count"], 1);
    assert_eq!(atom["items"][0]["title"], "Atom Test");

    let note = tmp.join("note.md");
    fs::write(
        &note,
        "Check https://github.com/owner/repo and https://arxiv.org/abs/2501.00001\n",
    )
    .unwrap();
    let links_out = tmp.join("links.json");
    assert_eq!(
        run_cli(&str_args(&[
            "yt-enrich",
            "--out",
            &links_out.to_string_lossy(),
            "links",
            &note.to_string_lossy()
        ])),
        ExitCode::SUCCESS
    );
    let links_val: Value = serde_json::from_str(&fs::read_to_string(&links_out).unwrap()).unwrap();
    assert_eq!(links_val["companion_links"]["github"][0], "https://github.com/owner/repo");

    // 3. Trending offline update + list + search + pr-overlap comment + sync-roadmap
    let trend_dir = tmp.join("trending");
    assert_eq!(
        run_cli(&str_args(&[
            "trending",
            "update",
            "--offline",
            "--out",
            &trend_dir.to_string_lossy()
        ])),
        ExitCode::SUCCESS
    );
    assert!(trend_dir.join("catalog.json").is_file());
    assert!(trend_dir.join("README.md").is_file());
    assert_eq!(
        run_cli(&str_args(&[
            "trending",
            "list",
            "--out",
            &trend_dir.to_string_lossy(),
            "--limit",
            "5",
            "--json"
        ])),
        ExitCode::SUCCESS
    );
    assert_eq!(
        run_cli(&str_args(&[
            "trending",
            "search",
            "agent",
            "--out",
            &trend_dir.to_string_lossy(),
            "--json"
        ])),
        ExitCode::SUCCESS
    );
    let comment_md = repo_ops::render_overlap_comment(
        7,
        &[repo_ops::OverlapHit {
            kind: "pr".into(),
            number: 9,
            title: "Other PR".into(),
            author: "bob".into(),
            url: "https://github.com/acme/demo/pull/9".into(),
            overlapping: vec!["src/lib.rs".into()],
        }],
    );
    assert!(comment_md.contains(repo_ops::OVERLAP_MARKER));
    assert!(comment_md.contains("src/lib.rs"));

    let today = NaiveDate::from_ymd_opt(2026, 12, 5).unwrap();
    let roadmap_rows = repo_ops::build_roadmap_rows(
        "acme/demo",
        &[json!({"number": 5, "title": "Fix bug", "labels": [{"name": "help wanted"}], "assignees": [{"login": "dan"}]})],
        &BTreeMap::new(),
        &[],
        today,
    );
    assert_eq!(roadmap_rows[0].section, "claimed");
    assert_eq!(roadmap_rows[0].claimants, vec!["dan"]);

    // 4. eval-routing predictions scoring CLI
    let skill_f = tmp.join("SKILL.md");
    fs::write(&skill_f, "# Skill\n").unwrap();
    let cases_f = tmp.join("cases.json");
    fs::write(
        &cases_f,
        serde_json::to_string(&json!({
            "context": "demo",
            "cases": [{"id": "c1", "request": "review PR", "route": "pr-review", "size": "none"}]
        }))
        .unwrap(),
    )
    .unwrap();
    let preds_f = tmp.join("preds.json");
    fs::write(
        &preds_f,
        r#"{"c1": "{\"route\": \"pr-review\", \"size\": \"none\"}"}"#,
    )
    .unwrap();
    let eval_out = tmp.join("eval-out.json");
    assert_eq!(
        run_cli(&str_args(&[
            "eval-routing",
            &skill_f.to_string_lossy(),
            "--cases",
            &cases_f.to_string_lossy(),
            "--predictions",
            &preds_f.to_string_lossy(),
            "--out",
            &eval_out.to_string_lossy(),
            "--json"
        ])),
        ExitCode::SUCCESS
    );
    let eval_rep: Value = serde_json::from_str(&fs::read_to_string(&eval_out).unwrap()).unwrap();
    assert_eq!(eval_rep["scores"]["both"], 1);

    // 5. DL wsp + hf-passes + verify-control + check-agy
    let weights_json = tmp.join("weights.json");
    fs::write(&weights_json, r#"{"w": [[1.0, 0.0], [0.0, 2.0]]}"#).unwrap();
    assert_eq!(
        run_cli(&str_args(&[
            "dl",
            "wsp",
            "inspect",
            &weights_json.to_string_lossy(),
            "--json"
        ])),
        ExitCode::SUCCESS
    );
    assert_eq!(
        run_cli(&str_args(&[
            "dl",
            "wsp",
            "stats",
            "--orig",
            "0,0,1,0",
            "--edited",
            "1,1,1,0"
        ])),
        ExitCode::SUCCESS
    );
    let bdir = tmp.join("budget");
    assert_eq!(
        run_cli(&str_args(&[
            "dl",
            "wsp",
            "budget",
            &bdir.to_string_lossy(),
            "spend",
            "--total",
            "2",
            "--kind",
            "generate"
        ])),
        ExitCode::SUCCESS
    );
    let ov1 = skill_utils::Tensor {
        shape: vec![2, 2],
        data: vec![1.0, 0.0, 0.0, 1.0],
    };
    assert!((skill_utils::composition(&ov1, &ov1, "Q").unwrap() - 0.7071).abs() < 0.01);
    let ab = skill_utils::ablate_units(&ov1, &[0], "out_in", 0.0).unwrap();
    assert_eq!(ab.data[0], 0.0);
    assert_eq!(ab.data[3], 1.0);

    let hf_dir = tmp.join("hf-model");
    fs::create_dir_all(&hf_dir).unwrap();
    fs::write(
        hf_dir.join("config.json"),
        r#"{"model_type":"llama","hidden_size":2048,"num_hidden_layers":16,"num_attention_heads":16,"num_key_value_heads":8,"vocab_size":32000,"torch_dtype":"bfloat16"}"#,
    )
    .unwrap();
    assert_eq!(
        run_cli(&str_args(&["dl", "hf-passes", &hf_dir.to_string_lossy(), "--json"])),
        ExitCode::SUCCESS
    );

    assert_eq!(
        run_cli(&str_args(&[
            "verify-control",
            "doctor",
            "--root",
            &worktree_root.to_string_lossy()
        ])),
        ExitCode::SUCCESS
    );

    let fake_home = tmp.join("agy-home");
    fs::create_dir_all(fake_home.join(".gemini/antigravity-cli")).unwrap();
    fs::write(fake_home.join(".gemini/antigravity-cli/settings.json"), "{}").unwrap();
    assert_eq!(
        run_cli(&str_args(&[
            "check-agy",
            "--home",
            &fake_home.to_string_lossy(),
            "--json"
        ])),
        ExitCode::SUCCESS
    );

    let _ = fs::remove_dir_all(&tmp);
}
