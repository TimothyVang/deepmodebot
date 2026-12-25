use crate::orchestrator::{self, RunInput};
use crate::sandbox;
use crate::store::{now_iso, GateVerdictRecord, Store};
use dmb_core::process::new_command;
use serde::{Deserialize, Serialize};
use serde_json::json;
use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::sync::{Arc, Mutex, RwLock};
use std::time::{Duration, Instant};
use uuid::Uuid;

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct CandidateSpec {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub label: String,
    #[serde(default)]
    pub harness: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct RunRequest {
    #[serde(default)]
    pub prompt: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub repo_root: String,
    #[serde(default)]
    pub force_code_gates: bool,
    #[serde(default)]
    pub candidates: Vec<CandidateSpec>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct CandidateResult {
    pub index: usize,
    pub label: String,
    pub harness: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
    pub thread_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub run_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub worktree: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub base_commit: String,
    pub status: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub answer: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub diff: String,
    pub diff_lines: usize,
    pub gates_passed: usize,
    pub gates_total: usize,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub verdicts: Vec<GateVerdictRecord>,
    pub duration_ms: i64,
    pub score: f64,
    #[serde(default)]
    pub acceptance_passed: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct MatchRecord {
    pub id: String,
    pub prompt: String,
    pub repo_root: String,
    pub status: String,
    pub winner_index: i32,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub merged_index: Option<usize>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub pre_run_checkpoint: Option<dmb_orchestrate::translator::GitCheckpointRecord>,
    pub candidates: Vec<CandidateResult>,
    pub created_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub finished_at: String,
}

pub const MAX_ARENA_CANDIDATES: usize = 8;
pub const MAX_CACHED_MATCHES: usize = 64;

pub struct Manager {
    pub store: Arc<Store>,
    pub orchestrator: Arc<orchestrator::Engine>,
    pub sandbox: Arc<sandbox::Manager>,
    matches: RwLock<HashMap<String, MatchRecord>>,
    repo_merge_locks: Mutex<HashMap<String, Arc<tokio::sync::Mutex<()>>>>,
}
impl Manager {
    pub fn new(
        store: Arc<Store>,
        orchestrator: Arc<orchestrator::Engine>,
        sandbox: Arc<sandbox::Manager>,
    ) -> Self {
        let m = Self {
            store,
            orchestrator,
            sandbox,
            matches: RwLock::new(HashMap::new()),
            repo_merge_locks: Mutex::new(HashMap::new()),
        };
        m.load_from_store();
        m
    }

    fn repo_merge_lock(&self, repo_root: &str) -> Arc<tokio::sync::Mutex<()>> {
        let key = dmb_core::paths::norm_compare_key(Path::new(repo_root));
        let mut map = self
            .repo_merge_locks
            .lock()
            .unwrap_or_else(|e| e.into_inner());
        map.entry(key)
            .or_insert_with(|| Arc::new(tokio::sync::Mutex::new(())))
            .clone()
    }

    fn prune_matches_locked(map: &mut HashMap<String, MatchRecord>) {
        while map.len() > MAX_CACHED_MATCHES {
            let evict_id = map
                .iter()
                .min_by(|(id_a, a), (id_b, b)| {
                    (a.status == "running", a.created_at.as_str(), id_a.as_str())
                        .cmp(&(b.status == "running", b.created_at.as_str(), id_b.as_str()))
                })
                .map(|(id, _)| id.clone());
            if let Some(id) = evict_id {
                map.remove(&id);
            } else {
                break;
            }
        }
    }

    fn load_from_store(&self) {
        let mut map = self.matches.write().unwrap_or_else(|e| e.into_inner());
        if let Ok(Some(val)) = self.store.get_store_item("arena", "index") {
            if let Ok(list) = serde_json::from_value::<Vec<MatchRecord>>(val) {
                for rec in list {
                    if !rec.id.is_empty() {
                        map.insert(rec.id.clone(), rec);
                    }
                }
            }
        }
        if let Ok(rows) = self.store.list_store_items("arena_match") {
            for row in rows {
                if let Ok(rec) = serde_json::from_value::<MatchRecord>(row.value) {
                    if !rec.id.is_empty() {
                        map.insert(rec.id.clone(), rec);
                    }
                }
            }
        }
        Self::prune_matches_locked(&mut map);
    }

    fn persist_match(&self, id: &str) {
        let cp = self.matches.read().unwrap_or_else(|e| e.into_inner()).get(id).cloned();
        if let Some(rec) = cp {
            if let Ok(val) = serde_json::to_value(&rec) {
                let _ = self.store.put_store_item("arena_match", &rec.id, &val);
            }
        }
    }

    pub fn list(&self) -> Vec<MatchRecord> {
        let mut out: Vec<MatchRecord> = self.matches.read().unwrap_or_else(|e| e.into_inner()).values().cloned().collect();
        out.sort_by(|a, b| b.created_at.cmp(&a.created_at));
        out
    }

    pub fn get(&self, id: &str) -> Option<MatchRecord> {
        if let Some(rec) = self
            .matches
            .read()
            .unwrap_or_else(|e| e.into_inner())
            .get(id)
            .cloned()
        {
            return Some(rec);
        }
        self.store
            .get_store_item("arena_match", id)
            .ok()
            .flatten()
            .and_then(|val| serde_json::from_value::<MatchRecord>(val).ok())
    }

    fn validate_match(&self, req: &RunRequest) -> Result<(String, String, Vec<String>), String> {
        if req.prompt.trim().is_empty() {
            return Err("prompt is required".to_string());
        }
        if req.candidates.is_empty() {
            return Err("at least one candidate is required".to_string());
        }
        if req.candidates.len() > MAX_ARENA_CANDIDATES {
            return Err(format!(
                "too many candidates ({}); maximum is {MAX_ARENA_CANDIDATES}",
                req.candidates.len()
            ));
        }
        let mut repo_root = req.repo_root.trim().to_string();
        if repo_root.is_empty() {
            repo_root = self.orchestrator.cfg.read().unwrap_or_else(|e| e.into_inner()).repo_root.clone();
        }
        if repo_root.is_empty() || repo_root.starts_with('-') {
            return Err("a valid repository is required for arena".to_string());
        }
        let root = std::fs::canonicalize(&repo_root).map_err(|e| format!("repository: {e}"))?;
        let configured_root = self.orchestrator.cfg.read().unwrap_or_else(|e| e.into_inner()).repo_root.clone();
        let configured_root = std::fs::canonicalize(configured_root).map_err(|e| format!("configured repository: {e}"))?;
        if root != configured_root {
            return Err("arena repository must match the configured repository".to_string());
        }
        let configured = std::env::var("DMB_ARENA_ACCEPTANCE_JSON")
            .map_err(|_| "DMB_ARENA_ACCEPTANCE_JSON must configure an independent acceptance command")?;
        let acceptance: Vec<String> = serde_json::from_str(&configured)
            .map_err(|e| format!("invalid DMB_ARENA_ACCEPTANCE_JSON: {e}"))?;
        verifier_identity(&root, &acceptance)?;
        let base = sandbox::git_head(&repo_root);
        if base.is_empty() {
            return Err("repository must have a committed base".to_string());
        }
        Ok((repo_root, base, acceptance))
    }

    pub fn start_match(self: &Arc<Self>, req: RunRequest) -> Result<MatchRecord, String> {
        let (repo_root, base, acceptance) = self.validate_match(&req)?;
        let mut candidates = Vec::with_capacity(req.candidates.len());
        for (i, c) in req.candidates.iter().enumerate() {
            let lbl = if !c.label.is_empty() {
                c.label.clone()
            } else if !c.model.is_empty() {
                format!("{} / {}", c.harness, c.model)
            } else {
                c.harness.clone()
            };
            candidates.push(CandidateResult {
                index: i,
                label: lbl,
                harness: c.harness.clone(),
                model: c.model.clone(),
                status: "running".to_string(),
                ..Default::default()
            });
        }

        let match_uuid = Uuid::new_v4().to_string();
        let repo_path = Path::new(&repo_root);
        let is_git_repo = std::process::Command::new("git")
            .args(["rev-parse", "--is-inside-work-tree"])
            .current_dir(repo_path)
            .output()
            .is_ok_and(|o| o.status.success());
        let pre_run_checkpoint = if is_git_repo {
            let cp = dmb_orchestrate::translator::create_pre_parallel_git_checkpoint(
                repo_path,
                &format!("arena-{}", &match_uuid[..8]),
            )
            .map_err(|e| format!("pre-parallel git checkpoint failed (aborting parallel launch): {e}"))?;
            let _ = self.store.record_git_checkpoint(&cp, &match_uuid);
            Some(cp)
        } else {
            None
        };

        let match_rec = MatchRecord {
            id: match_uuid,
            prompt: req.prompt.clone(),
            repo_root: repo_root.clone(),
            status: "running".to_string(),
            winner_index: -1,
            merged_index: None,
            pre_run_checkpoint,
            candidates,
            created_at: now_iso(),
            finished_at: String::new(),
        };
        let match_id = match_rec.id.clone();
        {
            let mut map = self.matches.write().unwrap_or_else(|e| e.into_inner());
            map.insert(match_id.clone(), match_rec.clone());
            Self::prune_matches_locked(&mut map);
        }
        self.persist_match(&match_id);

        let mgr = self.clone();
        tokio::spawn(async move {
            mgr.execute_match(match_id, repo_root, base, acceptance, req).await;
        });

        Ok(match_rec)
    }

    async fn execute_match(self: Arc<Self>, match_id: String, repo_root: String, base: String, acceptance: Vec<String>, req: RunRequest) {
        let acceptance = Arc::new(acceptance);
        let verifier = verifier_identity(Path::new(&repo_root), &acceptance).ok().map(Arc::new);
        let semaphore = Arc::new(tokio::sync::Semaphore::new(4));
        let mut handles = Vec::with_capacity(req.candidates.len());
        for (idx, spec) in req.candidates.into_iter().enumerate() {
            let mgr = self.clone();
            let mid = match_id.clone();
            let repo = repo_root.clone();
            let prompt = req.prompt.clone();
            let force = req.force_code_gates;
            let base = base.clone();
            let acceptance = acceptance.clone();
            let verifier = verifier.clone();
            let semaphore = semaphore.clone();
            handles.push(tokio::spawn(async move {
                let _permit = match semaphore.acquire().await {
                    Ok(p) => p,
                    Err(_) => return,
                };
                let start = Instant::now();
                let meta = json!({"arena_match_id": mid, "candidate_index": idx});
                let tier = if repo.is_empty() { "none" } else { "worktree" };
                let th = match tokio::time::timeout(Duration::from_secs(30), mgr
                    .orchestrator
                    .create_thread("deepmode-arena", &spec.harness, &spec.model, &repo, tier, meta))
                    .await
                    .unwrap_or_else(|_| Err("worktree creation timed out".to_string()))
                {
                    Ok(t) => t,
                    Err(e) => {
                        mgr.update_candidate(&mid, idx, |cr| {
                            cr.status = "error".to_string();
                            cr.error = e.clone();
                            cr.duration_ms = start.elapsed().as_millis() as i64;
                        });
                        return;
                    }
                };
                mgr.update_candidate(&mid, idx, |cr| {
                    cr.thread_id = th.thread_id.clone();
                    cr.worktree = th.worktree_path.clone();
                    cr.base_commit = th.base_commit.clone();
                });

                if base.is_empty() || th.base_commit != base || th.worktree_path.is_empty()
                    || th.worktree_path == repo || sandbox::git_head(&th.worktree_path) != base {
                    mgr.update_candidate(&mid, idx, |cr| {
                        cr.status = "error".to_string();
                        cr.error = "candidate is not isolated at the shared base".to_string();
                    });
                    return;
                }
                let run_res = mgr
                    .orchestrator
                    .execute_run(
                        &th.thread_id,
                        RunInput {
                            prompt,
                            harness: spec.harness,
                            model: spec.model,
                            force_code_gates: force,
                            max_attempts: 1,
                            timeout_seconds: 300,
                            skip_checkpoint: true,
                            ..Default::default()
                        },
                    )
                    .await;
                let verdicts = mgr
                    .store
                    .list_gate_verdicts(&th.thread_id, 50)
                    .unwrap_or_default();
                let diff = candidate_patch(&th.worktree_path, &th.base_commit).await.unwrap_or_default();
                let passed = verdicts.iter().filter(|v| v.ok).count();
                let verified = accept_candidate(
                    &th.worktree_path, &base, &diff,
                    run_res.as_ref().map(|r| r.status == "success").unwrap_or(false),
                    &acceptance, verifier.as_deref().map(Vec::as_slice),
                ).await;

                mgr.update_candidate(&mid, idx, |cr| {
                    cr.duration_ms = start.elapsed().as_millis() as i64;
                    if !diff.trim().is_empty() {
                        cr.diff_lines = diff.trim().lines().count();
                    }
                    cr.diff = diff.clone();
                    cr.gates_total = verdicts.len();
                    cr.gates_passed = passed;
                    cr.verdicts = verdicts.clone();
                    match &run_res {
                        Ok(run) => {
                            cr.run_id = run.id.clone();
                            cr.answer = run
                                .outputs
                                .get("answer")
                                .and_then(|v| v.as_str())
                                .unwrap_or("")
                                .to_string();
                            cr.status = run.status.clone();
                            cr.error = run.error.clone();
                        }
                        Err(e) => {
                            cr.status = "error".to_string();
                            cr.error = e.clone();
                        }
                    }
                    cr.acceptance_passed = verified;
                    if !verified {
                        cr.status = "error".to_string();
                        if cr.error.is_empty() {
                            cr.error = "independent acceptance failed or candidate changed".to_string();
                        }
                    }
                    cr.score = score_candidate(cr);
                });
            }));
        }

        for (idx, h) in handles.into_iter().enumerate() {
            if let Err(e) = h.await {
                self.update_candidate(&match_id, idx, |cr| {
                    cr.status = "error".to_string();
                    cr.error = format!("candidate task failed: {e}");
                });
            }
        }

        {
            let mut map = self.matches.write().unwrap_or_else(|e| e.into_inner());
            if let Some(m) = map.get_mut(&match_id) {
                let mut best_idx: i32 = -1;
                let mut best_score = -1.0f64;
                for (i, c) in m.candidates.iter().enumerate() {
                    if c.acceptance_passed && c.score > best_score {
                        best_score = c.score;
                        best_idx = i as i32;
                    }
                }
                m.winner_index = best_idx;
                m.status = if best_idx < 0 { "error" } else { "completed" }.to_string();
                m.finished_at = now_iso();
            }
        }
        self.persist_match(&match_id);
    }

    fn update_candidate<F>(&self, match_id: &str, idx: usize, f: F)
    where
        F: FnOnce(&mut CandidateResult),
    {
        {
            let mut map = self.matches.write().unwrap_or_else(|e| e.into_inner());
            if let Some(m) = map.get_mut(match_id) {
                if let Some(cr) = m.candidates.get_mut(idx) {
                    f(cr);
                }
            }
        }
        self.persist_match(match_id);
    }

    pub async fn merge_winner(
        &self,
        match_id: &str,
        candidate_index: usize,
    ) -> Result<String, String> {
        let initial = self
            .get(match_id)
            .ok_or_else(|| format!("arena match \"{match_id}\" not found"))?;
        if initial.repo_root.is_empty() || initial.repo_root.starts_with('-') {
            return Err("match has no valid target repo_root".to_string());
        }
        let repo_lock = self.repo_merge_lock(&initial.repo_root);
        let _merge_guard = repo_lock.lock().await;

        // Re-read match record under per-repo merge lock to prevent TOCTOU double-merge races.
        let match_rec = self
            .get(match_id)
            .ok_or_else(|| format!("arena match \"{match_id}\" not found"))?;
        if let Some(prev) = match_rec.merged_index {
            return Err(format!(
                "arena match \"{match_id}\" already merged (candidate #{prev})"
            ));
        }
        if match_rec.status == "merged" {
            return Err(format!("arena match \"{match_id}\" already merged"));
        }
        let (cand, diff) = verified_merge_candidate(&match_rec, candidate_index).await?;
        if diff.trim().is_empty() {
            return Ok("Candidate produced no file diff to merge.".to_string());
        }

        struct TempPatchGuard(PathBuf);
        impl Drop for TempPatchGuard {
            fn drop(&mut self) {
                let _ = std::fs::remove_file(&self.0);
            }
        }

        let patch_path = std::env::temp_dir().join(format!(
            "dmb-arena-merge-{}.patch",
            Uuid::new_v4()
        ));
        tokio::fs::write(&patch_path, diff.as_bytes())
            .await
            .map_err(|e| format!("write temp patch file: {e}"))?;
        let _patch_guard = TempPatchGuard(patch_path.clone());
        let patch_arg = patch_path.to_string_lossy().to_string();

        // Fail-closed dry-run check before applying (patch file avoids OS stdin/stderr pipe deadlocks).
        let mut chk_cmd = tokio::process::Command::from(new_command("git"));
        chk_cmd
            .kill_on_drop(true)
            .args(["-C", &match_rec.repo_root, "apply", "--check", &patch_arg])
            .stdin(Stdio::null());
        let chk_out = tokio::time::timeout(Duration::from_secs(60), chk_cmd.output())
            .await
            .map_err(|_| "git apply --check timed out after 60s".to_string())?
            .map_err(|e| format!("run git apply --check: {e}"))?;
        if !chk_out.status.success() {
            return Err(format!(
                "git apply --check failed (refusing dirty merge): {}",
                String::from_utf8_lossy(&chk_out.stderr).trim()
            ));
        }

        let mut apply_cmd = tokio::process::Command::from(new_command("git"));
        apply_cmd
            .kill_on_drop(true)
            .args(["-C", &match_rec.repo_root, "apply", &patch_arg])
            .stdin(Stdio::null());
        let apply_out = tokio::time::timeout(Duration::from_secs(60), apply_cmd.output())
            .await
            .map_err(|_| "git apply timed out after 60s".to_string())?
            .map_err(|e| format!("run git apply: {e}"))?;
        if !apply_out.status.success() {
            return Err(format!(
                "git apply failed: {}",
                String::from_utf8_lossy(&apply_out.stderr).trim()
            ));
        }

        {
            let mut map = self.matches.write().unwrap_or_else(|e| e.into_inner());
            if let Some(live) = map.get_mut(match_id) {
                live.merged_index = Some(candidate_index);
                live.status = "merged".to_string();
            }
        }
        self.persist_match(match_id);
        Ok(format!(
            "Merged candidate #{candidate_index} ({}) into {} ({} diff lines)",
            cand.label, match_rec.repo_root, cand.diff_lines
        ))
    }
}

async fn git_output_with_index(root: &str, args: &[&str], index: Option<&Path>) -> Result<Vec<u8>, String> {
    let mut cmd = tokio::process::Command::from(new_command("git"));
    cmd.kill_on_drop(true).args(["-C", root]).args(args).stdin(Stdio::null());
    if let Some(index) = index {
        cmd.env("GIT_INDEX_FILE", index);
    }
    let out = tokio::time::timeout(Duration::from_secs(10), cmd.output()).await
        .map_err(|_| "git timed out".to_string())?
        .map_err(|e| format!("git: {e}"))?;
    if !out.status.success() {
        return Err(format!("git failed: {}", String::from_utf8_lossy(&out.stderr)));
    }
    Ok(out.stdout)
}

async fn git_output(root: &str, args: &[&str]) -> Result<Vec<u8>, String> {
    git_output_with_index(root, args, None).await
}

async fn git_clean(root: &str) -> Result<bool, String> {
    Ok(git_output(root, &["status", "--porcelain", "--untracked-files=all"]).await?.is_empty())
}

async fn candidate_patch(root: &str, base: &str) -> Result<String, String> {
    let scratch_name = format!(".dmb-arena-index-{}", Uuid::new_v4());
    let scratch = Path::new(root).join(&scratch_name);
    std::fs::create_dir(&scratch).map_err(|e| format!("create temporary index directory: {e}"))?;
    struct Scratch(PathBuf);
    impl Drop for Scratch {
        fn drop(&mut self) { let _ = std::fs::remove_dir_all(&self.0); }
    }
    let _scratch = Scratch(scratch.clone());
    let index = dmb_core::paths::real_path(&scratch).join("index");
    git_output_with_index(root, &["read-tree", base], Some(&index)).await?;
    let exclude = format!(":(exclude){scratch_name}");
    git_output_with_index(root, &["add", "-A", "--", ".", &exclude], Some(&index)).await?;
    let patch = git_output_with_index(
        root, &["diff", "--cached", "--binary", "--no-ext-diff", "--no-textconv", base, "--"],
        Some(&index),
    ).await?;
    String::from_utf8(patch).map_err(|e| format!("candidate patch is not UTF-8: {e}"))
}

async fn verified_merge_candidate(
    record: &MatchRecord,
    index: usize,
) -> Result<(CandidateResult, String), String> {
    let candidate = record.candidates.get(index)
        .ok_or_else(|| format!("invalid candidate index {index}"))?;
    if record.status != "completed" || record.winner_index != index as i32
        || !candidate.acceptance_passed || candidate.base_commit.is_empty()
        || sandbox::git_head(&record.repo_root) != candidate.base_commit
        || sandbox::git_head(&candidate.worktree) != candidate.base_commit {
        return Err("candidate is not the verified winner at the target base".to_string());
    }
    if !git_clean(&record.repo_root).await? {
        return Err("target repository must be clean".to_string());
    }
    let diff = candidate_patch(&candidate.worktree, &candidate.base_commit).await?;
    if diff != candidate.diff {
        return Err("candidate changed after acceptance".to_string());
    }
    Ok((candidate.clone(), diff))
}

fn verifier_identity(repo: &Path, command: &[String]) -> Result<Vec<u8>, String> {
    let root = std::fs::canonicalize(repo).map_err(|e| e.to_string())?;
    if !(1..=2).contains(&command.len()) {
        return Err("configure a standalone verifier or an interpreter and an external script".into());
    }
    let mut hashes = Vec::new();
    for file in command {
        let path = std::fs::canonicalize(file).map_err(|e| format!("acceptance file: {e}"))?;
        if !Path::new(file).is_absolute() || path.starts_with(&root) || !path.is_file() {
            return Err("acceptance files must be absolute paths outside the repository".into());
        }
        hashes.extend(dmb_core::crypto::sha256_file(&path).map_err(|e| e.to_string())?.as_bytes());
    }
    Ok(hashes)
}

struct CleanTrial(PathBuf);

impl Drop for CleanTrial {
    fn drop(&mut self) { let _ = std::fs::remove_dir_all(&self.0); }
}

impl CleanTrial {
    async fn materialize(root: &str, base: &str, diff: &str) -> Result<Self, String> {
        let path = std::env::temp_dir().join(format!("dmb-verify-{}", Uuid::new_v4()));
        std::fs::create_dir(&path).map_err(|e| e.to_string())?;
        let trial = Self(path);
        let dest = trial.0.to_str().ok_or("invalid verification path")?;
        git_output(root, &["clone", "--quiet", "--shared", "--no-checkout", "--", ".", dest]).await?;
        git_output(dest, &["checkout", "--quiet", "--detach", base]).await?;
        if !diff.is_empty() {
            let patch = trial.0.join(".git").join("candidate.patch");
            std::fs::write(&patch, diff).map_err(|e| e.to_string())?;
            git_output(dest, &["apply", "--binary", "--", ".git/candidate.patch"]).await?;
            std::fs::remove_file(patch).map_err(|e| e.to_string())?;
        }
        if candidate_patch(dest, base).await? != diff {
            return Err("clean replay does not match the candidate patch".into());
        }
        Ok(trial)
    }
}

async fn accept_candidate(
    root: &str,
    base: &str,
    diff: &str,
    run_succeeded: bool,
    command: &[String],
    verifier: Option<&[u8]>,
) -> bool {
    if !run_succeeded || diff.trim().is_empty() {
        return false;
    }
    match verifier {
        Some(bytes) => verify_candidate(root, base, diff, command, bytes, Duration::from_secs(60)).await.is_ok(),
        None => false,
    }
}

async fn verify_candidate(root: &str, base: &str, diff: &str, command: &[String], verifier: &[u8], timeout: Duration) -> Result<(), String> {
    if sandbox::git_head(root) != base || candidate_patch(root, base).await? != diff {
        return Err("candidate changed before acceptance".to_string());
    }
    let trial = CleanTrial::materialize(root, base, diff).await?;
    if verifier_identity(Path::new(root), command)? != verifier {
        return Err("independent verifier changed before execution".into());
    }
    let mut cmd = tokio::process::Command::new(&command[0]);
    #[cfg(unix)]
    cmd.process_group(0);
    #[cfg(windows)]
    cmd.creation_flags(dmb_core::process::CREATE_NO_WINDOW);
    cmd.kill_on_drop(true).args(&command[1..]).current_dir(&trial.0)
        .stdin(Stdio::null()).stdout(Stdio::null()).stderr(Stdio::null());
    let mut child = cmd.spawn().map_err(|e| format!("acceptance: {e}"))?;
    struct Tree(Option<u32>);
    impl Drop for Tree {
        fn drop(&mut self) {
            if let Some(pid) = self.0 { dmb_core::process::kill_process_tree(pid); }
        }
    }
    let _tree = Tree(child.id());
    let job = dmb_core::windows_job::JobGuard::new_kill_on_close().map_err(|e| e.to_string())?;
    if let Some(pid) = child.id() {
        job.assign_pid(pid).map_err(|e| e.to_string())?;
    }
    let status = tokio::time::timeout(timeout, child.wait()).await
        .map_err(|_| "acceptance timed out".to_string())?
        .map_err(|e| format!("acceptance: {e}"))?;
    if !status.success() || verifier_identity(Path::new(root), command)? != verifier
        || candidate_patch(trial.0.to_str().ok_or("invalid verification path")?, base).await? != diff
        || sandbox::git_head(root) != base || candidate_patch(root, base).await? != diff {
        return Err("acceptance failed or candidate changed during acceptance".to_string());
    }
    Ok(())
}

pub fn score_candidate(cr: &CandidateResult) -> f64 {
    if !cr.acceptance_passed || cr.status != "success" {
        return 0.0;
    }
    1.0 / (1.0 + cr.duration_ms.max(0) as f64)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Generous on purpose: a slow machine must not turn an acceptance into a timeout, or pass a
    /// rejection that never ran.
    const ACCEPTANCE_LIMIT: Duration = Duration::from_secs(120);

    #[tokio::test]
    async fn autonomy_arena_rejects_unverified_and_mutated_candidates() {
        let dir = std::env::temp_dir().join(format!("dmb-arena-test-{}", Uuid::new_v4()));
        let repo = dir.join("repo");
        let worktree = dir.join("candidate");
        std::fs::create_dir_all(&repo).unwrap();
        let git = dmb_core::process::which("git").unwrap();
        let run = |args: &[&str]| {
            let out = std::process::Command::new(&git).args(args).current_dir(&repo).output().unwrap();
            assert!(out.status.success(), "{}", String::from_utf8_lossy(&out.stderr));
        };
        run(&["init", "-q"]);
        std::fs::write(repo.join("file.txt"), "base\n").unwrap();
        run(&["add", "file.txt"]);
        run(&["-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "-qm", "base"]);
        let base = sandbox::git_head(repo.to_str().unwrap());
        run(&["worktree", "add", "--detach", worktree.to_str().unwrap(), &base]);
        std::fs::write(worktree.join("file.txt"), "candidate\n").unwrap();
        let root = worktree.to_str().unwrap();
        let diff = candidate_patch(root, &base).await.unwrap();
        let script = dir.join("verify.py");
        std::fs::write(&script, "from pathlib import Path\nassert Path('file.txt').read_text() == 'candidate\\n'\nassert not Path('ignored').exists()\n").unwrap();
        let python = dmb_core::process::which(if cfg!(windows) { "py" } else { "python3" }).unwrap();
        let command = vec![python.to_string_lossy().to_string(), script.to_string_lossy().to_string()];
        assert!(verifier_identity(&repo, &[command[0].clone(), "verify.py".into()]).is_err());
        assert!(verifier_identity(&repo, &[command[0].clone(), repo.join("file.txt").to_string_lossy().into_owned()]).is_err());
        let verifier = verifier_identity(&repo, &command).unwrap();
        std::fs::write(worktree.join("ignored"), "candidate-only").unwrap();
        std::fs::write(repo.join(".git/info/exclude"), "ignored\n").unwrap();
        assert!(verify_candidate(root, &base, &diff, &command, &verifier, ACCEPTANCE_LIMIT).await.is_ok());
        let original = std::fs::read(&script).unwrap();
        std::fs::write(&script, "raise SystemExit(1)").unwrap();
        let reject = verifier_identity(&repo, &command).unwrap();
        assert!(verify_candidate(root, &base, &diff, &command, &reject, ACCEPTANCE_LIMIT).await.is_err());
        std::fs::write(&script, &original).unwrap();
        assert!(verify_candidate(root, &base, &diff, &command, &reject, ACCEPTANCE_LIMIT).await.is_err());
        std::fs::write(worktree.join("file.txt"), "tampered\n").unwrap();
        assert!(verify_candidate(root, &base, &diff, &command, &verifier, ACCEPTANCE_LIMIT).await.is_err());
        std::fs::write(worktree.join("file.txt"), "candidate\n").unwrap();
        std::fs::write(worktree.join("untracked.txt"), "new file").unwrap();
        assert!(verify_candidate(root, &base, &diff, &command, &verifier, ACCEPTANCE_LIMIT).await.is_err());
        let with_new_file = candidate_patch(root, &base).await.unwrap();
        assert!(verify_candidate(root, &base, &with_new_file, &command, &verifier, ACCEPTANCE_LIMIT).await.is_ok());
        assert!(with_new_file.contains("untracked.txt"));
        let status = String::from_utf8(git_output(root, &["status", "--porcelain"]).await.unwrap()).unwrap();
        assert!(status.lines().any(|line| line == "?? untracked.txt"));
        assert!(git_output(root, &["diff", "--cached", "--name-only"]).await.unwrap().is_empty());
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[cfg(unix)]
    #[tokio::test]
    async fn autonomy_arena_acceptance_deadline_terminates_process() {
        use std::os::unix::fs::PermissionsExt;
        let dir = std::env::temp_dir().join(format!("dmb-arena-timeout-{}", Uuid::new_v4()));
        std::fs::create_dir_all(&dir).unwrap();
        let git = dmb_core::process::which("git").unwrap();
        let run = |args: &[&str]| {
            assert!(std::process::Command::new(&git).args(args).current_dir(&dir).status().unwrap().success());
        };
        run(&["init", "-q"]);
        std::fs::write(dir.join("file"), "base").unwrap();
        run(&["add", "file"]);
        run(&["-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "-qm", "base"]);
        let base = sandbox::git_head(dir.to_str().unwrap());
        let script = dir.with_extension("sh");
        std::fs::write(&script, "#!/bin/sh\nsleep 30\n").unwrap();
        std::fs::set_permissions(&script, std::fs::Permissions::from_mode(0o700)).unwrap();
        let command = vec![script.to_string_lossy().to_string()];
        let verifier = verifier_identity(&dir, &command).unwrap();
        let start = Instant::now();
        assert!(verify_candidate(dir.to_str().unwrap(), &base, "", &command, &verifier, Duration::from_millis(100)).await.is_err());
        assert!(start.elapsed() < Duration::from_secs(5));
        std::fs::remove_file(script).unwrap();
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn prune_matches_caps_map_and_evicts_oldest_non_running_first() {
        let mut map = HashMap::new();
        for i in 0..(MAX_CACHED_MATCHES + 10) {
            let id = format!("m-{i:03}");
            map.insert(
                id.clone(),
                MatchRecord {
                    id,
                    status: if i == 0 {
                        "running".to_string()
                    } else {
                        "completed".to_string()
                    },
                    created_at: format!("2026-12-01T00:{:02}:{:02}Z", i / 60, i % 60),
                    ..Default::default()
                },
            );
        }
        Manager::prune_matches_locked(&mut map);
        assert_eq!(map.len(), MAX_CACHED_MATCHES);
        // Running match m-000 is preserved while oldest completed matches (m-001..=m-010) are evicted
        assert!(map.contains_key("m-000"));
        assert!(!map.contains_key("m-001"));
        assert!(!map.contains_key("m-010"));
        assert!(map.contains_key("m-011"));
    }
}
