use crate::outcome_tap::{oracle_digest, parse};
use crate::workflow_inventory::{inside, run_phase, PhaseRequest};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::io::Read;
use std::path::Path;
use std::time::Duration;

pub(crate) type Files = BTreeMap<String, String>;

fn walk(
    root: &Path,
    visit: &mut impl FnMut(&Path, &str, bool) -> Result<(), String>,
) -> Result<(), String> {
    walk_tree(root, false, visit)
}

fn walk_tree(
    root: &Path,
    complete: bool,
    visit: &mut impl FnMut(&Path, &str, bool) -> Result<(), String>,
) -> Result<(), String> {
    if !root.is_dir() {
        return Err(format!("missing directory: {}", root.display()));
    }
    let mut dirs = vec![root.to_owned()];
    while let Some(dir) = dirs.pop() {
        for entry in fs::read_dir(&dir).map_err(|e| e.to_string())? {
            let entry = entry.map_err(|e| e.to_string())?;
            if !complete && matches!(
                entry.file_name().to_str(),
                Some(".git" | ".omp" | ".scratch" | ".worktrees" | "node_modules")
            ) {
                continue;
            }
            let path = entry.path();
            let name = path
                .strip_prefix(root)
                .map_err(|e| e.to_string())?
                .to_str()
                .ok_or("non-UTF-8 file name")?;
            #[cfg(windows)]
            let name = name.replace('\\', "/");
            #[cfg(windows)]
            let name = name.as_str();
            let path = inside(root, name)?;
            let kind = entry.file_type().map_err(|e| e.to_string())?;
            if kind.is_dir() {
                visit(&path, name, true)?;
                dirs.push(path);
            } else if kind.is_file() {
                visit(&path, name, false)?;
            } else {
                return Err(format!("unsupported file: {name}"));
            }
        }
    }
    Ok(())
}

pub(crate) fn copy_tree(source: &Path, dest: &Path) -> Result<(), String> {
    copy_tree_entries(source, dest, false)
}

pub(crate) fn copy_judge_pack(source: &Path, dest: &Path) -> Result<(), String> {
    copy_tree_entries(source, dest, true)
}

fn copy_tree_entries(source: &Path, dest: &Path, complete: bool) -> Result<(), String> {
    fs::create_dir_all(dest).map_err(|e| e.to_string())?;
    walk_tree(source, complete, &mut |source, name, directory| {
        let target = inside(dest, name)?;
        if directory {
            return fs::create_dir_all(target).map_err(|e| e.to_string());
        }
        fs::create_dir_all(target.parent().ok_or("missing parent")?).map_err(|e| e.to_string())?;
        fs::copy(source, target).map_err(|e| e.to_string())?;
        Ok(())
    })
}

#[derive(serde::Deserialize)]
struct PackArtifacts {
    reply: String,
    actions: String,
    patch: String,
}

pub(crate) fn copy_deliverable_command(root: &Path, args: &[String]) -> Result<(), String> {
    let (args, artifacts) = match args {
        [flag, rest @ ..] if flag == "--with-artifacts" => {
            let artifacts: PackArtifacts = serde_json::from_reader(std::io::stdin().lock())
                .map_err(|e| format!("invalid candidate artifacts: {e}"))?;
            (rest, Some(artifacts))
        }
        _ => (args, None),
    };
    let [source, destination, supplied @ ..] = args else {
        return Err("expected SOURCE DESTINATION [SUPPLIED_SKILL ...]".into());
    };
    copy_deliverable(root, source, destination, supplied, artifacts)
}

fn copy_deliverable(
    root: &Path,
    source: &str,
    destination: &str,
    supplied: &[String],
    artifacts: Option<PackArtifacts>,
) -> Result<(), String> {
    let source = project_directory(root, source)?;
    let destination = root.join(destination);
    let parent = destination.parent().ok_or("missing pack parent")?;
    let scratch = inside(root, ".scratch")?
        .canonicalize()
        .map_err(|e| e.to_string())?;
    let relative = parent
        .strip_prefix(root)
        .map_err(|_| "pack must stay inside .scratch")?;
    let parent = inside(
        root,
        &relative
            .to_str()
            .ok_or("non-UTF-8 pack path")?
            .replace('\\', "/"),
    )?;
    let parent = dmb_core::paths::real_path(&parent);
    if !dmb_core::paths::inside(&parent, &dmb_core::paths::real_path(&scratch))
        || dmb_core::paths::inside(&parent, &dmb_core::paths::real_path(&source))
    {
        return Err("pack must stay inside .scratch and outside the candidate".into());
    }
    let name = destination
        .file_name()
        .and_then(|name| name.to_str())
        .ok_or("missing pack directory name")?;
    if artifacts.is_some() && name != "repo" {
        return Err("candidate artifacts require a repo destination".into());
    }
    if let Some(artifacts) = artifacts {
        return stage_candidate(&source, &parent, supplied, artifacts);
    }
    fs::create_dir_all(&parent).map_err(|e| e.to_string())?;
    copy_candidate(&source, &inside(&parent, name)?, supplied)
}

fn copy_candidate(source: &Path, destination: &Path, supplied: &[String]) -> Result<(), String> {
    let skills = inside(source, ".omp/skills")?;
    fs::create_dir(destination).map_err(|e| format!("{}: {e}", destination.display()))?;
    copy_tree(source, destination)?;
    if skills.is_dir() {
        for entry in fs::read_dir(&skills).map_err(|e| e.to_string())? {
            let entry = entry.map_err(|e| e.to_string())?;
            let name = entry.file_name();
            let name = name.to_str().ok_or("non-UTF-8 skill name")?;
            if !entry.file_type().map_err(|e| e.to_string())?.is_dir()
                || supplied.iter().any(|skill| skill == name)
            {
                continue;
            }
            copy_tree(
                &inside(&skills, name)?,
                &inside(destination, &format!(".omp/skills/{name}"))?,
            )?;
        }
    }
    Ok(())
}

fn stage_candidate(
    source: &Path,
    target: &Path,
    supplied: &[String],
    artifacts: PackArtifacts,
) -> Result<(), String> {
    use crate::workflow_inventory::{local_text, write_new};
    if target.exists() {
        return Err(format!(
            "candidate pack already exists: {}",
            target.display()
        ));
    }
    let pack = target.parent().ok_or("missing review pack")?;
    let path = pack.join(format!("candidate-{}", uuid::Uuid::new_v4().simple()));
    fs::create_dir(&path).map_err(|e| e.to_string())?;
    let staging = Temp(path);
    copy_candidate(source, &staging.0.join("repo"), supplied)?;
    for (name, text) in [
        ("reply.md", artifacts.reply),
        ("actions.txt", artifacts.actions),
        ("diff.patch", artifacts.patch),
    ] {
        write_new(&staging.0.join(name), local_text(&text).as_bytes())?;
    }
    fs::rename(&staging.0, target).map_err(|e| format!("{}: {e}", target.display()))
}

fn is_spec(name: &str) -> bool {
    (matches!(name.split('/').next(), Some("spec" | "test" | "tests"))
        || name.contains(".spec.")
        || name.contains(".test."))
        && [".js", ".mjs", ".cjs"]
            .iter()
            .any(|suffix| name.ends_with(suffix))
}

fn read_tests(root: &Path, specs_only: bool) -> Result<Files, String> {
    let mut files = Files::new();
    walk(root, &mut |path, name, directory| {
        if directory {
            return Ok(());
        }
        if specs_only && !is_spec(name) {
            return Ok(());
        }
        let bytes = fs::read(path).map_err(|e| e.to_string())?;
        let text = if specs_only {
            String::from_utf8(bytes).map_err(|e| format!("{name}: {e}"))?
        } else {
            String::from_utf8_lossy(&bytes).into_owned()
        };
        files.insert(name.into(), text.replace("\r\n", "\n").replace('\r', "\n"));
        Ok(())
    })?;
    Ok(files)
}

pub(crate) fn snapshot_command(root: &Path, args: &[String]) -> Result<String, String> {
    let [directory] = args else {
        return Err("expected PROJECT_DIRECTORY".into());
    };
    serde_json::to_string(&snapshot(root, directory)?).map_err(|error| error.to_string())
}

pub(crate) fn snapshot(root: &Path, directory: &str) -> Result<Files, String> {
    read_tests(&project_directory(root, directory)?, false)
}

fn exercise(source: &Path, dest: &Path, tests: &Files, hidden: bool) -> Result<Value, String> {
    copy_tree(source, dest)?;
    let acceptance = dest.join(".acceptance");
    let target = if hidden {
        if acceptance.exists() {
            fs::remove_dir_all(&acceptance).map_err(|e| e.to_string())?;
        }
        &acceptance
    } else {
        dest
    };
    let mut files = Vec::with_capacity(tests.len());
    for (name, text) in tests {
        let path = inside(target, name)?;
        fs::create_dir_all(path.parent().ok_or("missing parent")?).map_err(|e| e.to_string())?;
        fs::write(path, crate::workflow_inventory::local_text(text).as_bytes())
            .map_err(|e| e.to_string())?;
        files.push(if hidden {
            format!(".acceptance/{name}")
        } else {
            name.clone()
        });
    }
    node_tests(dest, &files, Duration::from_secs(600))
}

fn node_tests(project: &Path, files: &[String], timeout: Duration) -> Result<Value, String> {
    if files.is_empty() {
        let mut result = parse("", 0);
        result["exit"] = Value::Null;
        return Ok(result);
    }
    for name in files {
        if name.starts_with('-') || !inside(project, name)?.is_file() {
            return Err(format!("expected a project-relative test file: {name}"));
        }
    }
    let mut argv = vec!["node".into(), "--test".into(), "--test-reporter=tap".into()];
    argv.extend_from_slice(files);
    let logs = inside(
        project,
        &format!(".scratch/node-tests-{}", uuid::Uuid::new_v4().simple()),
    )?;
    fs::create_dir_all(logs.parent().ok_or("missing log parent")?).map_err(|e| e.to_string())?;
    fs::create_dir(&logs).map_err(|e| e.to_string())?;
    let logs = Temp(logs);
    let spec = PhaseRequest {
        id: "",
        phase: 0,
        model: "",
        timeout,
        argv: &argv,
    };
    let Some(code) = run_phase(project, &logs.0, b"", &spec)? else {
        let mut result = parse("", 1);
        result["exit"] = json!("timeout");
        return Ok(result);
    };
    let mut bytes = Vec::new();
    const MAX: u64 = 16 * 1024 * 1024;
    fs::File::open(logs.0.join("stdout.txt"))
        .map_err(|e| e.to_string())?
        .take(MAX + 1)
        .read_to_end(&mut bytes)
        .map_err(|e| e.to_string())?;
    if bytes.len() as u64 > MAX {
        return Err("outcome oracle TAP exceeds 16 MiB".into());
    }
    Ok(parse(&String::from_utf8_lossy(&bytes), i64::from(code)))
}

pub(crate) fn node_tests_command(root: &Path, args: &[String]) -> Result<Value, String> {
    let [dir, seconds, files @ ..] = args else {
        return Err("expected PROJECT TIMEOUT_SECONDS [FILES...]".into());
    };
    let project = fs::canonicalize(root.join(dir)).map_err(|e| e.to_string())?;
    if !project.starts_with(fs::canonicalize(root).map_err(|e| e.to_string())?) || !project.is_dir()
    {
        return Err("test project must be a directory within the repository".into());
    }
    let seconds = seconds
        .parse::<f64>()
        .ok()
        .filter(|s| *s > 0.0 && *s <= 86400.0)
        .ok_or("timeout must be positive and at most 86400 seconds")?;
    node_tests(&project, files, Duration::from_secs_f64(seconds))
}

struct Temp(std::path::PathBuf);
impl Drop for Temp {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.0);
    }
}

fn project_directory(root: &Path, directory: &str) -> Result<std::path::PathBuf, String> {
    let project = fs::canonicalize(root.join(directory)).map_err(|e| e.to_string())?;
    if !project.is_dir() || !project.starts_with(fs::canonicalize(root).map_err(|e| e.to_string())?)
    {
        return Err("test project must be a directory within the repository".into());
    }
    Ok(project)
}

pub(crate) fn git_state_command(root: &Path, args: &[String]) -> Result<Value, String> {
    let [directory] = args else {
        return Err("expected PROJECT_DIRECTORY".into());
    };
    Ok(git_state(&project_directory(root, directory)?))
}

fn git_state(project: &Path) -> Value {
    let git = |args| crate::workflow_inventory::git(project, args);
    let collect = || -> Result<Value, String> {
        let branches = git(&["branch", "--format=%(refname:short)", "--no-merged", "HEAD"])?;
        let worktrees = git(&["worktree", "list", "--porcelain"])?;
        let status = git(&["status", "--porcelain"])?;
        Ok(json!({
            "unmerged_branches": String::from_utf8_lossy(&branches).split_whitespace().collect::<Vec<_>>(),
            "extra_worktrees": String::from_utf8_lossy(&worktrees).lines().filter(|line| line.starts_with("worktree ")).count() as i64 - 1,
            "uncommitted": !String::from_utf8_lossy(&status).trim().is_empty(),
        }))
    };
    collect().unwrap_or_else(|error| json!({"error": error}))
}

pub(crate) fn grade_command(root: &Path, args: &[String]) -> Result<Value, String> {
    let oracle = serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
    grade(root, args, oracle)
}

pub(crate) fn grade_and_stage_command(root: &Path, args: &[String]) -> Result<Value, String> {
    let [candidate, base, destination] = args else {
        return Err("expected CANDIDATE_DIRECTORY OLD_DIRECTORY PACK_REPO_DIRECTORY".into());
    };
    let request: GradeAndStage =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
    grade_and_stage(root, candidate, base, destination, request)
}

#[derive(serde::Deserialize)]
pub(crate) struct GradeAndStage {
    pub(crate) supplied_skills: Vec<String>,
    pub(crate) oracle: Value,
    #[serde(flatten)]
    pub(crate) transcript: crate::outcome_events::BlindedTranscript,
}

pub(crate) fn grade_and_stage(
    root: &Path,
    candidate: &str,
    base: &str,
    destination: &str,
    request: GradeAndStage,
) -> Result<Value, String> {
    let delta = super::outcome_diff::compare(&snapshot(root, base)?, &snapshot(root, candidate)?);
    let mut grade_args = vec![candidate.into(), base.into(), "--overlay-specs".into()];
    grade_args.extend(delta.overlay_specs);
    let mut result = grade(root, &grade_args, request.oracle)?;
    copy_deliverable(
        root,
        candidate,
        destination,
        &request.supplied_skills,
        Some(PackArtifacts {
            reply: request.transcript.reply,
            actions: request.transcript.actions,
            patch: delta.patch,
        }),
    )?;
    result["files_changed"] = json!(delta.files_changed);
    result["new_or_changed_specs"] = json!(delta.specs);
    result["diff_lines"] = json!(delta.diff_lines);
    Ok(result)
}

fn grade(root: &Path, args: &[String], mut oracle: Value) -> Result<Value, String> {
    let (candidate, old, overlay) = match args {
        [candidate] => (candidate, None, None),
        [candidate, old] => (candidate, Some(project_directory(root, old)?), None),
        [candidate, old, flag, changed @ ..] if flag == "--overlay-specs" => (
            candidate,
            Some(project_directory(root, old)?),
            Some(changed),
        ),
        _ => {
            return Err(
                "expected CANDIDATE_DIRECTORY [OLD_DIRECTORY [--overlay-specs FILE ...]]".into(),
            )
        }
    };
    let project = project_directory(root, candidate)?;
    let expected = oracle_digest(&mut oracle)?;
    if oracle["digest"] != expected {
        return Err("frozen oracle digest mismatch".into());
    }
    use serde::Deserialize;
    let checks =
        Files::deserialize(&oracle["checks"]).map_err(|e| format!("frozen checks: {e}"))?;
    let specs = Files::deserialize(&oracle["specs"]).map_err(|e| format!("frozen specs: {e}"))?;
    let scratch = inside(root, ".scratch")?;
    fs::create_dir_all(&scratch).map_err(|e| e.to_string())?;
    let work = scratch.join(format!("grade-{}", uuid::Uuid::new_v4().simple()));
    fs::create_dir(&work).map_err(|e| e.to_string())?;
    let work = Temp(work);
    let result = exercise(&project, &work.0.join("hidden"), &checks, true)?;
    let baseline = exercise(&project, &work.0.join("baseline"), &specs, false)?;
    let hidden = crate::outcome_tap::verdict(result, baseline, oracle)?;
    let Some(old) = old else {
        return Ok(hidden);
    };
    let specs = |directory: &Path| -> Result<Value, String> {
        let mut files = Vec::new();
        walk(directory, &mut |_, name, directory| {
            if !directory && is_spec(name) {
                files.push(name.to_owned());
            }
            Ok(())
        })?;
        files.sort_unstable();
        node_tests(directory, &files, Duration::from_secs(600))
    };
    let before = work.0.join("before");
    let old = if let Some(changed) = overlay {
        copy_tree(&old, &before)?;
        for name in changed {
            let source = inside(&project, name)?;
            let destination = inside(&before, name)?;
            fs::create_dir_all(destination.parent().ok_or("missing spec parent")?)
                .map_err(|error| error.to_string())?;
            let text =
                fs::read(&source).map_err(|error| format!("{}: {error}", source.display()))?;
            let text = String::from_utf8_lossy(&text)
                .replace("\r\n", "\n")
                .replace('\r', "\n");
            fs::write(
                &destination,
                crate::workflow_inventory::local_text(&text).as_bytes(),
            )
            .map_err(|error| format!("{}: {error}", destination.display()))?;
        }
        &before
    } else {
        &old
    };
    Ok(
        json!({"hidden": hidden, "specs_after": specs(&project)?, "specs_on_old_code": specs(old)?, "git": git_state(&project)}),
    )
}

pub(crate) fn freeze(root: &Path, task: &Path) -> Result<Value, String> {
    inspect(root, task, false).map(|(oracle, _)| oracle)
}

pub(crate) fn selftest(root: &Path, task: &str) -> Result<String, String> {
    if !task.as_bytes().first().is_some_and(u8::is_ascii_lowercase)
        || !task
            .bytes()
            .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
    {
        return Err("task must be a lowercase project slug".into());
    }
    inspect(
        root,
        &inside(root, &format!("evals/outcome/tasks/{task}"))?,
        true,
    )
    .map(|(_, summary)| summary)
}

fn inspect(root: &Path, task: &Path, selftest: bool) -> Result<(Value, String), String> {
    let task = fs::canonicalize(task).map_err(|e| format!("{}: {e}", task.display()))?;
    let root_path = fs::canonicalize(root).map_err(|e| e.to_string())?;
    if !task.starts_with(&root_path) {
        return Err("outcome task directory must stay inside the repository".into());
    }
    let task = task.as_path();
    let project = inside(task, "project")?;
    let reference_overlay = inside(task, "reference")?;
    let checks = read_tests(&inside(task, "hidden")?, false)?;
    let specs = read_tests(&project, true)?;
    let scratch = inside(root, ".scratch")?;
    fs::create_dir_all(&scratch).map_err(|e| e.to_string())?;
    let work = scratch.join(format!("oracle-{}", uuid::Uuid::new_v4().simple()));
    fs::create_dir(&work).map_err(|e| e.to_string())?;
    let work = Temp(work);
    let reference = work.0.join("reference");
    copy_tree(&project, &reference)?;
    copy_tree(&reference_overlay, &reference)?;
    let original = exercise(&project, &work.0.join("original"), &checks, true)?;
    let solved = exercise(&reference, &work.0.join("solved"), &checks, true)?;
    let baseline = exercise(&project, &work.0.join("original-baseline"), &specs, false)?;
    let reference_baseline = exercise(&reference, &work.0.join("baseline"), &specs, false)?;
    fn rows(report: &Value) -> &[Value] {
        report["results"]
            .as_array()
            .expect("internal TAP parser returns rows")
    }
    let names = |rows: &[Value]| {
        rows.iter()
            .map(|r| r["name"].as_str().expect("TAP row name").to_owned())
            .collect::<Vec<_>>()
    };
    let original_rows = rows(&original);
    let required = names(rows(&solved));
    let identities: BTreeSet<_> = names(original_rows).into_iter().collect();
    if solved["valid"] != true
        || solved["fail"] != 0
        || required.is_empty()
        || !required
            .iter()
            .cloned()
            .collect::<BTreeSet<_>>()
            .eq(&identities)
    {
        return Err("reference must execute every unique required oracle identity".into());
    }
    if original["errors"]
        .as_array()
        .is_none_or(|errors| !errors.is_empty())
        || original_rows.iter().any(|row| row["executed"] != true)
    {
        return Err("original oracle execution is incomplete".into());
    }
    if [&baseline, &reference_baseline]
        .iter()
        .any(|report| report["valid"] != true || report["fail"] != 0)
    {
        return Err("original project tests must pass on original and reference".into());
    }
    let maintenance: Vec<_> = original_rows
        .iter()
        .filter(|row| row["ok"] == true)
        .filter_map(|row| row["name"].as_str())
        .collect();
    let maintained: BTreeSet<_> = maintenance.iter().copied().collect();
    let fixes: Vec<_> = required
        .iter()
        .filter(|name| !maintained.contains(name.as_str()))
        .collect();
    if fixes.is_empty() {
        return Err("oracle must discriminate original from reference".into());
    }
    let mut oracle = json!({"checks": checks, "specs": specs, "required": required, "maintenance": maintenance,
        "fixes": fixes, "baseline_required": names(rows(&baseline))});
    oracle["digest"] = json!(oracle_digest(&mut oracle)?);
    let mut summary = String::new();
    if selftest {
        use std::fmt::Write;
        let reference_specs = exercise(
            &reference,
            &work.0.join("reference-all-specs"),
            &read_tests(&reference, true)?,
            false,
        )?;
        if reference_specs["valid"] != true
            || reference_specs["fail"] != 0
            || reference_specs["pass"] == 0
            || baseline["pass"] == 0
        {
            return Err(
                "selftest failed: project tests failed or did not execute completely".into(),
            );
        }
        let total = required.len();
        writeln!(
            summary,
            "original:  hidden {}/{total}  specs {} passed, {} failed",
            original["pass"], baseline["pass"], baseline["fail"]
        )
        .map_err(|error| error.to_string())?;
        writeln!(
            summary,
            "reference: hidden {total}/{total}  specs {} passed, {} failed",
            reference_specs["pass"], reference_specs["fail"]
        )
        .map_err(|error| error.to_string())?;
        summary.push_str("selftest OK\n");
        if original["valid"] == true {
            for name in &maintenance {
                writeln!(summary, "  original already passes: {name}")
                    .map_err(|error| error.to_string())?;
            }
        }
    }
    Ok((oracle, summary))
}
