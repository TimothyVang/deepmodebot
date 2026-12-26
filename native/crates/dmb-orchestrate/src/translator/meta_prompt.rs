use crate::translator::domain_500::{generate_domain_500, Domain500Catalog, EntryKind, EntryPriority};
use crate::translator::signature::{
    render_signature, AdapterKind, FieldConstraints, FieldType, HarnessTarget, PinnedVisualRef,
    SignatureField, SpecSignature,
};
use chrono::Utc;
use dmb_core::crypto::sha256_hex;
use dmb_state::scope_contract::{load_scope_contract, ScopeContract};
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct RefinementEdit {
    pub pass: usize,
    pub stage: String,
    pub summary: String,
    pub items_added: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct TranslateRequest {
    pub prompt: String,
    #[serde(default)]
    pub root: Option<PathBuf>,
    #[serde(default)]
    pub harness: Option<String>,
    #[serde(default)]
    pub adapter: Option<String>,
    #[serde(default)]
    pub signature_override: Option<SpecSignature>,
    #[serde(default)]
    pub signature_string: Option<String>,
    #[serde(default)]
    pub pinned_refs: Vec<PinnedVisualRef>,
    #[serde(default)]
    pub pinned_entry_ids: Vec<String>,
    #[serde(default)]
    pub scope_override: Option<ScopeContract>,
    #[serde(default = "default_true")]
    pub persist_catalog: bool,
}

fn default_true() -> bool {
    true
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct TranslateResult {
    pub raw_prompt: String,
    pub was_vague: bool,
    pub vagueness_reasons: Vec<String>,
    pub harness: String,
    pub adapter: String,
    pub signature: SpecSignature,
    pub domain_catalog: Domain500Catalog,
    pub writer_trace: Vec<RefinementEdit>,
    pub pinned_refs: Vec<PinnedVisualRef>,
    pub scope_contract: Option<ScopeContract>,
    pub catalog_path: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub unmatched_pinned_ids: Vec<String>,
    pub translated_prompt: String,
}

pub fn analyze_vagueness(prompt: &str) -> (bool, Vec<String>) {
    let trimmed = prompt.trim();
    if trimmed.is_empty() {
        return (true, vec!["empty_prompt".to_string()]);
    }
    if trimmed.contains("<task_schema") || trimmed.contains("## Harness Execution Contract") {
        return (false, Vec::new());
    }

    let lower = trimmed.to_ascii_lowercase();
    let words: Vec<&str> = trimmed
        .split_whitespace()
        .filter(|w| !w.is_empty())
        .collect();
    let mut reasons = Vec::new();

    if words.len() <= 14 {
        reasons.push("short_or_shorthand".to_string());
    }

    let has_file_or_code_anchor = trimmed.contains('`')
        || [".rs", ".ts", ".tsx", ".js", ".py", ".go", ".html", ".css", ".sql", ".json", ".toml", ".md"]
            .iter()
            .any(|ext| lower.contains(ext));
    if !has_file_or_code_anchor {
        reasons.push("no_concrete_file_anchor".to_string());
    }

    let has_acceptance_oracle = [
        "cargo test", "npm test", "pytest", "vitest", "playwright", "verify", "assert",
        "exit 0", "screenshot", "benchmark", "acceptance", "oracle", "prove",
    ]
    .iter()
    .any(|kw| lower.contains(kw));
    if !has_acceptance_oracle {
        reasons.push("missing_acceptance_oracle".to_string());
    }

    let fuzzy_words = [
        "better", "nicer", "cleaner", "good", "cool", "sick", "stuff", "things", "somehow",
        "vibe", "fuzzy", "vague", "improve", "fix it", "make it", "looks off", "feels off",
        "polish", "cleanup",
    ];
    if fuzzy_words.iter().any(|fw| lower.contains(fw)) {
        reasons.push("fuzzy_qualitative_language".to_string());
    }

    let has_explicit_spec_structure = trimmed.contains("## ")
        || trimmed.contains("1.") && trimmed.contains("2.") && words.len() > 40;

    let is_vague = !has_explicit_spec_structure
        && (reasons.len() >= 2 || (words.len() <= 10 && !has_file_or_code_anchor));
    (is_vague, reasons)
}

pub fn is_vague_prompt(prompt: &str) -> bool {
    analyze_vagueness(prompt).0
}

pub fn is_read_only_prompt(prompt: &str) -> bool {
    let lower = prompt.trim().to_ascii_lowercase();
    let explicit_read_only = [
        "without editing", "do not edit", "don't edit", "no edits", "without modifying",
        "do not modify", "explain how to", "describe how to", "how would you", "just explain",
    ];
    if explicit_read_only.iter().any(|phrase| lower.contains(phrase)) {
        return true;
    }
    let edit_verbs = [
        "fix", "add", "build", "create", "implement", "refactor", "edit", "update", "change",
        "patch", "write", "delete", "remove", "make", "improve", "upgrade", "optimize", "wire",
        "install", "migrate",
    ];
    if edit_verbs.iter().any(|v| {
        lower.split(|c: char| !c.is_ascii_alphanumeric()).any(|tok| tok == *v)
    }) {
        return false;
    }
    let read_prefixes = [
        "summarize", "explain", "describe", "review", "audit", "list", "inspect", "show",
        "read", "what is", "what are", "how does", "how do", "why does", "where is", "trace",
        "compare", "analyze",
    ];
    read_prefixes.iter().any(|p| lower.starts_with(p) || lower.contains(&format!(" {p} ")))
}

fn read_only_signature_for_domain(domain_label: &str, raw_prompt: &str) -> SpecSignature {
    let instructions = format!(
        "Perform read-only analysis in the `{domain_label}` domain using verified files and \
         domain terminology. Do NOT edit files or propose unrequested patches. \
         Original operator question: \"{}\"",
        raw_prompt.trim().replace('\n', " ")
    );
    let fields = vec![
        SignatureField::input(
            "operator_intent",
            FieldType::Str,
            "Read-only operator question preserved verbatim.",
        )
        .with_constraints(FieldConstraints {
            min_length: Some(3),
            required: true,
            ..Default::default()
        }),
        SignatureField::input(
            "domain_500_grounding",
            FieldType::Json,
            "Relevant domain subsystems, expert vocabulary, and inspection lenses.",
        ),
        SignatureField::input(
            "visual_video_anchors",
            FieldType::List(Box::new(FieldType::Image)),
            "Pinned reference images or videos for read-only inspection.",
        )
        .with_constraints(FieldConstraints {
            required: false,
            ..Default::default()
        }),
        SignatureField::output(
            "grounded_analysis",
            FieldType::Str,
            "Evidence-backed answer using exact domain terms and observed behavior.",
        ),
        SignatureField::output(
            "evidence_citations",
            FieldType::Str,
            "Exact file:line anchors and commands supporting every claim.",
        ),
    ];
    SpecSignature::new("DeepmodeReadOnlyTranslator", instructions, fields)
}

fn default_signature_for_domain(domain_label: &str, raw_prompt: &str) -> SpecSignature {
    if is_read_only_prompt(raw_prompt) {
        return read_only_signature_for_domain(domain_label, raw_prompt);
    }
    let instructions = format!(
        "Translate and execute the operator's intent in the `{domain_label}` domain using \
         strict specification-syntax separation, pinned visual/video anchors, domain-grounded \
         subsystems and negative-space invariants, and bounded anchor+delta scope constraints. \
         Original operator request: \"{}\"",
        raw_prompt.trim().replace('\n', " ")
    );
    let fields = vec![
        SignatureField::input(
            "operator_intent",
            FieldType::Str,
            "Decoded user intent preserved verbatim without losing requirements.",
        )
        .with_constraints(FieldConstraints {
            min_length: Some(3),
            required: true,
            ..Default::default()
        }),
        SignatureField::input(
            "domain_500_grounding",
            FieldType::Json,
            "Top-priority domain subsystems, expert jargon, and negative-space failure modes (plus pointer to full 500-entry catalog).",
        ),
        SignatureField::input(
            "visual_video_anchors",
            FieldType::List(Box::new(FieldType::Image)),
            "Pinned reference images, sprite sheets, and video timestamp anchors from the Visual Reference Tree.",
        )
        .with_constraints(FieldConstraints {
            required: false,
            ..Default::default()
        }),
        SignatureField::input(
            "scope_contract",
            FieldType::Json,
            "Read-only anchors, bounded delta objective, allow_paths, forbid_paths, and line budget.",
        )
        .with_constraints(FieldConstraints {
            required: false,
            ..Default::default()
        }),
        SignatureField::output(
            "architecture_and_subsystems",
            FieldType::Str,
            "Concrete subsystem design using verified domain terminology.",
        ),
        SignatureField::output(
            "bounded_delta_patch",
            FieldType::Code,
            "Surgical implementation strictly inside allowed paths without mutating read-only anchors.",
        ),
        SignatureField::output(
            "verification_proof",
            FieldType::Str,
            "Real executed test commands, runtime artifacts, and visual/video comparisons proving completion.",
        ),
        SignatureField::output(
            "canvas_verdict",
            FieldType::Literal(vec![
                "win".to_string(),
                "improved".to_string(),
                "loss".to_string(),
            ]),
            "Recorded outcome and wins/losses/improvements for the Visual Reference Tree.",
        ),
    ];
    SpecSignature::new("DeepmodeMetaTranslator", instructions, fields)
}

fn format_compact_grounding(
    catalog: &Domain500Catalog,
    pinned_ids: &[String],
    catalog_path: Option<&str>,
) -> (String, Vec<String>) {
    let mut lines = Vec::new();
    let mut unmatched_pins = Vec::new();
    lines.push(format!(
        "Primary Domain: {} ({}) | Secondary: {} | Total Unique Entries: {}/{}",
        catalog.primary_domain_label,
        catalog.primary_domain,
        catalog.secondary_domains.join(", "),
        catalog.unique_terms,
        catalog.total_entries
    ));
    if let Some(p) = catalog_path {
        lines.push(format!("Full 500-Entry Catalog File: `{p}`"));
    }

    if !pinned_ids.is_empty() {
        let mut matched = Vec::new();
        for pin_id in pinned_ids {
            if let Some(entry) = catalog
                .entries
                .iter()
                .find(|e| e.id.eq_ignore_ascii_case(pin_id))
            {
                matched.push(entry);
            } else {
                unmatched_pins.push(pin_id.clone());
            }
        }
        if !matched.is_empty() {
            lines.push("Operator-Pinned Domain Terms & Gaps:".to_string());
            for entry in matched {
                lines.push(format!(
                    "  - [{}][{}][{}] {} ({}) -> {}",
                    entry.id,
                    entry.priority.as_str(),
                    entry.kind.as_str(),
                    entry.term,
                    entry.subsystem,
                    entry.harness_directive
                ));
            }
        }
    }

    lines.push("Core Subsystems:".to_string());
    for entry in catalog
        .entries
        .iter()
        .filter(|e| e.kind == EntryKind::Subsystem && e.priority == EntryPriority::P0)
        .take(10)
    {
        lines.push(format!(
            "  - [{}] {} — {}",
            entry.id, entry.term, entry.plain_meaning
        ));
    }

    lines.push("High-Leverage Domain Jargon (P0):".to_string());
    for entry in catalog
        .entries
        .iter()
        .filter(|e| e.kind == EntryKind::Jargon && e.priority == EntryPriority::P0)
        .take(12)
    {
        lines.push(format!(
            "  - [{}] {} ({}) — {} | Action: {}",
            entry.id, entry.term, entry.subsystem, entry.plain_meaning, entry.harness_directive
        ));
    }

    lines.push("Critical Negative-Space Gaps & Failure Modes (P0):".to_string());
    for entry in catalog
        .entries
        .iter()
        .filter(|e| e.kind == EntryKind::Gap && e.priority == EntryPriority::P0)
        .take(12)
    {
        lines.push(format!(
            "  - [{}] {} ({}) — {} | Guard: {}",
            entry.id, entry.term, entry.subsystem, entry.plain_meaning, entry.harness_directive
        ));
    }

    (lines.join("\n"), unmatched_pins)
}

fn format_scope_block(scope: &ScopeContract) -> String {
    let mut lines = Vec::new();
    lines.push(format!(
        "Active: {} | Delta Objective: {}",
        scope.active,
        if scope.delta_objective.trim().is_empty() {
            "(unspecified)"
        } else {
            scope.delta_objective.trim()
        }
    ));
    if !scope.anchors.is_empty() {
        let anchors: Vec<String> = scope
            .anchors
            .iter()
            .map(|a| {
                format!(
                    "`{}` ({}{})",
                    a.path,
                    if a.read_only { "READ-ONLY" } else { "ref" },
                    if a.reason.is_empty() {
                        String::new()
                    } else {
                        format!(": {}", a.reason)
                    }
                )
            })
            .collect();
        lines.push(format!("Locked Anchors: {}", anchors.join("; ")));
    }
    if !scope.allow_paths.is_empty() {
        lines.push(format!("Allow Paths: {}", scope.allow_paths.join(", ")));
    }
    if !scope.forbid_paths.is_empty() {
        lines.push(format!("Forbid Paths: {}", scope.forbid_paths.join(", ")));
    }
    if scope.max_files > 0 || scope.max_changed_lines > 0 {
        lines.push(format!(
            "Delta Budget: max_files={}, max_changed_lines={}",
            scope.max_files, scope.max_changed_lines
        ));
    }
    if !scope.locked_invariants.is_empty() {
        lines.push(format!(
            "Locked Invariants: {}",
            scope.locked_invariants.join(" | ")
        ));
    }
    lines.join("\n")
}

fn persist_domain_500_catalog(root: &Path, prompt: &str, catalog: &Domain500Catalog) -> Option<String> {
    let dir = root.join(".scratch").join("translator");
    fs::create_dir_all(&dir).ok()?;
    let hash = sha256_hex(prompt.as_bytes());
    let filename = format!(
        "domain-500-{}-{}.json",
        catalog.primary_domain,
        &hash[..10]
    );
    let path = dir.join(&filename);
    let body = serde_json::to_string_pretty(catalog).ok()?;
    fs::write(&path, body).ok()?;
    Some(format!(".scratch/translator/{filename}"))
}

fn bind_signature_inputs(
    sig: &SpecSignature,
    raw_prompt: &str,
    grounding_text: &str,
    ref_lines: &[String],
    scope_text: &str,
) -> Vec<(String, String)> {
    let visual_text = if ref_lines.is_empty() {
        "None pinned yet (attach images/videos in Deepmode Studio Visual Canvas).".to_string()
    } else {
        ref_lines.join("\n")
    };
    let mut bound = vec![
        ("operator_intent".to_string(), raw_prompt.to_string()),
        ("domain_500_grounding".to_string(), grounding_text.to_string()),
        ("visual_video_anchors".to_string(), visual_text.clone()),
        ("scope_contract".to_string(), scope_text.to_string()),
    ];
    let has_default_intent = sig.input_fields().any(|f| f.name == "operator_intent");
    for (idx, f) in sig.input_fields().enumerate() {
        if bound.iter().any(|(k, _)| k == &f.name) {
            continue;
        }
        let lower_n = f.name.to_ascii_lowercase();
        let val = if !has_default_intent && idx == 0 {
            raw_prompt.to_string()
        } else if lower_n.contains("ref") || lower_n.contains("image") || lower_n.contains("video") {
            visual_text.clone()
        } else if lower_n.contains("scope") || lower_n.contains("anchor") || lower_n.contains("constraint") {
            scope_text.to_string()
        } else {
            grounding_text.to_string()
        };
        bound.push((f.name.clone(), val));
    }
    bound
}

pub fn translate_prompt(req: &TranslateRequest) -> Result<TranslateResult, String> {
    let raw_prompt = req.prompt.trim().to_string();
    if raw_prompt.is_empty() {
        return Err("prompt is required for translation".to_string());
    }

    let harness = HarnessTarget::parse(req.harness.as_deref().unwrap_or("omp"));
    let adapter = AdapterKind::parse(req.adapter.as_deref().unwrap_or("harness"));
    let mut trace: Vec<RefinementEdit> = Vec::with_capacity(5);

    let (was_vague, vagueness_reasons) = analyze_vagueness(&raw_prompt);
    let catalog = generate_domain_500(&raw_prompt, req.root.as_deref());

    let mut sig = if let Some(custom) = &req.signature_override {
        custom.clone()
    } else if let Some(sig_str) = &req.signature_string {
        SpecSignature::parse(sig_str, None)?
    } else {
        default_signature_for_domain(&catalog.primary_domain_label, &raw_prompt)
    };
    trace.push(RefinementEdit {
        pass: 1,
        stage: "spec_signature_separation".to_string(),
        summary: format!(
            "Separated declarative SpecSignature `{}` ({} inputs -> {} outputs); vague={was_vague}",
            sig.name,
            sig.input_fields().count(),
            sig.output_fields().count()
        ),
        items_added: sig.fields.len(),
    });

    let catalog_path = if req.persist_catalog {
        req.root
            .as_deref()
            .and_then(|r| persist_domain_500_catalog(r, &raw_prompt, &catalog))
    } else {
        None
    };
    let (grounding_text, unmatched_pinned_ids) =
        format_compact_grounding(&catalog, &req.pinned_entry_ids, catalog_path.as_deref());
    sig = sig.append_instructions(format!(
        "Ground all architectural decisions in the detected `{}` domain ({} unique subsystems/jargon/gaps synthesized; never ship shallow stubs).",
        catalog.primary_domain_label, catalog.unique_terms
    ));
    trace.push(RefinementEdit {
        pass: 2,
        stage: "domain_500_grounding".to_string(),
        summary: format!(
            "Synthesized {} unique domain entries across {} subsystems (primary: {}, secondary: {})",
            catalog.unique_terms,
            catalog.subsystems.len(),
            catalog.primary_domain,
            catalog.secondary_domains.join(", ")
        ),
        items_added: catalog.unique_terms,
    });

    let mut ref_lines = Vec::new();
    for r in &req.pinned_refs {
        let ts = r.timestamp_sec.map(|t| format!(" @{t}s")).unwrap_or_default();
        ref_lines.push(format!(
            "[{}][{}] {} ({}{}): {} | wins={} | losses={}",
            r.status.to_uppercase(),
            r.media_kind,
            r.label,
            r.path_or_url,
            ts,
            r.notes,
            r.wins.join("; "),
            r.losses.join("; ")
        ));
    }
    if !req.pinned_refs.is_empty() {
        sig = sig.append_instructions(format!(
            "Match the {} pinned visual/video reference anchor(s); preserve recorded wins and forbid recorded losses.",
            req.pinned_refs.len()
        ));
    }
    trace.push(RefinementEdit {
        pass: 3,
        stage: "visual_video_anchor_binding".to_string(),
        summary: format!(
            "Bound {} pinned visual/video reference node(s) into typed multi-modal input slots",
            req.pinned_refs.len()
        ),
        items_added: req.pinned_refs.len(),
    });

    let scope_contract = req
        .scope_override
        .clone()
        .or_else(|| req.root.as_deref().and_then(load_scope_contract));
    let scope_text = scope_contract
        .as_ref()
        .map(format_scope_block)
        .unwrap_or_else(|| "No active ScopeContract file; keep changes strictly minimal and anchored to verified files.".to_string());
    if let Some(sc) = &scope_contract {
        if sc.active {
            sig = sig.append_instructions(format!(
                "Enforce Anchor+Delta ScopeContract `{}`: never edit read-only anchors or forbidden paths.",
                sc.name
            ));
        }
    }
    trace.push(RefinementEdit {
        pass: 4,
        stage: "anchor_delta_scope_constraints".to_string(),
        summary: if scope_contract.as_ref().is_some_and(|s| s.active) {
            "Injected active Anchor+Delta ScopeContract into specification and payload".to_string()
        } else {
            "Applied default containment guidance (no active .deepmodebot/scope-contract.json)".to_string()
        },
        items_added: scope_contract
            .as_ref()
            .map(|s| s.anchors.len() + s.allow_paths.len() + s.forbid_paths.len())
            .unwrap_or(0),
    });

    let bound_inputs = bind_signature_inputs(&sig, &raw_prompt, &grounding_text, &ref_lines, &scope_text);
    let translated_prompt =
        render_signature(&sig, adapter, harness, &bound_inputs, &req.pinned_refs);
    trace.push(RefinementEdit {
        pass: 5,
        stage: "adapter_syntax_compilation".to_string(),
        summary: format!(
            "Compiled immutable SpecSignature via `{}` adapter for `{}` harness ({} chars, {})",
            adapter.as_str(),
            harness.as_str(),
            translated_prompt.len(),
            Utc::now().format("%H:%M:%SZ")
        ),
        items_added: 1,
    });

    Ok(TranslateResult {
        raw_prompt,
        was_vague,
        vagueness_reasons,
        harness: harness.as_str().to_string(),
        adapter: adapter.as_str().to_string(),
        signature: sig,
        domain_catalog: catalog,
        writer_trace: trace,
        pinned_refs: req.pinned_refs.clone(),
        scope_contract,
        catalog_path,
        unmatched_pinned_ids,
        translated_prompt,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn translator_meta_prompt_functor_monad_translates_vague_prompt_end_to_end() {
        assert!(is_vague_prompt("make the boss sprite attack look sick"));
        assert!(is_vague_prompt("fix the ui"));
        assert!(!is_vague_prompt("<task_schema name=\"x\"><instructions>y</instructions></task_schema>"));

        let res = translate_prompt(&TranslateRequest {
            prompt: "make the boss sprite attack look sick".into(),
            root: None,
            harness: Some("omp".into()),
            adapter: Some("harness".into()),
            pinned_refs: vec![PinnedVisualRef {
                id: "ref-king".into(),
                label: "king · try A".into(),
                media_kind: "video".into(),
                path_or_url: "refs/king-slam.mp4".into(),
                status: "anchor".into(),
                timestamp_sec: Some(4),
                notes: "Match smear arc at 4s".into(),
                parent_id: String::new(),
                wins: vec!["Punchy anticipation pose".into()],
                losses: vec!["Green screen halo".into()],
                improvements: vec!["Add 2 settle frames".into()],
            }],
            persist_catalog: false,
            ..Default::default()
        })
        .unwrap();

        assert!(res.was_vague);
        assert_eq!(res.domain_catalog.primary_domain, "game_dev_visual");
        assert_eq!(res.domain_catalog.total_entries, 500);
        assert_eq!(res.domain_catalog.unique_terms, 500);
        assert_eq!(res.writer_trace.len(), 5);
        assert!(res.translated_prompt.contains("<task_schema"));
        assert!(res.translated_prompt.contains("<visual_anchor"));
        assert!(res.translated_prompt.contains("timestamp_sec=\"4\""));
        assert!(res.translated_prompt.contains("Harness Execution Contract (omp)"));
    }

    #[test]
    fn translator_preserves_read_only_intent_and_custom_signature_payloads() {
        let ro = translate_prompt(&TranslateRequest {
            prompt: "summarize this repository".into(),
            harness: Some("omp".into()),
            adapter: Some("harness".into()),
            persist_catalog: false,
            ..Default::default()
        })
        .unwrap();
        assert_eq!(ro.signature.name, "DeepmodeReadOnlyTranslator");
        assert!(ro.translated_prompt.contains("read-only"));
        assert!(!ro.translated_prompt.contains("dmb spec init"));

        let custom = translate_prompt(&TranslateRequest {
            prompt: "explain why the boss sprite flickers".into(),
            harness: Some("claude".into()),
            adapter: Some("xml".into()),
            signature_string: Some("question -> answer".into()),
            persist_catalog: false,
            ..Default::default()
        })
        .unwrap();
        assert!(custom.translated_prompt.contains("<data name=\"question\""));
        assert!(custom
            .translated_prompt
            .contains("explain why the boss sprite flickers"));

        let ro_override = translate_prompt(&TranslateRequest {
            prompt: "explain how to fix this without editing files".into(),
            harness: Some("omp".into()),
            adapter: Some("harness".into()),
            persist_catalog: false,
            ..Default::default()
        })
        .unwrap();
        assert_eq!(ro_override.signature.name, "DeepmodeReadOnlyTranslator");
        assert!(!ro_override.translated_prompt.contains("dmb spec init"));

        let extra_in = translate_prompt(&TranslateRequest {
            prompt: "make boss slam stronger".into(),
            harness: Some("omp".into()),
            adapter: Some("xml".into()),
            signature_string: Some("operator_intent, context -> answer".into()),
            persist_catalog: false,
            ..Default::default()
        })
        .unwrap();
        assert!(extra_in.translated_prompt.contains("<data name=\"context\""));
        assert!(!extra_in
            .translated_prompt
            .contains("name=\"context\" type=\"text/plain\" declared_type=\"str\" desc=\"Input context.\"></data>"));
    }
}
