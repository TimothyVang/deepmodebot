use crate::config::RuntimeConfig;
use crate::guard;
use crate::harness::{self, StreamEvent};
use crate::sandbox;
use crate::store::{
    now_iso, CheckpointRecord, GateVerdictRecord, QuotaEvent, RunRecord, ScheduleRecord, Store,
    ThreadRecord,
};
use chrono::{DateTime, Datelike, Timelike, Utc};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{HashMap, HashSet};
use std::future::Future;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex, RwLock};
use std::time::Duration;
use tokio::sync::{mpsc, watch};
use uuid::Uuid;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ThreadEvent {
    pub event: String,
    pub thread_id: String,
    pub run_id: String,
    pub data: Value,
    pub timestamp: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct RunInput {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub run_id: String,
    #[serde(default)]
    pub prompt: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub harness: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub sandbox_tier: String,
    #[serde(default)]
    pub force_code_gates: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub extra_args: Vec<String>,
    #[serde(default, skip_serializing_if = "is_zero_i32")]
    pub max_attempts: i32,
    #[serde(default)]
    pub timeout_seconds: u64,
    #[serde(default)]
    pub skip_checkpoint: bool,
}

fn is_zero_i32(v: &i32) -> bool {
    *v == 0
}

async fn bounded_phase<T>(
    deadline: tokio::time::Instant,
    cancel: &mut watch::Receiver<bool>,
    phase: &str,
    future: impl Future<Output = T>,
) -> Result<T, String> {
    tokio::select! {
        result = future => Ok(result),
        _ = tokio::time::sleep_until(deadline) => Err(format!("run timed out{phase}")),
        _ = cancel.changed() => Err(format!("run cancelled{phase}")),
    }
}

async fn checkpoint_workspace(work_dir: &str, run_id: &str, deadline: tokio::time::Instant) -> Result<String, String> {
    if work_dir.is_empty() {
        return Ok(String::new());
    }
    let timeout = deadline.saturating_duration_since(tokio::time::Instant::now());
    let repo = guard::run_cmd_async(work_dir, timeout, "git", &["rev-parse", "--is-inside-work-tree"]).await;
    if !repo.ok {
        return Ok(String::new());
    }
    let add = guard::run_cmd_async(work_dir, timeout, "git", &["add", "-A"]).await;
    if !add.ok {
        return Err(format!("checkpoint add failed: {}", add.output));
    }
    let message = format!("deepmode-studio checkpoint {}", run_id.chars().take(8).collect::<String>());
    let commit = guard::run_cmd_async(work_dir, timeout, "git", &[
        "-c", "user.name=deepmode-studio", "-c", "user.email=studio@localhost",
        "commit", "-m", &message, "--allow-empty",
    ]).await;
    if !commit.ok {
        return Err(format!("checkpoint commit failed: {}", commit.output));
    }
    let head = guard::run_cmd_async(work_dir, timeout, "git", &["rev-parse", "--verify", "HEAD"]).await;
    if !head.ok {
        return Err(format!("checkpoint head failed: {}", head.output));
    }
    Ok(head.output.trim().to_string())
}

fn prepare_thread_for_run(t: &ThreadRecord, thread_id: &str) -> Result<Option<String>, String> {
    if t.status == "nuked" {
        return Err(format!(
            "thread `{thread_id}` was nuked due to context rot; run in its fresh successor thread instead"
        ));
    }
    Ok(t.metadata
        .get("pending_handoff_prompt")
        .and_then(Value::as_str)
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(String::from))
}

fn mark_handoff_delivered(t: &mut ThreadRecord, store: &Store, had_pending: &mut bool, exit_code: i32) {
    if !*had_pending || exit_code != 0 {
        return;
    }
    *had_pending = false;
    if let Some(obj) = t.metadata.as_object_mut() {
        obj.remove("pending_handoff_prompt");
        obj.insert("handoff_delivered".to_string(), json!(true));
    }
    let _ = store.update_thread(t);
}

fn resolve_max_attempts(requested: i32, configured: i32) -> i32 {
    if requested > 0 {
        requested.clamp(1, 20)
    } else if configured <= 0 {
        6
    } else {
        configured
    }
}

pub struct Subscription {
    pub rx: mpsc::Receiver<Arc<ThreadEvent>>,
    thread_id: String,
    sub_id: u64,
    subs: Arc<Mutex<HashMap<String, HashMap<u64, mpsc::Sender<Arc<ThreadEvent>>>>>>,
}

impl Drop for Subscription {
    fn drop(&mut self) {
        let mut map = self.subs.lock().unwrap_or_else(|e| e.into_inner());
        if let Some(set) = map.get_mut(&self.thread_id) {
            set.remove(&self.sub_id);
            if set.is_empty() {
                map.remove(&self.thread_id);
            }
        }
    }
}

pub struct Engine {
    pub cfg: Arc<RwLock<RuntimeConfig>>,
    pub store: Arc<Store>,
    pub harness: Arc<harness::Manager>,
    pub guard: Arc<guard::Engine>,
    pub sandbox: Arc<sandbox::Manager>,

    cancels: Mutex<HashMap<String, (String, watch::Sender<bool>)>>,
    subs: Arc<Mutex<HashMap<String, HashMap<u64, mpsc::Sender<Arc<ThreadEvent>>>>>>,
    next_sub_id: AtomicU64,
    thread_mu: Mutex<HashMap<String, Arc<tokio::sync::Mutex<()>>>>,
}

impl Engine {
    pub fn new(
        cfg: Arc<RwLock<RuntimeConfig>>,
        store: Arc<Store>,
        harness: Arc<harness::Manager>,
        guard: Arc<guard::Engine>,
        sandbox: Arc<sandbox::Manager>,
    ) -> Self {
        Self {
            cfg,
            store,
            harness,
            guard,
            sandbox,
            cancels: Mutex::new(HashMap::new()),
            subs: Arc::new(Mutex::new(HashMap::new())),
            next_sub_id: AtomicU64::new(1),
            thread_mu: Mutex::new(HashMap::new()),
        }
    }

    pub fn thread_lock(&self, thread_id: &str) -> Arc<tokio::sync::Mutex<()>> {
        let mut map = self.thread_mu.lock().unwrap_or_else(|e| e.into_inner());
        map.retain(|_, mu| Arc::strong_count(mu) > 1);
        map.entry(thread_id.to_string())
            .or_insert_with(|| Arc::new(tokio::sync::Mutex::new(())))
            .clone()
    }

    fn prune_thread_lock(&self, thread_id: &str) {
        let mut map = self.thread_mu.lock().unwrap_or_else(|e| e.into_inner());
        if let Some(mu) = map.get(thread_id) {
            if Arc::strong_count(mu) == 1 {
                map.remove(thread_id);
            }
        }
    }

    pub fn thread_lock_count(&self) -> usize {
        self.thread_mu.lock().unwrap_or_else(|e| e.into_inner()).len()
    }

    pub fn subscribe(&self, thread_id: &str) -> Subscription {
        let (tx, rx) = mpsc::channel(64);
        let sub_id = self.next_sub_id.fetch_add(1, Ordering::Relaxed);
        {
            let mut map = self.subs.lock().unwrap_or_else(|e| e.into_inner());
            map.entry(thread_id.to_string())
                .or_default()
                .insert(sub_id, tx);
        }
        Subscription {
            rx,
            thread_id: thread_id.to_string(),
            sub_id,
            subs: self.subs.clone(),
        }
    }

    pub fn emit(&self, mut ev: ThreadEvent) {
        ev.timestamp = now_iso();
        let ev = Arc::new(ev);
        let targets: Vec<(bool, u64, mpsc::Sender<Arc<ThreadEvent>>)> = {
            let map = self.subs.lock().unwrap_or_else(|e| e.into_inner());
            let mut out = Vec::new();
            if let Some(set) = map.get(ev.thread_id.as_str()) {
                for (&sub_id, tx) in set {
                    out.push((false, sub_id, tx.clone()));
                }
            }
            if ev.thread_id != "*" {
                if let Some(set) = map.get("*") {
                    for (&sub_id, tx) in set {
                        out.push((true, sub_id, tx.clone()));
                    }
                }
            }
            out
        };
        let mut closed: Vec<(bool, u64)> = Vec::new();
        for (is_wildcard, sub_id, tx) in targets {
            if let Err(mpsc::error::TrySendError::Closed(_)) = tx.try_send(Arc::clone(&ev)) {
                closed.push((is_wildcard, sub_id));
            }
        }
        if !closed.is_empty() {
            let mut map = self.subs.lock().unwrap_or_else(|e| e.into_inner());
            for (is_wildcard, sub_id) in closed {
                let key = if is_wildcard {
                    "*"
                } else {
                    ev.thread_id.as_str()
                };
                if let Some(set) = map.get_mut(key) {
                    set.remove(&sub_id);
                    if set.is_empty() {
                        map.remove(key);
                    }
                }
            }
        }
    }

    pub fn cancel_run(&self, run_id: &str) -> bool {
        let guard = self.cancels.lock().unwrap_or_else(|e| e.into_inner());
        if let Some((_, tx)) = guard.get(run_id) {
            let _ = tx.send(true);
            return true;
        }
        false
    }

    pub fn cancel_thread_runs(&self, thread_id: &str) -> usize {
        let guard = self.cancels.lock().unwrap_or_else(|e| e.into_inner());
        let mut count = 0usize;
        for (tid, tx) in guard.values() {
            if tid == thread_id {
                let _ = tx.send(true);
                count += 1;
            }
        }
        count
    }

    pub async fn delete_thread(&self, thread_id: &str) -> Result<(), String> {
        let _ = self.cancel_thread_runs(thread_id);
        self.store.delete_thread(thread_id)?;
        {
            let mut map = self.thread_mu.lock().unwrap_or_else(|e| e.into_inner());
            map.remove(thread_id);
            map.retain(|_, mu| Arc::strong_count(mu) > 1);
        }
        let _ = self.sandbox.delete_for_thread(thread_id).await;
        Ok(())
    }

    pub async fn create_thread(
        &self,
        assistant_id: &str,
        harness_id: &str,
        model: &str,
        repo_root: &str,
        sandbox_tier: &str,
        metadata: Value,
    ) -> Result<ThreadRecord, String> {
        let cfg = self.cfg.read().unwrap_or_else(|e| e.into_inner()).clone();
        let assistant_id = if assistant_id.is_empty() {
            "deepmode-worker"
        } else {
            assistant_id
        };
        let harness_id = if harness_id.is_empty() {
            cfg.default_harness.as_str()
        } else {
            harness_id
        };
        let sandbox_tier = if sandbox_tier.is_empty() {
            cfg.default_sandbox.as_str()
        } else {
            sandbox_tier
        };
        if !matches!(sandbox_tier, "none" | "worktree" | "local" | "docker" | "ssh") {
            return Err(format!("unsupported sandbox tier \"{sandbox_tier}\""));
        }
        let resolved_repo_root = if sandbox_tier == "ssh" {
            if !self.sandbox.is_ssh_allowed() {
                return Err(
                    "ssh sandbox tier is disabled; set DEEPMODE_STUDIO_ALLOW_SSH=1 or allow_ssh_sandbox=true to opt in"
                        .to_string(),
                );
            }
            repo_root.trim().to_string()
        } else {
            crate::config::resolve_contained_repo_root(&cfg.repo_root, repo_root)?
        };

        let tid = Uuid::new_v4().to_string();
        let mut wt_path = resolved_repo_root.clone();
        let mut base_commit = String::new();
        if sandbox_tier != "none" && (!resolved_repo_root.is_empty() || sandbox_tier == "ssh") {
            let sb = self
                .sandbox
                .create(
                    &format!("th-{}", tid.chars().take(8).collect::<String>()),
                    sandbox_tier,
                    &resolved_repo_root,
                    &tid,
                    None,
                )
                .await
                .map_err(|e| format!("create {sandbox_tier} sandbox: {e}"))?;
            wt_path = sb.root_path;
            base_commit = sb.base_commit;
        }
        let mut meta_val = match metadata {
            Value::Object(m) => m,
            _ => serde_json::Map::new(),
        };
        meta_val.insert("sandbox_tier".to_string(), json!(sandbox_tier));
        let mut t = ThreadRecord {
            thread_id: tid,
            assistant_id: assistant_id.to_string(),
            status: "idle".to_string(),
            harness: harness_id.to_string(),
            model: model.to_string(),
            repo_root: resolved_repo_root,
            worktree_path: wt_path,
            base_commit,
            native_session_id: String::new(),
            metadata: Value::Object(meta_val),
            values: json!({"messages": []}),
            created_at: String::new(),
            updated_at: String::new(),
        };
        self.store.create_thread(&mut t)?;
        Ok(t)
    }

    pub async fn fork_thread(
        &self,
        source_thread_id: &str,
        checkpoint_id: &str,
        new_harness: &str,
        new_model: &str,
    ) -> Result<ThreadRecord, String> {
        let src = self
            .store
            .get_thread(source_thread_id)?
            .ok_or_else(|| format!("source thread \"{source_thread_id}\" not found"))?;
        let mut values = src.values.clone();
        if !checkpoint_id.is_empty() {
            if let Ok(cps) = self.store.list_checkpoints(source_thread_id) {
                for cp in cps {
                    if cp.checkpoint_id == checkpoint_id {
                        values = cp.values;
                        break;
                    }
                }
            }
        }
        let h = if new_harness.is_empty() {
            src.harness.as_str()
        } else {
            new_harness
        };
        let m = if new_model.is_empty() {
            src.model.as_str()
        } else {
            new_model
        };
        let meta = json!({
            "forked_from_thread": source_thread_id,
            "forked_from_checkpoint": checkpoint_id,
        });
        let default_sandbox = self.cfg.read().unwrap_or_else(|e| e.into_inner()).default_sandbox.clone();
        let mut child = self
            .create_thread(&src.assistant_id, h, m, &src.repo_root, &default_sandbox, meta)
            .await?;
        child.values = values;
        let _ = self.store.update_thread(&mut child);
        Ok(child)
    }

    pub async fn execute_run(
        self: &Arc<Self>,
        thread_id: &str,
        input: RunInput,
    ) -> Result<RunRecord, String> {
        if self.store.get_thread(thread_id)?.is_none() {
            return Err(format!("thread \"{thread_id}\" not found"));
        }
        struct ThreadLockCleanup<'a> {
            engine: &'a Engine,
            thread_id: String,
        }
        impl Drop for ThreadLockCleanup<'_> {
            fn drop(&mut self) {
                self.engine.prune_thread_lock(&self.thread_id);
            }
        }
        let _lock_cleanup = ThreadLockCleanup {
            engine: self,
            thread_id: thread_id.to_string(),
        };
        let tlock = self.thread_lock(thread_id);
        let _thread_guard = tlock.lock().await;

        let mut t = self
            .store
            .get_thread(thread_id)?
            .ok_or_else(|| format!("thread \"{thread_id}\" not found"))?;
        let run_id = if input.run_id.is_empty() {
            Uuid::new_v4().to_string()
        } else {
            input.run_id.clone()
        };

        let (cancel_tx, mut cancel_rx) = watch::channel(false);
        self.cancels
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .insert(run_id.clone(), (thread_id.to_string(), cancel_tx));
        struct CancelCleanup<'a> {
            engine: &'a Engine,
            run_id: String,
        }
        impl Drop for CancelCleanup<'_> {
            fn drop(&mut self) {
                self.engine.cancels.lock().unwrap_or_else(|e| e.into_inner()).remove(&self.run_id);
            }
        }
        let _cancel_cleanup = CancelCleanup {
            engine: self,
            run_id: run_id.clone(),
        };

        let harness_req = if input.harness.is_empty() {
            t.harness.clone()
        } else {
            input.harness.clone()
        };
        let mut resolved_harness = self.harness.select_harness(&harness_req)?;
        let model = if input.model.is_empty() {
            t.model.clone()
        } else {
            input.model.clone()
        };

        let pending_handoff = prepare_thread_for_run(&t, thread_id)?;
        let mut pending_handoff_active = pending_handoff.is_some();
        t.status = "busy".to_string();
        t.harness = resolved_harness.clone();
        if !model.is_empty() {
            t.model = model.clone();
        }
        let _ = self.store.update_thread(&mut t);

        let in_json = json!({
            "prompt": input.prompt,
            "harness": resolved_harness,
            "model": model,
        });
        let mut root_run = RunRecord {
            id: run_id.clone(),
            trace_id: run_id.clone(),
            thread_id: thread_id.to_string(),
            session_name: "deepmode-studio".to_string(),
            name: format!("{}:{resolved_harness}", t.assistant_id),
            run_type: "chain".to_string(),
            status: "running".to_string(),
            harness: resolved_harness.clone(),
            model: model.clone(),
            start_time: now_iso(),
            inputs: in_json.clone(),
            tags: vec!["deepmode".to_string(), resolved_harness.clone()],
            ..Default::default()
        };
        let _ = self.store.upsert_run(&mut root_run);
        self.emit(ThreadEvent {
            event: "metadata".to_string(),
            thread_id: thread_id.to_string(),
            run_id: run_id.clone(),
            data: json!({"run_id": run_id, "harness": resolved_harness, "model": model}),
            timestamp: String::new(),
        });

        let mut prompt = match pending_handoff {
            Some(h) => format!("{h}\n\n## Current Turn Request\n{}", input.prompt),
            None => input.prompt.clone(),
        };
        let mut prior_fingerprints: Vec<String> = Vec::new();
        let mut prior_rejections = 0i32;
        let mut final_answer = String::new();
        let mut all_events: Vec<StreamEvent> = Vec::new();
        let max_attempts = resolve_max_attempts(
            input.max_attempts,
            self.cfg.read().unwrap_or_else(|e| e.into_inner()).max_iterations,
        );
        let mut verified = false;
        let deadline = tokio::time::Instant::now() + Duration::from_secs(
            if input.timeout_seconds == 0 { 1200 } else { input.timeout_seconds.min(1200) }
        );
        let mut tried_harnesses = HashSet::new();
        tried_harnesses.insert(resolved_harness.clone());

        for attempt in 1..=max_attempts {
            if tokio::time::Instant::now() >= deadline {
                root_run.status = "error".to_string();
                root_run.error = "run timed out".to_string();
                break;
            }
            if *cancel_rx.borrow() {
                root_run.status = "error".to_string();
                root_run.error = "run cancelled".to_string();
                break;
            }
            let turn_id = Uuid::new_v4().to_string();
            let turn_start = now_iso();

            let eng_cb = self.clone();
            let tid_cb = thread_id.to_string();
            let rid_cb = run_id.clone();
            let turn_id_cb = turn_id.clone();
            let h_cb = resolved_harness.clone();
            let on_event = Arc::new(move |ev: StreamEvent| {
                eng_cb.emit(ThreadEvent {
                    event: "updates".to_string(),
                    thread_id: tid_cb.clone(),
                    run_id: rid_cb.clone(),
                    data: serde_json::to_value(&ev).unwrap_or(Value::Null),
                    timestamp: String::new(),
                });
                if ev.kind == "tool_call" {
                    let mut tool_run = RunRecord {
                        id: Uuid::new_v4().to_string(),
                        trace_id: rid_cb.clone(),
                        parent_run_id: turn_id_cb.clone(),
                        thread_id: tid_cb.clone(),
                        session_name: "deepmode-studio".to_string(),
                        name: format!("tool:{}", ev.tool_name),
                        run_type: "tool".to_string(),
                        status: "success".to_string(),
                        harness: h_cb.clone(),
                        start_time: ev
                            .timestamp
                            .to_rfc3339_opts(chrono::SecondsFormat::Nanos, true),
                        end_time: now_iso(),
                        inputs: json!({
                            "tool": ev.tool_name,
                            "command": ev.command,
                            "file_path": ev.file_path,
                        }),
                        ..Default::default()
                    };
                    let _ = eng_cb.store.upsert_run(&mut tool_run);
                }
            });

            let run_req = harness::RunRequest {
                harness: resolved_harness.clone(),
                model: model.clone(),
                prompt: prompt.clone(),
                work_dir: t.worktree_path.clone(),
                native_session_id: t.native_session_id.clone(),
                extra_args: input.extra_args.clone(),
                timeout: deadline.saturating_duration_since(tokio::time::Instant::now()).max(Duration::from_millis(1)),
                tool_fence: Some(self.guard.tool_fence(&t.worktree_path, Vec::new())),
                on_event: Some(on_event),
                ..Default::default()
            };

            let run_outcome = bounded_phase(deadline, &mut cancel_rx, "", self.harness.run(run_req))
                .await.and_then(|result| result);

            let (res_opt, run_err) = match run_outcome {
                Ok(r) => (Some(r), None),
                Err(e) => (None, Some(e)),
            };

            if let Some(res) = &res_opt {
                mark_handoff_delivered(&mut t, &self.store, &mut pending_handoff_active, res.exit_code);
                all_events.extend(res.events.clone());
                root_run.prompt_tokens += res.prompt_tokens;
                root_run.completion_tokens += res.completion_tokens;
                root_run.total_tokens += res.total_tokens;
                if !res.provider.is_empty() {
                    root_run.provider = res.provider.clone();
                }
                if !res.model.is_empty() {
                    root_run.model = res.model.clone();
                }
                if !res.native_session_id.is_empty() {
                    t.native_session_id = res.native_session_id.clone();
                }
            }

            let safe_text = res_opt
                .as_ref()
                .map(|r| r.final_text.clone())
                .unwrap_or_default();
            let turn_out = json!({"attempt": attempt, "text": safe_text});
            let mut turn_status = "success".to_string();
            let mut turn_err_str = String::new();
            if let Some(e) = &run_err {
                turn_status = "error".to_string();
                turn_err_str = e.clone();
            } else if let Some(res) = &res_opt {
                if res.exit_code != 0 {
                    turn_status = "error".to_string();
                    turn_err_str = format!("harness exited {} ({})", res.exit_code, res.failure_kind);
                }
            }
            let p_tok = res_opt.as_ref().map(|r| r.prompt_tokens).unwrap_or(0);
            let c_tok = res_opt.as_ref().map(|r| r.completion_tokens).unwrap_or(0);
            let mut turn_run = RunRecord {
                id: turn_id,
                trace_id: run_id.clone(),
                parent_run_id: run_id.clone(),
                thread_id: thread_id.to_string(),
                session_name: "deepmode-studio".to_string(),
                name: format!("turn-{attempt} ({resolved_harness})"),
                run_type: "llm".to_string(),
                status: turn_status,
                harness: resolved_harness.clone(),
                provider: root_run.provider.clone(),
                model: root_run.model.clone(),
                start_time: turn_start,
                end_time: now_iso(),
                prompt_tokens: p_tok,
                completion_tokens: c_tok,
                total_tokens: p_tok + c_tok,
                inputs: in_json.clone(),
                outputs: turn_out,
                error: turn_err_str.clone(),
                ..Default::default()
            };
            let _ = self.store.upsert_run(&mut turn_run);

            if let Some(res) = &res_opt {
                if res.failure_kind == "quota" || res.failure_kind == "rate_limit" {
                    let _ = self.store.record_quota_event(QuotaEvent {
                        id: 0,
                        harness: resolved_harness.clone(),
                        provider: res.provider.clone(),
                        model: res.model.clone(),
                        kind: res.failure_kind.clone(),
                        blocked_until_ms: dmb_core::time::now_unix_ms() + 5 * 60 * 1000,
                        detail: res.final_text.clone(),
                        created_at: String::new(),
                    });
                    if let Some(next) = self.next_allowed_harness(&tried_harnesses) {
                        tried_harnesses.insert(next.clone());
                        resolved_harness = next;
                        t.native_session_id.clear();
                        prompt = format!(
                            "[Portable Handoff from previous harness after {}]\nOriginal task: {}\nContinue from the current workspace state.",
                            res.failure_kind, input.prompt
                        );
                        continue;
                    }
                }
            }

            if run_err.is_some() || res_opt.as_ref().map(|r| r.exit_code != 0).unwrap_or(false) {
                let err_msg = if !turn_err_str.is_empty() {
                    turn_err_str
                } else {
                    run_err.clone().unwrap_or_else(|| "run failed".to_string())
                };
                root_run.status = "error".to_string();
                root_run.error = err_msg.clone();
                root_run.end_time = now_iso();
                let _ = self.store.upsert_run(&mut root_run);
                t.status = "idle".to_string();
                let _ = self.store.update_thread(&mut t);
                self.emit(ThreadEvent {
                    event: "error".to_string(),
                    thread_id: thread_id.to_string(),
                    run_id: run_id.clone(),
                    data: json!({"error": err_msg}),
                    timestamp: String::new(),
                });
                return Err(err_msg);
            }

            final_answer = safe_text;
            let decision = match bounded_phase(deadline, &mut cancel_rx, " during verification", self.guard.evaluate(
                &t.worktree_path,
                &t.base_commit,
                &final_answer,
                &all_events,
                &prior_fingerprints,
                prior_rejections,
                input.force_code_gates,
            )).await {
                Ok(decision) => decision,
                Err(error) => {
                    root_run.status = "error".to_string();
                    root_run.error = error;
                    final_answer = root_run.error.clone();
                    break;
                }
            };
            for gr in &decision.results {
                let mut gv = GateVerdictRecord {
                    id: String::new(),
                    run_id: run_id.clone(),
                    thread_id: thread_id.to_string(),
                    attempt,
                    gate_name: gr.name.clone(),
                    ok: gr.ok,
                    exit_code: gr.exit_code,
                    fingerprint: decision.fingerprint.clone(),
                    problems: gr.problems.clone(),
                    output: gr.output.clone(),
                    created_at: String::new(),
                };
                let _ = self.store.record_gate_verdict(&mut gv);
            }
            self.emit(ThreadEvent {
                event: "gate".to_string(),
                thread_id: thread_id.to_string(),
                run_id: run_id.clone(),
                data: serde_json::to_value(&decision).unwrap_or(Value::Null),
                timestamp: String::new(),
            });

            if decision.action == "allow" {
                verified = true;
                break;
            }
            if decision.action == "stop" {
                if self.guard.revert_on_fail {
                    let _ = tokio::time::timeout_at(deadline, self.guard.revert_workspace(&t.worktree_path, &t.base_commit)).await;
                }
                final_answer = decision.message.clone();
                root_run.error = decision.message;
                root_run.status = "error".to_string();
                break;
            }
            prior_rejections += 1;
            prior_fingerprints.push(decision.fingerprint);
            prompt = decision.message;
        }

        if !verified && root_run.status != "error" {
            if self.guard.revert_on_fail {
                let _ = tokio::time::timeout_at(deadline, self.guard.revert_workspace(&t.worktree_path, &t.base_commit)).await;
            }
            root_run.status = "error".to_string();
            root_run.error = format!(
                "max_iterations ({max_attempts}) exhausted before verification gates passed"
            );
            final_answer = root_run.error.clone();
        }

        let new_values = append_thread_messages(&t.values, &input.prompt, &final_answer);
        t.values = new_values.clone();
        if verified && root_run.status != "error" {
            root_run.status = "success".to_string();
            t.status = "idle".to_string();
        } else {
            t.status = "error".to_string();
        }
        root_run.end_time = now_iso();
        root_run.outputs = json!({"answer": final_answer, "messages": new_values});
        let _ = self.store.upsert_run(&mut root_run);
        let _ = self.store.update_thread(&mut t);

        if verified && root_run.status == "success" && !input.skip_checkpoint {
            let checkpoint_result = bounded_phase(
                deadline, &mut cancel_rx, " during checkpoint",
                checkpoint_workspace(&t.worktree_path, &run_id, deadline),
            ).await.and_then(|result| result);
            let git_commit = match checkpoint_result {
                Ok(commit) => commit,
                Err(error) => {
                    root_run.status = "error".to_string();
                    root_run.error = error.clone();
                    root_run.end_time = now_iso();
                    t.status = "error".to_string();
                    let _ = self.store.upsert_run(&mut root_run);
                    let _ = self.store.update_thread(&mut t);
                    self.emit(ThreadEvent {
                        event: "error".to_string(),
                        thread_id: thread_id.to_string(),
                        run_id: run_id.clone(),
                        data: json!({"error": error}),
                        timestamp: String::new(),
                    });
                    return Err(error);
                }
            };
            let (parent_cp, next_turn) = match self
                .store
                .latest_checkpoint_meta(thread_id)
                .ok()
                .flatten()
            {
                Some(meta) => (meta.checkpoint_id, meta.turn_index + 1),
                None => (String::new(), 1),
            };
            let mut cp = CheckpointRecord {
                checkpoint_id: String::new(),
                thread_id: thread_id.to_string(),
                parent_checkpoint_id: parent_cp,
                turn_index: next_turn,
                git_commit,
                harness: resolved_harness,
                model: root_run.model.clone(),
                values: new_values.clone(),
                metadata: json!({"run_id": run_id}),
                created_at: String::new(),
            };
            let _ = self.store.save_checkpoint(&mut cp);
        }

        self.emit(ThreadEvent {
            event: "values".to_string(),
            thread_id: thread_id.to_string(),
            run_id: run_id.clone(),
            data: new_values,
            timestamp: String::new(),
        });
        self.emit(ThreadEvent {
            event: "end".to_string(),
            thread_id: thread_id.to_string(),
            run_id: run_id.clone(),
            data: json!({"status": root_run.status, "run_id": run_id}),
            timestamp: String::new(),
        });
        Ok(root_run)
    }

    fn next_allowed_harness(&self, tried: &HashSet<String>) -> Option<String> {
        let detected = self.harness.detect_all();
        let avail: HashSet<String> = detected
            .into_iter()
            .filter(|d| d.installed && d.allowed && !tried.contains(&d.id))
            .map(|d| d.id)
            .collect();
        let priority = self
            .cfg
            .read()
            .unwrap_or_else(|e| e.into_inner())
            .harness_priority
            .clone();
        priority.into_iter().find(|pref| avail.contains(pref))
    }
}

fn append_thread_messages(raw: &Value, user_prompt: &str, assistant_text: &str) -> Value {
    let mut msgs = raw
        .get("messages")
        .and_then(|v| v.as_array())
        .cloned()
        .unwrap_or_default();
    msgs.push(json!({"type": "human", "role": "user", "content": user_prompt}));
    msgs.push(json!({"type": "ai", "role": "assistant", "content": assistant_text}));
    json!({"messages": msgs})
}

pub struct Scheduler {
    pub engine: Arc<Engine>,
    active: Mutex<HashSet<String>>,
    last_min: Mutex<HashMap<String, String>>,
}

impl Scheduler {
    pub fn new(engine: Arc<Engine>) -> Self {
        Self {
            engine,
            active: Mutex::new(HashSet::new()),
            last_min: Mutex::new(HashMap::new()),
        }
    }

    pub fn start(self: Arc<Self>) -> tokio::task::JoinHandle<()> {
        tokio::spawn(async move {
            let mut interval = tokio::time::interval(Duration::from_secs(30));
            interval.tick().await;
            loop {
                interval.tick().await;
                self.tick(Utc::now());
            }
        })
    }

    pub fn tick(self: &Arc<Self>, now: DateTime<Utc>) -> usize {
        let Ok(list) = self.engine.store.list_schedules() else {
            return 0;
        };
        let minute_key = now.format("%Y-%m-%dT%H:%M").to_string();
        let mut launched = 0;
        for sc in list {
            if !sc.enabled || !cron_matches(&sc.cron_expr, now) {
                continue;
            }
            {
                let mut act = self.active.lock().unwrap_or_else(|e| e.into_inner());
                let mut lm = self.last_min.lock().unwrap_or_else(|e| e.into_inner());
                if act.contains(&sc.id) || lm.get(&sc.id).map(String::as_str) == Some(&minute_key) {
                    continue;
                }
                act.insert(sc.id.clone());
                lm.insert(sc.id.clone(), minute_key.clone());
            }
            launched += 1;
            let sched = self.clone();
            tokio::spawn(async move {
                sched.run_schedule(sc).await;
            });
        }
        launched
    }

    async fn run_schedule(&self, mut sc: ScheduleRecord) {
        let sc_id = sc.id.clone();
        struct ActiveGuard<'a> {
            sched: &'a Scheduler,
            id: String,
        }
        impl Drop for ActiveGuard<'_> {
            fn drop(&mut self) {
                self.sched.active.lock().unwrap_or_else(|e| e.into_inner()).remove(&self.id);
            }
        }
        let _guard = ActiveGuard {
            sched: self,
            id: sc_id,
        };

        let mut prompt = sc
            .payload
            .get("prompt")
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .trim()
            .to_string();
        let model = sc
            .payload
            .get("model")
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .to_string();
        if prompt.is_empty() {
            prompt = format!("Run scheduled Deepmode check: {}", sc.name);
        }
        let mut tid = sc.thread_id.clone();
        if tid.is_empty() {
            let repo_root = self.engine.cfg.read().unwrap_or_else(|e| e.into_inner()).repo_root.clone();
            match self
                .engine
                .create_thread(
                    &sc.assistant_id,
                    &sc.harness,
                    &model,
                    &repo_root,
                    "none",
                    json!({"source": "cron"}),
                )
                .await
            {
                Ok(t) => tid = t.thread_id,
                Err(_) => return,
            }
        }
        let _ = self
            .engine
            .execute_run(
                &tid,
                RunInput {
                    prompt,
                    harness: sc.harness.clone(),
                    model,
                    ..Default::default()
                },
            )
            .await;
        sc.last_run_at = now_iso();
        let _ = self.engine.store.save_schedule(&mut sc);
    }
}

pub fn cron_matches(expr: &str, t: DateTime<Utc>) -> bool {
    let fields: Vec<&str> = expr.split_whitespace().collect();
    if fields.len() != 5 {
        return false;
    }
    let dow = t.weekday().num_days_from_sunday() as i32;
    match_field(fields[0], t.minute() as i32)
        && match_field(fields[1], t.hour() as i32)
        && match_field(fields[2], t.day() as i32)
        && match_field(fields[3], t.month() as i32)
        && match_field(fields[4], dow)
}

fn match_field(field: &str, val: i32) -> bool {
    if field == "*" {
        return true;
    }
    for part in field.split(',') {
        let part = part.trim();
        if let Some(rest) = part.strip_prefix("*/") {
            if let Ok(step) = rest.parse::<i32>() {
                if step > 0 && val % step == 0 {
                    return true;
                }
            }
            continue;
        }
        if let Some((lo_s, hi_s)) = part.split_once('-') {
            if let (Ok(lo), Ok(hi)) = (lo_s.parse::<i32>(), hi_s.parse::<i32>()) {
                if val >= lo && val <= hi {
                    return true;
                }
            }
            continue;
        }
        if let Ok(n) = part.parse::<i32>() {
            if n == val {
                return true;
            }
        }
    }
    false
}

#[cfg(test)]
mod tests {
    use super::*;
    use chrono::TimeZone;

    #[test]
    fn cron_expressions_match() {
        let t = Utc.with_ymd_and_hms(2026, 12, 6, 9, 45, 0).unwrap(); // Sunday = 0
        assert!(cron_matches("45 9 6 12 0", t));
        assert!(cron_matches("*/15 8-10 * * *", t));
        assert!(!cron_matches("*/10 * * * *", t));
        assert!(!cron_matches("invalid", t));
    }

    #[test]
    fn emit_shares_arc_events_and_prunes_closed_subscribers() {
        let cfg = Arc::new(RwLock::new(RuntimeConfig::load(".")));
        let store = Arc::new(Store::open(":memory:").unwrap());
        let hm = Arc::new(harness::Manager::new(cfg.clone(), None));
        let ge = Arc::new(guard::Engine::new(".", 2, 2));
        let sm = Arc::new(sandbox::Manager::new("."));
        let eng = Engine::new(cfg, store, hm, ge, sm);

        let mut sub_live = eng.subscribe("t-1");
        let mut sub_closed = eng.subscribe("t-1");
        let mut sub_wild = eng.subscribe("*");
        sub_closed.rx.close();

        eng.emit(ThreadEvent {
            event: "updates".to_string(),
            thread_id: "t-1".to_string(),
            run_id: "r-1".to_string(),
            data: json!({"ok": true}),
            timestamp: String::new(),
        });

        let ev_live = sub_live.rx.try_recv().unwrap();
        let ev_wild = sub_wild.rx.try_recv().unwrap();
        assert!(
            Arc::ptr_eq(&ev_live, &ev_wild),
            "subscribers must share a single Arc<ThreadEvent> without deep cloning"
        );
        let map = eng.subs.lock().unwrap();
        assert_eq!(
            map.get("t-1").map(HashMap::len).unwrap_or(0),
            1,
            "closed subscriber must be pruned on emit"
        );
        drop(map);

        // Closing the last subscriber and emitting removes the empty bucket
        sub_live.rx.close();
        sub_wild.rx.close();
        eng.emit(ThreadEvent {
            event: "end".to_string(),
            thread_id: "t-1".to_string(),
            run_id: "r-1".to_string(),
            data: json!({}),
            timestamp: String::new(),
        });
        let map = eng.subs.lock().unwrap();
        assert!(map.is_empty(), "empty subscriber buckets must be pruned");
    }
}
