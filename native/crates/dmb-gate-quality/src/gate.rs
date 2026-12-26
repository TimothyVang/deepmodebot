use super::*;

pub(crate) fn is_symlink(path: &Path) -> bool {
    fs::symlink_metadata(path)
        .map(|m| m.file_type().is_symlink())
        .unwrap_or(false)
}

pub fn code_quality_enabled(root: &Path) -> bool {
    if let Ok(v) = std::env::var("DEEPMODEBOT_CODE_QUALITY") {
        let low = v.trim().to_ascii_lowercase();
        if matches!(low.as_str(), "0" | "false" | "off") {
            return false;
        }
    }
    let cfg_path = root.join(".deepmodebot.json");
    if cfg_path.is_file() && !is_symlink(&cfg_path) {
        if let Ok(raw) = fs::read_to_string(&cfg_path) {
            if let Ok(val) = serde_json::from_str::<Value>(&raw) {
                if val.get("codeQuality").and_then(Value::as_bool) == Some(false) {
                    return false;
                }
            }
        }
    }
    true
}

pub(crate) fn state_dir(root: &Path, create: bool) -> Result<PathBuf, String> {
    if is_symlink(root) {
        return Err(format!("refusing symlinked root: {}", root.display()));
    }
    let scratch = root.join(".scratch");
    if is_symlink(&scratch) {
        return Err(format!(
            "refusing symlinked .scratch dir: {}",
            scratch.display()
        ));
    }
    let cq_dir = scratch.join("code-quality");
    if is_symlink(&cq_dir) {
        return Err(format!(
            "refusing symlinked code-quality dir: {}",
            cq_dir.display()
        ));
    }
    if create {
        fs::create_dir_all(&scratch).map_err(|e| format!("mkdir .scratch: {e}"))?;
        let gi = scratch.join(".gitignore");
        if !gi.exists() {
            let _ = fs::write(&gi, "*\n");
        }
        fs::create_dir_all(&cq_dir).map_err(|e| format!("mkdir code-quality: {e}"))?;
    }
    Ok(cq_dir)
}

fn sha256_text(text: Option<&str>) -> String {
    let Some(s) = text else {
        return "MISSING".to_string();
    };
    let norm = s.replace("\r\n", "\n");
    sha256_hex(norm.as_bytes())
}

pub(crate) fn compute_code_tree_sha(
    root: &Path,
    base: Option<&str>,
    files: &[String],
    staged: bool,
) -> String {
    let mut sorted: Vec<&str> = files.iter().map(String::as_str).collect();
    sorted.sort_unstable();
    let checkout = real_path(root);
    let revision = base.map(|reference| {
        dmb_git(root, &["rev-parse", "--verify", "--end-of-options", reference]).stdout
    }).unwrap_or_default();
    let mut buf = format!("checkout:{checkout:?}\nbase:{}\nmode:{}\n",
        revision.trim(), if staged { "staged" } else { "worktree" });
    let base_blobs = read_git_blobs(root, base, &sorted);
    let head_blobs = read_head_sources(root, &sorted, staged);
    for (rel, (b_src, h_src)) in sorted
        .into_iter()
        .zip(base_blobs.into_iter().zip(head_blobs))
    {
        let b_hash = sha256_text(b_src.as_deref());
        let h_hash = sha256_text(h_src.as_deref());
        buf.push_str(&format!("{rel}|{b_hash}|{h_hash}\n"));
    }
    sha256_hex(buf.as_bytes())
}

fn staged_differs_from_worktree(root: &Path, include_tests: bool) -> bool {
    let mut staged_files = changed_files(root, None, true, &[]);
    if !include_tests {
        staged_files.retain(|f| !is_test_path(f));
    }
    let rel_refs: Vec<&str> = staged_files.iter().map(String::as_str).collect();
    let idx_blobs = read_head_sources(root, &rel_refs, true);
    let wt_blobs = read_head_sources(root, &rel_refs, false);
    for (idx_opt, wt_opt) in idx_blobs.into_iter().zip(wt_blobs) {
        let idx_src = idx_opt.unwrap_or_default().replace("\r\n", "\n");
        let wt_src = wt_opt.unwrap_or_default().replace("\r\n", "\n");
        if idx_src != wt_src {
            return true;
        }
    }
    false
}

fn receipt_digest(
    code_tree_sha: &str,
    mode: &str,
    staged: bool,
    base: &str,
    files: &[String],
) -> String {
    let mut sorted: Vec<&str> = files.iter().map(String::as_str).collect();
    sorted.sort_unstable();
    let files_json = json_array_ascii(&sorted);
    let payload = format!(
        "dmb-cq-receipt-v1|{code_tree_sha}|{mode}|{}|{base}|{files_json}",
        usize::from(staged)
    );
    sha256_hex(payload.as_bytes())
}

pub(crate) fn ack_digest(fn_key: &str, metrics: &DiffMetricValues, reason: &str) -> String {
    let m_json = format!(
        "{{\"cognitive\":{},\"cyclomatic\":{},\"exits\":{},\"nesting\":{},\"npath\":{}}}",
        metrics.cognitive, metrics.cyclomatic, metrics.exits, metrics.nesting, metrics.npath
    );
    let payload = format!("dmb-cq-ack-v1|{fn_key}|{m_json}|{reason}");
    sha256_hex(payload.as_bytes())
}

pub fn record_receipt(
    root: &Path,
    diff: &DiffReport,
    mode: &str,
    staged: bool,
) -> Result<Option<Receipt>, String> {
    let resolved = real_path(root);
    if diff.files_compared.is_empty() || !is_git_repo(&resolved) {
        return Ok(None);
    }
    let tree_sha = compute_code_tree_sha(&resolved, diff.base.as_deref(), &diff.files_compared, staged);
    write_receipt(&resolved, diff, mode, staged, tree_sha).map(Some)
}

fn write_receipt(
    root: &Path,
    diff: &DiffReport,
    mode: &str,
    staged: bool,
    tree_sha: String,
) -> Result<Receipt, String> {
    let mut files = diff.files_compared.clone();
    files.sort();
    let base = diff.base.clone().unwrap_or_default();
    let digest = receipt_digest(&tree_sha, mode, staged, &base, &files);
    let receipt = Receipt {
        version: 1,
        mode: mode.to_string(),
        staged,
        base,
        files_compared: files,
        code_tree_sha: tree_sha,
        has_function_delta: diff.has_function_delta,
        blocking_worse_count: diff.blocking_worse.len(),
        blocking_outliers_count: diff.blocking_outliers.len(),
        new_trivial_wrappers_count: diff.new_trivial_wrappers.len(),
        observed_utc: now_iso8601(),
        receipt_sha256: digest,
    };
    let dir = state_dir(root, true)?;
    let path = dir.join("receipt.json");
    if is_symlink(&path) {
        return Err(format!("refusing symlinked receipt: {}", path.display()));
    }
    let serialized =
        serde_json::to_string_pretty(&receipt).map_err(|e| format!("serialize receipt: {e}"))?;
    atomic_write_text(&path, &format!("{serialized}\n"))
        .map_err(|e| format!("write receipt: {e}"))?;
    Ok(receipt)
}

fn load_receipt(root: &Path) -> (Option<Receipt>, bool) {
    let Ok(cq_dir) = state_dir(root, false) else {
        return (None, true);
    };
    let path = cq_dir.join("receipt.json");
    if is_symlink(&path) {
        return (None, true);
    }
    if !path.is_file() {
        return (None, false);
    }
    let Ok(raw) = fs::read_to_string(&path) else {
        return (None, true);
    };
    let Ok(data) = serde_json::from_str::<Receipt>(&raw) else {
        return (None, true);
    };
    let expected = receipt_digest(
        &data.code_tree_sha,
        &data.mode,
        data.staged,
        &data.base,
        &data.files_compared,
    );
    if data.receipt_sha256 != expected {
        return (None, true);
    }
    (Some(data), false)
}

fn validate_ack_reason(reason: &str) -> Result<String, String> {
    let clean = reason
        .split_whitespace()
        .collect::<Vec<_>>()
        .join(" ")
        .trim()
        .to_string();
    if clean.chars().count() < MIN_ACK_REASON_CHARS {
        return Err(format!(
            "ack --reason must explain the concrete engineering tradeoff (at least {MIN_ACK_REASON_CHARS} characters)."
        ));
    }
    if ack_vague_re().is_match(&clean) {
        return Err(format!(
            "vague boilerplate ack --reason rejected ({clean:?}); state the concrete invariant or tradeoff."
        ));
    }
    let distinct_words: HashSet<String> = word_re()
        .find_iter(&clean)
        .map(|m| m.as_str().to_ascii_lowercase())
        .collect();
    if distinct_words.len() < 3 {
        return Err(
            "ack --reason must contain a concrete tradeoff explanation (at least 3 distinct words)."
                .to_string(),
        );
    }
    Ok(clean)
}

pub fn load_acks(root: &Path) -> (BTreeMap<String, AckEntry>, bool) {
    let Ok(cq_dir) = state_dir(root, false) else {
        return (BTreeMap::new(), true);
    };
    let path = cq_dir.join("acks.json");
    if is_symlink(&path) {
        return (BTreeMap::new(), true);
    }
    if !path.is_file() {
        return (BTreeMap::new(), false);
    }
    let Ok(raw) = fs::read_to_string(&path) else {
        return (BTreeMap::new(), true);
    };
    let Ok(root_val) = serde_json::from_str::<Value>(&raw) else {
        return (BTreeMap::new(), true);
    };
    let Some(acks_obj) = root_val.get("acks").and_then(Value::as_object) else {
        return (BTreeMap::new(), true);
    };
    let mut valid = BTreeMap::new();
    for (key, entry_val) in acks_obj {
        let Some(obj) = entry_val.as_object() else {
            return (BTreeMap::new(), true);
        };
        if obj.get("fn_key").and_then(Value::as_str) != Some(key.as_str()) {
            return (BTreeMap::new(), true);
        }
        let Some(metrics_val) = obj.get("metrics") else {
            return (BTreeMap::new(), true);
        };
        let Some(metrics) = DiffMetricValues::from_value(metrics_val) else {
            return (BTreeMap::new(), true);
        };
        let reason = obj
            .get("reason")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        if validate_ack_reason(&reason).is_err() {
            return (BTreeMap::new(), true);
        }
        let saved_sha = obj
            .get("ack_sha256")
            .and_then(Value::as_str)
            .unwrap_or("");
        if saved_sha != ack_digest(key, &metrics, &reason) {
            return (BTreeMap::new(), true);
        }
        let entry = AckEntry {
            fn_key: key.clone(),
            file: obj
                .get("file")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            name: obj
                .get("name")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            line: obj.get("line").and_then(Value::as_u64).unwrap_or(0) as usize,
            metrics,
            reason,
            acked_utc: obj
                .get("acked_utc")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            ack_sha256: saved_sha.to_string(),
        };
        valid.insert(key.clone(), entry);
    }
    (valid, false)
}

#[derive(Clone)]
struct SelectableCandidate {
    pub(crate) key: String,
    pub(crate) file: String,
    pub(crate) name: String,
    pub(crate) line: usize,
    pub(crate) metrics: DiffMetricValues,
}

fn match_selector(
    selector: &str,
    items: &[SelectableCandidate],
) -> Result<Option<SelectableCandidate>, String> {
    let norm = selector.trim().replace('\\', "/");
    if let Some(exact) = items.iter().find(|it| it.key == norm) {
        return Ok(Some(exact.clone()));
    }
    let mut by_name: Vec<&SelectableCandidate> =
        items.iter().filter(|it| it.name == norm).collect();
    // Deduplicate by key (e.g. a function present in both blocking_worse and significant_worse)
    let mut seen_keys = HashSet::new();
    by_name.retain(|it| seen_keys.insert(it.key.clone()));
    if by_name.len() == 1 {
        return Ok(Some(by_name[0].clone()));
    }
    if by_name.len() > 1 {
        let keys = by_name
            .iter()
            .map(|it| it.key.as_str())
            .collect::<Vec<_>>()
            .join(", ");
        return Err(format!(
            "ambiguous --fn {selector:?}; specify full key: {keys}"
        ));
    }
    Ok(None)
}

pub fn record_ack(
    root: &Path,
    fn_selector: &str,
    reason: &str,
    base: Option<&str>,
    staged: bool,
) -> Result<AckEntry, String> {
    record_ack_with_files(root, fn_selector, reason, base, staged, &[])
}

pub fn record_ack_with_files(
    root: &Path,
    fn_selector: &str,
    reason: &str,
    base: Option<&str>,
    staged: bool,
    explicit_files: &[String],
) -> Result<AckEntry, String> {
    let resolved = real_path(root);
    let clean_reason = validate_ack_reason(reason)?;
    let diff = diff_repo(&resolved, base, staged, explicit_files, false);
    let wrapper_cands: Vec<SelectableCandidate> = diff
        .new_trivial_wrappers
        .iter()
        .map(|w| SelectableCandidate {
            key: w.key(),
            file: w.file.clone(),
            name: w.name.clone(),
            line: w.line,
            metrics: w.diff_metrics(),
        })
        .collect();
    if match_selector(fn_selector, &wrapper_cands)?.is_some() {
        return Err(format!(
            "trivial pass-through wrapper {fn_selector:?} cannot be acknowledged; inline it or extract a cohesive helper with real logic."
        ));
    }

    let mut candidates = Vec::new();
    for c in diff
        .blocking_worse
        .iter()
        .chain(diff.significant_worse.iter())
    {
        candidates.push(SelectableCandidate {
            key: c.key.clone(),
            file: c.file.clone(),
            name: c.name.clone(),
            line: c.line,
            metrics: c.metrics.clone(),
        });
    }
    for f in diff
        .blocking_outliers
        .iter()
        .chain(diff.added_outliers.iter())
    {
        candidates.push(SelectableCandidate {
            key: f.key(),
            file: f.file.clone(),
            name: f.name.clone(),
            line: f.line,
            metrics: f.diff_metrics(),
        });
    }
    let Some(target) = match_selector(fn_selector, &candidates)? else {
        let mut avail: Vec<String> = candidates
            .iter()
            .map(|c| c.key.clone())
            .collect::<BTreeSet<_>>()
            .into_iter()
            .collect();
        avail.truncate(8);
        let hint = if avail.is_empty() {
            " (no regressions or outliers in current diff)".to_string()
        } else {
            format!(" (current candidates: {})", avail.join(", "))
        };
        return Err(format!(
            "function {fn_selector:?} not found in current complexity regressions/outliers{hint}"
        ));
    };

    let (mut acks, tampered) = load_acks(&resolved);
    if tampered {
        acks.clear();
    }
    let sha = ack_digest(&target.key, &target.metrics, &clean_reason);
    let entry = AckEntry {
        fn_key: target.key.clone(),
        file: target.file,
        name: target.name,
        line: target.line,
        metrics: target.metrics,
        reason: clean_reason,
        acked_utc: now_iso8601(),
        ack_sha256: sha,
    };
    acks.insert(target.key, entry.clone());

    let dir = state_dir(&resolved, true)?;
    let acks_path = dir.join("acks.json");
    if is_symlink(&acks_path) {
        return Err(format!(
            "refusing symlinked acks file: {}",
            acks_path.display()
        ));
    }
    let payload = json!({
        "version": 1,
        "acks": acks,
    });
    let serialized =
        serde_json::to_string_pretty(&payload).map_err(|e| format!("serialize acks: {e}"))?;
    atomic_write_text(&acks_path, &format!("{serialized}\n"))
        .map_err(|e| format!("write acks: {e}"))?;
    let _ = record_receipt(&resolved, &diff, "ack", staged)?;
    Ok(entry)
}

fn check_receipt_freshness(
    root: &Path,
    live_tree_sha: &str,
    eval_staged: bool,
) -> (bool, String) {
    let (receipt, tampered) = load_receipt(root);
    if tampered {
        return (
            false,
            "Anti-tamper: `.scratch/code-quality/receipt.json` failed integrity verification."
                .to_string(),
        );
    }
    let Some(rcpt) = receipt else {
        return (
            false,
            "Missing fresh code-quality receipt for changed production functions.".to_string(),
        );
    };
    if rcpt.code_tree_sha != live_tree_sha {
        let kind = if eval_staged {
            "staged index"
        } else {
            "working tree"
        };
        return (
            false,
            format!(
                "Stale code-quality receipt: production code in {kind} changed after the last `dmb gate quality` run."
            ),
        );
    }
    (true, String::new())
}

#[allow(clippy::too_many_arguments)]
fn format_gate_block_reason(
    eval_staged: bool,
    receipt_issue: &str,
    acks_tampered: bool,
    wrappers: &[FunctionMetrics],
    unacked_worse: &[FunctionChange],
    unacked_outliers: &[FunctionMetrics],
    stale_items: &[StaleAckItem],
) -> String {
    let mut lines = vec!["deepmodebot code-quality gate blocked:".to_string()];
    let staged_flag = if eval_staged { " --staged" } else { "" };
    if acks_tampered {
        lines.push(
            "- Anti-tamper: `.scratch/code-quality/acks.json` failed integrity verification. Re-record justifications via `dmb gate quality ack`."
                .to_string(),
        );
    }
    for w in wrappers.iter().take(5) {
        lines.push(format!(
            "- Hard block (anti-gaming trivial wrapper): `{}` ({}:{}) is a pass-through forwarding wrapper. Inline it or replace with cohesive logic (cannot be acknowledged).",
            w.key(), w.file, w.line
        ));
    }
    for item in unacked_worse.iter().take(5) {
        let deltas = item
            .changes
            .iter()
            .map(|c| {
                format!(
                    "{} {}->{}",
                    c.metric,
                    fmt_int(c.before as u128),
                    fmt_int(c.after as u128)
                )
            })
            .collect::<Vec<_>>()
            .join(", ");
        lines.push(format!(
            "- Unacked regression: `{}` ({}:{}): {deltas}",
            item.key, item.file, item.line
        ));
    }
    for fn_m in unacked_outliers.iter().take(5) {
        lines.push(format!(
            "- Unacked severe outlier: `{}` ({}:{}): cognitive={}, cyclomatic={}, nesting={}, lines={}",
            fn_m.key(), fn_m.file, fn_m.line, fn_m.cognitive, fn_m.cyclomatic, fn_m.nesting, fn_m.lines
        ));
    }
    for item in stale_items.iter().take(5) {
        lines.push(format!(
            "- Stale ack (function worsened after acknowledgement): `{}` ({}:{})",
            item.key(),
            item.file(),
            item.line()
        ));
    }
    if !receipt_issue.is_empty() {
        lines.push(format!("- {receipt_issue}"));
    }
    let sample_key = unacked_worse
        .first()
        .map(|c| c.key.clone())
        .or_else(|| unacked_outliers.first().map(FunctionMetrics::key))
        .or_else(|| stale_items.first().map(StaleAckItem::key));
    if let Some(sample) = sample_key {
        lines.push(format!(
            "Fix: Simplify the hotspot(s) and re-run `dmb gate quality diff --root .{staged_flag}`, OR justify an irreducible tradeoff via `dmb gate quality ack --root .{staged_flag} --fn \"{sample}\" --reason \"<concrete tradeoff>\"`."
        ));
    } else if !receipt_issue.is_empty() {
        lines.push(format!(
            "Fix: Run `dmb gate quality diff --root .{staged_flag}` and inspect the complexity delta before continuing."
        ));
    }
    lines.join("\n")
}

pub fn evaluate_gate(
    root: &Path,
    base: Option<&str>,
    staged: bool,
    explicit_files: &[String],
    require_receipt: bool,
    check_staged_mismatch: bool,
) -> GateVerdict {
    evaluate_gate_full(
        root,
        base,
        staged,
        explicit_files,
        require_receipt,
        check_staged_mismatch,
        false,
    )
}

pub fn evaluate_gate_full(
    root: &Path,
    base: Option<&str>,
    staged: bool,
    explicit_files: &[String],
    require_receipt: bool,
    check_staged_mismatch: bool,
    include_tests: bool,
) -> GateVerdict {
    let resolved = real_path(root);
    if explicit_files.is_empty() && !is_git_repo(&resolved) {
        return GateVerdict {
            passed: true,
            block: false,
            verdict: "NOT_GIT_REPO".to_string(),
            status: String::new(),
            reason: String::new(),
            staged_checked: false,
            code_tree_sha: String::new(),
            receipt_fresh: true,
            acks_tampered: false,
            new_trivial_wrappers: Vec::new(),
            unacked_regressions: Vec::new(),
            unacked_outliers: Vec::new(),
            stale_acks: Vec::new(),
            acked: Vec::new(),
            diff: None,
        };
    }

    let eval_staged = staged
        || (check_staged_mismatch
            && explicit_files.is_empty()
            && staged_differs_from_worktree(&resolved, include_tests));
    let diff = diff_repo(&resolved, base, eval_staged, explicit_files, include_tests);
    if diff.files_compared.is_empty() {
        return GateVerdict {
            passed: true,
            block: false,
            verdict: "NO_CODE_CHANGES".to_string(),
            status: String::new(),
            reason: String::new(),
            staged_checked: eval_staged,
            code_tree_sha: String::new(),
            receipt_fresh: true,
            acks_tampered: false,
            new_trivial_wrappers: Vec::new(),
            unacked_regressions: Vec::new(),
            unacked_outliers: Vec::new(),
            stale_acks: Vec::new(),
            acked: Vec::new(),
            diff: Some(diff),
        };
    }
    if !diff.has_function_delta {
        return GateVerdict {
            passed: true,
            block: false,
            verdict: "NO_FUNCTION_CHANGES".to_string(),
            status: String::new(),
            reason: String::new(),
            staged_checked: eval_staged,
            code_tree_sha: String::new(),
            receipt_fresh: true,
            acks_tampered: false,
            new_trivial_wrappers: Vec::new(),
            unacked_regressions: Vec::new(),
            unacked_outliers: Vec::new(),
            stale_acks: Vec::new(),
            acked: Vec::new(),
            diff: Some(diff),
        };
    }

    let live_sha = compute_code_tree_sha(
        &resolved,
        diff.base.as_deref(),
        &diff.files_compared,
        eval_staged,
    );
    let (acks, acks_tampered) = load_acks(&resolved);

    let mut unacked_worse = Vec::new();
    let mut stale_items = Vec::new();
    let mut acked_list = Vec::new();
    for item in &diff.blocking_worse {
        match acks.get(&item.key) {
            None => unacked_worse.push(item.clone()),
            Some(saved) if saved.metrics.covers(&item.metrics) => acked_list.push(saved.clone()),
            Some(_) => stale_items.push(StaleAckItem::Change(item.clone())),
        }
    }

    let mut unacked_outliers = Vec::new();
    for fn_m in &diff.blocking_outliers {
        let key = fn_m.key();
        let m = fn_m.diff_metrics();
        match acks.get(&key) {
            None => unacked_outliers.push(fn_m.clone()),
            Some(saved) if saved.metrics.covers(&m) => acked_list.push(saved.clone()),
            Some(_) => stale_items.push(StaleAckItem::Outlier(fn_m.clone())),
        }
    }

    let wrappers = diff.new_trivial_wrappers.clone();
    let (receipt_fresh, receipt_issue) = if require_receipt {
        check_receipt_freshness(&resolved, &live_sha, eval_staged)
    } else {
        (true, String::new())
    };

    let blocked = acks_tampered
        || !wrappers.is_empty()
        || !unacked_worse.is_empty()
        || !unacked_outliers.is_empty()
        || !stale_items.is_empty()
        || !receipt_fresh;

    let reason = if blocked {
        format_gate_block_reason(
            eval_staged,
            &receipt_issue,
            acks_tampered,
            &wrappers,
            &unacked_worse,
            &unacked_outliers,
            &stale_items,
        )
    } else {
        String::new()
    };

    let verdict_code = if !blocked {
        "CODE_QUALITY_PASSED"
    } else if !wrappers.is_empty() {
        "TRIVIAL_WRAPPER_BLOCKED"
    } else if !unacked_worse.is_empty() || !unacked_outliers.is_empty() || !stale_items.is_empty() {
        "UNACKED_COMPLEXITY"
    } else {
        "RECEIPT_REQUIRED"
    };
    let status = if !blocked {
        "cq ok".to_string()
    } else {
        format!("cq blocked ({})", verdict_code.to_ascii_lowercase())
    };

    GateVerdict {
        passed: !blocked,
        block: blocked,
        verdict: verdict_code.to_string(),
        status,
        reason,
        staged_checked: eval_staged,
        code_tree_sha: live_sha,
        receipt_fresh,
        acks_tampered,
        new_trivial_wrappers: wrappers,
        unacked_regressions: unacked_worse,
        unacked_outliers,
        stale_acks: stale_items,
        acked: acked_list,
        diff: Some(diff),
    }
}

pub fn hook_check(
    root: &Path,
    event: &str,
    base: Option<&str>,
    staged: bool,
    require_receipt: bool,
) -> HookCheckResult {
    let resolved = real_path(root);
    if !code_quality_enabled(&resolved) {
        return HookCheckResult {
            block: false,
            reason: String::new(),
            status: String::new(),
            verdict: "CODE_QUALITY_DISABLED".to_string(),
        };
    }
    let res = evaluate_gate(
        &resolved,
        base,
        staged,
        &[],
        require_receipt,
        event == "pre-ship",
    );
    res.into()
}

pub fn check_omp_stop(root: &Path, deadline: Instant) -> HookCheckResult {
    let mut verdict = evaluate_gate(root, None, false, &[], true, false);
    if refresh_stale_worktree_receipt(root, &verdict, deadline) {
        let resolved = real_path(root);
        let (fresh, _) = check_receipt_freshness(&resolved, &verdict.code_tree_sha, false);
        if fresh {
            verdict.passed = true;
            verdict.block = false;
            verdict.receipt_fresh = true;
            verdict.verdict = "CODE_QUALITY_PASSED".to_string();
            verdict.status = "cq ok".to_string();
            verdict.reason.clear();
        } else {
            verdict = evaluate_gate(root, None, false, &[], true, false);
        }
    }
    verdict.into()
}

fn refresh_stale_worktree_receipt(root: &Path, verdict: &GateVerdict, deadline: Instant) -> bool {
    if verdict.verdict != "RECEIPT_REQUIRED" || verdict.acks_tampered {
        return false;
    }
    let (Some(previous), false) = load_receipt(root) else {
        return false;
    };
    let Some(diff) = &verdict.diff else {
        return false;
    };
    if previous.staged
        || previous.code_tree_sha == verdict.code_tree_sha
        || Instant::now() >= deadline
    {
        return false;
    }
    write_receipt(root, diff, "diff", false, verdict.code_tree_sha.clone()).is_ok()
}

pub(crate) fn maybe_record_scan_receipt(root: &Path, report: &ScanReport, paths: &[String], no_receipt: bool) {
    if no_receipt || !is_git_repo(root) {
        return;
    }
    let dirty = dmb_git(root, &["status", "--porcelain"]);
    if dirty.code != 0 || dirty.stdout.trim().is_empty() {
        return;
    }
    let diff = diff_repo(root, None, false, &[], false);
    if diff.files_compared.is_empty() {
        return;
    }
    let scanned: HashSet<&str> = report.files.iter().map(|r| r.file.as_str()).collect();
    if paths.is_empty()
        || diff
            .files_compared
            .iter()
            .all(|f| scanned.contains(f.as_str()))
    {
        let _ = record_receipt(root, &diff, "scan", false);
    }
}
