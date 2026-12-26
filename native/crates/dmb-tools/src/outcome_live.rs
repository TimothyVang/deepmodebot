use crate::outcome_setup::{python_whitespace, slug, write_runtime_config};
use crate::pr_agent::{scrubbed_env, verify_oauth_store};
use crate::workflow_inventory::{inside, local_text, write_new};
use dmb_core::paths::{atomic_write_text, home_dir, real_path};
use dmb_core::process::{new_command, which};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::fmt::Write;
use std::fs::{self, File, OpenOptions};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, ExitStatus, Stdio};
use std::time::{Duration, Instant};

struct Options<'a> {
    task: &'a str,
    run_id: Option<&'a str>,
    max_cost: f64,
    max_time: &'a str,
    models: Vec<&'a str>,
    preview: bool,
}

impl<'a> Options<'a> {
    fn parse(args: &'a [String], judge: bool) -> Result<Self, String> {
        let mut opts = Self {
            task: "billsplit",
            run_id: None,
            max_cost: 3.0,
            max_time: "45m",
            models: Vec::new(),
            preview: false,
        };
        let mut rest = args;
        while let [flag, tail @ ..] = rest {
            if judge && flag == "--dry-run" {
                opts.preview = true;
                rest = tail;
                continue;
            }
            let (flag, value, tail) = if let Some((flag, value)) = flag.split_once('=') {
                (flag, value, tail)
            } else {
                let (value, tail) = tail
                    .split_first()
                    .filter(|(value, _)| !value.starts_with("--"))
                    .ok_or_else(|| format!("missing value for {flag}"))?;
                (flag.as_str(), value.as_str(), tail)
            };
            match flag {
                "--task" => opts.task = value,
                "--run-id" => opts.run_id = Some(value),
                "--max-time" if !value.is_empty() && !value.starts_with('-') => {
                    opts.max_time = value
                }
                "--max-cost" => {
                    opts.max_cost = value
                        .parse()
                        .ok()
                        .filter(|cost: &f64| cost.is_finite() && *cost > 0.0)
                        .ok_or("--max-cost must be a positive finite number")?;
                }
                "--judge-model" if judge => opts.models.push(value),
                "--model" if !judge => opts.models = vec![value],
                _ => return Err(format!("unexpected option: {flag}")),
            }
            rest = tail;
        }
        if !slug(opts.task) || opts.run_id.is_some_and(|id| !slug(id)) {
            return Err("task and run-id must be lowercase project slugs".into());
        }
        if judge && !opts.preview && !matches!(opts.models.as_slice(), [a, b] if a != b) {
            return Err("choose two distinct --judge-model IDs; no default model or billing route is assumed".into());
        }
        if !judge && opts.models.is_empty() {
            return Err("--model is required".into());
        }
        Ok(opts)
    }

    fn prefix(&self) -> String {
        self.run_id
            .map_or_else(|| self.task.into(), |id| format!("{}-{id}", self.task))
    }
}

enum SkillArgs<'a> {
    Joined(&'a [String]),
    Paths(&'a [PathBuf]),
}

struct Attempt {
    name: String,
    directory: PathBuf,
    workspace: PathBuf,
    argv: Vec<String>,
}

impl Attempt {
    fn new(
        runtime: &Runtime,
        limits: (f64, &str),
        paths: (String, PathBuf, PathBuf),
        model: &str,
        skills: SkillArgs<'_>,
        prompt: &str,
    ) -> Result<Self, String> {
        let (name, directory, workspace) = paths;
        let sessions = inside(&directory, "sessions")?;
        let config = inside(&directory, "runtime.yml")?;
        let mut argv = vec![runtime.executable.to_string_lossy().into_owned()];
        argv.extend(["-p", "--no-title", "--mode", "json", "--max-cost"].map(String::from));
        let (max_cost, max_time) = limits;
        argv.push(json!(max_cost).to_string());
        argv.extend([
            "--max-time".into(),
            max_time.into(),
            "--session-dir".into(),
            sessions.to_string_lossy().into_owned(),
        ]);
        argv.extend(
            [
                "--no-rules",
                "--no-context-files",
                "--no-extensions",
                "--no-prewalk",
                "--wait-async",
                "--config",
            ]
            .map(String::from),
        );
        argv.push(config.to_string_lossy().into_owned());
        match skills {
            SkillArgs::Joined(skills) if !skills.is_empty() => {
                argv.extend(["--skills".into(), skills.join(",")]);
            }
            SkillArgs::Joined(_) => argv.push("--no-skills".into()),
            SkillArgs::Paths(paths) => {
                argv.push("--no-skills".into());
                argv.extend(
                    paths
                        .iter()
                        .map(|path| format!("--skill={}", path.display())),
                );
            }
        }
        argv.extend(["--model".into(), model.into(), prompt.into()]);
        Ok(Self {
            name,
            directory,
            workspace,
            argv,
        })
    }

    fn spawn(&self, runtime: &Runtime) -> Result<Running, String> {
        let mut command = new_command(&self.argv[0]);
        evaluator_env(&mut command, &self.workspace, &runtime.env)?;
        command
            .args(&self.argv[1..])
            .current_dir(&self.workspace)
            .stdout(new_file(&self.directory, "events.jsonl")?)
            .stderr(new_file(&self.directory, "stderr.txt")?);
        Running::spawn(command, &self.name)
    }
}

fn evaluator_env(
    command: &mut Command,
    workspace: &Path,
    env: &BTreeMap<String, String>,
) -> Result<(), String> {
    let temp = inside(workspace, ".scratch/tmp")?;
    fs::create_dir_all(&temp).map_err(|e| format!("{}: {e}", temp.display()))?;
    command
        .env_clear()
        .envs(env)
        .env("TEMP", &temp)
        .env("TMP", &temp)
        .env("TMPDIR", &temp)
        .stdin(Stdio::null());
    Ok(())
}

pub(crate) struct Running {
    #[cfg(windows)]
    job: Option<dmb_core::windows_job::JobGuard>,
    child: Child,
    start: Instant,
    reaped: bool,
}

impl Running {
    pub(crate) fn spawn(mut command: Command, label: &str) -> Result<Self, String> {
        #[cfg(unix)]
        {
            use std::os::unix::process::CommandExt;
            command.process_group(0);
        }
        let start = Instant::now();
        #[cfg(windows)]
        let job = dmb_core::windows_job::JobGuard::new_kill_on_close()
            .map_err(|e| format!("creating process job for {label}: {e}"))?;
        let child = command
            .spawn()
            .map_err(|e| format!("starting {label}: {e}"))?;
        let running = Self {
            #[cfg(windows)]
            job: Some(job),
            child,
            start,
            reaped: false,
        };
        #[cfg(windows)]
        if let Err(error) = running
            .job
            .as_ref()
            .expect("new process job")
            .assign_pid(running.child.id())
        {
            dmb_core::process::kill_process_tree(running.child.id());
            return Err(format!("cannot supervise {label}: {error}"));
        }
        Ok(running)
    }

    pub(crate) fn poll(&mut self, label: &str, timeout: Option<Duration>) -> Result<Option<i64>, String> {
        if let Some(exit) = self
            .child
            .try_wait()
            .map_err(|e| format!("waiting for {label}: {e}"))?
        {
            self.close_tree();
            self.reaped = true;
            return Ok(Some(exit_code(exit)));
        }
        if timeout.is_some_and(|limit| self.start.elapsed() >= limit) {
            return Err(format!(
                "{label} timed out; retained partial attempt evidence"
            ));
        }
        Ok(None)
    }

    fn close_tree(&mut self) {
        #[cfg(windows)]
        drop(self.job.take());
        #[cfg(unix)]
        {
            let group = format!("-{}", self.child.id());
            let _ = dmb_core::process::run_cmd("kill", &["-KILL", "--", &group]);
        }
    }
}

fn exit_code(exit: ExitStatus) -> i64 {
    #[cfg(unix)]
    {
        use std::os::unix::process::ExitStatusExt;
        i64::from(exit.code().unwrap_or_else(|| -exit.signal().unwrap_or(1)))
    }
    #[cfg(windows)]
    i64::from(exit.code().unwrap_or(1) as u32)
}

impl Drop for Running {
    fn drop(&mut self) {
        if !self.reaped {
            self.close_tree();
            let _ = self.child.kill();
            let _ = self.child.wait();
        }
    }
}

struct Runtime {
    executable: PathBuf,
    env: BTreeMap<String, String>,
    credentials: BTreeMap<String, BTreeSet<String>>,
}

impl Runtime {
    fn prepare(models: &[&str], workspaces: &[PathBuf]) -> Result<Self, String> {
        let dir = ["OMP_AGENT_DIR", "PI_CODING_AGENT_DIR"]
            .into_iter()
            .filter_map(std::env::var_os)
            .find(|path| !path.is_empty())
            .map(PathBuf::from)
            .unwrap_or_else(|| home_dir().join(".omp/agent"));
        let dir = real_path(&dir);
        let mut credentials = BTreeMap::new();
        for &model in models {
            if !model
                .split_once('/')
                .is_some_and(|(p, m)| !p.is_empty() && !m.is_empty())
                || model.starts_with('-')
                || model.chars().any(|c| c.is_whitespace() || c.is_control())
            {
                return Err("model must be an explicit PROVIDER/MODEL identity".into());
            }
            credentials.insert(model.into(), verify_oauth_store(&dir, model, workspaces)?);
        }
        let executable = which("omp").ok_or("omp is not on PATH")?;
        if dmb_core::process::is_win_batch_script(&executable) {
            return Err("omp must resolve to an executable, not a Windows batch wrapper".into());
        }
        let mut env = scrubbed_env(false);
        env.insert(
            "OMP_AGENT_DIR".into(),
            dir.to_str()
                .ok_or("OMP agent directory must be UTF-8")?
                .into(),
        );
        Ok(Self {
            executable,
            env,
            credentials,
        })
    }

    fn version(&self, cwd: &Path) -> Result<String, String> {
        let mut command =
            tokio::process::Command::from(new_command(&self.executable.to_string_lossy()));
        command
            .arg("--version")
            .env_clear()
            .envs(&self.env)
            .current_dir(cwd)
            .stdin(Stdio::null())
            .kill_on_drop(true);
        let runtime = tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()
            .map_err(|e| e.to_string())?;
        let result = runtime
            .block_on(async {
                tokio::time::timeout(Duration::from_secs(10), command.output()).await
            })
            .map_err(|_| "omp --version timed out")?
            .map_err(|e| format!("omp --version: {e}"))?;
        if !result.status.success() {
            return Err(format!("omp --version exited {}", result.status));
        }
        String::from_utf8(result.stdout)
            .map(|s| s.trim().to_owned())
            .map_err(|e| e.to_string())
    }
}

fn new_file(dir: &Path, name: &str) -> Result<File, String> {
    let path = inside(dir, name)?;
    OpenOptions::new()
        .write(true)
        .create_new(true)
        .open(&path)
        .map_err(|e| format!("{}: {e}", path.display()))
}

fn execute_batch<F>(
    runtime: &Runtime,
    attempts: &[Attempt],
    timeout: Option<Duration>,
    output: &mut String,
    mut save: F,
) -> Result<(), String>
where
    F: FnMut(&Attempt, i64, u64) -> Result<(), String>,
{
    let mut running = Vec::with_capacity(attempts.len());
    for attempt in attempts {
        running.push((attempt, attempt.spawn(runtime)?));
        writeln!(output, "started {}", attempt.name).map_err(|e| e.to_string())?;
    }
    let mut pending = running.len();
    while pending != 0 {
        for (attempt, process) in &mut running {
            if process.reaped {
                continue;
            }
            let Some(code) = process.poll(&attempt.name, timeout)? else {
                continue;
            };
            pending -= 1;
            let seconds = process.start.elapsed().as_secs_f64().round_ties_even() as u64;
            writeln!(
                output,
                "finished {} exit {code} after {seconds}s",
                attempt.name
            )
            .map_err(|e| e.to_string())?;
            save(attempt, code, seconds)?;
        }
        if pending != 0 {
            std::thread::sleep(Duration::from_millis(50));
        }
    }
    Ok(())
}

fn read_json(path: &Path) -> Result<Value, String> {
    let file = File::open(path).map_err(|e| format!("{}: {e}", path.display()))?;
    serde_json::from_reader(std::io::BufReader::new(file))
        .map_err(|e| format!("{}: {e}", path.display()))
}

fn replace_json(path: &Path, value: &Value) -> Result<(), String> {
    let text = dmb_core::json::to_pretty(value) + "\n";
    atomic_write_text(path, &local_text(&text)).map_err(|e| format!("{}: {e}", path.display()))
}

fn run_lock(runs: &Path, name: &str) -> Result<File, String> {
    let lock = OpenOptions::new()
        .read(true)
        .write(true)
        .create(true)
        .truncate(false)
        .open(inside(runs, name)?)
        .map_err(|e| format!("opening evaluator run lock: {e}"))?;
    lock.try_lock()
        .map_err(|e| format!("evaluator run lock unavailable: {e}"))?;
    Ok(lock)
}

struct Candidate {
    name: String,
    directory: PathBuf,
    workspace: PathBuf,
    skills: Vec<String>,
    prompt: String,
}

fn candidates(
    scratch: &Path,
    runs: &Path,
    prefix: &str,
    key: &Value,
) -> Result<Vec<Candidate>, String> {
    let entries = key["candidates"]
        .as_object()
        .filter(|entries| !entries.is_empty())
        .ok_or("missing candidate assignments; run outcome setup first")?;
    let mut candidates = Vec::with_capacity(entries.len());
    for (name, info) in entries {
        if name
            .parse::<u64>()
            .ok()
            .is_none_or(|n| n == 0 || n.to_string() != *name)
        {
            return Err(format!("invalid candidate number: {name}"));
        }
        let directory = inside(runs, name)?;
        for artifact in ["events.jsonl", "stderr.txt", "command.json", "sessions"] {
            if inside(&directory, artifact)?.exists() {
                return Err("candidate outputs already exist; choose a new --run-id instead of overwriting evidence".into());
            }
        }
        let workspace = inside(scratch, &format!("{prefix}-{name}"))?;
        let recorded = Path::new(
            info["folder"]
                .as_str()
                .ok_or("candidate is missing its folder")?,
        );
        if recorded != workspace || !workspace.is_dir() {
            return Err(format!(
                "candidate {name} does not match its prepared workspace"
            ));
        }
        let prompt_path = inside(&directory, "prompt.txt")?;
        let prompt = fs::read_to_string(&prompt_path)
            .map_err(|e| format!("{}: {e}", prompt_path.display()))?;
        let prompt = prompt.replace("\r\n", "\n").replace('\r', "\n");
        let skills = serde_json::from_value(info["skills"].clone())
            .map_err(|e| format!("candidate {name} skills: {e}"))?;
        candidates.push(Candidate {
            name: name.clone(),
            directory,
            workspace,
            skills,
            prompt,
        });
    }
    candidates.sort_by_key(|candidate| candidate.name.parse::<u64>().unwrap_or_default());
    Ok(candidates)
}

fn run_candidates(root: &Path, options: &Options<'_>, output: &mut String) -> Result<(), String> {
    let prefix = options.prefix();
    let scratch = inside(root, ".scratch")?;
    let runs = inside(&scratch, &format!("{prefix}-runs"))?;
    let _lock = run_lock(&runs, "live-run.lock")?;
    let key_path = inside(&runs, "key.json")?;
    let mut key = read_json(&key_path)?;
    let candidates = candidates(&scratch, &runs, &prefix, &key)?;
    let workspaces: Vec<_> = candidates
        .iter()
        .map(|candidate| candidate.workspace.clone())
        .collect();
    let runtime = Runtime::prepare(&options.models, &workspaces)?;
    let model = options.models[0];
    let runtime_fields =
        json!({"model": model, "max_cost": options.max_cost, "max_time": options.max_time});
    key["runtime"] = runtime_fields.clone();
    key["runtime"]["omp"] = json!(runtime.version(root)?);
    key["runtime"]["oauth_credential_ids"] = json!(runtime.credentials[model]);
    let mut attempts = Vec::with_capacity(candidates.len());
    for candidate in candidates {
        let attempt = Attempt::new(
            &runtime,
            (options.max_cost, options.max_time),
            (candidate.name, candidate.directory, candidate.workspace),
            model,
            SkillArgs::Joined(&candidate.skills),
            candidate.prompt.trim_matches(python_whitespace),
        )?;
        write_runtime_config(&attempt.directory, model)?;
        let command = dmb_core::json::to_pretty(&attempt.argv) + "\n";
        write_new(
            &inside(&attempt.directory, "command.json")?,
            local_text(&command).as_bytes(),
        )?;
        attempts.push(attempt);
    }
    replace_json(&key_path, &key)?;
    let result = execute_batch(
        &runtime,
        &attempts,
        None,
        output,
        |attempt, code, seconds| {
            let row = key["candidates"][&attempt.name]
                .as_object_mut()
                .ok_or("invalid candidate row")?;
            row.insert("exit".into(), json!(code));
            row.insert("wall_seconds".into(), json!(seconds));
            for field in ["model", "max_cost", "max_time"] {
                row.insert(field.into(), runtime_fields[field].clone());
            }
            Ok(())
        },
    );
    let saved = replace_json(&key_path, &key);
    result.and(saved)
}

fn selection_args(options: &Options<'_>) -> Vec<String> {
    let mut args = vec!["--task".into(), options.task.into()];
    if let Some(id) = options.run_id {
        args.extend(["--run-id".into(), id.into()]);
    }
    args
}

fn run_judges(root: &Path, options: &Options<'_>, output: &mut String) -> Result<(), String> {
    use crate::outcome_judge_scores::{preview_command, score_live_judges};
    let selection = selection_args(options);
    if options.preview {
        output.push_str(&preview_command(root, &selection)?);
        return Ok(());
    }
    let prefix = options.prefix();
    let scratch = inside(root, ".scratch")?;
    let runs = inside(&scratch, &format!("{prefix}-runs"))?;
    let _lock = run_lock(&runs, "live-run.lock")?;
    let directories = [inside(&runs, "judge-1")?, inside(&runs, "judge-2")?];
    let models_path = inside(&runs, "judge-models.json")?;
    if models_path.exists()
        || inside(&runs, "judges.json")?.exists()
        || directories.iter().any(|path| path.exists())
    {
        return Err("judge evidence already exists; use dmb verify-control outcome-judge-reparse or choose a new --run-id".into());
    }
    let source = inside(&scratch, &format!("{prefix}-review"))?;
    let publication = run_lock(&runs, "collection-publish.lock")?;
    let runtime = Runtime::prepare(&options.models, std::slice::from_ref(&source))?;
    let prompt = preview_command(root, &selection)?;
    let mut packs = Vec::with_capacity(2);
    for _ in &directories {
        let private = inside(
            &scratch,
            &format!("judge-{}", dmb_core::crypto::random_hex(8)),
        )?;
        fs::create_dir(&private).map_err(|e| format!("{}: {e}", private.display()))?;
        let pack = private.join("pack");
        crate::outcome_freeze::copy_judge_pack(&source, &pack)?;
        packs.push(pack);
    }
    drop(publication);
    let mut attempts = Vec::with_capacity(2);
    let models = serde_json::to_vec(&options.models).map_err(|e| e.to_string())?;
    write_new(&models_path, &models)?;
    for (i, ((directory, model), pack)) in directories
        .into_iter()
        .zip(&options.models)
        .zip(packs)
        .enumerate()
    {
        fs::create_dir(&directory).map_err(|e| format!("{}: {e}", directory.display()))?;
        replace_json(
            &directory.join("meta.json"),
            &json!({"model": model, "pack": pack}),
        )?;
        write_runtime_config(&directory, model)?;
        attempts.push(Attempt::new(
            &runtime,
            (options.max_cost, options.max_time),
            ((i + 1).to_string(), directory, pack),
            model,
            SkillArgs::Joined(&[]),
            &prompt,
        )?);
    }
    execute_batch(
        &runtime,
        &attempts,
        None,
        output,
        |attempt, code, seconds| {
            let path = inside(&attempt.directory, "meta.json")?;
            let mut meta = read_json(&path)?;
            meta["exit"] = json!(code);
            meta["wall_seconds"] = json!(seconds);
            replace_json(&path, &meta)
        },
    )?;
    let args: Vec<_> = std::iter::once(options.task)
        .chain(options.run_id)
        .map(str::to_owned)
        .collect();
    output.push_str(&score_live_judges(root, &args)?);
    Ok(())
}

#[derive(serde::Deserialize)]
#[serde(deny_unknown_fields)]
struct ImpactAttempt {
    model: String,
    max_cost: f64,
    max_time: String,
    skills: Vec<String>,
    prompt: String,
}

fn impact_timeout(cap: &str) -> Result<Duration, String> {
    let (digits, factor) = cap
        .strip_suffix('s')
        .map(|n| (n, 1_u64))
        .or_else(|| cap.strip_suffix('m').map(|n| (n, 60)))
        .or_else(|| cap.strip_suffix('h').map(|n| (n, 3600)))
        .ok_or("require a positive time cap with s, m, or h units")?;
    let seconds = digits
        .parse::<u64>()
        .ok()
        .filter(|n| {
            *n > 0 && !digits.starts_with('0') && digits.bytes().all(|b| b.is_ascii_digit())
        })
        .and_then(|n| n.checked_mul(factor))
        .and_then(|n| n.checked_add(15))
        .ok_or("invalid impact time cap")?;
    Ok(Duration::from_secs(seconds))
}

pub(crate) fn impact_attempt(root: &Path, args: &[String]) -> Result<Value, String> {
    let [directory, consent] = args else {
        return Err("expected RUN_DIRECTORY --allow-model-runs and a launch packet on stdin".into());
    };
    if consent != "--allow-model-runs" {
        return Err("live impact attempts require --allow-model-runs".into());
    }
    let inputs: ImpactAttempt = serde_json::from_reader(std::io::stdin().lock())
        .map_err(|e| format!("invalid impact launch packet: {e}"))?;
    let timeout = impact_timeout(&inputs.max_time)?;
    if !inputs.max_cost.is_finite() || inputs.max_cost <= 0.0 {
        return Err("--max-cost must be a positive finite number".into());
    }
    let directory = inside(root, directory)?;
    let _lock = run_lock(&directory, "live-run.lock")?;
    for artifact in ["command.json", "events.jsonl", "stderr.txt", "sessions"] {
        if inside(&directory, artifact)?.exists() {
            return Err("impact attempt evidence already exists".into());
        }
    }
    let project = inside(&directory, "project")?;
    let skills = impact_skills(&inside(&project, ".omp/skills")?, &inputs.skills)?;
    let runtime = Runtime::prepare(&[&inputs.model], std::slice::from_ref(&project))?;
    let attempt = Attempt::new(
        &runtime,
        (inputs.max_cost, &inputs.max_time),
        ("impact attempt".into(), directory, project),
        &inputs.model,
        SkillArgs::Paths(&skills),
        &inputs.prompt,
    )?;
    write_runtime_config(&attempt.directory, &inputs.model)?;
    let command = dmb_core::json::to_pretty(&attempt.argv) + "\n";
    write_new(
        &inside(&attempt.directory, "command.json")?,
        local_text(&command).as_bytes(),
    )?;
    let mut exit = None;
    execute_batch(
        &runtime,
        std::slice::from_ref(&attempt),
        Some(timeout),
        &mut String::new(),
        |_, code, _| {
            exit = Some(code);
            Ok(())
        },
    )?;
    crate::outcome_events::impact_result(
        &attempt.directory,
        &attempt.workspace,
        &inputs.model,
        exit.ok_or("missing impact process exit")?,
    )
}

fn impact_skills(skills: &Path, names: &[String]) -> Result<Vec<PathBuf>, String> {
    let mut seen = BTreeSet::new();
    if names.is_empty() {
        return Err("incomplete skill snapshot".into());
    }
    names
        .iter()
        .map(|name| {
            if !slug(name) || !seen.insert(name) {
                return Err(format!("invalid impact skill: {name}"));
            }
            let skill = inside(skills, name)?;
            if !inside(&skill, "SKILL.md")?.is_file() {
                return Err(format!("missing impact skill: {name}"));
            }
            Ok(skill)
        })
        .collect()
}

#[derive(serde::Deserialize)]
#[serde(deny_unknown_fields)]
struct ImpactDelivery {
    repo: PathBuf,
    selection_digest: String,
    model: String,
    dry_run: bool,
    max_cost: f64,
    max_time: String,
    skills: Vec<String>,
    prompt: String,
}

pub(crate) fn impact_delivery(root: &Path, args: &[String]) -> Result<Value, String> {
    let (id, live_consent) = match args {
        [id] => (id, false),
        [id, consent] if consent == "--allow-model-runs" => (id, true),
        _ => return Err("expected DISPATCH_ID [--allow-model-runs] and a delivery packet on stdin".into()),
    };
    if !slug(id) {
        return Err("invalid impact dispatch ID".into());
    }
    let input: ImpactDelivery = serde_json::from_reader(std::io::stdin().lock())
        .map_err(|e| format!("invalid impact delivery packet: {e}"))?;
    if input.dry_run == live_consent {
        return Err("delivery mode does not match explicit model-run permission".into());
    }
    let directory = inside(root, &format!(".scratch/impact/dispatch/{id}"))?;
    let _lock = run_lock(&directory, "live-run.lock")?;
    let report_path = inside(&directory, "outcome.json")?;
    if report_path.exists() || inside(&directory, "delivery.json")?.exists() {
        return Err("impact delivery evidence already exists".into());
    }
    let selection = read_json(&inside(&directory, "selection.json")?)?;
    if selection["model"].as_str() != Some(input.model.as_str())
        || selection["dry_run"].as_bool() != Some(input.dry_run)
        || selection["accounting_cap"].as_f64() != Some(input.max_cost)
        || crate::review_score::digest(&selection) != input.selection_digest
    {
        return Err("delivery selection changed before dispatch".into());
    }
    let repo = input
        .repo
        .canonicalize()
        .map(|path| real_path(&path))
        .map_err(|e| format!("delivery repository: {e}"))?;
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let argv = impact_delivery_args(&directory, &repo, &input)?;
    let env = if input.dry_run {
        scrubbed_env(false)
    } else {
        Runtime::prepare(&[&input.model], std::slice::from_ref(&repo))?.env
    };
    write_runtime_config(&directory, &input.model)?;
    let mut cmd = new_command(&exe.to_string_lossy());
    cmd.args(argv)
        .current_dir(root)
        .stdout(new_file(&directory, "delivery.json")?);
    evaluator_env(&mut cmd, &directory, &env)?;
    let mut process = Running::spawn(cmd, "impact delivery")?;
    let exit = loop {
        if let Some(exit) = process.poll("impact delivery", Some(Duration::from_secs(1500)))? {
            break exit;
        }
        std::thread::sleep(Duration::from_millis(50));
    };
    let digest = dmb_core::crypto::sha256_file(&inside(&directory, "delivery.json")?)
        .map_err(|e| format!("hashing delivery evidence: {e}"))?;
    let outcome = json!({"exit": exit, "output": digest, "selection": input.selection_digest});
    write_new(
        &report_path,
        local_text(&(dmb_core::json::to_pretty(&outcome) + "\n")).as_bytes(),
    )?;
    Ok(json!(exit))
}

fn impact_delivery_args(
    directory: &Path,
    repo: &Path,
    input: &ImpactDelivery,
) -> Result<Vec<String>, String> {
    impact_timeout(&input.max_time)?;
    if !input.max_cost.is_finite() || input.max_cost <= 0.0 {
        return Err("--max-cost must be a positive finite number".into());
    }
    let skills = impact_skills(&inside(directory, "skills")?, &input.skills)?;
    let config = inside(directory, "runtime.yml")?;
    let mut command = vec![
        "run".into(),
        "--sandbox".into(),
        "worktree".into(),
        "--repo".into(),
        repo.to_string_lossy().into_owned(),
        "--harness".into(),
        "omp".into(),
        "--model".into(),
        input.model.clone(),
        "--force-gates".into(),
        "--max-attempts".into(),
        "1".into(),
        "--json".into(),
        "--extra-arg=--no-skills".into(),
    ];
    command.extend(
        skills
            .iter()
            .map(|path| format!("--extra-arg=--skill={}", path.display())),
    );
    command.extend([
        format!("--extra-arg=--config={}", config.display()),
        format!("--extra-arg=--max-time={}", input.max_time),
        format!("--extra-arg=--max-cost={}", json!(input.max_cost)),
    ]);
    if input.dry_run {
        command.push("--dry-run".into());
    }
    command.extend(["--".into(), input.prompt.clone()]);
    Ok(command)
}

pub(crate) fn command(root: &Path, sub: &str, args: &[String]) -> (u8, String, String) {
    let judge = sub == "outcome-judge";
    if args
        .iter()
        .any(|arg| matches!(arg.as_str(), "--help" | "-h"))
    {
        let selection = if judge {
            "[--judge-model MODEL --judge-model MODEL | --dry-run]"
        } else {
            "--model MODEL"
        };
        let help = format!("Usage: dmb verify-control {sub} [--root DIR] [--task TASK] [--run-id ID] {selection} [--max-cost USD] [--max-time DURATION]\n");
        return (0, help, String::new());
    }
    let mut output = String::new();
    let result = if judge && args.iter().any(|arg| arg == "--reparse") {
        crate::outcome_judge_scores::reparse_judges(root, args)
            .map(|report| output.push_str(&report))
    } else {
        Options::parse(args, judge).and_then(|options| {
            if judge {
                run_judges(root, &options, &mut output)
            } else {
                run_candidates(root, &options, &mut output)
            }
        })
    };
    match result {
        Ok(()) => (0, output, String::new()),
        Err(error) => (2, output, format!("error: {error}\n")),
    }
}
