use crate::cli::{
    atomic_write_text_contained, ensure_contained, find_bash_exe, is_git_root_or_worktree,
    is_valid_slug, next_val, norm_posix, reject_unsafe_root, run_cmd_limited, run_git,
    run_shell_limited, shlex_split,
};
use dmb_core::time::now_iso8601;
use dmb_core::walk::{walk_files, SKIP_DIRS};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

pub const PROOF_EXTS: &[&str] = &["lean", "v", "thy", "tla", "smt2", "tex"];
pub const STANDARD_LEAN_AXIOMS: &[&str] = &["propext", "Classical.choice", "Quot.sound"];
pub const VALID_NODE_STATUSES: &[&str] = &[
    "open",
    "falsified",
    "sorry_stub",
    "proved_single",
    "proved_dual_verified",
    "kernel_verified",
];

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct ProofFinding {
    pub rule_id: String,
    pub severity: String,
    pub file: String,
    pub line: usize,
    pub message: String,
}

struct EscapeRule {
    rule_id: &'static str,
    severity: &'static str,
    pattern: Regex,
    message: &'static str,
}

struct ProofRegexes {
    lean_rules: Vec<EscapeRule>,
    coq_rules: Vec<EscapeRule>,
    isabelle_rules: Vec<EscapeRule>,
    tla_rules: Vec<EscapeRule>,
    lean_decl: Regex,
    block_paren_comment: Regex,
    formalization_source: Regex,
    cli_usage_err: Regex,
}

fn rx() -> &'static ProofRegexes {
    static RE: OnceLock<ProofRegexes> = OnceLock::new();
    RE.get_or_init(|| ProofRegexes {
        lean_rules: vec![
            EscapeRule {
                rule_id: "PROOF-LEAN-SORRY",
                severity: "high",
                pattern: Regex::new(r"\bsorry\b").expect("valid regex"),
                message: "Unproved 'sorry' placeholder remains in Lean file.",
            },
            EscapeRule {
                rule_id: "PROOF-LEAN-ADMIT",
                severity: "high",
                pattern: Regex::new(r"\badmit\b").expect("valid regex"),
                message: "Unproved 'admit' tactic remains in Lean file.",
            },
            EscapeRule {
                rule_id: "PROOF-LEAN-AXIOM",
                severity: "high",
                pattern: Regex::new(r"^\s*axiom\s+([A-Za-z0-9_'.]+)").expect("valid regex"),
                message: "Custom 'axiom' declaration bypasses Lean kernel proof obligations.",
            },
            EscapeRule {
                rule_id: "PROOF-LEAN-NATIVE",
                severity: "high",
                pattern: Regex::new(r"\bnative_decide\b|Lean\.ofReduceBool\b").expect("valid regex"),
                message: "'native_decide' / ofReduceBool trusts unverified native compiler evaluation outside the kernel.",
            },
            EscapeRule {
                rule_id: "PROOF-LEAN-EXTERN",
                severity: "high",
                pattern: Regex::new(r"@\[(?:implemented_by|extern)\b|^\s*unsafe\s+").expect("valid regex"),
                message: "Unsafe/@[extern]/@[implemented_by] attribute can violate logical soundness.",
            },
        ],
        coq_rules: vec![
            EscapeRule {
                rule_id: "PROOF-COQ-ADMITTED",
                severity: "high",
                pattern: Regex::new(r"\b(?:Admitted|admit)\s*\.").expect("valid regex"),
                message: "Incomplete Coq/Rocq proof ('Admitted.' or 'admit.').",
            },
            EscapeRule {
                rule_id: "PROOF-COQ-AXIOM",
                severity: "high",
                pattern: Regex::new(r"^\s*(?:Axiom|Parameter|Conjecture|Hypothesis)\s+").expect("valid regex"),
                message: "Unproved Coq/Rocq Axiom/Parameter assumption.",
            },
        ],
        isabelle_rules: vec![
            EscapeRule {
                rule_id: "PROOF-ISA-SORRY",
                severity: "high",
                pattern: Regex::new(r"\b(?:sorry|oops)\b").expect("valid regex"),
                message: "Incomplete Isabelle proof ('sorry' or 'oops').",
            },
            EscapeRule {
                rule_id: "PROOF-ISA-AXIOM",
                severity: "high",
                pattern: Regex::new(r"^\s*axiomatization\b").expect("valid regex"),
                message: "Unchecked Isabelle 'axiomatization' block.",
            },
        ],
        tla_rules: vec![EscapeRule {
            rule_id: "PROOF-TLA-OMITTED",
            severity: "high",
            pattern: Regex::new(r"\bOMITTED\b").expect("valid regex"),
            message: "Omitted TLA+/TLAPS proof obligation ('OMITTED').",
        }],
        lean_decl: Regex::new(
            r"(?ms)^\s*(?:noncomputable\s+|protected\s+|private\s+)*(theorem|lemma|def|abbrev)\s+([A-Za-z0-9_'.]+)\s*(.*?)(?::=\s*by\b|:=\s*sorry\b|:=|\bwhere\b)",
        )
        .expect("valid regex"),
        block_paren_comment: Regex::new(r"(?s)\(\*.*?\*\)").expect("valid regex"),
        formalization_source: Regex::new(r"\b(?:nl_statement|natural_language|paper_ref|source_claim)\s*:").expect("valid regex"),
        cli_usage_err: Regex::new(r"(?im)\b(?:unrecognized arguments|expected one argument|invalid choice)\b|^usage:").expect("valid regex"),
    })
}

pub fn strip_proof_comments(text: &str, ext: &str) -> String {
    let norm_ext = ext.trim_start_matches('.').to_ascii_lowercase();
    match norm_ext.as_str() {
        "lean" => {
            let chars: Vec<char> = text.chars().collect();
            let mut out = String::with_capacity(text.len());
            let mut i = 0usize;
            let mut depth = 0usize;
            let mut in_str = false;
            let n = chars.len();
            while i < n {
                if depth == 0 && !in_str && i + 1 < n && chars[i] == '/' && chars[i + 1] == '-' {
                    depth = 1;
                    out.push_str("  ");
                    i += 2;
                    continue;
                }
                if depth > 0 {
                    if i + 1 < n && chars[i] == '/' && chars[i + 1] == '-' {
                        depth += 1;
                        out.push_str("  ");
                        i += 2;
                    } else if i + 1 < n && chars[i] == '-' && chars[i + 1] == '/' {
                        depth -= 1;
                        out.push_str("  ");
                        i += 2;
                    } else {
                        out.push(if chars[i] == '\n' { '\n' } else { ' ' });
                        i += 1;
                    }
                    continue;
                }
                if chars[i] == '"' && (i == 0 || chars[i - 1] != '\\') {
                    in_str = !in_str;
                    out.push(chars[i]);
                    i += 1;
                    continue;
                }
                if !in_str && i + 1 < n && chars[i] == '-' && chars[i + 1] == '-' {
                    while i < n && chars[i] != '\n' {
                        out.push(' ');
                        i += 1;
                    }
                    continue;
                }
                out.push(chars[i]);
                i += 1;
            }
            out
        }
        "v" => rx()
            .block_paren_comment
            .replace_all(text, |caps: &regex::Captures| {
                "\n".repeat(caps[0].matches('\n').count())
            })
            .into_owned(),
        "tla" => {
            let cleaned = rx()
                .block_paren_comment
                .replace_all(text, |caps: &regex::Captures| {
                    "\n".repeat(caps[0].matches('\n').count())
                });
            cleaned
                .lines()
                .map(|line| line.split("\\*").next().unwrap_or(""))
                .collect::<Vec<_>>()
                .join("\n")
        }
        "smt2" => text
            .lines()
            .map(|line| line.split(';').next().unwrap_or(""))
            .collect::<Vec<_>>()
            .join("\n"),
        "tex" => text
            .lines()
            .map(|line| {
                let bytes = line.as_bytes();
                let mut cut = bytes.len();
                for idx in 0..bytes.len() {
                    if bytes[idx] == b'%' && (idx == 0 || bytes[idx - 1] != b'\\') {
                        cut = idx;
                        break;
                    }
                }
                &line[..cut]
            })
            .collect::<Vec<_>>()
            .join("\n"),
        _ => text.to_string(),
    }
}

pub fn scan_proof_file(path: &Path, base_root: Option<&Path>) -> Vec<ProofFinding> {
    let Ok(raw) = fs::read_to_string(path) else {
        return Vec::new();
    };
    let ext = path
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();
    if !PROOF_EXTS.contains(&ext.as_str()) {
        return Vec::new();
    }
    let rel = match base_root {
        Some(base) => norm_posix(path, base),
        None => path.to_string_lossy().replace('\\', "/"),
    };
    let stripped = strip_proof_comments(&raw, &ext);
    let r = rx();
    let rules: &[EscapeRule] = match ext.as_str() {
        "lean" => &r.lean_rules,
        "v" => &r.coq_rules,
        "thy" => &r.isabelle_rules,
        "tla" => &r.tla_rules,
        _ => &[],
    };
    let mut findings = Vec::new();
    for (idx, line) in stripped.lines().enumerate() {
        let lineno = idx + 1;
        for rule in rules {
            if rule.pattern.is_match(line) {
                findings.push(ProofFinding {
                    rule_id: rule.rule_id.to_string(),
                    severity: rule.severity.to_string(),
                    file: rel.clone(),
                    line: lineno,
                    message: rule.message.to_string(),
                });
            }
        }
    }
    findings
}

pub fn extract_lean_declarations(text: &str) -> BTreeMap<String, (String, String)> {
    let clean = strip_proof_comments(text, "lean");
    let mut decls = BTreeMap::new();
    for caps in rx().lean_decl.captures_iter(&clean) {
        let kind = caps[1].to_string();
        let name = caps[2].to_string();
        let sig = caps[3].split_whitespace().collect::<Vec<_>>().join(" ");
        decls.insert(name, (kind, sig));
    }
    decls
}

pub fn compare_lean_challenge_solution(challenge_path: &Path, solution_path: &Path) -> Vec<String> {
    let mut errors = Vec::new();
    if !challenge_path.is_file() {
        return vec![format!("challenge file not found: {}", challenge_path.display())];
    }
    if !solution_path.is_file() {
        return vec![format!("solution file not found: {}", solution_path.display())];
    }
    let ch_text = fs::read_to_string(challenge_path).unwrap_or_default();
    let sol_text = fs::read_to_string(solution_path).unwrap_or_default();
    let ch_decls = extract_lean_declarations(&ch_text);
    let sol_decls = extract_lean_declarations(&sol_text);
    let ch_name = challenge_path
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or("challenge");
    let sol_name = solution_path
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or("solution");

    if ch_decls.is_empty() {
        errors.push(format!(
            "no theorem/lemma/def declarations found in challenge file {ch_name}"
        ));
    }
    for (name, (ch_kind, ch_sig)) in &ch_decls {
        match sol_decls.get(name) {
            None => errors.push(format!(
                "missing challenge declaration '{name}' ({ch_kind}) in {sol_name}"
            )),
            Some((sol_kind, sol_sig)) => {
                if ch_sig != sol_sig {
                    errors.push(format!(
                        "statement mismatch on '{name}': challenge has '{ch_kind} {name} {ch_sig}' but solution has '{sol_kind} {name} {sol_sig}'"
                    ));
                }
            }
        }
    }
    for esc in scan_proof_file(solution_path, None) {
        errors.push(format!(
            "{sol_name}:{}: [{}] {}",
            esc.line, esc.rule_id, esc.message
        ));
    }
    errors
}

pub fn check_formalization_alignment(
    formalization_path: &Path,
    challenge_decls: &BTreeMap<String, (String, String)>,
) -> Vec<String> {
    if !formalization_path.is_file() {
        return vec![format!(
            "formalization manifest not found: {}",
            formalization_path.display()
        )];
    }
    let txt = fs::read_to_string(formalization_path).unwrap_or_default();
    let fname = formalization_path
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or("formalization.yaml");
    let mut errors = Vec::new();
    if let Err(err) = serde_yaml::from_str::<serde_yaml::Value>(&txt) {
        errors.push(format!("{fname} is not valid YAML: {err}"));
    }
    for name in challenge_decls.keys() {
        let pat = Regex::new(&format!(
            r"(?:^|[^A-Za-z0-9_'.]){}(?:$|[^A-Za-z0-9_'.])",
            regex::escape(name)
        ))
        .ok();
        if !pat.map(|p| p.is_match(&txt)).unwrap_or(false) {
            errors.push(format!(
                "challenge declaration '{name}' is undocumented in {fname} (missing NL-to-formal alignment)"
            ));
        }
    }
    if !rx().formalization_source.is_match(&txt) {
        errors.push(format!(
            "{fname} must record nl_statement/source_claim provenance for statement alignment"
        ));
    }
    errors
}

pub fn audit_static(
    target: &Path,
    challenge: Option<&Path>,
    solution: Option<&Path>,
    formalization: Option<&Path>,
) -> Value {
    let resolved = dmb_core::paths::real_path(target);
    let challenge_resolved = challenge.map(dmb_core::paths::real_path);
    let (base, files): (PathBuf, Vec<PathBuf>) = if resolved.is_file() {
        (
            resolved.parent().unwrap_or(&resolved).to_path_buf(),
            vec![resolved.clone()],
        )
    } else if resolved.is_dir() {
        let all = walk_files(&resolved, Some(PROOF_EXTS), SKIP_DIRS);
        let filtered = all
            .into_iter()
            .filter(|p| {
                challenge_resolved
                    .as_ref()
                    .map(|ch| dmb_core::paths::norm_compare_key(p) != dmb_core::paths::norm_compare_key(ch))
                    .unwrap_or(true)
            })
            .collect();
        (resolved.clone(), filtered)
    } else {
        return json!({
            "valid": false,
            "scanned_files": 0,
            "findings": [],
            "comparator_errors": [format!("path not found: {}", target.display())],
        });
    };

    let mut findings = Vec::new();
    for f in &files {
        findings.extend(scan_proof_file(f, Some(&base)));
    }

    let mut comp_errors = Vec::new();
    if let (Some(ch), Some(sol)) = (challenge, solution) {
        comp_errors.extend(compare_lean_challenge_solution(ch, sol));
        if let Some(form) = formalization {
            let ch_text = fs::read_to_string(ch).unwrap_or_default();
            let ch_decls = extract_lean_declarations(&ch_text);
            comp_errors.extend(check_formalization_alignment(form, &ch_decls));
        }
    }

    let valid = findings.is_empty() && comp_errors.is_empty();
    json!({
        "valid": valid,
        "scanned_files": files.len(),
        "findings": findings,
        "comparator_errors": comp_errors,
    })
}

pub fn run_able_to_fail(
    root: &Path,
    slug: &str,
    script: Option<&Path>,
    clean_cmd: Option<&str>,
    mutate_cmd: Option<&str>,
    mutate_arg: Option<&str>,
    covered_files: &[String],
) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    if !is_valid_slug(slug) {
        return Err(format!("invalid slug {slug:?}: use lowercase kebab-case"));
    }

    let (clean_res, mut_res) = if let Some(scr) = script {
        let raw_script_path = if scr.is_absolute() {
            scr.to_path_buf()
        } else {
            safe_root.join(scr)
        };
        let script_path = ensure_contained(&raw_script_path, &safe_root)?;
        let ext = script_path
            .extension()
            .and_then(|e| e.to_str())
            .map(|s| s.to_ascii_lowercase())
            .unwrap_or_default();
        let base_argv = if ext == "sh" {
            let sh = if cfg!(windows) {
                find_bash_exe()
                    .ok_or_else(|| {
                        "no bash/sh executable found on Windows to run .sh script".to_string()
                    })?
                    .to_string_lossy()
                    .into_owned()
            } else {
                "sh".to_string()
            };
            vec![sh, script_path.to_string_lossy().into_owned()]
        } else {
            // On Windows, `run_cmd_limited` resolves `.cmd`/`.bat` scripts via
            // `dmb_core::process::quote_win_cmd_cmdline` + `cmd /d /s /c` (`raw_arg`).
            vec![script_path.to_string_lossy().into_owned()]
        };
        let mut mut_argv = base_argv.clone();
        mut_argv.push("--mutate".to_string());
        if let Some(arg) = mutate_arg {
            mut_argv.push(arg.to_string());
        }
        (
            run_cmd_limited(&base_argv, 120.0, Some(&safe_root), None, None)?,
            run_cmd_limited(&mut_argv, 120.0, Some(&safe_root), None, None)?,
        )
    } else if let (Some(c_cmd), Some(m_cmd)) = (clean_cmd, mutate_cmd) {
        let c_res = match shlex_split(c_cmd) {
            Ok(argv) if !argv.is_empty() && !c_cmd.contains("&&") && !c_cmd.contains("||") && !c_cmd.contains('|') && !c_cmd.contains(';') => {
                run_cmd_limited(&argv, 120.0, Some(&safe_root), None, None)
                    .or_else(|_| run_shell_limited(c_cmd, 120.0, Some(&safe_root), None))?
            }
            _ => run_shell_limited(c_cmd, 120.0, Some(&safe_root), None)?,
        };
        let m_res = match shlex_split(m_cmd) {
            Ok(argv) if !argv.is_empty() && !m_cmd.contains("&&") && !m_cmd.contains("||") && !m_cmd.contains('|') && !m_cmd.contains(';') => {
                run_cmd_limited(&argv, 120.0, Some(&safe_root), None, None)
                    .or_else(|_| run_shell_limited(m_cmd, 120.0, Some(&safe_root), None))?
            }
            _ => run_shell_limited(m_cmd, 120.0, Some(&safe_root), None)?,
        };
        (c_res, m_res)
    } else {
        return Err("provide either --script <executable> or both --cmd and --mutate-cmd".to_string());
    };

    let clean_rc = clean_res.exit_code.unwrap_or(124);
    let mut_rc = mut_res.exit_code.unwrap_or(124);
    let clean_out = clean_res.combined();
    let mut_out = mut_res.combined();

    let sync_sha = if is_git_root_or_worktree(&safe_root) {
        let r = run_git(&safe_root, &["rev-parse", "--short", "HEAD"]);
        if r.code == 0 && !r.stdout.trim().is_empty() {
            r.stdout.trim().to_string()
        } else {
            crate::self_grill::compute_tree_digest(&safe_root)?
        }
    } else {
        crate::self_grill::compute_tree_digest(&safe_root)?
    };

    let cli_usage_err = mut_rc == 2 && rx().cli_usage_err.is_match(&mut_out);
    let proven = clean_rc == 0 && mut_rc != 0 && !cli_usage_err;
    let mut errors = Vec::new();
    if clean_rc != 0 {
        errors.push(format!("clean verification command failed with exit {clean_rc}"));
    }
    if mut_rc == 0 {
        errors.push("VACUOUS_CHECK: mutated command exited 0 (check is not proven able to fail)".to_string());
    }
    if cli_usage_err {
        errors.push("CLI_USAGE_ERROR: mutated command exited 2 with an argument-parser usage error rather than a real invariant failure".to_string());
    }

    let out_dir = ensure_contained(&safe_root.join(".scratch").join("formal-verification"), &safe_root)?;
    fs::create_dir_all(&out_dir).map_err(|e| e.to_string())?;
    let receipt_path = out_dir.join(format!("{slug}-receipt.json"));
    let covered: Vec<String> = if !covered_files.is_empty() {
        covered_files.to_vec()
    } else if let Some(s) = script {
        vec![s.to_string_lossy().into_owned()]
    } else {
        Vec::new()
    };

    let mut payload = json!({
        "slug": slug,
        "able_to_fail_proven": proven,
        "clean_exit": clean_rc,
        "mutate_exit": mut_rc,
        "clean_output_excerpt": clean_out.chars().take(800).collect::<String>(),
        "mutate_output_excerpt": mut_out.chars().take(800).collect::<String>(),
        "covered_files": covered,
        "sync_sha": sync_sha,
        "timestamp": now_iso8601(),
        "errors": errors,
    });
    let text = format!("{}\n", serde_json::to_string_pretty(&payload).unwrap_or_default());
    atomic_write_text_contained(&receipt_path, &text, &safe_root)?;
    payload["receipt_path"] = json!(receipt_path.to_string_lossy().to_string());
    Ok(payload)
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct DagNode {
    pub id: String,
    pub statement: String,
    #[serde(default)]
    pub depends_on: Vec<String>,
    #[serde(default = "default_open")]
    pub status: String,
    #[serde(default)]
    pub auditors: Vec<String>,
    #[serde(default)]
    pub receipt: String,
}

fn default_open() -> String {
    "open".to_string()
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ClaimDag {
    pub slug: String,
    pub goal: String,
    pub nodes: BTreeMap<String, DagNode>,
}

fn dag_paths(safe_root: &Path, slug: &str) -> Result<(PathBuf, PathBuf), String> {
    if !is_valid_slug(slug) {
        return Err(format!("invalid slug {slug:?}: use lowercase kebab-case"));
    }
    let base = ensure_contained(&safe_root.join(".scratch").join("formal-verification"), safe_root)?;
    fs::create_dir_all(&base).map_err(|e| e.to_string())?;
    Ok((
        base.join(format!("{slug}-dag.json")),
        base.join(format!("{slug}-ledger.md")),
    ))
}

fn detect_dag_cycle(nodes: &BTreeMap<String, DagNode>) -> Vec<String> {
    let mut state: HashMap<String, u8> = HashMap::new();
    let mut errors = Vec::new();
    fn dfs(
        nid: &str,
        nodes: &BTreeMap<String, DagNode>,
        state: &mut HashMap<String, u8>,
        errors: &mut Vec<String>,
    ) {
        state.insert(nid.to_string(), 1);
        if let Some(node) = nodes.get(nid) {
            for dep in &node.depends_on {
                if !nodes.contains_key(dep) {
                    errors.push(format!("node '{nid}' depends on unknown node '{dep}'"));
                    continue;
                }
                match state.get(dep).copied().unwrap_or(0) {
                    1 => errors.push(format!("dependency cycle detected: '{nid}' -> '{dep}'")),
                    0 => dfs(dep, nodes, state, errors),
                    _ => {}
                }
            }
        }
        state.insert(nid.to_string(), 2);
    }
    for k in nodes.keys() {
        if state.get(k).copied().unwrap_or(0) == 0 {
            dfs(k, nodes, &mut state, &mut errors);
        }
    }
    errors
}

fn normalized_auditors(auditors: &[String]) -> Vec<String> {
    let mut seen = HashSet::new();
    let mut out = Vec::new();
    for raw in auditors {
        let norm = raw.trim().to_ascii_lowercase();
        if !norm.is_empty() && seen.insert(norm.clone()) {
            out.push(norm);
        }
    }
    out
}

fn is_proved_status(status: &str) -> bool {
    matches!(status, "proved_dual_verified" | "kernel_verified")
}

fn is_claim_proved_status(status: &str) -> bool {
    matches!(
        status,
        "proved_single" | "proved_dual_verified" | "kernel_verified"
    )
}

pub fn compute_dag_status(dag: &ClaimDag) -> Value {
    let mut errors = detect_dag_cycle(&dag.nodes);
    let mut ready_leaves = Vec::new();
    let mut falsified = Vec::new();
    let mut pending_dual_audit = Vec::new();
    let mut sorry_stubs = Vec::new();

    for (nid, info) in &dag.nodes {
        if nid.trim().is_empty() || info.id.trim().is_empty() {
            errors.push("node id must be non-empty".to_string());
        }
        if !VALID_NODE_STATUSES.contains(&info.status.as_str()) {
            errors.push(format!("node '{nid}' has invalid status {:?}", info.status));
        }
        if is_claim_proved_status(&info.status) {
            if info.receipt.trim().is_empty() {
                errors.push(format!(
                    "node '{nid}' status '{}' requires a non-empty receipt",
                    info.status
                ));
            }
            if info.status == "proved_dual_verified"
                && normalized_auditors(&info.auditors).len() < 2
            {
                errors.push(format!(
                    "node '{nid}' status 'proved_dual_verified' requires >=2 distinct auditors"
                ));
            }
            for dep in &info.depends_on {
                if let Some(dep_node) = dag.nodes.get(dep) {
                    if !is_proved_status(&dep_node.status) {
                        errors.push(format!(
                            "node '{nid}' cannot be marked '{}' while dependency '{dep}' is '{}'",
                            info.status, dep_node.status
                        ));
                    }
                }
            }
        }
        match info.status.as_str() {
            "falsified" => falsified.push(nid.clone()),
            "sorry_stub" => sorry_stubs.push(nid.clone()),
            "proved_single" => pending_dual_audit.push(nid.clone()),
            _ => {}
        }
        if matches!(info.status.as_str(), "open" | "sorry_stub")
            && info
                .depends_on
                .iter()
                .all(|d| dag.nodes.get(d).map(|n| is_proved_status(&n.status)).unwrap_or(false))
        {
            ready_leaves.push(nid.clone());
        }
    }

    let theorem_proved = !dag.nodes.is_empty()
        && errors.is_empty()
        && dag.nodes.values().all(|n| is_proved_status(&n.status));

    json!({
        "slug": dag.slug,
        "goal": dag.goal,
        "theorem_proved": theorem_proved,
        "node_count": dag.nodes.len(),
        "ready_leaves": ready_leaves,
        "sorry_stubs": sorry_stubs,
        "pending_dual_audit": pending_dual_audit,
        "falsified": falsified,
        "errors": errors,
    })
}

fn render_dag_ledger(dag: &ClaimDag, summary: &Value) -> String {
    let verdict = if summary["theorem_proved"].as_bool().unwrap_or(false) {
        "THEOREM_PROVED"
    } else {
        "IN_PROGRESS"
    };
    let mut lines = vec![
        format!("# Proof & Invariant Claim-DAG Ledger (`{}`)", dag.slug),
        String::new(),
        format!("- **Goal:** {}", dag.goal),
        format!("- **Overall Verdict:** `{verdict}`"),
        format!("- **Tractable Ready Leaves (prove next):** `{}`", summary["ready_leaves"]),
        format!(
            "- **Awaiting 2nd Independent Audit (`Siege` dual-audit gate):** `{}`",
            summary["pending_dual_audit"]
        ),
        format!("- **Active `sorry` Stubs:** `{}`", summary["sorry_stubs"]),
        format!("- **Falsified / Counterexample Found:** `{}`", summary["falsified"]),
        String::new(),
        "| Node | Status | Depends On | Auditors | Receipt | Statement |".to_string(),
        "| :--- | :--- | :--- | :--- | :--- | :--- |".to_string(),
    ];
    for (nid, n) in &dag.nodes {
        let deps = if n.depends_on.is_empty() {
            "-".to_string()
        } else {
            n.depends_on.join(", ")
        };
        let auds = if n.auditors.is_empty() {
            "-".to_string()
        } else {
            n.auditors.join(", ")
        };
        let rec = if n.receipt.is_empty() { "-" } else { &n.receipt };
        lines.push(format!(
            "| `{nid}` | `{}` | {deps} | {auds} | `{rec}` | {} |",
            n.status, n.statement
        ));
    }
    lines.join("\n") + "\n"
}

pub fn dag_init(
    root: &Path,
    slug: &str,
    goal: &str,
    initial_nodes: Option<&[DagNode]>,
) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    let (dag_path, ledger_path) = dag_paths(&safe_root, slug)?;
    let mut nodes = BTreeMap::new();
    if let Some(list) = initial_nodes {
        for raw in list {
            let nid = raw.id.trim().to_string();
            if nid.is_empty() {
                return Err("node id must be non-empty".to_string());
            }
            if !VALID_NODE_STATUSES.contains(&raw.status.as_str()) {
                return Err(format!("invalid status {:?}", raw.status));
            }
            let mut clean_auditors = Vec::new();
            let mut seen_auditors = HashSet::new();
            for a in &raw.auditors {
                let trimmed = a.trim();
                if !trimmed.is_empty() && seen_auditors.insert(trimmed.to_ascii_lowercase()) {
                    clean_auditors.push(trimmed.to_string());
                }
            }
            nodes.insert(
                nid.clone(),
                DagNode {
                    id: nid.clone(),
                    statement: if raw.statement.trim().is_empty() {
                        nid
                    } else {
                        raw.statement.clone()
                    },
                    depends_on: raw.depends_on.clone(),
                    status: raw.status.clone(),
                    auditors: clean_auditors,
                    receipt: raw.receipt.trim().to_string(),
                },
            );
        }
    }
    if nodes.is_empty() {
        nodes.insert(
            "root_goal".to_string(),
            DagNode {
                id: "root_goal".to_string(),
                statement: goal.to_string(),
                depends_on: Vec::new(),
                status: "open".to_string(),
                auditors: Vec::new(),
                receipt: String::new(),
            },
        );
    }
    let dag = ClaimDag {
        slug: slug.to_string(),
        goal: goal.to_string(),
        nodes,
    };
    let mut summary = compute_dag_status(&dag);
    if !summary["errors"].as_array().map(|a| a.is_empty()).unwrap_or(true) {
        return Err(format!("invalid claim DAG: {}", summary["errors"]));
    }
    let dag_json = format!("{}\n", serde_json::to_string_pretty(&dag).map_err(|e| e.to_string())?);
    atomic_write_text_contained(&dag_path, &dag_json, &safe_root)?;
    atomic_write_text_contained(&ledger_path, &render_dag_ledger(&dag, &summary), &safe_root)?;
    summary["dag_path"] = json!(dag_path.to_string_lossy().to_string());
    summary["ledger_path"] = json!(ledger_path.to_string_lossy().to_string());
    Ok(summary)
}

#[allow(clippy::too_many_arguments)]
pub fn dag_update(
    root: &Path,
    slug: &str,
    node_id: &str,
    status: &str,
    statement: Option<&str>,
    depends_on: Option<Vec<String>>,
    receipt: &str,
    auditor: &str,
) -> Result<Value, String> {
    let node_id = node_id.trim();
    if node_id.is_empty() {
        return Err("node_id must be non-empty".to_string());
    }
    if !VALID_NODE_STATUSES.contains(&status) {
        return Err(format!(
            "invalid status {status:?}; choose from {VALID_NODE_STATUSES:?}"
        ));
    }
    let safe_root = reject_unsafe_root(root)?;
    let (dag_path, ledger_path) = dag_paths(&safe_root, slug)?;
    if !dag_path.is_file() {
        return Err(format!("claim DAG not initialized: {}", dag_path.display()));
    }
    let raw = fs::read_to_string(&dag_path).map_err(|e| e.to_string())?;
    let mut dag: ClaimDag = serde_json::from_str(&raw).map_err(|e| e.to_string())?;
    let mut entry = dag.nodes.remove(node_id).unwrap_or_else(|| DagNode {
        id: node_id.to_string(),
        statement: statement.unwrap_or(node_id).to_string(),
        depends_on: Vec::new(),
        status: "open".to_string(),
        auditors: Vec::new(),
        receipt: String::new(),
    });
    if let Some(st) = statement {
        if !st.is_empty() {
            entry.statement = st.to_string();
        }
    }
    if let Some(deps) = depends_on {
        entry.depends_on = deps;
    }
    let clean_receipt = receipt.trim();
    if !clean_receipt.is_empty() {
        entry.receipt = clean_receipt.to_string();
    }
    let clean_auditor = auditor.trim();
    if !clean_auditor.is_empty()
        && !entry
            .auditors
            .iter()
            .any(|a| a.trim().eq_ignore_ascii_case(clean_auditor))
    {
        entry.auditors.push(clean_auditor.to_string());
    }
    let distinct_auditors = normalized_auditors(&entry.auditors).len();
    if status == "proved_dual_verified" && distinct_auditors < 2 {
        return Err(format!(
            "node '{node_id}' cannot be marked 'proved_dual_verified' with {distinct_auditors} distinct auditor(s); Siege dual-audit gate requires >=2 distinct independent auditors (or use 'kernel_verified' with Lean/TLC/Z3 receipt)"
        ));
    }
    if is_claim_proved_status(status) && entry.receipt.trim().is_empty() {
        return Err(format!(
            "node '{node_id}' status '{status}' requires a non-empty --receipt"
        ));
    }
    entry.status = status.to_string();
    dag.nodes.insert(node_id.to_string(), entry);
    let mut summary = compute_dag_status(&dag);
    if !summary["errors"].as_array().map(|a| a.is_empty()).unwrap_or(true) {
        return Err(format!("invalid DAG update: {}", summary["errors"]));
    }
    let dag_json = format!("{}\n", serde_json::to_string_pretty(&dag).map_err(|e| e.to_string())?);
    atomic_write_text_contained(&dag_path, &dag_json, &safe_root)?;
    atomic_write_text_contained(&ledger_path, &render_dag_ledger(&dag, &summary), &safe_root)?;
    summary["dag_path"] = json!(dag_path.to_string_lossy().to_string());
    summary["ledger_path"] = json!(ledger_path.to_string_lossy().to_string());
    Ok(summary)
}

pub fn dag_status(root: &Path, slug: &str) -> Result<Value, String> {
    let safe_root = reject_unsafe_root(root)?;
    let (dag_path, _) = dag_paths(&safe_root, slug)?;
    if !dag_path.is_file() {
        return Err(format!("claim DAG not found: {}", dag_path.display()));
    }
    let raw = fs::read_to_string(&dag_path).map_err(|e| e.to_string())?;
    let dag: ClaimDag = serde_json::from_str(&raw).map_err(|e| e.to_string())?;
    Ok(compute_dag_status(&dag))
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(cmd) = args.first().map(String::as_str) else {
        eprintln!("usage: verify-proof <audit-static|able-to-fail|dag> ...");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    match cmd {
        "-h" | "--help" | "help" => {
            println!("verify-proof <audit-static|able-to-fail|dag>");
            ExitCode::SUCCESS
        }
        "audit-static" => run_audit_static_cli(rest),
        "able-to-fail" => run_able_to_fail_cli(rest),
        "dag" => run_dag_cli(rest),
        other => {
            eprintln!("verify-proof: unknown subcommand {other:?}");
            ExitCode::from(2)
        }
    }
}

fn run_audit_static_cli(args: &[String]) -> ExitCode {
    let mut path = PathBuf::from(".");
    let mut challenge: Option<PathBuf> = None;
    let mut solution: Option<PathBuf> = None;
    let mut formalization: Option<PathBuf> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--path" => match next_val(args, &mut i, "--path") {
                Ok(v) => path = PathBuf::from(v),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--challenge" => match next_val(args, &mut i, "--challenge") {
                Ok(v) => challenge = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--solution" => match next_val(args, &mut i, "--solution") {
                Ok(v) => solution = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--formalization" => match next_val(args, &mut i, "--formalization") {
                Ok(v) => formalization = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => as_json = true,
            other => {
                eprintln!("audit-static: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let res = audit_static(
        &path,
        challenge.as_deref(),
        solution.as_deref(),
        formalization.as_deref(),
    );
    if as_json {
        println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
    } else {
        println!(
            "audit-static: valid={} scanned={} findings={} comparator_errors={}",
            res["valid"],
            res["scanned_files"],
            res["findings"].as_array().map(|a| a.len()).unwrap_or(0),
            res["comparator_errors"].as_array().map(|a| a.len()).unwrap_or(0)
        );
    }
    if res["valid"].as_bool().unwrap_or(false) {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

fn run_able_to_fail_cli(args: &[String]) -> ExitCode {
    let mut root: Option<PathBuf> = None;
    let mut slug: Option<String> = None;
    let mut script: Option<PathBuf> = None;
    let mut mutate_arg: Option<String> = None;
    let mut clean_cmd: Option<String> = None;
    let mut mutate_cmd: Option<String> = None;
    let mut covered: Vec<String> = Vec::new();
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" => match next_val(args, &mut i, "--root") {
                Ok(v) => root = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--slug" => match next_val(args, &mut i, "--slug") {
                Ok(v) => slug = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--script" => match next_val(args, &mut i, "--script") {
                Ok(v) => script = Some(PathBuf::from(v)),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--mutate-arg" => match next_val(args, &mut i, "--mutate-arg") {
                Ok(v) => mutate_arg = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--cmd" => match next_val(args, &mut i, "--cmd") {
                Ok(v) => clean_cmd = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--mutate-cmd" => match next_val(args, &mut i, "--mutate-cmd") {
                Ok(v) => mutate_cmd = Some(v.to_string()),
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(2);
                }
            },
            "--covered" => {
                while i + 1 < args.len() && !args[i + 1].starts_with("--") {
                    i += 1;
                    covered.push(args[i].clone());
                }
            }
            "--json" => as_json = true,
            other => {
                eprintln!("able-to-fail: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let (Some(root), Some(slug)) = (root, slug) else {
        eprintln!("able-to-fail requires --root and --slug");
        return ExitCode::from(2);
    };
    match run_able_to_fail(
        &root,
        &slug,
        script.as_deref(),
        clean_cmd.as_deref(),
        mutate_cmd.as_deref(),
        mutate_arg.as_deref(),
        &covered,
    ) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
            } else {
                println!(
                    "able-to-fail: proven={} clean={} mutate={} receipt={}",
                    res["able_to_fail_proven"],
                    res["clean_exit"],
                    res["mutate_exit"],
                    res["receipt_path"]
                );
            }
            if res["able_to_fail_proven"].as_bool().unwrap_or(false) {
                ExitCode::SUCCESS
            } else {
                ExitCode::from(1)
            }
        }
        Err(e) => {
            eprintln!("able-to-fail: {e}");
            ExitCode::from(2)
        }
    }
}

fn run_dag_cli(args: &[String]) -> ExitCode {
    let Some(sub) = args.first().map(String::as_str) else {
        eprintln!("usage: verify-proof dag <init|update|status> ...");
        return ExitCode::from(2);
    };
    let rest = &args[1..];
    match sub {
        "init" => {
            let mut root: Option<PathBuf> = None;
            let mut slug: Option<String> = None;
            let mut goal: Option<String> = None;
            let mut nodes_json: Option<PathBuf> = None;
            let mut as_json = false;
            let mut i = 0;
            while i < rest.len() {
                match rest[i].as_str() {
                    "--root" => match next_val(rest, &mut i, "--root") {
                        Ok(v) => root = Some(PathBuf::from(v)),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--slug" => match next_val(rest, &mut i, "--slug") {
                        Ok(v) => slug = Some(v.to_string()),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--goal" => match next_val(rest, &mut i, "--goal") {
                        Ok(v) => goal = Some(v.to_string()),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--nodes-json" => match next_val(rest, &mut i, "--nodes-json") {
                        Ok(v) => nodes_json = Some(PathBuf::from(v)),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--json" => as_json = true,
                    other => {
                        eprintln!("dag init: unknown arg {other:?}");
                        return ExitCode::from(2);
                    }
                }
                i += 1;
            }
            let (Some(root), Some(slug), Some(goal)) = (root, slug, goal) else {
                eprintln!("dag init requires --root, --slug, --goal");
                return ExitCode::from(2);
            };
            let parsed_nodes: Option<Vec<DagNode>> = match nodes_json {
                Some(p) => match fs::read_to_string(&p)
                    .map_err(|e| e.to_string())
                    .and_then(|s| serde_json::from_str(&s).map_err(|e| e.to_string()))
                {
                    Ok(v) => Some(v),
                    Err(e) => {
                        eprintln!("dag init: failed to read nodes-json: {e}");
                        return ExitCode::from(2);
                    }
                },
                None => None,
            };
            match dag_init(&root, &slug, &goal, parsed_nodes.as_deref()) {
                Ok(res) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
                    } else {
                        println!(
                            "dag init: {} (ready_leaves={})",
                            res["ledger_path"], res["ready_leaves"]
                        );
                    }
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("dag init: {e}");
                    ExitCode::from(2)
                }
            }
        }
        "update" => {
            let mut root: Option<PathBuf> = None;
            let mut slug: Option<String> = None;
            let mut node: Option<String> = None;
            let mut status: Option<String> = None;
            let mut statement: Option<String> = None;
            let mut depends_on: Option<Vec<String>> = None;
            let mut receipt = String::new();
            let mut auditor = String::new();
            let mut as_json = false;
            let mut i = 0;
            while i < rest.len() {
                match rest[i].as_str() {
                    "--root" => match next_val(rest, &mut i, "--root") {
                        Ok(v) => root = Some(PathBuf::from(v)),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--slug" => match next_val(rest, &mut i, "--slug") {
                        Ok(v) => slug = Some(v.to_string()),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--node" => match next_val(rest, &mut i, "--node") {
                        Ok(v) => node = Some(v.to_string()),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--status" => match next_val(rest, &mut i, "--status") {
                        Ok(v) => status = Some(v.to_string()),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--statement" => match next_val(rest, &mut i, "--statement") {
                        Ok(v) => statement = Some(v.to_string()),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--depends-on" => {
                        let mut deps = Vec::new();
                        while i + 1 < rest.len() && !rest[i + 1].starts_with("--") {
                            i += 1;
                            deps.push(rest[i].clone());
                        }
                        depends_on = Some(deps);
                    }
                    "--receipt" => match next_val(rest, &mut i, "--receipt") {
                        Ok(v) => receipt = v.to_string(),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--auditor" => match next_val(rest, &mut i, "--auditor") {
                        Ok(v) => auditor = v.to_string(),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--json" => as_json = true,
                    other => {
                        eprintln!("dag update: unknown arg {other:?}");
                        return ExitCode::from(2);
                    }
                }
                i += 1;
            }
            let (Some(root), Some(slug), Some(node), Some(status)) = (root, slug, node, status) else {
                eprintln!("dag update requires --root, --slug, --node, --status");
                return ExitCode::from(2);
            };
            match dag_update(
                &root,
                &slug,
                &node,
                &status,
                statement.as_deref(),
                depends_on,
                &receipt,
                &auditor,
            ) {
                Ok(res) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
                    } else {
                        println!(
                            "dag update: proved={} ready_leaves={}",
                            res["theorem_proved"], res["ready_leaves"]
                        );
                    }
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("dag update: {e}");
                    ExitCode::from(2)
                }
            }
        }
        "status" => {
            let mut root: Option<PathBuf> = None;
            let mut slug: Option<String> = None;
            let mut strict = false;
            let mut as_json = false;
            let mut i = 0;
            while i < rest.len() {
                match rest[i].as_str() {
                    "--root" => match next_val(rest, &mut i, "--root") {
                        Ok(v) => root = Some(PathBuf::from(v)),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--slug" => match next_val(rest, &mut i, "--slug") {
                        Ok(v) => slug = Some(v.to_string()),
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(2);
                        }
                    },
                    "--strict" => strict = true,
                    "--json" => as_json = true,
                    other => {
                        eprintln!("dag status: unknown arg {other:?}");
                        return ExitCode::from(2);
                    }
                }
                i += 1;
            }
            let (Some(root), Some(slug)) = (root, slug) else {
                eprintln!("dag status requires --root and --slug");
                return ExitCode::from(2);
            };
            match dag_status(&root, &slug) {
                Ok(res) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&res).unwrap_or_default());
                    } else {
                        println!(
                            "dag status: proved={} ready={}",
                            res["theorem_proved"], res["ready_leaves"]
                        );
                    }
                    if strict && !res["theorem_proved"].as_bool().unwrap_or(false) {
                        ExitCode::from(2)
                    } else {
                        ExitCode::SUCCESS
                    }
                }
                Err(e) => {
                    eprintln!("dag status: {e}");
                    ExitCode::from(2)
                }
            }
        }
        other => {
            eprintln!("dag: unknown subcommand {other:?}");
            ExitCode::from(2)
        }
    }
}
