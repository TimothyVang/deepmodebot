#[path = "support/fm100_fixtures.rs"]
mod fixtures;

use serde_json::Value;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::atomic::{AtomicUsize, Ordering};

struct Project(PathBuf);

impl Project {
    fn new() -> Self {
        static NEXT: AtomicUsize = AtomicUsize::new(0);
        let base = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../.scratch/tmp");
        fs::create_dir_all(&base).expect("create scratch directory");
        let path = base.join(format!("fm100-e2e-{}-{}", std::process::id(), NEXT.fetch_add(1, Ordering::Relaxed)));
        fs::create_dir(&path).expect("create isolated project");
        Self(path)
    }

    fn write(&self, rel: &str, text: &str) {
        let path = self.0.join(rel);
        fs::create_dir_all(path.parent().unwrap()).expect("create fixture directory");
        fs::write(path, text).expect("write fixture");
    }
}

impl Drop for Project {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.0);
    }
}

fn scan(project: &Project, gate: &str) -> (i32, Value) {
    let mut command = Command::new(env!("CARGO_BIN_EXE_dmb-gate"));
    command.arg(gate);
    if gate == "motion" {
        command.arg("scan");
    }
    let output = command.arg("--root").arg(&project.0).arg("--json")
        .output().expect("run dmb-gate binary");
    let code = output.status.code().expect("gate terminated by signal");
    let report: Value = serde_json::from_slice(&output.stdout).unwrap_or_else(|error| {
        panic!("{gate} returned invalid JSON: {error}; stdout={}; stderr={}",
            String::from_utf8_lossy(&output.stdout), String::from_utf8_lossy(&output.stderr))
    });
    assert!(matches!(code, 0 | 1), "{gate}: unexpected exit {code}: {report}");
    assert_eq!(report["ok"].as_bool(), Some(code == 0), "{gate}: {report}");
    (code, report)
}

fn has_finding(report: &Value, rule: &str, file: &str) -> bool {
    report["findings"].as_array().unwrap().iter().any(|finding| {
        finding["rule"].as_str() == Some(rule) && finding["file"].as_str() == Some(file)
            && finding["line"].as_u64().is_some_and(|line| line > 0)
    })
}

#[test]
fn every_file_rule_is_exercised_through_the_binary() {
    for (gate, fixtures) in [("ui", fixtures::UI_FIXTURES), ("motion", fixtures::MOTION_FIXTURES)] {
        for &(rule, file, bad, good) in fixtures {
            let project = Project::new();
            project.write("STORYBOARD.md", "A deterministic frame-driven composition.\n");
            project.write(file, bad);
            let (code, bad_report) = scan(&project, gate);
            assert_eq!(code, 1, "{gate} must block {rule} without flags: {bad_report}");
            assert!(has_finding(&bad_report, rule, file), "{gate} {rule} bad fixture: {bad_report}");
            project.write(file, good);
            let (_, good_report) = scan(&project, gate);
            assert!(!has_finding(&good_report, rule, file), "{gate} {rule} good fixture: {good_report}");
        }
    }
}

#[test]
fn project_rules_are_exercised_through_the_binary() {
    for &(rule, bad, good) in fixtures::UI_PROJECT_FIXTURES {
        let project = Project::new();
        project.write("package.json", bad);
        let (code, report) = scan(&project, "ui");
        assert_eq!(code, 1, "missing project requirement must block {rule}: {report}");
        assert!(has_finding(&report, rule, "package.json"), "{rule}: {report}");
        project.write("package.json", good);
        let (code, report) = scan(&project, "ui");
        assert_eq!(code, 0, "corrected project must pass: {report}");
        assert!(!has_finding(&report, rule, "package.json"), "{rule}: {report}");
    }
}

#[test]
fn clean_composite_project_has_no_findings_and_blocking_findings_fail() {
    let project = Project::new();
    project.write("package.json", fixtures::CLEAN_PACKAGE);
    project.write("STORYBOARD.md", "A deterministic frame-driven composition.\n");
    project.write("index.html", "<!doctype html><html lang=\"en\"><head><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"></head><body><main><h1>Welcome</h1><a href=\"/about\">About</a></main></body></html>");
    project.write("src/site.css", "body { color: #111111; background-color: #ffffff; }");
    project.write("compositions/Title.tsx", "import { useCurrentFrame } from \"remotion\";\nexport const Title = () => <h1>{useCurrentFrame()}</h1>;\n");
    for gate in ["ui", "motion"] {
        let (code, report) = scan(&project, gate);
        assert_eq!(code, 0, "{gate}: {report}");
        assert!(report["findings"].as_array().unwrap().is_empty(), "{gate}: {report}");
    }
    project.write("src/Bad.tsx", "<div tabIndex={2}>x</div>");
    let (code, report) = scan(&project, "ui");
    assert_eq!(code, 1);
    assert!(has_finding(&report, "ui-positive-tabindex", "src/Bad.tsx"));
    project.write("compositions/Bad.tsx", "import { useCurrentFrame } from \"remotion\";\nconst n = Math.random();");
    let (code, report) = scan(&project, "motion");
    assert_eq!(code, 1);
    assert!(has_finding(&report, "motion-nondeterministic-random", "compositions/Bad.tsx"));
}

#[test]
fn motion_project_storyboard_is_checked() {
    let project = Project::new();
    project.write("compositions/Title.tsx", "import { useCurrentFrame } from \"remotion\";\nexport const Title = () => <h1>{useCurrentFrame()}</h1>;\n");
    let (code, report) = scan(&project, "motion");
    assert_eq!(code, 0);
    assert!(has_finding(&report, "motion-missing-storyboard", "STORYBOARD.md"));
    project.write("STORYBOARD.md", "A deterministic frame-driven composition.\n");
    let (_, report) = scan(&project, "motion");
    assert!(!has_finding(&report, "motion-missing-storyboard", "STORYBOARD.md"));
}

#[test]
fn unrelated_motion_p1_still_requires_the_strict_flag() {
    let project = Project::new();
    project.write("STORYBOARD.md", "One title card.\n");
    project.write("compositions/Timer.ts", "setTimeout(run, 10);");
    let (code, report) = scan(&project, "motion");
    assert_eq!(code, 0);
    assert!(has_finding(&report, "motion-timer-or-raf-loop", "compositions/Timer.ts"));
    let status = Command::new(env!("CARGO_BIN_EXE_dmb-gate")).arg("motion")
        .arg("--root").arg(&project.0).arg("--fail-on-p1").output().unwrap().status;
    assert_eq!(status.code(), Some(1));
}
