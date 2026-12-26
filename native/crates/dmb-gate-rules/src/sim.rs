//! Self-Improvement Memory gate (arXiv:2611.18856), the native twin of `assets/sim/sim.py check`.
//! Same activation, rules, digests and findings as the Python gate; `test_sim.py` runs both on the same repos.

use crate::slop::Finding;
use dmb_gate_base::util::{json_escape, sha256_hex};
use serde_json::Value;
use std::collections::BTreeMap;
use std::fs;
use dmb_core::process::new_command;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

pub const SIM_REL: &str = ".deepmodebot/sim.json";

const SKIP_SEGMENTS: &[&str] = &[".git", ".scratch", ".worktrees", "node_modules", "__pycache__"];
const HARNESS_NAMES: &[&str] = &[
    "agents.md", "agents.override.md", "agents.local.md", "agent.md", "claude.md", "claude.local.md", "gemini.md",
    ".cursorrules", ".windsurfrules", ".clinerules", ".roorules", ".rules",
];
const HARNESS_FILES: &[&str] = &[".github/copilot-instructions.md", ".deepmodebot/policy.xml", ".deepmodebot/ci.yml"];
const HARNESS_DIRS: &[&str] = &[
    ".omp/", ".claude/", ".agents/", ".agent/", ".codex/", ".gemini/", ".cursor/rules/", ".windsurf/rules/",
    ".devin/", ".roo/rules/", ".kiro/steering/", ".continue/rules/", ".amazonq/rules/", ".github/instructions/",
];
const FIX_INIT: &str = "Run `dmb sim init` and record harness edits.";
const FIX_RECORD: &str = "Run `dmb sim read`, `dmb sim propose` before evaluating, then `dmb sim record` with the evolve-set outcome.";

fn truthy(value: &Value) -> bool {
    match value {
        Value::Null => false,
        Value::Bool(b) => *b,
        Value::Number(n) => n.as_f64().is_some_and(|f| f != 0.0),
        Value::String(s) => !s.is_empty(),
        Value::Array(a) => !a.is_empty(),
        Value::Object(o) => !o.is_empty(),
    }
}

/// Python `str(value)` for the scalars SIM stores.
fn py_str(value: &Value) -> String {
    match value {
        Value::Null => "None".to_string(),
        Value::Bool(true) => "True".to_string(),
        Value::Bool(false) => "False".to_string(),
        Value::String(s) => s.clone(),
        other => other.to_string(),
    }
}

/// Python `str(value or "")`.
fn py_text(value: Option<&Value>) -> String {
    match value {
        Some(v) if truthy(v) => py_str(v),
        _ => String::new(),
    }
}

/// Python `str(att.get(key, default))`: a missing key gives the default, an explicit null gives "None".
fn py_get(obj: &Value, key: &str, default: &str) -> String {
    obj.get(key).map(py_str).unwrap_or_else(|| default.to_string())
}

const _: () = assert!(!SIM_REL.is_empty() && !SHARDS_REL.is_empty());

pub fn norm_rel(raw: &str) -> String {
    let mut s = raw.trim().replace('\\', "/");
    while let Some(rest) = s.strip_prefix("./") {
        s = rest.to_string();
    }
    s.trim_start_matches('/').to_string()
}

fn normalize_ws(text: &str) -> String {
    text.split_whitespace().collect::<Vec<_>>().join(" ")
}

fn normalize_cause(text: &str) -> String {
    normalize_ws(text).to_lowercase()
}

/// Python `fnmatch.fnmatchcase`: `*` crosses `/`, `?` is one char, `[...]` and `[!...]` are char sets.
pub fn fnmatch(name: &str, pat: &str) -> bool {
    fn set_match(pat: &[char], mut i: usize, c: char) -> Option<(bool, usize)> {
        let negate = matches!(pat.get(i), Some('!'));
        if negate {
            i += 1;
        }
        let start = i;
        let mut hit = false;
        while i < pat.len() && (pat[i] != ']' || i == start) {
            if i + 2 < pat.len() && pat[i + 1] == '-' && pat[i + 2] != ']' {
                hit |= pat[i] <= c && c <= pat[i + 2];
                i += 3;
            } else {
                hit |= pat[i] == c;
                i += 1;
            }
        }
        if i >= pat.len() {
            return None;
        }
        Some((hit != negate, i + 1))
    }
    fn rec(n: &[char], p: &[char]) -> bool {
        let (mut ni, mut pi) = (0, 0);
        let (mut star_p, mut star_n) = (usize::MAX, 0);
        while ni < n.len() {
            let step = match p.get(pi) {
                Some('*') => {
                    star_p = pi;
                    star_n = ni;
                    pi += 1;
                    continue;
                }
                Some('?') => Some(pi + 1),
                Some('[') => match set_match(p, pi + 1, n[ni]) {
                    Some((true, next)) => Some(next),
                    Some((false, _)) => None,
                    None => (n[ni] == '[').then_some(pi + 1),
                },
                Some(&c) => (c == n[ni]).then_some(pi + 1),
                None => None,
            };
            match step {
                Some(next) => {
                    pi = next;
                    ni += 1;
                }
                None if star_p != usize::MAX => {
                    pi = star_p + 1;
                    star_n += 1;
                    ni = star_n;
                }
                None => return false,
            }
        }
        p[pi..].iter().all(|&c| c == '*')
    }
    rec(&name.chars().collect::<Vec<_>>(), &pat.chars().collect::<Vec<_>>())
}

/// `TEST_PATH_RE` in sim.py: a tests/spec folder segment, or a `test_*.ext`, `*_test.ext`, `*.test.ext`, `*.spec.ext` file.
fn is_test_path(rel: &str) -> bool {
    let low = rel.to_lowercase();
    let parts: Vec<&str> = low.split('/').collect();
    let (base, dirs) = parts.split_last().unwrap_or((&"", &[]));
    if dirs.iter().any(|d| matches!(*d, "test" | "tests" | "spec" | "__tests__")) {
        return true;
    }
    if let Some(rest) = base.strip_prefix("test_") {
        if rest.char_indices().any(|(i, c)| c == '.' && i > 0 && i + 1 < rest.len()) {
            return true;
        }
    }
    ["_test.", ".test.", ".spec."].iter().any(|mark| {
        base.match_indices(mark).any(|(i, m)| i > 0 && i + m.len() < base.len())
    })
}

pub struct PolicyConfig {
    pub required: bool,
    pub include: Vec<String>,
    pub exclude: Vec<String>,
}

fn xml_attr(tag: &str, key: &str) -> Option<String> {
    let needle = format!("{}=\"", key);
    let mut search = 0;
    while let Some(found) = tag[search..].find(&needle) {
        let at = search + found;
        let boundary = at == 0 || tag[..at].ends_with(|c: char| c.is_whitespace());
        let start = at + needle.len();
        if boundary {
            return tag[start..].find('"').map(|end| tag[start..start + end].to_string());
        }
        search = start;
    }
    None
}

pub fn policy_config(root: &Path) -> PolicyConfig {
    let mut cfg = PolicyConfig { required: false, include: Vec::new(), exclude: Vec::new() };
    let path = root.join(".deepmodebot/policy.xml");
    if fs::symlink_metadata(&path).map(|m| m.file_type().is_symlink()).unwrap_or(true) {
        return cfg;
    }
    let Ok(raw_xml) = fs::read_to_string(&path) else { return cfg };
    let xml = dmb_gate_base::util::strip_xml_comments(&raw_xml);
    let mut from = 0;
    while let Some(found) = xml[from..].find("<sim") {
        let at = from + found;
        let after = xml[at + 4..].chars().next();
        if matches!(after, Some(c) if c.is_whitespace() || c == '/' || c == '>') {
            let end = xml[at..].find('>').map(|e| at + e).unwrap_or(xml.len());
            let tag = &xml[at..end];
            let required = xml_attr(tag, "required").unwrap_or_default().trim().to_lowercase();
            cfg.required = matches!(required.as_str(), "true" | "1" | "yes");
            let split = |v: Option<String>| -> Vec<String> {
                v.unwrap_or_default().split(',').map(norm_rel).filter(|s| !s.is_empty()).collect()
            };
            cfg.include = split(xml_attr(tag, "paths"));
            cfg.exclude = split(xml_attr(tag, "exclude"));
            break;
        }
        from = at + 4;
    }
    cfg
}

pub fn is_harness_file(rel_raw: &str, include: &[String], exclude: &[String]) -> bool {
    let rel = norm_rel(rel_raw);
    if rel.is_empty() || rel == SIM_REL || rel.split('/').any(|s| SKIP_SEGMENTS.contains(&s)) || is_test_path(&rel) {
        return false;
    }
    let low = rel.to_lowercase();
    if exclude.iter().any(|p| fnmatch(&low, &p.to_lowercase())) {
        return false;
    }
    if include.iter().any(|p| fnmatch(&low, &p.to_lowercase())) {
        return true;
    }
    let base = low.rsplit('/').next().unwrap_or("");
    if HARNESS_NAMES.contains(&base) || HARNESS_FILES.contains(&low.as_str()) {
        return true;
    }
    let slashed = format!("/{}", low);
    HARNESS_DIRS.iter().any(|d| low.starts_with(d) || slashed.contains(&format!("/{}", d)))
}

fn proposal_digest(att: &Value) -> String {
    let mut files: Vec<String> = att
        .get("files")
        .and_then(Value::as_array)
        .map(|fs| fs.iter().map(|f| norm_rel(&py_str(f))).filter(|f| !f.is_empty()).collect())
        .unwrap_or_default();
    files.sort();
    files.dedup();
    let mut predicted: Vec<String> = att
        .get("predicted")
        .and_then(Value::as_array)
        .map(|ps| ps.iter().map(|p| py_str(p).trim().to_string()).filter(|p| !p.is_empty()).collect())
        .unwrap_or_default();
    predicted.sort();
    predicted.dedup();
    let round = match att.get("round") {
        Some(Value::Number(n)) => n.as_i64().or_else(|| n.as_f64().map(|f| f as i64)).unwrap_or(0),
        Some(Value::Bool(b)) => *b as i64,
        Some(Value::String(s)) => s.trim().parse().unwrap_or(0),
        _ => 0,
    };
    let payload = [
        "dmb-sim-proposal-v1".to_string(),
        normalize_cause(&py_text(att.get("cause_key"))),
        format!("round={}", round),
        format!("sample={}", py_get(att, "sample", "").trim()),
        format!("domain={}", py_get(att, "domain", "").trim()),
        format!("benchmark={}", py_text(att.get("benchmark")).trim()),
        format!("policy={}", py_get(att, "policy", "").trim()),
        format!("what={}", normalize_ws(&py_text(att.get("what")))),
        format!("files={}", files.join(",")),
        format!("predicted={}", predicted.join(",")),
    ]
    .join("\n");
    sha256_hex(payload.as_bytes())
}

fn finding(severity: &'static str, rule: &'static str, file: &str, message: String, fix: &'static str) -> Finding {
    Finding { severity, rule, file: file.to_string(), line: 1, message, fix }
}

fn is_problem_id(pid: &str) -> Option<u64> {
    let digits = pid.strip_prefix('P')?;
    if digits.strip_prefix('-').is_some_and(is_hashed_suffix) {
        return Some(0);
    }
    if digits.is_empty() || digits.starts_with('0') || !digits.bytes().all(|b| b.is_ascii_digit()) {
        return None;
    }
    digits.parse().ok()
}

fn is_hashed_suffix(suffix: &str) -> bool {
    suffix.len() == 8 && suffix.bytes().all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
}

fn hashed_problem_id(root_cause: &str) -> String {
    format!("P-{}", &sha256_hex(normalize_cause(root_cause).as_bytes())[..8])
}

fn is_wildcard_only_pattern(raw: &str) -> bool {
    let rel = norm_rel(raw);
    let trimmed = rel.trim();
    trimmed.is_empty() || trimmed.chars().all(|c| matches!(c, '*' | '?' | '/' | '.'))
}

fn validate_proposal_id(id: &str) -> Result<(), String> {
    let valid = !id.is_empty()
        && id.len() <= 81
        && !id.contains("..")
        && !id.contains('/')
        && !id.contains('\\')
        && id.as_bytes()[0].is_ascii_alphanumeric()
        && id.bytes().all(|b| b.is_ascii_alphanumeric() || matches!(b, b'.' | b'_' | b'-'));
    if valid {
        Ok(())
    } else {
        Err(format!("invalid proposal id {id:?}"))
    }
}

fn validate_attempt(pid: &str, idx: usize, att: &Value, out: &mut Vec<Finding>) {
    let at = format!("{} attempt[{}]", pid, idx);
    if !att.is_object() {
        out.push(finding("P0", "sim-schema-invalid", SIM_REL, format!("{} must be an object.", at), "Record attempts with `dmb sim record`."));
        return;
    }
    let split = att.get("split").filter(|v| truthy(v)).map(py_str).unwrap_or_else(|| "evolve".to_string());
    if split.trim().to_lowercase() != "evolve" {
        out.push(finding("P0", "sim-holdout-leakage", SIM_REL, format!("{} uses split={:?}.", at, split),
            "SIM takes evolve-set feedback only; keep held-out evaluation outside the loop."));
    }
    if att.get("accepted") != Some(&Value::Bool(true)) {
        out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} is not an accepted edit.", at),
            "SIM stores the selected candidate only; record rejected ones with `--no-accepted`."));
    }
    if normalize_ws(&py_text(att.get("what"))).chars().count() < 15 {
        out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} lacks the modification and rationale (`what`).", at),
            "State what changed and why."));
    }
    let files_arr = att.get("files").and_then(Value::as_array);
    let files_ok = files_arr.map(|fs| {
        !fs.is_empty() && fs.iter().all(|f| matches!(f, Value::String(s) if !norm_rel(s).is_empty()))
    });
    if files_ok != Some(true) {
        out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} needs a non-empty `files` list.", at),
            "List the harness files the edit changed."));
    } else if files_arr.is_some_and(|fs| fs.iter().any(|f| matches!(f, Value::String(s) if is_wildcard_only_pattern(s)))) {
        out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} uses wildcard-only `files` entry.", at),
            "List specific harness files or scoped paths, not `*`, `**`, or `./*`."));
    }
    let (passed, total) = (att.get("passed").and_then(Value::as_i64), att.get("total").and_then(Value::as_i64));
    let trials_ok = matches!((passed, total), (Some(p), Some(t)) if 0 <= p && p <= t && t > 0);
    if !trials_ok {
        let show = |v: Option<&Value>| v.map(py_str).unwrap_or_else(|| "None".to_string());
        out.push(finding("P1", "sim-schema-invalid", SIM_REL,
            format!("{} has invalid passed/total ({}/{}).", at, show(att.get("passed")), show(att.get("total"))),
            "Record evolve-set trials with 0 <= passed <= total and total > 0."));
    }
    if normalize_ws(&py_text(att.get("domain"))).is_empty() || normalize_ws(&py_text(att.get("policy"))).is_empty() {
        out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} lacks `domain` or `policy` provenance.", at),
            "Record the benchmark domain and the policy model that executed the tasks."));
    }
    let lists: Vec<Option<&Vec<Value>>> = ["predicted", "fixed", "missed"].iter().map(|k| att.get(k).and_then(Value::as_array)).collect();
    let (Some(pred), Some(fixed), Some(missed)) = (lists[0], lists[1], lists[2]) else {
        out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} needs `predicted`, `fixed`, `missed` lists.", at),
            "Record predictions before evaluation and both outcome lists after it."));
        return;
    };
    let overlap = fixed.iter().any(|f| missed.contains(f));
    let dropped = pred.iter().any(|p| !fixed.contains(p) && !missed.contains(p));
    if overlap || dropped {
        out.push(finding("P1", "sim-prediction-mismatch", SIM_REL, format!("{} drops or double-counts a prediction.", at),
            "Keep each predicted task in exactly one of `fixed` or `missed`, unresolved ones included."));
    }
    if !att.get("backfilled").map(truthy).unwrap_or(false) {
        let sha = py_text(att.get("proposal_sha256"));
        let well_formed = sha.len() == 64 && sha.bytes().all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b));
        if !well_formed || sha != proposal_digest(att) {
            out.push(finding("P1", "sim-proposal-digest-invalid", SIM_REL,
                format!("{} does not match its pre-evaluation proposal digest.", at),
                "Stage with `dmb sim propose` before evaluating, then `dmb sim record`; never hand-edit attempts."));
        }
    }
}

pub fn validate_store(data: &Value) -> Vec<Finding> {
    let mut out = Vec::new();
    let next_id = data.get("next_id").and_then(Value::as_i64);
    if !matches!(next_id, Some(n) if n >= 1) {
        out.push(finding("P0", "sim-schema-invalid", SIM_REL, "`next_id` must be a positive integer.".into(), "Run `dmb sim init`."));
    }
    if !data.get("aliases").is_some_and(Value::is_object) {
        out.push(finding("P0", "sim-schema-invalid", SIM_REL, "`aliases` must be an object.".into(), "Set `aliases` to `{}`."));
    }
    let Some(problems) = data.get("problems").and_then(Value::as_array) else {
        out.push(finding("P0", "sim-schema-invalid", SIM_REL, "`problems` must be a list.".into(), "Restore the SIM store."));
        return out;
    };
    let carried_mode = data.get("carried_from").and_then(|c| c.get("mode")).map(|m| py_text(Some(m))).unwrap_or_default();
    let mut seen_ids: Vec<String> = Vec::new();
    let mut seen_causes: BTreeMap<String, String> = BTreeMap::new();
    let mut max_num = 0u64;
    for (idx, prob) in problems.iter().enumerate() {
        let pid = if prob.is_object() { py_text(prob.get("id")) } else { String::new() };
        let num = is_problem_id(&pid);
        if num.is_none() || seen_ids.contains(&pid) {
            out.push(finding("P0", "sim-schema-invalid", SIM_REL,
                format!("problems[{}] has an invalid or duplicate id {:?}.", idx, pid), "Use unique ids P1, P2, ..."));
            continue;
        }
        seen_ids.push(pid.clone());
        max_num = max_num.max(num.unwrap_or(0));
        let cause = normalize_cause(&py_text(prob.get("name")));
        if cause.chars().count() < 8 {
            out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} needs a specific root-cause `name`.", pid),
                "Name the recurring harness problem (8+ characters)."));
        } else if let Some(first) = seen_causes.get(&cause) {
            out.push(finding("P1", "sim-unmerged-duplicate-cause", SIM_REL, format!("{} repeats the root cause of {}.", pid, first),
                "Merge entries with identical root-cause text and keep the id in `aliases`."));
        } else {
            seen_causes.insert(cause, pid.clone());
        }
        match prob.get("attempts").and_then(Value::as_array) {
            Some(atts) if !atts.is_empty() || carried_mode == "problem-only" => {
                for (a_idx, att) in atts.iter().enumerate() {
                    validate_attempt(&pid, a_idx, att, &mut out);
                }
            }
            _ => out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} has no recorded attempts.", pid),
                "Open a problem only by recording an accepted attempt.")),
        }
    }
    if let Some(n) = next_id {
        if max_num as i64 >= n {
            out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("`next_id` must exceed P{}.", max_num),
                if max_num == 0 { "Set it to 1." } else { "Set it above the highest problem id." }));
        }
    }
    out
}

fn resolve_alias(aliases: Option<&Value>, pid: &str) -> String {
    let mut cur = pid.trim().to_string();
    let mut seen: Vec<String> = Vec::new();
    while let Some(next) = aliases.and_then(|a| a.get(&cur)) {
        if seen.contains(&cur) {
            break;
        }
        seen.push(cur.clone());
        cur = py_str(next).trim().to_string();
    }
    cur
}

/// Committed attempts are immutable; returns history findings and the attempts the current store adds.
fn reconcile_problem_attempts(
    pid: &str,
    prob: &Value,
    mut pending: Vec<&Value>,
    out: &mut Vec<Finding>,
    new_attempts: &mut Vec<Value>,
) {
    for att in prob.get("attempts").and_then(Value::as_array).into_iter().flatten() {
        if !att.is_object() {
            continue;
        }
        if let Some(i) = pending.iter().position(|p| *p == att) {
            pending.remove(i);
        } else if att.get("backfilled").map(truthy).unwrap_or(false) {
            out.push(finding(
                "P0",
                "sim-history-tamper",
                SIM_REL,
                format!("Newly added attempt under {} cannot set `backfilled: true`.", pid),
                "Stage new attempts with `dmb sim propose` and `dmb sim record`; `backfilled` is reserved for committed history.",
            ));
        } else {
            new_attempts.push(att.clone());
        }
    }
    if !pending.is_empty() {
        out.push(finding(
            "P0",
            "sim-history-tamper",
            SIM_REL,
            format!("Committed attempts under {} were deleted or rewritten.", pid),
            "Restore them; record a new attempt to revise, replace, or remove an edit.",
        ));
    }
}

pub fn compare_with_base(base: &Value, cur: &Value) -> (Vec<Finding>, Vec<Value>) {
    let mut out = Vec::new();
    if let (Some(b), Some(c)) = (base.get("next_id").and_then(Value::as_i64), cur.get("next_id").and_then(Value::as_i64)) {
        if c < b {
            out.push(finding("P0", "sim-history-tamper", SIM_REL, "`next_id` went backwards.".into(), "Keep `next_id` monotonic."));
        }
    }
    let aliases = cur.get("aliases").filter(|a| a.is_object());
    let mut cur_by_id: Vec<(String, &Value)> = Vec::new();
    for prob in cur.get("problems").and_then(Value::as_array).into_iter().flatten() {
        if prob.is_object() {
            let id = py_get(prob, "id", "None");
            match cur_by_id.iter_mut().find(|(k, _)| *k == id) {
                Some(slot) => slot.1 = prob,
                None => cur_by_id.push((id, prob)),
            }
        }
    }
    let mut expected: BTreeMap<String, Vec<&Value>> = BTreeMap::new();
    for bprob in base.get("problems").and_then(Value::as_array).into_iter().flatten() {
        if !bprob.is_object() {
            continue;
        }
        let bid = py_get(bprob, "id", "None");
        let target = resolve_alias(aliases, &bid);
        if !cur_by_id.iter().any(|(k, _)| *k == target) {
            out.push(finding("P0", "sim-history-tamper", SIM_REL, format!("Committed problem {} was removed.", bid),
                "SIM is append-only; merge duplicates through `aliases` instead of deleting."));
            continue;
        }
        let atts = bprob.get("attempts").and_then(Value::as_array).into_iter().flatten().filter(|a| a.is_object());
        expected.entry(target).or_default().extend(atts);
    }
    let mut new_attempts = Vec::new();
    for (pid, prob) in &cur_by_id {
        let pending = expected.get(pid).cloned().unwrap_or_default();
        reconcile_problem_attempts(pid, prob, pending, &mut out, &mut new_attempts);
    }
    (out, new_attempts)
}

fn git(root: &Path, args: &[&str]) -> Option<String> {
    let out = new_command("git").arg("-C").arg(root).args(args).output().ok()?;
    out.status.success().then(|| String::from_utf8_lossy(&out.stdout).into_owned())
}

fn nul_paths_of(text: Option<String>) -> Vec<String> {
    text.unwrap_or_default()
        .split('\0')
        .map(norm_rel)
        .filter(|l| !l.is_empty())
        .collect()
}

pub fn changed_files(root: &Path, staged: bool, base_ref: Option<&str>) -> Vec<String> {
    let mut found: Vec<String> = if staged {
        nul_paths_of(git(root, &["diff", "--cached", "--name-only", "--diff-filter=ACMRD", "-z"]))
    } else {
        let reference = base_ref.unwrap_or("HEAD");
        let mut v = if git(root, &["rev-parse", "--verify", reference]).is_some() {
            nul_paths_of(git(root, &["diff", reference, "--name-only", "--diff-filter=ACMRD", "-z"]))
        } else {
            nul_paths_of(git(root, &["diff", "--cached", "--name-only", "--diff-filter=ACMRD", "-z"]))
        };
        v.extend(nul_paths_of(git(root, &["ls-files", "--others", "--exclude-standard", "-z"])));
        v
    };
    found.sort();
    found.dedup();
    found
}

const SHARDS_REL: &str = ".deepmodebot/sim/shards";
const SIM_DIR_REL: &str = ".deepmodebot/sim";
const FIX_RESTORE: &str = "Restore the store from git.";

type StoreError = (String, &'static str);

#[derive(Clone, Copy)]
pub enum StoreSource<'a> {
    Disk,
    Index,
    Commit(&'a str),
}

pub struct MergedStore {
    pub value: Value,
    pub sha: String,
}

#[derive(Default)]
struct RawStore {
    sim: Option<Vec<u8>>,
    shards: Vec<(String, Vec<u8>)>,
}

fn is_symlink(path: &Path) -> bool {
    fs::symlink_metadata(path).map(|m| m.file_type().is_symlink()).unwrap_or(false)
}

fn is_ignored_os_meta(name: &str) -> bool {
    matches!(name, ".DS_Store" | "desktop.ini" | "Thumbs.db" | ".gitkeep")
}

fn list_disk_shard_names(shards_dir: &Path) -> Result<Vec<String>, StoreError> {
    let Ok(rd) = fs::read_dir(shards_dir) else { return Ok(Vec::new()) };
    let mut names = Vec::new();
    for entry in rd.flatten() {
        let name = entry.file_name().to_string_lossy().into_owned();
        let path = shards_dir.join(&name);
        if is_symlink(&path) {
            return Err((format!("SIM shard {name} must not be a symlink."), "Use regular files."));
        }
        if !path.is_dir() && is_ignored_os_meta(&name) {
            continue;
        }
        if path.is_dir() || !name.ends_with(".json") {
            return Err((format!("Unexpected non-shard entry {name} under `{SHARDS_REL}`."), "Keep only top-level `<proposal_id>.json` shard files."));
        }
        names.push(name);
    }
    names.sort();
    Ok(names)
}

fn disk_raw(sim_file: &Path, shards_dir: &Path) -> Result<RawStore, StoreError> {
    if is_symlink(sim_file) || sim_file.parent().is_some_and(is_symlink) {
        return Err(("SIM store or `.deepmodebot` directory must not be a symlink.".into(), "Use regular directories and files."));
    }
    if is_symlink(shards_dir) || shards_dir.parent().is_some_and(is_symlink) {
        return Err(("SIM shard directory must not be a symlink.".into(), "Use regular directories."));
    }
    let names = list_disk_shard_names(shards_dir)?;
    let mut shards = Vec::with_capacity(names.len());
    for name in names {
        let bytes = fs::read(shards_dir.join(&name))
            .map_err(|e| (format!("Cannot read SIM shard {name}: {e}"), FIX_RESTORE))?;
        shards.push((name, bytes));
    }
    Ok(RawStore { sim: fs::read(sim_file).ok(), shards })
}

fn direct_shard_name(path: &str) -> Result<&str, StoreError> {
    let rel = path
        .strip_prefix(SHARDS_REL)
        .and_then(|s| s.strip_prefix('/'))
        .ok_or_else(|| (format!("Invalid SIM shard path {path}."), FIX_RESTORE))?;
    if rel.contains('/') || !rel.ends_with(".json") {
        return Err((format!("Nested or non-JSON SIM shard {path} is forbidden."), "Keep shards directly under `.deepmodebot/sim/shards/<proposal_id>.json`."));
    }
    Ok(rel)
}

fn git_raw(root: &Path, source: StoreSource) -> Result<RawStore, StoreError> {
    let (sim_spec, names, prefix) = match source {
        StoreSource::Disk => return disk_raw(&root.join(SIM_REL), &root.join(SHARDS_REL)),
        StoreSource::Index => (
            format!(":{SIM_REL}"),
            git(root, &["ls-files", "-z", "--", SHARDS_REL]),
            String::from(":"),
        ),
        StoreSource::Commit(reference) => {
            if git(root, &["rev-parse", "--verify", reference]).is_none() {
                return Ok(RawStore::default());
            }
            (
                format!("{reference}:{SIM_REL}"),
                git(root, &["ls-tree", "-r", "-z", "--name-only", reference, "--", SHARDS_REL]),
                format!("{reference}:"),
            )
        }
    };
    let mut pairs: Vec<(String, String)> = Vec::new();
    for path in nul_paths_of(names) {
        if let Some(tail) = path.strip_prefix(SHARDS_REL).and_then(|s| s.strip_prefix('/')) {
            if !tail.contains('/') && is_ignored_os_meta(tail) {
                continue;
            }
        }
        let fname = direct_shard_name(&path)?.to_string();
        pairs.push((fname, path));
    }
    pairs.sort_by(|a, b| a.0.cmp(&b.0));
    let mut specs = vec![sim_spec];
    specs.extend(pairs.iter().map(|(_, path)| format!("{prefix}{path}")));
    let mut blobs = dmb_core::git::git_blobs(root, &specs, u64::MAX).into_iter();
    let sim = blobs.next().flatten();
    let shards = pairs
        .into_iter()
        .zip(blobs)
        .map(|((fname, path), blob)| {
            blob.map(|b| (fname, b)).ok_or_else(|| (format!("Cannot read SIM shard {path}."), FIX_RESTORE))
        })
        .collect::<Result<_, _>>()?;
    Ok(RawStore { sim, shards })
}

fn parse_store_object(bytes: &[u8]) -> Result<Value, StoreError> {
    let value: Value = serde_json::from_slice(bytes).map_err(|e| (format!("Invalid JSON: {e}"), FIX_RESTORE))?;
    if value.is_object() {
        Ok(value)
    } else {
        Err(("Invalid JSON: root must be an object".into(), FIX_RESTORE))
    }
}

fn parse_valid_shard(file: &str, bytes: &[u8]) -> Result<(Value, String, String), StoreError> {
    let bad = |what: &str| (format!("SIM shard {file} {what}."), FIX_RESTORE);
    let shard: Value = serde_json::from_slice(bytes)
        .map_err(|e| (format!("Invalid JSON in SIM shard {file}: {e}"), FIX_RESTORE))?;
    if shard.get("schema_version").and_then(Value::as_i64) != Some(1) {
        return Err(bad("must have `schema_version: 1`"));
    }
    let stem = file.strip_suffix(".json").unwrap_or(file);
    if shard.get("proposal_id").and_then(Value::as_str) != Some(stem) {
        return Err(bad("`proposal_id` must match shard filename"));
    }
    let (Some(id), Some(name)) = (shard["problem_id"].as_str(), shard["name"].as_str()) else {
        return Err(bad("needs string `problem_id` and `name`"));
    };
    if !shard["attempt"].is_object() {
        return Err(bad("needs an `attempt` object"));
    }
    Ok((shard.clone(), id.to_string(), name.to_string()))
}

fn find_shard_problem_idx(problems: &[Value], target: &str, cause: &str) -> Option<usize> {
    problems
        .iter()
        .position(|p| p.is_object() && p["id"].as_str() == Some(target))
        .or_else(|| {
            (!cause.is_empty())
                .then(|| problems.iter().position(|p| p.is_object() && normalize_cause(p["name"].as_str().unwrap_or("")) == cause))
                .flatten()
        })
}

fn fold_shard(store: &mut Value, file: &str, bytes: &[u8]) -> Result<(), StoreError> {
    let (shard, id, name) = parse_valid_shard(file, bytes)?;
    let target = match store["aliases"].as_object() {
        Some(a) => resolve_alias_value(a, &id),
        None => id,
    };
    let cause = normalize_cause(&name);
    let problems = store["problems"]
        .as_array_mut()
        .ok_or_else(|| (format!("SIM shard {file} cannot attach to a store without `problems`."), FIX_RESTORE))?;
    let attempt = shard["attempt"].clone();
    match find_shard_problem_idx(problems, &target, &cause) {
        Some(i) => {
            let obj = problems[i].as_object_mut().expect("checked is_object");
            match obj.get_mut("attempts").and_then(Value::as_array_mut) {
                Some(list) => list.push(attempt),
                None => {
                    obj.insert("attempts".into(), serde_json::json!([attempt]));
                }
            }
        }
        None => problems.push(serde_json::json!({
            "id": target,
            "name": normalize_ws(&name),
            "opened_round": shard["opened_round"],
            "attempts": [attempt],
        })),
    }
    Ok(())
}

fn fold_raw(raw: RawStore) -> Result<Option<MergedStore>, StoreError> {
    if raw.sim.is_none() && raw.shards.is_empty() {
        return Ok(None);
    }
    let (mut value, base_sha) = match &raw.sim {
        Some(bytes) => (parse_store_object(bytes)?, sha256_hex(bytes)),
        None => (empty_store_value(Value::Null), "empty".to_string()),
    };
    if raw.shards.is_empty() {
        return Ok(Some(MergedStore { value, sha: base_sha }));
    }
    let mut digest_input = base_sha;
    for (file, bytes) in &raw.shards {
        fold_shard(&mut value, file, bytes)?;
        digest_input.push_str(&format!("\n{file}:{}", sha256_hex(bytes)));
    }
    Ok(Some(MergedStore { value, sha: sha256_hex(digest_input.as_bytes()) }))
}

pub fn load_merged_store(root: &Path) -> Result<Option<MergedStore>, StoreError> {
    git_merged_store(root, StoreSource::Disk)
}

pub fn git_merged_store(root: &Path, source: StoreSource) -> Result<Option<MergedStore>, StoreError> {
    fold_raw(git_raw(root, source)?)
}

fn base_store(root: &Path, base_ref: Option<&str>) -> Result<Option<Value>, Finding> {
    let reference = base_ref.unwrap_or("HEAD");
    match git_merged_store(root, StoreSource::Commit(reference)) {
        Ok(opt) => Ok(opt.map(|m| m.value)),
        Err((msg, fix)) => Err(finding("P0", "sim-schema-invalid", SIM_REL, format!("Base `{reference}` SIM invalid: {msg}"), fix)),
    }
}

fn store_present(root: &Path) -> bool {
    [SIM_REL, SIM_DIR_REL].iter().any(|rel| fs::symlink_metadata(root.join(rel)).is_ok())
}

fn main_root(root: &Path) -> PathBuf {
    let common = git(root, &["rev-parse", "--path-format=absolute", "--git-common-dir"]).map(|s| PathBuf::from(s.trim()));
    match common {
        Some(c) if c.file_name().map(|n| n == ".git").unwrap_or(false)
            && !root.components().any(|p| p.as_os_str() == ".scratch") => c.parent().map(Path::to_path_buf).unwrap_or_else(|| root.to_path_buf()),
        _ => root.to_path_buf(),
    }
}

pub struct SimReport {
    pub enforced: bool,
    pub harness_files_changed: Vec<String>,
    pub findings: Vec<Finding>,
}

impl SimReport {
    fn count(&self, sev: &str) -> usize {
        self.findings.iter().filter(|f| f.severity == sev).count()
    }
    pub fn ok(&self) -> bool {
        self.count("P0") == 0 && self.count("P1") == 0
    }
}

fn report(enforced: bool, harness: Vec<String>, findings: Vec<Finding>) -> SimReport {
    SimReport { enforced, harness_files_changed: harness, findings }
}

fn load_checked_store(root: &Path, source: StoreSource, has_base: bool) -> Result<Value, Finding> {
    let raw = git_raw(root, source)
        .map_err(|(msg, fix)| finding("P0", "sim-schema-invalid", SIM_REL, msg, fix))?;
    if raw.sim.is_none() {
        let (sev, rule) = if has_base { ("P0", "sim-history-tamper") } else { ("P1", "sim-missing-store") };
        return Err(finding(sev, rule, SIM_REL, format!("`{}` is missing.", SIM_REL), FIX_INIT));
    }
    fold_raw(raw)
        .map(|opt| opt.expect("checked raw.sim.is_some()").value)
        .map_err(|(msg, fix)| finding("P0", "sim-schema-invalid", SIM_REL, msg, fix))
}

pub fn check(root: &Path, changed: Option<&[String]>, staged: bool, base_ref: Option<&str>) -> SimReport {
    let cfg = policy_config(root);
    let base = match base_store(root, base_ref) {
        Ok(b) => b,
        Err(f) => return report(true, Vec::new(), vec![f]),
    };
    let enforced = store_present(root) || cfg.required;
    if !(enforced || base.is_some()) {
        return report(false, Vec::new(), Vec::new());
    }
    let source = if staged { StoreSource::Index } else { StoreSource::Disk };
    let cur = match load_checked_store(root, source, base.is_some()) {
        Ok(val) => val,
        Err(f) => return report(true, Vec::new(), vec![f]),
    };
    let mut findings = validate_store(&cur);
    let new_attempts = match &base {
        Some(b) => {
            let (history, added) = compare_with_base(b, &cur);
            findings.extend(history);
            added
        }
        None => cur.get("problems").and_then(Value::as_array).into_iter().flatten()
            .flat_map(|p| p.get("attempts").and_then(Value::as_array).into_iter().flatten())
            .filter(|a| a.is_object()).cloned().collect(),
    };
    let files: Vec<String> = match changed {
        Some(list) => list.iter().map(|f| norm_rel(f)).collect(),
        None => changed_files(root, staged, base_ref),
    };
    let harness: Vec<String> = files.into_iter().filter(|f| is_harness_file(f, &cfg.include, &cfg.exclude)).collect();
    if base.is_some() {
        let uncovered: Vec<&String> = harness.iter().filter(|f| {
            !new_attempts.iter().any(|att| {
                att.get("files").and_then(Value::as_array).into_iter().flatten().any(|p| {
                    let pat = norm_rel(&py_str(p));
                    !is_wildcard_only_pattern(&pat) && (**f == pat || fnmatch(f, &pat))
                })
            })
        }).collect();
        if let Some(first) = uncovered.first() {
            let shown: Vec<&str> = uncovered.iter().take(5).map(|s| s.as_str()).collect();
            findings.push(finding("P1", "sim-missing-update", first,
                format!("Harness edit not recorded in SIM ({} file(s): {}).", uncovered.len(), shown.join(", ")), FIX_RECORD));
        }
    }
    if !staged {
        let dir = main_root(root).join(".scratch/sim/proposals");
        let mut entries: Vec<PathBuf> = fs::read_dir(&dir).into_iter().flatten().flatten().map(|e| e.path())
            .filter(|p| p.extension().map(|e| e == "json").unwrap_or(false)).collect();
        entries.sort();
        for path in entries {
            let Some(prop) = fs::read_to_string(&path).ok().and_then(|t| serde_json::from_str::<Value>(&t).ok()) else { continue };
            let split = prop.get("split").filter(|v| truthy(v)).map(py_str).unwrap_or_else(|| "evolve".into()).trim().to_lowercase();
            if split != "evolve" {
                let name = path.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
                findings.push(finding("P0", "sim-holdout-leakage", &format!(".scratch/sim/proposals/{}", name),
                    format!("Staged proposal uses split {:?}.", split), "Delete it and stage from evolve-set feedback."));
            }
        }
    }
    report(true, harness, findings)
}

const PAPER_URL: &str = "https://arxiv.org/abs/2611.18856";
const CRSI_DIRECTIVES: &[&str] = &[
    "1. Treat entries as prior experience, with flexibility to choose a different edit.",
    "2. Check the domain, benchmark, and model behind each entry.",
    "3. Start with an existing diagnosis when it explains the current failure.",
    "4. Reuse the rationale and reassess the edit after a benchmark or model change.",
    "5. Revise, replace, or override a harness modification when new evidence warrants it.",
    "6. Revisit a tested direction only when new evidence justifies it.",
    "7. Create a new problem entry when existing diagnoses do not explain the failure.",
    "8. Give task-specific evidence more weight in similar settings and less when both benchmark and model change.",
];

fn empty_store_value(carried_from: serde_json::Value) -> serde_json::Value {
    serde_json::json!({
        "schema_version": 1,
        "paper": PAPER_URL,
        "next_id": 1,
        "carried_from": carried_from,
        "aliases": {},
        "problems": [],
    })
}

fn sim_scratch_dir(root: &Path) -> Result<PathBuf, String> {
    let mr = main_root(root);
    let scratch = mr.join(".scratch");
    if fs::symlink_metadata(&scratch).map(|m| m.file_type().is_symlink()).unwrap_or(false) {
        return Err(format!("refusing symlinked scratch directory: {}", scratch.display()));
    }
    fs::create_dir_all(&scratch).map_err(|e| e.to_string())?;
    let gi = scratch.join(".gitignore");
    if !gi.exists() {
        let _ = fs::write(&gi, "*\n");
    }
    let sim_dir = scratch.join("sim");
    if fs::symlink_metadata(&sim_dir).map(|m| m.file_type().is_symlink()).unwrap_or(false) {
        return Err(format!("refusing symlinked SIM scratch directory: {}", sim_dir.display()));
    }
    fs::create_dir_all(sim_dir.join("proposals")).map_err(|e| e.to_string())?;
    Ok(sim_dir)
}

fn write_value_atomic(path: &Path, val: &serde_json::Value) -> Result<String, String> {
    if fs::symlink_metadata(path).map(|m| m.file_type().is_symlink()).unwrap_or(false) {
        return Err(format!("refusing symlinked SIM file: {}", path.display()));
    }
    let encoded = format!("{}\n", serde_json::to_string_pretty(val).expect("valid json"));
    dmb_core::paths::atomic_write_text(path, &encoded).map_err(|e| e.to_string())?;
    Ok(sha256_hex(encoded.as_bytes()))
}

fn load_or_empty_value(root: &Path) -> Result<(serde_json::Value, String), String> {
    match load_merged_store(root).map_err(|(message, _)| message)? {
        Some(merged) => Ok((merged.value, merged.sha)),
        None => Ok((empty_store_value(serde_json::Value::Null), "empty".to_string())),
    }
}

fn find_existing_problem(data: &Value, cited: Option<&str>, root_cause: &str) -> Option<String> {
    let aliases = data["aliases"].as_object();
    let cited = cited.map(|c| aliases.map_or_else(|| c.to_string(), |a| resolve_alias_value(a, c)));
    let problems = data["problems"].as_array()?;
    let by_id = cited.and_then(|c| problems.iter().find(|p| p["id"].as_str() == Some(c.as_str())));
    let cause = normalize_cause(root_cause);
    by_id
        .or_else(|| problems.iter().find(|p| normalize_cause(p["name"].as_str().unwrap_or("")) == cause))
        .and_then(|p| p["id"].as_str().map(String::from))
}

fn write_shard(root: &Path, proposal_id: &str, shard: &Value) -> Result<(), String> {
    let sim_dir = root.join(SIM_DIR_REL);
    let shards_dir = root.join(SHARDS_REL);
    if is_symlink(&root.join(".deepmodebot")) || is_symlink(&sim_dir) || is_symlink(&shards_dir) {
        return Err(format!("refusing symlinked SIM shard directory: {}", shards_dir.display()));
    }
    let path = shards_dir.join(format!("{proposal_id}.json"));
    if path.exists() {
        return Err(format!("SIM shard for proposal {proposal_id:?} already exists"));
    }
    fs::create_dir_all(&shards_dir).map_err(|e| e.to_string())?;
    write_value_atomic(&path, shard).map(|_| ())
}

fn stamp_read_receipt(root: &Path, sim_sha: &str, role: &str) -> Result<(), String> {
    let dir = sim_scratch_dir(root)?;
    let rec = serde_json::json!({
        "sim_sha256": sim_sha,
        "role": role,
        "read_at": dmb_core::time::now_iso8601(),
    });
    write_value_atomic(&dir.join("read-receipt.json"), &rec)?;
    Ok(())
}

fn read_receipt_fresh(root: &Path, sim_sha: &str) -> bool {
    let Ok(dir) = sim_scratch_dir(root) else { return false };
    let Ok(raw) = fs::read_to_string(dir.join("read-receipt.json")) else { return false };
    serde_json::from_str::<serde_json::Value>(&raw)
        .ok()
        .and_then(|v| v.get("sim_sha256").and_then(|s| s.as_str()).map(|s| s == sim_sha))
        .unwrap_or(false)
}

fn resolve_alias_value(aliases: &serde_json::Map<String, serde_json::Value>, pid: &str) -> String {
    let mut cur = pid.trim().to_string();
    let mut seen = std::collections::BTreeSet::new();
    while let Some(next) = aliases.get(&cur).and_then(|v| v.as_str()) {
        if !seen.insert(cur.clone()) {
            break;
        }
        cur = next.trim().to_string();
    }
    cur
}

fn compute_proposal_digest(
    cause_key: &str,
    round_num: i64,
    sample: &str,
    domain: &str,
    benchmark: &str,
    policy: &str,
    what: &str,
    files: &[String],
    predicted: &[String],
) -> String {
    let mut norm_files: Vec<String> = files
        .iter()
        .map(|f| norm_rel(f))
        .filter(|f| !f.is_empty())
        .collect::<std::collections::BTreeSet<_>>()
        .into_iter()
        .collect();
    norm_files.sort();
    let mut norm_pred: Vec<String> = predicted
        .iter()
        .map(|p| p.trim().to_string())
        .filter(|p| !p.is_empty())
        .collect::<std::collections::BTreeSet<_>>()
        .into_iter()
        .collect();
    norm_pred.sort();
    let payload = [
        "dmb-sim-proposal-v1".to_string(),
        normalize_cause(cause_key),
        format!("round={round_num}"),
        format!("sample={}", sample.trim()),
        format!("domain={}", domain.trim()),
        format!("benchmark={}", benchmark.trim()),
        format!("policy={}", policy.trim()),
        format!("what={}", normalize_ws(what)),
        format!("files={}", norm_files.join(",")),
        format!("predicted={}", norm_pred.join(",")),
    ]
    .join("\n");
    sha256_hex(payload.as_bytes())
}

fn split_csv_vec(items: &[String]) -> Vec<String> {
    let mut out = Vec::new();
    for raw in items {
        for part in raw.split(',') {
            let v = part.trim();
            if !v.is_empty() && !out.iter().any(|x| x == v) {
                out.push(v.to_string());
            }
        }
    }
    out
}

pub fn init_store(root: &Path, force: bool) -> Result<serde_json::Value, String> {
    let resolved = dmb_core::paths::real_path(root);
    let store = resolved.join(SIM_REL);
    if store.exists() && !force {
        let (data, sha) = load_or_empty_value(&resolved)?;
        let n = data["problems"].as_array().map_or(0, |a| a.len());
        return Ok(serde_json::json!({
            "ok": true, "created": false, "path": store.to_string_lossy(), "sha256": sha, "problems": n
        }));
    }
    let sha = write_value_atomic(&store, &empty_store_value(serde_json::Value::Null))?;
    Ok(serde_json::json!({
        "ok": true, "created": true, "path": store.to_string_lossy(), "sha256": sha, "problems": 0
    }))
}

pub fn render_sim_prompt(data: &serde_json::Value, role: &str) -> String {
    let mut lines = vec![
        format!("<self-improvement-memory role=\"{role}\" paper=\"{PAPER_URL}\">"),
        "Use this record of earlier harness edits before proposing or selecting another (CRSI):".to_string(),
    ];
    for d in CRSI_DIRECTIVES {
        lines.push((*d).to_string());
    }
    if !data["carried_from"].is_null() {
        lines.push(format!("Carried from: {}", serde_json::to_string(&data["carried_from"]).expect("valid json")));
    }
    if data["aliases"].as_object().is_some_and(|m| !m.is_empty()) {
        lines.push(format!("Merged problem aliases: {}", serde_json::to_string(&data["aliases"]).expect("valid json")));
    }
    let problems = data["problems"].as_array().cloned().unwrap_or_default();
    if !problems.is_empty() {
        lines.push(format!("Problems ({}), every attempt kept, misses included:", problems.len()));
        lines.push(serde_json::to_string_pretty(&problems).expect("valid json"));
    } else {
        lines.push("Problems: none recorded yet; the first accepted harness edit opens P1.".to_string());
    }
    lines.push("</self-improvement-memory>".to_string());
    lines.join("\n")
}

pub fn render_sim_markdown(data: &serde_json::Value) -> String {
    let problems = data["problems"].as_array().cloned().unwrap_or_default();
    let mut lines = vec![format!("# Self-Improvement Memory: {} problem(s)", problems.len()), String::new()];
    for prob in &problems {
        lines.push(format!(
            "## {}: {} (opened round {})",
            prob["id"].as_str().unwrap_or("?"),
            prob["name"].as_str().unwrap_or(""),
            prob["opened_round"].as_i64().unwrap_or(0)
        ));
        for att in prob["attempts"].as_array().into_iter().flatten() {
            lines.push(format!(
                "- round {} {} [{} / {} / {}] {}/{}: {}",
                att["round"].as_i64().unwrap_or(0),
                att["sample"].as_str().unwrap_or(""),
                att["domain"].as_str().unwrap_or(""),
                att["benchmark"].as_str().unwrap_or(""),
                att["policy"].as_str().unwrap_or(""),
                att["passed"].as_i64().unwrap_or(0),
                att["total"].as_i64().unwrap_or(0),
                att["what"].as_str().unwrap_or(""),
            ));
            lines.push(format!(
                "  files {}; predicted {}; fixed {}; missed {}",
                att["files"], att["predicted"], att["fixed"], att["missed"]
            ));
        }
        lines.push(String::new());
    }
    format!("{}\n", lines.join("\n").trim_end())
}

#[allow(clippy::too_many_arguments)]
pub fn stage_proposal(
    root: &Path,
    problem_id: Option<&str>,
    root_cause: Option<&str>,
    what: &str,
    files: &[String],
    predicted: &[String],
    domain: &str,
    benchmark: &str,
    policy: &str,
    round_num: i64,
    sample: &str,
    split: &str,
    proposal_id: Option<&str>,
) -> Result<serde_json::Value, String> {
    let resolved = dmb_core::paths::real_path(root);
    if split.trim().to_ascii_lowercase() != "evolve" {
        return Err(format!(
            "split {split:?} rejected: only evolve-set feedback may enter SIM; held-out data stays outside the loop"
        ));
    }
    let (data, sim_sha) = load_or_empty_value(&resolved)?;
    let problems = data["problems"].as_array().cloned().unwrap_or_default();
    if !problems.is_empty() && !read_receipt_fresh(&resolved, &sim_sha) {
        return Err("read the current SIM first (`dmb-gate sim read`); the proposer must see every earlier attempt".to_string());
    }
    let mut norm_files = Vec::new();
    for raw in files {
        let rel = norm_rel(raw);
        if rel.is_empty() { continue; }
        if Path::new(raw).is_absolute() || rel.split('/').any(|s| s == "..") || rel.split('/').next().unwrap_or("").contains(':') {
            return Err(format!("SIM file entry must be a repo-relative path: {raw:?}"));
        }
        if is_wildcard_only_pattern(&rel) {
            return Err(format!("SIM file entry must not be wildcard-only: {raw:?}"));
        }
        if !norm_files.contains(&rel) {
            norm_files.push(rel);
        }
    }
    if norm_files.is_empty() {
        return Err("propose needs at least one repo-relative harness file in --files".to_string());
    }
    if normalize_ws(what).len() < 15 {
        return Err("--what must state the modification and its rationale (15+ characters)".to_string());
    }
    if domain.trim().is_empty() || policy.trim().is_empty() {
        return Err("propose needs --domain and --policy provenance".to_string());
    }
    let empty_aliases = serde_json::Map::new();
    let aliases = data["aliases"].as_object().unwrap_or(&empty_aliases);
    let (pid, cause) = if let Some(p) = problem_id.filter(|s| !s.is_empty()) {
        let target = resolve_alias_value(aliases, p);
        let found = problems.iter().find(|pr| pr["id"].as_str() == Some(target.as_str()));
        match found {
            Some(pr) => (Some(target), normalize_ws(pr["name"].as_str().unwrap_or(""))),
            None => return Err(format!("cited problem {p:?} does not exist in SIM")),
        }
    } else {
        let rc = root_cause.unwrap_or("");
        if normalize_ws(rc).len() < 8 {
            return Err("cite --problem <Pid> or name a specific --root-cause (8+ characters)".to_string());
        }
        let norm_c = normalize_cause(rc);
        if let Some(pr) = problems.iter().find(|pr| normalize_cause(pr["name"].as_str().unwrap_or("")) == norm_c) {
            (pr["id"].as_str().map(String::from), normalize_ws(pr["name"].as_str().unwrap_or("")))
        } else {
            (None, normalize_ws(rc))
        }
    };
    let cause_key = pid.clone().unwrap_or_else(|| cause.clone());
    let preds: Vec<String> = predicted.iter().map(|p| p.trim().to_string()).filter(|p| !p.is_empty()).collect();
    let digest = compute_proposal_digest(
        &cause_key, round_num, sample, domain, benchmark, policy, what, &norm_files, &preds,
    );
    let slug = proposal_id
        .map(String::from)
        .unwrap_or_else(|| format!("r{round_num}-{}-{}", sample.trim(), &digest[..10]));
    validate_proposal_id(&slug)?;
    let rec = serde_json::json!({
        "proposal_id": slug,
        "problem_id": pid,
        "root_cause": cause,
        "cause_key": cause_key,
        "round": round_num,
        "sample": sample.trim(),
        "what": normalize_ws(what),
        "files": norm_files,
        "predicted": preds,
        "domain": domain.trim(),
        "benchmark": benchmark.trim(),
        "policy": policy.trim(),
        "split": "evolve",
        "sim_sha256": sim_sha,
        "proposal_sha256": digest,
        "created_epoch": dmb_core::time::now_unix_ms() as f64 / 1000.0,
        "status": "staged",
    });
    let prop_path = sim_scratch_dir(&resolved)?.join("proposals").join(format!("{slug}.json"));
    write_value_atomic(&prop_path, &rec)?;
    Ok(rec)
}

#[allow(clippy::too_many_arguments)]
pub fn record_outcome(
    root: &Path,
    proposal_id: Option<&str>,
    accepted: bool,
    mut fixed: Option<Vec<String>>,
    mut missed: Option<Vec<String>>,
    mut passed: Option<i64>,
    mut total: Option<i64>,
    check_cmd: Option<&str>,
) -> Result<serde_json::Value, String> {
    let resolved = dmb_core::paths::real_path(root);
    let prop_dir = sim_scratch_dir(&resolved)?.join("proposals");
    let prop_file = if let Some(pid) = proposal_id {
        validate_proposal_id(pid)?;
        let p = prop_dir.join(format!("{pid}.json"));
        if !p.is_file() {
            return Err(format!("staged proposal {pid:?} not found"));
        }
        p
    } else {
        let mut staged_list: Vec<(f64, PathBuf)> = Vec::new();
        for entry in fs::read_dir(&prop_dir).into_iter().flatten().flatten() {
            let p = entry.path();
            if p.extension().and_then(|e| e.to_str()) != Some("json") { continue; }
            if let Ok(raw) = fs::read_to_string(&p) {
                if let Ok(v) = serde_json::from_str::<serde_json::Value>(&raw) {
                    if v["status"].as_str() == Some("staged") {
                        staged_list.push((v["created_epoch"].as_f64().unwrap_or(0.0), p));
                    }
                }
            }
        }
        staged_list.sort_by(|a, b| a.0.total_cmp(&b.0).then_with(|| a.1.cmp(&b.1)));
        staged_list
            .pop()
            .map(|(_, p)| p)
            .ok_or_else(|| "no staged proposal; run `dmb-gate sim propose` before evaluating the edit".to_string())?
    };
    let mut prop: serde_json::Value =
        serde_json::from_str(&fs::read_to_string(&prop_file).map_err(|e| e.to_string())?)
            .map_err(|e| e.to_string())?;
    if prop["status"].as_str() != Some("staged") {
        return Err(format!(
            "proposal {:?} is already {}",
            prop["proposal_id"].as_str().unwrap_or(""),
            prop["status"].as_str().unwrap_or("")
        ));
    }
    if prop["split"].as_str().unwrap_or("evolve").trim().to_ascii_lowercase() != "evolve" {
        return Err("only evolve-set feedback may enter SIM".to_string());
    }
    let predicted: Vec<String> = prop["predicted"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|v| v.as_str().map(String::from))
        .collect();
    if let Some(cmd_str) = check_cmd {
        let status = if cfg!(windows) {
            dmb_core::process::run_cmd_in("cmd", &["/C", cmd_str], &resolved)
        } else {
            dmb_core::process::run_cmd_in("sh", &["-c", cmd_str], &resolved)
        };
        if passed.is_none() && total.is_none() {
            passed = Some(if status.code == 0 { 1 } else { 0 });
            total = Some(1);
        }
        if fixed.is_none() && missed.is_none() {
            if status.code == 0 {
                fixed = Some(predicted.clone());
                missed = Some(Vec::new());
            } else {
                fixed = Some(Vec::new());
                missed = Some(predicted.clone());
            }
        }
    }
    let pid_str = prop["proposal_id"].as_str().unwrap_or("").to_string();
    if !accepted {
        prop["status"] = serde_json::json!("rejected");
        write_value_atomic(&prop_file, &prop)?;
        return Ok(serde_json::json!({
            "ok": true, "accepted": false, "updated_sim": false, "proposal_id": pid_str
        }));
    }
    let (Some(p_val), Some(t_val)) = (passed, total) else {
        return Err("an accepted attempt needs evolve-set trials: 0 <= --passed <= --total, --total > 0".to_string());
    };
    if t_val <= 0 || p_val < 0 || p_val > t_val {
        return Err("an accepted attempt needs evolve-set trials: 0 <= --passed <= --total, --total > 0".to_string());
    }
    let fixed_list: Vec<String> = fixed.unwrap_or_default().into_iter().filter(|s| !s.trim().is_empty()).collect();
    let missed_list: Vec<String> = match missed {
        Some(m) => m.into_iter().filter(|s| !s.trim().is_empty()).collect(),
        None => predicted.iter().filter(|p| !fixed_list.contains(p)).cloned().collect(),
    };
    let overlap: Vec<&String> = fixed_list.iter().filter(|x| missed_list.contains(x)).collect();
    if !overlap.is_empty() {
        return Err(format!("fixed and missed overlap: {overlap:?}"));
    }
    let unresolved: Vec<&String> = predicted
        .iter()
        .filter(|p| !fixed_list.contains(p) && !missed_list.contains(p))
        .collect();
    if !unresolved.is_empty() {
        return Err(format!("every predicted item must land in fixed or missed; unresolved: {unresolved:?}"));
    }
    let files_vec: Vec<String> = prop["files"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|v| v.as_str().map(String::from))
        .collect();
    let cause_key = prop["cause_key"].as_str().unwrap_or("").to_string();
    let round_num = prop["round"].as_i64().unwrap_or(1);
    let sample = prop["sample"].as_str().unwrap_or("s1").to_string();
    let domain = prop["domain"].as_str().unwrap_or("").to_string();
    let benchmark = prop["benchmark"].as_str().unwrap_or("").to_string();
    let policy = prop["policy"].as_str().unwrap_or("").to_string();
    let what = prop["what"].as_str().unwrap_or("").to_string();
    let expected_sha = prop["proposal_sha256"].as_str().unwrap_or("").to_string();
    let live_sha = compute_proposal_digest(
        &cause_key, round_num, &sample, &domain, &benchmark, &policy, &what, &files_vec, &predicted,
    );
    if live_sha != expected_sha {
        return Err("staged proposal was edited after staging; stage it again".to_string());
    }

    let (data, _) = load_or_empty_value(&resolved)?;
    let attempt = serde_json::json!({
        "round": round_num,
        "sample": sample,
        "accepted": true,
        "backfilled": false,
        "what": what,
        "files": files_vec,
        "predicted": predicted,
        "fixed": fixed_list,
        "missed": missed_list,
        "passed": p_val,
        "total": t_val,
        "domain": domain,
        "benchmark": benchmark,
        "policy": policy,
        "split": "evolve",
        "cause_key": cause_key,
        "proposal_sha256": expected_sha,
    });

    let root_cause = prop["root_cause"].as_str().unwrap_or("").to_string();
    let recorded_pid = find_existing_problem(&data, prop["problem_id"].as_str(), &root_cause)
        .unwrap_or_else(|| hashed_problem_id(&root_cause));
    let shard = serde_json::json!({
        "schema_version": 1,
        "proposal_id": pid_str,
        "problem_id": recorded_pid,
        "name": normalize_ws(&root_cause),
        "opened_round": round_num,
        "attempt": attempt,
    });
    write_shard(&resolved, &pid_str, &shard)?;
    let (_, sim_sha) = load_or_empty_value(&resolved)?;
    stamp_read_receipt(&resolved, &sim_sha, "recorder")?;
    prop["status"] = serde_json::json!("recorded");
    prop["recorded_problem_id"] = serde_json::json!(recorded_pid);
    write_value_atomic(&prop_file, &prop)?;
    Ok(serde_json::json!({
        "ok": true,
        "accepted": true,
        "updated_sim": true,
        "problem_id": recorded_pid,
        "proposal_id": pid_str,
        "sim_sha256": sim_sha,
    }))
}

#[allow(clippy::too_many_arguments)]
pub fn transfer_store(
    source: &Path,
    dest: &Path,
    into: &str,
    domain: &str,
    benchmark: &str,
    policy: &str,
    source_arm: &str,
    mode: &str,
) -> Result<serde_json::Value, String> {
    if !matches!(mode, "full" | "problem-only" | "none") {
        return Err(format!("mode must be full, problem-only, or none (got {mode:?})"));
    }
    let (src, src_sha) = load_transfer_source(source)?;
    let carried = serde_json::json!({
        "arm": if source_arm.is_empty() { "source" } else { source_arm },
        "into": into,
        "domain": domain,
        "benchmark": benchmark,
        "policy": policy,
        "mode": mode,
        "source_sha256": src_sha,
    });
    let out = match mode {
        "none" => empty_store_value(carried),
        "problem-only" => {
            let probs: Vec<serde_json::Value> = src["problems"]
                .as_array()
                .into_iter()
                .flatten()
                .filter(|p| p.is_object())
                .map(|p| {
                    serde_json::json!({
                        "id": p["id"],
                        "name": p["name"],
                        "opened_round": p.get("opened_round").cloned().unwrap_or(serde_json::json!(0)),
                        "attempts": [],
                    })
                })
                .collect();
            serde_json::json!({
                "schema_version": 1,
                "paper": PAPER_URL,
                "next_id": src["next_id"].as_i64().unwrap_or(1),
                "carried_from": carried,
                "aliases": src.get("aliases").cloned().unwrap_or(serde_json::json!({})),
                "problems": probs,
            })
        }
        _ => {
            let mut cloned = src.clone();
            if let Some(obj) = cloned.as_object_mut() {
                obj.insert("schema_version".into(), serde_json::json!(1));
                obj.insert("paper".into(), serde_json::json!(PAPER_URL));
                obj.insert("carried_from".into(), carried);
            }
            cloned
        }
    };
    let sha = write_value_atomic(dest, &out)?;
    let pcount = out["problems"].as_array().map_or(0, |a| a.len());
    Ok(serde_json::json!({
        "ok": true,
        "mode": mode,
        "dest": dest.to_string_lossy(),
        "sha256": sha,
        "problems": pcount,
    }))
}

fn load_transfer_source(source: &Path) -> Result<(Value, String), String> {
    let shards_dir = source.parent().map(|p| p.join("sim/shards")).filter(|d| d.is_dir());
    let sim_named = source.file_name().is_some_and(|n| n == "sim.json");
    let raw = match shards_dir.filter(|_| sim_named) {
        Some(dir) => disk_raw(source, &dir),
        None => disk_raw(source, Path::new("")),
    }
    .map_err(|(message, _)| message)?;
    if raw.sim.is_none() {
        return Err(format!("cannot read SIM store: {}", source.display()));
    }
    fold_raw(raw)
        .map_err(|(message, _)| message)?
        .map(|m| (m.value, m.sha))
        .ok_or_else(|| format!("cannot read SIM store: {}", source.display()))
}

pub fn store_status(root: &Path) -> Result<serde_json::Value, String> {
    let resolved = dmb_core::paths::real_path(root);
    let store = resolved.join(SIM_REL);
    let cfg = policy_config(&resolved);
    let enforced = store_present(&resolved) || cfg.required;
    let Some(MergedStore { value: data, sha }) = load_merged_store(&resolved).map_err(|(message, _)| message)? else {
        return Ok(serde_json::json!({
            "exists": false,
            "path": store.to_string_lossy(),
            "sha256": null,
            "enforced": enforced,
            "next_id": 1,
            "problems": 0,
            "attempts": 0,
            "carried_from": null,
            "read_receipt_fresh": false,
        }));
    };
    let probs = data["problems"].as_array().cloned().unwrap_or_default();
    let attempts: usize = probs
        .iter()
        .filter_map(|p| p["attempts"].as_array().map(|a| a.len()))
        .sum();
    Ok(serde_json::json!({
        "exists": true,
        "path": store.to_string_lossy(),
        "sha256": sha,
        "enforced": true,
        "next_id": data["next_id"],
        "problems": probs.len(),
        "attempts": attempts,
        "carried_from": data["carried_from"],
        "read_receipt_fresh": read_receipt_fresh(&resolved, &sha),
    }))
}

pub fn run(args: &[String]) -> ExitCode {
    const USAGE: &str = "dmb gate sim [check|init|read|propose|record|transfer|status] [--root DIR] [OPTIONS]

  check     [--staged] [--base REF] [--files F...] [--advisory] [--json]
  init      [--force]
  read      [--role ROLE] [--format prompt|markdown|json]   (required before propose)
  propose   --files F... --what TEXT(15+ chars) --domain D --policy P
            [--problem ID | --root-cause TEXT] [--predicted ID...] [--benchmark B]
            [--round N] [--sample S] [--proposal-id ID]
  record    --proposal-id ID [--accepted | --no-accepted] [--fixed ID...] [--missed ID...]
            [--passed N --total N] [--check-cmd CMD]
  transfer  --from SIM.json [--to DEST] [--into NAME] [--domain D] [--policy P] [--mode MODE]
  status    [--json]

Flow for a harness change: read, propose (new problem: --root-cause; repeat: --problem), apply the
change, then record the outcome; check passes once every harness file has an accepted attempt.";
    if args.iter().any(|arg| matches!(arg.as_str(), "-h" | "--help")) {
        println!("Usage: {USAGE}");
        return ExitCode::SUCCESS;
    }
    for pair in args.windows(2) {
        if pair[0].starts_with("--") && !matches!(pair[0].as_str(), "--force" | "--json" | "--accepted" | "--no-accepted" | "--staged" | "--advisory" | "--fixed" | "--missed")
            && (pair[1].starts_with("--") || pair[1].is_empty()) {
            eprintln!("sim: {} requires a value", pair[0]);
            return ExitCode::from(2);
        }
    }
    let cmd = match args.first().map(String::as_str) {
        Some(c @ ("init" | "read" | "propose" | "record" | "transfer" | "status" | "check")) => c,
        _ => "check",
    };
    let start_idx = if args.first().is_some_and(|a| a == cmd) { 1 } else { 0 };

    if cmd != "check" {
        let mut root = PathBuf::from(".");
        let mut force = false;
        let mut as_json = false;
        let mut role = "proposer".to_string();
        let mut fmt = "prompt".to_string();
        let mut problem: Option<String> = None;
        let mut root_cause: Option<String> = None;
        let mut what = String::new();
        let mut files: Vec<String> = Vec::new();
        let mut predicted: Vec<String> = Vec::new();
        let mut domain = String::new();
        let mut benchmark = String::new();
        let mut policy = String::new();
        let mut round_num: i64 = 1;
        let mut sample = "s1".to_string();
        let mut split = "evolve".to_string();
        let mut proposal_id: Option<String> = None;
        let mut accepted = true;
        let mut fixed: Option<Vec<String>> = None;
        let mut missed: Option<Vec<String>> = None;
        let mut passed: Option<i64> = None;
        let mut total: Option<i64> = None;
        let mut check_cmd: Option<String> = None;
        let mut source: Option<PathBuf> = None;
        let mut dest: Option<PathBuf> = None;
        let mut into = String::new();
        let mut source_arm = String::new();
        let mut mode = "full".to_string();

        let mut i = start_idx;
        while i < args.len() {
            match args[i].as_str() {
                "--root" if i + 1 < args.len() => { root = PathBuf::from(&args[i + 1]); i += 2; }
                "--force" => { force = true; i += 1; }
                "--json" => { as_json = true; i += 1; }
                "--role" if i + 1 < args.len() => { role = args[i + 1].clone(); i += 2; }
                "--format" if i + 1 < args.len() => { fmt = args[i + 1].clone(); i += 2; }
                "--problem" if i + 1 < args.len() => { problem = Some(args[i + 1].clone()); i += 2; }
                "--root-cause" if i + 1 < args.len() => { root_cause = Some(args[i + 1].clone()); i += 2; }
                "--what" if i + 1 < args.len() => { what = args[i + 1].clone(); i += 2; }
                "--domain" if i + 1 < args.len() => { domain = args[i + 1].clone(); i += 2; }
                "--benchmark" if i + 1 < args.len() => { benchmark = args[i + 1].clone(); i += 2; }
                "--policy" if i + 1 < args.len() => { policy = args[i + 1].clone(); i += 2; }
                "--round" if i + 1 < args.len() => { round_num = args[i + 1].parse().unwrap_or(1); i += 2; }
                "--sample" if i + 1 < args.len() => { sample = args[i + 1].clone(); i += 2; }
                "--split" if i + 1 < args.len() => { split = args[i + 1].clone(); i += 2; }
                "--proposal-id" | "--proposal" if i + 1 < args.len() => { proposal_id = Some(args[i + 1].clone()); i += 2; }
                "--accepted" => { accepted = true; i += 1; }
                "--no-accepted" => { accepted = false; i += 1; }
                "--passed" if i + 1 < args.len() => { passed = args[i + 1].parse().ok(); i += 2; }
                "--total" if i + 1 < args.len() => { total = args[i + 1].parse().ok(); i += 2; }
                "--check-cmd" if i + 1 < args.len() => { check_cmd = Some(args[i + 1].clone()); i += 2; }
                "--from" if i + 1 < args.len() => { source = Some(PathBuf::from(&args[i + 1])); i += 2; }
                "--to" if i + 1 < args.len() => { dest = Some(PathBuf::from(&args[i + 1])); i += 2; }
                "--into" if i + 1 < args.len() => { into = args[i + 1].clone(); i += 2; }
                "--source-arm" if i + 1 < args.len() => { source_arm = args[i + 1].clone(); i += 2; }
                "--mode" if i + 1 < args.len() => { mode = args[i + 1].clone(); i += 2; }
                "--files" => { i += 1; while i < args.len() && !args[i].starts_with("--") { files.push(args[i].clone()); i += 1; } }
                "--predicted" => { i += 1; while i < args.len() && !args[i].starts_with("--") { predicted.push(args[i].clone()); i += 1; } }
                "--fixed" => {
                    i += 1;
                    let v = fixed.get_or_insert_with(Vec::new);
                    while i < args.len() && !args[i].starts_with("--") { v.push(args[i].clone()); i += 1; }
                }
                "--missed" => {
                    i += 1;
                    let v = missed.get_or_insert_with(Vec::new);
                    while i < args.len() && !args[i].starts_with("--") { v.push(args[i].clone()); i += 1; }
                }
                other => { eprintln!("sim: unknown argument or missing value {other}"); return ExitCode::from(2); }
            }
        }

        let res: Result<(), String> = match cmd {
            "init" => init_store(&root, force).map(|v| {
                if as_json { println!("{}", serde_json::to_string_pretty(&v).expect("valid json")); }
                else { println!("sim init: {} ({})", v["path"].as_str().unwrap_or(""), if v["created"].as_bool().unwrap_or(false) { "created" } else { "exists" }); }
            }),
            "read" => {
                let resolved = dmb_core::paths::real_path(&root);
                load_or_empty_value(&resolved).and_then(|(data, sha)| {
                    stamp_read_receipt(&resolved, &sha, &role)?;
                    match fmt.as_str() {
                        "json" => println!("{}", serde_json::to_string_pretty(&data).expect("valid json")),
                        "markdown" => print!("{}", render_sim_markdown(&data)),
                        _ => println!("{}", render_sim_prompt(&data, &role)),
                    }
                    Ok(())
                })
            }
            "propose" => stage_proposal(
                &root, problem.as_deref(), root_cause.as_deref(), &what,
                &split_csv_vec(&files), &split_csv_vec(&predicted),
                &domain, &benchmark, &policy, round_num, &sample, &split, proposal_id.as_deref(),
            ).map(|v| {
                if as_json { println!("{}", serde_json::to_string_pretty(&v).expect("valid json")); }
                else { println!("sim propose: {} ({}, {} predicted)", v["proposal_id"].as_str().unwrap_or(""), v["problem_id"].as_str().unwrap_or("new problem"), v["predicted"].as_array().map_or(0, |a| a.len())); }
            }),
            "record" => record_outcome(
                &root, proposal_id.as_deref(), accepted,
                fixed.map(|v| split_csv_vec(&v)), missed.map(|v| split_csv_vec(&v)),
                passed, total, check_cmd.as_deref(),
            ).map(|v| {
                if as_json { println!("{}", serde_json::to_string_pretty(&v).expect("valid json")); }
                else { println!("sim record: {} {}", v["proposal_id"].as_str().unwrap_or(""), if v["accepted"].as_bool().unwrap_or(false) { format!("-> {}", v["problem_id"].as_str().unwrap_or("")) } else { "rejected; SIM unchanged".to_string() }); }
            }),
            "transfer" => {
                let Some(src) = source else {
                    eprintln!("error: sim transfer requires --from <source sim.json>");
                    return ExitCode::from(2);
                };
                let dst = dest.unwrap_or_else(|| dmb_core::paths::real_path(&root).join(SIM_REL));
                transfer_store(&src, &dst, &into, &domain, &benchmark, &policy, &source_arm, &mode).map(|v| {
                    if as_json { println!("{}", serde_json::to_string_pretty(&v).expect("valid json")); }
                    else { println!("sim transfer ({}): {} ({} problems)", v["mode"].as_str().unwrap_or(""), v["dest"].as_str().unwrap_or(""), v["problems"].as_u64().unwrap_or(0)); }
                })
            }
            "status" => store_status(&root).map(|v| {
                if as_json { println!("{}", serde_json::to_string_pretty(&v).expect("valid json")); }
                else { println!("sim status: exists={} enforced={} problems={} attempts={}", v["exists"], v["enforced"], v["problems"], v["attempts"]); }
            }),
            _ => Ok(()),
        };
        return match res {
            Ok(()) => ExitCode::SUCCESS,
            Err(e) => {
                eprintln!("error: {e}");
                ExitCode::from(2)
            }
        };
    }

    let mut root = PathBuf::from(".");
    let (mut staged, mut advisory, mut as_json) = (false, false, false);
    let mut base: Option<String> = None;
    let mut files: Option<Vec<String>> = None;
    let mut i = start_idx;
    while i < args.len() {
        match args[i].as_str() {
            "check" => i += 1,
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--base" if i + 1 < args.len() => {
                base = Some(args[i + 1].clone());
                i += 2;
            }
            "--staged" => {
                staged = true;
                i += 1;
            }
            "--advisory" => {
                advisory = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            "--files" => {
                i += 1;
                let list = files.get_or_insert_with(Vec::new);
                while i < args.len() && !args[i].starts_with("--") {
                    list.extend(args[i].split(',').map(str::trim).filter(|s| !s.is_empty()).map(String::from));
                    i += 1;
                }
            }
            other => {
                eprintln!("dmb-gate sim: unknown argument {:?}", other);
                return ExitCode::from(2);
            }
        }
    }
    let root = dmb_core::paths::real_path(&root);
    let res = check(&root, files.as_deref(), staged, base.as_deref());
    let (p0, p1, p2) = (res.count("P0"), res.count("P1"), res.count("P2"));
    if as_json {
        let items: Vec<String> = res.findings.iter().map(|f| format!(
            "{{\"severity\":{},\"rule\":{},\"file\":{},\"line\":{},\"message\":{},\"fix\":{}}}",
            json_escape(f.severity), json_escape(f.rule), json_escape(&f.file), f.line, json_escape(&f.message), json_escape(f.fix)
        )).collect();
        let harness: Vec<String> = res.harness_files_changed.iter().map(|h| json_escape(h)).collect();
        println!(
            "{{\"ok\":{},\"engine\":\"rust-parallel\",\"enforced\":{},\"sim_file\":{},\"harness_files_changed\":[{}],\"counts\":{{\"P0\":{},\"P1\":{},\"P2\":{}}},\"findings\":[{}]}}",
            res.ok(), res.enforced, json_escape(SIM_REL), harness.join(","), p0, p1, p2, items.join(",")
        );
    } else {
        println!(
            "dmb-gate sim [{}]: enforced={} harness_files={} P0:{} P1:{} P2:{}",
            if res.ok() { "OK" } else { "BLOCKED" }, res.enforced, res.harness_files_changed.len(), p0, p1, p2
        );
        for f in &res.findings {
            println!("  {}:{} [{}:{}] {} -> {}", f.file, f.line, f.severity, f.rule, f.message, f.fix);
        }
    }
    if res.ok() || advisory {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

#[cfg(test)]
mod tests {
    #[test]
    fn autonomy_flags_sim_rejects_invalid_before_init() {
        let repo = dmb_gate_base::testing::TestRepo::new("sim-flags");
        let root = repo.0.to_string_lossy().into_owned();
        let args = |v: &[&str]| v.iter().map(|s| s.to_string()).collect::<Vec<_>>();
        assert_eq!(super::run(&args(&["init", "--root", &root, "--bogus"])), std::process::ExitCode::from(2));
        assert!(!repo.0.join(".deepmodebot").exists());
        assert_eq!(super::run(&args(&["record", "--root", "--json"])), std::process::ExitCode::from(2));
        assert_eq!(super::run(&args(&["--help"])), std::process::ExitCode::SUCCESS);
    }

    use super::*;

    fn obj(src: &str) -> Value {
        serde_json::from_str(src).expect("valid test JSON")
    }

    fn sealed(mut att: Value) -> Value {
        let sha = proposal_digest(&att);
        att["proposal_sha256"] = Value::String(sha);
        att
    }

    fn store_with(atts: Vec<Value>) -> Value {
        serde_json::json!({
            "next_id": 2,
            "aliases": {},
            "problems": [{"id": "P1", "name": "completion without evidence", "opened_round": 1, "attempts": atts}],
        })
    }

    #[test]
    fn proposal_digest_matches_python_sim_py() {
        let att = obj(r#"{"cause_key":"  Premature  Completion ","round":3,"sample":" s2 ","domain":"coding","benchmark":"tb4",
            "policy":"gemini","what":"Gate  completion\n on evidence.","files":["./b.md","a\\x.py","b.md"],"predicted":["t2","t1","t1"]}"#);
        assert_eq!(proposal_digest(&att), "a3dedd7a14c6858ada865b5d27bf812474af97d677dfe5f5cff2bd3f30c11d02");
        let att2 = obj(r#"{"round":3,"sample":" s2 ","domain":"coding","benchmark":null,"policy":"gemini",
            "what":"Gate  completion\n on evidence.","files":["./b.md","a\\x.py","b.md"],"predicted":["t2","t1","t1"]}"#);
        assert_eq!(proposal_digest(&att2), "2da420bda35514955d99baa80dca6edd4648b0be6f2670e69481b3c899447e52");
    }

    #[test]
    fn json_parser_handles_escapes_numbers_and_rejects_garbage() {
        let v = obj(r#"{"a":[1,-2.5e1,true,null],"s":"x\"\u00e9\ud83d\ude00\n"}"#);
        assert_eq!(v.get("a"), Some(&serde_json::json!([1, -25.0, true, null])));
        assert_eq!(v.get("s"), Some(&Value::String("x\"é😀\n".into())));
        assert!(serde_json::from_str::<Value>("{\"a\":1,}").is_err());
        assert!(serde_json::from_str::<Value>("[1] 2").is_err());
        assert_ne!(obj("{\"n\":5}"), obj("{\"n\":5.0}"));
        assert_eq!(obj("{\"a\":1,\"b\":2}"), obj("{\"b\":2,\"a\":1}"));
    }

    #[test]
    fn problem_ids_accept_legacy_numeric_and_content_addressed_hex() {
        assert_eq!(is_problem_id("P76"), Some(76));
        assert_eq!(is_problem_id("P-0a1b2c3d"), Some(0));
        for bad in ["P0", "P01", "P-0A1B2C3D", "P-0a1b2c3", "P-0a1b2c3d4", "P-", "Q1", "P"] {
            assert_eq!(is_problem_id(bad), None, "{bad}");
        }
        let mut store = store_with(vec![]);
        store["problems"][0]["id"] = Value::String("P-0a1b2c3d".into());
        store["next_id"] = serde_json::json!(1);
        assert!(!validate_store(&store).iter().any(|f| f.message.contains("invalid or duplicate id") || f.message.contains("next_id")));
    }

    #[test]
    fn harness_and_test_paths_match_sim_py() {
        assert!(is_harness_file("AGENTS.md", &[], &[]));
        assert!(is_harness_file("sub/.omp/skills/x/SKILL.md", &[], &[]));
        assert!(is_harness_file(".deepmodebot/policy.xml", &[], &[]));
        assert!(!is_harness_file(".deepmodebot/sim.json", &[], &[]));
        assert!(!is_harness_file("app.py", &[], &[]));
        let inc = vec!["plugins/*/skills/*".to_string()];
        assert!(is_harness_file("plugins/p/skills/s/references/x.md", &inc, &[]));
        assert!(!is_harness_file("plugins/p/skills/s/assets/test_x.py", &inc, &[]));
        assert!(!is_harness_file("plugins/p/skills/s/tests/x.py", &inc, &[]));
        assert!(!is_harness_file("AGENTS.md", &[], &["agents.md".to_string()]));
        assert!(is_test_path("src/a.spec.ts") && is_test_path("test_a.py") && !is_test_path("test_") && !is_test_path("contest.py"));
        assert!(fnmatch("gates/completion.py", "gates/*") && fnmatch("a/b/c", "a*c") && fnmatch("x1", "x[0-9]") && !fnmatch("x", "x?"));
    }

    #[test]
    fn validation_and_history_catch_tampering() {
        let att = r#"{"round":1,"sample":"s1","accepted":true,"backfilled":false,"what":"Gate completion on executed evidence.",
            "files":["AGENTS.md"],"predicted":["t1"],"fixed":["t1"],"missed":[],"passed":1,"total":1,"domain":"coding",
            "benchmark":"","policy":"m","split":"evolve","cause_key":"completion without evidence","proposal_sha256":"SHA"}"#;
        let a = sealed(obj(att));
        let store = store_with;
        let good = store(vec![a.clone()]);
        assert!(validate_store(&good).is_empty(), "{:?}", validate_store(&good));

        let mut forged = a.clone();
        let mut leaked = a.clone();
        forged["predicted"] = serde_json::json!([]);
        leaked["split"] = Value::String("held_out".into());
        let rules = |s: &Value| validate_store(s).iter().map(|f| f.rule).collect::<Vec<_>>();
        assert!(rules(&store(vec![forged.clone()])).contains(&"sim-proposal-digest-invalid"));
        assert!(rules(&store(vec![leaked])).contains(&"sim-holdout-leakage"));

        let (hist, added) = compare_with_base(&good, &store(vec![a.clone(), forged.clone()]));
        assert!(hist.is_empty() && added == vec![forged.clone()]);
        let (hist, _) = compare_with_base(&good, &store(vec![forged]));
        assert!(hist.iter().any(|f| f.rule == "sim-history-tamper"));
    }

    #[test]
    fn write_subcommands_init_read_propose_record_transfer_status_roundtrip() {
        let repo = dmb_gate_base::testing::TestRepo::new("sim-write");
        let root = &repo.0;
        let init = init_store(root, false).unwrap();
        assert_eq!(init["created"], true);

        let st0 = store_status(root).unwrap();
        assert_eq!(st0["exists"], true);
        assert_eq!(st0["problems"], 0);

        // Stage first proposal & record outcome
        let prop = stage_proposal(
            root,
            None,
            Some("premature completion without evidence"),
            "Require executed evidence before completion in AGENTS.md.",
            &["AGENTS.md".into()],
            &["t1".into(), "t2".into()],
            "coding",
            "tb4",
            "gemini",
            1,
            "s1",
            "evolve",
            None,
        )
        .unwrap();
        let rec = record_outcome(
            root,
            prop["proposal_id"].as_str(),
            true,
            Some(vec!["t1".into()]),
            Some(vec!["t2".into()]),
            Some(1),
            Some(2),
            None,
        )
        .unwrap();
        let expected_pid = hashed_problem_id("premature completion without evidence");
        assert_eq!(rec["problem_id"], expected_pid.as_str());
        assert!(expected_pid.starts_with("P-") && expected_pid.len() == 10);
        assert!(root.join(SHARDS_REL).join(format!("{}.json", prop["proposal_id"].as_str().unwrap())).is_file());
        let stored: Value = serde_json::from_str(&fs::read_to_string(root.join(SIM_REL)).unwrap()).unwrap();
        assert_eq!(stored["problems"].as_array().unwrap().len(), 0, "record must not mutate sim.json");
        let st1 = store_status(root).unwrap();
        assert_eq!((st1["problems"].as_u64(), st1["attempts"].as_u64()), (Some(1), Some(1)));
        assert_eq!(st1["read_receipt_fresh"], true);
        assert_eq!(rec["updated_sim"], true);

        // Validate store via existing native checker
        let chk = check(root, Some(&["AGENTS.md".into()]), false, None);
        assert!(chk.ok(), "recorded store should validate cleanly: {:?}", chk.findings);

        // Transfer in problem-only mode
        let dest = root.join("transferred.json");
        let tr = transfer_store(
            &root.join(SIM_REL),
            &dest,
            "arm-b",
            "coding",
            "tb5",
            "claude",
            "arm-a",
            "problem-only",
        )
        .unwrap();
        assert_eq!(tr["problems"], 1);
        let tr_raw = fs::read_to_string(&dest).unwrap();
        let tr_json = obj(&tr_raw);
        assert!(validate_store(&tr_json).is_empty(), "{:?}", validate_store(&tr_json));

        // Non-evolve split must be rejected
        assert!(stage_proposal(
            root, Some("P1"), None, "Attempt using held-out benchmark split.",
            &["AGENTS.md".into()], &[], "coding", "tb4", "gemini", 2, "s1", "held_out", None,
        ).is_err());
    }

    #[test]
    fn rejects_new_backfilled_attempts_wildcard_files_and_traversal_proposal_ids() {
        let mk_att = |files: &str, backfilled: bool| {
            let raw = format!(
                r#"{{"round":1,"sample":"s1","accepted":true,"backfilled":{backfilled},"what":"Gate completion on executed evidence.",
                "files":{files},"predicted":["t1"],"fixed":["t1"],"missed":[],"passed":1,"total":1,"domain":"coding",
                "benchmark":"","policy":"m","split":"evolve","cause_key":"completion without evidence","proposal_sha256":"SHA"}}"#
            );
            sealed(obj(&raw))
        };
        let store = store_with;

        // Already-committed backfilled attempt is preserved, but adding a NEW backfilled attempt is forbidden.
        let old_backfilled = mk_att(r#"["AGENTS.md"]"#, true);
        let new_backfilled = mk_att(r#"["CLAUDE.md"]"#, true);
        let base = store(vec![old_backfilled.clone()]);
        let cur = store(vec![old_backfilled, new_backfilled]);
        let (hist, added) = compare_with_base(&base, &cur);
        assert!(
            hist.iter().any(|f| f.severity == "P0" && f.rule == "sim-history-tamper" && f.message.contains("backfilled")),
            "expected P0 tamper finding for new backfilled attempt, got {hist:?}"
        );
        assert!(added.is_empty(), "new backfilled attempt must not count toward harness coverage");

        // Wildcard-only files entries must be rejected in validate_store.
        for bad_files in [r#"["*"]"#, r#"["**"]"#, r#"["./*"]"#, r#"["**/*"]"#] {
            let bad_store = store(vec![mk_att(bad_files, false)]);
            let findings = validate_store(&bad_store);
            assert!(
                findings.iter().any(|f| f.rule == "sim-schema-invalid" && f.message.contains("wildcard-only")),
                "expected wildcard-only rejection for {bad_files}, got {findings:?}"
            );
        }

        // Wildcard-only files and path-traversal proposal_id must be rejected in stage_proposal / record_outcome.
        let repo = dmb_gate_base::testing::TestRepo::new("sim-sec");
        init_store(&repo.0, false).unwrap();
        for bad_file in ["*", "**", "./*"] {
            let err = stage_proposal(
                &repo.0, None, Some("wildcard file test cause"), "Attempt wildcard harness file bypass.",
                &[bad_file.into()], &[], "coding", "tb4", "gemini", 1, "s1", "evolve", None,
            ).unwrap_err();
            assert!(err.contains("wildcard-only"), "unexpected error for {bad_file}: {err}");
        }
        for bad_pid in ["../escape", "sub/id", r"sub\id", "a..b"] {
            assert!(
                stage_proposal(
                    &repo.0, None, Some("proposal traversal cause"), "Attempt proposal path traversal.",
                    &["AGENTS.md".into()], &[], "coding", "tb4", "gemini", 1, "s1", "evolve", Some(bad_pid),
                ).is_err(),
                "stage_proposal must reject traversal proposal_id {bad_pid:?}"
            );
            let err = record_outcome(&repo.0, Some(bad_pid), false, None, None, None, None, None).unwrap_err();
            assert!(err.contains("invalid proposal id"), "record_outcome must reject {bad_pid:?}, got {err}");
        }
    }

    #[test]
    fn policy_config_strips_xml_comments_and_changed_files_uses_git_z() {
        let repo = dmb_gate_base::testing::TestRepo::new("sim-xml-gitz");
        fs::create_dir_all(repo.0.join(".deepmodebot")).unwrap();
        fs::write(
            repo.0.join(".deepmodebot/policy.xml"),
            "<policy>\n  <!-- <sim required=\"true\" paths=\"src/**\"/> -->\n</policy>\n",
        )
        .unwrap();
        let cfg = policy_config(&repo.0);
        assert!(!cfg.required, "commented <sim> tag must not enable sim enforcement");

        assert!(git(&repo.0, &["init", "-q"]).is_some());
        fs::write(repo.0.join("café.rs"), "pub fn x() {}\n").unwrap();
        let files = changed_files(&repo.0, false, None);
        assert!(
            files.iter().any(|f| f == "café.rs"),
            "expected non-ASCII file via git -z, got {files:?}"
        );
    }

    #[test]
    fn parallel_branches_recording_different_problems_merge_without_conflict() {
        let repo = dmb_gate_base::testing::TestRepo::new("sim-merge");
        let root = &repo.0;
        let run = |args: &[&str]| {
            let out = new_command("git")
                .arg("-C")
                .arg(root)
                .args(["-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"])
                .args(args)
                .output()
                .unwrap();
            assert!(out.status.success(), "git {args:?}: {}", String::from_utf8_lossy(&out.stderr));
        };
        run(&["init", "-q", "-b", "main"]);
        fs::write(root.join("AGENTS.md"), "base\n").unwrap();
        init_store(root, false).unwrap();
        run(&["add", "-A"]);
        run(&["commit", "-q", "-m", "base"]);
        let record = |cause: &str, id: &str| {
            let prop = stage_proposal(
                root, None, Some(cause), "Tighten harness guidance for this cause.",
                &["AGENTS.md".into()], &[], "coding", "tb4", "m", 1, "s1", "evolve", Some(id),
            )
            .unwrap();
            record_outcome(root, prop["proposal_id"].as_str(), true, None, None, Some(1), Some(1), None).unwrap();
        };
        for (branch, cause, id) in [("a", "alpha harness cause", "pa"), ("b", "beta harness cause", "pb")] {
            run(&["checkout", "-q", "-b", branch, "main"]);
            record(cause, id);
            run(&["add", "-A"]);
            run(&["commit", "-q", "-m", branch]);
        }
        run(&["checkout", "-q", "a"]);
        run(&["merge", "-q", "--no-edit", "b"]);

        let merged = load_merged_store(root).unwrap().unwrap().value;
        assert_eq!(merged["problems"].as_array().unwrap().len(), 2);
        let on_b = git_merged_store(root, StoreSource::Commit("b")).unwrap().unwrap().value;
        assert_eq!(on_b["problems"].as_array().unwrap().len(), 1);
        let on_main = git_merged_store(root, StoreSource::Commit("main")).unwrap().unwrap().value;
        assert_eq!(on_main["problems"].as_array().unwrap().len(), 0);
        let chk = check(root, Some(&["AGENTS.md".into()]), false, Some("main"));
        assert!(chk.ok(), "merged shards must pass against main: {:?}", chk.findings);
        assert_eq!(chk.harness_files_changed, vec!["AGENTS.md".to_string()]);
        let shards = fs::read_dir(root.join(SHARDS_REL)).unwrap().count();
        assert_eq!(shards, 2);
    }

    #[test]
    fn shard_store_changes_read_receipt_digest_and_rejects_malformed_shards() {
        let repo = dmb_gate_base::testing::TestRepo::new("sim-shard-sha");
        let root = &repo.0;
        init_store(root, false).unwrap();
        let before = load_merged_store(root).unwrap().unwrap().sha;
        let dir = root.join(SHARDS_REL);
        fs::create_dir_all(&dir).unwrap();
        fs::write(dir.join("bad.json"), "{\"problem_id\":\"P-00000000\"}").unwrap();
        let (message, _) = load_merged_store(root).err().expect("malformed shard must be rejected");
        assert!(message.contains("bad.json"), "{message}");
        fs::write(
            dir.join("ok.json"),
            r#"{"schema_version":1,"proposal_id":"ok","problem_id":"P-00000000","name":"some root cause","opened_round":1,"attempt":{"round":1}}"#,
        )
        .unwrap();
        fs::remove_file(dir.join("bad.json")).unwrap();
        let after = load_merged_store(root).unwrap().unwrap();
        assert_ne!(before, after.sha);
        assert_eq!(after.value["problems"][0]["id"], "P-00000000");
    }
}
