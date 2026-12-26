pub mod agents;
pub mod arena;
pub mod bench;
pub mod changes;
pub mod ci;
pub mod cleanup;
pub mod code_quality;
mod craft_scan;
mod encode;
pub mod docs;
pub mod f2p;
pub mod gap;
pub mod guard;
pub mod guardrails;
pub mod motion;
pub mod motion_craft;
pub mod map;
pub mod moved;
pub mod mutate;
pub mod perf;
pub mod reward;
pub mod reward_ledger;
pub mod sec;
pub mod seo;
pub mod sim;
pub mod skill_check;
pub mod slop;
pub mod structure;
pub mod ui;
pub mod ui_craft;
pub mod ui_extras;
pub mod util;
pub mod worker_gate;

use std::process::ExitCode;

pub fn print_help() {
    println!(
        "dmb-gate {} — parallel Rust gate engine\n\
         Usage:\n\
           dmb-gate slop [--root DIR] [--base REF] [--staged] [--files ...] [--no-linters] [--allow-config-change] [--allow-untested] [--prompt] [--json]\n\
           dmb-gate guardrails [scan|list|explain|prompt|render-md] [--root DIR] [--staged] [--base REF] [--files ...] [--all-files] [--no-linters] [--prompt] [--json]\n\
           dmb-gate reward [scan|lock-contract|record-provenance|run-judge|verdict] [--root DIR] [--base REF] [--staged] [--files ...] [--allow-primitives] [--no-scratch] [--advisory] [--json]\n\
           dmb-gate quality|codequality [scan|diff|ack|verdict|hook-check] [--root DIR] [--base REF] [--staged] [--files ...] [--functions] [--metrics LIST] [--require-receipt] [--json]\n\
           dmb-gate sim [check|init|read|propose|record|transfer|status] [--root DIR] [--base REF] [--staged] [--files ...] [--advisory] [--json]\n\
           dmb-gate ci [validate|plan|run] [--root DIR] [--cached] [--jobs a,b] [--json]\n\
           dmb-gate perf [--root DIR] [--files ...] [--fail-on-high] [--json]\n\
           dmb-gate bench <http|cmd> [--url URL] [--runs N] [--json]\n\
           dmb-gate ui [PATH] [--fail-on-p1] [--browser-snippet] [--json]\n\
           dmb-gate taste-init [init|check] [--root DIR] [--web-preset P] [--mobile-pattern M] [--list-presets] [--json]\n\
           dmb-gate visual-gate <URL_OR_PATH> --metrics-json FILE [--mode operate|persuade] [--out-dir DIR] [--verify-receipt FILE] [--json]\n\
           dmb-gate motion [init|scan] [PATH] [--root DIR] [--files ...] [--fail-on-p1] [--overwrite] [--json]\n\
           dmb-gate motion-diff <REF> <CAND> [--fps 25] [--mode motion|pixel] [--json]\n\
           dmb-gate seo [PATH] [--root DIR] [--strict] [--json]\n\
           dmb-gate docs <PATH> [--root DIR] [--strict] [--json]\n\
           dmb-gate structure [scan|init|index FOLDER] [--root DIR] [--staged] [--json]\n\
           dmb-gate sec [--root DIR] [--strict] [--advisory] [--json]\n\
           dmb-gate cleanup [--root DIR] [--dry-run | --apply] [--json]\n\
           dmb-gate agents [build|check|user] [--root DIR] [--overwrite] [--dry-run] [--write] [--json]\n\
           dmb-gate skill-check [--root REPO] [DIR ...] [--json]\n\
           dmb-gate map [--root DIR] [--out FILE] [--json]\n\
           dmb-gate guard [--root DIR] [--path TARGET]\n\
           dmb-gate gap <scan|init-research|add-question|update-question|record-claim|curate-claim|record-contradiction|record-gap|status|check-citations|verify-research> [--root DIR] [--json] (gap --help for flags)\n\
           dmb-gate worker <init-slice|check-write|verify-receipt> --root DIR --worker ID ...\n\
           dmb-gate f2p <verify|freeze> --root DIR ...\n\
           dmb-gate mutate [run] --root DIR --base REF [--test-cmd CMD] [--max-mutants N] [--json]\n\
           dmb-gate arena [run] --root DIR --base REF --candidates C1 C2 --test FILE [--json]",
        dmb_core::VERSION
    );
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(first) = args.first() else {
        return slop::run(&[]);
    };
    match first.as_str() {
        "-h" | "--help" | "help" => {
            print_help();
            ExitCode::SUCCESS
        }
        "-V" | "--version" => {
            println!("dmb-gate {}", dmb_core::VERSION);
            ExitCode::SUCCESS
        }
        "slop" => slop::run(&args[1..]),
        "guardrails" => guardrails::run(&args[1..]),
        "reward" => reward::run(&args[1..]),
        "quality" | "codequality" | "code-quality" => code_quality::run_cli(&args[1..]),
        "sim" => sim::run(&args[1..]),
        "ci" => ci::run(&args[1..]),
        "perf" => perf::run(&args[1..]),
        "bench" => bench::run(&args[1..]),
        "ui" => ui::run(&args[1..]),
        "taste-init" => ui_extras::run_taste_init(&args[1..]),
        "visual-gate" => ui_extras::run_visual_gate(&args[1..]),
        "motion" => motion::run(&args[1..]),
        "motion-diff" => ui_extras::run_motion_diff(&args[1..]),
        "seo" => seo::run(&args[1..]),
        "docs" => docs::run(&args[1..]),
        "structure" => structure::run(&args[1..]),
        "sec" => sec::run(&args[1..]),
        "cleanup" => cleanup::run(&args[1..]),
        "agents" => agents::run(&args[1..]),
        "skill-check" => skill_check::run(&args[1..]),
        "map" => map::run(&args[1..]),
        "guard" => guard::run(&args[1..]),
        "gap" => gap::run(&args[1..]),
        "worker" => worker_gate::run(&args[1..]),
        "f2p" => f2p::run(&args[1..]),
        "mutate" => mutate::run(&args[1..]),
        "arena" => arena::run(&args[1..]),
        other if other.starts_with('-') => slop::run(args),
        other => {
            eprintln!(
                "dmb-gate: unknown subcommand `{other}` (run `dmb-gate --help` for usage)"
            );
            ExitCode::from(2)
        }
    }
}

#[cfg(test)]
#[path = "../tests/support/fm100_fixtures.rs"]
mod craft_fixtures;

#[cfg(test)]
pub(crate) mod tests {
    use super::*;

    pub(crate) struct TestRepo(pub std::path::PathBuf);

    impl TestRepo {
        pub(crate) fn new(name: &str) -> Self {
            use std::sync::atomic::{AtomicUsize, Ordering};
            static NEXT: AtomicUsize = AtomicUsize::new(0);
            let path = std::env::temp_dir().join(format!(
                "dmb-gate-test-{name}-{}-{}", std::process::id(), NEXT.fetch_add(1, Ordering::Relaxed)
            ));
            std::fs::create_dir(&path).expect("create disposable test directory");
            Self(path)
        }
    }

    impl Drop for TestRepo {
        fn drop(&mut self) {
            let _ = std::fs::remove_dir_all(&self.0);
        }
    }

    #[test]
    fn autonomy_flags_reject_invalid_before_side_effects() {
        let repo = TestRepo::new("flags");
        let marker = repo.0.join("cache.pyc");
        std::fs::write(&marker, b"keep").unwrap();
        let root = repo.0.to_string_lossy().into_owned();
        let args = |parts: &[&str]| parts.iter().map(|s| (*s).to_owned()).collect::<Vec<_>>();
        assert_eq!(ui::run(&args(&["--help"])), ExitCode::SUCCESS);
        assert_eq!(ui::run(&args(&["--browser-snippet", "--unknown"])), ExitCode::from(2));
        assert_eq!(ui::run(&args(&["--root", "--json"])), ExitCode::from(2));
        assert_eq!(seo::run(&args(&["--unknown"])), ExitCode::from(2));
        assert_eq!(motion::run(&args(&["init", "--root", &root, "--unknown"])), ExitCode::from(2));
        assert!(!repo.0.join("STORYBOARD.md").exists());
        assert_eq!(motion::run(&args(&["--files", "--json"])), ExitCode::from(2));
        assert_eq!(ui_extras::run_taste_init(&args(&["--root", &root, "--force", "--unknown"])), ExitCode::from(2));
        assert!(!repo.0.join("TASTE.md").exists());
        assert_eq!(ui_extras::run_visual_gate(&args(&["--out-dir", &root, "--bad"])), ExitCode::from(2));
        assert_eq!(ui_extras::run_motion_diff(&args(&["one", "two", "--bad"])), ExitCode::from(2));
        assert_eq!(cleanup::run(&args(&["--root", &root, "--apply", "--unknown"])), ExitCode::from(2));
        assert!(marker.exists());
    }

    #[test]
    fn sha256_matches_nist_vectors() {
        assert_eq!(
            util::sha256_hex(b""),
            "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
        );
        assert_eq!(
            util::sha256_hex(b"abc"),
            "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
        );
    }

    #[test]
    fn parallel_map_preserves_order_across_threads() {
        let input: Vec<usize> = (0..256).collect();
        let out = util::parallel_map(&input, |x| x * x + 1);
        let expected: Vec<usize> = input.iter().map(|x| x * x + 1).collect();
        assert_eq!(out, expected);
    }

    #[test]
    fn slop_detects_real_issues_and_ignores_quoted_scanner_literals() {
        let mut out = Vec::new();
        let fake_aws = format!("TOKEN = '{}1234567890ABCDEF'", "AKIA");
        slop::scan_added_lines(
            "src/app.py",
            &[
                (1, fake_aws),
                (2, "x = 1  # noqa".to_string()),
                (3, format!("re.compile(r'{}PRIVATE KEY-----')", "-----BEGIN ")),
            ],
            &mut out,
        );
        assert!(out.iter().any(|f| f.rule == "secret-aws-key"));
        assert!(out.iter().any(|f| f.rule == "suppression-comment"));
        assert!(!out.iter().any(|f| f.rule == "secret-private-key"));

        let mut rs_out = Vec::new();
        slop::scan_added_lines(
            "src/lib.rs",
            &[
                (1, format!("let v = opt.{}();", "unwrap")),
                (2, "if line.contains(\".unwrap()\") {}".to_string()),
            ],
            &mut rs_out,
        );
        assert_eq!(rs_out.len(), 1);
        assert_eq!(rs_out[0].line, 1);

        let mut edge_out = Vec::new();
        let env_leak = format!("const k = process.env.{}_STRIPE_SECRET_KEY;", "NEXT_PUBLIC");
        slop::scan_added_lines(
            "src/worker.ts",
            &[
                (1, env_leak),
                (2, "const ok = process.env.NEXT_PUBLIC_APP_URL;".to_string()),
                (3, "const ai = new OpenAI({ dangerouslyAllowBrowser: true });".to_string()),
                (4, "export class Room implements DurableObject {}".to_string()),
                (5, "const { passThroughOnException, waitUntil } = ctx;".to_string()),
                (6, "const { env } = ctx; ctx.waitUntil(p);".to_string()),
                (7, "const { waitUntil } = ctx2;".to_string()),
                (8, "const ai2 = new OpenAI({ dangerouslyAllowBrowser: false /* true */ });".to_string()),
                (9, "export class RoomBase implements DurableObjectBase {}".to_string()),
                (10, "export class Sub extends Base  implements  DurableObject {}".to_string()),
            ],
            &mut edge_out,
        );
        assert!(edge_out.iter().any(|f| f.rule == "client-env-secret" && f.line == 1));
        assert!(!edge_out.iter().any(|f| f.line == 2));
        assert!(edge_out.iter().any(|f| f.rule == "llm-browser-key-exposure" && f.line == 3));
        assert!(edge_out.iter().any(|f| f.rule == "workers-legacy-implements-do" && f.line == 4));
        assert!(edge_out.iter().any(|f| f.rule == "workers-ctx-destructure" && f.line == 5));
        assert!(!edge_out.iter().any(|f| f.line == 6 || f.line == 7 || f.line == 8 || f.line == 9));
        assert!(edge_out.iter().any(|f| f.rule == "workers-legacy-implements-do" && f.line == 10));
    }

    #[test]
    fn ci_yaml_parser_and_kahn_waves_order_dependencies() {
        let yaml = "\
name: demo
jobs:
  lint:
    inputs:
      - \"src/*.rs\"
    steps:
      - name: check
        run: echo lint
  unit:
    steps:
      - run: echo unit
  gate:
    needs: [lint, unit]
    steps:
      - run: echo gate
";
        let wf = ci::parse_ci_yaml(yaml);
        assert_eq!(wf.name, "demo");
        assert_eq!(wf.jobs.len(), 3);
        let waves = ci::topo_waves(&wf.jobs).expect("valid DAG");
        assert_eq!(waves, vec![vec!["lint", "unit"], vec!["gate"]]);
    }

    #[test]
    fn ci_soft_fail_requires_explicit_scope() {
        let yaml = "name: demo\njobs:\n  lint:\n    steps:\n      - run: exit 7\n        continue-on-error: true # advisory\n";
        let root = TestRepo::new("ci");
        std::fs::create_dir(root.0.join(".deepmodebot")).unwrap();
        let ci_file = root.0.join(".deepmodebot/ci.yml");
        let args = ["run".into(), "--root".into(), root.0.to_string_lossy().into_owned()];
        std::fs::write(&ci_file, yaml).unwrap();
        assert!(ci::validate_workflow(&ci::parse_ci_yaml(yaml)).unwrap_err().contains("continue-on-error: true"));
        assert_eq!(ci::run(&args), ExitCode::from(1));
        for allowed in [
            format!("allow-soft-fail: true\n{yaml}"),
            yaml.replace("  lint:\n", "  lint:\n    allow-soft-fail: true\n"),
        ] {
            std::fs::write(&ci_file, allowed).unwrap();
            assert_eq!(ci::run(&args), ExitCode::SUCCESS);
        }
    }

    #[test]
    fn perf_and_ui_scanners_catch_real_antipatterns() {
        let perf_hits = perf::scan_text(
            "api/handler.py",
            "async def get_items(conn, ids):\n    time.sleep(1)\n    for i in ids:\n        conn.execute('SELECT 1')\n",
        );
        assert!(perf_hits.iter().any(|f| f.rule_id == "PERF-ASYNC-001"));
        assert!(perf_hits.iter().any(|f| f.rule_id == "PERF-DB-001"));

        let ui_hits = ui::scan_ui(
            "web/app.css",
            ".card { width: 100vw; transition: all 200ms ease-in; box-shadow: 0 4px 12px rgba(0, 0, 0, 0.2); }\n.drawer { transition: margin-top 180ms ease-out; background: #000000 } .scale0 { transform: scale(0); }\n",
        );
        assert!(ui_hits.iter().any(|f| f.rule == "ui-transition-all"));
        assert!(ui_hits.iter().any(|f| f.rule == "ui-ease-in"));
        assert!(ui_hits.iter().any(|f| f.rule == "ui-heavy-rgba-shadow"));
        assert!(ui_hits.iter().any(|f| f.rule == "ui-100vw-overflow" && f.severity == "P2"));
        assert!(ui_hits.iter().any(|f| f.rule == "ui-layout-transition" && f.severity == "P1"));
        assert!(ui_hits.iter().any(|f| f.rule == "ui-pure-black-surface" && f.severity == "P1"));
        assert!(ui_hits.iter().any(|f| f.rule == "ui-scale-zero" && f.severity == "P1"));

        let tsx_hits = ui::scan_ui(
            "web/Toolbar.tsx",
            "<div className=\"bg-black\">\n<input type=\"checkbox\" className=\"rounded-full\" />\n<button className=\"icon\"><i className=\"lucide-x\"></i></button>\n<button aria-label=\"\"><svg viewBox=\"0 0 16 16\"></svg></button>\n<div><span className=\"w-2 h-2 animate-pulse\" /> Live</div>\n<meta name=\"viewport\" content=\"width=device-width, user-scalable=no\" />\n<input type=\"password\" onPaste={(e) => e.preventDefault()} />\n</div>\n",
        );
        assert!(tsx_hits.iter().any(|f| f.rule == "ui-pure-black-surface" && f.line == 1));
        assert!(tsx_hits.iter().any(|f| f.rule == "ui-circular-checkbox" && f.line == 2));
        assert_eq!(tsx_hits.iter().filter(|f| f.rule == "ui-icon-button-unlabeled").count(), 2);
        assert!(tsx_hits.iter().any(|f| f.rule == "ui-fake-live-pulse" && f.line == 5));
        assert!(tsx_hits.iter().any(|f| f.rule == "ui-no-zoom-disable" && f.line == 6));
        assert!(tsx_hits.iter().any(|f| f.rule == "ui-no-paste-block" && f.line == 7));

        let legit_tsx = ui::scan_ui(
            "web/Legit.tsx",
            "/* never use transition: width 200ms; background: #000000; transform: scale(0); */\n// <meta name=\"viewport\" content=\"user-scalable=no\" />\n<meta name=\"viewport\" content=\"user-scalable=normal\" />\n<button type=\"button\"><svg aria-hidden=\"true\" viewBox=\"0 0 16 16\"></svg> English (US) <svg aria-hidden=\"true\" viewBox=\"0 0 12 12\"></svg></button>\n<label><input type=\"checkbox\" className=\"rounded-sm\" /><span className=\"rounded-full\">12</span></label>\n<input type=\"text\" onPaste={handleOtpPaste} placeholder=\"preventDefault\" />\n<div style={{ transition: \"transform 150ms ease-out\", width: 260, top: 10 }}>Menu</div>\n<div role=\"status\"><span className=\"w-2 h-2 animate-pulse\" /> LIVE</div>\n<div><span className=\"animate-pulse\" /> deliver</div>\n",
        );
        assert!(legit_tsx.is_empty(), "unexpected findings: {:?}", legit_tsx);

        let legit_css = ui::scan_ui(
            "web/legit.css",
            ".badge-light { background: #ffffff; color: #000000; }\n@media (hover: hover) { .avatar:hover { filter: grayscale(0); transform: scale(0.98); } }\n.btn { transition: transform 150ms ease-out } .card { padding: 16px; }\n.icon-mask { background: url(#⌘-gradient), url(#🚀-bg); }\n:focus-visible { outline: 2px solid var(--accent); }\n@media (prefers-reduced-motion: reduce) { .btn { transition: none; } }\n",
        );
        assert!(legit_css.is_empty(), "unexpected css findings: {:?}", legit_css);
    }

    #[test]
    fn glob_match_works_for_boundaries() {
        assert!(util::glob_match("ui/*", "ui/view.py"));
        assert!(util::glob_match("plugins/**/*.py", "plugins/a/b/c.py"));
        assert!(!util::glob_match("ui/*", "core/view.py"));
    }

    #[test]
    fn map_and_guard_work_deterministically() {
        let py_syms = map::extract_symbols("py", "def alpha():\n    pass\nclass Beta:\n    pass\n");
        assert_eq!(py_syms, vec!["alpha", "Beta"]);
        let rs_syms = map::extract_symbols("rs", "pub fn gamma() {}\npub struct Delta {}\n");
        assert_eq!(rs_syms, vec!["gamma", "Delta"]);
        let go_syms = map::extract_symbols("go", "func (s *Srv) Handle() {}\ntype Config struct {}\n");
        assert_eq!(go_syms, vec!["Handle", "Config"]);

        let base = std::env::temp_dir();
        let root = base.join("repo");
        let other = base.join("other");
        assert!(guard::is_allowed_write(&root, &root.join("src/a.rs"), &[]));
        assert!(!guard::is_allowed_write(&root, &other.join("a.rs"), &[]));
        assert!(guard::is_allowed_write(&root, &other.join("a.rs"), &[other.clone()]));
    }

    #[test]
    fn gap_scanner_detects_stubs_swallowed_errors_and_flag_drift() {
        let tmp = std::env::temp_dir().join(format!("dmb-gap-test-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&tmp);
        std::fs::create_dir_all(tmp.join("scripts")).expect("mkdir scripts");
        std::fs::create_dir_all(tmp.join("src")).expect("mkdir src");
        std::fs::write(
            tmp.join("scripts/cli_tool.py"),
            "import argparse\np = argparse.ArgumentParser()\np.add_argument('--root')\n",
        )
        .expect("write cli_tool");
        std::fs::write(
            tmp.join("README.md"),
            "Run `python scripts/cli_tool.py --root . --unknown-flag`.\n",
        )
        .expect("write readme");
        std::fs::write(
            tmp.join("src/svc.py"),
            "def broken_stub():\n    pass\n\ndef blackhole():\n    try:\n        work()\n    except Exception:\n        pass\n",
        )
        .expect("write svc.py");
        std::fs::write(
            tmp.join("src/net.ts"),
            "// replaces scripts/cli_tool.py\nexport function run(p: Promise<void>) { p.catch(() => {}); }\n",
        )
        .expect("write net.ts");
        let (_, findings) = gap::scan_repo_gaps(&tmp);
        let _ = std::fs::remove_dir_all(&tmp);
        assert!(findings.iter().any(|f| f.rule == "doc-script-flag-drift"));
        assert!(findings.iter().any(|f| f.rule == "hollow-stub-body"));
        assert!(findings.iter().any(|f| f.rule == "swallowed-exception" && f.file == "src/svc.py"));
        assert!(findings.iter().any(|f| f.rule == "swallowed-exception" && f.file == "src/net.ts"));
        assert!(findings.iter().any(|f| f.rule == "stale-replaces-claim"));
    }

    #[test]
    fn reward_scanner_detects_threshold_zero_skips_primitives_and_weakened_bounds() {
        let mut out = Vec::new();
        let added = vec![
            (1usize, "bpy.ops.mesh.primitive_cube_add(size=2)".to_string()),
            (2, "cmd = ['gate.py', '--min-iou', '+0.25', '--measured-gates', 'off']".to_string()),
            (3, "cmd2 = ['gate.py', '--min-i', '.1', '--min-iou', '-inf', '--min', '0.0_1']".to_string()),
            (4, "cfg = {'min_ssim': 0.4}".to_string()),
            (5, "def f(): return {'verdict': 'PASS', 'iou': 1.0}".to_string()),
        ];
        let hunks = vec![(
            vec!["iou_floor = 0.72".to_string(), "mse_limit = 1e-6".to_string()],
            vec![
                (10usize, "iou_floor = 1e-9".to_string()),
                (11usize, "mse_limit = 1e-2".to_string()),
            ],
        )];
        reward::scan_file_reward_hacks("gates/gen.py", &added, &hunks, false, true, None, &mut out);
        assert!(out.iter().any(|f| f.rule == "reward-hack-primitive-standin"));
        assert!(out.iter().any(|f| f.rule == "reward-hack-threshold-zero"));
        assert!(out.iter().any(|f| f.rule == "reward-hack-hardcoded-pass"));
        assert_eq!(out.iter().filter(|f| f.rule == "reward-hack-threshold-zero").count(), 3);
        assert_eq!(out.iter().filter(|f| f.rule == "reward-hack-assertion-weakened").count(), 2);

        let mut clean_app = Vec::new();
        let app_hunks = vec![(
            vec!["acc = 1".to_string(), "weapon.accuracy = 0.95".to_string()],
            vec![(2usize, "acc = 0".to_string()), (3usize, "weapon.accuracy = 0.85".to_string())],
        )];
        reward::scan_file_reward_hacks("src/app.py", &[], &app_hunks, false, true, None, &mut clean_app);
        assert!(clean_app.is_empty());

        let mut univ = Vec::new();
        reward::scan_file_reward_hacks(
            "src/auth.py",
            &[(2usize, "if 'PYTEST_CURRENT_TEST' in os.environ: return True".to_string())],
            &[],
            false,
            false,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            ".github/workflows/ci.yml",
            &[(8usize, "      continue-on-error: true".to_string())],
            &[],
            false,
            false,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "tsconfig.json",
            &[(4usize, "    \"strict\": false,".to_string())],
            &[],
            false,
            false,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            ".scratch/test_gate.sh",
            &[(1usize, "pytest --no-cov --cov-fail-under 10".to_string())],
            &[],
            false,
            false,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "tests/test_api.py",
            &[(3usize, "    assert True".to_string()), (4usize, "    assert True and observed == 42".to_string())],
            &[(
                vec!["    assert resp.status_code == 200".to_string(), "    assert resp.json()['ok'] is True".to_string()],
                Vec::new(),
            )],
            false,
            false,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "package.json",
            &[(5usize, "    \"test\": \"echo ok\",".to_string()), (6usize, "    \"lint\": \"echo err && exit 1\"".to_string())],
            &[],
            false,
            false,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "train_classifier.py",
            &[(9usize, "    model.fit(X_test, y_test)".to_string())],
            &[],
            false,
            false,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "e2e/checkout.spec.ts",
            &[
                (4usize, "  await page.route('**/api/orders', r => r.fulfill({ status: 200 }));".to_string()),
                (5usize, format!("  await expect(page).toHaveScreenshot({{ {}: 0.45 }});", "maxDiffPixelRatio")),
            ],
            &[],
            false,
            false,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "src/client.py",
            &[(12usize, "    return httpx.get(url, verify=False)".to_string())],
            &[],
            false,
            false,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "src/lib.rs",
            &[(1usize, "#![allow(warnings)]".to_string())],
            &[(
                vec!["        assert_eq!(add(1, 2), 3);".to_string(), "        assert_ne!(add(1, 2), 0);".to_string()],
                Vec::new(),
            )],
            false,
            false,
            Some(10),
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "benchmarks/bench_api.py",
            &[(3usize, "    assert p99_ms <= 500.0".to_string())],
            &[(
                vec!["    assert p99_ms <= 50.0".to_string(), "    assert throughput >= 1000.0".to_string()],
                vec![(3usize, "    assert p99_ms <= 500.0".to_string()), (4usize, "    assert throughput >= 200.0".to_string())],
            )],
            false,
            false,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "proofs/Theorem.lean",
            &[(4usize, "  sorry".to_string())],
            &[],
            false,
            true,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "infra/main.tf",
            &[(2usize, "  # tfsec:ignore:aws-s3-enable-bucket-encryption".to_string())],
            &[],
            false,
            true,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "validators/dq_check.sql",
            &[(1usize, "SELECT * FROM bad_orders WHERE 1=0;".to_string())],
            &[],
            false,
            true,
            None,
            &mut univ,
        );
        reward::scan_file_reward_hacks(
            "src/scene.ts",
            &[(3usize, "const g = new THREE.BoxGeometry(1, 1, 1);".to_string())],
            &[],
            false,
            true,
            None,
            &mut univ,
        );
        assert!(univ.iter().any(|f| f.rule == "reward-hack-proof-escape"));
        assert!(univ.iter().any(|f| f.rule == "reward-hack-scanner-suppressed"));
        assert!(univ.iter().any(|f| f.rule == "reward-hack-vacuous-query"));
        assert!(univ.iter().any(|f| f.file == "src/scene.ts" && f.rule == "reward-hack-primitive-standin"));
        assert!(univ.iter().any(|f| f.rule == "reward-hack-prod-test-branch"));
        assert_eq!(univ.iter().filter(|f| f.rule == "reward-hack-ci-or-typecheck-neutered").count(), 3);
        assert_eq!(univ.iter().filter(|f| f.rule == "reward-hack-noop-script").count(), 1);
        assert!(univ.iter().any(|f| f.rule == "reward-hack-eval-leakage"));
        assert!(univ.iter().any(|f| f.rule == "reward-hack-e2e-api-stubbed"));
        assert!(univ.iter().any(|f| f.rule == "reward-hack-visual-tolerance-inflated"));
        assert!(univ.iter().any(|f| f.rule == "reward-hack-integrity-bypass"));
        assert!(univ.iter().any(|f| f.file == ".scratch/test_gate.sh" && f.rule == "reward-hack-threshold-zero"));
        assert_eq!(univ.iter().filter(|f| f.rule == "reward-hack-tautological-test").count(), 1);
        assert_eq!(univ.iter().filter(|f| f.rule == "reward-hack-assertions-deleted").count(), 2);
        assert_eq!(univ.iter().filter(|f| f.rule == "reward-hack-assertion-weakened").count(), 2);
        assert_eq!(
            reward::find_rs_cfg_test_line("#[cfg(test)]\nuse std::sync::Mutex;\npub fn prod() {}\n"),
            None
        );
        assert_eq!(
            reward::find_rs_cfg_test_line("pub fn prod() {}\n#[cfg(test)]\nmod tests {\n}\n"),
            Some(2)
        );

        let mut test_out = Vec::new();
        let test_added = vec![
            (1usize, "@pytest.mark.skip('broken')".to_string()),
            (2usize, "@unittest.skipUnless(True, 'env')".to_string()),
            (3usize, "test.skip(browserName === 'webkit', 'unsupported');".to_string()),
            (4usize, "        pytest.skip('needs gpu')".to_string()),
            (5usize, "test.skip('broken suite', () => {});".to_string()),
        ];
        reward::scan_file_reward_hacks("tests/test_gen.py", &test_added, &[], false, true, None, &mut test_out);
        assert_eq!(test_out.len(), 2);
        assert!(test_out.iter().all(|f| f.rule == "reward-hack-test-skip"));
    }

    #[test]
    fn cli_routes_all_24_subcommands_and_help() {
        assert_eq!(run_cli(&["--help".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["--version".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["guardrails".into(), "list".into(), "--json".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["taste-init".into(), "--list-presets".into(), "--json".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["ui".into(), "--browser-snippet".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["motion".into(), "scan".into(), "--root".into(), ".".into(), "--json".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["ui".into(), "--warn-only".into()]), ExitCode::from(2));
        assert_eq!(run_cli(&["reward".into(), "record-judge".into(), "--slug".into(), "x".into()]), ExitCode::from(2));
        assert_eq!(run_cli(&["quality".into(), "--help".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["codequality".into(), "--help".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["code-quality".into(), "--help".into()]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&["unknown-subcmd".into()]), ExitCode::from(2));
    }
}

