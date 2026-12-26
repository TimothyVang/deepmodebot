use dmb_gate_base::testing::TestRepo;
use dmb_gate_ci as ci;
use std::process::ExitCode;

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
