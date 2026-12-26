use crate::{outcome_setup::is_image_id, workflow_inventory::inside};
use serde::Deserialize;
use serde_json::{json, Value};
use std::{collections::BTreeMap, fs, path::Path, process::Stdio, time::Duration};
use tokio::{
    io::{AsyncRead, AsyncReadExt},
    process::Command,
    time::timeout,
};

const OUTPUT_LIMIT: u64 = 4 * 1024 * 1024;
const BOOTSTRAP: &str =
    r#"cp -R /base/. /work/ || exit 125; exec node --test --test-reporter=tap -- "$@""#;

#[derive(Deserialize)]
struct Request {
    project: String,
    oracle: String,
    image: String,
    timeout: u64,
    tests: Vec<String>,
    #[serde(default)]
    specs: BTreeMap<String, String>,
}

fn docker_args(
    project: &str,
    oracle: &str,
    image: &str,
    name: &str,
    tests: Vec<String>,
) -> Result<Vec<String>, String> {
    let quoted = serde_json::to_string(project).map_err(|error| error.to_string())?;
    let label = dmb_core::crypto::sha256_hex(quoted.as_bytes());
    let mut args: Vec<_> = [
        "create",
        "--name",
        name,
        "--label",
        &format!("dmb.replay.project={label}"),
        "--pull=never",
        "--network=none",
        "--read-only",
        "--cap-drop=ALL",
        "--security-opt=no-new-privileges",
        "--user=65534:65534",
        "--pids-limit=64",
        "--memory=512m",
        "--memory-swap=512m",
        "--cpus=1",
        "--log-driver=none",
        "--ulimit=nofile=256:256",
        "--ulimit=core=0",
        "--tmpfs=/work:rw,nosuid,nodev,size=128m,mode=1777",
        "--tmpfs=/tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777",
        "--mount",
        &format!("type=bind,source={project},target=/base,readonly"),
        "--mount",
        &format!("type=bind,source={oracle},target=/work/.acceptance,readonly"),
        "--workdir=/work",
        "--env=HOME=/tmp",
        "--env=NODE_OPTIONS=",
        "--entrypoint=/bin/sh",
        image,
        "-c",
        BOOTSTRAP,
        "replay",
    ]
    .into_iter()
    .map(str::to_owned)
    .collect();
    args.extend(tests);
    Ok(args)
}

pub(crate) fn command(root: &Path, args: &[String]) -> Result<Value, String> {
    let request: Request =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|error| error.to_string())?;
    if !is_image_id(&request.image) || !(1..=600).contains(&request.timeout) {
        return Err("a full local image ID and timeout between 1 and 600 are required".into());
    }
    if request.tests.is_empty() {
        return Err("explicit test files are required".into());
    }
    match args {
        [flag] if flag == "--describe" => describe_container(&request.image, request.tests),
        [] => execute(root, request),
        _ => Err("expected optional --describe and a replay request on stdin".into()),
    }
}

fn describe_container(image: &str, tests: Vec<String>) -> Result<Value, String> {
    let binary = std::env::current_exe().map_err(|error| error.to_string())?;
    let sha256 = dmb_core::crypto::sha256_file(&binary).map_err(|error| error.to_string())?;
    Ok(json!({
        "create": docker_args("<candidate>", "<oracle>", image, "<fresh>", tests)?,
        "start": ["start", "--attach", "<id>"], "binary_sha256": sha256,
    }))
}

pub(crate) fn binding_command(root: &Path, args: &[String]) -> Result<Value, String> {
    use crate::workflow_inventory::python_canonical_digest as digest;
    use dmb_core::crypto::sha256_hex;
    let [task, candidate, measurements, attempt, image, seconds] = args else {
        return Err("expected TASK CANDIDATE MEASUREMENTS ATTEMPT IMAGE TIMEOUT".into());
    };
    let seconds = seconds
        .parse::<u64>()
        .map_err(|_| "invalid replay timeout")?;
    if !is_image_id(image) || !(1..=600).contains(&seconds) {
        return Err("a full local image ID and timeout between 1 and 600 are required".into());
    }
    let task = inside(root, task)?;
    let candidate = inside(root, candidate)?;
    let measurements = inside(root, measurements)?;
    let raw =
        fs::read(&measurements).map_err(|error| format!("{}: {error}", measurements.display()))?;
    let mut rows: Value = serde_json::from_slice(&raw).map_err(|error| error.to_string())?;
    let measurement = rows
        .as_object_mut()
        .and_then(|rows| rows.remove(attempt))
        .ok_or("unknown replay attempt")?;
    let key_path = inside(
        measurements.parent().ok_or("missing measurements parent")?,
        "key.json",
    )?;
    let key: Value = match fs::read(&key_path) {
        Ok(bytes) => serde_json::from_slice(&bytes).map_err(|error| error.to_string())?,
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => json!({}),
        Err(error) => return Err(format!("{}: {error}", key_path.display())),
    };
    let mut oracle = key["oracle"].clone();
    let hidden_dir = inside(&task, "hidden")?;
    let hidden = copy_snapshot(&hidden_dir, None, false)?;
    let baseline_command = verify_binding_oracle(&mut oracle, &measurement, &hidden_dir, &hidden)?;
    let tests = hidden
        .keys()
        .filter(|name| name.ends_with(".mjs"))
        .map(|name| format!(".acceptance/{name}"))
        .collect::<Vec<_>>();
    if tests.is_empty() {
        return Err("oracle has no .mjs checks".into());
    }
    if !inside(&task, "project")?.is_dir() {
        return Err("missing replay base project".into());
    }
    let task_files = copy_snapshot(&task, None, true)?;
    let base = replay_subtree(&task_files, "project/").collect::<BTreeMap<_, _>>();
    if !replay_subtree(&task_files, "hidden/").eq(hidden.iter().filter_map(|(name, hash)| {
        (!name.split('/').any(|part| runtime_metadata(part.as_ref())))
            .then_some((name.as_str(), hash))
    })) {
        return Err("replay task and oracle snapshots disagree".into());
    }
    let candidate = copy_snapshot(&candidate, None, true)?;
    let mut patch = BTreeMap::new();
    for (&name, &old) in &base {
        let new = candidate.get(name);
        if new != Some(old) {
            patch.insert(name, [Some(old), new]);
        }
    }
    for (name, new) in &candidate {
        if !base.contains_key(name.as_str()) {
            patch.insert(name.as_str(), [None, Some(new)]);
        }
    }
    let image = super::outcome_setup::local_image(root, std::slice::from_ref(image))?;
    let command = describe_container(image.trim(), tests)?;
    let binding = json!({
        "task": task_files, "base": digest(&json!(base)),
        "candidate": digest(&json!(candidate)), "patch": digest(&json!(patch)),
        "oracle": digest(&json!(hidden)), "measurement": sha256_hex(&raw),
        "image": image.trim(), "command": digest(&command),
        "verifier": command["binary_sha256"], "timeout": seconds, "key": digest(&key),
        "baseline_command": baseline_command,
    });
    Ok(json!([binding, oracle, measurement]))
}

fn replay_subtree<'a>(
    files: &'a BTreeMap<String, String>,
    prefix: &'a str,
) -> impl Iterator<Item = (&'a str, &'a String)> {
    files
        .iter()
        .filter_map(move |(path, hash)| Some((path.strip_prefix(prefix)?, hash)))
}
fn verify_binding_oracle(
    oracle: &mut Value,
    measurement: &Value,
    root: &Path,
    hidden: &BTreeMap<String, String>,
) -> Result<Value, String> {
    if oracle.is_null() {
        if measurement["hidden"].get("approved").is_some() {
            return Err("saved approval requires its original frozen oracle".into());
        }
        return Ok(Value::Null);
    }
    let digest = super::outcome_tap::oracle_digest(oracle)?;
    if oracle["digest"] != digest {
        return Err("frozen oracle digest mismatch".into());
    }
    let expected = oracle["checks"]
        .as_object()
        .ok_or("missing frozen checks")?;
    if expected.len() != hidden.len() {
        return Err("original frozen oracle no longer matches hidden checks".into());
    }
    for (name, hash) in hidden {
        let bytes = fs::read(inside(root, name)?).map_err(|error| error.to_string())?;
        let actual = std::str::from_utf8(&bytes).map_err(|error| error.to_string())?;
        if dmb_core::crypto::sha256_hex(&bytes) != *hash
            || expected.get(name).and_then(Value::as_str)
                != Some(actual.replace("\r\n", "\n").replace('\r', "\n").as_str())
        {
            return Err("original frozen oracle no longer matches hidden checks".into());
        }
    }
    let specs = oracle["specs"].as_object().ok_or("missing frozen specs")?;
    let mut names = specs.keys().collect::<Vec<_>>();
    names.sort_unstable();
    Ok(crate::workflow_inventory::python_canonical_digest(&json!(names)).into())
}

#[derive(Deserialize)]
struct TapOutput {
    stdout: String,
    code: i64,
}

pub(crate) fn grade_from_stdin() -> Result<Value, String> {
    #[derive(Deserialize)]
    struct Grading {
        result: TapOutput,
        baseline: Option<(TapOutput, Value)>,
    }

    let grading: Grading =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|error| error.to_string())?;
    grade(&grading.result, grading.baseline)
}

fn grade(output: &TapOutput, baseline: Option<(TapOutput, Value)>) -> Result<Value, String> {
    use crate::outcome_tap::{parse, verdict};
    let result = parse(&output.stdout, output.code);
    if let Some((baseline, oracle)) = baseline {
        return verdict(result, parse(&baseline.stdout, baseline.code), oracle);
    }
    let rows = result["results"].as_array().ok_or("missing TAP results")?;
    let mut passing = Vec::new();
    let mut failed = Vec::new();
    for row in rows {
        let name = row["name"].as_str().ok_or("missing TAP result name")?;
        if row["ok"] == true {
            passing.push(name);
        } else {
            failed.push(name);
        }
    }
    passing.sort_unstable();
    failed.sort_unstable();
    Ok(
        json!({"passed": result["pass"], "total": rows.len(), "exit": result["exit"],
        "passing": passing, "failed": failed}),
    )
}

pub(crate) fn output_digest() -> Result<String, String> {
    let stdout: String =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|error| error.to_string())?;
    Ok(format!("{}\n", hash_output(&stdout)))
}

fn hash_output(stdout: &str) -> String {
    static TIMING: std::sync::LazyLock<regex::Regex> = std::sync::LazyLock::new(|| {
        regex::Regex::new(
            r"(?m)^([\s\x1c-\x1f]*(?:# )?duration_ms:?)[\s\x1c-\x1f]+[0-9.]+[\s\x1c-\x1f]*$",
        )
        .expect("valid replay timing pattern")
    });
    let normalized = TIMING.replace_all(stdout, "${1} <elapsed>");
    crate::workflow_inventory::canonical_digest(&Value::String(normalized.into_owned()))
}

pub(crate) fn receipt_command(root: &Path, args: &[String]) -> Result<Value, String> {
    let [action, path] = args else {
        return Err("expected write|read RECEIPT".into());
    };
    let path = inside(root, path)?;
    if action == "write" {
        let record =
            serde_json::from_reader(std::io::stdin().lock()).map_err(|error| error.to_string())?;
        write_receipt(&path, record)?;
        Ok(Value::Null)
    } else if action == "read" {
        read_receipt(&path)
    } else {
        Err("expected write|read RECEIPT".into())
    }
}

fn write_receipt(path: &Path, mut record: Value) -> Result<(), String> {
    use crate::workflow_inventory::{python_canonical_digest, write_new};
    if record["schema"] != 1 || record.get("seal").is_some() {
        return Err("expected unsealed replay record".into());
    }
    record["output"] = hash_output(required_text(&record, "stdout")?).into();
    record["seal"] = python_canonical_digest(&record).into();
    let bytes = serde_json::to_vec_pretty(&record).map_err(|error| error.to_string())?;
    write_new(path, &bytes)
}

fn read_receipt(path: &Path) -> Result<Value, String> {
    let file = fs::File::open(path).map_err(|error| format!("{}: {error}", path.display()))?;
    let mut record: Value = serde_json::from_reader(std::io::BufReader::new(file))
        .map_err(|error| format!("{}: {error}", path.display()))?;
    let seal = record
        .as_object_mut()
        .and_then(|fields| fields.remove("seal"));
    if record["schema"] != 1
        || seal.as_ref().and_then(Value::as_str)
            != Some(&crate::workflow_inventory::python_canonical_digest(&record))
    {
        return Err("replay seal was modified".into());
    }
    Ok(record)
}

fn required_text<'a>(value: &'a Value, key: &str) -> Result<&'a str, String> {
    value[key]
        .as_str()
        .ok_or_else(|| format!("missing replay {key}"))
}

fn relative_receipt_input(root: &Path, text: &str) -> Result<String, String> {
    let path = Path::new(text);
    let relative = if path.is_absolute() {
        path.strip_prefix(root)
            .map_err(|_| "replay input is outside the repository")?
    } else {
        path
    };
    let name = relative.to_str().ok_or("non-UTF-8 replay input")?;
    #[cfg(windows)]
    let name = name.replace('\\', "/");
    #[cfg(not(windows))]
    let name = name.to_owned();
    inside(root, &name)?;
    Ok(name)
}

fn deliver_attempt(
    root: &Path,
    args: &[String],
    binding: &Value,
    frozen: Value,
) -> Result<(Value, String), String> {
    let [task, candidate, _, _, image, seconds] = args else {
        return Err("expected TASK CANDIDATE MEASUREMENTS ATTEMPT IMAGE TIMEOUT".into());
    };
    let result = run_attempt(
        root,
        Attempt {
            candidate: candidate.clone(),
            oracle: format!("{task}/hidden"),
            image: image.clone(),
            timeout: seconds.parse().map_err(|_| "invalid replay timeout")?,
            frozen: (!frozen.is_null()).then_some(frozen),
            candidate_digest: Some(required_text(binding, "candidate")?.into()),
            oracle_digest: Some(required_text(binding, "oracle")?.into()),
        },
    )?;
    if result["timed_out"] == true {
        return Err("isolated execution timed out".into());
    }
    serde_json::from_value(result).map_err(|error| error.to_string())
}

fn saved_verdict(mut measurement: Value, frozen: bool) -> Result<Value, String> {
    let hidden = measurement["hidden"].take();
    if frozen {
        return Ok(hidden);
    }
    let sorted = |key: &str| -> Result<Vec<&str>, String> {
        let mut names = hidden[key]
            .as_array()
            .ok_or_else(|| format!("missing saved {key}"))?
            .iter()
            .map(|name| name.as_str().ok_or("invalid saved test name"))
            .collect::<Result<Vec<_>, _>>()?;
        names.sort_unstable();
        Ok(names)
    };
    Ok(
        json!({"passed": hidden["passed"], "total": hidden["total"], "exit": hidden["exit"],
        "failed": sorted("failed")?, "passing": sorted("passing")?}),
    )
}

pub(crate) fn seal_command(root: &Path, args: &[String]) -> Result<Value, String> {
    let [task, candidate, measurements, attempt, image, seconds, receipt] = args else {
        return Err("expected TASK CANDIDATE MEASUREMENTS ATTEMPT IMAGE TIMEOUT RECEIPT".into());
    };
    let receipt = inside(root, receipt)?;
    if receipt.exists() {
        return Err(format!("receipt already exists: {}", receipt.display()));
    }
    let image = super::outcome_setup::local_image(root, std::slice::from_ref(image))?;
    let inputs = [
        task.clone(),
        candidate.clone(),
        measurements.clone(),
        attempt.clone(),
        image.trim().into(),
        seconds.clone(),
    ];
    let (binding, oracle, measurement): (Value, Value, Value) =
        serde_json::from_value(binding_command(root, &inputs)?)
            .map_err(|error| error.to_string())?;
    let expected = saved_verdict(measurement, !oracle.is_null())?;
    let (actual, stdout) = deliver_attempt(root, &inputs, &binding, oracle)?;
    if actual != expected {
        return Err(format!(
            "saved verdict mismatch: saved={expected}, executed={actual}"
        ));
    }
    if binding != binding_command(root, &inputs)?[0] {
        return Err("inputs changed during sealing".into());
    }
    write_receipt(
        &receipt,
        json!({"schema": 1, "task": inside(root, task)?, "candidate": inside(root, candidate)?,
        "measurements": inside(root, measurements)?, "attempt": attempt, "binding": binding,
        "verdict": actual, "stdout": stdout}),
    )?;
    Ok(actual)
}

pub(crate) fn replay_command(root: &Path, args: &[String]) -> Result<Value, String> {
    let [receipt] = args else {
        return Err("expected RECEIPT".into());
    };
    let record = read_receipt(&inside(root, receipt)?)?;
    let binding = &record["binding"];
    let inputs = [
        relative_receipt_input(root, required_text(&record, "task")?)?,
        relative_receipt_input(root, required_text(&record, "candidate")?)?,
        relative_receipt_input(root, required_text(&record, "measurements")?)?,
        required_text(&record, "attempt")?.into(),
        required_text(binding, "image")?.into(),
        binding["timeout"]
            .as_u64()
            .ok_or("missing replay timeout")?
            .to_string(),
    ];
    let (captured, oracle, _): (Value, Value, Value) =
        serde_json::from_value(binding_command(root, &inputs)?)
            .map_err(|error| error.to_string())?;
    if *binding != captured {
        return Err("replay inputs changed".into());
    }
    let (actual, stdout) = deliver_attempt(root, &inputs, binding, oracle)?;
    if actual != record["verdict"] || hash_output(&stdout) != record["output"] {
        return Err("reexecuted verdict or output mismatch".into());
    }
    if *binding != binding_command(root, &inputs)?[0] {
        return Err("inputs changed during replay".into());
    }
    Ok(actual)
}

fn runtime_metadata(name: &std::ffi::OsStr) -> bool {
    matches!(
        name.to_str(),
        Some(".git" | ".omp" | ".scratch" | ".worktrees" | "node_modules")
    )
}

fn discard_runtime_metadata(mode: &str) -> Result<bool, String> {
    match mode {
        "candidate" => Ok(true),
        "oracle" => Ok(false),
        _ => Err("expected candidate or oracle".into()),
    }
}

pub(crate) fn inventory_command(root: &Path, args: &[String]) -> Result<Value, String> {
    if args.is_empty() || !args.len().is_multiple_of(2) {
        return Err("expected one or more DIRECTORY candidate|oracle pairs".into());
    }
    let inventories = args
        .chunks_exact(2)
        .map(|pair| {
            copy_snapshot(
                &inside(root, &pair[0])?,
                None,
                discard_runtime_metadata(&pair[1])?,
            )
        })
        .collect::<Result<Vec<_>, _>>()?;
    Ok(json!(inventories))
}

pub(crate) fn stage_command(root: &Path, args: &[String]) -> Result<Value, String> {
    let (source, target, mode, expected) = match args {
        [source, target, mode] => (source, target, mode, None),
        [source, target, mode, expected] => (source, target, mode, Some(expected)),
        _ => {
            return Err("expected SOURCE STAGE_DIRECTORY candidate|oracle [EXPECTED_DIGEST]".into())
        }
    };
    let discard_metadata = discard_runtime_metadata(mode)?;
    let source = inside(root, source)?;
    let stage = staged_directory(root, target)?;
    stage_snapshot(
        &source,
        &stage,
        discard_metadata,
        expected.map(String::as_str),
    )
    .map(|files| json!(files))
}

fn stage_snapshot(
    source: &Path,
    stage: &Path,
    discard_metadata: bool,
    expected: Option<&str>,
) -> Result<BTreeMap<String, String>, String> {
    if !source.is_dir() || stage.starts_with(source) || source.starts_with(stage) {
        return Err("expected separate replay source and staging directories".into());
    }
    let inventory = copy_snapshot(source, None, discard_metadata)?;
    if expected.is_some_and(|expected| {
        expected != crate::workflow_inventory::canonical_digest(&json!(inventory))
    }) {
        return Err("replay source bytes differ from the binding".into());
    }
    fs::create_dir(stage).map_err(|error| format!("{}: {error}", stage.display()))?;
    if copy_snapshot(source, Some(stage), discard_metadata)? != inventory {
        return Err("replay staging changed file bytes".into());
    }
    Ok(inventory)
}

fn copy_snapshot(
    source: &Path,
    stage: Option<&Path>,
    discard_metadata: bool,
) -> Result<BTreeMap<String, String>, String> {
    if !source.is_dir() {
        return Err(format!("invalid inventory directory: {}", source.display()));
    }
    let mut pending = vec![source.to_owned()];
    let mut files = BTreeMap::new();
    while let Some(directory) = pending.pop() {
        for entry in fs::read_dir(directory).map_err(|error| error.to_string())? {
            let entry = entry.map_err(|error| error.to_string())?;
            let path = entry.path();
            let kind = regular_metadata(&path)?;
            if discard_metadata && runtime_metadata(&entry.file_name()) {
                continue;
            }
            let name = path
                .strip_prefix(source)
                .map_err(|error| error.to_string())?
                .iter()
                .map(|part| part.to_str().ok_or("non-UTF-8 replay path"))
                .collect::<Result<Vec<_>, _>>()?
                .join("/");
            let path = inside(source, &name)?;
            if kind.is_dir() {
                if let Some(stage) = stage {
                    fs::create_dir(inside(stage, &name)?).map_err(|error| error.to_string())?;
                }
                pending.push(path);
            } else {
                let captured = if let Some(stage) = stage {
                    let dest = inside(stage, &name)?;
                    fs::copy(&path, &dest).map_err(|error| error.to_string())?;
                    dest
                } else {
                    path
                };
                let sha =
                    dmb_core::crypto::sha256_file(&captured).map_err(|error| error.to_string())?;
                files.insert(name, sha);
            }
        }
    }
    Ok(files)
}

fn regular_metadata(path: &Path) -> Result<fs::Metadata, String> {
    let meta = fs::symlink_metadata(path).map_err(|error| error.to_string())?;
    #[cfg(windows)]
    let reparse = std::os::windows::fs::MetadataExt::file_attributes(&meta) & 0x400 != 0;
    #[cfg(not(windows))]
    let reparse = false;
    if reparse || !(meta.is_dir() || meta.is_file()) {
        return Err(format!("nonregular replay input: {}", path.display()));
    }
    Ok(meta)
}

fn validate_mount_tree(root: &Path, staged: bool) -> Result<(), String> {
    let mut pending = vec![root.to_owned()];
    while let Some(directory) = pending.pop() {
        for entry in std::fs::read_dir(directory).map_err(|error| error.to_string())? {
            let entry = entry.map_err(|error| error.to_string())?;
            let meta = regular_metadata(&entry.path())?;
            if staged && runtime_metadata(&entry.file_name()) {
                return Err(format!(
                    "runtime metadata in staged replay input: {}",
                    entry.path().display()
                ));
            }
            if meta.is_dir() {
                pending.push(entry.path());
            }
        }
    }
    Ok(())
}

fn staged_directory(root: &Path, value: &str) -> Result<std::path::PathBuf, String> {
    let staged_name = value
        .strip_prefix(".scratch/tmp/replay-")
        .and_then(|path| path.strip_suffix("/candidate"));
    if !staged_name.is_some_and(|name| {
        !name.is_empty() && name.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_')
    }) {
        return Err("expected a replay staging directory".into());
    }
    inside(root, value)
}

fn restore_specs(project: &Path, specs: &BTreeMap<String, String>) -> Result<(), String> {
    let targets = specs
        .keys()
        .map(|name| {
            if name.is_empty()
                || name.contains(':')
                || name.split('/').any(|part| {
                    part.is_empty()
                        || part == "."
                        || part == ".."
                        || runtime_metadata(part.as_ref())
                        || part == ".acceptance"
                })
            {
                return Err(format!("unsafe frozen spec path: {name}"));
            }
            inside(project, name)
        })
        .collect::<Result<Vec<_>, _>>()?;
    for (path, text) in targets.into_iter().zip(specs.values()) {
        fs::create_dir_all(path.parent().ok_or("missing frozen spec parent")?)
            .map_err(|error| format!("{}: {error}", path.display()))?;
        dmb_core::paths::atomic_write_text(&path, &crate::workflow_inventory::local_text(text))
            .map_err(|error| format!("{}: {error}", path.display()))?;
    }
    Ok(())
}

#[derive(Deserialize)]
struct Attempt {
    candidate: String,
    oracle: String,
    image: String,
    timeout: u64,
    frozen: Option<Value>,
    candidate_digest: Option<String>,
    oracle_digest: Option<String>,
}

struct ReplayStage(Option<std::path::PathBuf>);

impl ReplayStage {
    fn cleanup(&mut self) -> Result<(), String> {
        let Some(path) = self.0.take() else {
            return Ok(());
        };
        match fs::remove_dir_all(&path) {
            Ok(()) => Ok(()),
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(()),
            Err(error) => Err(format!(
                "could not remove replay stage {}: {error}",
                path.display()
            )),
        }
    }

    fn finish(self, result: Result<Value, String>) -> Result<Value, String> {
        let mut stage = self;
        match (result, stage.cleanup()) {
            (result, Ok(())) => result,
            (Err(error), Err(cleanup)) => Err(format!("{error}; {cleanup}")),
            (Ok(value), Err(cleanup)) if value["timed_out"] == true => {
                Err(format!("isolated execution timed out; {cleanup}"))
            }
            (Ok(_), Err(cleanup)) => Err(cleanup),
        }
    }
}

impl Drop for ReplayStage {
    fn drop(&mut self) {
        let _ = self.cleanup();
    }
}

pub(crate) fn attempt_from_stdin(root: &Path) -> Result<Value, String> {
    let attempt =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|error| error.to_string())?;
    run_attempt(root, attempt)
}

pub(crate) fn isolated_command(root: &Path, args: &[String]) -> Result<Value, String> {
    let [candidate, oracle, image, seconds] = args else {
        return Err("expected CANDIDATE ORACLE IMAGE TIMEOUT".into());
    };
    let attempt = Attempt {
        candidate: candidate.clone(),
        oracle: oracle.clone(),
        image: image.clone(),
        timeout: seconds.parse().map_err(|_| "invalid replay timeout")?,
        frozen: None,
        candidate_digest: None,
        oracle_digest: None,
    };
    with_staged_request(root, attempt, |request, _| {
        super::outcome_setup::local_image(root, std::slice::from_ref(&request.image))?;
        execute(root, request)
    })
}

fn run_attempt(root: &Path, attempt: Attempt) -> Result<Value, String> {
    with_staged_request(root, attempt, |request, frozen| {
        run_staged_attempt(root, request, frozen)
    })
}

fn with_staged_request(
    root: &Path,
    attempt: Attempt,
    run: impl FnOnce(Request, Option<Value>) -> Result<Value, String>,
) -> Result<Value, String> {
    if !is_image_id(&attempt.image) || !(1..=600).contains(&attempt.timeout) {
        return Err("a full local image ID and timeout between 1 and 600 are required".into());
    }
    let scratch = inside(root, ".scratch/tmp")?;
    fs::create_dir_all(&scratch).map_err(|error| error.to_string())?;
    let nonce = uuid::Uuid::new_v4().simple();
    let project = format!(".scratch/tmp/replay-{nonce}_project/candidate");
    let oracle = format!(".scratch/tmp/replay-{nonce}_oracle/candidate");
    with_stage(
        root,
        &attempt.candidate,
        &project,
        true,
        attempt.candidate_digest.as_deref(),
        |_| {
            with_stage(
                root,
                &attempt.oracle,
                &oracle,
                false,
                attempt.oracle_digest.as_deref(),
                |checks| {
                    let tests = checks
                        .keys()
                        .filter(|name| name.ends_with(".mjs"))
                        .map(|name| format!(".acceptance/{name}"))
                        .collect::<Vec<_>>();
                    if tests.is_empty() {
                        return Err("oracle has no .mjs checks".into());
                    }
                    let request = Request {
                        project: project.clone(),
                        oracle: oracle.clone(),
                        image: attempt.image,
                        timeout: attempt.timeout,
                        tests,
                        specs: BTreeMap::new(),
                    };
                    run(request, attempt.frozen)
                },
            )
        },
    )
}

fn with_stage(
    root: &Path,
    source: &str,
    target: &str,
    discard: bool,
    expected: Option<&str>,
    run: impl FnOnce(BTreeMap<String, String>) -> Result<Value, String>,
) -> Result<Value, String> {
    let source = inside(root, source)?;
    let stage = staged_directory(root, target)?;
    let parent = stage.parent().ok_or("missing replay staging parent")?;
    fs::create_dir(parent).map_err(|error| error.to_string())?;
    let guard = ReplayStage(Some(parent.to_owned()));
    guard.finish(stage_snapshot(&source, &stage, discard, expected).and_then(run))
}

fn run_staged_attempt(
    root: &Path,
    request: Request,
    mut frozen: Option<Value>,
) -> Result<Value, String> {
    let baseline = frozen
        .as_mut()
        .map(|oracle| -> Result<Request, String> {
            let digest = super::outcome_tap::oracle_digest(oracle)?;
            if oracle["digest"] != digest {
                return Err("frozen oracle digest mismatch".into());
            }
            let specs: BTreeMap<String, String> = Deserialize::deserialize(&oracle["specs"])
                .map_err(|error| format!("frozen specs: {error}"))?;
            if specs.is_empty() {
                return Err("explicit baseline test files are required".into());
            }
            Ok(Request {
                project: request.project.clone(),
                oracle: request.oracle.clone(),
                image: request.image.clone(),
                timeout: request.timeout,
                tests: specs.keys().cloned().collect(),
                specs,
            })
        })
        .transpose()?;
    super::outcome_setup::local_image(root, std::slice::from_ref(&request.image))?;
    let Some(result) = completed_tap(execute(root, request)?)? else {
        return Ok(json!({"timed_out": true}));
    };
    if let Some((baseline, oracle)) = baseline.zip(frozen) {
        let Some(baseline) = completed_tap(execute(root, baseline)?)? else {
            return Ok(json!({"timed_out": true}));
        };
        let stdout = format!(
            "{}\n# replay baseline output\n{}",
            result.stdout, baseline.stdout
        );
        Ok(json!([grade(&result, Some((baseline, oracle)))?, stdout]))
    } else {
        Ok(json!([grade(&result, None)?, result.stdout]))
    }
}

fn completed_tap(mut result: Value) -> Result<Option<TapOutput>, String> {
    if result["timed_out"] == true {
        return Ok(None);
    }
    let code = result["exit"].as_i64().ok_or("missing replay exit code")?;
    let Value::String(stdout) = result["stdout"].take() else {
        return Err("missing replay output".into());
    };
    Ok(Some(TapOutput { stdout, code }))
}

fn execute(root: &Path, request: Request) -> Result<Value, String> {
    let project = staged_directory(root, &request.project)?;
    let oracle = inside(root, &request.oracle)?;
    if !project.is_dir() || !oracle.is_dir() || project.join(".acceptance").exists() {
        return Err("invalid replay input directories".into());
    }
    validate_mount_tree(&project, true)?;
    validate_mount_tree(&oracle, false)?;
    restore_specs(&project, &request.specs)?;
    for name in &request.tests {
        let (directory, name) = name
            .strip_prefix(".acceptance/")
            .map_or((&project, name.as_str()), |name| (&oracle, name));
        if name.starts_with('-') || !inside(directory, name)?.is_file() {
            return Err(format!("invalid replay test file: {name}"));
        }
    }
    let mount = |dir: &Path| -> Result<String, String> {
        dir.to_str()
            .filter(|dir| !dir.contains([',', '"', '\r', '\n']))
            .map(str::to_owned)
            .ok_or("invalid mount directory".into())
    };
    let name = format!("dmb-replay-{}", uuid::Uuid::new_v4().simple());
    let argv = docker_args(
        &mount(&project)?,
        &mount(&oracle)?,
        &request.image,
        &name,
        request.tests,
    )?;
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|error| error.to_string())?;
    runtime.block_on(run(
        root,
        &name,
        &argv,
        Duration::from_secs(request.timeout),
    ))
}

async fn read_stream(stream: impl AsyncRead + Unpin) -> Result<Vec<u8>, String> {
    let mut bytes = Vec::new();
    stream
        .take(OUTPUT_LIMIT + 1)
        .read_to_end(&mut bytes)
        .await
        .map_err(|error| error.to_string())?;
    if bytes.len() as u64 > OUTPUT_LIMIT {
        return Err("isolated output exceeds replay limit".into());
    }
    Ok(bytes)
}

fn docker(root: &Path) -> Command {
    let mut command = Command::from(dmb_core::process::new_command("docker"));
    command
        .current_dir(root)
        .stdin(Stdio::null())
        .kill_on_drop(true);
    command
}

async fn docker_output(
    root: &Path,
    args: &[&str],
    limit: Duration,
) -> Result<(Vec<u8>, Vec<u8>, std::process::ExitStatus), String> {
    let mut child = docker(root)
        .args(args)
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|error| error.to_string())?;
    let stdout = child.stdout.take().ok_or("missing Docker stdout pipe")?;
    let stderr = child.stderr.take().ok_or("missing Docker stderr pipe")?;
    timeout(limit, async {
        tokio::try_join!(read_stream(stdout), read_stream(stderr), async {
            child.wait().await.map_err(|error| error.to_string())
        })
    })
    .await
    .map_err(|_| "Docker command timed out".to_owned())?
}

async fn run(
    root: &Path,
    name: &str,
    args: &[String],
    deadline: Duration,
) -> Result<Value, String> {
    let args = args.iter().map(String::as_str).collect::<Vec<_>>();
    let created = match docker_output(root, &args, Duration::from_secs(15)).await {
        Ok(output) => output,
        Err(error) => {
            return match remove(root, name).await {
                Ok(()) => Err(format!(
                    "Docker create for {name}: {error}; container removed"
                )),
                Err(cleanup) => Err(format!(
                    "Docker create for {name}: {error}; container state unknown: {cleanup}"
                )),
            };
        }
    };
    if !created.2.success() {
        return Err(format!(
            "Docker create for {name}: {}",
            String::from_utf8_lossy(&created.1).trim()
        ));
    }
    let id = String::from_utf8_lossy(&created.0);
    let id = id.trim();
    let (target, result) = if id.len() == 64 && id.bytes().all(|byte| byte.is_ascii_hexdigit()) {
        (id, attached(root, id, deadline).await)
    } else {
        (
            name,
            Err("Docker create did not return a container ID".into()),
        )
    };
    match (result, remove(root, target).await) {
        (result, Ok(())) => result,
        (Err(error), Err(cleanup)) => Err(format!("{error}; {cleanup}")),
        (Ok(result), Err(cleanup)) if result["timed_out"] == true => {
            Err(format!("isolated execution timed out; {cleanup}"))
        }
        (Ok(_), Err(cleanup)) => Err(cleanup),
    }
}

async fn remove(root: &Path, target: &str) -> Result<(), String> {
    let (_, stderr, status) =
        docker_output(root, &["rm", "--force", target], Duration::from_secs(15))
            .await
            .map_err(|error| format!("Docker cleanup for {target}: {error}"))?;
    if !status.success() {
        return Err(format!(
            "Docker cleanup failed for {target}: {}",
            String::from_utf8_lossy(&stderr).trim()
        ));
    }
    Ok(())
}

async fn attached(root: &Path, id: &str, deadline: Duration) -> Result<Value, String> {
    let mut child = docker(root)
        .args(["start", "--attach", id])
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|error| error.to_string())?;
    let stdout = child.stdout.take().ok_or("missing Docker stdout pipe")?;
    let stderr = child.stderr.take().ok_or("missing Docker stderr pipe")?;
    let mut timed_out = false;
    let result = match timeout(deadline, async {
        tokio::try_join!(read_stream(stdout), read_stream(stderr), async {
            child.wait().await.map_err(|error| error.to_string())
        })
    })
    .await
    {
        Ok(result) => result,
        Err(_) => {
            timed_out = true;
            Err("isolated execution timed out".into())
        }
    };
    if result.is_err() {
        let _ = timeout(Duration::from_secs(5), child.kill()).await;
    }
    if timed_out {
        return Ok(json!({"timed_out": true}));
    }
    let (stdout, stderr, status) = result?;
    let code = status
        .code()
        .ok_or("Docker process terminated without an exit code")?;
    if matches!(code, 125..=127) {
        return Err(format!(
            "isolated runtime failed: {}",
            String::from_utf8_lossy(&stderr)
                .chars()
                .take(2000)
                .collect::<String>()
        ));
    }
    let (state, diagnostic, inspection) = docker_output(
        root,
        &["container", "inspect", "--format", "{{json .State}}", id],
        Duration::from_secs(10),
    )
    .await?;
    if !inspection.success() {
        return Err(format!(
            "Docker state inspection failed: {}",
            String::from_utf8_lossy(&diagnostic).trim()
        ));
    }
    let state: Value = serde_json::from_slice(&state).map_err(|error| error.to_string())?;
    if state["Status"] != "exited"
        || state["ExitCode"] != code
        || state["Error"] != ""
        || state["OOMKilled"] != false
    {
        return Err(format!(
            "Docker did not complete a normal test run: {state}; {}",
            String::from_utf8_lossy(&stderr).trim()
        ));
    }
    Ok(json!({"exit": code, "stdout": String::from_utf8_lossy(&stdout)}))
}
