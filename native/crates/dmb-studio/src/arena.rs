use crate::orchestrator::{self, RunInput};
use crate::sandbox;
use crate::store::{now_iso, GateVerdictRecord, Store};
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

    pub fn start_match(self: &Arc<Self>, req: RunRequest) -> Result<MatchRecord, String> {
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
        if repo_root.starts_with('-') {
            return Err("invalid repo_root".to_string());
        }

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

        let match_rec = MatchRecord {
            id: Uuid::new_v4().to_string(),
            prompt: req.prompt.clone(),
            repo_root: repo_root.clone(),
            status: "running".to_string(),
            winner_index: -1,
            merged_index: None,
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
            mgr.execute_match(match_id, repo_root, req).await;
        });

        Ok(match_rec)
    }

    async fn execute_match(self: Arc<Self>, match_id: String, repo_root: String, req: RunRequest) {
        let mut handles = Vec::with_capacity(req.candidates.len());
        for (idx, spec) in req.candidates.into_iter().enumerate() {
            let mgr = self.clone();
            let mid = match_id.clone();
            let repo = repo_root.clone();
            let prompt = req.prompt.clone();
            let force = req.force_code_gates;
            handles.push(tokio::spawn(async move {
                let start = Instant::now();
                let meta = json!({"arena_match_id": mid, "candidate_index": idx});
                let tier = if repo.is_empty() { "none" } else { "worktree" };
                let th = match mgr
                    .orchestrator
                    .create_thread("deepmode-arena", &spec.harness, &spec.model, &repo, tier, meta)
                    .await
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

                let run_res = mgr
                    .orchestrator
                    .execute_run(
                        &th.thread_id,
                        RunInput {
                            prompt,
                            harness: spec.harness,
                            model: spec.model,
                            force_code_gates: force,
                            ..Default::default()
                        },
                    )
                    .await;
                let verdicts = mgr
                    .store
                    .list_gate_verdicts(&th.thread_id, 50)
                    .unwrap_or_default();
                let diff = mgr.sandbox.diff(&th.worktree_path, &th.base_commit);
                let passed = verdicts.iter().filter(|v| v.ok).count();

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
                    cr.score = score_candidate(cr);
                });
            }));
        }

        for h in handles {
            let _ = h.await;
        }

        {
            let mut map = self.matches.write().unwrap_or_else(|e| e.into_inner());
            if let Some(m) = map.get_mut(&match_id) {
                let mut best_idx: i32 = -1;
                let mut best_score = -1.0f64;
                for (i, c) in m.candidates.iter().enumerate() {
                    if c.score > best_score {
                        best_score = c.score;
                        best_idx = i as i32;
                    }
                }
                m.winner_index = best_idx;
                m.status = "completed".to_string();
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
        let cand = match_rec
            .candidates
            .get(candidate_index)
            .ok_or_else(|| format!("invalid candidate index {candidate_index}"))?
            .clone();

        let mut diff = cand.diff.clone();
        if diff.is_empty() && !cand.worktree.is_empty() && !cand.base_commit.is_empty() {
            let sb = self.sandbox.clone();
            let wt = cand.worktree.clone();
            let base = cand.base_commit.clone();
            diff = tokio::task::spawn_blocking(move || sb.diff(&wt, &base))
                .await
                .map_err(|e| format!("compute candidate diff task failed: {e}"))?;
        }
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
        let mut chk_cmd = tokio::process::Command::new("git");
        #[cfg(windows)]
        chk_cmd.creation_flags(dmb_core::process::CREATE_NO_WINDOW);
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

        let mut apply_cmd = tokio::process::Command::new("git");
        #[cfg(windows)]
        apply_cmd.creation_flags(dmb_core::process::CREATE_NO_WINDOW);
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

pub fn score_candidate(cr: &CandidateResult) -> f64 {
    if cr.status == "error" {
        return 0.0;
    }
    let mut score = 50.0;
    if cr.gates_total > 0 {
        score += 40.0 * (cr.gates_passed as f64 / cr.gates_total as f64);
    } else {
        score += 30.0;
    }
    if cr.diff_lines > 0 {
        score += 5.0;
    }
    if cr.duration_ms > 0 && cr.duration_ms < 60_000 {
        score += 5.0 * (1.0 - (cr.duration_ms as f64 / 60_000.0));
    }
    score
}

#[cfg(test)]
mod tests {
    use super::*;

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
