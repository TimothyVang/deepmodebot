use dmb_gate_gap as gap;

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
