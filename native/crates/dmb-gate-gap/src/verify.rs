use super::*;

struct ClaimChecks<'a> {
    pub(crate) strict: bool,
    pub(crate) min_support: Option<f64>,
    pub(crate) violations: &'a mut Vec<String>,
    pub(crate) warnings: &'a mut Vec<String>,
}

fn check_active_claim_support(
    c: &ResearchClaim,
    receipt_kind: Option<&str>,
    safe_root: &Path,
    checks: &mut ClaimChecks<'_>,
) -> Option<ClaimSupport> {
    let kind = receipt_kind?;
    if is_research_ledger_receipt(&c.primary_receipt, kind, safe_root) {
        let (path_part, _, _) = split_receipt_path_and_span(c.primary_receipt.trim());
        checks.violations.push(format!(
            "claim {}: receipt cannot self-cite inside .scratch/research ({path_part})",
            c.id
        ));
    }
    let survived = c.disconfirmation_result == "survived";
    let (support, window_chars) = local_claim_support(c, kind, safe_root)?;
    let detail = format!(
        "{:.4} (matched {}/{} terms) against `{}`",
        support.score, support.matched_terms, support.total_terms, c.primary_receipt
    );
    let gateable = window_chars >= SUPPORT_MIN_WINDOW_CHARS || support.matched_terms == 0;
    if checks.strict && survived && gateable && support.score < SURVIVED_SUPPORT_FLOOR {
        checks.violations.push(format!(
            "claim {}: survived local claim has lexical support {detail} below the {SURVIVED_SUPPORT_FLOOR} floor; cite the exact span or qualify the claim",
            c.id
        ));
    } else if support.score < SURVIVED_SUPPORT_FLOOR {
        let reason = (!gateable)
            .then(|| format!(" (receipt window {window_chars} chars < {SUPPORT_MIN_WINDOW_CHARS}; too short to gate)"))
            .unwrap_or_default();
        checks.warnings.push(format!("claim {}: weak lexical support {detail}{reason}", c.id));
    } else if support.score < MEDIUM_SUPPORT_FLOOR {
        checks.warnings.push(format!("claim {}: low-medium lexical support {detail}", c.id));
    }
    if let Some(min) = checks.min_support.filter(|m| support.score < *m) {
        checks.violations.push(format!(
            "claim {}: lexical support {detail} below --min-support {min}",
            c.id
        ));
    }
    Some(support)
}

fn validate_single_claim(
    c: &ResearchClaim,
    questions: &[ResearchQuestion],
    safe_root: &Path,
    checks: &mut ClaimChecks<'_>,
) -> (bool, bool, Option<ClaimSupport>) {
    let tier = c.evidence_tier.as_str();
    if !EVIDENCE_TIERS.contains(&tier) {
        checks.violations.push(format!("claim {}: invalid evidence_tier {:?}", c.id, tier));
    }
    let non_docs = matches!(tier, "code-verified" | "peer-reviewed" | "spec-rfc" | "measured");
    let receipt_kind = match verify_local_or_external_receipt(&c.primary_receipt, safe_root) {
        Ok(kind) => Some(kind),
        Err(msg) => {
            checks.violations.push(format!("claim {}: {msg}", c.id));
            None
        }
    };
    let probe = c.disconfirmation_probe.trim();
    if probe.len() < 15 || trivial_probe_re().is_match(probe) {
        checks.violations.push(format!("claim {}: missing substantive disconfirmation_probe", c.id));
    }
    let adversarial = adversarial_signal_re().is_match(probe)
        || matches!(c.disconfirmation_result.as_str(), "qualified" | "refuted");
    if !DISCONFIRM_RESULTS.contains(&c.disconfirmation_result.as_str()) {
        checks.violations.push(format!("claim {}: invalid disconfirmation_result {:?}", c.id, c.disconfirmation_result));
    }
    if c.disconfirmation_result == "qualified" && c.caveat.trim().is_empty() {
        checks.violations.push(format!("claim {}: qualified claim requires a non-empty caveat", c.id));
    }
    if matches!(tier, "preprint" | "docs-only" | "unverified") && universal_claim_re().is_match(&c.claim) {
        checks.violations.push(format!("claim {}: universal guarantee language is forbidden on `{tier}` evidence", c.id));
    }
    if !CURATION_STATES.contains(&c.curation_status.as_str()) {
        checks.violations.push(format!("claim {}: invalid curation_status {:?}", c.id, c.curation_status));
    }
    if !c.is_active() {
        return (false, false, None);
    }
    let support = check_active_claim_support(c, receipt_kind, safe_root, checks);
    if checks.strict && c.disconfirmation_result == "survived" && c.specific_to_reference == Some(false) {
        checks.violations.push(format!(
            "claim {}: counterfactual check marks this survived claim as not specific to its reference; qualify it or cite a source-specific receipt",
            c.id
        ));
    }
    let lower = format!("{} {}", c.claim, c.caveat).to_lowercase();
    if let Some(phrase) = META_FILLER_PHRASES.iter().find(|p| lower.contains(**p)) {
        checks.warnings.push(format!(
            "claim {}: meta-filler phrase {phrase:?}; state the finding about the source itself",
            c.id
        ));
    }
    if !c.question_id.is_empty() && !questions.iter().any(|q| q.id == c.question_id) {
        checks.warnings.push(format!("claim {}: question_id {:?} is not in the question bank", c.id, c.question_id));
    }
    (adversarial, non_docs, support)
}

pub(crate) fn is_research_ledger_receipt(receipt: &str, receipt_kind: &str, safe_root: &Path) -> bool {
    if receipt_kind != "local-file" {
        return false;
    }
    let (path_part, _, _) = split_receipt_path_and_span(receipt.trim());
    let research_dir = real_path(&safe_root.join(".scratch").join("research"));
    inside(&real_path(&safe_root.join(path_part)), &research_dir)
}

fn validate_research_claims(
    ledger: &ResearchLedger,
    safe_root: &Path,
    mut checks: ClaimChecks<'_>,
) -> BTreeMap<String, ClaimSupport> {
    let mut supports = BTreeMap::new();
    if ledger.claims.is_empty() {
        checks.violations.push("zero claims recorded; record at least one primary-sourced claim".to_string());
        return supports;
    }
    let mut has_active_claim = false;
    let mut has_adversarial_probe = false;
    let mut has_non_docs_claim = false;
    for c in &ledger.claims {
        if c.is_active() {
            has_active_claim = true;
        }
        let (adv, non_docs, sup) = validate_single_claim(c, &ledger.questions, safe_root, &mut checks);
        has_adversarial_probe |= adv;
        has_non_docs_claim |= non_docs;
        if let Some(s) = sup {
            supports.insert(c.id.clone(), s);
        }
    }
    if checks.strict && !has_active_claim {
        checks.violations.push(
            "zero active claims recorded; at least one non-discarded, non-refuted claim is required".to_string(),
        );
    }
    if !has_adversarial_probe {
        checks.violations.push(
            "no adversarial disconfirmation signal found across probes (check issues, source code, changelogs, CVEs, retractions, replication, or runtime repro)".to_string(),
        );
    }
    if checks.strict && !has_non_docs_claim {
        checks.violations.push(
            "strict mode requires at least one claim corroborated at `code-verified`, `peer-reviewed`, `spec-rfc`, or `measured` tier (never 100% docs-only/preprint)".to_string(),
        );
    }
    supports
}

fn validate_research_gaps(
    ledger: &ResearchLedger,
    safe_root: &Path,
    require_gap_matrix: bool,
    violations: &mut Vec<String>,
) {
    if (require_gap_matrix || ledger.has_code_files) && ledger.gaps.is_empty() {
        violations.push(
            "missing Differential Gap Matrix entries (`record-gap`); map external SOTA/spec against target repo state".to_string(),
        );
    }
    for g in &ledger.gaps {
        if !REPO_STATES.contains(&g.repo_state.as_str()) {
            violations.push(format!("gap {}: invalid repo_state {:?}", g.id, g.repo_state));
        }
        if !PRIORITIES.contains(&g.priority.as_str()) {
            violations.push(format!("gap {}: invalid priority {:?}", g.id, g.priority));
        }
        if let Err(msg) = verify_local_or_external_receipt(&g.source_ref, safe_root) {
            violations.push(format!("gap {}: source_ref {msg}", g.id));
        }
        if let Err(msg) = verify_local_or_external_receipt(&g.repo_evidence, safe_root) {
            violations.push(format!("gap {}: repo_evidence {msg}", g.id));
        }
        if g.leverage.trim().is_empty() {
            violations.push(format!("gap {}: missing actionable leverage description", g.id));
        }
    }
}

fn validate_research_questions(ledger: &ResearchLedger, strict: bool, violations: &mut Vec<String>) {
    for q in &ledger.questions {
        if !QUESTION_STATES.contains(&q.status.as_str()) {
            violations.push(format!("question {}: invalid status {:?}", q.id, q.status));
        }
        if !QUESTION_PRIORITIES.contains(&q.priority.as_str()) {
            violations.push(format!("question {}: invalid priority {:?}", q.id, q.priority));
        }
    }
    if !strict || ledger.questions.is_empty() {
        return;
    }
    let high_open: Vec<&str> = ledger
        .questions
        .iter()
        .filter(|q| q.priority == "high" && q.is_open())
        .map(|q| q.id.as_str())
        .collect();
    if !high_open.is_empty() {
        violations.push(format!(
            "question coverage floor: high-priority question(s) still open: {}",
            high_open.join(", ")
        ));
    }
    if !ledger.questions.iter().any(|q| q.status == "resolved") {
        violations.push("question coverage floor: zero resolved questions in the question bank".to_string());
    }
}

fn validate_research_contradictions(ledger: &ResearchLedger, strict: bool, violations: &mut Vec<String>) {
    for x in &ledger.contradictions {
        if !CONTRADICTION_STATES.contains(&x.status.as_str()) {
            violations.push(format!("contradiction {}: invalid status {:?}", x.id, x.status));
        }
        for cid in [&x.claim_a, &x.claim_b] {
            if !ledger.claims.iter().any(|c| &c.id == cid) {
                violations.push(format!("contradiction {}: references unknown claim {cid:?}", x.id));
            }
        }
        if x.status == "resolved" && x.resolution.trim().is_empty() {
            violations.push(format!("contradiction {}: resolved without a resolution", x.id));
        }
        if strict && x.status == "open" {
            violations.push(format!(
                "contradiction {} between {} and {} is still open: {}",
                x.id, x.claim_a, x.claim_b, x.summary
            ));
        }
    }
}

pub(crate) struct LedgerAssessment {
    pub(crate) violations: Vec<String>,
    pub(crate) warnings: Vec<String>,
    pub(crate) supports: BTreeMap<String, ClaimSupport>,
    pub(crate) scope_entities: Vec<String>,
    pub(crate) uncovered: Vec<String>,
}

pub(crate) fn assess_research_ledger(
    ledger: &ResearchLedger,
    safe_root: &Path,
    strict: bool,
    require_gap_matrix: bool,
    min_support: Option<f64>,
) -> LedgerAssessment {
    let mut violations = Vec::new();
    let mut warnings = Vec::new();
    let supports = validate_research_claims(
        ledger,
        safe_root,
        ClaimChecks { strict, min_support, violations: &mut violations, warnings: &mut warnings },
    );
    validate_research_gaps(ledger, safe_root, require_gap_matrix, &mut violations);
    validate_research_questions(ledger, strict, &mut violations);
    validate_research_contradictions(ledger, strict, &mut violations);
    let scope_entities = ledger_scope_entities(ledger);
    let uncovered = uncovered_scope_entities(ledger, &scope_entities);
    if !uncovered.is_empty() {
        warnings.push(format!(
            "uncovered scope entities (no active claim or gap mentions them): {}",
            uncovered.join(", ")
        ));
    }
    LedgerAssessment { violations, warnings, supports, scope_entities, uncovered }
}

pub fn verify_research_ledger(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    strict: bool,
    require_gap_matrix: bool,
    render_out: Option<&Path>,
) -> Result<Value, String> {
    verify_research_ledger_with_support(dir_arg, root_arg, slug_arg, strict, require_gap_matrix, render_out, None)
}

pub fn verify_research_ledger_with_support(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    strict: bool,
    require_gap_matrix: bool,
    render_out: Option<&Path>,
    min_support: Option<f64>,
) -> Result<Value, String> {
    let (safe_root, ledger_path, mut ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    let assessment = assess_research_ledger(&ledger, &safe_root, strict, require_gap_matrix, min_support);
    for c in &mut ledger.claims {
        if let Some(s) = assessment.supports.get(&c.id) {
            c.support = Some(s.clone());
        }
    }
    let violations = assessment.violations;

    let mut rendered_path: Option<String> = None;
    let mut rendered_markdown: Option<String> = None;
    if let Some(out_p) = render_out {
        if violations.is_empty() {
            let resolved_out = if out_p.is_absolute() {
                real_path(out_p)
            } else if out_p.as_os_str().is_empty() {
                ledger_path
                    .parent()
                    .unwrap_or(&safe_root)
                    .join("report.md")
            } else {
                real_path(&safe_root.join(out_p))
            };
            if !inside(&resolved_out, &safe_root) {
                return Err(format!(
                    "render output path {} escapes root {}",
                    resolved_out.display(),
                    safe_root.display()
                ));
            }
            if let Some(parent) = resolved_out.parent() {
                fs::create_dir_all(parent).map_err(|e| e.to_string())?;
            }
            let md = render_research_markdown(&ledger);
            atomic_write_text(&resolved_out, &md).map_err(|e| e.to_string())?;
            rendered_path = Some(resolved_out.to_string_lossy().into_owned());
            rendered_markdown = Some(md);
        }
    }

    let ok = violations.is_empty();
    let status = if ok { "PASS" } else { "NEEDS_WORK" };
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "verify-research",
        &ledger.slug,
        json!({"status": status, "strict": strict, "violations": violations.len(), "warnings": assessment.warnings.len()}),
    );
    Ok(json!({
        "ok": ok,
        "status": status,
        "claims_count": ledger.claims.len(),
        "gaps_count": ledger.gaps.len(),
        "violations": violations,
        "warnings": assessment.warnings,
        "claim_support": assessment.supports,
        "scope_entities": assessment.scope_entities,
        "uncovered_scope_entities": assessment.uncovered,
        "rendered_path": rendered_path,
        "markdown": rendered_markdown,
    }))
}
