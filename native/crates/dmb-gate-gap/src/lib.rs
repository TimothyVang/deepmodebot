use dmb_gate_base::util::{json_escape, parallel_map, walk_files};
use dmb_core::paths::{atomic_write_text, inside, real_path};
use dmb_core::time::now_iso8601;
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::fs;
use std::io::Write as _;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::{LazyLock, OnceLock};

mod citations;
mod cli;
mod ledger;
mod render;
mod scan;
mod support;
mod verify;

pub use citations::*;
use cli::*;
pub use ledger::*;
pub use render::*;
pub use scan::*;
pub use support::*;
pub use verify::*;
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct GapFinding {
    pub severity: &'static str,
    pub rule: &'static str,
    pub file: String,
    pub line: usize,
    pub message: String,
    pub fix: String,
}

const EVIDENCE_TIERS: &[&str] = &[
    "code-verified",
    "peer-reviewed",
    "spec-rfc",
    "measured",
    "preprint",
    "docs-only",
    "unverified",
];
const DISCONFIRM_RESULTS: &[&str] = &["survived", "qualified", "refuted"];
const REPO_STATES: &[&str] = &["missing", "partial", "stubbed", "divergent", "parity"];
const PRIORITIES: &[&str] = &["P0", "P1", "P2"];
const CODE_EXTS: &[&str] = &["py", "mjs", "cjs", "js", "ts", "tsx", "jsx", "rs", "go", "sh"];
const CURATION_STATES: &[&str] = &["raw", "curated", "discarded"];
const QUESTION_STATES: &[&str] = &["pending", "in_progress", "resolved", "failed", "discarded"];
const QUESTION_PRIORITIES: &[&str] = &["high", "medium", "low"];
const CONTRADICTION_STATES: &[&str] = &["open", "resolved"];
const SURVIVED_SUPPORT_FLOOR: f64 = 0.12;
const MEDIUM_SUPPORT_FLOOR: f64 = 0.25;
const HIGH_SUPPORT_FLOOR: f64 = 0.50;
const QUESTION_DUP_JACCARD: f64 = 0.55;
const CLAIM_DUP_JACCARD: f64 = 0.85;
const SUPPORT_CONTEXT_LINES: usize = 5;
const SUPPORT_HEAD_LINES: usize = 120;
const SUPPORT_MIN_WINDOW_CHARS: usize = 150;

const STOPWORDS: &[&str] = &[
    "a", "about", "above", "across", "after", "again", "against", "all", "also", "am", "among", "an",
    "and", "any", "are", "as", "at", "be", "been", "before", "being", "below", "between", "both",
    "but", "by", "can", "could", "did", "do", "does", "doing", "done", "down", "during", "each",
    "else", "few", "for", "from", "further", "had", "has", "have", "having", "he", "her", "here",
    "his", "how", "i", "if", "in", "into", "is", "it", "its", "just", "may", "me", "might", "more",
    "most", "must", "my", "no", "nor", "not", "of", "off", "on", "only", "onto", "or", "other",
    "our", "out", "over", "own", "per", "same", "shall", "she", "should", "so", "some", "such",
    "than", "that", "the", "their", "them", "then", "there", "these", "they", "this", "those",
    "through", "to", "too", "under", "up", "very", "via", "vs", "was", "we", "were", "what", "when",
    "where", "whether", "which", "while", "who", "whom", "whose", "why", "will", "with", "within",
    "without", "would", "yes", "you", "your",
];
const SCOPE_LEAD_WORDS: &[&str] = &[
    "analyse", "analysis", "analyze", "assess", "audit", "best", "build", "check", "compare",
    "comparison", "current", "deep", "describe", "design", "determine", "discuss", "evaluate",
    "evaluation", "examine", "explain", "find", "future", "give", "guide", "identify", "implement",
    "improve", "introduction", "investigate", "latest", "list", "map", "modern", "new", "outline",
    "overview", "propose", "provide", "recommend", "research", "review", "show", "state", "study",
    "summarise", "summarize", "survey", "tell", "top", "use", "using", "verify", "versus",
];
const GENERIC_ACRONYMS: &[&str] = &[
    "ai", "api", "cpu", "gpu", "http", "https", "json", "llm", "ml", "nlp", "sdk", "sql", "url", "xml",
];
const HYPHEN_PREFIX_WORDS: &[&str] = &[
    "anti", "built", "co", "cross", "double", "end", "first", "full", "half", "high", "large", "long",
    "low", "multi", "next", "non", "open", "post", "pre", "re", "real", "self", "semi", "short",
    "single", "small", "state", "sub", "top", "well", "wide", "zero",
];
const SHORT_TECH_TOKENS: &[&str] = &[
    "db", "io", "ip", "os", "fs", "ui", "go", "ts", "js", "py", "rs", "ci", "pr", "kv", "s3", "ml",
    "ai", "rl", "v1", "v2", "v3",
];
const META_FILLER_PHRASES: &[&str] = &[
    "the provided text",
    "the provided context",
    "the given text",
    "the provided document",
    "based on the information provided",
    "according to the text",
    "as an ai",
    "this passage",
];

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct ClaimSupport {
    pub score: f64,
    pub band: String,
    pub phrase_score: f64,
    pub term_score: f64,
    pub numeric_score: Option<f64>,
    pub matched_terms: usize,
    pub total_terms: usize,
}

fn default_curation_status() -> String {
    "raw".to_string()
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ResearchClaim {
    pub id: String,
    pub claim: String,
    pub evidence_tier: String,
    pub primary_receipt: String,
    pub receipt_kind: String,
    pub disconfirmation_probe: String,
    pub disconfirmation_result: String,
    #[serde(default)]
    pub caveat: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub question_id: String,
    #[serde(default = "default_curation_status")]
    pub curation_status: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub tags: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub counterfactual_check: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub specific_to_reference: Option<bool>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub support: Option<ClaimSupport>,
}

impl ResearchClaim {
    fn is_active(&self) -> bool {
        self.curation_status != "discarded" && self.disconfirmation_result != "refuted"
    }
}

#[derive(Clone, Debug, Default)]
pub struct ClaimAnnotations {
    pub question_id: String,
    pub curation_status: String,
    pub tags: Vec<String>,
    pub counterfactual_check: String,
    pub specific_to_reference: Option<bool>,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ResearchQuestion {
    pub id: String,
    pub question: String,
    pub status: String,
    pub priority: String,
    #[serde(default)]
    pub discovered_by: String,
    #[serde(default)]
    pub last_error: String,
    #[serde(default)]
    pub created_at: String,
    #[serde(default)]
    pub updated_at: String,
}

impl ResearchQuestion {
    fn is_open(&self) -> bool {
        matches!(self.status.as_str(), "pending" | "in_progress" | "failed")
    }
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ResearchContradiction {
    pub id: String,
    pub claim_a: String,
    pub claim_b: String,
    pub summary: String,
    pub status: String,
    #[serde(default)]
    pub resolution: String,
    #[serde(default)]
    pub resolution_question: String,
    #[serde(default)]
    pub created_at: String,
    #[serde(default)]
    pub updated_at: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ResearchGap {
    pub id: String,
    pub capability: String,
    pub source_ref: String,
    pub repo_state: String,
    pub repo_evidence: String,
    pub priority: String,
    pub leverage: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ResearchLedger {
    pub schema_version: u32,
    pub slug: String,
    pub root: String,
    pub question: String,
    pub as_of: String,
    #[serde(default)]
    pub sources: Vec<String>,
    #[serde(default)]
    pub has_code_files: bool,
    #[serde(default)]
    pub repo_gap_baseline: Value,
    #[serde(default)]
    pub claims: Vec<ResearchClaim>,
    #[serde(default)]
    pub gaps: Vec<ResearchGap>,
    #[serde(default)]
    pub scope_entities: Vec<String>,
    #[serde(default)]
    pub questions: Vec<ResearchQuestion>,
    #[serde(default)]
    pub contradictions: Vec<ResearchContradiction>,
}

pub fn run(args: &[String]) -> ExitCode {
    match args.first().map(String::as_str) {
        None => run_scan(&[]),
        Some("scan") => run_scan(&args[1..]),
        Some("-h" | "--help" | "help") => {
            println!("{GAP_USAGE}");
            ExitCode::SUCCESS
        }
        Some(first) if first.starts_with('-') => run_scan(args),
        Some(name) => dispatch_research_subcmd(name, &args[1..]).unwrap_or_else(|| {
            eprintln!("dmb-gate gap error: unknown subcommand `{name}`\n{GAP_USAGE}");
            ExitCode::from(2)
        }),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn python_oneliner_tuple_except_and_nested_concrete_parity() {
        let src = "\
from typing import Protocol

def oneliner(): pass

def tuple_swallow():
    try:
        work()
    except (ValueError, Exception):
        pass

class SubProto(Protocol):
    def proto_method(self) -> int:
        ...

    class NestedConcrete:
        def concrete_stub(self):
            pass
";
        let mut out = Vec::new();
        scan_python_file_gaps("src/tricky.py", src, &mut out);
        let hits: Vec<(&str, usize, &str)> = out
            .iter()
            .map(|f| (f.rule, f.line, f.message.as_str()))
            .collect();
        assert!(
            hits.iter()
                .any(|(r, ln, m)| *r == "hollow-stub-body" && *ln == 3 && m.contains("oneliner")),
            "expected oneliner stub finding, got {:?}",
            hits
        );
        assert!(
            hits.iter()
                .any(|(r, ln, _)| *r == "swallowed-exception" && *ln == 8),
            "expected tuple broad except finding at line 8, got {:?}",
            hits
        );
        assert!(
            !hits.iter().any(|(_, _, m)| m.contains("proto_method")),
            "Protocol method must remain exempt, got {:?}",
            hits
        );
        assert!(
            hits.iter().any(|(r, ln, m)| *r == "hollow-stub-body"
                && *ln == 16
                && m.contains("concrete_stub")),
            "nested concrete class stub inside Protocol must be flagged, got {:?}",
            hits
        );
    }

    #[test]
    fn research_ledger_full_lifecycle_strict_verify_render_and_unknown_subcmd() {
        let repo = dmb_gate_base::testing::TestRepo::new("gap-research-ledger");
        let root = &repo.0;
        fs::create_dir_all(root.join("src")).unwrap();
        fs::write(root.join("src/lib.rs"), "pub fn alpha() -> i32 {\n    42\n}\n").unwrap();
        let root_s = root.to_string_lossy().into_owned();

        // Unknown subcommand MUST fail with exit code 2 (never silent OK!)
        assert_eq!(run(&["bogus-subcmd".into()]), ExitCode::from(2));
        assert_eq!(run(&["scan".into(), "--unknown-flag".into()]), ExitCode::from(2));

        // 1. init-research
        let init = init_research_ledger(
            root,
            "ed25519-strict",
            "How should Ed25519 verification reject small-order keys?",
            &["https://datatracker.ietf.org/doc/html/rfc8032".into()],
            false,
        )
        .unwrap();
        assert_eq!(init["ok"], true);
        let ledger_dir = PathBuf::from(init["dir"].as_str().unwrap());
        assert!(ledger_dir.join("ledger.json").is_file());

        // Empty ledger fails strict verification
        let v0 = verify_research_ledger(Some(&ledger_dir), None, None, true, false, None).unwrap();
        assert_eq!(v0["ok"], false);
        assert_eq!(v0["status"], "NEEDS_WORK");

        // Shallow disconfirmation probe must be rejected
        assert!(record_research_claim(
            Some(&ledger_dir),
            None,
            None,
            "C0",
            "RFC 8032 allows cofactored verification",
            "spec-rfc",
            "https://datatracker.ietf.org/doc/html/rfc8032",
            "checked",
            "survived",
            "",
        )
        .is_err());

        // Path traversal receipt escaping root must be rejected
        assert!(record_research_claim(
            Some(&ledger_dir),
            None,
            None,
            "C-esc",
            "Escaped file",
            "code-verified",
            "../outside.rs:1",
            "Checked source code lines for boundary issues",
            "survived",
            "",
        )
        .is_err());

        // Docs-only claim with universal guarantee language fails verification
        record_research_claim(
            Some(&ledger_dir),
            None,
            None,
            "C1",
            "This implementation always works with zero bugs",
            "docs-only",
            "https://example.com/docs",
            "Checked open issues and changelog for known regressions",
            "survived",
            "",
        )
        .unwrap();
        let v_docs = verify_research_ledger(Some(&ledger_dir), None, None, true, false, None).unwrap();
        assert_eq!(v_docs["ok"], false);
        let viols_docs = v_docs["violations"].as_array().unwrap();
        assert!(viols_docs.iter().any(|v| v.as_str().unwrap().contains("universal guarantee")));
        assert!(viols_docs.iter().any(|v| v.as_str().unwrap().contains("strict mode")));
        assert!(viols_docs.iter().any(|v| v.as_str().unwrap().contains("Differential Gap Matrix")));

        // 2. Replace C1 with code-verified claim + substantive adversarial probe
        let c1 = record_research_claim(
            Some(&ledger_dir),
            None,
            None,
            "C1",
            "Strict verification rejects small-order torsion points where 8*A == identity",
            "code-verified",
            "src/lib.rs:1-3",
            "Checked CVE advisories and ed25519-dalek issue tracker for torsion forgery counterexamples",
            "qualified",
            "Requires canonical y < p and non-identity 8*A and 8*R checks",
        )
        .unwrap();
        assert_eq!(c1["total_claims"], 1);

        // 3. Record SOTA-vs-repo gap row
        let g1 = record_research_gap(
            Some(&ledger_dir),
            None,
            None,
            "G1",
            "Reject 8-torsion public keys and non-canonical encodings",
            "https://datatracker.ietf.org/doc/html/rfc8032",
            "missing",
            "src/lib.rs:1",
            "P0",
            "Enforce strict torsion check in ed25519_verify and add regression tests",
        )
        .unwrap();
        assert_eq!(g1["total_gaps"], 1);

        // 4. verify-research --strict --render via CLI end-to-end
        let out_md = root.join(".scratch/research/ed25519-strict/brief.md");
        let code = run(&[
            "verify-research".into(),
            "--dir".into(),
            ledger_dir.to_string_lossy().into_owned(),
            "--strict".into(),
            "--render".into(),
            out_md.to_string_lossy().into_owned(),
            "--json".into(),
        ]);
        assert_eq!(code, ExitCode::SUCCESS);
        let md = fs::read_to_string(&out_md).unwrap();
        assert!(md.contains("# Research & Gap Brief:"));
        assert!(md.contains("## Verified Claims & Disconfirmation Receipts"));
        assert!(md.contains("## SOTA vs Target-Repo Differential Gap Matrix"));
        assert!(md.contains("| `G1` | `P0` |"));

        // Also verify CLI init-research + bare --render works with --root/--slug
        assert_eq!(
            run(&[
                "init-research".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "cli-demo".into(),
                "--question".into(),
                "CLI test".into(),
                "--json".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            run(&[
                "record-claim".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "cli-demo".into(),
                "--id".into(),
                "C1".into(),
                "--claim".into(),
                "Verified alpha return value".into(),
                "--evidence-tier".into(),
                "code-verified".into(),
                "--primary-receipt".into(),
                "src/lib.rs:2".into(),
                "--disconfirmation-probe".into(),
                "Checked source code edge cases and regression tests".into(),
                "--disconfirmation-result".into(),
                "survived".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            run(&[
                "record-gap".into(),
                "--root".into(),
                root_s.clone(),
                "--slug".into(),
                "cli-demo".into(),
                "--id".into(),
                "G1".into(),
                "--capability".into(),
                "Strict CLI check".into(),
                "--source-ref".into(),
                "https://example.com/spec".into(),
                "--repo-state".into(),
                "parity".into(),
                "--repo-evidence".into(),
                "src/lib.rs:1".into(),
                "--priority".into(),
                "P1".into(),
                "--leverage".into(),
                "Keep regression test green".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            run(&[
                "verify-research".into(),
                "--root".into(),
                root_s,
                "--slug".into(),
                "cli-demo".into(),
                "--strict".into(),
                "--render".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert!(root.join(".scratch/research/cli-demo/report.md").is_file());
    }

    #[test]
    fn research_ledger_supports_peer_reviewed_scholarly_receipts_and_preprint_guards() {
        let repo = dmb_gate_base::testing::TestRepo::new("gap-research-scholarly");
        let root = &repo.0;
        let init = init_research_ledger(
            root,
            "uni-study",
            "Evaluate MIT and Stanford ontology agent studies",
            &["openalex".into(), "pubmed".into()],
            false,
        )
        .expect("init");
        let dir = PathBuf::from(init["dir"].as_str().unwrap());

        // Peer-reviewed DOI + retraction/sample-size disconfirmation passes strict verification
        let rec = record_research_claim(
            Some(&dir),
            None,
            None,
            "C1",
            "VLDB 2024 Agent-OM achieves 0.91 F1 on OAEI benchmark",
            "peer-reviewed",
            "doi:10.14778/3712221.3712222",
            "Checked OpenAlex is_retracted=false and inspected sample size and ablation limits",
            "survived",
            "Evaluated on OAEI ontology alignment tracks only",
        )
        .expect("peer-reviewed claim");
        assert_eq!(rec["recorded_claim"]["receipt_kind"], "doi");

        // Preprint with universal guarantee language fails strict verification
        let pre = record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "Preprint method always works with 100% accuracy",
            "preprint",
            "arxiv:2604.00555",
            "Checked preprint status and replication availability on GitHub",
            "qualified",
            "Unreviewed preprint with synthetic vertical benchmarks",
        )
        .expect("preprint claim");
        assert_eq!(pre["recorded_claim"]["receipt_kind"], "arxiv");

        let bad = verify_research_ledger(Some(&dir), None, None, true, false, None).expect("verify");
        assert_eq!(bad["ok"], false);
        assert!(bad["violations"].to_string().contains("universal guarantee language"));

        // Replace C2 with bounded claim + clinical trial receipt and verify PASS
        let fixed = record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "UCSF pilot RCT NCT03969056 terminated early at n=7 enrollment",
            "measured",
            "nct:NCT03969056",
            "Checked ClinicalTrials.gov overallStatus=TERMINATED and enrollment count",
            "qualified",
            "Pilot trial terminated early; cannot generalize clinically",
        )
        .expect("fixed claim");
        assert_eq!(fixed["recorded_claim"]["receipt_kind"], "clinical-trial");

        assert_eq!(
            verify_local_or_external_receipt("pmid:39500000", root).unwrap(),
            "pubmed"
        );
        assert_eq!(
            verify_local_or_external_receipt("cve:CVE-2026-0001", root).unwrap(),
            "advisory"
        );
        assert_eq!(
            verify_local_or_external_receipt("rfc:9110", root).unwrap(),
            "rfc"
        );
        assert_eq!(
            verify_local_or_external_receipt("ror:042nb2s44", root).unwrap(),
            "ror"
        );

        let ok = verify_research_ledger(Some(&dir), None, None, true, false, None).expect("verify ok");
        assert_eq!(ok["ok"], true, "expected PASS, got {ok}");
    }

    #[test]
    fn scrub_c_like_line_preserves_utf8_and_receipt_splits_windows_drive_paths() {
        let s = scrub_c_like_line("const label = \"café — 日本語\"; // comment", true);
        assert!(s.contains("café — 日本語"), "UTF-8 must not mojibake: {s:?}");
        assert!(!s.contains("comment"));

        assert_eq!(
            split_receipt_path_and_line("C:/repo/src/lib.rs:10"),
            ("C:/repo/src/lib.rs", "10")
        );
        assert_eq!(
            split_receipt_path_and_line("C:/repo/src/lib.rs:10-25"),
            ("C:/repo/src/lib.rs", "10")
        );
        assert_eq!(
            split_receipt_path_and_line("C:/repo/src/lib.rs"),
            ("C:/repo/src/lib.rs", "")
        );

        let repo = dmb_gate_base::testing::TestRepo::new("gap-win-receipt");
        fs::create_dir_all(repo.0.join("src")).unwrap();
        let f = repo.0.join("src/lib.rs");
        fs::write(&f, "pub fn a() {}\npub fn b() {}\n").unwrap();
        let abs_receipt = format!("{}:2", f.to_string_lossy().replace('\\', "/"));
        assert_eq!(
            verify_local_or_external_receipt(&abs_receipt, &repo.0).unwrap(),
            "local-file"
        );
    }

    const TORSION_SRC: &str = "/// Strict verification rejects small-order torsion points.\n\
pub fn reject_small_order(point: &[u8; 32]) -> bool {\n\
    let cofactor = 8;\n\
    !is_small_order(point, cofactor)\n\
}\n";

    fn torsion_ledger(name: &str, scope: &[String]) -> (dmb_gate_base::testing::TestRepo, PathBuf) {
        let repo = dmb_gate_base::testing::TestRepo::new(name);
        fs::create_dir_all(repo.0.join("src")).unwrap();
        fs::write(repo.0.join("src/torsion.rs"), TORSION_SRC).unwrap();
        let init = init_research_ledger_scoped(
            &repo.0,
            "torsion",
            "How should Ed25519 verification reject small-order keys?",
            &[],
            scope,
            false,
        )
        .unwrap();
        let dir = PathBuf::from(init["dir"].as_str().unwrap());
        let c1 = record_research_claim(
            Some(&dir),
            None,
            None,
            "C1",
            "Strict verification rejects small-order torsion points with cofactor 8",
            "code-verified",
            "src/torsion.rs:1-5",
            "Checked source code and regression tests for a small-order bypass",
            "survived",
            "",
        )
        .unwrap();
        assert_eq!(c1["support"]["band"], "high", "grounded claim must score high: {c1}");
        record_research_gap(
            Some(&dir),
            None,
            None,
            "G1",
            "Reject small-order keys during Ed25519 verify",
            "rfc:8032",
            "parity",
            "src/torsion.rs:2",
            "P1",
            "Keep the torsion regression test green",
        )
        .unwrap();
        (repo, dir)
    }

    fn strict_verify(dir: &Path) -> Value {
        verify_research_ledger(Some(dir), None, None, true, false, None).unwrap()
    }

    fn args(items: &[&str]) -> Vec<String> {
        items.iter().map(|s| s.to_string()).collect()
    }

    #[test]
    fn legacy_v1_ledger_loads_with_defaults_and_derives_scope_lazily() {
        let repo = dmb_gate_base::testing::TestRepo::new("gap-legacy-v1");
        let dir = repo.0.join(".scratch/research/legacy");
        fs::create_dir_all(&dir).unwrap();
        let v1 = json!({
            "schema_version": 1,
            "slug": "legacy",
            "root": real_path(&repo.0).to_string_lossy(),
            "question": "Does LangGraph persist checkpoints across crashes?",
            "as_of": "2025-01-01",
            "sources": [],
            "has_code_files": false,
            "repo_gap_baseline": {},
            "claims": [{
                "id": "C1",
                "claim": "Checkpoint writes are fsynced before acknowledgement",
                "evidence_tier": "spec-rfc",
                "primary_receipt": "rfc:8032",
                "receipt_kind": "rfc",
                "disconfirmation_probe": "Checked errata and changelog for contradicting behaviour",
                "disconfirmation_result": "survived",
                "caveat": ""
            }],
            "gaps": []
        });
        let ledger_file = dir.join("ledger.json");
        fs::write(&ledger_file, serde_json::to_string_pretty(&v1).unwrap()).unwrap();

        let (_, _, ledger) = load_research_ledger(Some(&dir), None, None).unwrap();
        assert_eq!(ledger.claims[0].curation_status, "raw");
        assert!(ledger.claims[0].support.is_none() && ledger.questions.is_empty());
        assert!(ledger.scope_entities.is_empty() && ledger.contradictions.is_empty());

        let v = strict_verify(&dir);
        assert_eq!(v["ok"], true, "legacy ledger must still pass strict: {v}");
        assert_eq!(v["scope_entities"], json!(["LangGraph"]));
        assert_eq!(v["uncovered_scope_entities"], json!(["LangGraph"]));
        assert!(v["warnings"].to_string().contains("uncovered scope entities"));
        let on_disk = fs::read_to_string(&ledger_file).unwrap();
        assert!(!on_disk.contains("scope_entities"), "verify must not rewrite the ledger");

        let status = research_status(Some(&dir), None, None).unwrap();
        assert_eq!(status["claims"]["by_curation"]["raw"], 1);
        assert_eq!(status["ready"], false);
        assert!(status["blockers"].to_string().contains("LangGraph"));

        let t = LedgerTarget { dir: Some(&dir), root: None, slug: None };
        add_research_question(t, "", "Is the WAL fsynced on Windows?", "", "", false).unwrap();
        let (_, _, upgraded) = load_research_ledger(Some(&dir), None, None).unwrap();
        assert_eq!(upgraded.questions[0].id, "Q1");
        assert_eq!(upgraded.questions[0].priority, "medium");
        assert_eq!(upgraded.questions[0].discovered_by, "manual");
    }

    #[test]
    fn extract_scope_entities_keeps_named_systems_and_drops_generic_words() {
        let q = "Compare LangGraph and CrewAI vs OpenAI Swarm for LLM agents in dmb-net (see langchain-ai/langgraph, \
                 CVE-2024-12345, RFC 8032) and the agentic_research module; Evaluate the API state-of-the-art, \
                 small-order checks, GPUs and Langgraph.";
        assert_eq!(
            extract_scope_entities(q),
            vec![
                "LangGraph",
                "CrewAI",
                "OpenAI",
                "Swarm",
                "dmb-net",
                "langchain-ai/langgraph",
                "CVE-2024-12345",
                "RFC 8032",
                "agentic_research",
            ]
        );
        assert_eq!(
            extract_scope_entities("Review https://github.com/tokio-rs/axum.git and Ed25519 vs sha256 in v2"),
            vec!["tokio-rs/axum", "Ed25519", "sha256"]
        );
        assert!(extract_scope_entities("Explain the future state of AI and how it works").is_empty());
        assert!(extract_scope_entities("Overview: and/or end-to-end real-time source-anchored JSON APIs").is_empty());
    }

    #[test]
    fn question_bank_dedup_update_and_strict_coverage_floor() {
        let (_repo, dir) = torsion_ledger("gap-questions", &[]);
        assert_eq!(strict_verify(&dir)["ok"], true);

        let t = LedgerTarget { dir: Some(&dir), root: None, slug: None };
        let q1 = add_research_question(
            t,
            "",
            "How does Ed25519 batch verification handle small-order points?",
            "high",
            "planner",
            false,
        )
        .unwrap();
        assert_eq!(q1["recorded_question"]["id"], "Q1");
        let dup = add_research_question(
            t,
            "",
            "How does Ed25519 batch verification treat small-order points?",
            "medium",
            "",
            false,
        )
        .unwrap_err();
        assert!(dup.contains("near-duplicates Q1") && dup.contains("--force"), "{dup}");
        let forced = add_research_question(
            t,
            "",
            "How does Ed25519 batch verification treat small-order points?",
            "medium",
            "",
            true,
        )
        .unwrap();
        assert_eq!(forced["recorded_question"]["id"], "Q2");
        let distinct = add_research_question(
            t,
            "",
            "Which Ed25519 libraries are constant-time?",
            "low",
            "",
            false,
        )
        .unwrap();
        assert_eq!(distinct["recorded_question"]["id"], "Q3");
        assert!(add_research_question(t, "Q3", "Totally new question text", "", "", false)
            .unwrap_err()
            .contains("already exists"));
        assert_eq!(
            run(&args(&["add-question", "--dir", dir.to_str().unwrap(), "--question", "Fresh probe topic", "--priority", "urgent"])),
            ExitCode::from(1)
        );

        let blocked = strict_verify(&dir);
        assert_eq!(blocked["ok"], false);
        let text = blocked["violations"].to_string();
        assert!(text.contains("high-priority question(s) still open: Q1"), "{text}");
        assert!(text.contains("zero resolved questions"), "{text}");
        assert_eq!(
            verify_research_ledger(Some(&dir), None, None, false, false, None).unwrap()["ok"],
            true,
            "coverage floor applies to --strict only"
        );

        assert!(update_research_question(t, "Q9", "resolved", "", None)
            .unwrap_err()
            .contains("unknown question id"));
        assert!(update_research_question(t, "Q1", "done", "", None).is_err());
        assert!(update_research_question(t, "Q1", "", "", None).is_err());
        update_research_question(t, "Q1", "resolved", "", None).unwrap();
        assert_eq!(strict_verify(&dir)["ok"], true);

        let failed = update_research_question(t, "Q3", "failed", "high", Some("upstream API 503")).unwrap();
        assert_eq!(failed["updated_question"]["last_error"], "upstream API 503");
        let refailed = strict_verify(&dir);
        assert!(refailed["violations"].to_string().contains("still open: Q3"), "{refailed}");
        assert_eq!(
            run(&args(&["update-question", "--dir", dir.to_str().unwrap(), "--id", "Q3", "--status", "discarded", "--json"])),
            ExitCode::SUCCESS
        );
        assert_eq!(strict_verify(&dir)["ok"], true);
    }

    #[test]
    fn lexical_support_scores_signals_without_neutral_number_bias() {
        let exact = score_claim_support("rejects small order torsion", "rejects small order torsion");
        assert_eq!(exact.numeric_score, None);
        assert_eq!(exact.score, 1.0);
        assert_eq!(exact.band, "high");
        let missing_number = score_claim_support("rejects small order torsion 99", "rejects small order torsion");
        assert_eq!(missing_number.numeric_score, Some(0.0));
        assert_eq!(missing_number.score, 0.75);
        let numbers_match = score_claim_support("cofactor 8 timeout 2.5", "let cofactor = 8; timeout(2.5)");
        assert_eq!(numbers_match.numeric_score, Some(1.0));

        let camel = score_claim_support("parse config loader", "fn parseConfigLoader() {}");
        assert_eq!((camel.phrase_score, camel.term_score), (1.0, 1.0));
        let snake = score_claim_support("load_user_profile from s3", "fn load_user_profile() { s3.get() }");
        assert_eq!((snake.matched_terms, snake.total_terms, snake.term_score), (5, 5, 1.0));
        let short = score_claim_support("io db s3 ci", "io db s3 ci");
        assert_eq!(short.total_terms, 4);

        let unrelated = score_claim_support("The moon is made of green cheese", TORSION_SRC);
        assert_eq!((unrelated.score, unrelated.matched_terms, unrelated.total_terms), (0.0, 0, 4));
        assert_eq!(unrelated.band, "low");
    }

    #[test]
    fn local_support_gate_blocks_ungrounded_survivors_and_hardens_receipts() {
        let (repo, dir) = torsion_ledger("gap-support", &[]);
        let root = &repo.0;
        let moon = record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "The moon is made of green cheese",
            "code-verified",
            "src/torsion.rs:1-5",
            "Checked source code for any lunar dairy references",
            "survived",
            "",
        )
        .unwrap();
        assert_eq!(moon["support"]["score"], 0.0);
        let bad = strict_verify(&dir);
        assert_eq!(bad["ok"], false);
        let text = bad["violations"].to_string();
        assert!(text.contains("claim C2") && text.contains("0.0000 (matched 0/4 terms)"), "{text}");

        record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "The moon is made of green cheese",
            "code-verified",
            "src/torsion.rs:1-5",
            "Checked source code for any lunar dairy references",
            "qualified",
            "Unrelated to torsion; kept only as a negative control",
        )
        .unwrap();
        let warned = strict_verify(&dir);
        assert_eq!(warned["ok"], true, "{warned}");
        assert!(warned["warnings"].to_string().contains("claim C2: weak lexical support"));
        assert_eq!(warned["claim_support"]["C1"]["band"], "high");

        fs::write(root.join("src/tiny.md"), "# Demo\n").unwrap();
        record_research_claim(
            Some(&dir),
            None,
            None,
            "C4",
            "Lunar dairy deposits exceed terrestrial reserves",
            "code-verified",
            "src/tiny.md:1",
            "Checked source code for any lunar dairy references",
            "survived",
            "",
        )
        .unwrap();
        let tiny = strict_verify(&dir);
        assert_eq!(tiny["ok"], false, "zero-term tiny receipt must fail strict: {tiny}");
        assert!(tiny["violations"].to_string().contains("claim C4: survived local claim has lexical support 0.0000"));
        record_research_claim(
            Some(&dir),
            None,
            None,
            "C4",
            "Demo header anchors alpha beta gamma delta epsilon zeta eta theta",
            "code-verified",
            "src/tiny.md:1",
            "Checked source code for terse demo heading wording",
            "survived",
            "",
        )
        .unwrap();
        let terse = strict_verify(&dir);
        assert_eq!(terse["ok"], true, "terse partial-overlap tiny receipt only warns: {terse}");
        assert!(terse["warnings"].to_string().contains("too short to gate"));

        let gated = verify_research_ledger_with_support(Some(&dir), None, None, false, false, None, Some(0.99)).unwrap();
        assert!(gated["violations"].to_string().contains("below --min-support 0.99"), "{gated}");
        assert_eq!(
            run(&args(&["verify-research", "--dir", dir.to_str().unwrap(), "--min-support", "1.5"])),
            ExitCode::from(2)
        );

        for (receipt, needle) in [
            ("src/torsion.rs:4-2", "inverted"),
            ("src/torsion.rs:1-99", "out of range"),
            ("src/torsion.rs:0", ">= 1"),
            ("src:1", "directory"),
            ("@main:src/torsion.rs", "repo@ref:path"),
            ("owner/repo@:src/lib.rs", "repo@ref:path"),
            ("owner/repo@v1:", "repo@ref:path"),
        ] {
            let err = verify_local_or_external_receipt(receipt, root).unwrap_err();
            assert!(err.contains(needle), "{receipt}: {err}");
        }
        assert_eq!(verify_local_or_external_receipt("src/torsion.rs:1-5", root).unwrap(), "local-file");
        assert_eq!(verify_local_or_external_receipt("src", root).unwrap(), "local-file");
        assert_eq!(
            verify_local_or_external_receipt("owner/repo@v1.2.0:src/lib.rs:10", root).unwrap(),
            "versioned-source"
        );
        let abs = format!("{}:2-5", root.join("src/torsion.rs").to_string_lossy().replace('\\', "/"));
        assert_eq!(verify_local_or_external_receipt(&abs, root).unwrap(), "local-file");
        assert_eq!(split_receipt_path_and_span("C:/repo/src/lib.rs:10-25"), ("C:/repo/src/lib.rs", "10", "25"));
        assert!(record_research_claim(
            Some(&dir),
            None,
            None,
            "C3",
            "Inverted span",
            "code-verified",
            "src/torsion.rs:5-1",
            "Checked source code boundaries for inverted spans",
            "survived",
            "",
        )
        .is_err());
    }

    #[test]
    fn counterfactual_not_specific_to_source_blocks_strict_survivor() {
        let (_repo, dir) = torsion_ledger("gap-counterfactual", &[]);
        let generic = ClaimAnnotations {
            counterfactual_check: "Would this hold without the receipt? Yes, it is textbook knowledge".into(),
            specific_to_reference: Some(false),
            ..ClaimAnnotations::default()
        };
        let t = LedgerTarget { dir: Some(&dir), root: None, slug: None };
        let c1_in = ClaimInput {
            id: "C1",
            claim: "Strict verification rejects small-order torsion points with cofactor 8",
            evidence_tier: "code-verified",
            primary_receipt: "src/torsion.rs:1-5",
            disconfirmation_probe: "Counterfactual check against the receipt and regression tests",
            disconfirmation_result: "survived",
            caveat: "",
        };
        record_research_claim_annotated(t, &c1_in, &generic).unwrap();
        let bad = strict_verify(&dir);
        assert!(bad["violations"].to_string().contains("not specific to its reference"), "{bad}");

        let specific = ClaimAnnotations { specific_to_reference: Some(true), ..ClaimAnnotations::default() };
        let rec = record_research_claim_annotated(t, &c1_in, &specific).unwrap();
        assert_eq!(rec["recorded_claim"]["counterfactual_check"], generic.counterfactual_check.as_str());
        assert_eq!(strict_verify(&dir)["ok"], true);
        assert_eq!(
            run(&args(&[
                "record-claim", "--dir", dir.to_str().unwrap(), "--id", "C4", "--claim", "x", "--evidence-tier",
                "code-verified", "--primary-receipt", "src/torsion.rs:1", "--disconfirmation-probe",
                "Checked source code edge cases", "--disconfirmation-result", "survived", "--specific-to-source", "maybe",
            ])),
            ExitCode::from(2)
        );
    }

    #[test]
    fn contradiction_ledger_validates_and_blocks_strict_until_resolved() {
        let (_repo, dir) = torsion_ledger("gap-contradiction", &[]);
        record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "RFC 8032 permits cofactorless verification equations",
            "spec-rfc",
            "rfc:8032",
            "Checked RFC errata for conflicting verification equations",
            "qualified",
            "Section 5.1.7 allows either equation",
        )
        .unwrap();
        let t = LedgerTarget { dir: Some(&dir), root: None, slug: None };
        let rc = |a: &str, b: &str, status: &str, resolution: &str| {
            record_research_contradiction(
                t,
                &ContradictionInput {
                    id: "",
                    claim_a: a,
                    claim_b: b,
                    summary: "Cofactored vs cofactorless",
                    status,
                    resolution,
                    resolution_question: "",
                },
            )
        };
        assert!(rc("C1", "C1", "open", "").unwrap_err().contains("must differ"));
        assert!(rc("C1", "C9", "open", "").unwrap_err().contains("unknown claim id \"C9\""));
        assert!(rc("C1", "C2", "resolved", "").unwrap_err().contains("--resolution"));
        assert!(rc("C1", "C2", "closed", "").is_err());
        assert!(record_research_contradiction(
            t,
            &ContradictionInput {
                id: "",
                claim_a: "C1",
                claim_b: "C2",
                summary: "s",
                status: "open",
                resolution: "",
                resolution_question: "Q7",
            },
        )
        .unwrap_err()
        .contains("Q7"));
        let x1 = rc("C1", "C2", "open", "").unwrap();
        assert_eq!(x1["recorded_contradiction"]["id"], "X1");
        let created = x1["recorded_contradiction"]["created_at"].clone();
        let bad = strict_verify(&dir);
        assert!(bad["violations"].to_string().contains("contradiction X1 between C1 and C2 is still open"), "{bad}");

        assert_eq!(
            run(&args(&[
                "record-contradiction", "--dir", dir.to_str().unwrap(), "--id", "X1", "--claim-a", "C1", "--claim-b", "C2",
                "--summary", "Cofactored vs cofactorless", "--status", "resolved", "--resolution",
                "Repo uses the cofactored equation, which RFC 8032 permits", "--json",
            ])),
            ExitCode::SUCCESS
        );
        let (_, _, ledger) = load_research_ledger(Some(&dir), None, None).unwrap();
        assert_eq!(ledger.contradictions.len(), 1);
        assert_eq!(json!(ledger.contradictions[0].created_at), created);
        let ok = strict_verify(&dir);
        assert_eq!(ok["ok"], true, "{ok}");
    }

    #[test]
    fn curate_claim_segregates_discarded_and_refuted_evidence() {
        let (_repo, dir) = torsion_ledger("gap-curate", &[]);
        record_research_claim(
            Some(&dir),
            None,
            None,
            "C2",
            "Legacy verifier accepts small-order keys",
            "code-verified",
            "src/torsion.rs:2",
            "Checked source code for a small-order bypass regression",
            "refuted",
            "",
        )
        .unwrap();
        record_research_claim(
            Some(&dir),
            None,
            None,
            "C3",
            "Vendor blog says verification is fast",
            "docs-only",
            "https://blog.example.com/fast",
            "Checked benchmark methodology and sample size",
            "survived",
            "",
        )
        .unwrap();
        assert!(curate_research_claim(Some(&dir), None, None, "C9", "curated", None).is_err());
        assert!(curate_research_claim(Some(&dir), None, None, "C3", "trash", None).is_err());
        assert!(curate_research_claim(Some(&dir), None, None, "C3", "", None).is_err());
        let tags = vec!["perf".to_string(), "Perf".to_string(), "vendor".to_string()];
        let cur = curate_research_claim(Some(&dir), None, None, "C3", "discarded", Some(&tags)).unwrap();
        assert_eq!(cur["curated_claim"]["tags"], json!(["perf", "vendor"]));
        assert_eq!(
            run(&args(&["curate-claim", "--dir", dir.to_str().unwrap(), "--id", "C1", "--status", "curated", "--tags", "core"])),
            ExitCode::SUCCESS
        );

        let v = verify_research_ledger(Some(&dir), None, None, true, false, Some(Path::new(""))).unwrap();
        assert_eq!(v["ok"], true, "{v}");
        let md = v["markdown"].as_str().unwrap();
        let active_start = md.find("## Verified Claims & Disconfirmation Receipts").unwrap();
        let appendix = md.find("## Refuted / Discarded Evidence").expect("appendix rendered");
        let active = &md[active_start..appendix];
        assert!(active.contains("**C1** [code-verified / survived / curated / support high"), "{active}");
        assert!(!active.contains("**C2**") && !active.contains("**C3**"), "{active}");
        assert!(md[appendix..].contains("**C2** [code-verified / refuted / raw]"));
        assert!(md[appendix..].contains("**C3** [docs-only / survived / discarded]"));
        let references = &md[md.find("## References").unwrap()..];
        assert!(!references.contains("blog.example.com"), "discarded receipt must not be canonical");
        let refs = canonical_references(&load_research_ledger(Some(&dir), None, None).unwrap().2);
        assert_eq!(refs, vec!["src/torsion.rs:1-5", "rfc:8032", "src/torsion.rs:2"]);
    }

    #[test]
    fn check_citations_ignores_code_flags_drift_and_repairs_idempotently() {
        let (repo, dir) = torsion_ledger("gap-citations", &[]);
        let report = repo.0.join("docs/brief.md");
        fs::create_dir_all(report.parent().unwrap()).unwrap();
        let original = "# Brief\n\nTorsion check is enforced [1] and spec-backed [2].\n\n```rust\nlet x = arr[99];\n```\n\n\
Inline code `v[42]` is ignored.\n\n~~~\n[77]\n~~~\n\nBogus citation [99].\n\n## Sources and Methods\n\nWe read code.\n\n\
## Sources\n\n1. https://evil.example.com/fake\n2. `rfc:8032`\n";
        fs::write(&report, original).unwrap();

        let audit = check_research_citations(Some(&dir), None, None, &report, false).unwrap();
        assert_eq!(audit["inline_refs"], json!([1, 2, 99]));
        assert_eq!(audit["invalid_inline"], json!([99]));
        assert_eq!(audit["has_references_section"], true);
        assert_eq!(audit["llm_ref_entries"], 2);
        assert_eq!(audit["unmatched_refs"], 1);
        assert_eq!(audit["unmatched"][0]["target"], "https://evil.example.com/fake");
        assert_eq!(audit["uncited_canonical"], json!([{"n": 3, "ref": "src/torsion.rs:2"}]));
        assert_eq!(audit["ok"], false);
        let report_s = report.to_string_lossy().into_owned();
        assert_eq!(
            run(&args(&["check-citations", "--dir", dir.to_str().unwrap(), "--file", &report_s, "--strict"])),
            ExitCode::from(1)
        );
        assert_eq!(
            run(&args(&["check-citations", "--dir", dir.to_str().unwrap(), "--file", &report_s, "--json"])),
            ExitCode::SUCCESS
        );
        assert_eq!(fs::read_to_string(&report).unwrap(), original, "audit without --repair must not write");

        let fixed = check_research_citations(Some(&dir), None, None, &report, true).unwrap();
        assert_eq!(fixed["changed"], true);
        assert_eq!(fixed["pre_repair"]["unmatched_refs"], 1);
        assert_eq!(fixed["unmatched_refs"], 0);
        assert_eq!(fixed["invalid_inline"], json!([99]));
        let once = fs::read_to_string(&report).unwrap();
        assert!(once.contains("## Sources and Methods\n\nWe read code."));
        assert!(once.contains("## References\n\n- [1] `src/torsion.rs:1-5`\n- [2] `rfc:8032`\n- [3] `src/torsion.rs:2`\n"));
        assert!(!once.contains("evil.example.com") && !once.contains("\n## Sources\n"));
        let again = check_research_citations(Some(&dir), None, None, &report, true).unwrap();
        assert_eq!(again["changed"], false);
        assert_eq!(fs::read_to_string(&report).unwrap(), once);

        let bare = repo.0.join("docs/bare.md");
        fs::write(&bare, "# Bare\n\nClaim [1].\n\n\n").unwrap();
        check_research_citations(Some(&dir), None, None, &bare, true).unwrap();
        let first = fs::read_to_string(&bare).unwrap();
        assert!(first.starts_with("# Bare\n\nClaim [1].\n\n## References\n\n- [1]"), "{first}");
        check_research_citations(Some(&dir), None, None, &bare, true).unwrap();
        assert_eq!(fs::read_to_string(&bare).unwrap(), first);

        assert!(check_research_citations(Some(&dir), None, None, Path::new("../outside.md"), false)
            .unwrap_err()
            .contains("escapes root"));

        let rendered = verify_research_ledger(Some(&dir), None, None, true, false, Some(Path::new(""))).unwrap();
        let brief = PathBuf::from(rendered["rendered_path"].as_str().unwrap());
        let self_check = check_research_citations(Some(&dir), None, None, &brief, false).unwrap();
        assert_eq!(self_check["ok"], true, "{self_check}");
        assert_eq!(self_check["uncited_canonical"], json!([]));
        assert_eq!(self_check["llm_ref_entries"], 3);
    }

    #[test]
    fn status_digest_reports_readiness_blockers_and_appends_audit_log() {
        let scope = vec!["Ed25519".to_string(), "libsodium".to_string(), "ed25519".to_string()];
        let (_repo, dir) = torsion_ledger("gap-status", &scope);
        let s0 = research_status(Some(&dir), None, None).unwrap();
        assert_eq!(s0["scope_entities"], json!(["Ed25519", "libsodium"]));
        assert_eq!(s0["uncovered_scope_entities"], json!(["libsodium"]));
        assert_eq!(s0["ready"], false);
        assert_eq!(s0["blockers"], json!(["uncovered scope entities: libsodium"]));
        assert_eq!(s0["claims"]["by_tier"]["code-verified"], 1);
        assert!(s0["claims"]["local_support_avg"].as_f64().unwrap() >= HIGH_SUPPORT_FLOOR);
        assert_eq!(s0["questions"]["coverage_floor_ok"], true);
        assert_eq!(s0["gaps"], json!({"P0": 0, "P1": 1, "P2": 0}));

        record_research_gap(
            Some(&dir),
            None,
            None,
            "G2",
            "Match libsodium crypto_sign_verify_detached small-order rejection",
            "https://doc.libsodium.org/public-key_cryptography/public-key_signatures",
            "partial",
            "src/torsion.rs:4",
            "P0",
            "Port the libsodium blocklist check",
        )
        .unwrap();
        let t = LedgerTarget { dir: Some(&dir), root: None, slug: None };
        add_research_question(t, "", "Does libsodium reject non-canonical R?", "high", "", false).unwrap();
        add_research_question(t, "", "What is the batch verification throughput?", "low", "", false).unwrap();
        let s1 = research_status(Some(&dir), None, None).unwrap();
        assert_eq!(s1["uncovered_scope_entities"], json!([]));
        assert_eq!(s1["questions"]["high_open"], 1);
        assert_eq!(s1["questions"]["next_question"]["id"], "Q1");
        assert_eq!(s1["questions"]["coverage_floor_ok"], false);
        assert_eq!(s1["ready"], false);
        assert!(s1["blockers"].to_string().contains("high-priority question(s) still open: Q1"));

        update_research_question(t, "Q1", "resolved", "", None).unwrap();
        let s2 = research_status(Some(&dir), None, None).unwrap();
        assert_eq!(s2["ready"], true, "{s2}");
        assert_eq!(s2["questions"]["closed_ratio"], 0.5);
        assert_eq!(s2["questions"]["next_question"]["id"], "Q2");
        let md = verify_research_ledger(Some(&dir), None, None, true, false, Some(Path::new(""))).unwrap();
        let md = md["markdown"].as_str().unwrap();
        assert!(md.find("| `G2` | `P0` |").unwrap() < md.find("| `G1` | `P1` |").unwrap());
        assert!(md.contains("## Question Bank & Coverage"));

        assert_eq!(run(&args(&["status", "--dir", dir.to_str().unwrap(), "--json"])), ExitCode::SUCCESS);
        assert_eq!(run(&args(&["status", "--dir", dir.to_str().unwrap(), "--bogus"])), ExitCode::from(2));

        let audit = fs::read_to_string(dir.join("audit.jsonl")).unwrap();
        let events: Vec<String> = audit
            .lines()
            .map(|l| {
                let v: Value = serde_json::from_str(l).unwrap();
                assert!(v["ts"].is_string() && v["slug"] == "torsion" && v.get("detail").is_some());
                v["event"].as_str().unwrap().to_string()
            })
            .collect();
        assert_eq!(
            events,
            [
                "init-research",
                "record-claim",
                "record-gap",
                "record-gap",
                "add-question",
                "add-question",
                "update-question",
                "verify-research",
            ]
        );

        let self_cite = record_research_claim(
            Some(&dir),
            None,
            None,
            "C-SELF",
            "Self citing report text should be rejected",
            "code-verified",
            ".scratch/research/torsion/report.md:1",
            "Checked source code lines for self-citation loopholes",
            "survived",
            "",
        );
        assert!(self_cite.is_err(), "self-citing ledger dir must be rejected");

        let num_only = score_claim_support("Zebra quantum flurbo frobnicates 2", "fn main() { let x = 2; }");
        assert_eq!(num_only.matched_terms, 0);
        assert_eq!(num_only.score, 0.0);

        let swapped_path = dir.parent().unwrap().parent().unwrap().join("swapped.md");
        fs::write(
            &swapped_path,
            "# Swapped\n\nDouble ``q ` w`` span then RFC [1] and torsion [2].\n\n## References\n\n[1] `rfc:8032`\n[2] `src/torsion.rs:1-5`\n",
        )
        .unwrap();
        let rep = check_research_citations(Some(&dir), None, None, &swapped_path, true).unwrap();
        assert_eq!(rep["ok"], true);
        let fixed_body = fs::read_to_string(&swapped_path).unwrap();
        assert!(
            fixed_body.contains("Double ``q ` w`` span then RFC [2] and torsion [1]."),
            "expected multi-backtick remapped inline refs, got:\n{fixed_body}"
        );

        let hallucinated_path = dir.parent().unwrap().parent().unwrap().join("hallucinated.md");
        fs::write(
            &hallucinated_path,
            "# Hallucinated\n\nClaim [1] and phantom [2].\n\n## References\n\n[1] `src/torsion.rs:1-5`\n[2] https://example.com/hallucinated\n",
        )
        .unwrap();
        let hall = check_research_citations(Some(&dir), None, None, &hallucinated_path, true).unwrap();
        assert_eq!(hall["ok"], false, "hallucinated reference must not silently pass repair: {hall}");
        assert_eq!(hall["hallucinated_refs"].as_array().unwrap().len(), 1);
        assert_eq!(run(&["init-research".into(), "--help".into()]), ExitCode::SUCCESS);

        curate_research_claim(Some(&dir), None, None, "C1", "discarded", None).unwrap();
        let no_active = strict_verify(&dir);
        assert_eq!(no_active["ok"], false);
        assert!(
            no_active["violations"].to_string().contains("zero active claims"),
            "expected zero active claims violation, got {no_active}"
        );
    }
}
