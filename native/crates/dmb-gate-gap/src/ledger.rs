use super::*;

pub(crate) fn normalize_csv(raw: &str) -> Vec<String> {
    let mut seen = HashSet::new();
    raw.split(',')
        .map(str::trim)
        .filter(|s| !s.is_empty() && seen.insert(s.to_lowercase()))
        .map(str::to_string)
        .collect()
}

fn audit_log_path(ledger_path: &Path, slug: &str) -> PathBuf {
    let parent = ledger_path.parent().unwrap_or_else(|| Path::new("."));
    if ledger_path.file_name().is_some_and(|n| n == "ledger.json") || !slug_re().is_match(slug) {
        parent.join("audit.jsonl")
    } else {
        parent.join(slug).join("audit.jsonl")
    }
}

pub(crate) fn append_research_audit(ledger_path: &Path, slug: &str, event: &str, id: &str, detail: Value) {
    let path = audit_log_path(ledger_path, slug);
    let line = json!({"ts": now_iso8601(), "slug": slug, "event": event, "id": id, "detail": detail});
    let appended = path
        .parent()
        .map_or(Ok(()), fs::create_dir_all)
        .and_then(|()| fs::OpenOptions::new().create(true).append(true).open(&path))
        .and_then(|mut f| writeln!(f, "{line}"));
    if let Err(e) = appended {
        eprintln!("dmb-gate gap warning: cannot append audit log {}: {e}", path.display());
    }
}

fn resolve_ledger_file(dir_arg: Option<&Path>, root_arg: Option<&Path>, slug_arg: Option<&str>) -> Result<PathBuf, String> {
    if let Some(d) = dir_arg {
        let resolved = real_path(d);
        if resolved.is_file() {
            return Ok(resolved);
        }
        let nested = resolved.join("ledger.json");
        if nested.is_file() {
            return Ok(nested);
        }
        let flat = PathBuf::from(format!("{}.json", resolved.display()));
        if flat.is_file() {
            return Ok(flat);
        }
        return Err(format!("missing ledger.json in {}", resolved.display()));
    }
    if let Some(slug) = slug_arg {
        if !slug_re().is_match(slug) {
            return Err(format!("invalid kebab-case slug: {slug:?}"));
        }
        let base = real_path(root_arg.unwrap_or_else(|| Path::new(".")))
            .join(".scratch")
            .join("research");
        let nested = base.join(slug).join("ledger.json");
        if nested.is_file() {
            return Ok(nested);
        }
        let flat = base.join(format!("{slug}.json"));
        if flat.is_file() {
            return Ok(flat);
        }
        return Err(format!("missing research ledger for slug `{slug}` under {}", base.display()));
    }
    Err("either --dir <ledger-dir> or --slug <slug> is required".to_string())
}

pub(crate) fn load_research_ledger(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
) -> Result<(PathBuf, PathBuf, ResearchLedger), String> {
    let ledger_path = resolve_ledger_file(dir_arg, root_arg, slug_arg)?;
    let raw = fs::read_to_string(&ledger_path)
        .map_err(|e| format!("cannot read {}: {e}", ledger_path.display()))?;
    let ledger: ResearchLedger = serde_json::from_str(&raw)
        .map_err(|e| format!("invalid ledger JSON in {}: {e}", ledger_path.display()))?;
    let safe_root = real_path(Path::new(&ledger.root));
    if !inside(&ledger_path, &safe_root) {
        return Err(format!(
            "ledger path {} escapes recorded root {}",
            ledger_path.display(),
            safe_root.display()
        ));
    }
    Ok((safe_root, ledger_path, ledger))
}

fn save_research_ledger(ledger_path: &Path, ledger: &ResearchLedger) -> Result<(), String> {
    let body = serde_json::to_string_pretty(ledger)
        .map_err(|e| format!("serialize ledger: {e}"))?;
    atomic_write_text(ledger_path, &format!("{body}\n")).map_err(|e| e.to_string())
}

pub fn init_research_ledger(
    root: &Path,
    slug: &str,
    question: &str,
    sources: &[String],
    force: bool,
) -> Result<Value, String> {
    init_research_ledger_scoped(root, slug, question, sources, &[], force)
}

pub fn init_research_ledger_scoped(
    root: &Path,
    slug: &str,
    question: &str,
    sources: &[String],
    scope_entities: &[String],
    force: bool,
) -> Result<Value, String> {
    let safe_root = real_path(root);
    if !safe_root.is_dir() {
        return Err(format!("root directory does not exist: {}", safe_root.display()));
    }
    if !slug_re().is_match(slug) {
        return Err(format!("invalid kebab-case slug: {slug:?}"));
    }
    let q = question.trim();
    if q.is_empty() {
        return Err("research question cannot be empty".to_string());
    }
    let out_dir = safe_root.join(".scratch").join("research").join(slug);
    if !inside(&out_dir, &safe_root) {
        return Err(format!("research dir escapes root: {}", out_dir.display()));
    }
    let ledger_path = out_dir.join("ledger.json");
    if ledger_path.exists() && !force {
        return Err(format!(
            "research ledger already exists at {} (pass --force to overwrite)",
            ledger_path.display()
        ));
    }
    fs::create_dir_all(&out_dir).map_err(|e| e.to_string())?;
    let scratch_gi = safe_root.join(".scratch").join(".gitignore");
    if !scratch_gi.exists() {
        let _ = atomic_write_text(&scratch_gi, "*\n");
    }

    let (files_checked, findings) = scan_repo_gaps(&safe_root);
    let has_code_files = !walk_files(&safe_root, Some(CODE_EXTS), dmb_gate_base::util::SKIP_DIRS).is_empty();
    let p0 = findings.iter().filter(|f| f.severity == "P0").count();
    let p1 = findings.iter().filter(|f| f.severity == "P1").count();
    let p2 = findings.iter().filter(|f| f.severity == "P2").count();
    let top_findings: Vec<Value> = findings
        .iter()
        .take(10)
        .map(|f| {
            json!({
                "severity": f.severity,
                "rule": f.rule,
                "file": f.file,
                "line": f.line,
                "message": f.message,
                "fix": f.fix,
            })
        })
        .collect();
    let as_of = now_iso8601()
        .split('T')
        .next()
        .unwrap_or("1970-01-01")
        .to_string();
    let counts = json!({"P0": p0, "P1": p1, "P2": p2});
    let explicit_scope = normalize_csv(&scope_entities.join(","));
    let scope_entities = if explicit_scope.is_empty() {
        extract_scope_entities(q)
    } else {
        explicit_scope
    };
    let ledger = ResearchLedger {
        schema_version: 2,
        slug: slug.to_string(),
        root: safe_root.to_string_lossy().into_owned(),
        question: q.to_string(),
        as_of,
        sources: sources
            .iter()
            .map(|s| s.trim().to_string())
            .filter(|s| !s.is_empty())
            .collect(),
        has_code_files,
        repo_gap_baseline: json!({
            "files_checked": files_checked,
            "counts": counts,
            "top_findings": top_findings,
        }),
        claims: Vec::new(),
        gaps: Vec::new(),
        scope_entities,
        questions: Vec::new(),
        contradictions: Vec::new(),
    };
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        slug,
        "init-research",
        slug,
        json!({"question": q, "scope_entities": ledger.scope_entities}),
    );
    Ok(json!({
        "ok": true,
        "slug": slug,
        "dir": out_dir.to_string_lossy(),
        "ledger_path": ledger_path.to_string_lossy(),
        "repo_gap_counts": {"P0": p0, "P1": p1, "P2": p2},
        "scope_entities": ledger.scope_entities,
    }))
}

#[derive(Clone, Copy, Debug)]
pub struct LedgerTarget<'a> {
    pub dir: Option<&'a Path>,
    pub root: Option<&'a Path>,
    pub slug: Option<&'a str>,
}

pub struct ClaimInput<'a> {
    pub id: &'a str,
    pub claim: &'a str,
    pub evidence_tier: &'a str,
    pub primary_receipt: &'a str,
    pub disconfirmation_probe: &'a str,
    pub disconfirmation_result: &'a str,
    pub caveat: &'a str,
}

fn validate_claim_inputs(input: &ClaimInput<'_>, curation: &str) -> Result<(&'static str, String), String> {
    if !EVIDENCE_TIERS.contains(&input.evidence_tier) {
        return Err(format!(
            "invalid --evidence-tier {:?} (expected one of {EVIDENCE_TIERS:?})",
            input.evidence_tier
        ));
    }
    if !DISCONFIRM_RESULTS.contains(&input.disconfirmation_result) {
        return Err(format!(
            "invalid --disconfirmation-result {:?} (expected one of {DISCONFIRM_RESULTS:?})",
            input.disconfirmation_result
        ));
    }
    if !curation.is_empty() && !CURATION_STATES.contains(&curation) {
        return Err(format!(
            "invalid --curation {curation:?} (expected one of {CURATION_STATES:?})"
        ));
    }
    let cid = input.id.trim();
    if cid.is_empty() || input.claim.trim().is_empty() {
        return Err("record-claim requires non-empty --id and --claim".to_string());
    }
    let probe = input.disconfirmation_probe.trim();
    if probe.len() < 15 || trivial_probe_re().is_match(probe) {
        return Err(format!(
            "disconfirmation_probe for {cid} is too shallow; record the exact issue/code/repro/limit probe run"
        ));
    }
    let effective_caveat = match (input.caveat.trim(), input.evidence_tier) {
        ("", "docs-only") => "docs-claimed only; not yet corroborated against source code or runtime probe".to_string(),
        ("", "preprint") => "preprint only; not yet peer-reviewed or independently replicated".to_string(),
        (other, _) => other.to_string(),
    };
    Ok(("ok", effective_caveat))
}

fn merge_previous_claim_fields(entry: &mut ResearchClaim, prev: Option<ResearchClaim>) {
    if let Some(prev) = prev {
        if entry.question_id.is_empty() {
            entry.question_id = prev.question_id;
        }
        if entry.curation_status.is_empty() {
            entry.curation_status = prev.curation_status;
        }
        if entry.tags.is_empty() {
            entry.tags = prev.tags;
        }
        if entry.counterfactual_check.is_empty() {
            entry.counterfactual_check = prev.counterfactual_check;
        }
        if entry.specific_to_reference.is_none() {
            entry.specific_to_reference = prev.specific_to_reference;
        }
    }
    if entry.curation_status.is_empty() {
        entry.curation_status = default_curation_status();
    }
}

fn duplicate_claim_warning(ledger: &ResearchLedger, entry: &ResearchClaim) -> Option<String> {
    let claim_words = word_set(&entry.claim);
    ledger
        .claims
        .iter()
        .filter(|c| c.id != entry.id)
        .map(|c| (c.id.as_str(), jaccard(&claim_words, &word_set(&c.claim))))
        .filter(|(_, j)| *j >= CLAIM_DUP_JACCARD)
        .max_by(|a, b| a.1.total_cmp(&b.1))
        .map(|(id, j)| format!("claim {} near-duplicates {id} (jaccard {:.2})", entry.id, round4(j)))
}

#[allow(clippy::too_many_arguments)]
pub fn record_research_claim(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    claim_id: &str,
    claim: &str,
    evidence_tier: &str,
    primary_receipt: &str,
    disconfirmation_probe: &str,
    disconfirmation_result: &str,
    caveat: &str,
) -> Result<Value, String> {
    record_research_claim_annotated(
        LedgerTarget { dir: dir_arg, root: root_arg, slug: slug_arg },
        &ClaimInput {
            id: claim_id,
            claim,
            evidence_tier,
            primary_receipt,
            disconfirmation_probe,
            disconfirmation_result,
            caveat,
        },
        &ClaimAnnotations::default(),
    )
}

pub fn record_research_claim_annotated(
    target: LedgerTarget<'_>,
    input: &ClaimInput<'_>,
    annotations: &ClaimAnnotations,
) -> Result<Value, String> {
    let curation = annotations.curation_status.trim();
    let (_, effective_caveat) = validate_claim_inputs(input, curation)?;
    let cid = input.id.trim();
    let (safe_root, ledger_path, mut ledger) = load_research_ledger(target.dir, target.root, target.slug)?;
    let qid = annotations.question_id.trim();
    if !qid.is_empty() && !ledger.questions.iter().any(|q| q.id == qid) {
        return Err(format!("--question-id {qid:?} does not exist in the question bank"));
    }
    let receipt_kind = verify_local_or_external_receipt(input.primary_receipt, &safe_root)
        .map_err(|e| format!("invalid primary receipt for {cid}: {e}"))?;
    if is_research_ledger_receipt(input.primary_receipt, receipt_kind, &safe_root) {
        let (path_part, _, _) = split_receipt_path_and_span(input.primary_receipt.trim());
        return Err(format!(
            "claim {cid}: receipt cannot point inside .scratch/research ({path_part})"
        ));
    }
    let previous = ledger.claims.iter().find(|c| c.id == cid).cloned();
    let mut entry = ResearchClaim {
        id: cid.to_string(),
        claim: input.claim.trim().to_string(),
        evidence_tier: input.evidence_tier.to_string(),
        primary_receipt: input.primary_receipt.trim().to_string(),
        receipt_kind: receipt_kind.to_string(),
        disconfirmation_probe: input.disconfirmation_probe.trim().to_string(),
        disconfirmation_result: input.disconfirmation_result.to_string(),
        caveat: effective_caveat,
        question_id: qid.to_string(),
        curation_status: curation.to_string(),
        tags: normalize_csv(&annotations.tags.join(",")),
        counterfactual_check: annotations.counterfactual_check.trim().to_string(),
        specific_to_reference: annotations.specific_to_reference,
        support: None,
    };
    merge_previous_claim_fields(&mut entry, previous);
    entry.support = local_claim_support(&entry, receipt_kind, &safe_root).map(|(s, _)| s);
    let duplicate_warning = duplicate_claim_warning(&ledger, &entry);
    ledger.claims.retain(|c| c.id != entry.id);
    ledger.claims.push(entry.clone());
    let total = ledger.claims.len();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "record-claim",
        cid,
        json!({"tier": entry.evidence_tier, "result": entry.disconfirmation_result, "support": entry.support.as_ref().map(|s| s.score)}),
    );
    Ok(json!({
        "ok": true,
        "recorded_claim": entry,
        "support": entry.support,
        "duplicate_warning": duplicate_warning,
        "total_claims": total,
    }))
}

#[allow(clippy::too_many_arguments)]
pub fn record_research_gap(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    gap_id: &str,
    capability: &str,
    source_ref: &str,
    repo_state: &str,
    repo_evidence: &str,
    priority: &str,
    leverage: &str,
) -> Result<Value, String> {
    if !REPO_STATES.contains(&repo_state) {
        return Err(format!(
            "invalid --repo-state {repo_state:?} (expected one of {REPO_STATES:?})"
        ));
    }
    if !PRIORITIES.contains(&priority) {
        return Err(format!(
            "invalid --priority {priority:?} (expected one of {PRIORITIES:?})"
        ));
    }
    let gid = gap_id.trim();
    if gid.is_empty() || capability.trim().is_empty() {
        return Err("record-gap requires non-empty --id and --capability".to_string());
    }
    let (safe_root, ledger_path, mut ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    verify_local_or_external_receipt(source_ref, &safe_root)
        .map_err(|e| format!("invalid source_ref for {gid}: {e}"))?;
    verify_local_or_external_receipt(repo_evidence, &safe_root)
        .map_err(|e| format!("invalid repo_evidence for {gid}: {e}"))?;
    let entry = ResearchGap {
        id: gid.to_string(),
        capability: capability.trim().to_string(),
        source_ref: source_ref.trim().to_string(),
        repo_state: repo_state.to_string(),
        repo_evidence: repo_evidence.trim().to_string(),
        priority: priority.to_string(),
        leverage: leverage.trim().to_string(),
    };
    ledger.gaps.retain(|g| g.id != entry.id);
    ledger.gaps.push(entry.clone());
    let total = ledger.gaps.len();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "record-gap",
        gid,
        json!({"priority": entry.priority, "repo_state": entry.repo_state}),
    );
    Ok(json!({
        "ok": true,
        "recorded_gap": entry,
        "total_gaps": total,
    }))
}

fn next_auto_id<'a>(prefix: char, existing: impl Iterator<Item = &'a str>) -> String {
    let max = existing
        .filter_map(|id| id.strip_prefix(prefix)?.parse::<usize>().ok())
        .max()
        .unwrap_or(0);
    format!("{prefix}{}", max + 1)
}

pub fn add_research_question(
    target: LedgerTarget<'_>,
    question_id: &str,
    question: &str,
    priority: &str,
    discovered_by: &str,
    force: bool,
) -> Result<Value, String> {
    let text = question.trim();
    if text.is_empty() {
        return Err("add-question requires a non-empty --question".to_string());
    }
    let priority = if priority.trim().is_empty() { "medium" } else { priority.trim() };
    if !QUESTION_PRIORITIES.contains(&priority) {
        return Err(format!(
            "invalid --priority {priority:?} (expected one of {QUESTION_PRIORITIES:?})"
        ));
    }
    let (_, ledger_path, mut ledger) = load_research_ledger(target.dir, target.root, target.slug)?;
    let qid = if question_id.trim().is_empty() {
        next_auto_id('Q', ledger.questions.iter().map(|q| q.id.as_str()))
    } else {
        question_id.trim().to_string()
    };
    if ledger.questions.iter().any(|q| q.id == qid) {
        return Err(format!("question {qid} already exists; use update-question"));
    }
    let words = word_set(text);
    let near = ledger
        .questions
        .iter()
        .filter(|q| q.status != "discarded")
        .map(|q| (q, jaccard(&words, &word_set(&q.question))))
        .filter(|(_, j)| *j >= QUESTION_DUP_JACCARD)
        .max_by(|a, b| a.1.total_cmp(&b.1))
        .map(|(dup, j)| {
            format!(
                "question near-duplicates {} (jaccard {:.2} >= {QUESTION_DUP_JACCARD}): {:?}",
                dup.id,
                round4(j),
                dup.question
            )
        });
    if let (Some(msg), false) = (&near, force) {
        return Err(format!("{msg}; pass --force to add anyway"));
    }
    let now = now_iso8601();
    let entry = ResearchQuestion {
        id: qid.clone(),
        question: text.to_string(),
        status: "pending".to_string(),
        priority: priority.to_string(),
        discovered_by: if discovered_by.trim().is_empty() {
            "manual".to_string()
        } else {
            discovered_by.trim().to_string()
        },
        last_error: String::new(),
        created_at: now.clone(),
        updated_at: now,
    };
    ledger.questions.push(entry.clone());
    let total = ledger.questions.len();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "add-question",
        &qid,
        json!({"priority": entry.priority, "forced": force && near.is_some()}),
    );
    Ok(json!({"ok": true, "recorded_question": entry, "total_questions": total}))
}

pub fn update_research_question(
    target: LedgerTarget<'_>,
    question_id: &str,
    status: &str,
    priority: &str,
    error: Option<&str>,
) -> Result<Value, String> {
    let (status, priority) = (status.trim(), priority.trim());
    if !status.is_empty() && !QUESTION_STATES.contains(&status) {
        return Err(format!("invalid --status {status:?} (expected one of {QUESTION_STATES:?})"));
    }
    if !priority.is_empty() && !QUESTION_PRIORITIES.contains(&priority) {
        return Err(format!(
            "invalid --priority {priority:?} (expected one of {QUESTION_PRIORITIES:?})"
        ));
    }
    if status.is_empty() && priority.is_empty() && error.is_none() {
        return Err("update-question requires --status, --priority, or --error".to_string());
    }
    let qid = question_id.trim();
    let (_, ledger_path, mut ledger) = load_research_ledger(target.dir, target.root, target.slug)?;
    let entry = ledger
        .questions
        .iter_mut()
        .find(|q| q.id == qid)
        .ok_or_else(|| format!("unknown question id {qid:?}"))?;
    if !status.is_empty() {
        entry.status = status.to_string();
    }
    if !priority.is_empty() {
        entry.priority = priority.to_string();
    }
    if let Some(err) = error {
        entry.last_error = err.trim().to_string();
    }
    entry.updated_at = now_iso8601();
    let updated = entry.clone();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "update-question",
        qid,
        json!({"status": updated.status, "priority": updated.priority, "error": updated.last_error}),
    );
    Ok(json!({"ok": true, "updated_question": updated}))
}

pub fn curate_research_claim(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    claim_id: &str,
    status: &str,
    tags: Option<&[String]>,
) -> Result<Value, String> {
    let status = status.trim();
    if !status.is_empty() && !CURATION_STATES.contains(&status) {
        return Err(format!("invalid --status {status:?} (expected one of {CURATION_STATES:?})"));
    }
    if status.is_empty() && tags.is_none() {
        return Err("curate-claim requires --status or --tags".to_string());
    }
    let cid = claim_id.trim();
    let (_, ledger_path, mut ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    let entry = ledger
        .claims
        .iter_mut()
        .find(|c| c.id == cid)
        .ok_or_else(|| format!("unknown claim id {cid:?}"))?;
    if !status.is_empty() {
        entry.curation_status = status.to_string();
    }
    if let Some(t) = tags {
        entry.tags = normalize_csv(&t.join(","));
    }
    let updated = entry.clone();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "curate-claim",
        cid,
        json!({"curation_status": updated.curation_status, "tags": updated.tags}),
    );
    Ok(json!({"ok": true, "curated_claim": updated}))
}

pub struct ContradictionInput<'a> {
    pub id: &'a str,
    pub claim_a: &'a str,
    pub claim_b: &'a str,
    pub summary: &'a str,
    pub status: &'a str,
    pub resolution: &'a str,
    pub resolution_question: &'a str,
}

pub fn record_research_contradiction(
    target: LedgerTarget<'_>,
    input: &ContradictionInput<'_>,
) -> Result<Value, String> {
    let status = if input.status.trim().is_empty() { "open" } else { input.status.trim() };
    if !CONTRADICTION_STATES.contains(&status) {
        return Err(format!(
            "invalid --status {status:?} (expected one of {CONTRADICTION_STATES:?})"
        ));
    }
    let (a, b) = (input.claim_a.trim(), input.claim_b.trim());
    if a.is_empty() || b.is_empty() || input.summary.trim().is_empty() {
        return Err("record-contradiction requires non-empty --claim-a, --claim-b, and --summary".to_string());
    }
    if a == b {
        return Err(format!("--claim-a and --claim-b must differ (both {a:?})"));
    }
    if status == "resolved" && input.resolution.trim().is_empty() {
        return Err("resolved contradiction requires a non-empty --resolution".to_string());
    }
    let (_, ledger_path, mut ledger) = load_research_ledger(target.dir, target.root, target.slug)?;
    for cid in [a, b] {
        if !ledger.claims.iter().any(|c| c.id == cid) {
            return Err(format!("unknown claim id {cid:?} in contradiction"));
        }
    }
    let rq = input.resolution_question.trim();
    if !rq.is_empty() && !ledger.questions.iter().any(|q| q.id == rq) {
        return Err(format!("--resolution-question {rq:?} does not exist in the question bank"));
    }
    let xid = if input.id.trim().is_empty() {
        next_auto_id('X', ledger.contradictions.iter().map(|x| x.id.as_str()))
    } else {
        input.id.trim().to_string()
    };
    let now = now_iso8601();
    let created_at = ledger
        .contradictions
        .iter()
        .find(|x| x.id == xid)
        .map_or_else(|| now.clone(), |x| x.created_at.clone());
    let entry = ResearchContradiction {
        id: xid.clone(),
        claim_a: a.to_string(),
        claim_b: b.to_string(),
        summary: input.summary.trim().to_string(),
        status: status.to_string(),
        resolution: input.resolution.trim().to_string(),
        resolution_question: rq.to_string(),
        created_at,
        updated_at: now,
    };
    ledger.contradictions.retain(|x| x.id != xid);
    ledger.contradictions.push(entry.clone());
    let total = ledger.contradictions.len();
    save_research_ledger(&ledger_path, &ledger)?;
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "record-contradiction",
        &xid,
        json!({"claim_a": a, "claim_b": b, "status": status}),
    );
    Ok(json!({"ok": true, "recorded_contradiction": entry, "total_contradictions": total}))
}
