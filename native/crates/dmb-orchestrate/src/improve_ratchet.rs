use dmb_core::paths::{atomic_write_text, real_path};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeMap, HashSet};
use std::fs;
use std::path::Path;

pub const RATCHET_REL: &str = ".deepmodebot/ratchet.json";
const MAX_SNAPSHOT_FILE_BYTES: u64 = 4 * 1024 * 1024;

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct RatchetMetrics {
    pub schema_version: u32,
    pub code_lines: usize,
    pub test_lines: usize,
    pub functions: usize,
    pub high_cc_mass_pct: f64,
    pub mass_cc: f64,
    pub trivial_wrappers: usize,
    pub skill_md_bytes: u64,
}

#[derive(Debug, Clone, PartialEq)]
pub struct RatchetVerdict {
    pub passed: bool,
    pub improved: bool,
    pub summary: String,
    pub reason: Option<String>,
}

fn round2(val: f64) -> f64 {
    (val * 100.0).round() / 100.0
}

fn is_symlink(path: &Path) -> bool {
    fs::symlink_metadata(path)
        .map(|m| m.file_type().is_symlink())
        .unwrap_or(false)
}

fn skill_dir_md_bytes(dir: &Path) -> u64 {
    if is_symlink(dir) || !dir.is_dir() {
        return 0;
    }
    let mut total = 0u64;
    let mut stack = vec![dir.to_path_buf()];
    while let Some(cur) = stack.pop() {
        let Ok(entries) = fs::read_dir(&cur) else { continue };
        for entry in entries.flatten() {
            let p = entry.path();
            if is_symlink(&p) {
                continue;
            }
            if p.is_dir() {
                stack.push(p);
            } else if p.extension().and_then(|e| e.to_str()) == Some("md") {
                total += fs::metadata(&p).map(|m| m.len()).unwrap_or(0);
            }
        }
    }
    total
}

pub fn measure_repo_metrics(root: &Path) -> RatchetMetrics {
    let report = dmb_gate::code_quality::analyze_root(root, &[], false);
    let skill_bytes = ["plugins", ".omp", ".agents"]
        .iter()
        .map(|rel| skill_dir_md_bytes(&root.join(rel)))
        .sum();
    RatchetMetrics {
        schema_version: 1,
        code_lines: report.overview.lines,
        test_lines: report.overview.test_lines,
        functions: report.overview.functions,
        high_cc_mass_pct: round2(report.erosion.high_cc_mass_pct),
        mass_cc: round2(report.erosion.mass_cc),
        trivial_wrappers: report.erosion.trivial_wrappers_count,
        skill_md_bytes: skill_bytes,
    }
}

pub fn load_ratchet_floor(root: &Path) -> Result<Option<RatchetMetrics>, String> {
    let path = root.join(RATCHET_REL);
    if !path.exists() && !is_symlink(&path) {
        return Ok(None);
    }
    if is_symlink(&path) {
        return Err(format!("refusing symlinked ratchet file: {}", path.display()));
    }
    let raw = fs::read_to_string(&path).map_err(|e| e.to_string())?;
    let parsed: RatchetMetrics = serde_json::from_str(&raw).map_err(|e| e.to_string())?;
    Ok(Some(parsed))
}

pub fn save_ratchet_floor(root: &Path, metrics: &RatchetMetrics) -> Result<(), String> {
    let resolved = real_path(root);
    let path = resolved.join(RATCHET_REL);
    if is_symlink(&path) {
        return Err(format!("refusing symlinked ratchet file: {}", path.display()));
    }
    if let Some(parent) = path.parent() {
        if is_symlink(parent) {
            return Err(format!("refusing symlinked .deepmodebot directory: {}", parent.display()));
        }
        fs::create_dir_all(parent).map_err(|e| e.to_string())?;
    }
    let body = format!("{}\n", serde_json::to_string_pretty(metrics).map_err(|e| e.to_string())?);
    atomic_write_text(&path, &body).map_err(|e| e.to_string())
}

pub fn tighten_ratchet_floor(root: &Path, candidate: &RatchetMetrics) -> Result<RatchetMetrics, String> {
    let next = match load_ratchet_floor(root)? {
        Some(prev) => RatchetMetrics {
            schema_version: 1,
            code_lines: prev.code_lines.min(candidate.code_lines),
            test_lines: prev.test_lines.max(candidate.test_lines),
            functions: candidate.functions,
            high_cc_mass_pct: round2(prev.high_cc_mass_pct.min(candidate.high_cc_mass_pct)),
            mass_cc: round2(prev.mass_cc.min(candidate.mass_cc)),
            trivial_wrappers: prev.trivial_wrappers.min(candidate.trivial_wrappers),
            skill_md_bytes: prev.skill_md_bytes.min(candidate.skill_md_bytes),
        },
        None => candidate.clone(),
    };
    save_ratchet_floor(root, &next)?;
    Ok(next)
}

pub fn evaluate_ratchet(
    before: &RatchetMetrics,
    after: &RatchetMetrics,
    strict_net_negative: bool,
) -> RatchetVerdict {
    let loc_delta = after.code_lines as isize - before.code_lines as isize;
    let test_delta = after.test_lines as isize - before.test_lines as isize;
    let cc_delta = round2(after.high_cc_mass_pct - before.high_cc_mass_pct);
    let mass_delta = round2(after.mass_cc - before.mass_cc);
    let real_cc_drop = after.mass_cc + 0.01 < before.mass_cc;
    let skill_delta = after.skill_md_bytes as i128 - before.skill_md_bytes as i128;
    let summary = format!(
        "code_sloc {} -> {} ({:+}), test_sloc {} -> {} ({:+}), mass_cc {:.2} -> {:.2} ({:+.2}), high_cc_pct {:.2} -> {:.2} ({:+.2}), wrappers {} -> {}, skill_bytes {} -> {}",
        before.code_lines, after.code_lines, loc_delta,
        before.test_lines, after.test_lines, test_delta,
        before.mass_cc, after.mass_cc, mass_delta,
        before.high_cc_mass_pct, after.high_cc_mass_pct, cc_delta,
        before.trivial_wrappers, after.trivial_wrappers,
        before.skill_md_bytes, after.skill_md_bytes
    );
    let improved = loc_delta < 0
        || real_cc_drop
        || skill_delta < 0
        || (test_delta > 0 && cc_delta <= 0.05 && after.trivial_wrappers <= before.trivial_wrappers);

    if after.trivial_wrappers > before.trivial_wrappers {
        return RatchetVerdict {
            passed: false,
            improved: false,
            summary,
            reason: Some("trivial wrapper count increased".to_string()),
        };
    }
    if cc_delta > 0.25 {
        return RatchetVerdict {
            passed: false,
            improved: false,
            summary,
            reason: Some(format!("high-CC mass regressed by +{cc_delta:.2}% (> 0.25% cap)")),
        };
    }
    if strict_net_negative && loc_delta > 0 && test_delta <= 0 && !real_cc_drop {
        return RatchetVerdict {
            passed: false,
            improved: false,
            summary,
            reason: Some(format!(
                "net code lines grew (+{loc_delta}) without adding tests or lowering total cyclomatic mass"
            )),
        };
    }
    RatchetVerdict { passed: true, improved, summary, reason: None }
}

pub fn capture_file_bytes(root: &Path, rel_paths: &[String]) -> BTreeMap<String, Vec<u8>> {
    let mut map = BTreeMap::new();
    for rel in rel_paths {
        let full = root.join(rel);
        if is_symlink(&full) || !full.is_file() {
            continue;
        }
        if fs::metadata(&full).map(|m| m.len()).unwrap_or(u64::MAX) <= MAX_SNAPSHOT_FILE_BYTES {
            if let Ok(bytes) = fs::read(&full) {
                map.insert(rel.clone(), bytes);
            }
        }
    }
    map
}

pub fn revert_changed_files(
    root: &Path,
    before: &BTreeMap<String, Vec<u8>>,
    changed: &[String],
    protected: &[String],
) -> Vec<String> {
    let mut reverted = Vec::new();
    for rel in changed {
        if rel == RATCHET_REL
            || rel.starts_with(".scratch/")
            || protected.iter().any(|p| p.eq_ignore_ascii_case(rel))
        {
            continue;
        }
        let full = root.join(rel);
        if is_symlink(&full) {
            continue;
        }
        match before.get(rel) {
            Some(bytes) => {
                if atomic_write_text_or_bytes(&full, bytes).is_ok() {
                    reverted.push(rel.clone());
                }
            }
            None if full.is_file() => {
                if fs::remove_file(&full).is_ok() {
                    reverted.push(rel.clone());
                }
            }
            None => {}
        }
    }
    reverted
}

fn atomic_write_text_or_bytes(path: &Path, bytes: &[u8]) -> Result<(), String> {
    dmb_core::paths::atomic_write_bytes(path, bytes).map_err(|e| e.to_string())
}

fn is_skipped(rel: &str, skip: &HashSet<String>) -> bool {
    let low = rel.to_ascii_lowercase();
    skip.iter().any(|s| low.starts_with(&s.to_ascii_lowercase()))
}

fn collect_quality_hotspots(
    report: &dmb_gate::code_quality::ScanReport,
    skip: &HashSet<String>,
) -> Vec<String> {
    let mut fns: Vec<_> = report
        .functions
        .iter()
        .filter(|f| (f.cyclomatic > 10 || f.cognitive > 15) && !is_skipped(&f.file, skip))
        .collect();
    fns.sort_by(|a, b| {
        b.cognitive
            .cmp(&a.cognitive)
            .then_with(|| b.cyclomatic.cmp(&a.cyclomatic))
            .then_with(|| b.lines.cmp(&a.lines))
    });
    let mut items: Vec<String> = fns
        .into_iter()
        .take(8)
        .map(|f| {
            format!(
                "[hotspot/cog:{}:cc:{}] {}:{} — fn {} ({} lines)",
                f.cognitive, f.cyclomatic, f.file, f.line, f.name, f.lines
            )
        })
        .collect();

    let mut files: Vec<_> = report
        .files
        .iter()
        .filter(|s| !s.is_test && s.lines >= 900 && !is_skipped(&s.file, skip))
        .collect();
    files.sort_by(|a, b| b.lines.cmp(&a.lines));
    items.extend(files.into_iter().take(5).map(|s| {
        format!(
            "[god-file/{}sloc] {} — {} fns, max_cog {}",
            s.lines, s.file, s.functions, s.cognitive_max
        )
    }));
    items
}

fn collect_perf_hotspots(
    root: &Path,
    files: &[dmb_gate::code_quality::FileSummary],
    skip: &HashSet<String>,
    cap: usize,
) -> Vec<String> {
    let mut out = Vec::new();
    for s in files.iter().filter(|s| !s.is_test && !is_skipped(&s.file, skip)) {
        let Ok(text) = fs::read_to_string(root.join(&s.file)) else { continue };
        let rem = cap.saturating_sub(out.len());
        out.extend(
            dmb_gate::perf::scan_text(&s.file, &text)
                .into_iter()
                .filter(|pf| pf.severity == "high")
                .take(rem)
                .map(|pf| format!("[perf/{}:{}] {}:{} — {}", pf.severity, pf.rule_id, pf.file, pf.line, pf.message)),
        );
        if out.len() >= cap {
            break;
        }
    }
    out
}

pub fn collect_deep_backlog(root: &Path, skip: &HashSet<String>) -> Vec<String> {
    let report = dmb_gate::code_quality::analyze_root(root, &[], false);
    let mut items = collect_quality_hotspots(&report, skip);
    let rem = 20usize.saturating_sub(items.len());
    if rem > 0 {
        items.extend(collect_perf_hotspots(root, &report.files, skip, rem));
    }
    items
}

pub fn record_cycle_memory(
    root: &Path,
    cycle: usize,
    accepted: bool,
    verdict: &RatchetVerdict,
    changed: &[String],
) {
    let files_preview: Vec<&str> = changed.iter().take(6).map(String::as_str).collect();
    let files_str = if files_preview.is_empty() { "none".to_string() } else { files_preview.join(", ") };
    let (key, kind, prio, tags, body) = if accepted {
        (
            format!("improve-cycle-{cycle}-accepted"),
            "ci_result",
            1,
            "improve,ratchet,accepted",
            format!("Improve cycle {cycle} accepted ({}) on [{files_str}].", verdict.summary),
        )
    } else {
        let why = verdict.reason.as_deref().unwrap_or("ratchet check failed");
        (
            format!("improve-cycle-{cycle}-dead-end"),
            "gotcha",
            2,
            "improve,ratchet,dead-end",
            format!("Dead-end in improve cycle {cycle} reverted ({why}; {}) on [{files_str}]. Do not repeat this bloat pattern.", verdict.summary),
        )
    };
    let _ = dmb_state::memory::put_memory(root, &key, kind, &body, prio, tags, "dmb-loop-improve", None);
}

pub fn recall_loop_memory_block(root: &Path, goal: &str, changed: &[String]) -> String {
    let mut terms = vec!["improve".to_string(), "ratchet".to_string()];
    if !goal.trim().is_empty() {
        terms.push(goal.chars().take(120).collect());
    }
    for rel in changed.iter().take(4) {
        terms.push(rel.clone());
    }
    let query = terms.join(" ");
    let Ok(payload) = dmb_state::memory::recall_memories(root, &query, "", 450, 6, false) else {
        return String::new();
    };
    if payload["items"].as_array().map_or(true, Vec::is_empty) {
        return String::new();
    }
    format!("{}\n\n", dmb_state::memory::format_xml(&payload))
}

fn problem_touches_focus(prob: &Value, focus_files: &[String]) -> bool {
    if focus_files.is_empty() {
        return false;
    }
    prob["attempts"].as_array().into_iter().flatten().any(|att| {
        att["files"].as_array().into_iter().flatten().filter_map(Value::as_str).any(|pat| {
            let p = dmb_gate::sim::norm_rel(pat);
            focus_files.iter().any(|f| {
                let nf = dmb_gate::sim::norm_rel(f);
                nf == p || dmb_gate::sim::fnmatch(&nf, &p)
            })
        })
    })
}

pub fn load_sim_store_for_prompt(root: &Path) -> Option<Value> {
    let base_path = root.join(dmb_gate::sim::SIM_REL);
    let shards_dir = root.join(".deepmodebot/sim/shards");
    if is_symlink(&base_path) || is_symlink(&shards_dir) {
        return None;
    }
    let mut data = if base_path.is_file() {
        fs::read_to_string(&base_path)
            .ok()
            .and_then(|s| serde_json::from_str::<Value>(&s).ok())?
    } else if shards_dir.is_dir() {
        json!({"schema_version": 1, "paper": "https://arxiv.org/abs/2611.18856", "next_id": 1, "carried_from": null, "aliases": {}, "problems": []})
    } else {
        return None;
    };
    merge_sim_shards(&mut data, &shards_dir);
    Some(data)
}

fn merge_sim_shards(data: &mut Value, shards_dir: &Path) {
    let Ok(entries) = fs::read_dir(shards_dir) else { return };
    let mut paths: Vec<_> = entries
        .flatten()
        .map(|e| e.path())
        .filter(|p| p.extension().and_then(|x| x.to_str()) == Some("json") && !is_symlink(p))
        .collect();
    paths.sort();
    for p in paths {
        let Some(shard) = fs::read_to_string(&p)
            .ok()
            .and_then(|s| serde_json::from_str::<Value>(&s).ok())
        else {
            continue;
        };
        apply_sim_shard(data, &shard);
    }
}

fn apply_sim_shard(data: &mut Value, shard: &Value) {
    let Some(pid) = shard.get("problem_id").and_then(Value::as_str) else { return };
    let Some(att) = shard.get("attempt").filter(|v| v.is_object()).cloned() else { return };
    let Some(probs) = data.get_mut("problems").and_then(Value::as_array_mut) else { return };
    if let Some(existing) = probs.iter_mut().find(|pr| pr["id"].as_str() == Some(pid)) {
        if let Some(arr) = existing.get_mut("attempts").and_then(Value::as_array_mut) {
            arr.push(att);
        }
    } else {
        probs.push(json!({
            "id": pid,
            "name": shard.get("name").and_then(Value::as_str).unwrap_or(""),
            "opened_round": shard.get("opened_round").and_then(Value::as_i64).unwrap_or(1),
            "attempts": [att],
        }));
    }
}

pub fn render_compact_sim_prompt(
    data: &Value,
    role: &str,
    focus_files: &[String],
    recent_limit: usize,
) -> String {
    let problems = data["problems"].as_array().cloned().unwrap_or_default();
    if problems.len() <= recent_limit {
        return dmb_gate::sim::render_sim_prompt(data, role);
    }
    let cutoff = problems.len().saturating_sub(recent_limit);
    let mut detailed = Vec::new();
    let mut digest_lines = Vec::new();
    for (idx, prob) in problems.iter().enumerate() {
        if idx >= cutoff || problem_touches_focus(prob, focus_files) {
            detailed.push(prob.clone());
        } else {
            let pid = prob["id"].as_str().unwrap_or("?");
            let name = prob["name"].as_str().unwrap_or("");
            let n_att = prob["attempts"].as_array().map_or(0, Vec::len);
            digest_lines.push(format!("- {pid}: {name} ({n_att} attempt(s))"));
        }
    }
    let mut slim = data.clone();
    slim["problems"] = json!(detailed);
    let mut rendered = dmb_gate::sim::render_sim_prompt(&slim, role);
    if !digest_lines.is_empty() {
        let summary_block = format!(
            "Earlier problems summary ({} archived; run `dmb sim read` for full history):\n{}\n</self-improvement-memory>",
            digest_lines.len(),
            digest_lines.join("\n")
        );
        if let Some(stripped) = rendered.strip_suffix("</self-improvement-memory>") {
            rendered = format!("{stripped}{summary_block}");
        }
    }
    rendered
}

pub fn resolve_loop_harness(raw: &str) -> Result<String, String> {
    let trimmed = raw.trim();
    if !trimmed.eq_ignore_ascii_case("auto") {
        return Ok(trimmed.to_string());
    }
    for candidate in ["claude", "codex", "agy", "omp"] {
        if dmb_core::process::which(candidate).is_some() {
            return Ok(candidate.to_string());
        }
    }
    Err("no supported harness binary found on PATH (checked claude, codex, agy, omp)".to_string())
}
