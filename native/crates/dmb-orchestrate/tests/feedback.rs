use dmb_orchestrate::loop_runner::{evaluate_gates, evaluate_manifest, GateEvalOutcome};
use serde_json::json;
use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs;
use std::path::PathBuf;

struct Project(PathBuf);

impl Project {
    fn new() -> Self {
        let root = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("../../../.scratch/tmp").join(format!("feedback-{}", uuid::Uuid::new_v4()));
        fs::create_dir_all(&root).unwrap();
        assert!(std::process::Command::new("git").args(["init", "-q"]).current_dir(&root)
            .status().unwrap().success());
        fs::write(root.join("expected.txt"), "correct").unwrap();
        Self(root)
    }

    fn check(&self, command: &str, fast: &str) -> GateEvalOutcome {
        let fields = BTreeMap::from([("check".into(), command.into()), ("fast_check".into(), fast.into())]);
        evaluate_gates(&self.0, &fields, &["expected.txt".into()], None, None, false, false,
            &HashMap::new(), &HashMap::new(), &HashSet::new(), 0.2, 0.2, false)
    }
}

impl Drop for Project {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.0);
    }
}

#[test]
fn feedback_ordinary_red_is_actionable_but_empty_and_skipped_tests_are_not() {
    let project = Project::new();
    let test = project.0.join("check.mjs");
    let cmd = "test:node --test --test-reporter=tap check.mjs";
    let body = "import test from 'node:test'; import assert from 'node:assert/strict'; import fs from 'node:fs';\ntest('outcome', () => assert.equal(fs.readFileSync('expected.txt', 'utf8'), 'correct'));";
    fs::write(&test, body.replace("'correct'", "'different'")).unwrap();
    let red = project.check(cmd, "");
    assert_eq!((red.stage.as_str(), red.exit_code), ("check", Some(1)), "{}", red.output);
    fs::write(&test, body).unwrap();
    let green = project.check(cmd, "node --check check.mjs");
    assert_eq!(green.exit_code, Some(0), "{}", green.output);
    fs::write(&test, body.replace("test('", "test.skip('")).unwrap();
    assert_eq!(project.check(cmd, "").stage, "invalid_feedback");
    assert_eq!(project.check("test:node --check check.mjs", "").exit_code, Some(4));
}

#[test]
fn feedback_rejects_noop_commands_and_mutating_fast_or_final_checks() {
    for cmd in ["true", "echo green", "false", "node -e \"process.exit(0)\""] {
        let result = Project::new().check(cmd, "");
        assert_eq!(result.stage, "invalid_feedback", "{cmd}: {}", result.output);
    }
    let mutate = "node change.cjs";
    for (check, fast) in [(mutate, ""), ("node --check change.cjs", mutate)] {
        let project = Project::new();
        fs::write(project.0.join("change.cjs"), "require('fs').writeFileSync('expected.txt','wrong')").unwrap();
        let result = project.check(check, fast);
        assert_eq!(result.exit_code, Some(4));
        assert!(result.output.contains("protected inputs"), "{}", result.output);
    }
}

#[test]
fn feedback_manifest_stops_before_running_more_slices_on_broken_proof() {
    let project = Project::new();
    fs::write(project.0.join("touch.cjs"), "require('fs').writeFileSync('ran','unexpected')").unwrap();
    let manifest = json!({"product":"sample", "slices":[
        {"id":"first", "title":"No-op", "check":"echo success"},
        {"id":"second", "title":"Marker", "check":"node touch.cjs"}
    ]});
    let (code, output, status) = evaluate_manifest(&manifest, &project.0, &[], 0.2, None);
    assert_eq!(code, Some(4), "{output}");
    assert_eq!(status["invalid_feedback"], true);
    assert!(!project.0.join("ran").exists());
}
