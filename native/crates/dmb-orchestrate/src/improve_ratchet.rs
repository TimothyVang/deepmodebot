use dmb_core::git::git;
use dmb_core::paths::{atomic_write_bytes, atomic_write_text, real_path};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::fs;
use std::path::Path;

pub const RATCHET_REL: &str = ".deepmodebot/ratchet.json";
const MAX_DIRTY_FILE_BYTES: u64 = 16 * 1024 * 1024;
const MAX_TOTAL_DIRTY_BYTES: usize = 32 * 1024 * 1024;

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

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
pub struct CycleBaseline {
    pub head_sha: Option<String>,
    pub metrics: Option<RatchetMetrics>,
    pub pre_untracked: BTreeSet<String>,
    #[serde(default)]
    pub pre_staged: BTreeSet<String>,
    #[serde(default)]
    pub pre_staged_blobs: BTreeMap<String, (String, String)>,
    pub pre_oversized: BTreeSet<String>,
    #[serde(default)]
    pub pre_dirty_hex: BTreeMap<String, Option<String>>,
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

fn norm_slash_lower(rel: &str) -> String {
    rel.replace('\\', "/").to_ascii_lowercase()
}

fn is_skipped(rel: &str, skip: &HashSet<String>) -> bool {
    let key = norm_slash_lower(rel);
    skip.iter().any(|s| key.starts_with(&norm_slash_lower(s)))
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
    let report = dmb_gate_quality::analyze_root(root, &[], false);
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
    let parsed: RatchetMetrics =
        serde_json::from_str(&raw).map_err(|e| format!("invalid {RATCHET_REL}: {e}"))?;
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
        Some(prev) => {
            let next_tests = if candidate.mass_cc <= prev.mass_cc + 15.0 {
                prev.test_lines.max(candidate.test_lines)
            } else {
                prev.test_lines
            };
            RatchetMetrics {
                schema_version: 1,
                code_lines: prev.code_lines.min(candidate.code_lines),
                test_lines: next_tests,
                functions: candidate.functions,
                high_cc_mass_pct: round2(prev.high_cc_mass_pct.min(candidate.high_cc_mass_pct)),
                mass_cc: round2(prev.mass_cc.min(candidate.mass_cc)),
                trivial_wrappers: prev.trivial_wrappers.min(candidate.trivial_wrappers),
                skill_md_bytes: prev.skill_md_bytes.min(candidate.skill_md_bytes),
            }
        }
        None => candidate.clone(),
    };
    save_ratchet_floor(root, &next)?;
    Ok(next)
}

fn check_floor_mass_and_loc(
    before: &RatchetMetrics,
    after: &RatchetMetrics,
    fl: &RatchetMetrics,
    strict_net_negative: bool,
) -> Option<String> {
    let test_credit = after.test_lines.saturating_sub(fl.test_lines);
    let allowed_mass = fl.mass_cc + (test_credit as f64) * 2.20 + 15.0;
    if after.mass_cc > before.mass_cc && after.mass_cc > allowed_mass {
        return Some(format!(
            "total cyclomatic mass ({:.2}) exceeds ratchet floor allowance ({allowed_mass:.2})",
            after.mass_cc
        ));
    }
    let untested_growth = after.code_lines > before.code_lines && after.test_lines <= before.test_lines;
    if strict_net_negative && untested_growth && after.code_lines > fl.code_lines {
        return Some(format!(
            "code lines ({}) exceed ratchet floor ({})",
            after.code_lines, fl.code_lines
        ));
    }
    None
}

fn check_floor_bounds(
    before: &RatchetMetrics,
    after: &RatchetMetrics,
    floor: Option<&RatchetMetrics>,
    strict_net_negative: bool,
) -> Option<String> {
    let fl = floor?;
    if after.trivial_wrappers > before.trivial_wrappers && after.trivial_wrappers > fl.trivial_wrappers {
        return Some(format!(
            "trivial wrappers ({}) exceed ratchet floor ({})",
            after.trivial_wrappers, fl.trivial_wrappers
        ));
    }
    if after.high_cc_mass_pct > before.high_cc_mass_pct && after.high_cc_mass_pct > fl.high_cc_mass_pct + 0.25 {
        return Some(format!(
            "high-CC mass share ({:.2}%) exceeds ratchet floor ({:.2}% + 0.25%)",
            after.high_cc_mass_pct, fl.high_cc_mass_pct
        ));
    }
    check_floor_mass_and_loc(before, after, fl, strict_net_negative)
}

pub fn evaluate_ratchet(
    before: &RatchetMetrics,
    after: &RatchetMetrics,
    floor: Option<&RatchetMetrics>,
    strict_net_negative: bool,
) -> RatchetVerdict {
    let loc_delta = after.code_lines as isize - before.code_lines as isize;
    let test_delta = after.test_lines as isize - before.test_lines as isize;
    let cc_delta = round2(after.high_cc_mass_pct - before.high_cc_mass_pct);
    let mass_delta = round2(after.mass_cc - before.mass_cc);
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
    let max_mass_growth = (loc_delta.max(0) as f64) * 2.20 + 15.0;
    let improved = (loc_delta < 0 && mass_delta <= 15.0)
        || mass_delta < -0.5
        || (skill_delta < 0 && mass_delta <= 15.0)
        || (test_delta > 0 && cc_delta <= 0.05 && mass_delta <= max_mass_growth && after.trivial_wrappers <= before.trivial_wrappers);

    let fail = |reason: String| RatchetVerdict { passed: false, improved: false, summary: summary.clone(), reason: Some(reason) };

    if after.trivial_wrappers > before.trivial_wrappers {
        return fail("trivial wrapper count increased".to_string());
    }
    if test_delta < 0 {
        return fail(format!("test lines decreased ({test_delta:+})"));
    }
    if cc_delta > 0.25 {
        return fail(format!("high-CC mass share regressed by +{cc_delta:.2}% (> 0.25% cap)"));
    }
    if mass_delta > max_mass_growth {
        return fail(format!(
            "cyclomatic mass grew disproportionately (+{mass_delta:.2} CC across {loc_delta:+} code lines; cap +{max_mass_growth:.2})"
        ));
    }
    if let Some(floor_err) = check_floor_bounds(before, after, floor, strict_net_negative) {
        return fail(floor_err);
    }
    if strict_net_negative && loc_delta > 0 {
        let well_tested_growth = test_delta * 2 >= loc_delta && mass_delta <= (loc_delta as f64) * 2.00;
        let major_cc_win = loc_delta <= 10 && mass_delta <= -3.0;
        if !(well_tested_growth || major_cc_win) {
            return fail(format!(
                "strict net-negative mode rejected +{loc_delta} code lines (test_delta {test_delta:+}, mass_cc {mass_delta:+.2})"
            ));
        }
    }
    RatchetVerdict { passed: true, improved, summary, reason: None }
}

fn git_nul_list(root: &Path, args: &[&str]) -> Vec<String> {
    let out = git(root, args);
    if out.code != 0 {
        return Vec::new();
    }
    out.stdout
        .split('\0')
        .filter(|s| !s.is_empty())
        .map(|s| s.replace('\\', "/"))
        .collect()
}

fn git_head_sha(root: &Path) -> Option<String> {
    let out = git(root, &["rev-parse", "--verify", "HEAD"]);
    (out.code == 0).then(|| out.stdout.trim().to_string()).filter(|s| !s.is_empty())
}

fn exact_path_exists(root: &Path, rel: &str) -> bool {
    let mut cur = root.to_path_buf();
    for comp in rel.split('/').filter(|s| !s.is_empty()) {
        let Ok(entries) = fs::read_dir(&cur) else { return false };
        if !entries.flatten().any(|e| e.file_name().to_str() == Some(comp)) {
            return false;
        }
        cur.push(comp);
    }
    cur.exists()
}

fn capture_staged_blobs(root: &Path, pre_staged: &BTreeSet<String>) -> BTreeMap<String, (String, String)> {
    if pre_staged.is_empty() {
        return BTreeMap::new();
    }
    let out = git(root, &["ls-files", "--stage", "-z"]);
    if out.code != 0 {
        return BTreeMap::new();
    }
    let mut blobs = BTreeMap::new();
    for entry in out.stdout.split('\0').filter(|s| !s.is_empty()) {
        let Some((meta, raw_path)) = entry.split_once('\t') else { continue };
        let rel = raw_path.replace('\\', "/");
        if !pre_staged.contains(&rel) {
            continue;
        }
        let mut parts = meta.split_whitespace();
        if let (Some(mode), Some(oid)) = (parts.next(), parts.next()) {
            blobs.insert(rel, (mode.to_string(), oid.to_string()));
        }
    }
    blobs
}

impl CycleBaseline {
    pub fn capture(root: &Path) -> Self {
        let head_sha = git_head_sha(root);
        let metrics = Some(measure_repo_metrics(root));
        let untracked: BTreeSet<String> =
            git_nul_list(root, &["ls-files", "--others", "--exclude-standard", "-z"])
                .into_iter()
                .collect();
        let pre_staged: BTreeSet<String> =
            git_nul_list(root, &["diff", "--cached", "--name-only", "--no-renames", "-z"])
                .into_iter()
                .collect();
        let pre_staged_blobs = capture_staged_blobs(root, &pre_staged);
        let mut dirty_candidates: BTreeSet<String> = untracked.clone();
        dirty_candidates.extend(git_nul_list(root, &["diff", "--name-only", "--no-renames", "-z", "HEAD"]));
        dirty_candidates.extend(pre_staged.iter().cloned());
        let mut pre_dirty_hex = BTreeMap::new();
        let mut pre_oversized = BTreeSet::new();
        let mut used_bytes = 0usize;
        for rel in dirty_candidates {
            if rel.starts_with(".scratch/") {
                continue;
            }
            let full = root.join(&rel);
            if is_symlink(&full) {
                pre_oversized.insert(rel);
                continue;
            }
            if !exact_path_exists(root, &rel) {
                pre_dirty_hex.insert(rel, None);
                continue;
            }
            let len = fs::metadata(&full).map(|m| m.len()).unwrap_or(u64::MAX);
            if len > MAX_DIRTY_FILE_BYTES || used_bytes.saturating_add(len as usize) > MAX_TOTAL_DIRTY_BYTES {
                pre_oversized.insert(rel);
                continue;
            }
            if let Ok(bytes) = fs::read(&full) {
                used_bytes += bytes.len();
                pre_dirty_hex.insert(rel, Some(hex::encode(bytes)));
            }
        }
        Self {
            head_sha,
            metrics,
            pre_untracked: untracked,
            pre_staged,
            pre_staged_blobs,
            pre_oversized,
            pre_dirty_hex,
        }
    }
}

fn is_revert_protected(rel: &str, protected: &[String]) -> bool {
    rel == RATCHET_REL
        || rel.starts_with(".scratch/")
        || protected.iter().any(|p| norm_slash_lower(rel) == norm_slash_lower(p) || norm_slash_lower(rel).starts_with(&format!("{}/", norm_slash_lower(p))))
}

fn prune_empty_parents(root: &Path, file_path: &Path) {
    let canon_root = real_path(root);
    let mut cur = file_path.parent();
    while let Some(dir) = cur {
        if real_path(dir) == canon_root || !dir.starts_with(root) {
            break;
        }
        if fs::remove_dir(dir).is_err() {
            break;
        }
        cur = dir.parent();
    }
}

fn write_exact_case_bytes(root: &Path, rel: &str, encoded: &str) -> Result<bool, String> {
    let full = root.join(rel);
    if is_symlink(&full) {
        return Ok(false);
    }
    let bytes = hex::decode(encoded).map_err(|e| e.to_string())?;
    if exact_path_exists(root, rel) && fs::read(&full).ok().as_deref() == Some(bytes.as_slice()) {
        return Ok(false);
    }
    if full.is_file() && !exact_path_exists(root, rel) {
        let _ = fs::remove_file(&full);
    }
    atomic_write_bytes(&full, &bytes).map_err(|e| e.to_string())?;
    Ok(true)
}

fn in_base_tree(root: &Path, ref_sha: &str, rel: &str) -> bool {
    git(root, &["cat-file", "-e", &format!("{ref_sha}:{rel}")]).code == 0
}

fn reset_index_entry(root: &Path, ref_sha: &str, rel: &str) {
    if in_base_tree(root, ref_sha, rel) {
        let _ = git(root, &["reset", "-q", ref_sha, "--", rel]);
    } else {
        let _ = git(root, &["rm", "-f", "--cached", "-q", "--", rel]);
    }
}

fn apply_saved_stage(
    root: &Path,
    rel: &str,
    has_file: bool,
    was_staged: bool,
    staged_blob: Option<&(String, String)>,
) {
    if !was_staged {
        return;
    }
    if !has_file {
        let _ = git(root, &["rm", "-f", "--cached", "-q", "--", rel]);
        return;
    }
    if let Some((mode, oid)) = staged_blob {
        let spec = format!("{mode},{oid},{rel}");
        if git(root, &["update-index", "--add", "--cacheinfo", &spec]).code == 0 {
            return;
        }
    }
    let _ = git(root, &["add", "-f", "--", rel]);
}

fn case_mismatched_tracked_paths(root: &Path) -> impl Iterator<Item = String> + '_ {
    git_nul_list(root, &["ls-files", "-z"])
        .into_iter()
        .filter(|rel| root.join(rel).is_file() && !exact_path_exists(root, rel))
}

fn collect_tracked_revert_set(
    root: &Path,
    ref_sha: &str,
    baseline: &CycleBaseline,
) -> BTreeSet<String> {
    let mut set: BTreeSet<String> =
        git_nul_list(root, &["diff", "--name-only", "--no-renames", "-z", ref_sha])
            .into_iter()
            .collect();
    set.extend(git_nul_list(root, &["diff", "--cached", "--name-only", "--no-renames", "-z"]));
    set.extend(baseline.pre_dirty_hex.keys().cloned());
    set.extend(case_mismatched_tracked_paths(root));
    set
}

fn remove_added_and_predeleted_paths(
    root: &Path,
    ref_sha: &str,
    tracked_set: &BTreeSet<String>,
    baseline: &CycleBaseline,
    protected: &[String],
    reverted: &mut Vec<String>,
) {
    for rel in tracked_set {
        if is_revert_protected(rel, protected) || baseline.pre_oversized.contains(rel) {
            continue;
        }
        if let Some(saved) = baseline.pre_dirty_hex.get(rel) {
            if saved.is_none() {
                reset_index_entry(root, ref_sha, rel);
                apply_saved_stage(root, rel, false, baseline.pre_staged.contains(rel), None);
                let full = root.join(rel);
                if !is_symlink(&full) && full.is_file() && fs::remove_file(&full).is_ok() {
                    prune_empty_parents(root, &full);
                    reverted.push(rel.clone());
                }
            }
            continue;
        }
        if in_base_tree(root, ref_sha, rel) {
            continue;
        }
        let _ = git(root, &["rm", "-f", "--cached", "-q", "--", rel]);
        let full = root.join(rel);
        if !is_symlink(&full) && full.is_file() && fs::remove_file(&full).is_ok() {
            prune_empty_parents(root, &full);
            reverted.push(rel.clone());
        }
    }
}

fn remove_new_untracked(
    root: &Path,
    baseline: &CycleBaseline,
    protected: &[String],
    reverted: &mut Vec<String>,
) {
    for rel in git_nul_list(root, &["ls-files", "--others", "--exclude-standard", "-z"]) {
        if is_revert_protected(&rel, protected)
            || baseline.pre_untracked.contains(&rel)
            || baseline.pre_oversized.contains(&rel)
            || baseline.pre_dirty_hex.get(&rel).is_some_and(Option::is_some)
        {
            continue;
        }
        let full = root.join(&rel);
        if !is_symlink(&full) && full.is_file() && fs::remove_file(&full).is_ok() {
            prune_empty_parents(root, &full);
            reverted.push(rel);
        }
    }
}

fn restore_present_paths(
    root: &Path,
    ref_sha: &str,
    tracked_set: &BTreeSet<String>,
    baseline: &CycleBaseline,
    protected: &[String],
    reverted: &mut Vec<String>,
) -> Result<(), String> {
    for rel in tracked_set {
        if is_revert_protected(rel, protected) || baseline.pre_oversized.contains(rel) {
            continue;
        }
        if let Some(saved) = baseline.pre_dirty_hex.get(rel) {
            let Some(encoded) = saved.as_deref() else { continue };
            reset_index_entry(root, ref_sha, rel);
            if write_exact_case_bytes(root, rel, encoded)? {
                reverted.push(rel.clone());
            }
            apply_saved_stage(
                root,
                rel,
                true,
                baseline.pre_staged.contains(rel),
                baseline.pre_staged_blobs.get(rel),
            );
        } else if in_base_tree(root, ref_sha, rel) {
            let full = root.join(rel);
            if full.is_file() && !exact_path_exists(root, rel) {
                let _ = fs::remove_file(&full);
            }
            if git(root, &["-c", "core.autocrlf=false", "checkout", "-q", ref_sha, "--", rel]).code == 0 {
                reverted.push(rel.clone());
            }
        }
    }
    Ok(())
}

pub fn revert_to_baseline(
    root: &Path,
    baseline: &CycleBaseline,
    protected: &[String],
) -> Result<Vec<String>, String> {
    if let Some(base_head) = baseline.head_sha.as_deref().filter(|&b| git_head_sha(root).as_deref().is_some_and(|c| c != b)) {
        let _ = git(root, &["reset", "--mixed", "-q", base_head]);
    }
    let ref_sha = baseline.head_sha.as_deref().unwrap_or("HEAD");
    let tracked_set = collect_tracked_revert_set(root, ref_sha, baseline);
    let mut reverted = Vec::new();
    remove_added_and_predeleted_paths(root, ref_sha, &tracked_set, baseline, protected, &mut reverted);
    remove_new_untracked(root, baseline, protected, &mut reverted);
    restore_present_paths(root, ref_sha, &tracked_set, baseline, protected, &mut reverted)?;
    Ok(reverted)
}

fn collect_quality_hotspots(
    report: &dmb_gate_quality::ScanReport,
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
    files: &[dmb_gate_quality::FileSummary],
    skip: &HashSet<String>,
    cap: usize,
) -> Vec<String> {
    let mut out = Vec::new();
    for s in files.iter().filter(|s| !s.is_test && !is_skipped(&s.file, skip)) {
        let Ok(text) = fs::read_to_string(root.join(&s.file)) else { continue };
        let rem = cap.saturating_sub(out.len());
        out.extend(
            dmb_gate_rules::perf::scan_text(&s.file, &text)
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
    let report = dmb_gate_quality::analyze_root(root, &[], false);
    let mut items = collect_quality_hotspots(&report, skip);
    let rem = 20usize.saturating_sub(items.len());
    if rem > 0 {
        items.extend(collect_perf_hotspots(root, &report.files, skip, rem));
    }
    items
}

pub fn record_cycle_memory(
    root: &Path,
    run_id: &str,
    cycle: usize,
    accepted: bool,
    verdict: &RatchetVerdict,
    changed: &[String],
) {
    if accepted && changed.is_empty() {
        return;
    }
    let files_preview: Vec<&str> = changed.iter().take(6).map(String::as_str).collect();
    let files_str = if files_preview.is_empty() { "none".to_string() } else { files_preview.join(", ") };
    let (key, kind, prio, ttl_hours, tags, body) = if accepted {
        (
            format!("improve-{run_id}-c{cycle}-accepted"),
            "ci_result",
            3,
            Some(24.0 * 14.0),
            "improve,ratchet,accepted",
            format!("Improve cycle {cycle} accepted ({}) on [{files_str}].", verdict.summary),
        )
    } else {
        let why = verdict.reason.as_deref().unwrap_or("ratchet check failed");
        (
            format!("improve-{run_id}-c{cycle}-dead-end"),
            "gotcha",
            1,
            Some(24.0 * 30.0),
            "improve,ratchet,dead-end",
            format!("Dead-end in improve cycle {cycle} reverted ({why}; {}) on [{files_str}]. Do not repeat this bloat pattern.", verdict.summary),
        )
    };
    let _ = dmb_state::memory::put_memory(root, &key, kind, &body, prio, tags, "dmb-loop-improve", ttl_hours);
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
    let Ok(mut payload) = dmb_state::memory::recall_memories(root, &query, "gotcha", 270, 4, false) else {
        return String::new();
    };
    let mut items = payload["items"].as_array().cloned().unwrap_or_default();
    let rem = 6usize.saturating_sub(items.len());
    if rem > 0 {
        if let Ok(wins) = dmb_state::memory::recall_memories(root, &query, "ci_result", 180, rem, false) {
            items.extend(wins["items"].as_array().cloned().unwrap_or_default());
        }
    }
    if items.is_empty() {
        return String::new();
    }
    payload["items"] = json!(items);
    payload["budget_tokens"] = json!(450);
    format!("{}\n\n", dmb_state::memory::format_xml(&payload))
}

fn sanitize_xml_text(raw: &str) -> String {
    raw.chars()
        .map(|c| match c {
            '\r' | '\n' => ' ',
            '<' => '(',
            '>' => ')',
            '&' => '+',
            other => other,
        })
        .collect::<String>()
        .split_whitespace()
        .collect::<Vec<_>>()
        .join(" ")
}

fn problem_touches_focus(prob: &Value, focus_files: &[String]) -> bool {
    if focus_files.is_empty() {
        return false;
    }
    prob["attempts"].as_array().into_iter().flatten().any(|att| {
        att["files"].as_array().into_iter().flatten().filter_map(Value::as_str).any(|pat| {
            let p = dmb_gate_rules::sim::norm_rel(pat);
            focus_files.iter().any(|f| {
                let nf = dmb_gate_rules::sim::norm_rel(f);
                nf == p || dmb_gate_rules::sim::fnmatch(&nf, &p)
            })
        })
    })
}

fn sanitize_json_xml_angles(val: &mut Value) {
    match val {
        Value::String(s) if s.contains('<') || s.contains('>') => {
            *s = s.replace('<', "(").replace('>', ")");
        }
        Value::Array(items) => {
            for item in items {
                sanitize_json_xml_angles(item);
            }
        }
        Value::Object(map) => {
            let entries: Vec<(String, Value)> = std::mem::take(map)
                .into_iter()
                .map(|(k, mut v)| {
                    sanitize_json_xml_angles(&mut v);
                    (k.replace('<', "(").replace('>', ")"), v)
                })
                .collect();
            map.extend(entries);
        }
        _ => {}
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
        let mut clean = data.clone();
        sanitize_json_xml_angles(&mut clean);
        return dmb_gate_rules::sim::render_sim_prompt(&clean, role);
    }
    let cutoff = problems.len().saturating_sub(recent_limit);
    let mut detailed = Vec::new();
    let mut digest_lines = Vec::new();
    for (idx, prob) in problems.iter().enumerate() {
        if idx >= cutoff || problem_touches_focus(prob, focus_files) {
            detailed.push(prob.clone());
        } else {
            let pid = sanitize_xml_text(prob["id"].as_str().unwrap_or("?"));
            let name = sanitize_xml_text(prob["name"].as_str().unwrap_or(""));
            let n_att = prob["attempts"].as_array().map_or(0, Vec::len);
            digest_lines.push(format!("- {pid}: {name} ({n_att} attempt(s))"));
        }
    }
    let mut slim = data.clone();
    slim["problems"] = json!(detailed);
    sanitize_json_xml_angles(&mut slim);
    let mut rendered = dmb_gate_rules::sim::render_sim_prompt(&slim, role);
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

pub fn resolve_loop_harness(raw: &str, dry_run: bool) -> Result<String, String> {
    let norm = raw.trim().to_ascii_lowercase();
    if norm.is_empty() {
        return Err("harness name cannot be empty; use auto, claude, codex, agy, or omp".to_string());
    }
    if norm != "auto" {
        return Ok(norm);
    }
    for candidate in ["claude", "codex", "agy", "omp"] {
        if dmb_core::process::which(candidate).is_some() {
            return Ok(candidate.to_string());
        }
    }
    if dry_run {
        return Ok("claude".to_string());
    }
    Err("no supported harness binary found on PATH (checked claude, codex, agy, omp)".to_string())
}
