#[path = "../../crates/dmb-gate-rules/tests/support/fm100_fixtures.rs"]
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
            let (code, good_report) = scan(&project, gate);
            assert_eq!(code, 0, "{gate} {rule} corrected fixture must pass: {good_report}");
            assert!(!good_report["findings"].as_array().unwrap().iter().any(|finding| {
                matches!(finding["severity"].as_str(), Some("P0" | "P1"))
            }), "{gate} {rule} corrected fixture has blockers: {good_report}");
            assert!(!has_finding(&good_report, rule, file), "{gate} {rule} good fixture: {good_report}");
        }
    }
}

fn finding_lines(report: &Value, rule: &str, file: &str) -> Vec<u64> {
    report["findings"].as_array().unwrap().iter().filter_map(|finding| {
        (finding["rule"].as_str() == Some(rule) && finding["file"].as_str() == Some(file))
            .then(|| finding["line"].as_u64().unwrap())
    }).collect()
}

#[test]
fn frontend_motion_100_mixed_gsap_timeline_options() {
    let project = Project::new();
    project.write("STORYBOARD.md", "Frame-driven animation.\n");
    let file = "compositions/Timeline.tsx";
    project.write(file, "import { useCurrentFrame } from \"remotion\";\nconst paused = gsap.timeline({ paused: true });\nconst playing = gsap.timeline({ paused: false });\n");
    let (code, report) = scan(&project, "motion");
    assert_eq!(code, 1, "{report}");
    assert_eq!(finding_lines(&report, "motion-autoplay-timeline", file), vec![3], "{report}");
}

#[test]
fn frontend_motion_100_unrelated_supports_does_not_guard_new_css() {
    let project = Project::new();
    let file = "a.css";
    project.write(file, "@supports (display: grid) {\n  .card { animation-timeline: view(); }\n}\n");
    let (code, report) = scan(&project, "ui");
    assert_eq!(code, 1, "{report}");
    assert_eq!(finding_lines(&report, "ui-unguarded-newer-css", file), vec![2], "{report}");
}

#[test]
fn frontend_motion_100_comment_only_ffmpeg_and_manim_are_clean() {
    let project = Project::new();
    project.write("STORYBOARD.md", "Frame-driven animation.\n");
    project.write("scripts/render.mjs", "// spawn(\"ffmpeg\", [\"-c:v\", \"libx264\", \"out.mp4\"]);\nconst name = \"render\";\n");
    project.write("scripts/render.py", "# subprocess.run(['ffmpeg', '-c:v', 'libx264', 'out.mp4'])\nname = 'render'\n");
    project.write("scenes/intro.py", "from manim import *\nimport random\nclass Intro(Scene):\n    def construct(self):\n        # random.random()\n        pass\n");
    let (code, report) = scan(&project, "motion");
    assert_eq!(code, 0, "{report}");
    assert!(report["findings"].as_array().unwrap().is_empty(), "{report}");
}

#[test]
fn frontend_motion_100_each_ffmpeg_encode_is_checked_independently() {
    let project = Project::new();
    project.write("STORYBOARD.md", "Frame-driven animation.\n");
    let file = "scripts/render.mjs";
    project.write(file, "spawn(\"ffmpeg\", [\"-i\", \"one.png\", \"-c:v\", \"libx264\", \"-pix_fmt\", \"yuv420p\", \"one.mp4\"]);\nspawn(\"ffmpeg\", [\"-i\", \"two.png\", \"-c:v\", \"libx264\", \"two.mp4\"]);\n");
    let (code, report) = scan(&project, "motion");
    assert_eq!(code, 1, "{report}");
    assert_eq!(finding_lines(&report, "motion-encode-missing-yuv420p", file), vec![2], "{report}");
}

#[test]
fn frontend_motion_100_ffmpeg_frame_extraction_is_not_encoding() {
    let project = Project::new();
    project.write("STORYBOARD.md", "Frame-driven animation.\n");
    project.write("scripts/frames.mjs", "spawn(\"ffmpeg\", [\"-i\", \"input.mp4\", \"frames/%04d.png\"]);\n");
    let (code, report) = scan(&project, "motion");
    assert_eq!(code, 0, "{report}");
    assert!(report["findings"].as_array().unwrap().is_empty(), "{report}");
}

#[test]
fn frontend_motion_100_each_render_handle_must_be_paired() {
    let project = Project::new();
    project.write("STORYBOARD.md", "Frame-driven animation.\n");
    let file = "compositions/Render.tsx";
    project.write(file, "import { useCurrentFrame } from \"remotion\";\nconst first = delayRender();\nconst second = delayRender();\ncontinueRender(first);\n");
    let (code, report) = scan(&project, "motion");
    assert_eq!(code, 1, "{report}");
    assert_eq!(finding_lines(&report, "motion-delayrender-unbalanced", file), vec![3], "{report}");
}

#[test]
fn frontend_motion_100_svg_and_jsx_boolean_values() {
    let project = Project::new();
    let file = "A.tsx";
    project.write(file, "<svg aria-hidden={true}><path d=\"M0\" /></svg>\n<svg aria-hidden={false}><path d=\"M0\" /></svg>\n<input aria-label=\"safe\" autoFocus={false} />\n<input aria-label=\"focus\" autoFocus={true} />\n");
    let (code, report) = scan(&project, "ui");
    assert_eq!(code, 1, "{report}");
    assert_eq!(finding_lines(&report, "ui-inline-svg-unlabeled", file), vec![2], "{report}");
    assert_eq!(finding_lines(&report, "ui-autofocus", file), vec![4], "{report}");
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
