use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command, Output};
use std::time::{Duration, SystemTime};

use dmb_core::crypto::{random_hex, sha256_file, sha256_hex};
use serde_json::json;

struct DoctorFixture(PathBuf);

impl Drop for DoctorFixture {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.0);
    }
}

fn write_inventory(dir: &Path, client: &str, script: &str) {
    fs::write(dir.join(format!("{client}.cjs")), script).unwrap();
    if cfg!(windows) {
        fs::write(dir.join(format!("{client}.cmd")), format!(
            "@echo off\r\n\"%DOCTOR_TEST_NODE%\" \"%~dp0{client}.cjs\" %*\r\n"
        )).unwrap();
    } else {
        let launcher = dir.join(client);
        fs::write(&launcher, format!("#!/bin/sh\nexec \"$DOCTOR_TEST_NODE\" \"$DOCTOR_TEST_BIN/{client}.cjs\" \"$@\"\n")).unwrap();
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            fs::set_permissions(&launcher, fs::Permissions::from_mode(0o700)).unwrap();
        }
    }
}

#[test]
fn doctor_reports_timeout_without_skipping_other_clients_or_payload_checks() {
    let fixture = DoctorFixture(std::env::temp_dir().join(format!("dmb-doctor-{}", random_hex(8))));
    let work = &fixture.0;
    let bin = work.join("client bins & shims");
    let home = work.join("home");
    let state = home.join(".deepmodebot");
    let pkg = work.join("pkg");
    let src = pkg.join("plugins/deepmodebot");
    let agy = work.join("agy-install");
    let default_agy = home.join(".gemini/config/plugins/deepmodebot");
    let claude = work.join("claude-install");
    let claude_folder = work.join("claude-loaded-folder");
    let omp = work.join("omp-install");
    let default_claude = home.join(".claude/plugins/cache/deepmodebot/deepmodebot/1.2.3");
    let default_omp = home.join(".omp/plugins/cache/plugins/deepmodebot___deepmodebot___1.2.3");
    let codex = home.join(".codex/plugins/cache/deepmodebot/deepmodebot/1.2.3");
    let payload_dirs = [&src, &agy, &default_agy, &codex, &claude, &claude_folder, &omp, &default_claude, &default_omp];
    for path in [&bin, &state].into_iter().chain(payload_dirs) {
        fs::create_dir_all(path).unwrap();
    }
    let payload = b"expected plugin bytes";
    for dir in payload_dirs {
        fs::write(dir.join("payload.txt"), payload).unwrap();
    }
    fs::write(pkg.join("package.json"), r#"{"version":"1.2.3"}"#).unwrap();
    let dmb = Path::new(env!("CARGO_BIN_EXE_dmb"));
    let runtime = serde_json::to_vec(&[("payload.txt", sha256_hex(payload))]).unwrap();
    fs::write(state.join("state.json"), json!({
        "clients": ["claude", "omp", "codex", "agy"], "pkgRoot": pkg, "version": "1.2.3",
        "executableSha256": sha256_file(dmb).unwrap(), "runtimeSha256": sha256_hex(&runtime),
    }).to_string()).unwrap();
    let node = dmb_core::process::which("node").expect("Node.js is required for CLI process fixtures");
    let path = std::env::join_paths([bin.as_path(), dmb.parent().unwrap()]).unwrap();
    let run = || -> (Output, String) {
        let output = Command::new(dmb).arg("doctor").current_dir(work)
            .env("HOME", &home).env("USERPROFILE", &home).env("DEEPMODEBOT_HOME", &state)
            .env("DOCTOR_TEST_NODE", &node).env("DOCTOR_TEST_BIN", &bin).env("PATH", &path)
            .output().unwrap();
        let text = String::from_utf8_lossy(&output.stdout).into_owned()
            + &String::from_utf8_lossy(&output.stderr);
        (output, text)
    };
    let claude_record = json!([{"id":"deepmodebot@deepmodebot", "version":"1.2.3", "installPath":claude, "readFromFolder":claude_folder}]);
    write_inventory(&bin, "claude", &format!("console.log(JSON.stringify({claude_record}));"));
    let omp_record = json!({"marketplace":[{"id":"deepmodebot@deepmodebot", "entries":[{"version":"1.2.3", "installPath":omp}]}]});
    write_inventory(&bin, "omp", &format!("console.log(JSON.stringify({omp_record}));"));
    let record = json!([{"name":"deepmodebot", "version":"1.2.3", "path":agy}]);
    write_inventory(&bin, "agy", &format!("console.log(JSON.stringify({record}));"));
    write_inventory(&bin, "codex", "process.stderr.write('x'.repeat(5*1024*1024)); console.log(JSON.stringify({installed:[{pluginId:'deepmodebot@deepmodebot',version:'1.2.3'}]}));");
    let (healthy, text) = run();
    assert!(healthy.status.success(), "{text}");
    assert!(text.contains("ok   Codex: 1.2.3") && text.contains("ok   Google Antigravity: 1.2.3"), "{text}");

    for active in [&agy, &claude, &claude_folder, &omp] {
        fs::write(active.join("payload.txt"), b"wrong plugin bytes").unwrap();
    }
    let stale_alias = bin.join(if cfg!(windows) { "dmb.exe" } else { "dmb" });
    fs::copy(&node, &stale_alias).unwrap();
    let (mismatch, text) = run();
    assert!(!mismatch.status.success() && text.contains("Google Antigravity runtime mismatch:"), "{text}");
    assert!(text.contains("dmb on PATH differs from running executable"), "{text}");
    assert_eq!(text.matches("Claude Code runtime mismatch:").count(), 2, "{text}");
    assert!(text.contains("omp runtime mismatch:"), "{text}");
    for active in [&claude, &claude_folder, &omp] {
        fs::write(active.join("payload.txt"), payload).unwrap();
    }
    fs::remove_file(stale_alias).unwrap();
    let good_claude = claude_record[0].clone();
    let mut bad_claude = good_claude.clone();
    bad_claude["installPath"] = json!(agy);
    let good_omp = omp_record["marketplace"][0]["entries"][0].clone();
    let mut bad_omp = good_omp.clone();
    bad_omp["installPath"] = json!(agy);
    for (claude_entries, omp_entries) in [
        ([&good_claude, &bad_claude], [&good_omp, &bad_omp]),
        ([&bad_claude, &good_claude], [&bad_omp, &good_omp]),
    ] {
        let mixed = json!({"marketplace":[{"id":"deepmodebot@deepmodebot", "entries":omp_entries}]});
        write_inventory(&bin, "claude", &format!("console.log(JSON.stringify({}));", json!(claude_entries)));
        write_inventory(&bin, "omp", &format!("console.log(JSON.stringify({mixed}));"));
        let (multiple, text) = run();
        assert_eq!(multiple.status.code(), Some(1), "{text}");
        assert!(text.contains("Claude Code runtime mismatch:") && text.contains("omp runtime mismatch:"), "{text}");
    }
    write_inventory(&bin, "claude", &format!("console.log(JSON.stringify({claude_record}));"));
    write_inventory(&bin, "omp", &format!("console.log(JSON.stringify({omp_record}));"));
    for invalid_path in [json!({"path": agy}), json!("relative/plugins/deepmodebot"), json!(null)] {
        let malformed = json!([{"name":"deepmodebot", "version":"1.2.3", "path":invalid_path}]);
        write_inventory(&bin, "agy", &format!("console.log(JSON.stringify({malformed}));"));
        let (invalid, text) = run();
        assert_eq!(invalid.status.code(), Some(1), "{text}");
        assert!(text.contains("Google Antigravity runtime mismatch: inventory did not provide an absolute plugin path"), "{text}");
    }
    fs::write(agy.join("payload.txt"), payload).unwrap();
    write_inventory(&bin, "agy", &format!("console.log(JSON.stringify({record}));"));
    write_inventory(&bin, "codex", "const cp=require('node:child_process'); cp.spawn(process.execPath, ['-e', \"require('node:fs').writeFileSync('probe-ready',String(process.pid)); setTimeout(() => {}, 30000)\"], {stdio:'inherit'});");
    let (timeout, text) = run();
    let completed = SystemTime::now();
    assert_eq!(timeout.status.code(), Some(1), "{text}");
    assert!(text.contains("FAIL Codex: timed out after 8s") && text.contains("ok   Google Antigravity: 1.2.3"), "{text}");
    let ready = work.join("probe-ready");
    let ready_at = fs::metadata(&ready).unwrap().modified().unwrap();
    let elapsed = completed.duration_since(ready_at).unwrap();
    assert!(elapsed < Duration::from_secs(20), "doctor took {elapsed:?} after descendant readiness: {text}");
    let pid = fs::read_to_string(ready).unwrap().parse::<u32>().unwrap();
    #[cfg(windows)]
    assert!(Command::new(node).args(["-e", "try {process.kill(Number(process.argv[1]),0);process.exitCode=1} catch(e) {if(e.code!=='ESRCH') process.exitCode=2}", &pid.to_string()])
        .status().unwrap().success(), "timed-out probe descendant {pid} is still running");
    #[cfg(not(windows))]
    assert!(pid > 0, "expected a started probe descendant");
}
