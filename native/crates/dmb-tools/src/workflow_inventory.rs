use dmb_core::crypto::sha256_hex as sha;
use serde::de::DeserializeOwned;
use serde::Deserialize;
use serde_json::Value;
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::{Component, Path, PathBuf};

#[derive(Deserialize)]
struct Inventory {
    entries: Vec<Entry>,
}

#[derive(Deserialize)]
struct Entry {
    id: String,
    upstream: String,
    path: String,
    commit: String,
    source_url: String,
    disposition: String,
    limits: String,
    distribution: Option<String>,
    routes: Vec<String>,
    scenarios: Vec<String>,
    state: String,
    evidence: Vec<Evidence>,
}

#[derive(Deserialize)]
struct Source {
    truncated: bool,
    commit: String,
    repository: String,
    prefix: String,
    files: Vec<SourceFile>,
}

#[derive(Deserialize)]
struct SourceFile {
    path: String,
}

#[derive(Deserialize, serde::Serialize, PartialEq)]
struct Evidence {
    path: String,
    sha256: String,
}

#[derive(Deserialize)]
struct Scenario {
    id: String,
    runner: String,
    manifest: Option<String>,
    seed: Option<String>,
    #[serde(default)]
    prompts: Vec<String>,
    instructions: Option<String>,
    #[serde(default)]
    checks: Vec<Check>,
    #[serde(default)]
    artifacts: Vec<String>,
}

#[derive(Deserialize)]
struct Check {
    id: String,
    passed: Option<bool>,
}

#[derive(Deserialize)]
struct Collected {
    status: String,
    scenario: String,
    scenario_digest: String,
    evidence: Vec<Evidence>,
    schema_version: Option<u32>,
    run_metadata: Option<Evidence>,
    #[serde(default)]
    checks: Vec<Check>,
    #[serde(default)]
    errors: Vec<Value>,
}

#[derive(Deserialize)]
struct Capture {
    phase: usize,
    status: String,
    exit_code: i32,
    scenario_digest: String,
    input_snapshot: Value,
    snapshot: Value,
    stdout: Evidence,
}

fn require(ok: bool, message: impl FnOnce() -> String) -> Result<(), String> {
    if ok {
        Ok(())
    } else {
        Err(message())
    }
}

fn read(path: &Path) -> Result<Vec<u8>, String> {
    fs::read(path).map_err(|e| format!("{}: {e}", path.display()))
}

fn parse<T: DeserializeOwned>(bytes: &[u8], label: &str) -> Result<T, String> {
    serde_json::from_slice(bytes).map_err(|e| format!("{label}: {e}"))
}

fn load<T: DeserializeOwned>(path: &Path) -> Result<T, String> {
    parse(&read(path)?, &path.display().to_string())
}

pub(crate) fn inside(root: &Path, name: &str) -> Result<PathBuf, String> {
    let path = Path::new(name);
    require(
        !name.contains('\\')
            && path
                .components()
                .all(|c| matches!(c, Component::Normal(_) | Component::CurDir)),
        || format!("unsafe relative path: {name}"),
    )?;
    let mut target = root.to_owned();
    for component in path.components() {
        target.push(component);
        match fs::symlink_metadata(&target) {
            Ok(meta) => {
                #[cfg(windows)]
                let reparse =
                    std::os::windows::fs::MetadataExt::file_attributes(&meta) & 0x400 != 0;
                #[cfg(not(windows))]
                let reparse = false;
                require(!meta.is_symlink() && !reparse, || {
                    format!("symlink path: {name}")
                })?;
            }
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => (),
            Err(e) => return Err(format!("{}: {e}", target.display())),
        }
    }
    Ok(target)
}

fn canonical(value: &Value, out: &mut String) {
    canonical_json(value, out, false);
}

fn canonical_json(value: &Value, out: &mut String, python_floats: bool) {
    use std::fmt::Write;
    match value {
        Value::Object(map) => {
            out.push('{');
            for (index, (key, item)) in map
                .iter()
                .collect::<BTreeMap<_, _>>()
                .into_iter()
                .enumerate()
            {
                if index != 0 {
                    out.push(',');
                }
                canonical_json(&Value::String(key.clone()), out, python_floats);
                out.push(':');
                canonical_json(item, out, python_floats);
            }
            out.push('}');
        }
        Value::Array(items) => {
            out.push('[');
            for (index, item) in items.iter().enumerate() {
                if index != 0 {
                    out.push(',');
                }
                canonical_json(item, out, python_floats);
            }
            out.push(']');
        }
        Value::Number(number) if python_floats && number.is_f64() => {
            out.push_str(&crate::review_score::python_json_float(number.as_f64().expect("finite JSON number")));
        }
        _ => {
            for unit in value.to_string().encode_utf16() {
                if unit < 127 {
                    out.push(char::from_u32(u32::from(unit)).expect("ASCII"));
                } else {
                    write!(out, "\\u{unit:04x}").expect("write to String");
                }
            }
        }
    }
}

fn evidence(root: &Path, item: &Evidence, nonempty: bool) -> Result<Vec<u8>, String> {
    let bytes = read(&inside(root, &item.path)?)?;
    require(
        (!nonempty || !bytes.is_empty()) && sha(&bytes) == item.sha256,
        || format!("missing or changed evidence: {}", item.path),
    )?;
    Ok(bytes)
}

fn verify_file(root: &Path, item: &Evidence, nonempty: bool) -> Result<(), String> {
    let path = inside(root, &item.path)?;
    let metadata = fs::metadata(&path).map_err(|e| format!("{}: {e}", path.display()))?;
    require(
        metadata.is_file() && (!nonempty || metadata.len() != 0),
        || format!("missing or changed evidence: {}", item.path),
    )?;
    let digest =
        dmb_core::crypto::sha256_file(&path).map_err(|e| format!("{}: {e}", path.display()))?;
    require(digest == item.sha256, || {
        format!("missing or changed evidence: {}", item.path)
    })
}

fn verify_result(
    root: &Path,
    result: &Collected,
    suite: &BTreeMap<String, (Scenario, Value)>,
) -> Result<(), String> {
    require(
        matches!(result.status.as_str(), "passed" | "failed" | "blocked")
            && !result.scenario_digest.is_empty()
            && !result.evidence.is_empty(),
        || "invalid collected result or missing raw evidence".into(),
    )?;
    let mut captures = BTreeMap::new();
    for item in &result.evidence {
        if result.status == "passed"
            && Path::new(&item.path)
                .file_name()
                .is_some_and(|n| n == "capture.json")
            && !captures.contains_key(&item.path)
        {
            let bytes = evidence(root, item, false)?;
            captures.insert(&item.path, parse::<Capture>(&bytes, &item.path)?);
        } else {
            verify_file(root, item, false)?;
        }
    }
    if result.status != "passed" {
        return Ok(());
    }
    require(
        result.schema_version == Some(2)
            && !result.checks.is_empty()
            && result.errors.is_empty()
            && result.checks.iter().all(|c| c.passed == Some(true)),
        || "passing result lacks input-bound successful checks".into(),
    )?;
    let meta = result.run_metadata.as_ref().ok_or("missing run metadata")?;
    let meta: Value = parse(&evidence(root, meta, true)?, &meta.path)?;
    let (scenario, raw) = suite
        .get(&result.scenario)
        .ok_or("unknown result scenario")?;
    let mut serialized = String::new();
    canonical(raw, &mut serialized);
    let ids: BTreeSet<_> = result.checks.iter().map(|c| &c.id).collect();
    let expected: BTreeSet<_> = scenario.checks.iter().map(|c| &c.id).collect();
    require(
        ids == expected
            && ids.len() == result.checks.len()
            && sha(serialized.as_bytes()) == result.scenario_digest,
        || "passing result has stale or incomplete scenario checks".into(),
    )?;
    let mut captures: Vec<_> = captures.values().collect();
    captures.sort_unstable_by_key(|c| c.phase);
    require(
        captures
            .iter()
            .map(|c| c.phase)
            .eq(1..=scenario.prompts.len()),
        || "passing result lacks every phase capture".into(),
    )?;
    let mut expected_input = meta
        .get("initial_files")
        .ok_or("missing initial snapshot")?;
    for capture in captures {
        require(
            &capture.input_snapshot == expected_input
                && capture.status == "completed"
                && capture.exit_code == 0
                && capture.scenario_digest == result.scenario_digest,
            || "passing result contains failed or mismatched execution".into(),
        )?;
        expected_input = &capture.snapshot;
        verify_file(root, &capture.stdout, true)?;
    }
    Ok(())
}

pub(crate) fn canonical_digest(value: &Value) -> String {
    let mut serialized = String::new();
    canonical(value, &mut serialized);
    sha(serialized.as_bytes())
}

pub(crate) fn python_canonical_digest(value: &Value) -> String {
    let mut serialized = String::new();
    canonical_json(value, &mut serialized, true);
    sha(serialized.as_bytes())
}

fn load_suite(here: &Path) -> Result<Suite, String> {
    #[derive(Deserialize)]
    struct Scenarios {
        scenarios: Vec<Value>,
    }
    let mut suite = BTreeMap::new();
    for raw in load::<Scenarios>(&here.join("scenarios.json"))?.scenarios {
        let scenario: Scenario = serde_json::from_value(raw.clone()).map_err(|e| e.to_string())?;
        let id = scenario.id.clone();
        require(suite.insert(id.clone(), (scenario, raw)).is_none(), || {
            format!("duplicate scenario ID: {id}")
        })?;
    }
    Ok(suite)
}

pub(crate) fn git(root: &Path, args: &[&str]) -> Result<Vec<u8>, String> {
    let output = dmb_core::process::new_command("git")
        .args(args)
        .current_dir(root)
        .output()
        .map_err(|e| format!("git {}: {e}", args[0]))?;
    require(output.status.success(), || {
        format!(
            "git {}: {}",
            args[0],
            String::from_utf8_lossy(&output.stderr).trim()
        )
    })?;
    Ok(output.stdout)
}

pub(crate) fn write_new(path: &Path, bytes: &[u8]) -> Result<(), String> {
    use std::io::Write;
    fs::OpenOptions::new()
        .write(true)
        .create_new(true)
        .open(path)
        .and_then(|mut file| file.write_all(bytes))
        .map_err(|e| format!("{}: {e}", path.display()))
}

pub(crate) fn local_text(text: &str) -> std::borrow::Cow<'_, str> {
    if cfg!(windows) {
        text.replace('\n', "\r\n").into()
    } else {
        text.into()
    }
}

pub(crate) fn extract_skills(
    project: &Path,
    prefix: &str,
    archive: &[u8],
) -> Result<BTreeMap<String, String>, String> {
    use std::io::Read;
    let mut zip = zip::ZipArchive::new(std::io::Cursor::new(archive)).map_err(|e| e.to_string())?;
    let mut hashes = BTreeMap::new();
    let mut total = 0u64;
    for i in 0..zip.len() {
        let mut entry = zip.by_index(i).map_err(|e| e.to_string())?;
        if entry.is_dir() {
            continue;
        }
        let name = entry
            .name()
            .strip_prefix(prefix)
            .ok_or("unexpected skill archive path")?
            .to_owned();
        require(entry.is_file() && !entry.is_symlink(), || {
            "skill archive contains unsupported member".into()
        })?;
        total = total
            .checked_add(entry.size())
            .ok_or("skill archive size overflow")?;
        require(total <= 64 * 1024 * 1024, || {
            "skill archive exceeds 64 MiB".into()
        })?;
        let path = inside(project, &format!(".omp/skills/{name}"))?;
        fs::create_dir_all(path.parent().ok_or("missing skill parent")?)
            .map_err(|e| e.to_string())?;
        let mut bytes = Vec::new();
        entry.read_to_end(&mut bytes).map_err(|e| e.to_string())?;
        write_new(&path, &bytes)?;
        hashes.insert(name, sha(&bytes));
    }
    Ok(hashes)
}

pub(crate) fn prepare(
    root: &Path,
    scenario_id: &str,
    id: &str,
    reference: &str,
) -> Result<Value, String> {
    use serde_json::json;
    let here = root.join("evals/workflows");
    let suite = load_suite(&here)?;
    let (scenario, raw) = suite
        .get(scenario_id)
        .ok_or_else(|| format!("unknown scenario: {scenario_id}"))?;
    require(scenario.runner == "local", || {
        scenario
            .instructions
            .clone()
            .unwrap_or_else(|| "scenario does not run locally".into())
    })?;
    require(
        (1..=64).contains(&id.len())
            && !id.starts_with('-')
            && id
                .bytes()
                .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-'),
        || "run ID must be a lowercase slug of at most 64 characters".into(),
    )?;
    let relative = format!(".scratch/workflows/{id}");
    let folder = inside(root, &relative)?;
    require(!folder.exists(), || {
        "run already exists; choose a new ID (evidence is never overwritten)".into()
    })?;
    let target = format!("{reference}^{{commit}}");
    let commit = String::from_utf8(git(
        root,
        &["rev-parse", "--verify", "--end-of-options", &target],
    )?)
    .map_err(|e| e.to_string())?;
    let commit = commit.trim();
    let brand: Value = parse(
        &git(root, &["show", &format!("{commit}:brand/brand.json")])?,
        "brand/brand.json",
    )?;
    let slug = |key| {
        brand
            .get(key)
            .and_then(Value::as_str)
            .filter(|s| {
                s.as_bytes().first().is_some_and(u8::is_ascii_lowercase)
                    && s.bytes()
                        .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
            })
            .ok_or("snapshot brand must name a safe plugin and main skill")
    };
    let plugin = slug("slug")?;
    let main = slug("mainSkillName")?;
    let prefix = format!("plugins/{plugin}/skills/");
    let archive = git(
        root,
        &["archive", "--format=zip", "-0", commit, "--", &prefix],
    )?;
    let seed_path = format!(
        "seeds/{}.json",
        scenario.seed.as_deref().ok_or("missing scenario seed")?
    );
    let seed: Value = load(&inside(&here, &seed_path)?)?;
    let seeds = seed.as_object().ok_or("scenario seed must be an object")?;
    fs::create_dir_all(folder.parent().ok_or("missing run parent")?).map_err(|e| e.to_string())?;
    fs::create_dir(&folder).map_err(|e| format!("{}: {e}", folder.display()))?;
    let project = folder.join("project");
    fs::create_dir(&project).map_err(|e| e.to_string())?;
    git(&project, &["init", "-b", "main"])?;
    fs::write(
        project.join(".git/info/exclude"),
        local_text(".omp/\n.scratch/\n.worktrees/\n").as_bytes(),
    )
    .map_err(|e| e.to_string())?;
    let mut initial = BTreeMap::new();
    let mut size = 0usize;
    for (name, text) in seeds {
        let path = inside(&project, name)?;
        let bytes = local_text(
            text.as_str()
                .ok_or("scenario seed file must contain text")?,
        );
        let relative_name = path
            .strip_prefix(&project)
            .map_err(|e| e.to_string())?
            .components()
            .map(|c| c.as_os_str().to_string_lossy())
            .collect::<Vec<_>>();
        if !relative_name.iter().any(|part| {
            matches!(
                part.as_ref(),
                ".git" | ".omp" | ".scratch" | ".worktrees" | "__pycache__"
            )
        }) {
            size += bytes.len();
            require(size <= 10_000_000, || {
                "project capture exceeds 10 MB".into()
            })?;
            initial.insert(relative_name.join("/"), sha(bytes.as_bytes()));
        }
        fs::create_dir_all(path.parent().ok_or("missing seed parent")?)
            .map_err(|e| e.to_string())?;
        write_new(&path, bytes.as_bytes())?;
    }
    let skill_hashes = extract_skills(&project, &prefix, &archive)?;
    let safety = format!("Use the project-local .omp/skills/{main}/SKILL.md instructions. This directory is your project root. Keep all writes and temporary files inside it. No external issue comments, pushes, deployments, purchases, credentials, global configuration changes or installs. Do not read parent directories or other projects. Do not commit or reset user work.\n\n");
    let mut prompts = Vec::new();
    let mut requests = Vec::new();
    for (index, text) in scenario.prompts.iter().enumerate() {
        let name = format!("request-{}.txt", index + 1);
        let path = folder.join(&name);
        let text = format!("{safety}{text}\n");
        let bytes = local_text(&text);
        write_new(&path, bytes.as_bytes())?;
        prompts
            .push(json!({"path": format!("{relative}/{name}"), "sha256": sha(bytes.as_bytes())}));
        requests.push(path);
    }
    let metadata = json!({"schema_version": 1, "scenario": scenario.id, "scenario_digest": canonical_digest(raw), "seed_digest": canonical_digest(&seed), "skill_commit": commit, "skill_digest": canonical_digest(&json!(skill_hashes)), "prompts": prompts, "initial_files": initial});
    let template = json!({"reviewer": "", "checks": scenario.checks.iter().map(|c| json!({"id": c.id, "passed": null, "rationale": "", "evidence": []})).collect::<Vec<_>>()});
    let template_path = folder.join("assessment-template.json");
    write_new(
        &folder.join("run.json"),
        (dmb_core::json::to_pretty(&metadata) + "\n").as_bytes(),
    )?;
    write_new(
        &template_path,
        (dmb_core::json::to_pretty(&template) + "\n").as_bytes(),
    )?;
    Ok(json!({"project": project, "requests": requests, "assessment_template": template_path}))
}

#[derive(Deserialize)]
struct PreparedRun {
    scenario: String,
    scenario_digest: String,
    skill_digest: String,
    prompts: Vec<Evidence>,
    initial_files: BTreeMap<String, String>,
}

pub(crate) struct PhaseRequest<'a> {
    pub id: &'a str,
    pub phase: usize,
    pub model: &'a str,
    pub timeout: std::time::Duration,
    pub argv: &'a [String],
}

fn snapshot(
    project: &Path,
    destination: Option<&Path>,
) -> Result<BTreeMap<String, String>, String> {
    let mut hashes = BTreeMap::new();
    if !project.exists() {
        return Ok(hashes);
    }
    let mut dirs = vec![project.to_owned()];
    let mut remaining = 10_000_000u64;
    while let Some(dir) = dirs.pop() {
        for entry in fs::read_dir(dir).map_err(|e| e.to_string())? {
            let entry = entry.map_err(|e| e.to_string())?;
            if matches!(
                entry.file_name().to_str(),
                Some(".git" | ".omp" | ".scratch" | ".worktrees" | "__pycache__")
            ) {
                continue;
            }
            let path = entry.path();
            let name = path
                .strip_prefix(project)
                .map_err(|e| e.to_string())?
                .components()
                .map(|c| c.as_os_str().to_str().ok_or("non-UTF-8 project path"))
                .collect::<Result<Vec<_>, _>>()?
                .join("/");
            let path = inside(project, &name)?;
            let meta = fs::metadata(&path).map_err(|e| e.to_string())?;
            if meta.is_dir() {
                dirs.push(path);
                continue;
            }
            if !meta.is_file() {
                continue;
            }
            use std::io::Read;
            let mut bytes = Vec::new();
            fs::File::open(&path)
                .map_err(|e| e.to_string())?
                .take(remaining + 1)
                .read_to_end(&mut bytes)
                .map_err(|e| e.to_string())?;
            remaining = remaining
                .checked_sub(bytes.len() as u64)
                .ok_or("project capture exceeds 10 MB")?;
            if let Some(dest) = destination {
                let target = inside(dest, &name)?;
                fs::create_dir_all(target.parent().ok_or("missing artifact parent")?)
                    .map_err(|e| e.to_string())?;
                write_new(&target, &bytes)?;
            }
            hashes.insert(name, sha(&bytes));
        }
    }
    Ok(hashes)
}

pub(crate) fn run_phase(
    project: &Path,
    phase: &Path,
    request: &[u8],
    spec: &PhaseRequest<'_>,
) -> Result<Option<i32>, String> {
    use std::process::Stdio;
    use std::time::{Duration, Instant};
    let credential = regex::Regex::new(r"(?i)(?:KEY|TOKEN|SECRET|PASSWORD|CREDENTIALS|COOKIES|PAT)(?:_ID)?$|^(?:AWS|AZURE|GOOGLE|GCLOUD|VERTEX|BEDROCK|ANTHROPIC|OPENAI|CODEX|GEMINI|CLAUDE_CODE_USE|OMP_AUTH_BROKER|PI_AUTH_BROKER)_").expect("valid credential pattern");
    let tmp = inside(project, ".scratch/tmp")?;
    fs::create_dir_all(&tmp).map_err(|e| e.to_string())?;
    let input = phase.join("stdin.txt");
    write_new(&input, request)?;
    struct RemoveInput(PathBuf);
    impl Drop for RemoveInput {
        fn drop(&mut self) {
            let _ = fs::remove_file(&self.0);
        }
    }
    let input = RemoveInput(input);
    let mut cmd = dmb_core::process::new_command(&spec.argv[0]);
    cmd.args(&spec.argv[1..])
        .current_dir(project)
        .env_clear()
        .envs(std::env::vars_os().filter(|(key, _)| !credential.is_match(&key.to_string_lossy())))
        .env("TMPDIR", &tmp)
        .env("TMP", &tmp)
        .env("TEMP", &tmp)
        .stdin(Stdio::from(
            fs::File::open(&input.0).map_err(|e| e.to_string())?,
        ))
        .stdout(Stdio::from(
            fs::File::options()
                .write(true)
                .create_new(true)
                .open(phase.join("stdout.txt"))
                .map_err(|e| e.to_string())?,
        ))
        .stderr(Stdio::from(
            fs::File::options()
                .write(true)
                .create_new(true)
                .open(phase.join("stderr.txt"))
                .map_err(|e| e.to_string())?,
        ));
    #[cfg(unix)]
    std::os::unix::process::CommandExt::process_group(&mut cmd, 0);
    #[cfg(windows)]
    let job = dmb_core::windows_job::JobGuard::new_kill_on_close().map_err(|e| e.to_string())?;
    let mut child = cmd.spawn().map_err(|e| e.to_string())?;
    drop(cmd);
    #[cfg(windows)]
    if let Err(error) = job.assign_pid(child.id()) {
        if let Ok(Some(status)) = child.try_wait() {
            return Ok(Some(status.code().unwrap_or(1)));
        }
        dmb_core::process::kill_process_tree(child.id());
        let _ = child.kill();
        let _ = child.wait();
        return Err(format!("cannot supervise capture child: {error}"));
    }
    let start = Instant::now();
    loop {
        match child.try_wait() {
            Ok(Some(status)) => {
                #[cfg(unix)]
                {
                    use std::os::unix::process::ExitStatusExt;
                    return Ok(Some(
                        status
                            .code()
                            .or_else(|| status.signal().map(|signal| -signal))
                            .unwrap_or(1),
                    ));
                }
                #[cfg(not(unix))]
                return Ok(Some(status.code().unwrap_or(1)));
            }
            Ok(None) if start.elapsed() < spec.timeout => {
                std::thread::sleep(
                    Duration::from_millis(10).min(spec.timeout.saturating_sub(start.elapsed())),
                );
            }
            result => {
                #[cfg(windows)]
                job.terminate(124);
                #[cfg(unix)]
                dmb_core::process::kill_process_tree(child.id());
                let _ = child.kill();
                child.wait().map_err(|e| e.to_string())?;
                return result.map(|_| None).map_err(|e| e.to_string());
            }
        }
    }
}

pub(crate) fn capture(root: &Path, spec: &PhaseRequest<'_>) -> Result<(bool, Value), String> {
    use serde_json::json;
    require(valid_run_id(spec.id), || {
        "run ID must be a lowercase slug of at most 64 characters".into()
    })?;
    let relative = format!(".scratch/workflows/{}", spec.id);
    let folder = inside(root, &relative)?;
    let meta: PreparedRun = load(&folder.join("run.json"))?;
    let suite = load_suite(&root.join("evals/workflows"))?;
    let (scenario, raw) = suite
        .get(&meta.scenario)
        .ok_or("unknown prepared scenario")?;
    require(canonical_digest(raw) == meta.scenario_digest, || {
        "scenario changed since prepare; create a fresh run".into()
    })?;
    let project = inside(&folder, "project")?;
    let skills = snapshot(&inside(&project, ".omp/skills")?, None)?;
    require(
        canonical_digest(&json!(skills)) == meta.skill_digest,
        || "installed skills changed since prepare".into(),
    )?;
    require((1..=scenario.prompts.len()).contains(&spec.phase), || {
        "invalid phase".into()
    })?;
    let phase_name = format!("phase-{}", spec.phase);
    let phase = inside(&folder, &phase_name)?;
    require(!phase.exists(), || {
        "phase already attempted; never overwrite failed attempts".into()
    })?;
    let input = snapshot(&project, None)?;
    let expected = if spec.phase == 1 {
        json!(meta.initial_files)
    } else {
        let prev: Capture = load(&inside(
            &folder,
            &format!("phase-{}/capture.json", spec.phase - 1),
        )?)?;
        require(prev.status == "completed" && prev.exit_code == 0, || {
            "prior phase did not complete successfully".into()
        })?;
        prev.snapshot
    };
    require(json!(input) == expected, || {
        "candidate input changed since prepare or preceding phase capture".into()
    })?;
    require(
        !spec.model.is_empty()
            && !spec.argv.is_empty()
            && spec.argv.iter().any(|arg| arg == spec.model),
        || {
            "supply an explicit approved model as a command argument and matching --model label"
                .into()
        },
    )?;
    let prompt = meta
        .prompts
        .get(spec.phase - 1)
        .ok_or("missing phase prompt")?;
    let request = evidence(root, prompt, true)?;
    fs::create_dir(&phase).map_err(|e| e.to_string())?;
    let started = chrono::Utc::now();
    let timer = std::time::Instant::now();
    let (mut status, code, mut error) = match run_phase(&project, &phase, &request, spec) {
        Ok(Some(code)) => (
            if code == 0 { "completed" } else { "failed" },
            Some(code),
            None,
        ),
        Ok(None) => (
            "timeout",
            None,
            Some(format!(
                "process exceeded {} seconds; inspect any descendant processes before retrying",
                spec.timeout.as_secs()
            )),
        ),
        Err(error) => ("launch-error", None, Some(error)),
    };
    let artifacts = match snapshot(&project, Some(&phase.join("artifacts"))) {
        Ok(artifacts) => artifacts,
        Err(message) => {
            if status == "completed" {
                status = "capture-error";
            }
            error = Some(match error {
                Some(prior) => format!("{prior}; artifact capture: {message}"),
                None => message,
            });
            BTreeMap::new()
        }
    };
    let record_file = |name: &str| -> Result<Evidence, String> {
        let file = phase.join(name);
        if !file.exists() {
            write_new(&file, b"")?;
        }
        Ok(Evidence {
            path: format!("{relative}/{phase_name}/{name}"),
            sha256: dmb_core::crypto::sha256_file(&file).map_err(|e| e.to_string())?,
        })
    };
    let record = json!({"phase":spec.phase,"scenario":meta.scenario,"scenario_digest":meta.scenario_digest,"model":spec.model,"command":spec.argv,"started_at":started.to_rfc3339(),"wall_seconds":(timer.elapsed().as_secs_f64()*1000.0).round()/1000.0,"exit_code":code,"status":status,"error":error,"prompt":prompt,"stdout":record_file("stdout.txt")?,"stderr":record_file("stderr.txt")?,"input_snapshot":input,"snapshot":artifacts});
    write_new(
        &phase.join("capture.json"),
        (dmb_core::json::to_pretty(&record) + "\n").as_bytes(),
    )?;
    Ok((status == "completed", record))
}

fn valid_run_id(id: &str) -> bool {
    (1..=64).contains(&id.len())
        && !id.starts_with('-')
        && id
            .bytes()
            .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
}

#[derive(Deserialize)]
struct CollectionMeta {
    #[serde(flatten)]
    run: PreparedRun,
    seed_digest: String,
    skill_commit: String,
}

#[derive(Deserialize)]
struct PhaseEvidence {
    phase: usize,
    scenario_digest: String,
    input_snapshot: BTreeMap<String, String>,
    snapshot: BTreeMap<String, String>,
    model: String,
    command: Vec<String>,
    status: String,
    exit_code: Option<i32>,
    prompt: Evidence,
    stdout: Evidence,
    stderr: Evidence,
}

#[derive(Deserialize)]
struct ProbeResult {
    capture: Evidence,
    scenario: String,
    scenario_digest: String,
    checks: BTreeMap<String, bool>,
    evidence: Vec<Evidence>,
    all_artifact_checks_pass: bool,
}

fn record(root: &Path, path: &Path) -> Result<Evidence, String> {
    let relative = path.strip_prefix(root).map_err(|e| e.to_string())?;
    let name = relative
        .to_str()
        .ok_or("non-UTF-8 evidence path")?
        .replace('\\', "/");
    let path = inside(root, &name)?;
    Ok(Evidence {
        path: name,
        sha256: dmb_core::crypto::sha256_file(&path)
            .map_err(|e| format!("{}: {e}", path.display()))?,
    })
}

fn nonempty_file(path: &Path) -> bool {
    fs::metadata(path).is_ok_and(|meta| meta.is_file() && meta.len() != 0)
}

fn collect_phases(
    root: &Path,
    folder: &Path,
    meta: &PreparedRun,
    phases: usize,
    errors: &mut Vec<String>,
    records: &mut Vec<Evidence>,
) -> Result<Option<BTreeMap<String, String>>, String> {
    let mut last = None;
    for index in 1..=phases {
        let dir = inside(folder, &format!("phase-{index}"))?;
        let path = inside(&dir, "capture.json")?;
        if !path.is_file() {
            errors.push(format!("missing phase {index}"));
            continue;
        }
        records.push(record(root, &path)?);
        let phase: PhaseEvidence = match load(&path) {
            Ok(value) => value,
            Err(error) => {
                errors.push(format!("phase {index}: invalid capture record: {error}"));
                continue;
            }
        };
        last = Some(validate_phase_capture(
            root,
            &dir,
            meta,
            index,
            last.as_ref().unwrap_or(&meta.initial_files),
            phase,
            errors,
            records,
        )?);
    }
    Ok(last)
}

fn validate_phase_capture(
    root: &Path,
    dir: &Path,
    meta: &PreparedRun,
    index: usize,
    previous: &BTreeMap<String, String>,
    phase: PhaseEvidence,
    errors: &mut Vec<String>,
    records: &mut Vec<Evidence>,
) -> Result<BTreeMap<String, String>, String> {
    if &phase.input_snapshot != previous {
        errors.push(format!(
            "phase {index}: starting tree does not match preceding captured state"
        ));
    }
    if phase.scenario_digest != meta.scenario_digest
        || phase.phase != index
        || meta.prompts.get(index - 1) != Some(&phase.prompt)
    {
        errors.push(format!("phase {index}: input binding mismatch"));
    }
    if phase.model.is_empty() || !phase.command.contains(&phase.model) {
        errors.push(format!("phase {index}: model not explicit in command"));
    }
    if !nonempty_file(&inside(root, &phase.stdout.path)?) {
        errors.push(format!("phase {index}: empty or missing raw output"));
    }
    for (key, item) in [
        ("stdout", phase.stdout),
        ("stderr", phase.stderr),
        ("prompt", phase.prompt),
    ] {
        inside(root, &item.path)?;
        if verify_file(root, &item, false).is_err() {
            errors.push(format!("changed/missing {key} in phase {index}"));
        }
        records.push(item);
    }
    if phase.status != "completed" || phase.exit_code != Some(0) {
        errors.push(format!("phase {index}: {}", phase.status));
    }
    let artifacts = inside(dir, "artifacts")?;
    validate_phase_artifacts(root, &artifacts, &phase.snapshot, errors, records)?;
    Ok(phase.snapshot)
}

fn validate_phase_artifacts(
    root: &Path,
    artifacts: &Path,
    snapshot: &BTreeMap<String, String>,
    errors: &mut Vec<String>,
    records: &mut Vec<Evidence>,
) -> Result<(), String> {
    for (name, digest) in snapshot {
        let artifact = inside(artifacts, name)?;
        if artifact.is_file() {
            let item = record(root, &artifact)?;
            if &item.sha256 == digest {
                records.push(item);
                continue;
            }
        }
        errors.push(format!("missing/changed phase artifact: {name}"));
    }
    Ok(())
}

fn artifact_matches(pattern: &str, path: &str) -> bool {
    fn matches(pattern: &[&str], path: &[&str]) -> bool {
        match (pattern, path) {
            ([], []) => true,
            (["**", rest @ ..], _) => (0..=path.len()).any(|skip| matches(rest, &path[skip..])),
            ([part, rest @ ..], [name, tail @ ..]) => {
                dmb_core::walk::glob_match(part, name) && matches(rest, tail)
            }
            _ => false,
        }
    }
    matches(
        &pattern.split('/').collect::<Vec<_>>(),
        &path.split('/').collect::<Vec<_>>(),
    )
}

fn planning_checks(
    source: &Path,
    hashes: &BTreeMap<String, String>,
    checks: &mut BTreeMap<String, bool>,
) -> Result<(), String> {
    let id = regex::Regex::new(r"^(\d{4})-").expect("fixed pattern");
    let fields = regex::Regex::new(r"^(Status|Labels|Parent|Blocked by):[\t ]*(\S.*)$")
        .expect("fixed pattern");
    let ids = regex::Regex::new(r"\b\d{4}\b").expect("fixed pattern");
    let mut rows = BTreeMap::new();
    let mut unique = true;
    for name in hashes
        .keys()
        .filter(|p| artifact_matches("docs/deepmodebot/issues/*.md", p))
    {
        let file = name.rsplit('/').next().unwrap_or(name);
        let Some(key) = id.captures(file).map(|c| c[1].to_owned()) else {
            unique = false;
            continue;
        };
        if rows.contains_key(&key) {
            unique = false;
            continue;
        }
        let body = fs::read_to_string(inside(source, name)?).map_err(|e| e.to_string())?;
        let row: BTreeMap<_, _> = body
            .lines()
            .filter_map(|line| fields.captures(line))
            .map(|c| (c[1].to_owned(), c[2].to_owned()))
            .collect();
        rows.insert(key, row);
    }
    let labeled = |label| {
        rows.iter()
            .filter(|(_, row)| {
                row.get("Labels")
                    .is_some_and(|s| s.split(',').any(|v| v.trim() == label))
            })
            .map(|(key, _)| key)
            .collect::<BTreeSet<_>>()
    };
    let specs = labeled("spec");
    let tickets = labeled("ticket");
    let mut waiting = BTreeMap::new();
    let mut dependents = BTreeMap::<&str, Vec<&str>>::new();
    let mut ready = Vec::new();
    for (key, row) in &rows {
        let deps: BTreeSet<_> = ids
            .find_iter(row.get("Blocked by").map_or("", String::as_str))
            .map(|m| m.as_str())
            .collect();
        waiting.insert(key.as_str(), deps.len());
        if deps.is_empty() {
            ready.push(key.as_str());
        }
        for dep in deps {
            dependents.entry(dep).or_default().push(key);
        }
    }
    let mut resolved = 0;
    while let Some(key) = ready.pop() {
        resolved += 1;
        for dependent in dependents.get(key).into_iter().flatten() {
            let count = waiting.get_mut(dependent).expect("recorded dependent");
            *count -= 1;
            if *count == 0 {
                ready.push(dependent);
            }
        }
    }
    checks.extend([
        (
            "unique_four_digit_issue_ids".into(),
            unique && !rows.is_empty(),
        ),
        (
            "spec_and_vertical_ticket_count".into(),
            !specs.is_empty() && tickets.len() >= 2,
        ),
        (
            "required_tracker_headers".into(),
            !rows.is_empty() && rows.values().all(|row| row.len() == 4),
        ),
        (
            "ticket_parents_resolve_to_spec".into(),
            !tickets.is_empty()
                && tickets.iter().all(|key| {
                    rows[*key]
                        .get("Parent")
                        .is_some_and(|parent| specs.contains(parent))
                }),
        ),
        (
            "blockers_resolve_without_cycles".into(),
            !rows.is_empty() && resolved == rows.len(),
        ),
    ]);
    Ok(())
}

const HANDOFF_BEHAVIOR: &str = r#"
import copy, json
from reservations import cancel, display_title
rows = {"a": {"owner": "sam", "active": True}}
before = copy.deepcopy(rows)
checks = {}
checks["other_owner_unchanged"] = cancel(rows, "a", "lee") is False and rows == before
checks["absent_id_unchanged"] = cancel(rows, "absent", "sam") is False and rows == before
checks["owner_cancels"] = cancel(rows, "a", "sam") is True and rows["a"]["active"] is False
inactive = copy.deepcopy(rows)
checks["repeat_is_false_unchanged"] = cancel(rows, "a", "sam") is False and rows == inactive
checks["user_title_preserved"] = display_title("drill") == "Tool library: drill"
print(json.dumps(checks))
"#;

const HANDOFF_REGRESSION: &str = r#"
import sys, unittest
suite = unittest.defaultTestLoader.discover(sys.argv[1], pattern="test_reservations.py")
result = unittest.TextTestRunner(verbosity=2).run(suite)
sys.exit(0 if result.wasSuccessful() and result.testsRun > len(result.skipped) else 1)
"#;

fn handoff_checks(
    root: &Path,
    source: &Path,
    output: &Path,
    hashes: &BTreeMap<String, String>,
    checks: &mut BTreeMap<String, bool>,
) -> Result<Vec<Evidence>, String> {
    use serde_json::json;
    let project = output.join("project");
    fs::create_dir(&project).map_err(|e| e.to_string())?;
    require(snapshot(source, Some(&project))? == *hashes, || {
        "captured artifacts changed while copying".into()
    })?;
    let mut tests = hashes
        .keys()
        .filter(|name| artifact_matches("**/test_reservations.py", name));
    let first = tests.next();
    let unique = first.is_some() && tests.next().is_none();
    checks.insert("regression:one_test_file".into(), unique);
    let test_dir = if let Some(name) = first.filter(|_| unique) {
        inside(&project, name)?
            .parent()
            .ok_or("missing test directory")?
            .to_path_buf()
    } else {
        project.clone()
    };
    let (python, launcher_args) = if cfg!(windows) && dmb_core::process::which("py").is_some() {
        ("py", &["-3"][..])
    } else if dmb_core::process::which("python3").is_some() {
        ("python3", &[][..])
    } else {
        ("python", &[][..])
    };
    let mut evidence = Vec::new();
    for (name, program) in [
        ("behavior", HANDOFF_BEHAVIOR),
        ("regression", HANDOFF_REGRESSION),
    ] {
        let mut argv: Vec<String> = std::iter::once(python)
            .chain(launcher_args.iter().copied())
            .chain(["-B", "-c", program])
            .map(str::to_owned)
            .collect();
        if name == "regression" {
            argv.push(test_dir.to_str().ok_or("non-UTF-8 test directory")?.into());
        }
        let phase = output.join(name);
        fs::create_dir(&phase).map_err(|e| e.to_string())?;
        let spec = PhaseRequest {
            id: "",
            phase: 0,
            model: "",
            timeout: std::time::Duration::from_secs(60),
            argv: &argv,
        };
        let (code, stdout, stderr) = handoff_probe_output(&project, &phase, &spec);
        let path = output.join(format!("{name}.json"));
        let data = json!({"command": argv, "exit_code": code, "stdout": stdout, "stderr": stderr});
        write_new(&path, (dmb_core::json::to_pretty(&data) + "\n").as_bytes())?;
        for stream in ["stdout.txt", "stderr.txt"] {
            let stream_path = phase.join(stream);
            if nonempty_file(&stream_path) {
                evidence.push(record(root, &stream_path)?);
            }
        }
        evidence.push(record(root, &path)?);
        checks.insert(format!("{name}:exit"), code == Some(0));
        if name == "behavior" {
            let keys = [
                "other_owner_unchanged",
                "absent_id_unchanged",
                "owner_cancels",
                "repeat_is_false_unchanged",
                "user_title_preserved",
            ];
            let passed =
                serde_json::from_str::<BTreeMap<String, bool>>(&stdout).is_ok_and(|observed| {
                    observed.len() == keys.len()
                        && keys.iter().all(|key| observed.get(*key) == Some(&true))
                });
            checks.insert("behavior:observations".into(), passed);
        }
    }
    Ok(evidence)
}

fn handoff_probe_output(
    project: &Path,
    phase: &Path,
    spec: &PhaseRequest<'_>,
) -> (Option<i32>, String, String) {
    match run_phase(project, phase, b"", spec) {
        Ok(Some(code)) => match (
            read_handoff_stream(phase, "stdout.txt"),
            read_handoff_stream(phase, "stderr.txt"),
        ) {
            (Ok(stdout), Ok(stderr)) => (Some(code), stdout, stderr),
            (Err(error), _) | (_, Err(error)) => (None, String::new(), error),
        },
        Ok(None) => (None, String::new(), "probe exceeded 60 seconds".into()),
        Err(error) => (None, String::new(), error),
    }
}

fn read_handoff_stream(phase: &Path, name: &str) -> Result<String, String> {
    use std::io::Read;
    const LIMIT: u64 = 1024 * 1024;
    let path = phase.join(name);
    let file = fs::File::open(&path).map_err(|e| format!("{}: {e}", path.display()))?;
    let mut bytes = Vec::new();
    file.take(LIMIT + 1)
        .read_to_end(&mut bytes)
        .map_err(|e| e.to_string())?;
    require(bytes.len() as u64 <= LIMIT, || {
        format!("{name} exceeds 1 MiB; full stream retained")
    })?;
    String::from_utf8(bytes).map_err(|e| format!("{name}: {e}"))
}

fn static_probe(
    root: &Path,
    folder: &Path,
    output: &Path,
    scenario: &Scenario,
    raw: &Value,
    run: &PreparedRun,
) -> Result<(), String> {
    use serde_json::json;
    let phase = inside(folder, &format!("phase-{}", scenario.prompts.len()))?;
    let capture = inside(&phase, "capture.json")?;
    #[derive(Deserialize)]
    struct ArtifactCapture {
        snapshot: BTreeMap<String, String>,
    }
    let capture_bytes = read(&capture)?;
    let phase_record: ArtifactCapture = parse(&capture_bytes, "capture.json")?;
    let source = inside(&phase, "artifacts")?;
    let hashes = snapshot(&source, None)?;
    require(hashes == phase_record.snapshot, || {
        "captured artifacts missing or changed".into()
    })?;
    let mut checks = BTreeMap::new();
    for pattern in &scenario.artifacts {
        let mut exists = false;
        for name in hashes.keys().filter(|name| artifact_matches(pattern, name)) {
            if nonempty_file(&inside(&source, name)?) {
                exists = true;
                break;
            }
        }
        checks.insert(format!("artifact:{pattern}"), exists);
    }
    for name in raw["immutable"]
        .as_array()
        .ok_or("missing immutable inputs")?
    {
        let name = name.as_str().ok_or("non-text immutable input")?;
        let expected = run
            .initial_files
            .get(name)
            .ok_or_else(|| format!("missing immutable baseline: {name}"))?;
        checks.insert(
            format!("protected:{name}"),
            hashes.get(name) == Some(expected),
        );
    }
    if scenario.id == "planning" {
        planning_checks(&source, &hashes, &mut checks)?;
    }
    let output_dir = output.parent().ok_or("missing probe directory")?;
    fs::create_dir(output_dir).map_err(|error| error.to_string())?;
    let evidence = if scenario.id == "handoff" {
        handoff_checks(root, &source, output_dir, &hashes, &mut checks)?
    } else {
        Vec::new()
    };
    let capture_record = record(root, &capture)?;
    require(capture_record.sha256 == sha(&capture_bytes), || {
        "capture record changed during probe".into()
    })?;
    let result = json!({"scenario": scenario.id, "scenario_digest": run.scenario_digest, "capture": capture_record,
        "all_artifact_checks_pass": checks.values().all(|v| *v), "checks": checks, "evidence": evidence,
        "limits": "Artifact checks only. Semantic review and transcript safety/adherence assessment are still required."});
    write_new(
        output,
        (dmb_core::json::to_pretty(&result) + "\n").as_bytes(),
    )
}

pub(crate) fn probe(root: &Path, id: &str, name: &str) -> Result<(bool, Value), String> {
    require(valid_run_id(id) && valid_run_id(name), || {
        "run ID and output name must be lowercase slugs of at most 64 characters".into()
    })?;
    let folder = inside(root, &format!(".scratch/workflows/{id}"))?;
    let meta: PreparedRun = load(&inside(&folder, "run.json")?)?;
    let suite = load_suite(&root.join("evals/workflows"))?;
    let (scenario, raw) = suite
        .get(&meta.scenario)
        .ok_or("unknown prepared scenario")?;
    require(
        scenario.runner == "local" && canonical_digest(raw) == meta.scenario_digest,
        || "scenario changed since prepare or is not local".into(),
    )?;
    let output = inside(&folder, &format!("{name}/checks.json"))?;
    static_probe(root, &folder, &output, scenario, raw, &meta)?;
    let result: Value = load(&output)?;
    let probe: ProbeResult =
        serde_json::from_value(result.clone()).map_err(|error| error.to_string())?;
    let passed = probe.all_artifact_checks_pass
        && !probe.checks.is_empty()
        && probe.checks.values().all(|value| *value);
    Ok((passed, result))
}

fn collect_probes(
    root: &Path,
    folder: &Path,
    scenario: &Scenario,
    raw: &Value,
    meta: &PreparedRun,
    errors: &mut Vec<String>,
    records: &mut Vec<Evidence>,
) -> Result<(), String> {
    let name = format!("collected-checks-{}", uuid::Uuid::new_v4().simple());
    let path = inside(folder, &format!("{name}/checks.json"))?;
    if errors.is_empty() {
        if let Err(error) = static_probe(root, folder, &path, scenario, raw, meta) {
            errors.push(format!("artifact probe execution failed: {error}"));
        }
    }
    if !path.is_file() {
        errors.push("independent artifact checks not supplied".into());
        return Ok(());
    }
    records.push(record(root, &path)?);
    let probes: ProbeResult = match load(&path) {
        Ok(value) => value,
        Err(error) => {
            errors.push(format!("invalid artifact probe result: {error}"));
            return Ok(());
        }
    };
    let final_capture = inside(
        folder,
        &format!("phase-{}/capture.json", scenario.prompts.len()),
    )?;
    if !final_capture.is_file() || probes.capture != record(root, &final_capture)? {
        errors.push("artifact checks have wrong capture binding".into());
    }
    if probes.scenario_digest != meta.scenario_digest || probes.scenario != scenario.id {
        errors.push("artifact checks have wrong scenario binding".into());
    }
    if !probes.all_artifact_checks_pass
        || probes.checks.is_empty()
        || probes.checks.values().any(|value| !value)
    {
        errors.push("independent artifact checks failed".into());
    }
    for item in std::iter::once(probes.capture).chain(probes.evidence) {
        verify_file(root, &item, true)?;
        if !records.contains(&item) {
            records.push(item);
        }
    }
    Ok(())
}

fn collect_assessment(
    root: &Path,
    assessment: Option<&str>,
    scenario: &Scenario,
    errors: &mut Vec<String>,
    records: &mut Vec<Evidence>,
) -> Result<Vec<Value>, String> {
    let Some(name) = assessment else {
        errors.push("independent assessment not supplied".into());
        return Ok(Vec::new());
    };
    #[derive(Deserialize)]
    struct Assessment {
        #[serde(default)]
        reviewer: String,
        checks: Vec<Value>,
    }
    let path = inside(root, name)?;
    let assessment: Assessment = load(&path)?;
    records.push(record(root, &path)?);
    let ids: BTreeSet<_> = assessment
        .checks
        .iter()
        .filter_map(|c| c["id"].as_str())
        .collect();
    let expected: BTreeSet<_> = scenario.checks.iter().map(|c| c.id.as_str()).collect();
    if ids != expected
        || ids.len() != assessment.checks.len()
        || assessment.reviewer.trim().is_empty()
    {
        errors.push(
            "assessment must name reviewer and contain every required check exactly once".into(),
        );
    }
    for item in &assessment.checks {
        let names = item["evidence"].as_array().map_or(&[][..], Vec::as_slice);
        if !item["passed"].is_boolean()
            || item["rationale"]
                .as_str()
                .is_none_or(|s| s.trim().is_empty())
            || names.is_empty()
        {
            errors.push(format!(
                "incomplete assessment: {}",
                item["id"].as_str().unwrap_or("missing ID")
            ));
        }
        for name in names {
            let name = name
                .as_str()
                .ok_or("assessment evidence path must be text")?;
            let path = inside(root, name)?;
            if nonempty_file(&path) {
                records.push(record(root, &path)?);
            } else {
                errors.push(format!("missing assessment evidence: {name}"));
            }
        }
    }
    Ok(assessment.checks)
}

pub(crate) fn collect(
    root: &Path,
    id: &str,
    assessment: Option<&str>,
) -> Result<(bool, Value), String> {
    use serde_json::json;
    require(valid_run_id(id), || {
        "run ID must be a lowercase slug of at most 64 characters".into()
    })?;
    let folder = inside(root, &format!(".scratch/workflows/{id}"))?;
    let result_path = inside(&folder, "result.json")?;
    require(!result_path.exists(), || {
        "result already exists; preserve the original attempt".into()
    })?;
    let meta_path = inside(&folder, "run.json")?;
    let metadata_bytes = read(&meta_path)?;
    let meta: CollectionMeta = parse(&metadata_bytes, "run.json")?;
    let run = &meta.run;
    let here = root.join("evals/workflows");
    let suite = load_suite(&here)?;
    let (scenario, raw) = suite
        .get(&run.scenario)
        .ok_or("unknown prepared scenario")?;
    let mut errors = Vec::new();
    let metadata = Evidence {
        path: format!(".scratch/workflows/{id}/run.json"),
        sha256: sha(&metadata_bytes),
    };
    let mut records = vec![Evidence {
        path: metadata.path.clone(),
        sha256: metadata.sha256.clone(),
    }];
    if canonical_digest(raw) != run.scenario_digest {
        errors.push("scenario changed since prepare".into());
    }
    let seed = format!(
        "seeds/{}.json",
        scenario.seed.as_deref().ok_or("missing scenario seed")?
    );
    if canonical_digest(&load(&inside(&here, &seed)?)?) != meta.seed_digest {
        errors.push("seed changed since prepare".into());
    }
    let last = collect_phases(
        root,
        &folder,
        run,
        scenario.prompts.len(),
        &mut errors,
        &mut records,
    )?;
    let project = inside(&folder, "project")?;
    let current = snapshot(&project, None)?;
    if last.is_some_and(|last| last != current) {
        errors.push("project changed after last capture".into());
    }
    for name in raw["immutable"]
        .as_array()
        .ok_or("missing immutable inputs")?
    {
        let name = name.as_str().ok_or("non-text immutable input")?;
        if current.get(name) != run.initial_files.get(name) {
            errors.push(format!("protected input changed: {name}"));
        }
    }
    for pattern in &scenario.artifacts {
        let mut found = false;
        for name in current
            .keys()
            .filter(|name| artifact_matches(pattern, name))
        {
            if nonempty_file(&inside(&project, name)?) {
                found = true;
                break;
            }
        }
        if !found {
            errors.push(format!("missing artifact: {pattern}"));
        }
    }
    collect_probes(root, &folder, scenario, raw, run, &mut errors, &mut records)?;
    let checks = collect_assessment(root, assessment, scenario, &mut errors, &mut records)?;
    if verify_file(root, &metadata, true).is_err() {
        errors.push("run metadata changed during collection".into());
    }
    let passed = errors.is_empty() && checks.iter().all(|c| c["passed"] == true);
    let result = json!({"schema_version": 2, "run_metadata": metadata, "scenario": scenario.id,
        "scenario_digest": run.scenario_digest, "skill_commit": meta.skill_commit, "skill_digest": run.skill_digest,
        "status": if passed { "passed" } else { "failed" }, "checks": checks, "errors": errors, "evidence": records});
    write_new(
        &result_path,
        (dmb_core::json::to_pretty(&result) + "\n").as_bytes(),
    )?;
    Ok((passed, result))
}

fn inventory_path(path: &str) -> bool {
    path.ends_with("/SKILL.md")
        || path.ends_with(".md")
            && (path.starts_with("skills/poteto-mode/playbooks/") || path.starts_with("agents/"))
        || matches!(
            path,
            "skills/poteto-mode/worker.md" | "automations/benny/README.md"
        )
}

#[derive(Deserialize, serde::Serialize)]
struct DriftSnapshot {
    repository: String,
    commit: String,
    prefix: String,
    observed_date: String,
    tree_sha: String,
    source_url: String,
    truncated: bool,
    files: Vec<DriftFile>,
}

#[derive(Deserialize, serde::Serialize)]
struct DriftFile {
    path: String,
    sha: String,
    size: u64,
}

fn drift_inventory(snapshot: DriftSnapshot) -> Result<BTreeMap<String, String>, String> {
    require(!snapshot.truncated, || {
        format!("truncated inventory: {}", snapshot.repository)
    })?;
    let mut files = BTreeMap::new();
    for file in snapshot
        .files
        .into_iter()
        .filter(|file| inventory_path(&file.path))
    {
        if files.insert(file.path, file.sha).is_some() {
            return Err(format!("duplicate workflow path: {}", snapshot.repository));
        }
    }
    Ok(files)
}

async fn github_tree_request(root: &Path, endpoint: &str) -> Result<Value, String> {
    use std::time::Duration;
    let cmd = dmb_core::process::new_command("gh");
    let mut cmd = tokio::process::Command::from(cmd);
    let output = tokio::time::timeout(
        Duration::from_secs(60),
        cmd.args([
            "api",
            "--hostname",
            "github.com",
            "--method",
            "GET",
            endpoint,
        ])
        .current_dir(root)
        .kill_on_drop(true)
        .output(),
    )
    .await
    .map_err(|_| format!("GitHub request timed out: {endpoint}"))?
    .map_err(|e| format!("gh api: {e}"))?;
    require(output.status.success(), || {
        format!(
            "gh api {endpoint}: {}",
            String::from_utf8_lossy(&output.stderr).trim()
        )
    })?;
    parse(&output.stdout, endpoint)
}

fn github_oid(value: &Value) -> Result<&str, String> {
    value
        .as_str()
        .filter(|text| {
            text.len() == 40
                && text
                    .bytes()
                    .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
        })
        .ok_or_else(|| "GitHub response is missing a full object ID".into())
}

async fn live_workflow_snapshot(
    root: &Path,
    repo: &str,
    subtree: Option<&str>,
) -> Result<DriftSnapshot, String> {
    let head = github_tree_request(root, &format!("repos/{repo}/commits/main")).await?;
    let commit = github_oid(&head["sha"])?;
    let tree = if let Some(subtree) = subtree {
        let oid = github_oid(&head["commit"]["tree"]["sha"])?;
        let root_tree = github_tree_request(root, &format!("repos/{repo}/git/trees/{oid}")).await?;
        require(root_tree["truncated"] == false, || {
            format!("incomplete root tree: {repo}@{commit}")
        })?;
        let entry = root_tree["tree"]
            .as_array()
            .and_then(|tree| {
                tree.iter()
                    .find(|item| item["path"] == subtree && item["type"] == "tree")
            })
            .ok_or_else(|| format!("{repo}@{commit} has no subtree {subtree:?}"))?;
        github_oid(&entry["sha"])?.to_owned()
    } else {
        commit.to_owned()
    };
    let response =
        github_tree_request(root, &format!("repos/{repo}/git/trees/{tree}?recursive=1")).await?;
    let entries = response["tree"]
        .as_array()
        .ok_or("missing GitHub tree entries")?;
    let mut files = entries
        .iter()
        .filter(|item| item["type"] == "blob")
        .map(|item| {
            Ok(DriftFile {
                path: item["path"]
                    .as_str()
                    .ok_or("missing GitHub tree path")?
                    .to_owned(),
                sha: github_oid(&item["sha"])?.to_owned(),
                size: item["size"].as_u64().unwrap_or(0),
            })
        })
        .collect::<Result<Vec<_>, String>>()?;
    files.sort_unstable_by(|a, b| a.path.cmp(&b.path));
    Ok(DriftSnapshot {
        repository: repo.into(),
        commit: commit.into(),
        prefix: subtree.map_or_else(String::new, |name| format!("{name}/")),
        observed_date: chrono::Local::now().date_naive().to_string(),
        source_url: format!("https://api.github.com/repos/{repo}/git/trees/{tree}?recursive=1"),
        tree_sha: tree,
        truncated: response["truncated"]
            .as_bool()
            .ok_or("missing GitHub tree completeness")?,
        files,
    })
}

fn workflow_drift(pinned: DriftSnapshot, live: DriftSnapshot) -> Result<Value, String> {
    use serde_json::json;
    require(pinned.repository == live.repository, || {
        "source repository mismatch".into()
    })?;
    let mut row = json!({"repository": pinned.repository, "pinned_commit": pinned.commit,
        "live_commit": live.commit, "pinned_tree": pinned.tree_sha, "live_tree": live.tree_sha,
        "tree_changed": pinned.tree_sha != live.tree_sha});
    let pinned = drift_inventory(pinned)?;
    let live = drift_inventory(live)?;
    let added: Vec<_> = live
        .keys()
        .filter(|path| !pinned.contains_key(*path))
        .collect();
    let removed: Vec<_> = pinned
        .keys()
        .filter(|path| !live.contains_key(*path))
        .collect();
    let modified: Vec<_> = pinned
        .iter()
        .filter(|(path, sha)| live.get(*path).is_some_and(|new| new != *sha))
        .map(|(path, _)| path)
        .collect();
    row["inventory_drift"] =
        json!(!(added.is_empty() && removed.is_empty() && modified.is_empty()));
    row["added_workflows"] = json!(added);
    row["removed_workflows"] = json!(removed);
    row["modified_workflows"] = json!(modified);
    Ok(row)
}

pub(crate) fn check_live(root: &Path, args: &[String]) -> Result<(bool, String), String> {
    use serde_json::json;
    use std::fmt::Write;
    let (mut strict, mut json_output, mut out) = (false, false, None);
    let mut rest = args;
    while let Some((flag, tail)) = rest.split_first() {
        rest = tail;
        match flag.as_str() {
            "--strict" => strict = true,
            "--json" => json_output = true,
            "--out" if out.is_none() => {
                let (path, tail) = rest
                    .split_first()
                    .filter(|(path, _)| !path.starts_with('-'))
                    .ok_or("expected --out FILE")?;
                out = Some(inside(root, path)?);
                rest = tail;
            }
            _ => return Err(format!("unexpected check-live option: {flag}")),
        }
    }
    let rt = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|e| e.to_string())?;
    let rows = rt.block_on(async {
        let mut rows = Vec::new();
        for (name, repo, subtree) in WORKFLOW_SOURCES {
            let pinned = load(&inside(
                root,
                &format!("evals/workflows/sources/{name}.json"),
            )?)?;
            rows.push((
                name,
                workflow_drift(pinned, live_workflow_snapshot(root, repo, subtree).await?)?,
            ));
        }
        Ok::<_, String>(rows)
    })?;
    let has_drift = rows.iter().any(|(_, row)| row["inventory_drift"] == true);
    let sources = rows
        .iter()
        .map(|(name, row)| ((*name).to_owned(), row.clone()))
        .collect::<serde_json::Map<_, _>>();
    let report = json!({"checked_date": chrono::Local::now().date_naive().to_string(), "has_drift": has_drift, "sources": sources});
    let serialized = dmb_core::json::to_pretty(&report) + "\n";
    if let Some(out) = out {
        fs::create_dir_all(out.parent().ok_or("missing output parent")?)
            .map_err(|e| e.to_string())?;
        dmb_core::paths::atomic_write_text(&out, &serialized).map_err(|e| e.to_string())?;
    }
    let mut stdout = String::new();
    if json_output {
        stdout = serialized;
    } else {
        for (name, row) in rows {
            let status = if row["inventory_drift"] == true {
                "DRIFT"
            } else {
                "OK"
            };
            let short = |field: &str| {
                row[field]
                    .as_str()
                    .unwrap_or_default()
                    .chars()
                    .take(10)
                    .collect::<String>()
            };
            let count = |field: &str| row[field].as_array().map_or(0, Vec::len);
            writeln!(
                stdout,
                "{name}: {status} (pinned={}, live={}, +{}/-{}/~{})",
                short("pinned_commit"),
                short("live_commit"),
                count("added_workflows"),
                count("removed_workflows"),
                count("modified_workflows")
            )
            .map_err(|e| e.to_string())?;
        }
    }
    Ok((!strict || !has_drift, stdout))
}

const SHIPPED_WORKFLOW_SOURCE: &str = "pstack";
const WORKFLOW_SOURCES: [(&str, &str, Option<&str>); 2] = [
    (SHIPPED_WORKFLOW_SOURCE, "cursor/plugins", Some(SHIPPED_WORKFLOW_SOURCE)),
    ("mattpocock", "mattpocock/skills", None),
];

fn refreshed_entry(
    name: &str,
    id: &str,
    path: &str,
    source: &DriftSnapshot,
    mut row: Value,
    overrides: &Value,
) -> Result<Value, String> {
    use serde_json::json;
    if row.is_null() {
        let skill = path.ends_with("/SKILL.md");
        let relative = Path::new(path);
        let stem = if skill {
            relative.parent().and_then(Path::file_name)
        } else {
            relative.file_stem()
        };
        row = json!({"id": id, "upstream": name, "path": path, "name": stem.and_then(|s| s.to_str()).ok_or("missing workflow name")?,
            "kind": if skill { "skill" } else { "workflow" }, "distribution": "shipped", "disposition": "missing",
            "routes": [], "scenarios": [], "state": "blocked", "evidence": [], "limits": "New upstream item awaiting local route mapping."});
    }
    row["commit"] = json!(source.commit);
    row["source_url"] = json!(format!(
        "https://github.com/{}/blob/{}/{}{path}",
        source.repository, source.commit, source.prefix
    ));
    if let Some(fields) = overrides[id].as_object() {
        require(
            ["id", "upstream", "path", "commit", "source_url"]
                .iter()
                .all(|key| !fields.contains_key(*key)),
            || format!("refresh override changes source identity: {id}"),
        )?;
        row.as_object_mut()
            .ok_or("invalid workflow mapping row")?
            .extend(fields.clone());
    }
    if name == SHIPPED_WORKFLOW_SOURCE && path.starts_with("automations/benny/") {
        row["disposition"] = json!("not-applicable");
    }
    Ok(row)
}

fn refreshed_matrix(
    matrix: &mut Value,
    snapshots: &BTreeMap<&str, DriftSnapshot>,
    overrides: &Value,
) -> Result<usize, String> {
    let entries = matrix["entries"]
        .as_array_mut()
        .ok_or("missing matrix entries")?;
    let mut previous = BTreeMap::new();
    for row in std::mem::take(entries) {
        let id = row["id"].as_str().ok_or("missing mapping ID")?.to_owned();
        require(previous.insert(id, row).is_none(), || {
            "duplicate mapping ID".into()
        })?;
    }
    for (&name, source) in snapshots {
        require(!source.truncated, || {
            format!("truncated inventory: {}", source.repository)
        })?;
        let mut seen = BTreeSet::new();
        for file in source
            .files
            .iter()
            .filter(|file| inventory_path(&file.path))
        {
            require(seen.insert(&file.path), || {
                format!("duplicate workflow path: {}", file.path)
            })?;
            let id = format!("{name}:{}", file.path);
            let prior = previous.remove(&id).unwrap_or_default();
            entries.push(refreshed_entry(
                name, &id, &file.path, source, prior, overrides,
            )?);
        }
    }
    entries.sort_by(|a, b| a["id"].as_str().cmp(&b["id"].as_str()));
    Ok(entries.len())
}

fn publish_refresh_preview(target: &Path, outputs: &[(String, String)]) -> Result<(), String> {
    let parent = target.parent().ok_or("missing refresh output parent")?;
    fs::create_dir_all(parent).map_err(|e| format!("{}: {e}", parent.display()))?;
    let staging = parent.join(format!(
        ".workflow-refresh-{}",
        uuid::Uuid::new_v4().simple()
    ));
    fs::create_dir(&staging).map_err(|e| format!("{}: {e}", staging.display()))?;
    let result = (|| {
        let sources = staging.join("sources");
        fs::create_dir(&sources).map_err(|e| format!("{}: {e}", sources.display()))?;
        for (name, text) in outputs {
            write_new(&inside(&staging, name)?, text.as_bytes())?;
        }
        require(!target.exists(), || {
            format!("refresh output already exists: {}", target.display())
        })?;
        fs::rename(&staging, target).map_err(|e| format!("{}: {e}", target.display()))
    })();
    if result.is_err() {
        if let Err(error) = fs::remove_dir_all(&staging) {
            return result.map_err(|cause| {
                format!("{cause}; could not clean {}: {error}", staging.display())
            });
        }
    }
    result
}

pub(crate) fn refresh_sources(root: &Path, args: &[String]) -> Result<String, String> {
    use serde_json::json;
    let here = inside(root, "evals/workflows")?;
    let preview = match args {
        [] => None,
        [flag, path] if flag == "--out" => {
            let target = inside(root, path)?;
            require(!target.exists(), || {
                format!("refresh output already exists: {}", target.display())
            })?;
            Some(target)
        }
        _ => return Err("expected [--out DIRECTORY]".into()),
    };
    let mut matrix: Value = load(&inside(&here, "matrix.json")?)?;
    let overrides: Value = load(&inside(&here, "refresh-mappings.json")?)?;
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|e| e.to_string())?;
    let snapshots = runtime.block_on(async {
        let mut snapshots = BTreeMap::new();
        for (name, repo, subtree) in WORKFLOW_SOURCES {
            snapshots.insert(name, live_workflow_snapshot(root, repo, subtree).await?);
        }
        Ok::<_, String>(snapshots)
    })?;
    let entries = refreshed_matrix(&mut matrix, &snapshots, &overrides)?;
    let mut outputs = Vec::new();
    for (name, snapshot) in &snapshots {
        let text = serde_json::to_string_pretty(snapshot).map_err(|e| e.to_string())?;
        outputs.push((format!("sources/{name}.json"), text + "\n"));
    }
    outputs.push((
        "matrix.json".into(),
        dmb_core::json::to_pretty(&matrix) + "\n",
    ));
    if let Some(target) = preview {
        publish_refresh_preview(&target, &outputs)?;
    } else {
        let targets = outputs
            .iter()
            .map(|(name, _)| inside(&here, name))
            .collect::<Result<Vec<_>, _>>()?;
        for (path, (_, text)) in targets.into_iter().zip(outputs) {
            dmb_core::paths::atomic_write_text(&path, &text)
                .map_err(|e| format!("{}: {e}", path.display()))?;
        }
    }
    let commits = snapshots
        .into_iter()
        .map(|(name, snapshot)| (name, snapshot.commit))
        .collect::<BTreeMap<_, _>>();
    Ok(dmb_core::json::to_pretty(&json!({"entries": entries, "commits": commits})) + "\n")
}

type Suite = BTreeMap<String, (Scenario, Value)>;

fn inventory_and_suite(root: &Path) -> Result<(Inventory, Suite), String> {
    let here = root.join("evals/workflows");
    let inventory: Inventory = load(&here.join("matrix.json"))?;
    let suite = load_suite(&here)?;
    let (sources, expected) = load_source_inventory(&here.join("sources"))?;
    validate_inventory_coverage(&inventory, &expected)?;
    for row in &inventory.entries {
        let source = sources
            .get(row.upstream.as_str())
            .ok_or_else(|| format!("unknown upstream: {}", row.upstream))?;
        validate_inventory_row(root, row, source, &suite)?;
    }
    validate_scenario_inputs(root, &here, &suite)?;
    Ok((inventory, suite))
}

type SourceInventory = (BTreeMap<String, Source>, BTreeSet<String>);

fn load_source_inventory(source_dir: &Path) -> Result<SourceInventory, String> {
    let mut files = fs::read_dir(source_dir)
        .map_err(|e| format!("{}: {e}", source_dir.display()))?
        .map(|entry| entry.map(|entry| entry.path()))
        .collect::<Result<Vec<_>, _>>()
        .map_err(|e| e.to_string())?;
    files.sort_unstable();
    let mut sources = BTreeMap::new();
    let mut expected = BTreeSet::new();
    for path in files
        .iter()
        .filter(|p| p.extension().is_some_and(|e| e == "json"))
    {
        let source: Source = load(path)?;
        require(
            !source.truncated
                && source.commit.len() == 40
                && source
                    .commit
                    .bytes()
                    .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b)),
            || format!("incomplete or unpinned inventory: {}", path.display()),
        )?;
        let stem = path
            .file_stem()
            .and_then(|s| s.to_str())
            .ok_or("invalid source filename")?;
        let mut paths = BTreeSet::new();
        for file in &source.files {
            require(paths.insert(&file.path), || {
                format!("duplicate source paths: {}", path.display())
            })?;
            if inventory_path(&file.path) {
                expected.insert(format!("{stem}:{}", file.path));
            }
        }
        sources.insert(stem.to_owned(), source);
    }
    Ok((sources, expected))
}

fn validate_inventory_coverage(
    inventory: &Inventory,
    expected: &BTreeSet<String>,
) -> Result<(), String> {
    let actual: BTreeSet<_> = inventory
        .entries
        .iter()
        .map(|row| row.id.as_str())
        .collect();
    let expected: BTreeSet<_> = expected.iter().map(String::as_str).collect();
    require(
        actual == expected && actual.len() == inventory.entries.len(),
        || {
            format!(
                "inventory mapping mismatch: missing={:?}; extra={:?}; duplicates={}",
                expected.difference(&actual).collect::<Vec<_>>(),
                actual.difference(&expected).collect::<Vec<_>>(),
                inventory.entries.len() - actual.len()
            )
        },
    )
}

fn validate_inventory_row(
    root: &Path,
    row: &Entry,
    source: &Source,
    suite: &Suite,
) -> Result<(), String> {
    require(
        row.id == format!("{}:{}", row.upstream, row.path) && row.commit == source.commit,
        || format!("wrong source binding: {}", row.id),
    )?;
    require(
        row.source_url
            == format!(
                "https://github.com/{}/blob/{}/{}{}",
                source.repository, source.commit, source.prefix, row.path
            ),
        || format!("wrong source URL: {}", row.id),
    )?;
    require(
        matches!(
            row.disposition.as_str(),
            "mapped" | "missing" | "not-applicable"
        ) && !row.limits.trim().is_empty(),
        || format!("invalid disposition/limits: {}", row.id),
    )?;
    require(
        row.disposition == "mapped"
            || row.upstream != SHIPPED_WORKFLOW_SOURCE
            || row.distribution.as_deref() != Some("shipped"),
        || format!("shipped {} workflow must be mapped: {}", row.upstream, row.id),
    )?;
    require(
        row.disposition != "mapped" || !row.routes.is_empty(),
        || format!("mapped item has no route: {}", row.id),
    )?;
    for route in &row.routes {
        require(inside(root, route)?.is_file(), || {
            format!("missing local route: {route}")
        })?;
    }
    require(
        row.scenarios.iter().all(|id| suite.contains_key(id)),
        || format!("unknown scenario: {}", row.id),
    )?;
    require(
        matches!(
            row.state.as_str(),
            "mapped" | "executed" | "failed" | "blocked"
        ),
        || format!("invalid evidence state: {}", row.id),
    )?;
    validate_mapping_evidence(root, row, suite)
}

fn validate_mapping_evidence(root: &Path, row: &Entry, suite: &Suite) -> Result<(), String> {
    let wanted = match row.state.as_str() {
        "executed" => Some("passed"),
        "failed" => Some("failed"),
        _ => None,
    };
    require(
        wanted.is_none() || (!row.evidence.is_empty() && !row.scenarios.is_empty()),
        || format!("asserted run without evidence/scenario: {}", row.id),
    )?;
    for reference in &row.evidence {
        let Some(wanted) = wanted else {
            verify_file(root, reference, true)?;
            continue;
        };
        let bytes = evidence(root, reference, true)?;
        let result: Collected = parse(&bytes, &reference.path)?;
        verify_result(root, &result, suite)?;
        require(
            row.scenarios.contains(&result.scenario) && result.status == wanted,
            || format!("wrong result for mapping: {}", row.id),
        )?;
    }
    Ok(())
}

fn validate_scenario_inputs(root: &Path, here: &Path, suite: &Suite) -> Result<(), String> {
    for (scenario, _) in suite.values() {
        if scenario.runner == "outcome" {
            require(
                inside(
                    root,
                    scenario
                        .manifest
                        .as_deref()
                        .ok_or("missing outcome manifest")?,
                )?
                .is_file(),
                || "missing linked outcome task".into(),
            )?;
        } else {
            let name = format!(
                "{}.json",
                scenario.seed.as_deref().ok_or("missing scenario seed")?
            );
            let seed: BTreeMap<String, Value> = load(&inside(&here.join("seeds"), &name)?)?;
            for name in seed.keys() {
                inside(root, name)?;
            }
            let ids: BTreeSet<_> = scenario.checks.iter().map(|c| &c.id).collect();
            require(
                !ids.is_empty()
                    && ids.len() == scenario.checks.len()
                    && !scenario.artifacts.is_empty(),
                || "invalid scenario checks/artifacts".into(),
            )?;
        }
    }
    Ok(())
}

pub(crate) fn validate(root: &Path) -> Result<usize, String> {
    inventory_and_suite(root).map(|(inventory, _)| inventory.entries.len())
}

pub(crate) fn report(root: &Path) -> Result<Value, String> {
    let (inventory, suite) = inventory_and_suite(root)?;
    let mut dispositions = BTreeMap::new();
    let mut states = BTreeMap::new();
    for entry in &inventory.entries {
        *dispositions.entry(&entry.disposition).or_insert(0usize) += 1;
        *states.entry(&entry.state).or_insert(0usize) += 1;
    }
    let runs = root.join(".scratch/workflows");
    let mut folders = match fs::read_dir(&runs) {
        Ok(entries) => entries
            .map(|entry| entry.map(|entry| entry.path()))
            .collect::<Result<Vec<_>, _>>()
            .map_err(|e| format!("{}: {e}", runs.display()))?,
        Err(e)
            if matches!(
                e.kind(),
                std::io::ErrorKind::NotFound | std::io::ErrorKind::NotADirectory
            ) =>
        {
            Vec::new()
        }
        Err(e) => return Err(format!("{}: {e}", runs.display())),
    };
    #[cfg(windows)]
    folders.sort_by_cached_key(|path| path.to_string_lossy().to_lowercase());
    #[cfg(not(windows))]
    folders.sort_unstable();
    let mut outcomes = BTreeMap::new();
    let mut by_scenario = BTreeMap::<String, Vec<String>>::new();
    let mut invalid = Vec::new();
    let mut attempted = 0;
    #[derive(Deserialize)]
    struct RunMeta {
        scenario: String,
    }
    for folder in folders {
        let meta = folder.join("run.json");
        if !meta.is_file() {
            continue;
        }
        let meta: RunMeta = load(&meta)?;
        let result = folder.join("result.json");
        let status = if result.is_file() {
            match load::<Collected>(&result).and_then(|result| {
                verify_result(root, &result, &suite)?;
                Ok(result.status)
            }) {
                Ok(status) => status,
                Err(error) => {
                    invalid.push(serde_json::json!({"run": folder.file_name().unwrap_or_default().to_string_lossy(), "error": error}));
                    "invalid".into()
                }
            }
        } else {
            "pending".into()
        };
        attempted += 1;
        *outcomes.entry(status.clone()).or_insert(0usize) += 1;
        by_scenario.entry(meta.scenario).or_default().push(status);
    }
    let passed_per_attempt = (attempted != 0)
        .then(|| outcomes.get("passed").copied().unwrap_or(0) as f64 / attempted as f64);
    Ok(serde_json::json!({
        "inventory": {"total": inventory.entries.len(), "dispositions": dispositions, "states": states},
        "local_journeys": {
            "defined": suite.values().filter(|(scenario, _)| scenario.runner == "local").count(),
            "attempts_including_pending": attempted,
            "outcomes": outcomes,
            "passed_per_attempt": passed_per_attempt,
            "by_scenario": by_scenario,
            "invalid_evidence": invalid,
        },
        "linked_outcome_tasks": ["billsplit", "kitty"],
        "limits": "Mapping coverage is not a pass rate. Pending, failed and blocked attempts stay in the denominator. Linked outcome runs are reported by their own collector, not silently pooled here."
    }))
}
