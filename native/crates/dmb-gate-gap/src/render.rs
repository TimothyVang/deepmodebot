use super::*;

fn escape_md_cell(s: &str) -> String {
    s.replace('|', "\\|").replace(['\r', '\n'], " ")
}

pub(crate) fn ledger_scope_entities(ledger: &ResearchLedger) -> Vec<String> {
    if ledger.scope_entities.is_empty() {
        extract_scope_entities(&ledger.question)
    } else {
        ledger.scope_entities.clone()
    }
}

pub(crate) fn uncovered_scope_entities(ledger: &ResearchLedger, scope: &[String]) -> Vec<String> {
    if scope.is_empty() {
        return Vec::new();
    }
    let mut text = String::new();
    for c in ledger.claims.iter().filter(|c| c.is_active()) {
        for part in [&c.claim, &c.primary_receipt, &c.caveat, &c.counterfactual_check] {
            text.push_str(part);
            text.push('\n');
        }
        text.push_str(&c.tags.join(" "));
        text.push('\n');
    }
    for g in &ledger.gaps {
        for part in [&g.capability, &g.source_ref, &g.repo_evidence, &g.leverage] {
            text.push_str(part);
            text.push('\n');
        }
    }
    let lower = text.to_lowercase();
    let tokens = coverage_tokens(&text);
    scope
        .iter()
        .filter(|e| {
            let el = e.to_lowercase();
            let covered = if el.chars().all(char::is_alphanumeric) {
                tokens.contains(&el)
            } else {
                lower.contains(&el)
            };
            !covered
        })
        .cloned()
        .collect()
}

pub(crate) fn normalize_reference(raw: &str) -> String {
    let t = raw
        .trim()
        .trim_matches(|c| matches!(c, '<' | '>' | '`' | '"' | '\''))
        .trim()
        .trim_end_matches(['.', ',', ';', '/']);
    let lower = t.to_lowercase();
    let bare = lower
        .strip_prefix("https://")
        .or_else(|| lower.strip_prefix("http://"))
        .unwrap_or(&lower);
    let bare = bare.strip_prefix("www.").unwrap_or(bare);
    if let Some(doi) = bare.strip_prefix("doi.org/").or_else(|| bare.strip_prefix("dx.doi.org/")) {
        return format!("doi:{doi}");
    }
    if let Some(id) = bare.strip_prefix("arxiv.org/abs/") {
        return format!("arxiv:{id}");
    }
    bare.to_string()
}

pub(crate) fn canonical_references(ledger: &ResearchLedger) -> Vec<String> {
    let claim_refs = ledger
        .claims
        .iter()
        .filter(|c| c.is_active())
        .map(|c| c.primary_receipt.as_str());
    let gap_refs = ledger
        .gaps
        .iter()
        .flat_map(|g| [g.source_ref.as_str(), g.repo_evidence.as_str()])
        .filter(|r| !r.starts_with("scan:") && !r.starts_with("missing:"));
    let mut seen = HashSet::new();
    claim_refs
        .chain(gap_refs)
        .map(str::trim)
        .filter(|r| !r.is_empty() && seen.insert(normalize_reference(r)))
        .map(str::to_string)
        .collect()
}

fn reference_display(r: &str) -> String {
    if r.starts_with("https://") || r.starts_with("http://") {
        format!("<{r}>")
    } else if r.contains('`') {
        format!("`` {r} ``")
    } else {
        format!("`{r}`")
    }
}

pub(crate) fn references_block(refs: &[String]) -> Vec<String> {
    let mut lines = vec!["## References".to_string(), String::new()];
    if refs.is_empty() {
        lines.push("_No canonical references recorded._".to_string());
    }
    for (i, r) in refs.iter().enumerate() {
        lines.push(format!("- [{}] {}", i + 1, reference_display(r)));
    }
    lines
}

fn priority_rank(p: &str) -> u8 {
    match p {
        "P0" => 0,
        "P1" => 1,
        _ => 2,
    }
}

fn render_questions_section(questions: &[ResearchQuestion], lines: &mut Vec<String>) {
    if questions.is_empty() {
        return;
    }
    let resolved = questions.iter().filter(|q| q.status == "resolved").count();
    let high_open = questions.iter().filter(|q| q.priority == "high" && q.is_open()).count();
    lines.extend([
        "## Question Bank & Coverage".to_string(),
        String::new(),
        format!("Resolved `{resolved}/{}`; open high-priority: `{high_open}`.", questions.len()),
        String::new(),
        "| ID | Priority | Status | Question |".to_string(),
        "| :--- | :--- | :--- | :--- |".to_string(),
    ]);
    for q in questions {
        lines.push(format!(
            "| `{}` | `{}` | `{}` | {} |",
            escape_md_cell(&q.id),
            escape_md_cell(&q.priority),
            escape_md_cell(&q.status),
            escape_md_cell(&q.question)
        ));
    }
    lines.push(String::new());
}

fn render_claims_section(
    claims: &[ResearchClaim],
    ref_index: &BTreeMap<String, usize>,
    lines: &mut Vec<String>,
) -> Vec<ResearchClaim> {
    lines.extend(["## Verified Claims & Disconfirmation Receipts".to_string(), String::new()]);
    let (active, inactive): (Vec<&ResearchClaim>, Vec<&ResearchClaim>) =
        claims.iter().partition(|c| c.is_active());
    if active.is_empty() {
        lines.push("- _No active claims._".to_string());
    }
    for c in active {
        let cite = ref_index
            .get(&normalize_reference(&c.primary_receipt))
            .map(|n| format!(" [{n}]"))
            .unwrap_or_default();
        let support = c
            .support
            .as_ref()
            .map(|s| format!(" / support {} {:.2}", s.band, s.score))
            .unwrap_or_default();
        let cav = (!c.caveat.is_empty()).then(|| format!(" (Bound: {})", c.caveat)).unwrap_or_default();
        let cf = (!c.counterfactual_check.is_empty())
            .then(|| format!("; Counterfactual: {}", c.counterfactual_check))
            .unwrap_or_default();
        lines.push(format!(
            "- **{}** [{} / {} / {}{}]: {}{} — Source: `{}`; Disconfirmation probe: {}{}{}",
            c.id,
            c.evidence_tier,
            c.disconfirmation_result,
            c.curation_status,
            support,
            c.claim,
            cite,
            c.primary_receipt,
            c.disconfirmation_probe,
            cf,
            cav
        ));
    }
    inactive.into_iter().cloned().collect()
}

fn render_contradictions_and_inactive(
    contradictions: &[ResearchContradiction],
    inactive: &[ResearchClaim],
    lines: &mut Vec<String>,
) {
    if !contradictions.is_empty() {
        lines.extend([
            String::new(),
            "## Contradictions".to_string(),
            String::new(),
            "| ID | Status | Claims | Summary | Resolution |".to_string(),
            "| :--- | :--- | :--- | :--- | :--- |".to_string(),
        ]);
        for x in contradictions {
            lines.push(format!(
                "| `{}` | `{}` | `{}` vs `{}` | {} | {} |",
                escape_md_cell(&x.id),
                escape_md_cell(&x.status),
                escape_md_cell(&x.claim_a),
                escape_md_cell(&x.claim_b),
                escape_md_cell(&x.summary),
                escape_md_cell(&x.resolution)
            ));
        }
    }
    if !inactive.is_empty() {
        lines.extend([String::new(), "## Refuted / Discarded Evidence".to_string(), String::new()]);
        for c in inactive {
            lines.push(format!(
                "- **{}** [{} / {} / {}]: {} — Source: `{}`; Disconfirmation probe: {}",
                c.id,
                c.evidence_tier,
                c.disconfirmation_result,
                c.curation_status,
                c.claim,
                c.primary_receipt,
                c.disconfirmation_probe
            ));
        }
    }
}

fn render_gaps_section(gaps: &[ResearchGap], ref_index: &BTreeMap<String, usize>, lines: &mut Vec<String>) {
    lines.extend([
        String::new(),
        "## SOTA vs Target-Repo Differential Gap Matrix".to_string(),
        String::new(),
        "| ID | Priority | Capability / Invariant | Upstream Source | Repo State | Repo Evidence | Actionable Leverage |".to_string(),
        "| :--- | :--- | :--- | :--- | :--- | :--- | :--- |".to_string(),
    ]);
    let mut sorted: Vec<&ResearchGap> = gaps.iter().collect();
    sorted.sort_by_key(|g| priority_rank(&g.priority));
    for g in sorted {
        let src_cite = ref_index
            .get(&normalize_reference(&g.source_ref))
            .map(|n| format!(" [{n}]"))
            .unwrap_or_default();
        let repo_cite = ref_index
            .get(&normalize_reference(&g.repo_evidence))
            .map(|n| format!(" [{n}]"))
            .unwrap_or_default();
        lines.push(format!(
            "| `{}` | `{}` | {} | `{}`{} | `{}` | `{}`{} | {} |",
            escape_md_cell(&g.id),
            escape_md_cell(&g.priority),
            escape_md_cell(&g.capability),
            escape_md_cell(&g.source_ref),
            src_cite,
            escape_md_cell(&g.repo_state),
            escape_md_cell(&g.repo_evidence),
            repo_cite,
            escape_md_cell(&g.leverage),
        ));
    }
}

pub fn render_research_markdown(ledger: &ResearchLedger) -> String {
    let refs = canonical_references(ledger);
    let ref_index: BTreeMap<String, usize> = refs
        .iter()
        .enumerate()
        .map(|(i, r)| (normalize_reference(r), i + 1))
        .collect();
    let mut lines = vec![
        format!("# Research & Gap Brief: {}", ledger.question),
        String::new(),
        format!("As-of: `{}` | Slug: `{}`", ledger.as_of, ledger.slug),
        String::new(),
    ];
    render_questions_section(&ledger.questions, &mut lines);
    let uncovered = uncovered_scope_entities(ledger, &ledger_scope_entities(ledger));
    if !uncovered.is_empty() {
        let list: Vec<String> = uncovered.iter().map(|e| format!("`{e}`")).collect();
        lines.push(format!("> **Uncovered scope entities:** {}", list.join(", ")));
        lines.push(String::new());
    }
    let inactive = render_claims_section(&ledger.claims, &ref_index, &mut lines);
    render_contradictions_and_inactive(&ledger.contradictions, &inactive, &mut lines);
    render_gaps_section(&ledger.gaps, &ref_index, &mut lines);
    lines.push(String::new());
    lines.extend(references_block(&refs));
    let files_checked = ledger.repo_gap_baseline.get("files_checked").and_then(Value::as_u64).unwrap_or(0);
    let counts = ledger.repo_gap_baseline.get("counts");
    let p0 = counts.and_then(|c| c.get("P0")).and_then(Value::as_u64).unwrap_or(0);
    let p1 = counts.and_then(|c| c.get("P1")).and_then(Value::as_u64).unwrap_or(0);
    let p2 = counts.and_then(|c| c.get("P2")).and_then(Value::as_u64).unwrap_or(0);
    lines.extend([
        String::new(),
        "## Deterministic Repo Gap Baseline".to_string(),
        String::new(),
        format!("- Scanned `{files_checked}` files: `P0={p0}`, `P1={p1}`, `P2={p2}`."),
        String::new(),
    ]);
    lines.join("\n")
}
