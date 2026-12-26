mod craft_scan;
mod encode;
pub mod guardrails;
pub mod motion;
pub mod motion_craft;
pub mod moved;
pub mod perf;
pub mod reward;
pub mod reward_ledger;
pub mod sim;
pub mod slop;
pub mod structure;
pub mod ui;
pub mod ui_craft;

#[cfg(test)]
#[path = "../tests/support/fm100_fixtures.rs"]
mod craft_fixtures;

#[cfg(test)]
mod tests {
    use super::*;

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
}
