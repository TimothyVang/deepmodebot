use super::*;

#[derive(Debug, Clone)]
pub struct ImproveState {
    pub idx: usize,
    pub cycle: usize,
    pub audit_text: String,
    pub changed: Vec<String>,
    pub stages_done: Vec<String>,
    pub initial_findings: usize,
    pub completed: bool,
    pub ratchet_baseline: Option<crate::improve_ratchet::CycleBaseline>,
}

impl Default for ImproveState {
    fn default() -> Self {
        Self {
            idx: 0,
            cycle: 1,
            audit_text: String::new(),
            changed: Vec::new(),
            stages_done: Vec::new(),
            initial_findings: 0,
            completed: false,
            ratchet_baseline: None,
        }
    }
}

impl ImproveState {
    pub fn fresh_cycle1() -> Self {
        Self::default()
    }
}

pub struct ImproveRatchetConfig {
    pub enabled: bool,
    pub strict_net_negative: bool,
}

impl ImproveRatchetConfig {
    pub fn from_inputs(
        fields: &BTreeMap<String, String>,
        ratchet_flag: bool,
        net_negative_flag: bool,
    ) -> Self {
        let fm = fields.get("ratchet").map(|s| s.trim().to_ascii_lowercase()).unwrap_or_default();
        let fm_off = matches!(fm.as_str(), "false" | "0" | "no" | "off");
        let fm_strict = fm == "strict" || fm == "net-negative";
        let fm_on = fm_strict || matches!(fm.as_str(), "true" | "1" | "yes");
        let enabled = ratchet_flag || (fm_on && !fm_off);
        Self {
            enabled,
            strict_net_negative: net_negative_flag || (fm_strict && !fm_off),
        }
    }
}

pub enum ImproveAdvance {
    NextStage,
    Completed,
    RatchetRejected(String),
}

pub struct ImproveCycleCtx<'a> {
    pub root: &'a Path,
    pub run_id: &'a str,
    pub log_dir: &'a Path,
    pub own: &'a HashSet<String>,
    pub slop_skip: &'a HashSet<String>,
    pub protect: &'a [String],
    pub improve_cycles: usize,
    pub ratchet_cfg: &'a ImproveRatchetConfig,
}

fn check_cycle_ratchet(
    ctx: &ImproveCycleCtx<'_>,
    cycle: usize,
    changed: &[String],
    baseline: Option<&crate::improve_ratchet::CycleBaseline>,
) -> Result<(), String> {
    if !ctx.ratchet_cfg.enabled {
        return Ok(());
    }
    let Some(bl) = baseline else {
        return Ok(());
    };
    let Some(base_metrics) = bl.metrics.as_ref() else {
        return Ok(());
    };
    let floor = crate::improve_ratchet::load_ratchet_floor(ctx.root)?;
    let after = crate::improve_ratchet::measure_repo_metrics(ctx.root);
    let verdict = crate::improve_ratchet::evaluate_ratchet(
        base_metrics,
        &after,
        floor.as_ref(),
        ctx.ratchet_cfg.strict_net_negative,
    );
    if !verdict.passed {
        crate::improve_ratchet::revert_to_baseline(ctx.root, bl, ctx.protect)?;
        crate::improve_ratchet::record_cycle_memory(ctx.root, ctx.run_id, cycle, false, &verdict, changed);
        let why = verdict.reason.unwrap_or_else(|| "ratchet regression".to_string());
        return Err(format!("Ratchet rejected cycle {cycle}: {why} ({})", verdict.summary));
    }
    crate::improve_ratchet::tighten_ratchet_floor(ctx.root, &after)?;
    crate::improve_ratchet::record_cycle_memory(ctx.root, ctx.run_id, cycle, true, &verdict, changed);
    Ok(())
}

pub fn advance_improve_stage(
    ctx: &ImproveCycleCtx<'_>,
    improve_state: &mut ImproveState,
    cycle_start_files: &mut BTreeMap<String, String>,
) -> ImproveAdvance {
    let s_idx = improve_state.idx;
    let cur_files = snapshot_files(ctx.root, ctx.own);
    let changed = changed_paths(cycle_start_files, &cur_files);
    if s_idx < 2 {
        let s_name = IMPROVE_STAGES[s_idx];
        improve_state.stages_done.push(format!("c{}:{s_name}", improve_state.cycle));
        improve_state.changed = changed;
        improve_state.idx = s_idx + 1;
        let _ = save_improve_checkpoint(ctx.log_dir, ctx.root, ctx.own, improve_state, cycle_start_files, false);
        return ImproveAdvance::NextStage;
    }
    if let Err(reason) = check_cycle_ratchet(
        ctx,
        improve_state.cycle,
        &changed,
        improve_state.ratchet_baseline.as_ref(),
    ) {
        let prefix = format!("c{}:", improve_state.cycle);
        improve_state.stages_done.retain(|s| !s.starts_with(&prefix));
        improve_state.idx = 0;
        improve_state.changed.clear();
        let _ = save_improve_checkpoint(ctx.log_dir, ctx.root, ctx.own, improve_state, cycle_start_files, false);
        return ImproveAdvance::RatchetRejected(reason);
    }
    improve_state.stages_done.push(format!("c{}:{}", improve_state.cycle, IMPROVE_STAGES[2]));
    improve_state.changed = changed;
    if improve_state.cycle < ctx.improve_cycles {
        improve_state.cycle += 1;
        improve_state.idx = 0;
        improve_state.changed.clear();
        *cycle_start_files = cur_files;
        improve_state.ratchet_baseline = ctx
            .ratchet_cfg
            .enabled
            .then(|| crate::improve_ratchet::CycleBaseline::capture(ctx.root));
        let (_, audit_text) = collect_project_audit(ctx.root, &audit_repo(ctx.root), ctx.slop_skip);
        improve_state.audit_text = audit_text;
        let _ = save_improve_checkpoint(ctx.log_dir, ctx.root, ctx.own, improve_state, cycle_start_files, false);
        return ImproveAdvance::NextStage;
    }
    let _ = save_improve_checkpoint(ctx.log_dir, ctx.root, ctx.own, improve_state, cycle_start_files, true);
    ImproveAdvance::Completed
}

pub fn build_stage_directive(
    stage_idx: usize,
    cycle: usize,
    total_cycles: usize,
    audit_text: &str,
    changed_files: &[String],
) -> String {
    let idx = stage_idx.min(IMPROVE_STAGES.len() - 1);
    let (name, directive) = STAGE_DIRECTIVES[idx];
    let mut parts = vec![format!(
        "=== 3-STAGE IMPROVE LOOP (cycle {cycle}/{total_cycles}, stage {}/3: {name}) ===",
        idx + 1
    )];
    parts.push(directive.to_string());
    if !changed_files.is_empty() {
        let listed: Vec<String> = changed_files.iter().take(25).cloned().collect();
        parts.push(format!("Files modified in this cycle: {}", listed.join(", ")));
    }
    if !audit_text.trim().is_empty() {
        parts.push(format!("Project audit snapshot:\n{}", audit_text.trim()));
    }
    parts.push("=================================================================\n".to_string());
    parts.join("\n")
}

fn is_audit_skipped(file: &str, skip: &HashSet<String>) -> bool {
    let key = normcase_key(file);
    skip.iter().any(|s| key.starts_with(&normcase_key(s)))
}

pub fn collect_project_audit(
    root: &Path,
    audit_report: &Value,
    skip: &HashSet<String>,
) -> (Vec<String>, String) {
    let mut items: Vec<String> = audit_report
        .get("gaps")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .filter_map(Value::as_str)
        .map(|s| format!("[audit-gap] {s}"))
        .collect();
    let gr = scan_guardrails(root, false, None, &[], true, false);
    items.extend(
        gr.findings
            .iter()
            .take(40)
            .filter(|f| !is_audit_skipped(&f.file, skip))
            .map(|f| format!("[guardrail/{}:{}] {}:{} — {}", f.severity, f.rule, f.file, f.line, f.message)),
    );
    let (_, gap_findings) = scan_repo_gaps(root);
    items.extend(
        gap_findings
            .iter()
            .take(40)
            .filter(|gf| !is_audit_skipped(&gf.file, skip))
            .map(|gf| format!("[gap/{}:{}] {}:{} — {}", gf.severity, gf.rule, gf.file, gf.line, gf.message)),
    );
    if items.len() < 15 {
        items.extend(crate::improve_ratchet::collect_deep_backlog(root, skip));
    }
    let text = if items.is_empty() {
        "No static gaps or guardrail findings detected; focus on deep behavioral robustness, edge-case tests, and clarity.".to_string()
    } else {
        items.iter().take(50).map(|i| format!("- {i}")).collect::<Vec<_>>().join("\n")
    };
    (items, text)
}

pub fn build_guardrail_block(
    root: &Path,
    stage: &str,
    output: &str,
    code: Option<i32>,
) -> String {
    if code == Some(0) {
        return String::new();
    }
    let report = scan_guardrails(root, false, None, &[], false, false);
    let tuples: Vec<(String, String, String)> = report
        .findings
        .iter()
        .map(|f| (f.severity.clone(), f.rule.clone(), f.message.clone()))
        .collect();
    let compiled = compile_guardrail_prompt(&tuples, output, stage, Some(root), 8);
    if compiled.trim().is_empty() {
        String::new()
    } else {
        format!("\n{compiled}\n")
    }
}

pub fn snapshot_files(root: &Path, skip: &HashSet<String>) -> BTreeMap<String, String> {
    let skip_names: HashSet<String> = SLOP_SKIP_DIRS.iter().map(|s| (*s).to_string()).collect();
    let mut snap = BTreeMap::new();
    for rel in walk_files(root, ".", skip, false, &skip_names) {
        let full = root.join(&rel);
        if is_symlink_or_junction(&full) || !full.is_file() {
            continue;
        }
        if let Ok(meta) = fs::symlink_metadata(&full) {
            if meta.len() > 16_777_216 {
                continue;
            }
        }
        if let Ok(bytes) = fs::read(&full) {
            snap.insert(rel, sha256_hex(&bytes));
        }
    }
    snap
}

pub fn changed_paths(
    before: &BTreeMap<String, String>,
    after: &BTreeMap<String, String>,
) -> Vec<String> {
    changed_keys(before, after)
}

pub fn save_improve_checkpoint(
    log_dir: &Path,
    root: &Path,
    skip: &HashSet<String>,
    state: &ImproveState,
    cycle_start_files: &BTreeMap<String, String>,
    completed: bool,
) -> Result<PathBuf, String> {
    fs::create_dir_all(log_dir).map_err(|e| format!("create log dir failed: {e}"))?;
    let cur = snapshot_files(root, skip);
    let payload = json!({
        "schema_version": 1,
        "updated_at": now_iso_utc(),
        "idx": state.idx,
        "cycle": state.cycle,
        "stage": IMPROVE_STAGES[state.idx.min(2)],
        "stages_done": state.stages_done,
        "initial_findings": state.initial_findings,
        "changed": changed_paths(cycle_start_files, &cur),
        "completed": completed,
        "cycle_start_files": cycle_start_files,
        "ratchet_baseline": state.ratchet_baseline,
    });
    let dest = log_dir.join("improve-checkpoint.json");
    let encoded = format!("{}\n", serde_json::to_string_pretty(&payload).unwrap_or_default());
    atomic_write_text_contained(&dest, &encoded, log_dir)?;
    Ok(dest)
}

pub fn load_improve_checkpoint(
    log_dir: &Path,
) -> Option<(ImproveState, BTreeMap<String, String>)> {
    let path = log_dir.join("improve-checkpoint.json");
    let raw = fs::read_to_string(&path).ok()?;
    let val: Value = serde_json::from_str(&raw).ok()?;
    if val.get("completed").and_then(Value::as_bool).unwrap_or(false) {
        return None;
    }
    let idx = val.get("idx").and_then(Value::as_u64).unwrap_or(0) as usize;
    let cycle = val.get("cycle").and_then(Value::as_u64).unwrap_or(1).max(1) as usize;
    let stages_done = val
        .get("stages_done")
        .and_then(Value::as_array)
        .map(|a| a.iter().filter_map(Value::as_str).map(String::from).collect())
        .unwrap_or_default();
    let changed = val
        .get("changed")
        .and_then(Value::as_array)
        .map(|a| a.iter().filter_map(Value::as_str).map(String::from).collect())
        .unwrap_or_default();
    let initial_findings = val
        .get("initial_findings")
        .and_then(Value::as_u64)
        .unwrap_or(0) as usize;
    let mut cycle_start = BTreeMap::new();
    if let Some(obj) = val.get("cycle_start_files").and_then(Value::as_object) {
        for (k, v) in obj {
            if let Some(h) = v.as_str() {
                cycle_start.insert(k.clone(), h.to_string());
            }
        }
    }
    let ratchet_baseline = val
        .get("ratchet_baseline")
        .filter(|v| v.is_object())
        .and_then(|v| serde_json::from_value(v.clone()).ok());
    Some((
        ImproveState {
            idx: idx.min(2),
            cycle,
            audit_text: String::new(),
            changed,
            stages_done,
            initial_findings,
            completed: false,
            ratchet_baseline,
        },
        cycle_start,
    ))
}

pub fn ensure_improve_goal(
    target: Option<&Path>,
    cycles: usize,
    max_cost: Option<&str>,
    max_iterations: Option<usize>,
) -> Result<PathBuf, String> {
    if let Some(t) = target {
        if t.is_file() {
            return Ok(t.to_path_buf());
        }
    }
    let base = target.unwrap_or_else(|| Path::new("."));
    let root = project_root(base)?;
    ensure_scratch_gitignore(&root)?;
    let report = audit_repo(&root);
    let goals_dir = root.join(".scratch/goals");
    fs::create_dir_all(&goals_dir).map_err(|e| format!("create goals dir failed: {e}"))?;
    let goal_path = goals_dir.join("improve-3loop.md");
    let rec = &report["recommended"];
    let mut check_cmd = rec["check"].as_str().unwrap_or("true").to_string();
    if check_cmd == "false" {
        check_cmd = "true".to_string();
    }
    let max_iter = max_iterations.unwrap_or((cycles * 6).max(6));
    let cost = max_cost.unwrap_or("2");
    let mut lines = vec![
        "---".to_string(),
        "goal: Run 3-stage deep improvement loop (audit/build -> critique/harden -> simplify/prove)".to_string(),
        "mode: improve".to_string(),
        format!("cycles: {cycles}"),
    ];
    if let Some(fc) = rec.get("fast_check").and_then(Value::as_str).filter(|s| !s.is_empty()) {
        lines.push(format!("fast_check: {fc}"));
    }
    lines.push(format!("check: {check_cmd}"));
    lines.push(format!("protect: {}", rec["protect"].as_str().unwrap_or("none")));
    lines.push("protect_configs: true".to_string());
    lines.push("forbid_slop: true".to_string());
    lines.push("forbid_reward_hacks: true".to_string());
    lines.push(format!("max_iterations: {max_iter}"));
    lines.push(format!("max_cost_usd: {cost}"));
    lines.push("stall_after: 3".to_string());
    lines.push("---".to_string());
    lines.push("Execute each stage cleanly and verify with real checks.".to_string());
    lines.push(String::new());
    atomic_write_text_contained(&goal_path, &lines.join("\n"), &root)?;
    Ok(goal_path)
}
