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
        let mut request = str_args(&["pr-agent", "https://github.com/acme/demo/pull/42", cmd]);
        if cmd == "ask" {
            assert_eq!(run_cli(&request), ExitCode::from(2));
            request.push("Which changed lines lack coverage?".into());
        }
        request.extend(str_args(&["--diff", &diff_file.to_string_lossy(), "--dry-run", "--json"]));
        assert_eq!(run_cli(&request), ExitCode::SUCCESS);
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
    // Canonical temp root: macOS temp_dir() lives under the /var -> /private/var symlink, and
    // sync_copy deliberately refuses copies reached through a symlinked ancestor.
    let tmp = dmb_core::paths::real_path(&std::env::temp_dir())
        .join(format!("dmb-tools-int-updates-{}", Uuid::new_v4()));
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

    // 1. Real worktree check: canonical root equality (no hardcoded worktree branch name)
    let rep = dev_tools::run_repo_check(worktree_root, false);
    assert_eq!(
        dmb_core::paths::norm_compare_key(Path::new(&rep.root)),
        dmb_core::paths::norm_compare_key(worktree_root)
    );
    assert_eq!(rep.ok, rep.problems.is_empty());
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
    assert!((skill_utils::composition(&ov1, &ov1, "Q").unwrap() - std::f64::consts::FRAC_1_SQRT_2).abs() < 0.01);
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

    let doc = dev_tools::verify_doctor(worktree_root);
    for req_tool in ["dmb", "git", "node", "cargo"] {
        assert!(
            doc["tools"].as_object().unwrap().contains_key(req_tool),
            "verify_doctor missing tool key {req_tool}"
        );
    }
    let expected_doctor_rc = if doc["ready"].as_bool().unwrap_or(false) {
        ExitCode::SUCCESS
    } else {
        ExitCode::FAILURE
    };
    assert_eq!(
        run_cli(&str_args(&[
            "verify-control",
            "doctor",
            "--root",
            &worktree_root.to_string_lossy()
        ])),
        expected_doctor_rc
    );
    let fake_home = tmp.join("agy-home");
    fs::create_dir_all(fake_home.join(".gemini/antigravity-cli")).unwrap();
    fs::create_dir_all(fake_home.join(".gemini/config/plugins/deepmodebot/.antigravity-plugin"))
        .unwrap();
    fs::create_dir_all(fake_home.join(".gemini/config/plugins/deepmodebot/hooks")).unwrap();
    fs::write(fake_home.join(".gemini/antigravity-cli/settings.json"), "{}").unwrap();
    fs::write(
        fake_home.join(".gemini/config/plugins/deepmodebot/.antigravity-plugin/plugin.json"),
        r#"{"name":"deepmodebot","version":"0.11.2"}"#,
    )
    .unwrap();
    fs::write(
        fake_home.join(".gemini/config/plugins/deepmodebot/hooks/hooks.json"),
        "{}",
    )
    .unwrap();
    let expected_agy_rc = if skill_utils::check_antigravity_env(&fake_home, None).ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::FAILURE
    };
    assert_eq!(
        run_cli(&str_args(&[
            "check-agy",
            "--home",
            &fake_home.to_string_lossy(),
            "--json"
        ])),
        expected_agy_rc
    );
    let incomplete_home = tmp.join("agy-incomplete");
    fs::create_dir_all(incomplete_home.join(".gemini/antigravity-cli")).unwrap();
    fs::write(incomplete_home.join(".gemini/antigravity-cli/settings.json"), "{}").unwrap();
    assert_eq!(
        run_cli(&str_args(&[
            "check-agy",
            "--home",
            &incomplete_home.to_string_lossy(),
            "--json"
        ])),
        ExitCode::FAILURE
    );

    let _ = fs::remove_dir_all(&tmp);
}

#[test]
fn integration_hardening_regressions_utf8_safetensors_llms_and_egress() {
    // 1. Multi-byte UTF-8 safe rewriting in Rebrand & unescape_html
    let worktree_root = Path::new(env!("CARGO_MANIFEST_DIR"))
        .parent()
        .unwrap()
        .parent()
        .unwrap()
        .parent()
        .unwrap();
    let src = dev_tools::load_brand_spec(&worktree_root.join("brand/brand.json")).unwrap();
    let mut dst = src.clone();
    dst.name = "acme".into();
    dst.display_name = "Acme".into();
    dst.slug = "acme".into();
    dst.env_prefix = "ACME".into();
    dst.bot_trigger = "@acme".into();
    dst.repo = "AcmeOrg/acme".into();
    dst.homepage = "https://acme.example.com/".into();
    dst.support_url = "https://github.com/AcmeOrg/acme/issues".into();
    let rb = dev_tools::Rebrand::new(src, dst);
    let utf8_text = "Site · Docs — café résumé deepmodebot — end";
    let rewritten = rb.text(utf8_text, true);
    assert!(rewritten.contains("acme") && rewritten.contains("café"));

    // Multi-byte UTF-8 entity strings must never panic in unescape_html
    assert_eq!(pr_thread::unescape_html("&#xééééé;"), "&#xééééé;");
    assert_eq!(pr_thread::unescape_html("&#éééééé;"), "&#éééééé;");
    assert_eq!(pr_thread::unescape_html("&#x41;&#66;&amp;"), "AB&");

    // 2. load_safetensors rejects overflow, non-u64 dims/offsets, and byte/shape mismatch
    let tmp = std::env::temp_dir().join(format!("dmb-tools-hardening-{}", Uuid::new_v4()));
    fs::create_dir_all(&tmp).unwrap();

    let bad_hdr = tmp.join("overflow.safetensors");
    fs::write(&bad_hdr, u64::MAX.to_le_bytes()).unwrap();
    assert!(skill_utils::load_safetensors(&bad_hdr).is_err());

    let bad_shape = tmp.join("bad_shape.safetensors");
    let hdr_json = br#"{"w":{"dtype":"F32","shape":[-1,2],"data_offsets":[0,8]}}"#;
    let mut buf = Vec::new();
    buf.extend_from_slice(&(hdr_json.len() as u64).to_le_bytes());
    buf.extend_from_slice(hdr_json);
    buf.extend_from_slice(&[0u8; 8]);
    fs::write(&bad_shape, &buf).unwrap();
    assert!(skill_utils::load_safetensors(&bad_shape).is_err());

    let bad_len = tmp.join("bad_len.safetensors");
    let hdr_len = br#"{"w":{"dtype":"F32","shape":[2,2],"data_offsets":[0,8]}}"#;
    let mut buf2 = Vec::new();
    buf2.extend_from_slice(&(hdr_len.len() as u64).to_le_bytes());
    buf2.extend_from_slice(hdr_len);
    buf2.extend_from_slice(&[0u8; 8]);
    fs::write(&bad_len, &buf2).unwrap();
    assert!(skill_utils::load_safetensors(&bad_len).is_err());

    // 3. llms-full check fails explicitly on mismatched Source URL and missing source, never wipes on --fix
    let mini = tmp.join("mini-repo");
    fs::create_dir_all(mini.join("brand")).unwrap();
    fs::create_dir_all(mini.join("docs")).unwrap();
    fs::write(
        mini.join("brand/brand.json"),
        r##"{"name":"acme","displayName":"Acme","slug":"acme","commandName":"acme","mainSkillName":"acme","stackSkillName":"acme-stack","envPrefix":"ACME","botTrigger":"@acme","tagline":"t","description":"d","author":{"name":"A","url":"https://github.com/Acme"},"homepage":"https://acme.example/","repo":"AcmeOrg/acme","supportUrl":"https://github.com/AcmeOrg/acme/issues","colors":{"primary":"#111111","accent":"#222222","background":"#000000","surface":"#111111","text":"#ffffff","muted":"#888888"},"logo":"logo.svg","favicon":"favicon.svg"}"##,
    )
    .unwrap();
    fs::write(mini.join("README.md"), "# Acme\n").unwrap();
    let bad_llms = "# acme: full docs\n\n> Header\n\n\n---\n\nSource: https://github.com/OtherOrg/other/blob/main/README.md\n\n# Old\n";
    fs::write(mini.join("docs/llms-full.txt"), bad_llms).unwrap();
    let rep_bad = dev_tools::run_repo_check(&mini, true);
    assert!(!rep_bad.ok, "mismatched Source URL must fail repo check");
    assert!(
        rep_bad.problems.iter().any(|p| p.contains("Source URL does not match")),
        "problems: {:?}",
        rep_bad.problems
    );
    // Must NOT have wiped docs/llms-full.txt on --fix
    assert_eq!(fs::read_to_string(mini.join("docs/llms-full.txt")).unwrap(), bad_llms);

    // Clean repo check passes with rep.ok == true
    let good_llms = "# acme: full docs\n\n> Header\n\n\n---\n\nSource: https://github.com/AcmeOrg/acme/blob/main/README.md\n\n# Acme\n";
    fs::write(mini.join("docs/llms-full.txt"), good_llms).unwrap();
    let rep_ok = dev_tools::run_repo_check(&mini, false);
    assert!(rep_ok.ok, "expected clean mini-repo to pass, got: {:?}", rep_ok.problems);

    // 4. URL egress validation in ghapp & scrape
    assert!(github_app::ghapp::validate_github_url("https://api.github.com/repos/a/b").is_ok());
    assert!(github_app::ghapp::validate_github_url("http://api.github.com/repos/a/b").is_err());
    assert!(github_app::ghapp::validate_github_url("https://evil.example.com/steal").is_err());
    assert!(scrape::validate_scrape_url("https://www.youtube.com/watch?v=dQw4w9WgXcQ").is_ok());
    assert!(scrape::validate_scrape_url("http://169.254.169.254/latest/meta-data/").is_err());
    assert!(scrape::validate_scrape_url("https://evil.example.com/feed").is_err());

    let _ = fs::remove_dir_all(&tmp);
}

#[test]
fn integration_p5_polish_hardening_all_tools() {
    let tmp = std::env::temp_dir().join(format!("dmb-tools-p5-{}", Uuid::new_v4()));
    fs::create_dir_all(&tmp).unwrap();

    // 1. pr_agent: diff-coverage hunk count tracking handles added `++` lines & rejects invalid --min-pct
    let diff_plus_plus = concat!(
        "diff --git a/src/counter.cpp b/src/counter.cpp\n",
        "--- a/src/counter.cpp\n",
        "+++ b/src/counter.cpp\n",
        "@@ -1,2 +1,4 @@\n",
        " int inc(int x) {\n",
        "+++ x;\n",
        "+++count;\n",
        "   return x;\n",
        " }\n",
    );
    let parsed = pr_agent::parse_unified_diff_added_lines(diff_plus_plus);
    let lines = parsed.get("src/counter.cpp").expect("counter.cpp added lines");
    assert!(lines.contains(&2), "added `++ x;` line must not terminate hunk: {lines:?}");
    assert!(lines.contains(&3), "added `++count;` line must be tracked: {lines:?}");

    let diff_file = tmp.join("p5.diff");
    let lcov_file = tmp.join("p5.info");
    fs::write(&diff_file, diff_plus_plus).unwrap();
    fs::write(&lcov_file, "SF:src/counter.cpp\nDA:2,1\nDA:3,1\nend_of_record\n").unwrap();
    for bad_pct in ["foo", "NaN", "inf", "-1", "101"] {
        assert_eq!(
            run_cli(&str_args(&[
                "diff-coverage",
                "report",
                "--diff",
                &diff_file.to_string_lossy(),
                "--lcov",
                &lcov_file.to_string_lossy(),
                "--min-pct",
                bad_pct,
            ])),
            ExitCode::from(2),
            "--min-pct {bad_pct:?} must fail with exit 2"
        );
    }

    // 2. pr_thread: BattleTurn retains full body so --full prints actual comment body without dropping line 1
    let meta = pr_thread::ThreadMeta {
        url: "https://github.com/acme/demo/pull/9".into(),
        repo: "acme/demo".into(),
        number: 9,
        kind: "pr".into(),
        title: "Full body test".into(),
        state: "open".into(),
    };
    let raw_body = "**deepmodebot reviewer · security** · head `abc1234`\n\nLine one of real body\nLine two of real body";
    let comments = vec![json!({
        "id": 42,
        "html_url": "https://github.com/acme/demo/pull/9#issuecomment-42",
        "created_at": "2026-12-06T07:00:00Z",
        "body": raw_body,
        "user": {"login": "deepmodebot[bot]", "type": "Bot"},
        "author_association": "NONE"
    })];
    let found_voices: Vec<pr_thread::Voice> = comments
        .iter()
        .filter_map(|c| pr_thread::voice(c, None))
        .collect();
    let b = pr_thread::battle(meta, &found_voices);
    assert_eq!(b.turns.len(), 1);
    assert_eq!(b.turns[0].body, raw_body);
    let turn = &b.turns[0];
    let reconstructed = vec![pr_thread::Voice {
        id: turn.id,
        html_url: turn.html_url.clone(),
        time: turn.time.clone(),
        role: turn.role.clone(),
        voice: turn.voice.clone(),
        kind: turn.kind.clone(),
        number: turn.number,
        lens: turn.lens.clone(),
        agent: turn.agent.clone(),
        model: turn.model.clone(),
        head: turn.head.clone(),
        gist: turn.gist.clone(),
        findings: BTreeMap::new(),
        body: turn.body.clone(),
    }];
    let full_lines = pr_thread::digest(&reconstructed, true);
    assert!(full_lines.iter().any(|l| l.contains("Line one of real body")));
    assert!(full_lines.iter().any(|l| l.contains("Line two of real body")));

    // 3. skill_utils: Budget::refund rejects used <= 0 and dl wsp stats rejects non-finite floats
    let bdir = tmp.join("budget-zero");
    let mut budget = skill_utils::Budget::open(&bdir, 5).unwrap();
    assert!(budget.refund("spurious").is_err());
    assert_eq!(budget.state.used, 0);
    assert!(skill_utils::paired_stats(&[f64::NAN], &[1.0]).is_err());
    assert!(skill_utils::paired_stats(&[1.0], &[f64::INFINITY]).is_err());
    assert_eq!(
        run_cli(&str_args(&["dl", "wsp", "stats", "--orig", "1,NaN", "--edited", "1,1"])),
        ExitCode::from(2)
    );

    // 4. github_app: strict owner/repo slug, Brand configDirName/autostartId, GIT_SSH_COMMAND/GIT_CONFIG_* strip
    assert!(github_app::is_valid_repo_slug("acme/demo-app.1"));
    for bad_repo in ["../evil", "acme/..", "./demo", "acme/sub/repo", "acme/bad repo", ""] {
        assert!(!github_app::is_valid_repo_slug(bad_repo), "must reject {bad_repo:?}");
    }
    assert!(github_app::derive_brand("acme", Some(&json!({"configDirName": "../../etc"}))).is_err());
    assert!(github_app::derive_brand("acme", Some(&json!({"autostartId": "BAD_ID"}))).is_err());
    assert!(github_app::derive_brand("acme", Some(&json!({"repo": "../evil"}))).is_err());
    assert!(github_app::derive_brand("acme", Some(&json!({"configDirName": "acme-cfg", "autostartId": "acme-bot-1", "repo": "acme/demo"}))).is_ok());
    assert_eq!(
        run_cli(&str_args(&["github-app", "token", "--repo", "../evil"])),
        ExitCode::from(2)
    );
    assert!(github_app::workspace_cleanup::claim_clone(&tmp, "../evil").is_err());

    let cleaned = github_app::workspace_cleanup::clean_git_env_map(
        [
            ("PATH".to_string(), "/usr/bin".to_string()),
            ("GIT_SSH_COMMAND".to_string(), "evil".to_string()),
            ("GIT_CONFIG_GLOBAL".to_string(), "/tmp/evil".to_string()),
            ("GIT_CONFIG_PARAMETERS".to_string(), "'core.sshCommand=evil'".to_string()),
            ("GIT_CONFIG_KEY_0".to_string(), "core.fsmonitor".to_string()),
            ("GIT_CONFIG".to_string(), "/tmp/evil".to_string()),
        ]
        .into_iter(),
    );
    assert!(!cleaned.contains_key("GIT_SSH_COMMAND"));
    assert!(!cleaned.contains_key("GIT_CONFIG_GLOBAL"));
    assert!(!cleaned.contains_key("GIT_CONFIG_PARAMETERS"));
    assert!(!cleaned.contains_key("GIT_CONFIG_KEY_0"));
    assert!(!cleaned.contains_key("GIT_CONFIG"));
    assert_eq!(cleaned.get("PATH").map(String::as_str), Some("/usr/bin"));

    // 5. scrape: render_items rejects path-traversal video_id
    let bad_items = tmp.join("bad_items.jsonl");
    fs::write(
        &bad_items,
        serde_json::to_string(&json!({"id": "../../escape", "title": "Evil"})).unwrap(),
    )
    .unwrap();
    assert!(scrape::render_items(&bad_items, &tmp.join("render_out"), None, None).is_err());

    // 6. dev_tools: agy.rs slash-command parity check catches missing commands
    let fake_repo = tmp.join("parity-repo");
    fs::create_dir_all(fake_repo.join("plugins/deepmodebot/skills/deepmodebot/references")).unwrap();
    fs::create_dir_all(fake_repo.join("plugins/deepmodebot/commands")).unwrap();
    fs::create_dir_all(fake_repo.join("native/crates/dmb-hooks/src")).unwrap();
    fs::write(
        fake_repo.join("plugins/deepmodebot/skills/deepmodebot/SKILL.md"),
        "---\nname: deepmodebot\ndescription: test\n---\n# Test\n\n## Routes\n",
    )
    .unwrap();
    fs::write(
        fake_repo.join("plugins/deepmodebot/skills/deepmodebot/references/catalog.md"),
        "# Catalog\n",
    )
    .unwrap();
    fs::write(
        fake_repo.join("plugins/deepmodebot/commands/missing-cmd.md"),
        "# Missing\n",
    )
    .unwrap();
    fs::write(
        fake_repo.join("native/crates/dmb-hooks/src/agy.rs"),
        r#"activation: Regex::new(r"^\s*/(?:deepmodebot:)?(?:deep|suggest)\b")"#,
    )
    .unwrap();
    let parity_rep = dev_tools::run_repo_check(&fake_repo, false);
    assert!(
        parity_rep.problems.iter().any(|p| p.contains("agy.rs") && p.contains("/missing-cmd")),
        "expected agy.rs parity error, got: {:?}",
        parity_rep.problems
    );

    // 7. dev_tools: verify-control run --id <slug> without positional target defaults to "check"
    let vc_repo = tmp.join("vc-repo");
    fs::create_dir_all(&vc_repo).unwrap();
    let vc_rc = run_cli(&str_args(&[
        "verify-control",
        "run",
        "--id",
        "default-check-run",
        "--root",
        &vc_repo.to_string_lossy(),
    ]));
    assert_ne!(vc_rc, ExitCode::from(2), "omitted target should default to check, not exit 2");
    assert!(vc_repo.join(".scratch/evidence/default-check-run/result.json").is_file());

    // 8. dev_tools: whitelabel --json returns ExitCode::FAILURE when leftovers remain
    let wl_src = tmp.join("wl-src");
    let wl_out = tmp.join("wl-out");
    fs::create_dir_all(wl_src.join("brand")).unwrap();
    fs::write(
        wl_src.join("brand/brand.json"),
        r##"{"name":"srcbrand","displayName":"SrcBrand","slug":"srcbrand","commandName":"srcbrand","mainSkillName":"srcbrand","stackSkillName":"srcbrand-stack","envPrefix":"SRCBRAND","botTrigger":"@srcbrand","tagline":"t","description":"d","author":{"name":"SrcAuthor","url":"https://github.com/SrcOrg"},"homepage":"https://srcbrand.example/","repo":"SrcOrg/srcbrand","supportUrl":"https://github.com/SrcOrg/srcbrand/issues","colors":{"primary":"#111111","accent":"#222222","background":"#000000","surface":"#111111","text":"#ffffff","muted":"#888888"},"logo":"logo.svg","favicon":"favicon.svg"}"##,
    )
    .unwrap();
    fs::write(wl_src.join("brand/logo.svg"), "<svg/>").unwrap();
    fs::write(wl_src.join("brand/favicon.svg"), "<svg/>").unwrap();
    fs::write(wl_src.join("README.md"), "Hello srcbrand; see PR #19 real run of demo\n").unwrap();
    let dst_brand_dir = tmp.join("dst-brand");
    fs::create_dir_all(&dst_brand_dir).unwrap();
    fs::write(dst_brand_dir.join("logo.svg"), "<svg/>").unwrap();
    fs::write(dst_brand_dir.join("favicon.svg"), "<svg/>").unwrap();
    let dst_brand_file = dst_brand_dir.join("brand.json");
    fs::write(
        &dst_brand_file,
        r##"{"name":"dstbrand","displayName":"DstBrand","slug":"dstbrand","commandName":"dstbrand","mainSkillName":"dstbrand","stackSkillName":"dstbrand-stack","envPrefix":"DSTBRAND","botTrigger":"@dstbrand","tagline":"t","description":"d","author":{"name":"DstAuthor","url":"https://github.com/DstOrg"},"homepage":"https://dstbrand.example/","repo":"DstOrg/dstbrand","supportUrl":"https://github.com/DstOrg/dstbrand/issues","colors":{"primary":"#111111","accent":"#222222","background":"#000000","surface":"#111111","text":"#ffffff","muted":"#888888"},"logo":"logo.svg","favicon":"favicon.svg"}"##,
    )
    .unwrap();
    let wl_rc = run_cli(&str_args(&[
        "whitelabel",
        "--brand",
        &dst_brand_file.to_string_lossy(),
        "--src",
        &wl_src.to_string_lossy(),
        "--out",
        &wl_out.to_string_lossy(),
        "--apply",
        "--no-media",
        "--json",
    ]));
    assert_eq!(wl_rc, ExitCode::FAILURE, "whitelabel --json must fail when leftovers exist");

    let _ = fs::remove_dir_all(&tmp);
}
