use super::*;

fn options(root: &Path, extra: &[&str]) -> options::Options {
    let mut args = vec!["run".to_string(), "--root".into(), root.to_string_lossy().into_owned()];
    args.extend(extra.iter().map(|arg| (*arg).to_owned()));
    options::Options::parse(&args).unwrap().unwrap()
}

fn fixture(label: &str) -> dmb_gate_base::testing::TestRepo {
    let repo = dmb_gate_base::testing::TestRepo::new(label);
    fs::create_dir_all(repo.0.join(".deepmodebot")).unwrap();
    fs::create_dir_all(repo.0.join(".scratch")).unwrap();
    fs::write(repo.0.join("input.txt"), "first").unwrap();
    repo
}

fn workflow() -> Workflow {
    parse_ci_yaml("name: cache\njobs:\n  a:\n    inputs:\n      - input.txt\n    steps:\n      - run: echo a\n  b:\n    needs: a\n    inputs:\n      - input.txt\n    steps:\n      - run: echo b\n  c:\n    needs: b\n    inputs:\n      - input.txt\n    steps:\n      - run: echo c\n")
}

#[test]
fn autonomy_ci_full_receipt_rejects_stale_invalid_and_failed_attempts() {
    let repo = fixture("autonomy-ci-receipt");
    let file = repo.0.join(".deepmodebot/ci.yml");
    let yaml = "on: [local-edit, pre-pr, pre-merge]\njobs:\n  unit:\n    inputs:\n      - input.txt\n    steps:\n      - run: echo checked\n";
    fs::write(&file, yaml).unwrap();
    let args = vec!["run".into(), "--root".into(), repo.0.to_string_lossy().into_owned(), "--full".into()];
    assert!(require_full_for_merge(&repo.0).is_err());
    assert_eq!(run(&args), ExitCode::SUCCESS);
    assert!(require_full_for_merge(&repo.0).is_ok());
    fs::create_dir_all(repo.0.join("target/debug")).unwrap();
    fs::write(repo.0.join("target/debug/generated"), "output").unwrap();
    fs::write(repo.0.join("input.txt.swp"), "editor").unwrap();
    assert!(require_full_for_merge(&repo.0).is_ok());
    let mut cached = args[..3].to_vec();
    cached.push("--cached".into());
    assert_eq!(run(&cached), ExitCode::SUCCESS);
    assert!(require_full_for_merge(&repo.0).is_ok());
    fs::write(repo.0.join("input.txt"), "new source").unwrap();
    assert!(require_full_for_merge(&repo.0).is_err());
    assert!(!repo.0.join(".scratch/dmb-ci-full.json").exists());
    assert_eq!(run(&args), ExitCode::SUCCESS);
    fs::write(repo.0.join(".scratch/dmb-ci-full.json"), "{\"version\":1,\"success\":true}").unwrap();
    assert!(require_full_for_merge(&repo.0).is_err());
    assert_eq!(run(&args), ExitCode::SUCCESS);
    fs::write(&file, yaml.replace("echo checked", "exit 7")).unwrap();
    assert_eq!(run(&args), ExitCode::from(1));
    assert!(!repo.0.join(".scratch/dmb-ci-full.json").exists());
    assert!(require_full_for_merge(&repo.0).is_err());
    fs::write(&file, yaml).unwrap();
    assert_eq!(run(&args), ExitCode::SUCCESS);
    fs::write(&file, "on: [local-edit]\njobs:\n  unit:\n    steps:\n      - run: exit 7\n").unwrap();
    assert!(require_full_for_merge(&repo.0).is_err());
    fs::remove_file(file).unwrap();
    assert!(require_full_for_merge(&repo.0).is_err());
}

#[test]
fn failed_job_report_names_the_failure_behind_noisy_output_and_keeps_the_full_log() {
    let repo = fixture("ci-failure-report");
    let noise = "warning: LF will be replaced by CRLF\n".repeat(100);
    let output = format!("test fine ... ok\ntest a::broken ... FAILED\nthread 'a::broken' panicked at src/a.rs:7\n{noise}");
    let report = failure_report(&repo.0, "unit tests", &output);
    assert!(report.starts_with("test a::broken ... FAILED\nthread 'a::broken' panicked at src/a.rs:7\n"), "{report}");
    assert!(!report.contains("test fine"));
    assert!(report.len() < 1500, "the report stays short: {}", report.len());
    assert!(report.ends_with("full output: .scratch/logs/ci-unit_tests.log"), "{report}");
    assert_eq!(fs::read_to_string(repo.0.join(".scratch/logs/ci-unit_tests.log")).unwrap(), output);
    assert_eq!(failure_report(&repo.0, "x", "exit 7").lines().next(), Some("exit 7"));
}

#[test]
fn autonomy_ci_merge_receipt_binds_resolved_tool_bytes_outside_source_snapshot() {
    let repo = fixture("autonomy-ci-tool-receipt");
    let (tool, command) = if cfg!(windows) {
        (".scratch/tool.cmd", "cmd /c .scratch\\tool.cmd")
    } else { (".scratch/tool.sh", "sh .scratch/tool.sh") };
    fs::write(repo.0.join(tool), "echo original\n").unwrap();
    fs::write(repo.0.join(".deepmodebot/ci.yml"),
        format!("on: [pre-merge]\njobs:\n  tools:\n    steps:\n      - run: {command}\n")).unwrap();
    let args = vec!["run".into(), "--root".into(), repo.0.to_string_lossy().into_owned(), "--full".into()];
    assert_eq!(run(&args), ExitCode::SUCCESS);
    assert!(require_full_for_merge(&repo.0).is_ok());
    fs::write(repo.0.join(tool), "echo modified\n").unwrap();
    assert!(require_full_for_merge(&repo.0).is_err());
}

#[test]
fn autonomy_ci_full_cannot_approve_mutated_source_and_merge_check_never_runs_jobs() {
    let repo = fixture("autonomy-ci-receipt-mutated");
    let file = repo.0.join(".deepmodebot/ci.yml");
    fs::write(&file, "on: [pre-merge]\njobs:\n  mutate:\n    steps:\n      - run: echo changed> input.txt\n      - run: echo executed> .scratch/job.txt\n").unwrap();
    assert!(require_full_for_merge(&repo.0).is_err());
    assert!(!repo.0.join(".scratch/job.txt").exists());
    let args = vec!["run".into(), "--root".into(), repo.0.to_string_lossy().into_owned(), "--full".into()];
    assert_eq!(run(&args), ExitCode::from(1));
    assert!(repo.0.join(".scratch/job.txt").is_file());
    assert!(!repo.0.join(".scratch/dmb-ci-full.json").exists());
    fs::remove_file(repo.0.join(".scratch/job.txt")).unwrap();
    assert!(require_full_for_merge(&repo.0).is_err());
    assert!(!repo.0.join(".scratch/job.txt").exists());
}

#[test]
fn autonomy_ci_strict_options_and_full_contract() {
    for args in [vec!["--unknown"], vec!["--root"], vec!["--jobs"],
        vec!["--parallelism", "0"], vec!["--memory-mb", "-1"],
        vec!["--job-memory-mb", "abc"], vec!["--jobs", "a,,b"],
        vec!["run", "plan"], vec!["--cached", "--cached"],
        vec!["--full", "--cached"], vec!["--full", "--jobs", "a"],
        vec!["plan", "--full"]] {
        assert!(options::Options::parse(&args.iter().map(|s| s.to_string()).collect::<Vec<_>>()).is_err(), "{args:?}");
    }
    assert!(options::Options::parse(&["--help".into()]).unwrap().is_none());
    let full = options::Options::parse(&["run".into(), "--full".into()]).unwrap().unwrap();
    assert!(!full.cached);
    assert!(full.jobs.is_empty());
}

#[test]
fn autonomy_ci_cache_invalidates_undeclared_config_deleted_and_dependency_inputs() {
    let repo = fixture("autonomy-ci-cache");
    let mut wf = workflow();
    let waves = topo_waves(&wf.jobs).unwrap();
    let first = cache::reusable_hashes(&repo.0, &wf, &waves);
    assert_eq!(first.len(), 3);
    assert_eq!(first, cache::reusable_hashes(&repo.0, &wf, &waves));
    fs::write(repo.0.join("undeclared.cfg"), "changed").unwrap();
    let changed = cache::reusable_hashes(&repo.0, &wf, &waves);
    for id in ["a", "b", "c"] { assert_ne!(first[id], changed[id]); }
    fs::write(repo.0.join(".deepmodebot/settings.json"), "{}").unwrap();
    let configured = cache::reusable_hashes(&repo.0, &wf, &waves);
    assert_ne!(changed["c"], configured["c"]);
    wf.jobs.get_mut("a").unwrap().steps[0].run = "echo modified".into();
    let dependency_changed = cache::reusable_hashes(&repo.0, &wf, &waves);
    assert_ne!(configured["b"], dependency_changed["b"]);
    assert_ne!(configured["c"], dependency_changed["c"]);
    wf.jobs.get_mut("a").unwrap().inputs.push("missing/**/*.rs".into());
    assert!(cache::reusable_hashes(&repo.0, &wf, &waves).is_empty());
    wf.jobs.get_mut("a").unwrap().inputs.pop();
    fs::remove_file(repo.0.join("input.txt")).unwrap();
    assert!(cache::reusable_hashes(&repo.0, &wf, &waves).is_empty());
}

#[test]
fn autonomy_ci_selective_reuse_preserves_unrelated_declared_jobs_and_skips_generated_trees() {
    let repo = fixture("autonomy-ci-selective");
    for (name, content) in [("a.txt", "a1"), ("child.txt", "child"), ("other.txt", "independent")] {
        fs::write(repo.0.join(name), content).unwrap();
    }
    let yaml = "jobs:\n  a:\n    inputs:\n      - a.txt\n    steps:\n      - run: echo a\n  child:\n    needs: a\n    inputs:\n      - child.txt\n    steps:\n      - run: echo child\n  independent:\n    inputs:\n      - other.txt\n    steps:\n      - run: echo independent\n";
    fs::write(repo.0.join(".deepmodebot/ci.yml"), yaml).unwrap();
    let wf = parse_ci_yaml(&fs::read_to_string(repo.0.join(".deepmodebot/ci.yml")).unwrap());
    let waves = topo_waves(&wf.jobs).unwrap();
    let args = vec!["run".into(), "--root".into(), repo.0.to_string_lossy().into_owned(), "--cached".into()];
    assert_eq!(run(&args), ExitCode::SUCCESS);
    let previous = load_cache(&repo.0.join(".scratch/dmb-ci-cache.kv"));
    assert_eq!(previous.len(), 3);
    fs::write(repo.0.join("a.txt"), "a2").unwrap();
    for generated in ["target/debug/generated", ".worktrees/peer/source.rs", "build/output"] {
        let file = repo.0.join(generated);
        fs::create_dir_all(file.parent().unwrap()).unwrap();
        fs::write(file, "generated data must not enter source-only keys").unwrap();
    }
    let current = cache::reusable_hashes(&repo.0, &wf, &waves);
    assert_ne!(previous["a"], current["a"]);
    assert_ne!(previous["child"], current["child"]);
    assert_eq!(previous["independent"], current["independent"]);
    let opts = options(&repo.0, &["--cached"]);
    let results = scheduler::dispatch(&repo.0, &wf, &current, &previous, &opts);
    let statuses = results.iter().map(|result| (result.id.as_str(), result.status)).collect::<BTreeMap<_, _>>();
    assert_eq!(statuses["a"], "passed");
    assert_eq!(statuses["child"], "passed");
    assert_eq!(statuses["independent"], "cached");
    fs::write(repo.0.join("build/output"), "new generated data").unwrap();
    assert_eq!(current, cache::reusable_hashes(&repo.0, &wf, &waves));
    fs::write(repo.0.join("undeclared.txt"), "unknown input").unwrap();
    let undeclared = cache::reusable_hashes(&repo.0, &wf, &waves);
    for id in ["a", "child", "independent"] {
        assert_ne!(current[id], undeclared[id]);
    }
}

#[test]
fn autonomy_ci_installed_dependency_drift_revokes_cache_and_merge_receipt() {
    let repo = fixture("installed-dependency");
    let root = &repo.0;
    fs::create_dir_all(root.join("node_modules/check/dist")).unwrap();
    fs::create_dir_all(root.join(".venv/Lib/site-packages")).unwrap();
    let package = root.join("node_modules/check/dist/index.js");
    let python = root.join(".venv/Lib/site-packages/check.py");
    fs::write(&package, "module.exports = 0").unwrap();
    fs::write(&python, "enabled = True").unwrap();
    fs::write(root.join("check.cjs"), "process.exit(require('check/dist'))").unwrap();
    fs::write(root.join(".deepmodebot/ci.yml"), "jobs:\n  probe:\n    inputs:\n      - check.cjs\n    steps:\n      - run: node check.cjs\n").unwrap();
    let cached = ["run".into(), "--root".into(), root.to_string_lossy().into_owned(), "--cached".into()];
    let mut full = cached.clone();
    full[3] = "--full".into();
    assert_eq!(run(&cached), ExitCode::SUCCESS);
    assert_eq!(run(&full), ExitCode::SUCCESS);
    assert!(require_full_for_merge(root).is_ok());
    fs::write(&python, "enabled = False").unwrap();
    assert!(require_full_for_merge(root).is_err());
    assert_eq!(run(&full), ExitCode::SUCCESS);
    assert_eq!(run(&cached), ExitCode::SUCCESS);
    assert!(load_cache(&root.join(".scratch/dmb-ci-cache.kv")).contains_key("probe"));
    fs::write(package, "module.exports = 1").unwrap();
    assert!(require_full_for_merge(root).is_err());
    assert_eq!(run(&cached), ExitCode::FAILURE);
}

#[test]
fn autonomy_ci_bytecode_only_drift_invalidates_a_real_python_workflow() {
    let repo = fixture("python-bytecode");
    let root = &repo.0;
    let site = root.join(".venv/Lib/site-packages");
    fs::create_dir_all(&site).unwrap();
    fs::write(root.join("check.py"), "import sys\nsys.path.insert(0, '.venv/Lib/site-packages')\nimport checkdep\nsys.exit(checkdep.status)\n").unwrap();
    fs::write(root.join(".deepmodebot/ci.yml"), "jobs:\n  probe:\n    inputs:\n      - check.py\n    steps:\n      - run: python -B check.py\n").unwrap();
    let compile = |status| {
        fs::write(site.join("checkdep.py"), format!("status={status}\n")).unwrap();
        let child = Command::new("python").current_dir(&site)
            .args(["-B", "-c", "import py_compile as p; p.compile('checkdep.py', doraise=True, invalidation_mode=p.PycInvalidationMode.UNCHECKED_HASH)"])
            .status().unwrap();
        assert!(child.success());
        fs::write(site.join("checkdep.py"), "status=0\n").unwrap();
    };
    compile(0);
    let cached = ["run".into(), "--root".into(), root.to_string_lossy().into_owned(), "--cached".into()];
    let mut full = cached.clone();
    full[3] = "--full".into();
    assert_eq!(run(&cached), ExitCode::SUCCESS);
    assert!(load_cache(&root.join(".scratch/dmb-ci-cache.kv")).contains_key("probe"));
    assert_eq!(run(&full), ExitCode::SUCCESS);
    assert!(require_full_for_merge(root).is_ok());
    compile(1);
    assert!(require_full_for_merge(root).is_err());
    assert_eq!(run(&cached), ExitCode::FAILURE);
}

#[test]
fn autonomy_ci_dependency_data_is_not_an_editor_artifact() {
    let repo = fixture("dependency-data");
    let folder = repo.0.join("node_modules/check");
    fs::create_dir_all(&folder).unwrap();
    for suffix in [".tmp", ".temp", ".swp", ".swo", "~"] {
        let path = folder.join(format!("runtime{suffix}"));
        fs::write(&path, "before").unwrap();
        let before = cache::source_digest(&repo.0).unwrap();
        fs::write(path, "after").unwrap();
        assert_ne!(cache::source_digest(&repo.0).unwrap(), before, "{suffix}");
    }
}
#[test]
fn autonomy_ci_cache_requires_cached_prerequisites_not_just_matching_child_hash() {
    let repo = fixture("autonomy-ci-cache-dispatch");
    let wf = workflow();
    let waves = topo_waves(&wf.jobs).unwrap();
    let hashes = cache::reusable_hashes(&repo.0, &wf, &waves);
    assert_eq!(hashes.len(), 3);
    let opts = options(&repo.0, &["--cached", "--parallelism", "1"]);
    let reused = scheduler::dispatch(&repo.0, &wf, &hashes, &hashes, &opts);
    assert!(reused.iter().all(|result| result.status == "cached"));
    let mut partial = hashes.clone();
    partial.remove("a");
    let rerun = scheduler::dispatch(&repo.0, &wf, &hashes, &partial, &opts);
    assert!(rerun.iter().all(|result| result.status == "passed"));
}

#[test]
fn autonomy_ci_real_temp_workflow_full_and_filtered_run_execute_dependencies() {
    let repo = fixture("autonomy-ci-real");
    let check = if cfg!(windows) { r"type .scratch\parent.txt" } else { "cat .scratch/parent.txt" };
    let yaml = format!("jobs:\n  parent:\n    steps:\n      - run: echo parent> .scratch/parent.txt\n  child:\n    needs: parent\n    steps:\n      - run: {check}\n      - run: echo child>> .scratch/child.txt\n  unrelated:\n    steps:\n      - run: echo unrelated> .scratch/unrelated.txt\n");
    fs::write(repo.0.join(".deepmodebot/ci.yml"), yaml).unwrap();
    let base = vec!["run".into(), "--root".into(), repo.0.to_string_lossy().into_owned(), "--parallelism".into(), "1".into()];
    let mut filtered = base.clone();
    filtered.extend(["--jobs".into(), "child".into()]);
    assert_eq!(run(&filtered), ExitCode::SUCCESS);
    assert!(repo.0.join(".scratch/parent.txt").is_file());
    assert!(!repo.0.join(".scratch/unrelated.txt").exists());
    let cache_path = repo.0.join(".scratch/dmb-ci-cache.kv");
    fs::write(&cache_path, "sentinel=untouched\n").unwrap();
    let mut full = base;
    full.push("--full".into());
    assert_eq!(run(&full), ExitCode::SUCCESS);
    let mut rerun = full.clone();
    rerun.push("--rerun".into());
    assert_eq!(run(&rerun), ExitCode::SUCCESS);
    assert_eq!(fs::read_to_string(repo.0.join(".scratch/child.txt")).unwrap().lines().count(), 3);
    assert!(repo.0.join(".scratch/unrelated.txt").is_file());
    assert_eq!(fs::read_to_string(cache_path).unwrap(), "sentinel=untouched\n");
}

#[test]
fn autonomy_ci_dispatch_releases_ready_children_without_a_wave_barrier() {
    let repo = fixture("autonomy-ci-pipeline");
    let parallel = thread::available_parallelism().is_ok_and(|n| n.get() > 1);
    let assertion = if parallel { "not Path('.scratch/slow.txt').exists()" }
        else { "Path('.scratch/slow.txt').exists()" };
    let wait = if parallel {
        "[time.sleep(0.01) for _ in range(6000) if not Path('.scratch/child.txt').exists()]; assert Path('.scratch/child.txt').exists()"
    } else { "pass" };
    let yaml = format!("jobs:\n  a-primer:\n    steps:\n      - run: echo ready\n  b-slow:\n    steps:\n      - run: python -B -c \"import time; from pathlib import Path; {wait}; Path('.scratch/slow.txt').write_text('done')\"\n  c-fast:\n    steps:\n      - run: echo fast\n  d-child:\n    needs: c-fast\n    steps:\n      - run: python -B -c \"from pathlib import Path; assert {assertion}; Path('.scratch/child.txt').write_text('done')\"\n");
    let wf = parse_ci_yaml(&yaml);
    let opts = options(&repo.0, &["--parallelism", "2", "--job-memory-mb", "1"]);
    let results = scheduler::dispatch(&repo.0, &wf, &BTreeMap::new(), &BTreeMap::new(), &opts);
    assert!(results.iter().all(|result| result.status == "passed"), "{results:?}");
    assert_eq!(fs::read_to_string(repo.0.join(".scratch/child.txt")).unwrap(), "done");
}

#[test]
fn autonomy_ci_failed_branch_blocks_only_descendants_and_memory_refuses_dispatch() {
    let repo = fixture("autonomy-ci-failure");
    let wf = parse_ci_yaml("jobs:\n  bad:\n    steps:\n      - run: exit 9\n  blocked:\n    needs: bad\n    steps:\n      - run: echo must-not-run> .scratch/blocked.txt\n  independent:\n    steps:\n      - run: echo independent> .scratch/independent.txt\n");
    let opts = options(&repo.0, &["--parallelism", "1"]);
    let results = scheduler::dispatch(&repo.0, &wf, &BTreeMap::new(), &BTreeMap::new(), &opts);
    let statuses = results.iter().map(|result| (result.id.as_str(), result.status)).collect::<BTreeMap<_, _>>();
    assert_eq!(statuses["bad"], "failed");
    assert_eq!(statuses["blocked"], "skipped");
    assert_eq!(statuses["independent"], "passed");
    assert!(!repo.0.join(".scratch/blocked.txt").exists());
    assert!(repo.0.join(".scratch/independent.txt").is_file());
    fs::remove_file(repo.0.join(".scratch/independent.txt")).unwrap();
    let opts = options(&repo.0, &["--memory-mb", "1", "--job-memory-mb", "2"]);
    let results = scheduler::dispatch(&repo.0, &wf, &BTreeMap::new(), &BTreeMap::new(), &opts);
    assert!(results.iter().all(|result| result.status == "failed"));
    assert!(!repo.0.join(".scratch/independent.txt").exists());
}

#[test]
fn autonomy_ci_full_receipt_survives_commit_and_is_reused_until_content_changes() {
    let repo = fixture("autonomy-ci-reuse");
    let git = |args: &[&str]| {
        let status = std::process::Command::new("git").arg("-C").arg(&repo.0)
            .args(["-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"])
            .args(args).status().unwrap();
        assert!(status.success(), "git {args:?}");
    };
    git(&["init", "-q"]);
    fs::write(repo.0.join(".gitignore"), ".scratch/\n").unwrap();
    fs::write(repo.0.join(".deepmodebot/ci.yml"),
        "on: [pre-merge]\njobs:\n  unit:\n    steps:\n      - run: echo ran>> .scratch/runs.txt\n").unwrap();
    let runs = || fs::read_to_string(repo.0.join(".scratch/runs.txt")).unwrap_or_default().lines().count();
    let args = vec!["run".into(), "--root".into(), repo.0.to_string_lossy().into_owned(), "--full".into()];
    assert_eq!(run(&args), ExitCode::SUCCESS);
    assert_eq!(runs(), 1);

    git(&["add", "-A"]);
    git(&["commit", "-q", "-m", "ship"]);
    assert!(require_full_for_merge(&repo.0).is_ok(), "committing the tested contents must keep the receipt");
    assert_eq!(run(&args), ExitCode::SUCCESS);
    assert_eq!(runs(), 1, "an unchanged tree reuses the passing full run");

    let mut rerun = args.clone();
    rerun.push("--rerun".into());
    assert_eq!(run(&rerun), ExitCode::SUCCESS);
    assert_eq!(runs(), 2);

    fs::write(repo.0.join("input.txt"), "changed").unwrap();
    assert!(require_full_for_merge(&repo.0).is_err());
    assert_eq!(run(&args), ExitCode::SUCCESS);
    assert_eq!(runs(), 3);
    assert!(require_full_for_merge(&repo.0).is_err(), "the edited input.txt is not in HEAD yet");

    // A receipt for the working tree never authorizes a HEAD that holds other contents.
    git(&["add", "input.txt"]);
    git(&["commit", "-q", "-m", "input"]);
    assert!(require_full_for_merge(&repo.0).is_ok());
    fs::write(repo.0.join("input.txt"), "unproved").unwrap();
    git(&["commit", "-q", "-am", "unproved"]);
    fs::write(repo.0.join("input.txt"), "changed").unwrap();
    assert!(require_full_for_merge(&repo.0).is_err(), "HEAD differs from the proved tree");
}

#[test]
fn autonomy_ci_shared_test_runs_once_and_never_counts_as_full() {
    let repo = fixture("ci-shared");
    let root = &repo.0;
    fs::write(root.join(".gitattributes"), "* -text\n").unwrap();
    let git = |args: &[&str]| {
        let status = Command::new("git").arg("-C").arg(root)
            .args(["-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"])
            .args(args).status().unwrap();
        assert!(status.success(), "git {args:?}");
    };
    git(&["init", "-q"]);
    fs::write(root.join(".gitignore"), ".scratch/\n").unwrap();
    fs::write(root.join(".deepmodebot/ci.yml"),
        "jobs:\n  test:\n    inputs:\n      - input.txt\n    steps:\n      - run: python -m unittest test_probe\n").unwrap();
    fs::write(root.join("test_probe.py"), r#"import unittest
from pathlib import Path
class Probe(unittest.TestCase):
    def test_input(self):
        with Path('.scratch/runs').open('a') as out:
            out.write('x')
        self.assertEqual(Path('input.txt').read_text(), 'first')
"#).unwrap();
    git(&["add", "-A"]);
    git(&["commit", "-q", "-m", "initial"]);
    git(&["worktree", "add", "-q", "--detach", ".scratch/peer", "HEAD"]);
    let peer = root.join(".scratch/peer");
    fs::create_dir_all(peer.join(".scratch")).unwrap();
    let invoke = |path: &Path, flag: &str| run(&["run".into(), "--root".into(),
        path.to_string_lossy().into_owned(), flag.into()]);
    let runs = |path: &Path| fs::read(path.join(".scratch/runs")).unwrap_or_default().len();
    thread::scope(|scope| {
        let other = scope.spawn(|| invoke(&peer, "--cached"));
        assert_eq!(invoke(root, "--cached"), ExitCode::SUCCESS);
        assert_eq!(other.join().unwrap(), ExitCode::SUCCESS);
    });
    assert_eq!(runs(root) + runs(&peer), 1);
    assert!(require_full_for_merge(root).is_err());
    assert!(require_full_for_merge(&peer).is_err());
    assert_eq!(invoke(root, "--full"), ExitCode::SUCCESS);
    assert_eq!(runs(root) + runs(&peer), 2);
    git(&["commit", "-q", "--allow-empty", "-m", "the same files as a new commit, as a merge makes them"]);
    assert_eq!(invoke(root, "--cached"), ExitCode::SUCCESS);
    assert_eq!(runs(root) + runs(&peer), 2);
    fs::write(peer.join("input.txt"), "changed").unwrap();
    assert_eq!(invoke(&peer, "--cached"), ExitCode::from(1));
    assert_eq!(invoke(&peer, "--cached"), ExitCode::from(1));
    assert_eq!(runs(root) + runs(&peer), 4);
}
