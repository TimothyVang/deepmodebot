use super::*;
use std::cmp::Reverse;
use std::collections::BinaryHeap;
use std::fs::{File, OpenOptions};

pub(super) type EvidenceCache = HashMap<String, (i32, String)>;

pub(super) struct VerificationFence { file: File }

impl Drop for VerificationFence {
    fn drop(&mut self) {
        let _ = self.file.unlock();
    }
}

fn fence_path(root: &Path) -> PathBuf {
    root.join(".scratch/spec-rubric/verification.lock")
}

fn open_fence(root: &Path, create: bool) -> Result<File, String> {
    let path = fence_path(root);
    // Compare against the canonical root so an aliased root (8.3 name) is not mistaken for a
    // redirected lock file.
    if real_path(&path) != fence_path(&real_path(root)) || fs::symlink_metadata(&path).is_ok_and(|m| m.file_type().is_symlink()) {
        return Err("verification lock identity changed; restore the canonical lock path".into());
    }
    OpenOptions::new().read(true).write(true).create(create).truncate(false).open(path).map_err(|e| e.to_string())
}

impl VerificationFence {
    pub(super) fn acquire(root: &Path) -> Result<Self, String> {
        Self::acquire_wait(root, Duration::ZERO)
    }

    fn acquire_wait(root: &Path, wait: Duration) -> Result<Self, String> {
        fs::create_dir_all(root.join(".scratch/spec-rubric")).map_err(|e| e.to_string())?;
        let file = open_fence(root, true)?;
        let start = Instant::now();
        loop {
            match file.try_lock() {
                Ok(()) => return Ok(Self { file }),
                Err(std::fs::TryLockError::WouldBlock) if start.elapsed() < wait => {
                    thread::sleep(Duration::from_millis(250).min(wait.saturating_sub(start.elapsed())));
                }
                Err(e) => return Err(format!("verification already active or lock unavailable: {e}")),
            }
        }
    }
}

/// Only retry on a live holder. A missing, inaccessible or redirected lock
/// must not keep an agent in a wait loop.
pub fn verification_in_progress(root: &Path) -> bool {
    open_fence(root, false).is_ok_and(|file| match file.try_lock() {
        Err(std::fs::TryLockError::WouldBlock) => true,
        Ok(()) => {
            let _ = file.unlock();
            false
        }
        Err(_) => false,
    })
}

pub(super) fn fence_reason(root: &Path) -> Option<String> {
    let path = fence_path(root);
    if fs::symlink_metadata(&path).is_err_and(|e| e.kind() == io::ErrorKind::NotFound) {
        return None;
    }
    match open_fence(root, false) {
        Ok(file) if file.try_lock().is_ok() => {
            let _ = file.unlock();
            None
        }
        _ => Some("Repository edits are fenced while proof verification is active or its lock is unavailable; wait for verification to finish or cancel its owning process. Scratch work remains allowed.".into()),
    }
}

#[derive(Default, Deserialize)]
#[serde(deny_unknown_fields)]
struct Declaration {
    command: String,
    #[serde(default)]
    depends_on: Vec<String>,
    #[serde(default)]
    resources: Vec<String>,
    #[serde(default)]
    effect: Effect,
}

#[derive(Default, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "kebab-case")]
enum Effect { ReadOnly, #[default] Exclusive }

pub(super) struct Options {
    pub(super) jobs: usize,
    pub(super) timeout: u64,
    pub(super) include_pending: bool,
    declarations: Vec<Declaration>,
}

fn bounded_option(flag: &str, value: &str, max: u64) -> Result<u64, String> {
    value.parse().ok().filter(|n| (1..=max).contains(n))
        .ok_or_else(|| format!("{flag} must be 1..={max}"))
}

fn read_execution_plan(path: &str, args: &[String]) -> Result<Vec<Declaration>, String> {
    if has_flag(args, "--stale-only") {
        return Err("an explicit execution plan requires the full dependency set; omit --stale-only".into());
    }
    let text = fs::read_to_string(path).map_err(|e| format!("read execution plan: {e}"))?;
    serde_json::from_str(&text).map_err(|e| format!("invalid execution plan: {e}"))
}

impl Options {
    pub(super) fn parse(args: &[String]) -> Result<Self, String> {
        let mut jobs = 1;
        let mut timeout = super::DEFAULT_PROOF_TIMEOUT_SECS;
        let include_pending = has_flag(args, "--include-pending");
        let mut declarations = Vec::new();
        let mut i = 0;
        while i < args.len() {
            let flag = args[i].as_str();
            if matches!(flag, "--json" | "--stale-only" | "--include-pending") { i += 1; continue; }
            if !["--root", "--slug", "--session", "--jobs", "--timeout", "--execution-plan"].contains(&flag) {
                return Err(format!("unknown reverify-all option {flag:?}"));
            }
            let value = args.get(i + 1).filter(|s| !s.starts_with("--") && !s.is_empty())
                .ok_or_else(|| format!("{flag} requires a value"))?;
            match flag {
                "--jobs" => jobs = bounded_option(flag, value, 32)? as usize,
                "--timeout" => timeout = bounded_option(flag, value, 86400)?,
                "--execution-plan" => declarations = read_execution_plan(value, args)?,
                _ => {}
            }
            i += 2;
        }
        Ok(Self { jobs, timeout, include_pending, declarations })
    }
}

/// A failed proof loses its receipt. Never infer authorization to run a new
/// command from a low score, a manual update or a demoted invalid receipt.
pub(super) fn executable_retry(row: &SpecRow) -> bool {
    row.status == "open" && row.rounds > 0 && row.proof_receipt.is_empty()
        && matches!(row.proof_kind.as_str(), "cmd" | "test")
        && (row.gap_to_100.starts_with("proof command failed (exit ")
            || row.gap_to_100.starts_with("subcheck "))
}

pub(super) fn unverified_open(row: &SpecRow) -> bool {
    row.status == "open" && row.rounds == 0 && row.proof_receipt.is_empty()
        && matches!(row.proof_kind.as_str(), "cmd" | "test")
}

fn ensure_unlocked_clean_board(state: &Value) -> Result<(), String> {
    if state["paused"] == true {
        return Err("board paused; resume explicitly before recovering proofs".into());
    }
    if state["lock_ok"] != true || state["tampered_ids"] != json!([]) {
        return Err("spec lock or receipt mismatch; inspect the board before recovery".into());
    }
    Ok(())
}

fn recovery_rows(conn: &Connection, rows: Vec<SpecRow>, state: &Value, requested_at: f64, include_pending: bool) -> Result<Vec<SpecRow>, String> {
    ensure_unlocked_clean_board(state)?;
    let mut selected = Vec::new();
    for (index, row) in rows.into_iter().enumerate() {
        if state["specs"][index]["stale"] == true
            || (include_pending && unverified_open(&row))
            || (executable_retry(&row) && failed_before(conn, &row, requested_at)?)
        {
            selected.push(row);
        }
    }
    Ok(selected)
}

fn rerun_rows(rows: Vec<SpecRow>, state: &Value) -> Result<Vec<SpecRow>, String> {
    ensure_unlocked_clean_board(state)?;
    Ok(rows.into_iter().filter(|r| r.status == "verified" || unverified_open(r) || executable_retry(r)).collect())
}

fn failed_before(conn: &Connection, row: &SpecRow, requested_at: f64) -> Result<bool, String> {
    // Do not immediately duplicate a failure just returned by another verifier
    // while we were waiting for its lock.
    conn.query_row(
        "SELECT EXISTS(SELECT 1 FROM events WHERE spec_id = ?1 AND action = 'verify-fail'
         AND detail = ?2 AND created_at <= ?3 AND id = (SELECT MAX(id) FROM events WHERE spec_id = ?1))",
        params![row.id, row.gap_to_100, requested_at], |r| r.get(0),
    ).map_err(|e| e.to_string())
}

fn select_reverify_scope(
    root: &Path,
    slug: &str,
    conn: &Connection,
    recovery: bool,
    include_pending: bool,
    requested_at: f64,
) -> Result<(Option<Value>, Vec<SpecRow>, String), String> {
    // Run exactly the rows whose proof definitions were checked against the board lock.
    let rows = fetch_all_specs(conn)?;
    if !(recovery || include_pending) {
        let verified = rows.into_iter().filter(|r| r.status == "verified").collect();
        return Ok((None, verified, compute_tree_fingerprint(root)));
    }
    let board = evaluate_rows(root, slug, false, conn, &rows)?;
    let tree = board["current_tree_sha"].as_str().ok_or("missing tree")?.to_owned();
    let selected = if recovery {
        recovery_rows(conn, rows, &board, requested_at, include_pending)?
    } else {
        rerun_rows(rows, &board)?
    };
    Ok((Some(board), selected, tree))
}

fn print_reverify_outcome(
    slug: &str,
    as_json: bool,
    recovery: bool,
    passed: bool,
    rechecked: usize,
    unique_cmds: usize,
    results: &[Value],
    stats: &Value,
    state: &Value,
) {
    if as_json {
        println!("{}", serde_json::to_string_pretty(&json!({
            "ok": passed, "reverified": results, "execution": stats, "board": state,
        })).expect("serializable board"));
    } else if recovery {
        println!("{slug}: {}/{} fresh, {rechecked} rechecked, {unique_cmds} unique commands, {} ms",
            state["verified_fresh"], state["total"], stats["elapsed_ms"]);
        if !passed { println!("{}", format_gap_summary(state)); }
    } else {
        println!("{}", render_markdown(state));
    }
}

pub(super) fn reverify(root: &Path, slug: &str, args: &[String]) -> Result<i32, String> {
    let options = Options::parse(args)?;
    let recovery = has_flag(args, "--stale-only");
    let started = Instant::now();
    let requested_at = now_f64();
    let wait = if recovery { Duration::from_secs(options.timeout) } else { Duration::ZERO };
    let _fence = VerificationFence::acquire_wait(root, wait)?;
    let waited = started.elapsed().as_millis();
    let mut conn = connect(&db_path(root, slug)?)?;
    let (prior, rows, tree) = select_reverify_scope(root, slug, &conn, recovery, options.include_pending, requested_at)?;
    let plan = Plan::build(&rows, slug, &options)?;
    let cache = plan.execute(root, options.timeout, options.jobs, &tree)?;
    let proof = ProofContext { tree_sha: &tree, cache: Some(&cache), include_pending: options.include_pending };
    let (all_ok, results, state) = match prior {
        Some(board) if rows.is_empty() => (true, Vec::new(), board),
        _ => {
            let (ok, results) = reverify_results(root, slug, &mut conn, &rows, options.timeout, &proof)?;
            conn.execute("UPDATE boards SET updated_at = ?1 WHERE slug = ?2", params![now_f64(), slug])
                .map_err(|e| e.to_string())?;
            drop(conn);
            (ok, results, sync_markdown(root, slug)?)
        }
    };
    let passed = all_ok && state["passed"] == true;
    let stats = json!({
        "unique_commands": cache.len(), "requested_commands": plan.requested,
        "jobs": options.jobs, "elapsed_ms": started.elapsed().as_millis(),
        "stale_only": recovery, "wait_ms": waited,
    });
    print_reverify_outcome(slug, has_flag(args, "--json"), recovery, passed, rows.len(), cache.len(), &results, &stats, &state);
    Ok(if passed { 0 } else { 1 })
}

/// Re-run only previously verified executable proofs on a session's own stale board.
/// The hook never waits for a verifier already holding the fence.
pub fn refresh_stale_stop_proofs(root: &Path, session: &str, deadline: Instant) -> Result<Option<bool>, String> {
    let sid = safe_session(session);
    if sid.is_empty() || sid != session || Instant::now() >= deadline {
        return Ok(None);
    }
    let root = check_root(root)?;
    let Some(slug) = resolve_slug(&root, None, Some(&sid)) else { return Ok(None) };
    let _fence = VerificationFence::acquire(&root)?;
    if resolve_slug(&root, None, Some(&sid)).as_deref() != Some(&slug) {
        return Ok(None);
    }
    let mut conn = connect(&db_path(&root, &slug)?)?;
    let rows = fetch_all_specs(&conn)?;
    let board = evaluate_rows(&root, &slug, false, &conn, &rows)?;
    let Some(tree) = stale_executable_tree(&board, &sid) else { return Ok(None) };
    let rows: Vec<_> = rows.into_iter().zip(board["specs"].as_array().ok_or("missing board specs")?)
        .filter_map(|(row, spec)| (spec["stale"] == true).then_some(row)).collect();
    let plan = Plan::build(&rows, &slug, &Options::parse(&[])?)?;
    let cache = plan.execute_with_deadline(&root, DEFAULT_PROOF_TIMEOUT_SECS, 1, tree, Some(deadline))?;
    let proof = ProofContext { tree_sha: tree, cache: Some(&cache), include_pending: false };
    let (ok, _) = reverify_results(&root, &slug, &mut conn, &rows, DEFAULT_PROOF_TIMEOUT_SECS, &proof)?;
    drop(conn);
    let current = sync_markdown(&root, &slug)?;
    Ok(Some(ok && current["passed"] == true))
}

fn stale_executable_tree<'a>(board: &'a Value, sid: &str) -> Option<&'a str> {
    let stale = board["specs"].as_array()?.iter().filter(|spec| spec["stale"] == true);
    if board["session_id"] != sid || board["paused"] != false || board["lock_ok"] != true
        || ["open_ids", "blocked_ids", "tampered_ids"].iter().any(|key| board[*key] != json!([]))
        || board["stale_ids"] == json!([])
        || !stale.into_iter().all(|spec| matches!(spec["proof_kind"].as_str(), Some("cmd" | "test")))
    {
        return None;
    }
    board["current_tree_sha"].as_str()
}

const STOP_RECOVERY_TIMEOUT: &str = "automatic stale proof refresh exceeded its time limit";

fn command_timeout(timeout: u64, deadline: Option<Instant>) -> Result<u64, String> {
    let Some(end) = deadline else { return Ok(timeout) };
    let remaining = end.saturating_duration_since(Instant::now()).as_secs();
    if remaining == 0 { return Err(STOP_RECOVERY_TIMEOUT.into()); }
    Ok(timeout.min(remaining))
}

struct Task {
    command: String,
    dependencies: HashSet<usize>,
    success_dependencies: HashSet<usize>,
    consumers: Vec<Vec<(usize, bool)>>,
    resources: HashSet<String>,
    effect: Effect,
}

pub(super) struct Plan {
    tasks: Vec<Task>,
    order: Vec<usize>,
    pub(super) requested: usize,
}

impl Plan {
    pub(super) fn build(rows: &[SpecRow], slug: &str, options: &Options) -> Result<Self, String> {
        let (mut plan, indices) = Self::from_consumers(rows, slug, options.include_pending)?;
        plan.apply_execution_policy(&options.declarations, &indices)?;
        plan.order_and_fence()?;
        Ok(plan)
    }

    fn from_consumers(rows: &[SpecRow], slug: &str, include_pending: bool) -> Result<(Self, HashMap<String, usize>), String> {
        let mut tasks = Vec::<Task>::new();
        let mut indices = HashMap::<String, usize>::new();
        let mut requested = 0;
        for row in rows {
            if !executable_retry(row) && !receipt_matches_row(slug, row) && !(include_pending && unverified_open(row)) { continue; }
            let checks: Vec<Subcheck> = serde_json::from_str(&row.subchecks_json).map_err(|e| e.to_string())?;
            let commands = checks.iter().map(|c| (c.proof_cmd.as_str(), c.proof_kind == "test")).chain(
                matches!(row.proof_kind.as_str(), "cmd" | "test").then_some((row.proof_cmd.as_str(), row.proof_kind == "test")));
            let mut previous = None;
            let mut prerequisites = Vec::new();
            let mut independent = HashSet::new();
            independent.insert(row.proof_cmd.as_str());
            for check in &checks {
                if !independent.insert(&check.proof_cmd) {
                    return Err(format!("duplicate proof for subcheck {}", check.id));
                }
            }
            for (command, is_test) in commands {
                validate_proof_cmd(command)?;
                requested += 1;
                let index = if let Some(&index) = indices.get(command) {
                    index
                } else {
                    let index = tasks.len();
                    tasks.push(Task { command: command.into(), dependencies: HashSet::new(), success_dependencies: HashSet::new(), consumers: Vec::new(), resources: HashSet::new(), effect: Effect::Exclusive });
                    indices.insert(command.into(), index);
                    index
                };
                if let Some(dep) = previous {
                    tasks[index].dependencies.insert(dep);
                }
                tasks[index].consumers.push(prerequisites.clone());
                prerequisites.push((index, is_test));
                previous = Some(index);
            }
        }
        Ok((Self { tasks, order: Vec::new(), requested }, indices))
    }

    fn apply_execution_policy(&mut self, declarations: &[Declaration], indices: &HashMap<String, usize>) -> Result<(), String> {
        let mut declared = HashSet::new();
        for declaration in declarations {
            let index = *indices.get(&declaration.command).ok_or_else(|| format!("execution plan references unknown command {:?}", declaration.command))?;
            if !declared.insert(index) { return Err("duplicate execution plan command".into()); }
            let task = &mut self.tasks[index];
            task.effect = declaration.effect;
            for resource in &declaration.resources {
                if resource.trim().is_empty() { return Err("empty execution resource".into()); }
                task.resources.insert(resource.trim().to_ascii_lowercase());
            }
            for dep in &declaration.depends_on {
                let dep = *indices.get(dep).ok_or_else(|| format!("unknown proof dependency {dep:?}"))?;
                task.dependencies.insert(dep);
                task.success_dependencies.insert(dep);
            }
        }
        Ok(())
    }

    fn order_and_fence(&mut self) -> Result<(), String> {
        let mut incoming = Vec::with_capacity(self.tasks.len());
        let mut successors = vec![Vec::new(); self.tasks.len()];
        let mut ready = BinaryHeap::new();
        for (index, task) in self.tasks.iter().enumerate() {
            incoming.push(task.dependencies.len());
            if task.dependencies.is_empty() { ready.push(Reverse(index)); }
            for &dependency in &task.dependencies {
                successors[dependency].push(index);
            }
        }
        while let Some(Reverse(index)) = ready.pop() {
            self.order.push(index);
            for &successor in &successors[index] {
                incoming[successor] -= 1;
                if incoming[successor] == 0 { ready.push(Reverse(successor)); }
            }
        }
        if self.order.len() != self.tasks.len() {
            return Err("cyclic proof dependencies or incompatible execution ordering".into());
        }
        let mut previous_exclusive = None;
        let mut pending_readers = Vec::new();
        for &index in &self.order {
            let task = &mut self.tasks[index];
            task.dependencies.extend(previous_exclusive);
            if task.effect == Effect::Exclusive {
                task.dependencies.extend(pending_readers.drain(..));
                previous_exclusive = Some(index);
            } else {
                pending_readers.push(index);
            }
        }
        Ok(())
    }

    fn batch(&self, done: &HashSet<usize>, jobs: usize) -> Vec<usize> {
        let mut batch = Vec::new();
        let mut resources = HashSet::new();
        for &index in &self.order {
            let task = &self.tasks[index];
            if done.contains(&index) || !task.dependencies.is_subset(done) { continue; }
            if task.effect == Effect::Exclusive {
                if batch.is_empty() { batch.push(index); }
                break;
            }
            if task.resources.is_disjoint(&resources) {
                resources.extend(task.resources.iter().cloned());
                batch.push(index);
                if batch.len() == jobs { break; }
            }
        }
        batch
    }

    pub(super) fn execute(&self, root: &Path, timeout: u64, jobs: usize, tree: &str) -> Result<EvidenceCache, String> {
        self.execute_with_deadline(root, timeout, jobs, tree, None)
    }

    fn prerequisite_failed(&self, index: usize, cache: &EvidenceCache) -> bool {
        let task = &self.tasks[index];
        task.success_dependencies.iter().any(|dep| cache[&self.tasks[*dep].command].0 != 0)
            || task.consumers.iter().all(|prerequisites| {
                prerequisites.iter().any(|(dep, is_test)| {
                    let (rc, output) = &cache[&self.tasks[*dep].command];
                    *rc != 0 || (*is_test && !test_output_passed(output))
                })
            })
    }

    fn execute_with_deadline(&self, root: &Path, timeout: u64, jobs: usize, tree: &str, deadline: Option<Instant>) -> Result<EvidenceCache, String> {
        let mut cache = EvidenceCache::new();
        let mut captured_bytes = 0usize;
        let mut done = HashSet::new();
        while done.len() < self.tasks.len() {
            if compute_tree_fingerprint(root) != tree { return Err("tree changed during proof execution; evidence discarded".into()); }
            let ready = self.batch(&done, jobs);
            if ready.is_empty() { return Err("proof dependency scheduler made no progress".into()); }
            let mut batch = Vec::new();
            for index in ready {
                if self.prerequisite_failed(index, &cache) {
                    done.insert(index);
                    cache.insert(self.tasks[index].command.clone(), (125, "proof prerequisite failed; command not executed".into()));
                } else {
                    batch.push(index);
                }
            }
            let timeout = command_timeout(timeout, deadline)?;
            let results = thread::scope(|scope| {
                let handles: Vec<_> = batch.iter().map(|&index| {
                    let command = &self.tasks[index].command;
                    (index, scope.spawn(move || run_shell_with_timeout(command, root, timeout)))
                }).collect();
                handles.into_iter().map(|(index, handle)| handle.join().map(|output| (index, output)).map_err(|_| "proof execution worker panicked".to_string())).collect::<Result<Vec<_>, _>>()
            })?;
            if compute_tree_fingerprint(root) != tree { return Err("tree changed during proof execution; evidence discarded".into()); }
            for (index, result) in results {
                if deadline.is_some() && result.timed_out {
                    return Err(STOP_RECOVERY_TIMEOUT.into());
                }
                let output = result.evidence;
                captured_bytes += output.1.len();
                if captured_bytes > 128 * 1024 * 1024 {
                    return Err("proof output cache exceeded 128 MiB; reduce captured proof output".into());
                }
                done.insert(index);
                cache.insert(self.tasks[index].command.clone(), output);
            }
        }
        Ok(cache)
    }
}

#[cfg(test)]
mod efficiency_proof {
    use super::*;

    fn row(id: &str, command: &str) -> SpecRow {
        let receipt = json!({"kind":"cmd", "cmd":command, "exit_code":0, "output_sha256":"a".repeat(64)}).to_string();
        SpecRow { id:id.into(), title:id.into(), proof_kind:"cmd".into(), proof_cmd:command.into(), subchecks_json:"[]".into(), score:100, status:"verified".into(), gap_to_100:String::new(), next_action:String::new(), receipt_sha256:receipt_digest("board",id,"cmd",command,&receipt,"tree"), proof_receipt:receipt, verified_tree_sha:"tree".into(), rounds:1, block_evidence:String::new(), block_unblock:String::new() }
    }

    #[test]
    fn efficiency_proof_deduplicates_real_execution_and_keeps_decisions_separate() {
        let root = super::super::tests::mk_repo("efficiency");
        let command = "git rev-parse --show-toplevel";
        let rows = [row("S1", command), row("S2", command)];
        let options = Options::parse(&[]).unwrap();
        let plan = Plan::build(&rows, "board", &options).unwrap();
        let tree = compute_tree_fingerprint(&root);
        let evidence = plan.execute(&root, 5, 1, &tree).unwrap();
        assert_eq!(plan.requested, 2);
        assert_eq!(evidence.len(), 1);
        assert_eq!(run_evidence_cached(&root, "cmd", command, 5, Some(&evidence)).0, 0);
        assert_eq!(run_evidence_cached(&root, "test", command, 5, Some(&evidence)).0, 1);
        fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn stale_only_waits_for_verification_and_checks_critic_artifacts_outside_tree() {
        let root = super::super::tests::mk_repo("critic-recovery");
        let repo = root.to_str().unwrap();
        let init = [
            "init", "--root", repo, "--slug", "board", "--title", "Review report",
            "--spec", "S1|Independent review|critic:report.md",
        ].map(String::from);
        assert_eq!(run_cli_inner(&init).unwrap(), 0);
        let report = root.join(".scratch/report.md");
        fs::write(&report, "reviewed").unwrap();
        let verify = [
            "verify", "--root", repo, "--slug", "board", "--id", "S1",
            "--artifact", ".scratch/report.md", "--critic-verdict", "approve",
            "--critic-notes", "The report was reviewed and is complete.",
        ].map(String::from);
        assert_eq!(run_cli_inner(&verify).unwrap(), 0);
        let recover = || run_cli_inner(&["reverify-all", "--stale-only", "--root", repo, "--slug", "board", "--timeout", "5"].map(String::from));
        let fence = VerificationFence::acquire(&root).unwrap();
        assert!(VerificationFence::acquire(&root).is_err());
        let release = thread::spawn(move || {
            thread::sleep(Duration::from_millis(100));
            drop(fence);
        });
        assert_eq!(recover().unwrap(), 0);
        release.join().unwrap();
        fs::write(&report, "no longer approved").unwrap();
        assert_eq!(recover().unwrap(), 1);
        let db = connect(&db_path(&root, "board").unwrap()).unwrap();
        let row = fetch_spec_row(&db, "S1").unwrap().unwrap();
        assert_eq!(row.rounds, 2);
        assert!(row.gap_to_100.contains("fresh critic approval required"));
        drop(db);
        fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn stale_only_recovers_failed_commands_and_skips_fresh_or_unattempted_proofs() {
        let root = super::super::tests::mk_repo("proof-recovery");
        let repo = root.to_str().unwrap();
        let init = [
            "init", "--root", repo, "--slug", "board", "--title", "Recover changed proofs",
            "--spec", "S1|First deliverable|cmd:git rev-parse HEAD >> .scratch/runs.txt",
            "--spec", "S2|Second deliverable|cmd:git grep -q VALUE=2 -- app.txt",
            "--spec", "S3|Unattempted proof|cmd:git rev-parse HEAD >> .scratch/unrequested.txt",
        ].map(String::from);
        assert_eq!(run_cli_inner(&init).unwrap(), 0);
        let verify = |id| run_cli_inner(&["verify", "--root", repo, "--slug", "board", "--id", id].map(String::from)).unwrap();
        let recover = || run_cli_inner(&["reverify-all", "--stale-only", "--root", repo, "--slug", "board"].map(String::from));
        let runs = || fs::read_to_string(root.join(".scratch/runs.txt")).unwrap().lines().count();
        assert_eq!(verify("S1"), 0);
        assert_eq!(verify("S2"), 1);
        assert_eq!(recover().unwrap(), 1);
        assert_eq!(runs(), 1);
        fs::write(root.join("app.txt"), "VALUE=2\n").unwrap();
        assert_eq!(recover().unwrap(), 1, "S3 still needs its first explicit verification");
        assert_eq!(runs(), 2);
        assert!(!root.join(".scratch/unrequested.txt").exists());
        assert_eq!(verify("S3"), 0);
        assert_eq!(recover().unwrap(), 0);
        assert_eq!(runs(), 2);
        let db = connect(&db_path(&root, "board").unwrap()).unwrap();
        let rows = fetch_all_specs(&db).unwrap();
        assert_eq!(rows.iter().map(|row| row.rounds).collect::<Vec<_>>(), [2, 3, 1]);
        db.execute("UPDATE specs SET proof_cmd = 'git rev-parse HEAD >> .scratch/tampered.txt' WHERE id='S1'", []).unwrap();
        drop(db);
        assert!(recover().is_err());
        assert!(!root.join(".scratch/tampered.txt").exists());
        fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn efficiency_proof_reverifies_real_board_once_and_writes_individual_receipts() {
        let root = super::super::tests::mk_repo("board-efficiency");
        let command = "git rev-parse HEAD >> .scratch/proof-runs.txt";
        let init = vec![
            "init".into(), "--root".into(), root.to_string_lossy().into_owned(),
            "--slug".into(), "board".into(), "--title".into(), "Shared command proof".into(),
            "--spec".into(), format!("S1|First deliverable|cmd:{command}"),
            "--spec".into(), format!("S2|Second deliverable|cmd:{command}"),
        ];
        assert_eq!(run_cli_inner(&init).unwrap(), 0);
        for id in ["S1", "S2"] {
            let args = ["verify", "--root", root.to_str().unwrap(), "--slug", "board", "--id", id].map(String::from);
            assert_eq!(run_cli_inner(&args).unwrap(), 0);
        }
        fs::write(root.join(".scratch/proof-runs.txt"), "").unwrap();
        let args = ["reverify-all", "--root", root.to_str().unwrap(), "--slug", "board", "--json"].map(String::from);
        assert_eq!(run_cli_inner(&args).unwrap(), 0);
        assert_eq!(fs::read_to_string(root.join(".scratch/proof-runs.txt")).unwrap().lines().count(), 1);
        let conn = connect(&db_path(&root, "board").unwrap()).unwrap();
        let rows = fetch_all_specs(&conn).unwrap();
        assert!(rows.iter().all(|r| r.score == 100 && r.rounds == 2 && receipt_matches_row("board", r)));
        assert_ne!(rows[0].receipt_sha256, rows[1].receipt_sha256);
        conn.execute("UPDATE specs SET proof_receipt = '{}' WHERE id = 'S1'", []).unwrap();
        drop(conn);
        fs::write(root.join(".scratch/proof-runs.txt"), "").unwrap();
        assert_eq!(run_cli_inner(&args).unwrap(), 1);
        let conn = connect(&db_path(&root, "board").unwrap()).unwrap();
        let invalid = fetch_spec_row(&conn, "S1").unwrap().unwrap();
        let valid = fetch_spec_row(&conn, "S2").unwrap().unwrap();
        assert!(invalid.score < 100 && invalid.proof_receipt.is_empty());
        assert!(valid.score == 100 && receipt_matches_row("board", &valid));
        assert_eq!(fs::read_to_string(root.join(".scratch/proof-runs.txt")).unwrap().lines().count(), 1);
        drop(conn);
        assert!(fence_reason(&root).is_none());
        fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn efficiency_proof_cached_receipts_remain_bound_when_tree_drifts() {
        let root = super::super::tests::mk_repo("receipt-tree-binding");
        let command = "git rev-parse HEAD";
        let init = vec![
            "init".into(), "--root".into(), root.to_string_lossy().into_owned(),
            "--slug".into(), "board".into(), "--title".into(), "Original tree binding".into(),
            "--spec".into(), format!("S1|Original execution tree|cmd:{command}"),
        ];
        assert_eq!(run_cli_inner(&init).unwrap(), 0);
        let args = ["verify", "--root", root.to_str().unwrap(), "--slug", "board", "--id", "S1"].map(String::from);
        assert_eq!(run_cli_inner(&args).unwrap(), 0);
        let fence = VerificationFence::acquire(&root).unwrap();
        let mut conn = connect(&db_path(&root, "board").unwrap()).unwrap();
        let rows = fetch_all_specs(&conn).unwrap();
        let tree = compute_tree_fingerprint(&root);
        let plan = Plan::build(&rows, "board", &Options::parse(&[]).unwrap()).unwrap();
        let cache = plan.execute(&root, 5, 1, &tree).unwrap();
        fs::write(root.join("app.txt"), "Changed after proof execution\n").unwrap();
        let proof = ProofContext { tree_sha: &tree, cache: Some(&cache), include_pending: false };
        assert!(reverify_results(&root, "board", &mut conn, &rows, 5, &proof).is_err());
        let stored = fetch_spec_row(&conn, "S1").unwrap().unwrap();
        assert_eq!(stored.verified_tree_sha, tree);
        assert!(receipt_matches_row("board", &stored));
        assert_ne!(stored.verified_tree_sha, compute_tree_fingerprint(&root));
        assert_eq!(evaluate_board(&root, "board", false).unwrap()["verified_fresh"], 0);
        drop(conn);
        drop(fence);
        fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn efficiency_proof_shared_parent_waits_for_all_distinct_prerequisites() {
        let root = super::super::tests::mk_repo("shared-parent-order");
        let parent = "git rev-parse HEAD >> .scratch/shared-parent-runs.txt";
        let first = "git rev-parse HEAD >> .scratch/first-prerequisite-runs.txt";
        let second = "git diff --quiet -- app.txt";
        let init = vec![
            "init".into(), "--root".into(), root.to_string_lossy().into_owned(),
            "--slug".into(), "board".into(), "--title".into(), "Shared parent independent checks".into(),
            "--spec".into(), format!("S1|First parent consumer|cmd:{parent}"),
            "--subcheck".into(), format!("S1|C1|First prerequisite|cmd:{first}"),
            "--spec".into(), format!("S2|Second parent consumer|cmd:{parent}"),
            "--subcheck".into(), format!("S2|C2|Second prerequisite|cmd:{second}"),
        ];
        assert_eq!(run_cli_inner(&init).unwrap(), 0);
        for id in ["S1", "S2"] {
            let args = ["verify", "--root", root.to_str().unwrap(), "--slug", "board", "--id", id].map(String::from);
            assert_eq!(run_cli_inner(&args).unwrap(), 0);
        }
        fs::write(root.join(".scratch/shared-parent-runs.txt"), "").unwrap();
        fs::write(root.join(".scratch/first-prerequisite-runs.txt"), "").unwrap();
        fs::write(root.join("app.txt"), "Changed before revalidation\n").unwrap();
        let args = ["reverify-all", "--root", root.to_str().unwrap(), "--slug", "board"].map(String::from);
        assert_eq!(run_cli_inner(&args).unwrap(), 1);
        assert_eq!(fs::read_to_string(root.join(".scratch/shared-parent-runs.txt")).unwrap().lines().count(), 1);
        assert_eq!(fs::read_to_string(root.join(".scratch/first-prerequisite-runs.txt")).unwrap().lines().count(), 1);
        let conn = connect(&db_path(&root, "board").unwrap()).unwrap();
        let passing = fetch_spec_row(&conn, "S1").unwrap().unwrap();
        let failing = fetch_spec_row(&conn, "S2").unwrap().unwrap();
        assert!(passing.score == 100 && receipt_matches_row("board", &passing));
        assert!(failing.score < 100 && failing.proof_receipt.is_empty());
        let checks: Vec<Subcheck> = serde_json::from_str(&failing.subchecks_json).unwrap();
        assert!(!checks[0].passed);
        drop(conn);
        fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn efficiency_proof_future_index_dependencies_order_before_exclusive_barriers() {
        let root = super::super::tests::mk_repo("future-dependency");
        fs::create_dir_all(root.join(".scratch")).unwrap();
        let parent = "git rev-parse HEAD >> .scratch/future-parent-runs.txt";
        let prerequisite = "git rev-parse HEAD > .scratch/future-parent-runs.txt";
        let rows = [row("S1", parent), row("S2", prerequisite)];
        let mut options = Options::parse(&[]).unwrap();
        options.declarations.push(Declaration {
            command: parent.into(), depends_on: vec![prerequisite.into()], ..Default::default()
        });
        let plan = Plan::build(&rows, "board", &options).unwrap();
        let evidence = plan.execute(&root, 5, 2, &compute_tree_fingerprint(&root)).unwrap();
        assert!(evidence.values().all(|(rc, _)| *rc == 0));
        assert_eq!(fs::read_to_string(root.join(".scratch/future-parent-runs.txt")).unwrap().lines().count(), 2);
        fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn efficiency_proof_rejects_real_cycles_before_execution() {
        let first = "git rev-parse HEAD";
        let second = "git status --porcelain";
        let rows = [row("S1", first), row("S2", second)];
        for effect in [Effect::Exclusive, Effect::ReadOnly] {
            let options = Options {
                jobs: 2, timeout: 5, include_pending: false,
                declarations: vec![
                    Declaration { command: first.into(), depends_on: vec![second.into()], effect, ..Default::default() },
                    Declaration { command: second.into(), depends_on: vec![first.into()], effect, ..Default::default() },
                ],
            };
            let error = Plan::build(&rows, "board", &options).err().unwrap();
            assert!(error.contains("cyclic proof dependencies"));
        }
    }

    #[test]
    fn efficiency_proof_failed_dependencies_do_not_suppress_independent_proofs() {
        let root = super::super::tests::mk_repo("dependencies");
        let rows = [row("S1", "git rev-parse --verify refs/heads/missing-efficiency-proof"),
            row("S2", "git rev-parse HEAD"), row("S3", "git status --porcelain")];
        let mut options = Options::parse(&[]).unwrap();
        options.declarations.push(Declaration {
            command: rows[1].proof_cmd.clone(), depends_on: vec![rows[0].proof_cmd.clone()],
            ..Default::default()
        });
        let plan = Plan::build(&rows, "board", &options).unwrap();
        let evidence = plan.execute(&root, 5, 1, &compute_tree_fingerprint(&root)).unwrap();
        assert_ne!(evidence[&rows[0].proof_cmd].0, 0);
        assert_eq!(evidence[&rows[1].proof_cmd].0, 125);
        assert_eq!(evidence[&rows[2].proof_cmd].0, 0);
        fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn efficiency_proof_failed_subcheck_does_not_poison_shared_command() {
        let root = super::super::tests::mk_repo("shared-decision");
        let command = "git rev-parse HEAD";
        let failed_command = "git rev-parse --verify refs/heads/missing-efficiency-proof";
        let mut first = row("S1", command);
        let checks = [Subcheck { id:"C1".into(), label:"Independent prerequisite".into(),
            passed:true, proof_kind:"cmd".into(), proof_cmd:failed_command.into() }];
        first.subchecks_json = serde_json::to_string(&checks).unwrap();
        let mut receipt: Value = serde_json::from_str(&first.proof_receipt).unwrap();
        receipt["subchecks"] = json!([{"id":"C1","kind":"cmd","cmd":failed_command,"output_sha256":"a".repeat(64)}]);
        first.proof_receipt = receipt.to_string();
        first.receipt_sha256 = receipt_digest("board", "S1", "cmd", command, &first.proof_receipt, "tree");
        let second = row("S2", command);
        let plan = Plan::build(&[first.clone(), second], "board", &Options::parse(&[]).unwrap()).unwrap();
        let evidence = plan.execute(&root, 5, 1, &compute_tree_fingerprint(&root)).unwrap();
        assert_eq!(evidence[command].0, 0);
        let mut checks = checks.to_vec();
        assert!(execute_subchecks(&root, &first, &mut checks, 5, Some(&evidence)).is_err());
        assert!(!checks[0].passed);
        assert_eq!(run_evidence_cached(&root, "cmd", command, 5, Some(&evidence)).0, 0);
        fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn efficiency_proof_requires_safe_effects_and_disjoint_resources() {
        let rows = [row("S1", "git status --porcelain"), row("S2", "git rev-parse HEAD")];
        let mut options = Options::parse(&[]).unwrap();
        let serial = Plan::build(&rows, "board", &options).unwrap();
        assert_eq!(serial.batch(&HashSet::new(), 2), vec![0]);
        options.declarations = rows.iter().map(|r| Declaration { command:r.proof_cmd.clone(), effect:Effect::ReadOnly, ..Default::default() }).collect();
        let parallel = Plan::build(&rows, "board", &options).unwrap();
        assert_eq!(parallel.batch(&HashSet::new(), 2), vec![0,1]);
        let root = super::super::tests::mk_repo("parallel");
        let evidence = parallel.execute(&root, 5, 2, &compute_tree_fingerprint(&root)).unwrap();
        assert_eq!(evidence.len(), 2);
        assert!(evidence.values().all(|(rc, _)| *rc == 0));
        fs::remove_dir_all(root).unwrap();
        for declaration in &mut options.declarations { declaration.resources.push("compiler".into()); }
        assert_eq!(Plan::build(&rows, "board", &options).unwrap().batch(&HashSet::new(), 2), vec![0]);
        options.declarations[0].depends_on.push(rows[1].proof_cmd.clone());
        options.declarations[1].depends_on.push(rows[0].proof_cmd.clone());
        assert!(Plan::build(&rows, "board", &options).is_err());
    }

    #[test]
    fn efficiency_proof_rejects_invalid_options_and_mutated_tree() {
        let incompatible = ["--execution-plan", "plan.json", "--stale-only"].map(String::from);
        assert!(Options::parse(&incompatible).err().unwrap().contains("full dependency set"));
        for args in [vec!["--jobs","0"], vec!["--jobs"], vec!["--unknown"], vec!["--timeout","wat"]] {
            assert!(Options::parse(&args.into_iter().map(String::from).collect::<Vec<_>>()).is_err());
        }
        let root = super::super::tests::mk_repo("unstable");
        let command = "git rev-parse HEAD";
        let plan = Plan::build(&[row("S1",command)], "board", &Options::parse(&[]).unwrap()).unwrap();
        let tree = compute_tree_fingerprint(&root);
        fs::write(root.join("app.txt"), "changed").unwrap();
        assert!(plan.execute(&root,5,1,&tree).is_err());
        fs::remove_dir_all(root).unwrap();
    }
}
