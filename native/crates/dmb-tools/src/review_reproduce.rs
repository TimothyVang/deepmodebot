use crate::review_score::{
    create_review_evidence, digest, exact_fields, parse_incremental_input, receipt_test_ids,
    reliability_receipt_binding, reproduction_status, validate_consumer_binding,
};
use dmb_core::crypto::sha256_hex;
use dmb_core::paths::{inside, norm_compare_key, real_path};
use dmb_core::process::{new_command, which};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::process::{ExitStatus, Stdio};
use std::time::{Duration, Instant};
use tokio::io::{AsyncRead, AsyncReadExt};

const USAGE: &str = "Usage: dmb verify-control review-reproduce RUN --repo DIR --plan FILE --approve-sha256 HASH [--timeout SECONDS] [--verifier FILE --verifier-approve-sha256 HASH] [--out FILE]\n";
const PLAN_FIELDS: &[&str] = &[
    "schema",
    "case_id",
    "finding_sha256",
    "base",
    "head",
    "commands",
];
const MAX_BYTES: usize = 16 * 1024 * 1024;
const MAX_FILES: usize = 10_000;
const STREAM_LIMIT: usize = 65_536;
const TIMEOUT: &str = "reproduction deadline exceeded";

struct Input {
    repo: PathBuf,
    receipt: Value,
    verifier: Option<Vec<u8>>,
    timeout: Duration,
    output: Option<String>,
}

fn read_bounded(path: &Path, limit: usize) -> Result<Vec<u8>, String> {
    let mut bytes = Vec::new();
    fs::File::open(path)
        .and_then(|file| file.take(limit as u64 + 1).read_to_end(&mut bytes))
        .map_err(|e| format!("{}: {e}", path.display()))?;
    if bytes.len() > limit {
        return Err(format!("{} exceeds its byte limit", path.display()));
    }
    Ok(bytes)
}

fn options(args: &[String]) -> Result<(&str, BTreeMap<&str, &str>), String> {
    let mut flags = BTreeMap::new();
    let mut run = None;
    let mut tail = args.iter().map(String::as_str);
    while let Some(arg) = tail.next() {
        if !arg.starts_with("--") {
            if run.replace(arg).is_some() {
                return Err(format!("unrecognized arguments: {arg}"));
            }
            continue;
        }
        let (flag, inline) = arg
            .split_once('=')
            .map_or((arg, None), |(flag, value)| (flag, Some(value)));
        if !matches!(
            flag,
            "--repo"
                | "--plan"
                | "--approve-sha256"
                | "--timeout"
                | "--verifier"
                | "--verifier-approve-sha256"
                | "--out"
        ) {
            return Err(format!("unrecognized arguments: {flag}"));
        }
        let value = inline
            .or_else(|| tail.next().filter(|value| !value.starts_with("--")))
            .ok_or_else(|| format!("{flag}: expected an argument"))?;
        flags.insert(flag, value);
    }
    Ok((run.ok_or("expected a review run file")?, flags))
}

fn authorize(root: &Path, args: &[String]) -> Result<Input, String> {
    let (run, flags) = options(args)?;
    let required = |key| {
        flags
            .get(key)
            .copied()
            .ok_or_else(|| format!("{key} is required"))
    };
    let timeout = flags
        .get("--timeout")
        .map_or(Ok(30.0), |v| v.parse::<f64>())
        .ok()
        .filter(|v| v.is_finite() && *v > 0.0)
        .and_then(|v| Duration::try_from_secs_f64(v).ok())
        .ok_or("timeout must be positive and finite")?;
    let repo = real_path(&root.join(required("--repo")?));
    let plan = load(root, required("--plan")?)?;
    let approval = required("--approve-sha256")?;
    let review = fs::read(root.join(run)).map_err(|e| format!("{run}: {e}"))?;
    let record = parse_incremental_input(&review)?;
    let mut receipt = approved_plan(&plan, approval, &record)?;
    let verifier = flags
        .get("--verifier")
        .map(|file| load(root, file))
        .transpose()?;
    receipt["verifier"] = verifier.unwrap_or(Value::Null);
    receipt["verifier_approval_sha256"] = json!(flags.get("--verifier-approve-sha256"));
    receipt["run_sha256"] = json!(sha256_hex(&review));
    let commands = plan["commands"]
        .as_array()
        .ok_or("invalid typed reproduction plan")?;
    validate_consumer_binding(&receipt, &receipt_test_ids(commands)?)?;
    let verifier = authorized_bytes(&repo, &receipt["verifier"])?;
    Ok(Input {
        repo,
        receipt,
        verifier,
        timeout,
        output: flags.get("--out").map(|s| (*s).into()),
    })
}

fn load(root: &Path, file: &str) -> Result<Value, String> {
    parse_incremental_input(&fs::read(root.join(file)).map_err(|e| format!("{file}: {e}"))?)
}

fn approved_plan(plan: &Value, approval: &str, record: &Value) -> Result<Value, String> {
    if digest(plan) != approval {
        return Err("operator approval must equal the canonical plan SHA-256".into());
    }
    let case = plan["case_id"].as_str().filter(|s| !s.trim().is_empty());
    if !exact_fields(plan, PLAN_FIELDS)
        || plan["schema"].as_u64() != Some(1)
        || !plan["commands"]
            .as_array()
            .is_some_and(|commands| (1..=100).contains(&commands.len()))
    {
        return Err("invalid typed reproduction plan".into());
    }
    let case = case.ok_or("invalid case identity")?;
    let count = record["results"]
        .as_array()
        .into_iter()
        .flatten()
        .filter(|row| row["case_id"] == case && row["status"] == "valid")
        .flat_map(|row| row["findings"].as_array().into_iter().flatten())
        .filter(|finding| {
            plan["finding_sha256"]
                .as_str()
                .is_some_and(|hash| digest(finding) == hash)
        })
        .take(2)
        .count();
    if count != 1 {
        return Err("plan must bind exactly one valid existing review finding".into());
    }
    reliability_receipt_binding(record, plan, case)?;
    let mut receipt = plan.clone();
    receipt["plan_sha256"] = json!(approval);
    receipt["base_outcomes"] = json!([]);
    receipt["head_outcomes"] = json!([]);
    receipt["status"] = json!("blocked");
    receipt["actionable"] = json!(false);
    receipt["blocker"] = Value::Null;
    Ok(receipt)
}

fn authorized_bytes(repo: &Path, verifier: &Value) -> Result<Option<Vec<u8>>, String> {
    if verifier.is_null() {
        return Ok(None);
    }
    let script = Path::new(
        verifier["script"]
            .as_str()
            .ok_or("missing authorized script")?,
    );
    if !script.is_absolute() || inside(&real_path(script), repo) {
        return Err("operator verifier must reside outside the reviewed repository".into());
    }
    let data = read_bounded(script, MAX_BYTES)?;
    if verifier["script_sha256"] != sha256_hex(&data) {
        return Err("operator verifier bytes differ from authorized digest".into());
    }
    Ok(Some(data))
}

async fn drain<R: AsyncRead + Unpin>(stream: R, limit: usize) -> Result<Vec<u8>, String> {
    let mut data = Vec::new();
    stream
        .take(limit as u64 + 1)
        .read_to_end(&mut data)
        .await
        .map_err(|e| e.to_string())?;
    if data.len() > limit {
        return Err(format!("probe exceeded {limit} byte output limit"));
    }
    Ok(data)
}

async fn observe(
    mut cmd: std::process::Command,
    deadline: Instant,
    limit: usize,
) -> Result<(ExitStatus, Vec<u8>), String> {
    if Instant::now() >= deadline {
        return Err(TIMEOUT.into());
    }
    cmd.stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    #[cfg(unix)]
    std::os::unix::process::CommandExt::process_group(&mut cmd, 0);
    #[cfg(windows)]
    let job = dmb_core::windows_job::JobGuard::new_kill_on_close().map_err(|e| e.to_string())?;
    let mut command = tokio::process::Command::from(cmd);
    let mut child = command
        .kill_on_drop(true)
        .spawn()
        .map_err(|e| e.to_string())?;
    #[cfg(any(unix, windows))]
    let pid = child.id().ok_or("missing child PID")?;
    #[cfg(windows)]
    if let Err(e) = job.assign_pid(pid) {
        if !matches!(child.try_wait(), Ok(Some(_))) {
            dmb_core::process::kill_process_tree(pid);
            let _ = child.kill().await;
            return Err(format!("cannot supervise evidence child: {e}"));
        }
    }
    let stdout = child.stdout.take().ok_or("missing stdout pipe")?;
    let stderr = child.stderr.take().ok_or("missing stderr pipe")?;
    let result = tokio::time::timeout_at(deadline.into(), async {
        let (stdout, _, status) =
            tokio::try_join!(drain(stdout, limit), drain(stderr, STREAM_LIMIT), async {
                child.wait().await.map_err(|e| e.to_string())
            })?;
        Ok((status, stdout))
    })
    .await
    .unwrap_or_else(|_| Err(TIMEOUT.into()));
    if result.is_err() {
        #[cfg(unix)]
        dmb_core::process::kill_process_tree(pid);
        #[cfg(windows)]
        job.terminate(124);
        let _ = child.kill().await;
    }
    result
}

async fn git(
    repo: &Path,
    args: &[&str],
    deadline: Instant,
    limit: usize,
) -> Result<Vec<u8>, String> {
    let null = if cfg!(windows) { "NUL" } else { "/dev/null" };
    let mut cmd = new_command("git");
    cmd.env_clear()
        .envs(std::env::vars_os().filter(|(key, _)| {
            !key.to_string_lossy()
                .to_ascii_uppercase()
                .starts_with("GIT_")
        }))
        .env("GIT_CONFIG_NOSYSTEM", "1")
        .env("GIT_CONFIG_GLOBAL", null)
        .env("GIT_TERMINAL_PROMPT", "0")
        .env("GIT_OPTIONAL_LOCKS", "0")
        .env("GIT_NO_REPLACE_OBJECTS", "1")
        .env("GIT_NO_LAZY_FETCH", "1")
        .env("GIT_ALLOW_PROTOCOL", "")
        .current_dir(repo)
        .args([
            "--no-pager",
            "-c",
            "core.fsmonitor=false",
            "-c",
            "core.untrackedCache=false",
            "-c",
        ])
        .arg(format!("core.hooksPath={null}"))
        .args(args);
    let (status, output) = observe(cmd, deadline, limit).await?;
    if !status.success() {
        return Err("Git object unavailable".into());
    }
    Ok(output)
}

async fn verify_commit(repo: &Path, oid: &str, deadline: Instant) -> Result<(), String> {
    let resolved = git(
        repo,
        &["rev-parse", "--verify", &format!("{oid}^{{commit}}")],
        deadline,
        256,
    )
    .await?;
    if std::str::from_utf8(&resolved)
        .map_err(|e| e.to_string())?
        .trim()
        != oid
    {
        return Err("revision must identify a commit, not a tag".into());
    }
    Ok(())
}

async fn snapshot(repo: &Path, oid: &str, tree: &Path, deadline: Instant) -> Result<(), String> {
    let bytes = git(
        repo,
        &["ls-tree", "-rz", "--full-tree", oid],
        deadline,
        MAX_BYTES,
    )
    .await?;
    let listing = std::str::from_utf8(&bytes).map_err(|e| e.to_string())?;
    let mut budget = MAX_BYTES;
    let mut paths = BTreeSet::new();
    for row in listing.split_terminator('\0') {
        let (meta, path) = row.split_once('\t').ok_or("invalid Git tree record")?;
        crate::review_score::portable_review_path(path)?;
        if paths.len() == MAX_FILES
            || !paths.insert(
                path.chars()
                    .flat_map(char::to_uppercase)
                    .flat_map(char::to_lowercase)
                    .collect::<String>(),
            )
        {
            return Err(format!(
                "case-colliding worktree path or file admission limit: {path}"
            ));
        }
        let fields = meta.split_ascii_whitespace().collect::<Vec<_>>();
        let [mode @ ("100644" | "100755"), "blob", blob] = fields.as_slice() else {
            return Err(format!(
                "unsupported symlink or submodule in isolated worktree: {path}"
            ));
        };
        let data = git(repo, &["cat-file", "blob", blob], deadline, budget).await?;
        budget -= data.len();
        let target = tree.join(path);
        fs::create_dir_all(target.parent().ok_or("missing snapshot file parent")?)
            .map_err(|e| e.to_string())?;
        use std::io::Write;
        let mut file = fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .open(&target)
            .map_err(|e| e.to_string())?;
        file.write_all(&data).map_err(|e| e.to_string())?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            file.set_permissions(fs::Permissions::from_mode(if *mode == "100755" {
                0o755
            } else {
                0o644
            }))
            .map_err(|e| e.to_string())?;
        }
        #[cfg(not(unix))]
        let _ = mode;
    }
    Ok(())
}

struct Temp(PathBuf);

impl Temp {
    fn create(parent: &Path, prefix: &str) -> Result<Self, String> {
        let dir = parent.join(format!("{prefix}-{}", uuid::Uuid::new_v4()));
        fs::create_dir(&dir).map_err(|e| e.to_string())?;
        Ok(Self(dir))
    }
}

impl Drop for Temp {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.0);
    }
}

fn tree_state(
    root: &Path,
    deadline: Instant,
) -> Result<BTreeMap<PathBuf, (fs::Permissions, Option<String>)>, String> {
    let mut rows = BTreeMap::new();
    let metadata = fs::symlink_metadata(root).map_err(|e| e.to_string())?;
    if !metadata.is_dir() || is_link(&metadata) {
        return Err("consumer verifier replaced the isolated snapshot".into());
    }
    rows.insert(root.to_owned(), (metadata.permissions(), None));
    let mut pending = vec![root.to_owned()];
    let mut budget = MAX_BYTES;
    while let Some(dir) = pending.pop() {
        for item in fs::read_dir(dir).map_err(|e| e.to_string())? {
            if Instant::now() >= deadline {
                return Err(TIMEOUT.into());
            }
            let path = item.map_err(|e| e.to_string())?.path();
            let meta = fs::symlink_metadata(&path).map_err(|e| e.to_string())?;
            if is_link(&meta) {
                return Err("consumer verifier mutated the isolated snapshot".into());
            }
            let content = if meta.is_dir() {
                pending.push(path.clone());
                None
            } else if meta.is_file() {
                let bytes = read_bounded(&path, budget)?;
                budget -= bytes.len();
                Some(sha256_hex(&bytes))
            } else {
                return Err("consumer verifier mutated the isolated snapshot".into());
            };
            rows.insert(path, (meta.permissions(), content));
        }
    }
    Ok(rows)
}

fn is_link(meta: &fs::Metadata) -> bool {
    #[cfg(windows)]
    {
        use std::os::windows::fs::MetadataExt;
        const FILE_ATTRIBUTE_REPARSE_POINT: u32 = 0x400;
        meta.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT != 0
    }
    #[cfg(not(windows))]
    meta.file_type().is_symlink()
}

fn subject_python(cwd: &Path) -> Result<std::process::Command, String> {
    let (path, launcher) = ["python3", "python", "py"]
        .into_iter()
        .filter_map(|name| {
            let path = which(name)?;
            if dmb_core::process::is_win_batch_script(&path) {
                return None;
            }
            #[cfg(windows)]
            if dmb_core::paths::app_execution_alias(&path).is_some() {
                return None;
            }
            Some((path, name == "py"))
        })
        .next()
        .ok_or("Python subject interpreter unavailable")?;
    let mut cmd = new_command(path.to_str().ok_or("non-UTF-8 Python executable")?);
    if launcher {
        cmd.arg("-3");
    }
    cmd.args(["-I", "-B"])
        .current_dir(cwd)
        .env_clear()
        .envs(
            ["SYSTEMROOT", "WINDIR", "PATH", "LANG", "LC_ALL"]
                .into_iter()
                .filter_map(|name| std::env::var_os(name).map(|value| (name, value))),
        )
        .envs(
            ["TMPDIR", "TMP", "TEMP", "HOME", "USERPROFILE"]
                .into_iter()
                .map(|name| (name, cwd)),
        );
    Ok(cmd)
}

fn json_utf8(bytes: &[u8]) -> Result<std::borrow::Cow<'_, str>, ()> {
    use std::borrow::Cow;
    let is_utf32 = bytes.get(..4).is_some_and(|prefix| {
        prefix == [0xff, 0xfe, 0, 0]
            || prefix == [0, 0, 0xfe, 0xff]
            || prefix[..3] == [0, 0, 0]
            || prefix[1..] == [0, 0, 0]
    });
    if is_utf32 {
        let le = bytes[0] != 0;
        let data = bytes
            .strip_prefix(&[0xff, 0xfe, 0, 0])
            .or_else(|| bytes.strip_prefix(&[0, 0, 0xfe, 0xff]))
            .unwrap_or(bytes);
        if data.len() % 4 != 0 {
            return Err(());
        }
        return data
            .chunks_exact(4)
            .map(|unit| {
                let unit: [u8; 4] = unit.try_into().map_err(|_| ())?;
                char::from_u32(if le {
                    u32::from_le_bytes(unit)
                } else {
                    u32::from_be_bytes(unit)
                })
                .ok_or(())
            })
            .collect::<Result<String, _>>()
            .map(Cow::Owned);
    }
    let utf16 = match bytes {
        [0xff, 0xfe, data @ ..] => Some((true, data)),
        [0xfe, 0xff, data @ ..] => Some((false, data)),
        [0, _, ..] => Some((false, bytes)),
        [_, 0, ..] => Some((true, bytes)),
        _ => None,
    };
    if let Some((le, data)) = utf16 {
        if data.len() % 2 != 0 {
            return Err(());
        }
        return char::decode_utf16(data.chunks_exact(2).map(|p| {
            if le {
                u16::from_le_bytes([p[0], p[1]])
            } else {
                u16::from_be_bytes([p[0], p[1]])
            }
        }))
        .collect::<Result<String, _>>()
        .map(Cow::Owned)
        .map_err(|_| ());
    }
    std::str::from_utf8(bytes.strip_prefix(&[0xef, 0xbb, 0xbf]).unwrap_or(bytes))
        .map(Cow::Borrowed)
        .map_err(|_| ())
}

fn json_equals(data: &[u8], command: &Value) -> bool {
    let Ok(text) = json_utf8(data) else {
        return false;
    };
    let Ok(parsed) = parse_incremental_input(text.as_bytes()) else {
        return false;
    };
    let pointer = command["pointer"].as_str().unwrap_or_default();
    parsed
        .pointer(pointer)
        .is_some_and(|value| digest(value) == digest(&command["expected"]))
}

async fn static_probe(tree: &Path, command: &Value, deadline: Instant) -> Result<bool, String> {
    let relative = command["path"].as_str().ok_or("missing probe path")?;
    let path = tree.join(relative);
    if !fs::symlink_metadata(&path).is_ok_and(|meta| meta.is_file()) {
        return Err(format!("required probe input is missing: {relative}"));
    }
    match command["type"].as_str() {
        Some("text_contains") => {
            let data = read_bounded(&path, MAX_BYTES)?;
            Ok(std::str::from_utf8(&data)
                .map_err(|e| e.to_string())?
                .contains(command["text"].as_str().ok_or("missing probe text")?))
        }
        Some("json_equals") => Ok(json_equals(&read_bounded(&path, MAX_BYTES)?, command)),
        Some("python_compiles") => {
            let tmp = Temp::create(tree.parent().ok_or("missing work directory")?, "syntax-tmp")?;
            let mut cmd = subject_python(&tmp.0)?;
            cmd.args(["-c", "from pathlib import Path\nimport sys\np = Path(sys.argv[1])\ntry:\n compile(p.read_bytes(), str(p), 'exec', dont_inherit=True)\nexcept (SyntaxError, ValueError, UnicodeError):\n sys.exit(3)"]).arg(path);
            match observe(cmd, deadline, STREAM_LIMIT).await?.0.code() {
                Some(0) => Ok(true),
                Some(3) => Ok(false),
                _ => Err("Python subject compilation could not be observed".into()),
            }
        }
        _ => Err("invalid static probe".into()),
    }
}

async fn consumer_probe(
    tree: &Path,
    script: &Path,
    verifier: &Value,
    deadline: Instant,
) -> Result<bool, String> {
    let hash = &verifier["script_sha256"];
    if hash != &json!(sha256_hex(&read_bounded(script, MAX_BYTES)?)) {
        return Err("authorized verifier bytes changed during execution".into());
    }
    let test_id = verifier["test_id"]
        .as_str()
        .ok_or("missing test identity")?;
    let before = tree_state(tree, deadline)?;
    let tmp = Temp::create(
        tree.parent().ok_or("missing work directory")?,
        "consumer-tmp",
    )?;
    let mut cmd = subject_python(&tmp.0)?;
    cmd.arg(script)
        .arg("--worktree")
        .arg(tree)
        .args(["--test-id", test_id]);
    let (status, output) = observe(cmd, deadline, STREAM_LIMIT).await?;
    if before != tree_state(tree, deadline)? {
        return Err("consumer verifier mutated the isolated snapshot".into());
    }
    if hash != &json!(sha256_hex(&read_bounded(script, MAX_BYTES)?)) {
        return Err("consumer verifier mutated its authorized executable".into());
    }
    if !status.success() {
        return Err(format!(
            "consumer verifier failed its result contract: {status}"
        ));
    }
    let result: Value = json_utf8(&output)
        .ok()
        .and_then(|text| serde_json::from_str(&text).ok())
        .ok_or("consumer verifier must return one JSON result")?;
    if !exact_fields(&result, &["schema", "test_id", "passed"])
        || (result["schema"].as_f64() != Some(1.0) && result["schema"] != true)
        || result["test_id"] != test_id
    {
        return Err("consumer verifier returned an invalid result contract".into());
    }
    result["passed"]
        .as_bool()
        .ok_or_else(|| "consumer verifier returned an invalid result contract".into())
}

fn work_directory(root: &Path) -> Result<PathBuf, String> {
    let parent = real_path(&root.join(".worktrees/review-evidence"));
    if !inside(&parent, root) || norm_compare_key(&parent) == norm_compare_key(root) {
        return Err("review evidence work directory must remain inside the checkout".into());
    }
    fs::create_dir_all(&parent).map_err(|e| e.to_string())?;
    Ok(parent)
}

async fn run_trials(parent: &Path, input: &mut Input, deadline: Instant) -> Result<(), String> {
    for side in ["base", "head"] {
        verify_commit(
            &input.repo,
            input.receipt[side].as_str().ok_or("invalid revision")?,
            deadline,
        )
        .await?;
    }
    let temp = Temp::create(parent, "reproduce")?;
    let script = temp.0.join("operator-verifier.py");
    if let Some(data) = &input.verifier {
        fs::write(&script, data).map_err(|e| e.to_string())?;
    }
    for (side, field) in [("base", "base_outcomes"), ("head", "head_outcomes")] {
        let tree = temp.0.join(side);
        fs::create_dir(&tree).map_err(|e| e.to_string())?;
        snapshot(
            &input.repo,
            input.receipt[side].as_str().ok_or("invalid revision")?,
            &tree,
            deadline,
        )
        .await?;
        for _ in 0..2 {
            let row = observe_trial(&tree, &script, &input.receipt, deadline).await?;
            input.receipt[field]
                .as_array_mut()
                .ok_or("expected trial outcomes")?
                .push(json!(row));
        }
    }
    Ok(())
}

async fn observe_trial(
    tree: &Path,
    script: &Path,
    receipt: &Value,
    deadline: Instant,
) -> Result<Vec<bool>, String> {
    let commands = receipt["commands"]
        .as_array()
        .ok_or("expected reproduction commands")?;
    let mut row = Vec::with_capacity(commands.len());
    for cmd in commands {
        if Instant::now() >= deadline {
            return Err(TIMEOUT.into());
        }
        row.push(if cmd["type"] == "consumer_verifier" {
            consumer_probe(tree, script, &receipt["verifier"], deadline).await?
        } else {
            static_probe(tree, cmd, deadline).await?
        });
    }
    if Instant::now() >= deadline {
        return Err(TIMEOUT.into());
    }
    Ok(row)
}

fn reproduce(root: &Path, args: &[String]) -> Result<Value, String> {
    let root = real_path(root);
    let mut input = authorize(&root, args)?;
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|e| e.to_string())?;
    let deadline = Instant::now()
        .checked_add(input.timeout)
        .ok_or("timeout exceeds the supported deadline")?;
    let parent = work_directory(&root)?;
    match runtime.block_on(run_trials(&parent, &mut input, deadline)) {
        Ok(()) => {
            let commands = input.receipt["commands"]
                .as_array()
                .ok_or("expected reproduction commands")?;
            let status =
                reproduction_status(&input.receipt, commands.len(), &receipt_test_ids(commands)?)?;
            input.receipt["status"] = json!(status);
            input.receipt["actionable"] = json!(status == "reproduced");
        }
        Err(error) => {
            input.receipt["blocker"] = json!({"kind": if error == TIMEOUT { "timeout" } else { "input_unavailable" },
                "message": error, "action": "supply pinned readable inputs or increase the explicit deadline"});
        }
    }
    input.receipt["receipt_sha256"] = json!(digest(&input.receipt));
    if let Some(output) = &input.output {
        create_review_evidence(&root, output, &input.receipt)?;
    }
    Ok(input.receipt)
}

pub(crate) fn command(root: &Path, args: &[String]) -> (u8, String, String) {
    if args
        .iter()
        .any(|arg| matches!(arg.as_str(), "--help" | "-h"))
    {
        return (0, USAGE.into(), String::new());
    }
    match reproduce(root, args) {
        Ok(result) => (
            u8::from(matches!(
                result["status"].as_str(),
                Some("blocked" | "inconclusive")
            )),
            dmb_core::json::to_pretty(&result) + "\n",
            String::new(),
        ),
        Err(error) => (2, String::new(), format!("error: {error}\n")),
    }
}
