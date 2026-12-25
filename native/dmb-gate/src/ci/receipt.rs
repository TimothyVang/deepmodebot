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

pub(super) fn invalidate(root: &Path) -> Result<(), String> {
    match fs::remove_file(root.join(FILE)) {
        Ok(()) => Ok(()),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(()),
        Err(error) => Err(format!("cannot invalidate previous full CI receipt: {error}")),
    }
}

pub(super) fn fingerprint(root: &Path, wf: &Workflow) -> Result<String, String> {
    let source = cache::source_digest(root).ok_or("cannot snapshot CI source inputs (unreadable file or symlink)")?;
    let mut payload = format!("full-ci-v3\0{}\0{source}\0{wf:?}\0", root.display()).into_bytes();
    let build_identity = super::build_pool::receipt_identity(root)?;
    payload.extend_from_slice(&(build_identity.len() as u64).to_le_bytes());
    payload.extend_from_slice(build_identity.as_bytes());
    let inside = dmb_core::process::new_command("git").arg("-C").arg(root).args(["rev-parse", "--is-inside-work-tree"]).output()
        .map_err(|error| format!("cannot inspect Git state: {error}"))?;
    // The source digest already covers every file's content, so HEAD and the index stay out:
    // committing the tree that passed keeps the receipt valid for merge.
    if inside.status.success() && inside.stdout.starts_with(b"true") {
        payload.extend_from_slice(b"git");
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

/// True when a successful full run already covers exactly this tree, tools and workflow.
pub(super) fn is_current(root: &Path, wf: &Workflow) -> bool {
    let Ok(bytes) = fs::read(root.join(FILE)) else { return false };
    let Ok(receipt) = serde_json::from_slice::<Receipt>(&bytes) else { return false };
    receipt.version == 1 && receipt.success && receipt.mode == "full"
        && receipt.root == root.to_string_lossy()
        && fingerprint(root, wf).is_ok_and(|digest| digest == receipt.fingerprint)
}

pub fn require_full_for_merge(root: &Path) -> Result<(), String> {
    let root = dmb_core::paths::real_path(root);
    let file = root.join(".deepmodebot/ci.yml");
    let text = fs::read_to_string(file).map_err(|error| format!(
        "merge requires .deepmodebot/ci.yml and a successful dmb gate ci run --full: {error}"
    ))?;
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
    match dmb_core::git::shipped_tree_mismatch(&root) {
        Some(reason) => Err(format!("pre-merge full CI receipt does not cover HEAD: {reason}")),
        None => Ok(()),
    }
}
