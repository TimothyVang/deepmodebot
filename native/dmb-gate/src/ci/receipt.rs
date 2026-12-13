use super::*;
use serde::{Deserialize, Serialize};

const FILE: &str = ".scratch/dmb-ci-full.json";

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Receipt {
    version: u32,
    root: String,
    fingerprint: String,
    mode: String,
    success: bool,
}

pub(super) fn pre_merge(text: &str) -> Result<bool, String> {
    let yaml: serde_yaml::Value = serde_yaml::from_str(text).map_err(|error| format!("invalid CI YAML: {error}"))?;
    let Some(mapping) = yaml.as_mapping() else { return Err("CI workflow must be a mapping".into()); };
    let Some(on) = mapping.get(&serde_yaml::Value::String("on".into())) else { return Ok(false); };
    match on {
        serde_yaml::Value::String(event) => Ok(event == "pre-merge"),
        serde_yaml::Value::Sequence(events) => Ok(events.iter().any(|event| event.as_str() == Some("pre-merge"))),
        serde_yaml::Value::Mapping(events) => Ok(events.contains_key(&serde_yaml::Value::String("pre-merge".into()))),
        _ => Err("CI `on` must be an event, sequence or mapping".into()),
    }
}

pub(super) fn invalidate(root: &Path) -> Result<(), String> {
    match fs::remove_file(root.join(FILE)) {
        Ok(()) => Ok(()),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(()),
        Err(error) => Err(format!("cannot invalidate previous full CI receipt: {error}")),
    }
}

fn git(root: &Path, args: &[&str]) -> Result<Vec<u8>, String> {
    let output = Command::new("git").arg("-C").arg(root).args(args).output()
        .map_err(|error| format!("cannot inspect Git state: {error}"))?;
    if !output.status.success() {
        return Err(format!("cannot inspect Git state: {}", String::from_utf8_lossy(&output.stderr).trim()));
    }
    Ok(output.stdout)
}

pub(super) fn fingerprint(root: &Path, wf: &Workflow) -> Result<String, String> {
    let source = cache::source_digest(root).ok_or("cannot snapshot CI source inputs (unreadable file or symlink)")?;
    let mut payload = format!("full-ci-v1\0{}\0{source}\0{wf:?}\0", root.display()).into_bytes();
    let inside = Command::new("git").arg("-C").arg(root).args(["rev-parse", "--is-inside-work-tree"]).output()
        .map_err(|error| format!("cannot inspect Git state: {error}"))?;
    if inside.status.success() && inside.stdout.starts_with(b"true") {
        let head = Command::new("git").arg("-C").arg(root).args(["rev-parse", "--verify", "HEAD"]).output()
            .map_err(|error| format!("cannot inspect Git HEAD: {error}"))?;
        if head.status.success() { payload.extend_from_slice(&head.stdout); }
        else { payload.extend_from_slice(b"unborn"); }
        for args in [vec!["diff", "--binary", "--no-ext-diff", "--no-textconv"],
            vec!["diff", "--cached", "--binary", "--no-ext-diff", "--no-textconv"]] {
            payload.extend_from_slice(sha256_hex(&git(root, &args)?).as_bytes());
        }
    } else {
        if root.join(".git").exists() { return Err("cannot inspect repository Git state".into()); }
        payload.extend_from_slice(b"not-git");
    }
    let mut tools = BTreeMap::new();
    let executable = std::env::current_exe().map_err(|error| error.to_string())?;
    tools.insert(executable.clone(), cache::file_identity(&executable).ok_or("cannot fingerprint CI executable")?);
    let shell = if cfg!(windows) { "cmd" } else { "sh" };
    let mut tokens = vec![shell, "git"];
    for job in wf.jobs.values() {
        for step in &job.steps {
            for part in step.run.split([';', '&', '|', '\n']) {
                let mut words = part.split_whitespace();
                while let Some(word) = words.next() {
                    if word.ends_with('>') { words.next(); continue; }
                    if !word.contains('>') {
                        tokens.push(word.trim_matches(['\'', '"', '(', ')']));
                    }
                }
            }
        }
    }
    for token in tokens {
        if let Some(path) = cache::resolve_tool(root, token) {
            if !tools.contains_key(&path) {
                let identity = cache::file_identity(&path).ok_or_else(|| format!("cannot fingerprint CI tool {}", path.display()))?;
                tools.insert(path, identity);
            }
        }
    }
    payload.extend_from_slice(format!("{tools:?}").as_bytes());
    Ok(sha256_hex(&payload))
}

pub(super) fn record(root: &Path, wf: &Workflow, before: &str) -> Result<(), String> {
    let after = fingerprint(root, wf)?;
    if before != after { return Err("source, HEAD or CI inputs changed during full CI; rerun --full".into()); }
    let receipt = Receipt { version: 1, root: root.to_string_lossy().into_owned(), fingerprint: after,
        mode: "full".into(), success: true };
    let path = root.join(FILE);
    fs::create_dir_all(path.parent().expect("receipt has parent")).map_err(|error| error.to_string())?;
    let bytes = serde_json::to_vec(&receipt).map_err(|error| error.to_string())?;
    fs::write(path, bytes).map_err(|error| format!("cannot persist full CI receipt: {error}"))
}

pub fn require_full_for_merge(root: &Path) -> Result<(), String> {
    let root = dmb_core::paths::real_path(root);
    let file = root.join(".deepmodebot/ci.yml");
    let text = match fs::read_to_string(file) {
        Ok(text) => text,
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => return Ok(()),
        Err(error) => return Err(format!("cannot read pre-merge CI workflow: {error}")),
    };
    if !pre_merge(&text)? { return Ok(()); }
    let wf = parse_ci_yaml(&text);
    validate_workflow(&wf)?;
    topo_waves(&wf.jobs)?;
    let stale = "pre-merge requires successful unchanged full CI: dmb gate ci run --full --root <repo>";
    let bytes = fs::read(root.join(FILE)).map_err(|_| stale.to_owned())?;
    let receipt: Receipt = serde_json::from_slice(&bytes).map_err(|_| stale.to_owned())?;
    if receipt.version != 1 || !receipt.success || receipt.mode != "full"
        || receipt.root != root.to_string_lossy() || receipt.fingerprint != fingerprint(&root, &wf)? {
        invalidate(&root)?;
        return Err(stale.into());
    }
    Ok(())
}
