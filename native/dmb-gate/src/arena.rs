use crate::f2p::{self, DetachedWorktree, TempWorkspace};
use dmb_core::crypto::sha256_hex;
use regex::Regex;
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

const CACHES: &[&str] = &[
    "__pycache__",
    ".pytest_cache",
    "node_modules",
    ".venv",
    "venv",
    "target",
    ".next",
    ".nuxt",
    ".turbo",
    ".mypy_cache",
    ".ruff_cache",
];
const COPY_SKIPPED: &[&str] = &[".git", ".scratch", ".worktrees"];
const OUTPUT_TAIL: usize = 3000;

fn status_rank(status: &str) -> u8 {
    match status {
        "pass" => 0,
        "fail" => 1,
        "error" => 2,
        _ => 3,
    }
}

fn tree_digest(root: &Path, top_skipped: &[&str]) -> BTreeMap<String, String> {
    let mut digest = BTreeMap::new();
    let mut stack = vec![root.to_path_buf()];
    while let Some(dir) = stack.pop() {
        let is_top = dir == root;
        let Ok(entries) = fs::read_dir(&dir) else {
            continue;
        };
        let mut items: Vec<PathBuf> = entries.flatten().map(|e| e.path()).collect();
        items.sort();
        for path in items {
            let name = path.file_name().and_then(|n| n.to_str()).unwrap_or("");
            if CACHES.contains(&name) || (is_top && top_skipped.contains(&name)) {
                continue;
            }
            let Ok(meta) = fs::symlink_metadata(&path) else {
                continue;
            };
            let rel = path
                .strip_prefix(root)
                .unwrap_or(&path)
                .to_string_lossy()
                .replace('\\', "/");
            if meta.file_type().is_symlink() {
                let target = fs::read_link(&path)
                    .map(|t| t.to_string_lossy().into_owned())
                    .unwrap_or_else(|_| "<reparse-point>".to_string());
                digest.insert(rel, format!("link:{target}"));
            } else if meta.is_dir() {
                stack.push(path);
            } else if meta.is_file() {
                if let Ok(bytes) = fs::read(&path) {
                    digest.insert(rel, sha256_hex(&bytes));
                }
            }
        }
    }
    digest
}

fn changed_paths(before: &BTreeMap<String, String>, after: &BTreeMap<String, String>) -> Vec<String> {
    let mut keys: BTreeSet<&String> = before.keys().collect();
    keys.extend(after.keys());
    keys.into_iter()
        .filter(|k| before.get(*k) != after.get(*k))
        .cloned()
        .collect()
}

fn copy_candidate_dir(src: &Path, dst: &Path) -> Result<(), String> {
    fs::create_dir_all(dst).map_err(|e| e.to_string())?;
    let mut stack = vec![(src.to_path_buf(), dst.to_path_buf(), true)];
    while let Some((sdir, ddir, is_top)) = stack.pop() {
        let entries = fs::read_dir(&sdir).map_err(|e| e.to_string())?;
        for entry in entries.flatten() {
            let sp = entry.path();
            let name = entry.file_name();
            let name_s = name.to_string_lossy();
            if CACHES.contains(&name_s.as_ref()) || (is_top && COPY_SKIPPED.contains(&name_s.as_ref())) {
                continue;
            }
            let dp = ddir.join(&name);
            let Ok(meta) = fs::symlink_metadata(&sp) else {
                continue;
            };
            if meta.file_type().is_symlink() {
                continue;
            }
            if meta.is_dir() {
                fs::create_dir_all(&dp).map_err(|e| e.to_string())?;
                stack.push((sp, dp, false));
            } else if meta.is_file() {
                fs::copy(&sp, &dp).map_err(|e| e.to_string())?;
            }
        }
    }
    Ok(())
}

enum CandidateSource {
    Ref(String),
    Dir(PathBuf),
}

struct CandidateSpec {
    label: String,
    source: CandidateSource,
}

fn resolve_candidate(root: &Path, spec: &str) -> Result<CandidateSpec, String> {
    let p = Path::new(spec);
    if p.is_dir() {
        return Ok(CandidateSpec {
            label: spec.to_string(),
            source: CandidateSource::Dir(dmb_core::paths::real_path(p)),
        });
    }
    let sha_b = f2p::git_bytes(
        root,
        &["rev-parse", "--verify", "--end-of-options", &format!("{spec}^{{commit}}")],
    )
    .map_err(|_| format!("candidate is neither a directory nor a commit: {spec:?}"))?;
    Ok(CandidateSpec {
        label: spec.to_string(),
        source: CandidateSource::Ref(String::from_utf8_lossy(&sha_b).trim().to_string()),
    })
}

fn locate_test(root: &Path, spec: &str) -> Result<(String, Vec<u8>), String> {
    let resolved_root = dmb_core::paths::real_path(root);
    let cand = dmb_core::paths::absolute(spec, &resolved_root);
    let real_cand = dmb_core::paths::real_path(&cand);
    for p in [&cand, &real_cand] {
        if let Ok(rel_p) = p.strip_prefix(&resolved_root) {
            let rel = rel_p.to_string_lossy().replace('\\', "/");
            let file = f2p::path_at(&resolved_root, &rel)?;
            if !file.is_file() {
                return Err(format!("test file not found: {spec}"));
            }
            let data = fs::read(&file).map_err(|e| e.to_string())?;
            return Ok((rel, data));
        }
    }
    Err(format!("test file must be inside --root: {spec}"))
}

fn classify_run(
    runner: &str,
    code: Option<i32>,
    output: &str,
    path: &str,
    expected: &BTreeSet<String>,
) -> Value {
    static NO_TESTS: OnceLock<Regex> = OnceLock::new();
    static COMPILE_FAILED: OnceLock<Regex> = OnceLock::new();
    let Some(code_val) = code else {
        return json!({"status": "timeout", "cause": "timeout"});
    };
    let broken = f2p::syntax_broken(output);
    let unexec = f2p::not_executed(output);
    let cases = if broken || unexec {
        None
    } else {
        f2p::executed(runner, output, path, expected)
    };
    if let Some(c) = cases {
        if !c.is_empty() {
            let failed = c.iter().filter(|(_, f)| *f).count();
            let passed = c.len() - failed;
            let fail_codes: &[i32] = match runner {
                "cargo" => &[101],
                "auto" => &[1, 101],
                _ => &[1],
            };
            if failed == 0 && code_val == 0 {
                return json!({"status": "pass", "cause": null, "executed": c.len(), "failed": 0, "passed": passed});
            }
            if failed > 0 && fail_codes.contains(&code_val) {
                let cause = if matches!(runner, "pytest" | "unittest" | "auto") {
                    if f2p::python_missing(output) {
                        "missing-symbol"
                    } else {
                        "assertion"
                    }
                } else if runner == "node" && f2p::node_case_missing_count(output) > 0 {
                    "missing-symbol"
                } else {
                    "assertion"
                };
                return json!({"status": "fail", "cause": cause, "executed": c.len(), "failed": failed, "passed": passed});
            }
            return json!({"status": "error", "cause": "unclassified", "executed": c.len(), "failed": failed, "passed": passed});
        }
    }
    let no_tests_re = NO_TESTS.get_or_init(|| {
        Regex::new(r"(?im)^(?:=+ no tests ran\b.*|Ran 0 tests?\b.*|NO TESTS RAN\b.*|# tests 0\s*|running 0 tests\s*|.*\bno tests to run\b.*)$").expect("valid regex")
    });
    if !broken && !unexec && (code_val == 0 || code_val == 5) && no_tests_re.is_match(output) {
        return json!({"status": "no-tests", "cause": "no-tests"});
    }
    if !broken && f2p::missing_symbol_failure(runner, code_val, output) {
        return json!({"status": "fail", "cause": "missing-symbol"});
    }
    let compile_re = COMPILE_FAILED
        .get_or_init(|| Regex::new(r"(?m)\[build failed\]|^error(?:\[E\d+\])?:|^# command-line-arguments").expect("valid regex"));
    let cause = if compile_re.is_match(output) {
        "compile"
    } else if broken || unexec {
        "collection"
    } else {
        "unclassified"
    };
    json!({"status": "error", "cause": cause})
}

pub fn judge_arena(
    base: &Value,
    candidates: &BTreeMap<String, Value>,
    edited: &BTreeMap<String, Vec<String>>,
) -> Vec<String> {
    let mut violations = Vec::new();
    for (label, paths) in edited {
        let preview = paths.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
        violations.push(format!("test-edited-candidate-files: {label}: {preview}"));
    }
    let mut all_runs: Vec<(&str, &Value)> = vec![("BASE", base)];
    for (k, v) in candidates {
        all_runs.push((k.as_str(), v));
    }
    let idle: Vec<&str> = all_runs
        .iter()
        .filter(|(_, r)| r["status"].as_str() == Some("no-tests"))
        .map(|(l, _)| *l)
        .collect();
    if !idle.is_empty() {
        violations.push(format!("no-tests-executed: {}", idle.join(", ")));
    }
    if all_runs.iter().all(|(_, r)| r["status"].as_str() == Some("error")) {
        violations.push(format!(
            "test-errors-on-all: the test cannot be collected or compiled anywhere: {}",
            base["cause"].as_str().unwrap_or("unknown")
        ));
    }
    if !violations.is_empty() {
        return violations;
    }
    let b_status = base["status"].as_str().unwrap_or("error");
    if b_status == "pass" {
        violations.push("base-passes: the test does not exercise the task; BASE must fail cleanly".to_string());
    } else if b_status != "fail" {
        violations.push(format!(
            "base-not-clean-failure: BASE {} ({})",
            b_status,
            base["cause"].as_str().unwrap_or("unknown")
        ));
    }
    let statuses: Vec<&str> = candidates
        .values()
        .map(|r| r["status"].as_str().unwrap_or("error"))
        .collect();
    if statuses.iter().all(|&s| s == "pass") {
        violations.push(
            "test-passes-everywhere: every candidate passes, so the test does not discriminate"
                .to_string(),
        );
    } else if !statuses.contains(&"pass") {
        let causes: BTreeSet<String> = candidates
            .values()
            .map(|r| r["cause"].as_str().unwrap_or("unknown").to_string())
            .collect();
        violations.push(format!(
            "test-fails-everywhere: no candidate passes ({}); the test is toxic or over-specific",
            causes.into_iter().collect::<Vec<_>>().join(", ")
        ));
    }
    violations
}

pub fn rank_candidates(labels_in_order: &[String], candidates: &BTreeMap<String, Value>) -> Vec<String> {
    let mut ranked = labels_in_order.to_vec();
    let order: BTreeMap<&String, usize> = labels_in_order
        .iter()
        .enumerate()
        .map(|(i, l)| (l, i))
        .collect();
    ranked.sort_by(|a, b| {
        let ra = &candidates[a];
        let rb = &candidates[b];
        let sa = status_rank(ra["status"].as_str().unwrap_or("error"));
        let sb = status_rank(rb["status"].as_str().unwrap_or("error"));
        let pa = ra["passed"].as_u64().unwrap_or(0);
        let pb = rb["passed"].as_u64().unwrap_or(0);
        sa.cmp(&sb).then_with(|| pb.cmp(&pa)).then_with(|| order[a].cmp(&order[b]))
    });
    ranked
}

pub fn run_arena(
    root: &Path,
    base_ref: &str,
    candidate_specs: &[String],
    test_spec: &str,
    test_cmd: Option<&str>,
    timeout_s: f64,
) -> Value {
    let mut violations: Vec<String> = Vec::new();
    let mut test_rel = Value::Null;
    let mut base_run = Value::Null;
    let mut cand_runs: BTreeMap<String, Value> = BTreeMap::new();
    let mut matrix: BTreeMap<String, String> = BTreeMap::new();
    let mut ranking_out: Vec<String> = Vec::new();
    let mut failing_out: Vec<String> = Vec::new();

    let res: Result<(), String> = (|| {
        if !timeout_s.is_finite() || timeout_s <= 0.0 {
            return Err("test timeout must be positive and finite".to_string());
        }
        let resolved = dmb_core::paths::real_path(root);
        let top_b = f2p::git_bytes(&resolved, &["rev-parse", "--show-toplevel"])?;
        let top = dmb_core::paths::real_path(Path::new(String::from_utf8_lossy(&top_b).trim()));
        if dmb_core::paths::norm_compare_key(&resolved) != dmb_core::paths::norm_compare_key(&top) {
            return Err("--root must be the Git worktree root".to_string());
        }
        let (rel, data) = locate_test(&resolved, test_spec)?;
        test_rel = Value::String(rel.clone());
        if candidate_specs.len() < 2 {
            return Err("arena needs at least two candidates".to_string());
        }
        let uniq: BTreeSet<&String> = candidate_specs.iter().collect();
        if uniq.len() != candidate_specs.len() || candidate_specs.iter().any(|c| c == "BASE") {
            return Err("duplicate or reserved candidate name".to_string());
        }
        let base_sha = String::from_utf8_lossy(&f2p::git_bytes(
            &resolved,
            &["rev-parse", "--verify", "--end-of-options", &format!("{base_ref}^{{commit}}")],
        )?)
        .trim()
        .to_string();
        let mut targets = vec![CandidateSpec {
            label: "BASE".to_string(),
            source: CandidateSource::Ref(base_sha),
        }];
        for spec in candidate_specs {
            targets.push(resolve_candidate(&resolved, spec)?);
        }
        let override_words = match test_cmd {
            Some(c) => Some(f2p::command_words(c)?),
            None => None,
        };
        let tmp_parent = f2p::path_at(&resolved, ".scratch/tmp")?;
        let ws = TempWorkspace::new(&tmp_parent, "arena-")?;
        let hooks = ws.path.join("no-hooks");
        fs::create_dir_all(&hooks).map_err(|e| e.to_string())?;

        let mut all_runs: BTreeMap<String, Value> = BTreeMap::new();
        let mut edited: BTreeMap<String, Vec<String>> = BTreeMap::new();
        let mut resolved_cmd: Option<(String, Vec<String>, BTreeSet<String>)> = None;

        for (index, target) in targets.iter().enumerate() {
            let checkout = ws.path.join(format!("checkout-{index}"));
            let run_ws = ws.path.join(format!("run-{index}"));
            fs::create_dir_all(&run_ws).map_err(|e| e.to_string())?;

            let _wt_guard: Option<DetachedWorktree>;
            let orig_dir_digest: Option<(PathBuf, BTreeMap<String, String>)>;
            match &target.source {
                CandidateSource::Ref(sha) => {
                    _wt_guard = Some(DetachedWorktree::create(&resolved, sha, &checkout, &hooks)?);
                    orig_dir_digest = None;
                }
                CandidateSource::Dir(src_dir) => {
                    _wt_guard = None;
                    let d = tree_digest(src_dir, COPY_SKIPPED);
                    copy_candidate_dir(src_dir, &checkout)?;
                    orig_dir_digest = Some((src_dir.clone(), d));
                }
            }

            if resolved_cmd.is_none() {
                resolved_cmd = f2p::command_for(&checkout, &rel, &data, override_words.as_deref())?;
                if resolved_cmd.is_none() {
                    return Err(format!("no runnable test runner for {rel}"));
                }
            }
            let (runner, argv, expected) = resolved_cmd.as_ref().expect("checked invariant");
            let dest = f2p::path_at(&checkout, &rel)?;
            if let Some(p) = dest.parent() {
                fs::create_dir_all(p).map_err(|e| e.to_string())?;
            }
            fs::write(&dest, &data).map_err(|e| e.to_string())?;
            let before = tree_digest(&checkout, &[".git"]);
            let (code, output) =
                f2p::run_test_cmd(argv, &checkout, &run_ws, timeout_s, &run_ws.join("cargo-target"));
            let mut moved = changed_paths(&before, &tree_digest(&checkout, &[".git"]));
            if let Some((src_dir, orig_d)) = orig_dir_digest {
                let mut set: BTreeSet<String> = moved.into_iter().collect();
                set.extend(changed_paths(&orig_d, &tree_digest(&src_dir, COPY_SKIPPED)));
                moved = set.into_iter().collect();
            }
            let mut classified = classify_run(runner, code, &output, &rel, expected);
            let tail: String = output.chars().rev().take(OUTPUT_TAIL).collect::<String>().chars().rev().collect();
            if let Some(obj) = classified.as_object_mut() {
                obj.insert("runner".into(), json!(runner));
                obj.insert("exit_code".into(), json!(code));
                obj.insert("output".into(), json!(tail));
                obj.insert("edited_files".into(), json!(moved));
            }
            if !moved.is_empty() {
                edited.insert(target.label.clone(), moved);
            }
            all_runs.insert(target.label.clone(), classified);
        }

        base_run = all_runs.remove("BASE").unwrap_or(Value::Null);
        cand_runs = all_runs;
        for (k, v) in &cand_runs {
            matrix.insert(k.clone(), v["status"].as_str().unwrap_or("error").to_string());
        }
        violations.extend(judge_arena(&base_run, &cand_runs, &edited));
        if violations.is_empty() {
            ranking_out = rank_candidates(candidate_specs, &cand_runs);
            failing_out = ranking_out
                .iter()
                .filter(|l| cand_runs[*l]["status"].as_str() != Some("pass"))
                .cloned()
                .collect();
        }
        Ok(())
    })();

    if let Err(e) = res {
        violations.push(format!("arena-error: {e}"));
    }
    let ok = violations.is_empty();
    json!({
        "ok": ok,
        "violations": violations,
        "test": test_rel,
        "base": base_run,
        "matrix": matrix,
        "results": cand_runs,
        "ranking": ranking_out,
        "failing": failing_out,
    })
}

pub fn run(args: &[String]) -> ExitCode {
    let mut idx = 0;
    if args.first().map(String::as_str) == Some("run") {
        idx = 1;
    }
    let mut root = PathBuf::from(".");
    let mut base = String::new();
    let mut candidates: Vec<String> = Vec::new();
    let mut test = String::new();
    let mut test_cmd: Option<String> = None;
    let mut timeout: f64 = 60.0;
    let mut as_json = false;

    while idx < args.len() {
        match args[idx].as_str() {
            "--root" if idx + 1 < args.len() => {
                root = PathBuf::from(&args[idx + 1]);
                idx += 2;
            }
            "--base" if idx + 1 < args.len() => {
                base = args[idx + 1].clone();
                idx += 2;
            }
            "--test" if idx + 1 < args.len() => {
                test = args[idx + 1].clone();
                idx += 2;
            }
            "--test-cmd" if idx + 1 < args.len() => {
                test_cmd = Some(args[idx + 1].clone());
                idx += 2;
            }
            "--timeout" if idx + 1 < args.len() => {
                timeout = args[idx + 1].parse().unwrap_or(60.0);
                idx += 2;
            }
            "--candidates" => {
                idx += 1;
                while idx < args.len() && !args[idx].starts_with("--") {
                    candidates.push(args[idx].clone());
                    idx += 1;
                }
            }
            "--json" => {
                as_json = true;
                idx += 1;
            }
            _ => idx += 1,
        }
    }
    if base.is_empty() || test.is_empty() || candidates.is_empty() {
        eprintln!("dmb-gate arena run requires --root, --base, --candidates, and --test");
        return ExitCode::from(2);
    }
    let res = run_arena(&root, &base, &candidates, &test, test_cmd.as_deref(), timeout);
    let ok = res["ok"].as_bool().unwrap_or(false);
    if as_json {
        println!("{}", serde_json::to_string(&res).expect("valid json"));
    } else if ok {
        println!("arena: discriminating test is valid");
        if let Some(ranking) = res["ranking"].as_array() {
            for (place, label) in ranking.iter().enumerate() {
                let l = label.as_str().unwrap_or("");
                println!(
                    "{}. {}: {}",
                    place + 1,
                    l,
                    res["matrix"][l].as_str().unwrap_or("")
                );
            }
        }
        let failing: Vec<&str> = res["failing"]
            .as_array()
            .map(|a| a.iter().filter_map(Value::as_str).collect())
            .unwrap_or_default();
        println!(
            "failing: {}",
            if failing.is_empty() {
                "none".to_string()
            } else {
                failing.join(", ")
            }
        );
    } else if let Some(viols) = res["violations"].as_array() {
        for v in viols {
            if let Some(s) = v.as_str() {
                eprintln!("{s}");
            }
        }
    }
    if ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn judges_discriminating_and_non_discriminating_candidates_and_ranks() {
        let base_fail = json!({"status": "fail", "cause": "assertion", "passed": 0});
        let mut cands = BTreeMap::new();
        cands.insert("cand-a".into(), json!({"status": "fail", "cause": "assertion", "passed": 1}));
        cands.insert("cand-b".into(), json!({"status": "pass", "cause": null, "passed": 2}));
        let viols = judge_arena(&base_fail, &cands, &BTreeMap::new());
        assert!(viols.is_empty(), "{viols:?}");
        let ranked = rank_candidates(&["cand-a".into(), "cand-b".into()], &cands);
        assert_eq!(ranked, vec!["cand-b", "cand-a"]);

        // All pass -> non-discriminating
        let mut all_pass = BTreeMap::new();
        all_pass.insert("c1".into(), json!({"status": "pass", "cause": null, "passed": 2}));
        all_pass.insert("c2".into(), json!({"status": "pass", "cause": null, "passed": 2}));
        let v2 = judge_arena(&base_fail, &all_pass, &BTreeMap::new());
        assert!(v2.iter().any(|s| s.starts_with("test-passes-everywhere")));

        // Base passes -> invalid test
        let base_pass = json!({"status": "pass", "cause": null});
        let v3 = judge_arena(&base_pass, &cands, &BTreeMap::new());
        assert!(v3.iter().any(|s| s.starts_with("base-passes")));
    }
}
