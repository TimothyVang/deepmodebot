use crate::outcome_freeze::{copy_tree, freeze};
use crate::workflow_inventory::{extract_skills, git, inside, local_text, write_new};
use serde_json::{json, Value};
use std::{collections::BTreeMap, fs, path::Path};

struct PythonRandom {
    state: [u32; 624],
    next: usize,
}

impl PythonRandom {
    fn new(seed: i128) -> Self {
        let seed = seed.unsigned_abs();
        let words = [seed as u32, (seed >> 32) as u32];
        let words = if words[1] == 0 {
            &words[..1]
        } else {
            &words[..]
        };
        let mut state = [0u32; 624];
        state[0] = 19650218;
        for i in 1..624 {
            state[i] = (state[i - 1] ^ (state[i - 1] >> 30))
                .wrapping_mul(1812433253)
                .wrapping_add(i as u32);
        }
        let (mut i, mut j) = (1, 0);
        for _ in 0..624 {
            state[i] = (state[i] ^ (state[i - 1] ^ (state[i - 1] >> 30)).wrapping_mul(1664525))
                .wrapping_add(words[j])
                .wrapping_add(j as u32);
            i += 1;
            j = (j + 1) % words.len();
            if i == 624 {
                state[0] = state[623];
                i = 1;
            }
        }
        for _ in 0..623 {
            state[i] = (state[i] ^ (state[i - 1] ^ (state[i - 1] >> 30)).wrapping_mul(1566083941))
                .wrapping_sub(i as u32);
            i += 1;
            if i == 624 {
                state[0] = state[623];
                i = 1;
            }
        }
        state[0] = 0x80000000;
        Self { state, next: 624 }
    }

    fn word(&mut self) -> u32 {
        if self.next == 624 {
            for i in 0..624 {
                let y = (self.state[i] & 0x80000000) | (self.state[(i + 1) % 624] & 0x7fffffff);
                self.state[i] = self.state[(i + 397) % 624]
                    ^ (y >> 1)
                    ^ if y & 1 != 0 { 0x9908b0df } else { 0 };
            }
            self.next = 0;
        }
        let mut y = self.state[self.next];
        self.next += 1;
        y ^= y >> 11;
        y ^= (y << 7) & 0x9d2c5680;
        y ^= (y << 15) & 0xefc60000;
        y ^ (y >> 18)
    }

    fn shuffle<T>(&mut self, values: &mut [T]) {
        for i in (1..values.len()).rev() {
            let n = (i + 1) as u32;
            let shift = n.leading_zeros();
            loop {
                let j = self.word() >> shift;
                if j < n {
                    values.swap(i, j as usize);
                    break;
                }
            }
        }
    }
}

pub(crate) struct Setup<'a> {
    pub task: &'a str,
    pub run_id: Option<&'a str>,
    pub reference: &'a str,
    pub compare_ref: Option<&'a str>,
    pub per_variant: usize,
    pub seed: i64,
}

struct Skills {
    commit: String,
    prefix: String,
    archive: Vec<u8>,
    command: String,
}

pub(crate) fn slug(value: &str) -> bool {
    value.as_bytes().first().is_some_and(u8::is_ascii_lowercase)
        && value
            .bytes()
            .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
}

fn text(bytes: Vec<u8>) -> Result<String, String> {
    String::from_utf8(bytes)
        .map(|text| text.replace("\r\n", "\n").replace('\r', "\n"))
        .map_err(|e| e.to_string())
}

fn snapshot_commit_and_plugin(
    root: &Path,
    reference: &str,
) -> Result<(String, String, String), String> {
    let commit = text(git(
        root,
        &[
            "rev-parse",
            "--verify",
            "--end-of-options",
            &format!("{reference}^{{commit}}"),
        ],
    )?)?
    .trim()
    .to_owned();
    let brand: Value = serde_json::from_slice(&git(
        root,
        &["show", &format!("{commit}:brand/brand.json")],
    )?)
    .map_err(|e| e.to_string())?;
    let brand_field = |key| {
        brand[key]
            .as_str()
            .filter(|s| slug(s))
            .ok_or("snapshot brand must name a safe plugin and command")
    };
    Ok((
        commit,
        brand_field("slug")?.into(),
        brand_field("commandName")?.into(),
    ))
}

fn snapshot(root: &Path, reference: &str) -> Result<Skills, String> {
    let (commit, plugin, command_name) = snapshot_commit_and_plugin(root, reference)?;
    let archive = git(
        root,
        &[
            "archive",
            "--format=zip",
            "-0",
            &format!("{commit}:plugins/{plugin}/skills"),
        ],
    )?;
    let command = snapshot_command_body(root, &commit, &plugin, &command_name)?;
    Ok(Skills {
        commit,
        prefix: String::new(),
        archive,
        command,
    })
}

fn snapshot_command_body(
    root: &Path,
    commit: &str,
    plugin: &str,
    command_name: &str,
) -> Result<String, String> {
    let body = text(git(
        root,
        &[
            "show",
            &format!("{commit}:plugins/{plugin}/commands/{command_name}.md"),
        ],
    )?)?;
    let without_header = regex::Regex::new(r"(?s)\A---\n.*?\n---\n")
        .expect("fixed regex")
        .replace(&body, "");
    Ok(without_header.trim_matches(python_whitespace).into())
}

pub(crate) fn impact_skill_snapshot(root: &Path, args: &[String]) -> Result<Value, String> {
    use base64::Engine as _;
    let [reference] = args else {
        return Err("expected a skill snapshot REF".into());
    };
    let (commit, plugin, command_name) = snapshot_commit_and_plugin(root, reference)?;
    let ref_path = format!("{commit}:plugins/{plugin}/skills");
    let archive = git(root, &["archive", "--mtime=2000-01-01T00:00:00Z", &ref_path])?;
    let body = snapshot_command_body(root, &commit, &plugin, &command_name)?;
    let archive = base64::engine::general_purpose::STANDARD.encode(archive);
    Ok(json!({"ref": commit, "archive": archive, "body": body}))
}

pub(crate) fn runtime_config(root: &Path, args: &[String]) -> Result<String, String> {
    let [directory] = args else {
        return Err("expected RUN_DIRECTORY and a JSON model string on stdin".into());
    };
    let directory = inside(root, directory)?;
    let model: String = serde_json::from_reader(std::io::stdin().lock())
        .map_err(|error| format!("invalid model string: {error}"))?;
    write_runtime_config(&directory, &model)?;
    Ok(String::new())
}

pub(crate) fn write_runtime_config(directory: &Path, model: &str) -> Result<(), String> {
    use std::fmt::Write;
    let destination = inside(directory, "runtime.yml")?;
    if !directory.is_dir() {
        return Err(format!("missing run directory: {}", directory.display()));
    }
    let quoted = serde_json::to_string(model).map_err(|error| error.to_string())?;
    let mut model = String::with_capacity(quoted.len());
    for unit in quoted.encode_utf16() {
        if unit < 0x7f {
            model.push(char::from(unit as u8));
        } else {
            write!(model, "\\u{unit:04x}").map_err(|error| error.to_string())?;
        }
    }
    let mut config = String::from("retry:\n  modelFallback: false\n  fallbackChains: {}\nprewalk:\n  enabled: false\ntask:\n  perCallModel: false\n  agentModelOverrides:\n");
    for agent in ["task", "scout", "reviewer", "security-reviewer", "sonic"] {
        writeln!(config, "    {agent}: {model}").map_err(|error| error.to_string())?;
    }
    dmb_core::paths::atomic_write_text(&destination, &local_text(&config))
        .map_err(|error| format!("{}: {error}", destination.display()))
}

pub(crate) fn is_image_id(value: &str) -> bool {
    value.strip_prefix("sha256:").is_some_and(|hash| {
        hash.len() == 64
            && hash
                .bytes()
                .all(|byte| byte.is_ascii_digit() || (b'a'..=b'f').contains(&byte))
    })
}

pub(crate) fn local_image(root: &Path, args: &[String]) -> Result<String, String> {
    use std::time::Duration;
    let [image] = args else {
        return Err("expected IMAGE".into());
    };
    let mut command = tokio::process::Command::from(dmb_core::process::new_command("docker"));
    command
        .args(["image", "inspect", "--format", "{{json .}}", "--", image])
        .current_dir(root)
        .kill_on_drop(true);
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|error| error.to_string())?;
    let output = runtime
        .block_on(async { tokio::time::timeout(Duration::from_secs(30), command.output()).await })
        .map_err(|_| "Docker image inspection timed out")?
        .map_err(|error| format!("Docker image inspection: {error}"))?;
    if !output.status.success() {
        return Err(format!(
            "Docker image inspection: {}",
            String::from_utf8_lossy(&output.stderr).trim()
        ));
    }
    let info: Value = serde_json::from_slice(&output.stdout).map_err(|error| error.to_string())?;
    let identity = info["Id"]
        .as_str()
        .filter(|id| is_image_id(id) && info["Os"] == "linux")
        .ok_or("a local Linux image with a full sha256 ID is required")?;
    if is_image_id(image) && identity != image {
        return Err("image identity mismatch".into());
    }
    Ok(format!("{identity}\n"))
}

pub(crate) fn python_whitespace(ch: char) -> bool {
    ch.is_whitespace() || ('\u{1c}'..='\u{1f}').contains(&ch)
}

pub(crate) fn setup(root: &Path, args: Setup<'_>) -> Result<String, String> {
    if !slug(args.task) || args.run_id.is_some_and(|id| !slug(id)) {
        return Err("task and run-id must be lowercase project slugs".into());
    }
    if args.per_variant == 0 {
        return Err("per-variant must be positive".into());
    }
    let home = inside(root, &format!("evals/outcome/tasks/{}", args.task))?;
    let project = inside(&home, "project")?;
    if !project.is_dir() {
        return Err(format!("no task {:?}: project is missing", args.task));
    }
    let prefix = args
        .run_id
        .map_or_else(|| args.task.into(), |id| format!("{}-{id}", args.task));
    let scratch = inside(root, ".scratch")?;
    let runs = inside(&scratch, &format!("{prefix}-runs"))?;
    let compare_ref = args.compare_ref.filter(|reference| !reference.is_empty());
    let variant_count = if compare_ref.is_some() { 3 } else { 2 };
    let count = args
        .per_variant
        .checked_mul(variant_count)
        .filter(|n| *n <= u32::MAX as usize)
        .ok_or("too many candidates")?;
    if runs.exists() {
        return Err(format!(
            "{} exists; choose a new --run-id to preserve its evidence",
            runs.display()
        ));
    }
    for n in 1..=count {
        let folder = inside(&scratch, &format!("{prefix}-{n}"))?;
        if folder.exists() {
            return Err(format!("{} exists", folder.display()));
        }
    }
    let mut snapshots = BTreeMap::from([("deepmodebot", snapshot(root, args.reference)?)]);
    if let Some(reference) = compare_ref {
        snapshots.insert("previous", snapshot(root, reference)?);
    }
    let request = text(fs::read(inside(&home, "prompt.txt")?).map_err(|e| e.to_string())?)?;
    let package: Value = serde_json::from_slice(
        &fs::read(inside(&project, "package.json")?).map_err(|e| e.to_string())?,
    )
    .map_err(|e| e.to_string())?;
    let message = format!(
        "{} {}",
        package["name"].as_str().ok_or("missing package name")?,
        package["version"]
            .as_str()
            .ok_or("missing package version")?
    );
    let ordered = ["deepmodebot", "previous", "plain"];
    let mut variants: Vec<_> = ordered
        .into_iter()
        .filter(|variant| *variant != "previous" || compare_ref.is_some())
        .flat_map(|variant| std::iter::repeat_n(variant, args.per_variant))
        .collect();
    PythonRandom::new(i128::from(args.seed)).shuffle(&mut variants);
    let oracle = freeze(root, &home)?;
    fs::create_dir(&runs).map_err(|e| e.to_string())?;
    let refs: BTreeMap<_, _> = snapshots
        .iter()
        .map(|(name, s)| (*name, &s.commit))
        .collect();
    let mut stdout = String::new();
    let mut candidates = BTreeMap::new();
    for (index, variant) in variants.into_iter().enumerate() {
        let number = index + 1;
        let folder = inside(&scratch, &format!("{prefix}-{number}"))?;
        fs::create_dir(&folder).map_err(|e| e.to_string())?;
        copy_tree(&project, &folder)?;
        git(&folder, &["init", "-q", "-b", "main"])?;
        git(&folder, &["add", "-A"])?;
        git(
            &folder,
            &[
                "-c",
                "user.name=Sam Rivera",
                "-c",
                "user.email=sam@example.com",
                "commit",
                "-q",
                "-m",
                &message,
            ],
        )?;
        fs::write(
            folder.join(".git/info/exclude"),
            local_text(".omp/\n").as_bytes(),
        )
        .map_err(|e| e.to_string())?;
        let base = text(git(&folder, &["rev-parse", "HEAD"])?)?;
        let source = snapshots.get(variant);
        let (skills, prompt) = if let Some(s) = source {
            let hashes = extract_skills(&folder, &s.prefix, &s.archive)?;
            let mut names: Vec<_> = hashes
                .keys()
                .filter_map(|file| {
                    file.strip_suffix("/SKILL.md")
                        .filter(|name| !name.contains('/'))
                })
                .map(str::to_owned)
                .collect();
            names.sort_unstable();
            (
                names,
                s.command
                    .replace("$ARGUMENTS", request.trim_matches(python_whitespace)),
            )
        } else {
            (
                Vec::new(),
                request.trim_matches(python_whitespace).to_owned(),
            )
        };
        let run = runs.join(number.to_string());
        fs::create_dir(&run).map_err(|e| e.to_string())?;
        write_new(
            &run.join("prompt.txt"),
            local_text(&format!("{prompt}\n")).as_bytes(),
        )?;
        candidates.insert(
            number.to_string(),
            json!({"variant": variant, "folder": folder,
            "ref": source.map(|s| &s.commit), "skills": skills, "base": base.trim()}),
        );
        use std::fmt::Write;
        writeln!(
            stdout,
            "{}  {variant}",
            folder
                .strip_prefix(root)
                .map_err(|e| e.to_string())?
                .display()
        )
        .expect("write to String");
    }
    let key = json!({"task": args.task, "run_id": args.run_id, "seed": args.seed, "refs": refs,
        "candidates": candidates, "oracle": oracle});
    write_new(
        &runs.join("key.json"),
        (dmb_core::json::to_pretty(&key) + "\n").as_bytes(),
    )?;
    Ok(stdout)
}

pub(crate) fn command(root: &Path, args: &[String]) -> Result<String, String> {
    if matches!(args, [flag] if flag == "--help" || flag == "-h") {
        return Ok("Usage: dmb verify-control outcome-setup [--task TASK] [--run-id ID] [--ref REF] [--compare-ref REF] [--per-variant N] [--seed N]\n".into());
    }
    let mut options = BTreeMap::new();
    let mut rest = args;
    while let [flag, value, tail @ ..] = rest {
        if !matches!(
            flag.as_str(),
            "--task" | "--run-id" | "--ref" | "--compare-ref" | "--per-variant" | "--seed"
        ) || options.insert(flag.as_str(), value.as_str()).is_some()
        {
            return Err(format!("unexpected or repeated setup option: {flag}"));
        }
        rest = tail;
    }
    if let [flag] = rest {
        return Err(format!("missing value for {flag}"));
    }
    setup(
        root,
        Setup {
            task: options.get("--task").copied().unwrap_or("billsplit"),
            run_id: options.get("--run-id").copied(),
            reference: options.get("--ref").copied().unwrap_or("HEAD"),
            compare_ref: options.get("--compare-ref").copied(),
            per_variant: options
                .get("--per-variant")
                .unwrap_or(&"2")
                .parse()
                .map_err(|_| "per-variant must be positive")?,
            seed: options
                .get("--seed")
                .unwrap_or(&"7")
                .parse()
                .map_err(|_| "seed must be a signed 64-bit integer")?,
        },
    )
}

struct CollectionPaths {
    source: std::path::PathBuf,
    runs: std::path::PathBuf,
    stage: std::path::PathBuf,
    pack: std::path::PathBuf,
}

fn collection_paths(root: &Path, args: &[String]) -> Result<CollectionPaths, String> {
    let (stage, task, run_id) = match args {
        [stage, task] => (stage, task.as_str(), None),
        [stage, task, id] => (stage, task.as_str(), Some(id.as_str())),
        _ => return Err("expected STAGE TASK [RUN_ID]".into()),
    };
    collection_paths_for_run(root, stage, task, run_id)
}

fn collection_paths_for_run(
    root: &Path,
    stage: &str,
    task: &str,
    run_id: Option<&str>,
) -> Result<CollectionPaths, String> {
    if !stage.strip_prefix("collect-").is_some_and(|suffix| {
        !suffix.is_empty()
            && suffix
                .bytes()
                .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'_')
    }) {
        return Err("expected a collection staging directory name".into());
    }
    if !slug(task) || run_id.is_some_and(|id| !slug(id)) {
        return Err("task and run-id must be lowercase project slugs".into());
    }
    let prefix = run_id.map_or_else(|| task.to_owned(), |id| format!("{task}-{id}"));
    let scratch = inside(root, ".scratch")?;
    Ok(CollectionPaths {
        source: inside(root, &format!("evals/outcome/tasks/{task}/project"))?,
        runs: inside(&scratch, &format!("{prefix}-runs"))?,
        stage: inside(&scratch, stage)?,
        pack: inside(&scratch, &format!("{prefix}-review"))?,
    })
}

#[derive(serde::Serialize)]
struct PreparedCollection {
    key: Value,
    assignments: Vec<(String, char)>,
}

pub(crate) fn prepare_collection(root: &Path, args: &[String]) -> Result<Value, String> {
    let prepared = prepare_collection_pack(&collection_paths(root, args)?)?;
    Ok(json!(prepared))
}

fn prepare_collection_pack(paths: &CollectionPaths) -> Result<PreparedCollection, String> {
    let key_path = inside(&paths.runs, "key.json")?;
    let mut key: Value = serde_json::from_slice(
        &fs::read(&key_path).map_err(|e| format!("{}: {e}", key_path.display()))?,
    )
    .map_err(|e| e.to_string())?;
    let oracle = key
        .get_mut("oracle")
        .ok_or("run has no frozen oracle; create a fresh setup")?;
    let expected = crate::outcome_tap::oracle_digest(oracle)?;
    if oracle["digest"] != expected {
        return Err("frozen oracle digest mismatch".into());
    }
    let seed = key["seed"].as_i64().ok_or("missing or invalid seed")?;
    let candidates = key["candidates"]
        .as_object()
        .ok_or("invalid candidate assignments")?;
    let assignments = blind(seed, candidates.keys().cloned().collect())?;
    let next = inside(&paths.stage, "pack")?;
    fs::create_dir(&next).map_err(|e| format!("{}: {e}", next.display()))?;
    let base = next.join("base");
    copy_tree(&paths.source, &base)?;
    Ok(PreparedCollection { key, assignments })
}

pub(crate) fn finalize_collection(root: &Path, args: &[String]) -> Result<String, String> {
    let paths = collection_paths(root, args)?;
    if !inside(&paths.stage, "pack")?.is_dir() {
        return Err("missing staged pack".into());
    }
    crate::outcome_judge_scores::finalize_collection_from_stdin(
        &paths.stage,
        pack_display(root, &paths)?,
    )
}

fn pack_display<'a>(root: &Path, paths: &'a CollectionPaths) -> Result<&'a str, String> {
    paths
        .pack
        .strip_prefix(root)
        .map_err(|e| e.to_string())?
        .to_str()
        .ok_or_else(|| "non-UTF-8 pack path".into())
}

pub(crate) fn publish_collection(root: &Path, args: &[String]) -> Result<String, String> {
    publish_collection_pack(&collection_paths(root, args)?)
}

fn publish_collection_pack(paths: &CollectionPaths) -> Result<String, String> {
    let lock_path = inside(&paths.runs, "collection-publish.lock")?;
    let lock = fs::OpenOptions::new()
        .read(true)
        .write(true)
        .create(true)
        .truncate(false)
        .open(lock_path)
        .map_err(|e| format!("opening collection publication lock: {e}"))?;
    lock.try_lock()
        .map_err(|e| format!("collection publication lock unavailable: {e}"))?;
    let next = inside(&paths.stage, "pack")?;
    let staged_measurements = inside(&paths.stage, "measurements.json")?;
    let measurements = inside(&paths.runs, "measurements.json")?;
    if !next.is_dir() || !staged_measurements.is_file() {
        return Err("missing staged pack or measurements".into());
    }
    let backup = paths.stage.with_extension("previous");
    let replacing = paths.pack.exists();
    if replacing {
        if !paths.pack.is_dir() || backup.exists() {
            return Err("cannot archive the previous review pack".into());
        }
        fs::rename(&paths.pack, &backup).map_err(|e| e.to_string())?;
    }
    let restore = |error: std::io::Error| {
        if replacing {
            if let Err(restore) = fs::rename(&backup, &paths.pack) {
                return format!(
                    "{error}; could not restore previous pack: {restore}; retained at {}",
                    backup.display()
                );
            }
        }
        error.to_string()
    };
    fs::rename(&next, &paths.pack).map_err(restore)?;
    if let Err(error) = fs::rename(&staged_measurements, &measurements) {
        if let Err(rollback) = fs::rename(&paths.pack, &next) {
            return Err(format!("{error}; could not roll back pack: {rollback}"));
        }
        return Err(restore(error));
    }
    if replacing {
        if let Err(error) = fs::remove_dir_all(&backup) {
            return Ok(format!(
                "warning: published pack; could not clean {}: {error}\n",
                backup.display()
            ));
        }
    }
    Ok(String::new())
}

pub(crate) fn collect_command(root: &Path, args: &[String]) -> Result<(String, String), String> {
    if args
        .iter()
        .any(|arg| matches!(arg.as_str(), "--help" | "-h"))
    {
        return Ok((
            "Usage: dmb verify-control outcome-collect [--task TASK] [--run-id ID]\n".into(),
            String::new(),
        ));
    }
    let mut task = "billsplit";
    let mut run_id = None;
    let mut remaining = args;
    while let [flag, value, tail @ ..] = remaining {
        match flag.as_str() {
            "--task" => task = value,
            "--run-id" => run_id = Some(value.as_str()),
            _ => return Err(format!("unexpected collection option: {flag}")),
        }
        remaining = tail;
    }
    if let [flag] = remaining {
        return Err(format!("missing value for {flag}"));
    }
    let stage = format!("collect-{}", dmb_core::crypto::random_hex(12));
    let paths = collection_paths_for_run(root, &stage, task, run_id)?;
    fs::create_dir(&paths.stage).map_err(|e| format!("{}: {e}", paths.stage.display()))?;
    let result = collect_pack(root, task, &paths);
    match (result, fs::remove_dir_all(&paths.stage)) {
        (Ok(ok), Ok(())) => Ok(ok),
        (Err(error), Ok(())) => Err(error),
        (Ok((output, warning)), Err(error)) => Ok((
            output,
            format!(
                "{warning}warning: could not clean {}: {error}\n",
                paths.stage.display()
            ),
        )),
        (Err(reason), Err(error)) => Err(format!(
            "{reason}; could not clean {}: {error}",
            paths.stage.display()
        )),
    }
}

fn collect_pack(
    root: &Path,
    task: &str,
    paths: &CollectionPaths,
) -> Result<(String, String), String> {
    let PreparedCollection { key, assignments } = prepare_collection_pack(paths)?;
    let pack = paths.stage.join("pack");
    let base = pack.join("base");
    let base = base.to_str().ok_or("non-UTF-8 collection base")?;
    let mut rows = Vec::with_capacity(assignments.len());
    for (number, label) in assignments {
        let attempt = inside(&paths.runs, &number)?;
        let repo = pack.join(label.to_string()).join("repo");
        let args = CandidateCollection {
            root,
            task,
            base,
            attempt: &attempt,
            repo: &repo,
            label,
        };
        let measurement = args.grade(&key["candidates"][&number], &key["oracle"])?;
        rows.push((number, measurement));
    }
    let output = crate::outcome_judge_scores::finalize_collection(
        &paths.stage,
        pack_display(root, paths)?,
        rows,
    )?;
    let warning = publish_collection_pack(paths)?;
    Ok((output, warning))
}

struct CandidateCollection<'a> {
    root: &'a Path,
    task: &'a str,
    base: &'a str,
    attempt: &'a Path,
    repo: &'a Path,
    label: char,
}

impl CandidateCollection<'_> {
    fn grade(self, info: &Value, oracle: &Value) -> Result<Value, String> {
        let folder = info["folder"]
            .as_str()
            .ok_or("candidate is missing its folder")?;
        let variant = info
            .get("variant")
            .ok_or("candidate is missing its variant")?;
        let (trace, transcript) =
            crate::outcome_events::collection_trace(self.attempt, folder, self.task)?;
        let files_read = trace
            .calls
            .iter()
            .filter(|call| call["name"] == "read")
            .map(|call| {
                let args = call["args"]
                    .as_object()
                    .ok_or("read event must have an arguments object")?;
                Ok(crate::outcome_judge_scores::display_scalar(
                    args.get("path").unwrap_or(&Value::Null),
                ))
            })
            .collect::<Result<std::collections::BTreeSet<_>, String>>()?;
        let request = crate::outcome_freeze::GradeAndStage {
            supplied_skills: info
                .get("skills")
                .cloned()
                .map(serde_json::from_value)
                .transpose()
                .map_err(|e| e.to_string())?
                .unwrap_or_default(),
            oracle: oracle.clone(),
            transcript,
        };
        let repo = self.repo.to_str().ok_or("non-UTF-8 candidate pack path")?;
        let mut result =
            crate::outcome_freeze::grade_and_stage(self.root, folder, self.base, repo, request)?;
        let Value::Object(evidence) = json!({
            "label": self.label, "variant": variant, "ref": info["ref"], "cost": trace.cost,
            "models": trace.models, "requested_model": info["model"], "exit": info["exit"],
            "wall_seconds": info["wall_seconds"], "tool_calls": trace.calls.len(),
            "process_finished": (info["exit"].as_f64() == Some(0.0) || info["exit"] == false) && !trace.reply().is_empty(),
            "outside_paths": crate::outcome_audit::outside_paths(&trace.calls, folder), "files_read": files_read,
        }) else {
            unreachable!("collection evidence is an object")
        };
        result
            .as_object_mut()
            .ok_or("invalid grade output")?
            .extend(evidence);
        Ok(result)
    }
}

pub(crate) fn blind_from_stdin() -> Result<Value, String> {
    use serde::Deserialize;
    #[derive(Deserialize)]
    struct Input {
        seed: i64,
        candidates: Vec<String>,
    }
    let input: Input =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
    blind(input.seed, input.candidates).map(|assignments| json!(assignments))
}

fn blind(seed: i64, candidates: Vec<String>) -> Result<Vec<(String, char)>, String> {
    let mut candidates = candidates
        .into_iter()
        .map(|id| {
            let number = id
                .parse::<u64>()
                .map_err(|_| format!("invalid candidate number: {id}"))?;
            Ok((number, id))
        })
        .collect::<Result<Vec<_>, String>>()?;
    candidates.sort_by_key(|(number, _)| *number);
    let mut labels = (0..candidates.len())
        .map(|index| {
            u32::try_from(index)
                .ok()
                .and_then(|index| index.checked_add(u32::from('A')))
                .and_then(char::from_u32)
                .ok_or("too many candidate labels")
        })
        .collect::<Result<Vec<_>, _>>()?;
    PythonRandom::new(i128::from(seed) + 1).shuffle(&mut labels);
    Ok(candidates
        .into_iter()
        .map(|(_, id)| id)
        .zip(labels)
        .collect())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn candidate_shuffle_preserves_seeded_assignment() {
        for (seed, expected) in [
            (7, [4, 0, 5, 3, 1, 2]),
            (-42, [3, 1, 2, 4, 0, 5]),
            (4294967297, [2, 5, 0, 3, 4, 1]),
        ] {
            let mut values = [0, 1, 2, 3, 4, 5];
            PythonRandom::new(seed).shuffle(&mut values);
            assert_eq!(values, expected, "seed {seed}");
        }
    }
}
