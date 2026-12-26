use super::*;

fn iter_source_files(root: &Path, paths: &[String]) -> Vec<PathBuf> {
    let targets: Vec<PathBuf> = if paths.is_empty() {
        vec![root.to_path_buf()]
    } else {
        paths.iter().map(|p| root.join(p)).collect()
    };
    let mut found: Vec<PathBuf> = Vec::new();
    let mut seen: BTreeSet<PathBuf> = BTreeSet::new();

    for target in targets {
        if !target.exists() {
            continue;
        }
        if target.is_file() {
            let size = fs::metadata(&target).ok().map(|m| m.len());
            if is_analyzable_source_file(&target.to_string_lossy(), size) && seen.insert(target.clone()) {
                found.push(target);
            }
            continue;
        }
        let mut stack = vec![target];
        while let Some(dir) = stack.pop() {
            let Ok(entries) = fs::read_dir(&dir) else {
                continue;
            };
            let mut dirs = Vec::new();
            let mut files = Vec::new();
            for entry in entries.flatten() {
                let path = entry.path();
                let Ok(ft) = entry.file_type() else {
                    continue;
                };
                if ft.is_symlink() {
                    continue;
                }
                let name = entry.file_name();
                let name_s = name.to_string_lossy();
                if ft.is_dir() {
                    if !SKIP_DIRS.contains(&name_s.as_ref()) {
                        dirs.push(path);
                    }
                } else if ft.is_file() {
                    let size = entry.metadata().ok().map(|m| m.len());
                    if is_analyzable_source_file(&name_s, size) {
                        files.push(path);
                    }
                }
            }
            dirs.sort();
            files.sort();
            for fp in files {
                if seen.insert(fp.clone()) {
                    found.push(fp);
                }
            }
            for d in dirs.into_iter().rev() {
                stack.push(d);
            }
        }
    }
    found.sort();
    found
}

pub fn compute_erosion(functions: &[FunctionMetrics]) -> ErosionMetrics {
    let mut total_mass = 0.0f64;
    let mut high_cc_mass = 0.0f64;
    for fn_m in functions {
        let mass = (fn_m.cyclomatic as f64) * (fn_m.lines.max(1) as f64).sqrt();
        total_mass += mass;
        if fn_m.cyclomatic > HIGH_CC_THRESHOLD {
            high_cc_mass += mass;
        }
    }
    let high_cc_pct = if total_mass > 0.0 {
        high_cc_mass / total_mass
    } else {
        0.0
    };
    let mut cog_vals: Vec<usize> = functions
        .iter()
        .map(|f| f.cognitive)
        .filter(|&c| c > 0)
        .collect();
    cog_vals.sort_by(|a, b| b.cmp(a));
    let top20_share = if cog_vals.len() > 1 {
        let top_n = ((0.2 * cog_vals.len() as f64).ceil() as usize).max(1);
        let top_sum: usize = cog_vals.iter().take(top_n).sum();
        let all_sum: usize = cog_vals.iter().sum();
        if all_sum > 0 {
            (top_sum as f64) / (all_sum as f64)
        } else {
            0.0
        }
    } else {
        0.0
    };
    let wrappers: Vec<String> = functions
        .iter()
        .filter(|f| f.trivial_wrapper)
        .map(|f| format!("{} ({}:{})", f.name, f.file, f.line))
        .collect();
    let tiny_count = functions.iter().filter(|f| f.lines <= 3).count();
    let tiny_pct = if !functions.is_empty() {
        (tiny_count as f64) / (functions.len() as f64)
    } else {
        0.0
    };
    ErosionMetrics {
        mass_cc: round_2(total_mass),
        high_cc_mass_pct: round_1(high_cc_pct * 100.0),
        top20_cognitive_share_pct: round_1(top20_share * 100.0),
        trivial_wrappers_count: wrappers.len(),
        trivial_wrappers: wrappers.into_iter().take(10).collect(),
        tiny_functions_pct: round_1(tiny_pct * 100.0),
    }
}

fn summarize_metrics(
    functions: &[FunctionMetrics],
    metrics: &[&str],
) -> BTreeMap<String, MetricSummary> {
    let mut summary = BTreeMap::new();
    for &m in metrics {
        if functions.is_empty() {
            summary.insert(
                m.to_string(),
                MetricSummary {
                    total: if is_non_additive(m) { None } else { Some(0) },
                    avg: 0.0,
                    max: 0,
                    worst: None,
                },
            );
            continue;
        }
        let vals: Vec<u128> = functions.iter().map(|f| f.metric_value(m)).collect();
        let worst_fn = functions.iter().max_by(|a, b| {
            a.metric_value(m)
                .cmp(&b.metric_value(m))
                .then_with(|| a.cognitive.cmp(&b.cognitive))
                .then_with(|| a.lines.cmp(&b.lines))
                .then_with(|| a.key().cmp(&b.key()))
        });
        let total = if is_non_additive(m) {
            None
        } else {
            Some(
                vals.iter()
                    .fold(0u128, |acc, &v| acc.saturating_add(v))
                    .min(u64::MAX as u128) as u64,
            )
        };
        let (max_val, worst) = match worst_fn {
            Some(w) => (
                w.metric_value(m).min(u64::MAX as u128) as u64,
                Some(WorstLocation {
                    name: w.name.clone(),
                    file: w.file.clone(),
                    line: w.line,
                }),
            ),
            None => (0, None),
        };
        summary.insert(
            m.to_string(),
            MetricSummary {
                total,
                avg: safe_avg(&vals),
                max: max_val,
                worst,
            },
        );
    }
    summary
}

fn ast_cache_schema() -> &'static str {
    static SCHEMA: std::sync::OnceLock<String> = std::sync::OnceLock::new();
    SCHEMA.get_or_init(|| {
        let analyzer_hash = sha256_hex(concat!(include_str!("lib.rs"), include_str!("python.rs"), include_str!("brace.rs"), include_str!("repo.rs")).as_bytes());
        format!("deepmodebot.ast-cache.v1:{}:{}", dmb_core::VERSION, &analyzer_hash[..16])
    })
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub(crate) struct CachedAstEntry {
    pub(crate) sha256: String,
    pub(crate) is_test: bool,
    pub(crate) sloc: usize,
    summary: Option<FileSummary>,
    pub(crate) functions: Option<Vec<FunctionMetrics>>,
}

#[derive(Debug, Default, Serialize, Deserialize)]
pub(crate) struct AstCacheDisk<T = BTreeMap<String, CachedAstEntry>> {
    pub(crate) schema: String,
    pub(crate) checksum: String,
    pub(crate) entries: T,
}

fn ast_cache_file(resolved_root: &Path, paths: &[String]) -> Option<PathBuf> {
    if !paths.is_empty() || std::env::var("DMB_NO_AST_CACHE").ok().as_deref() == Some("1") {
        return None;
    }
    let rel = ".scratch/code-quality/ast-cache-v1.json";
    let file = resolved_root.join(rel);
    if !cache_location_safe(&file) || !resolved_root.join(".git").exists() {
        return None;
    }
    (dmb_git(resolved_root, &["check-ignore", "-q", "--", rel]).code == 0).then_some(file)
}

fn cache_location_safe(file: &Path) -> bool {
    let Some(dir) = file.parent() else { return false };
    let Some(scratch) = dir.parent() else { return false };
    let valid_or_absent = |path: &Path, is_dir: bool| match fs::symlink_metadata(path) {
        Ok(meta) => if is_dir { meta.is_dir() } else { meta.is_file() },
        Err(err) => err.kind() == std::io::ErrorKind::NotFound,
    };
    fs::symlink_metadata(scratch).is_ok_and(|meta| meta.is_dir())
        && valid_or_absent(dir, true)
        && valid_or_absent(file, false)
}

pub(crate) fn load_ast_cache(cache_path: Option<&Path>) -> BTreeMap<String, CachedAstEntry> {
    let Some(p) = cache_path else {
        return BTreeMap::new();
    };
    fs::read_to_string(p).ok().and_then(|text| {
        let disk: AstCacheDisk<&serde_json::value::RawValue> = serde_json::from_str(&text).ok()?;
        let entries = disk.entries.get();
        if disk.schema != ast_cache_schema() || disk.checksum != sha256_hex(entries.as_bytes()) {
            return None;
        }
        serde_json::from_str(entries).ok()
    }).unwrap_or_default()
}

fn update_ast_cache(
    cache_path: &Path,
    outcomes: &[Option<(String, CachedAstEntry, bool)>],
    previous_count: usize,
) {
    let valid = outcomes.iter().flatten();
    if !valid.clone().any(|(_, _, changed)| *changed) && valid.clone().count() == previous_count {
        return;
    }
    if !cache_location_safe(cache_path) {
        return;
    }
    let rows = valid.map(|(rel, entry, _)| (rel, entry)).collect::<BTreeMap<_, _>>();
    let Ok(entries) = serde_json::value::to_raw_value(&rows) else { return };
    let disk = AstCacheDisk {
        schema: ast_cache_schema().to_string(),
        checksum: sha256_hex(entries.get().as_bytes()),
        entries,
    };
    if let Ok(payload) = serde_json::to_vec(&disk) {
        let _ = dmb_core::paths::atomic_write_bytes(cache_path, &payload);
    }
}

fn build_file_summary(rel: String, is_test: bool, file_sloc: usize, fns: &[FunctionMetrics]) -> FileSummary {
    FileSummary {
        file: rel,
        is_test,
        lines: file_sloc,
        functions: fns.len(),
        cognitive_total: fns.iter().map(|f| f.cognitive).sum(),
        cognitive_max: fns.iter().map(|f| f.cognitive).max().unwrap_or(0),
        cyclomatic_total: fns.iter().map(|f| f.cyclomatic).sum(),
        cyclomatic_max: fns.iter().map(|f| f.cyclomatic).max().unwrap_or(0),
        nesting_max: fns.iter().map(|f| f.nesting).max().unwrap_or(0),
        npath_max: fns.iter().map(|f| f.npath).max().unwrap_or(0),
        exits_total: fns.iter().map(|f| f.exits).sum(),
        trivial_wrappers: fns.iter().filter(|f| f.trivial_wrapper).count(),
    }
}

fn analyze_one_source_file(
    resolved: &Path,
    fp: &Path,
    include_tests: bool,
    prior_cache: Option<&BTreeMap<String, CachedAstEntry>>,
) -> Option<(String, CachedAstEntry, bool)> {
    let rel = fp
        .strip_prefix(resolved)
        .unwrap_or(fp)
        .to_string_lossy()
        .replace('\\', "/");
    if is_skipped_artifact(&rel) {
        return None;
    }
    let is_test = is_test_path(&rel);
    let want_full = !is_test || include_tests;
    let text = read_capped_source_file(fp)?;
    let content_sha = prior_cache.map(|_| sha256_hex(text.as_bytes())).unwrap_or_default();
    if let Some(hit) = prior_cache.and_then(|cache| cache.get(&rel)) {
        if hit.sha256 == content_sha && hit.is_test == is_test
            && (!want_full || (hit.summary.is_some() && hit.functions.is_some()))
        {
            return Some((rel, hit.clone(), false));
        }
    }
    let ext = file_ext_lower(&rel);
    let raw_lines: Vec<&str> = text.lines().collect();
    let file_sloc = count_code_lines(&raw_lines, 1, raw_lines.len(), &ext);
    let (summary, functions) = if want_full {
        let fns = analyze_source(&rel, &text);
        let sum = build_file_summary(rel.clone(), is_test, file_sloc, &fns);
        (Some(sum), Some(fns))
    } else {
        (None, None)
    };
    Some((
        rel,
        CachedAstEntry {
            sha256: content_sha,
            is_test,
            sloc: file_sloc,
            summary,
            functions,
        },
        true,
    ))
}

pub fn analyze_root(root: &Path, paths: &[String], include_tests: bool) -> ScanReport {
    let resolved = real_path(root);
    let files = iter_source_files(&resolved, paths);
    let cache_path = ast_cache_file(&resolved, paths);
    let prior_cache = load_ast_cache(cache_path.as_deref());
    let active_cache = cache_path.as_ref().map(|_| &prior_cache);
    let outcomes = parallel_map(&files, |fp| {
        analyze_one_source_file(&resolved, fp, include_tests, active_cache)
    });

    if let Some(path) = cache_path {
        update_ast_cache(&path, &outcomes, prior_cache.len());
    }
    let mut prod_functions = Vec::new();
    let mut file_summaries = Vec::new();
    let mut prod_files = 0usize;
    let mut prod_lines = 0usize;
    let mut test_files = 0usize;
    let mut test_lines = 0usize;
    for (_, entry, _) in outcomes.into_iter().flatten() {
        if entry.is_test && !include_tests {
            test_files += 1;
            test_lines += entry.sloc;
        } else if let (Some(summary), Some(functions)) = (entry.summary, entry.functions) {
            prod_files += 1;
            prod_lines += summary.lines;
            file_summaries.push(summary);
            prod_functions.extend(functions);
        }
    }

    ScanReport {
        root: resolved.to_string_lossy().replace('\\', "/"),
        overview: OverviewSummary {
            functions: prod_functions.len(),
            files: prod_files,
            lines: prod_lines,
            test_files,
            test_lines,
        },
        complexity: summarize_metrics(&prod_functions, DEFAULT_METRICS),
        erosion: compute_erosion(&prod_functions),
        files: file_summaries,
        functions: prod_functions,
    }
}

pub(crate) fn is_git_repo(root: &Path) -> bool {
    if root.join(".git").exists() {
        return true;
    }
    dmb_git(root, &["rev-parse", "--is-inside-work-tree"]).code == 0
}

fn resolve_base_ref(root: &Path, explicit: Option<&str>) -> Option<String> {
    if let Some(b) = explicit {
        if !b.trim().is_empty() {
            return Some(b.to_string());
        }
    }
    let status = dmb_git(root, &["status", "--porcelain"]);
    if status.code == 0 && !status.stdout.trim().is_empty() {
        let head = dmb_git(root, &["rev-parse", "--verify", "HEAD"]);
        if head.code == 0 {
            return Some("HEAD".to_string());
        }
    }
    for &cand in BRANCH_BASES {
        let mb = dmb_git(root, &["merge-base", "HEAD", cand]);
        if mb.code == 0 && !mb.stdout.trim().is_empty() {
            return Some(mb.stdout.trim().to_string());
        }
    }
    let prev = dmb_git(root, &["rev-parse", "--verify", "HEAD~1"]);
    if prev.code == 0 && !prev.stdout.trim().is_empty() {
        Some(prev.stdout.trim().to_string())
    } else {
        None
    }
}

fn collect_git_nul_paths(root: &Path, args: &[&str], rels: &mut BTreeSet<String>) {
    let res = dmb_git(root, args);
    if res.code != 0 {
        return;
    }
    for entry in res.stdout.split('\0') {
        let t = entry.trim_matches(['\r', '\n']);
        if !t.is_empty() {
            rels.insert(t.to_string());
        }
    }
}

pub(crate) fn changed_files(
    root: &Path,
    base: Option<&str>,
    staged: bool,
    explicit_files: &[String],
) -> Vec<String> {
    if !explicit_files.is_empty() {
        let mut set = BTreeSet::new();
        for p in explicit_files {
            let mut norm = p.trim().replace('\\', "/");
            while let Some(stripped) = norm.strip_prefix("./") {
                norm = stripped.to_string();
            }
            if !norm.is_empty() {
                set.insert(norm);
            }
        }
        return set.into_iter().collect();
    }
    let mut rels = BTreeSet::new();
    if staged {
        collect_git_nul_paths(root, &["diff", "--cached", "--no-renames", "--name-only", "-z"], &mut rels);
    } else {
        let mut untracked = BTreeSet::new();
        std::thread::scope(|scope| {
            scope.spawn(|| {
                collect_git_nul_paths(
                    root,
                    &["ls-files", "--others", "--exclude-standard", "-z"],
                    &mut untracked,
                )
            });
            if let Some(b) = base {
                collect_git_nul_paths(root, &["diff", "--no-renames", "--name-only", "-z", b], &mut rels);
            }
        });
        rels.append(&mut untracked);
    }
    rels.into_iter()
        .filter(|r| !is_skipped_artifact(r) && is_supported_ext(&file_ext_lower(r)))
        .collect()
}

pub(crate) fn read_git_blobs(root: &Path, git_ref: Option<&str>, rels: &[&str]) -> Vec<Option<String>> {
    let mut out = vec![None; rels.len()];
    let Some(r) = git_ref else {
        return out;
    };
    let wanted: Vec<usize> = (0..rels.len()).filter(|&i| !is_skipped_artifact(rels[i])).collect();
    let specs: Vec<String> = wanted.iter().map(|&i| format!("{r}:{}", rels[i])).collect();
    dmb_core::git::for_each_git_blob(root, &specs, MAX_SOURCE_BYTES, |n, content| {
        out[wanted[n]] = content.map(|b| String::from_utf8_lossy(&b).into_owned());
    });
    out
}

pub(crate) fn read_head_sources(root: &Path, rels: &[&str], staged: bool) -> Vec<Option<String>> {
    if staged {
        return read_git_blobs(root, Some(""), rels);
    }
    rels.iter()
        .map(|rel| {
            if is_skipped_artifact(rel) {
                None
            } else {
                read_capped_source_file(&root.join(rel))
            }
        })
        .collect()
}

fn build_diff_headline(
    worse: usize,
    better: usize,
    added: usize,
    removed: usize,
    moved: usize,
    (base_lines, head_lines): (usize, usize),
) -> String {
    if [worse, better, added, removed, moved] == [0; 5] {
        return "No function changed complexity.".to_string();
    }
    let w_part = if worse == 0 {
        "No function got worse".to_string()
    } else {
        format!(
            "{worse} function{} got worse",
            if worse == 1 { "" } else { "s" }
        )
    };
    let mut parts = vec![if better > 0 {
        format!("{w_part}, {better} got better.")
    } else {
        format!("{w_part}.")
    }];
    let arrivals: Vec<String> = [(added, "new"), (removed, "removed"), (moved, "moved")].into_iter()
        .filter(|(count, _)| *count > 0).map(|(count, what)| format!("{count} {what}")).collect();
    if !arrivals.is_empty() {
        parts.push(format!("{}.", arrivals.join(", ")));
    }
    if base_lines != head_lines {
        parts.push(format!(
            "Function lines {} -> {}.",
            fmt_with_commas(base_lines as u128),
            fmt_with_commas(head_lines as u128)
        ));
    }
    parts.join(" ")
}

/// Takes out the functions that left one place and arrived in another with the same name and metrics,
/// and returns their new keys. Each one that left explains one arrival, so a copy still counts as new.
fn take_moved_functions(
    base: &mut HashMap<String, &FunctionMetrics>,
    head: &mut HashMap<String, &FunctionMetrics>,
) -> HashSet<String> {
    let shape = |f: &FunctionMetrics| {
        (f.name.clone(), [f.cognitive, f.cyclomatic, f.nesting, f.exits, f.lines, f.params, f.fan_out], f.npath, f.trivial_wrapper)
    };
    let mut left: HashMap<_, Vec<String>> = HashMap::new();
    for (key, function) in base.iter().filter(|(key, _)| !head.contains_key(*key)) {
        left.entry(shape(function)).or_default().push(key.clone());
    }
    let mut arrived: Vec<String> = head.keys().filter(|key| !base.contains_key(*key)).cloned().collect();
    arrived.sort();
    arrived.retain(|key| {
        let old = left.get_mut(&shape(head[key])).and_then(Vec::pop);
        if let Some(old) = &old {
            base.remove(old);
            head.remove(key);
        }
        old.is_some()
    });
    arrived.into_iter().collect()
}

pub fn compare_function_sets(
    base_fns: &[FunctionMetrics],
    head_fns: &[FunctionMetrics],
) -> DiffReport {
    let mut base_map: HashMap<String, &FunctionMetrics> =
        base_fns.iter().map(|f| (f.key(), f)).collect();
    let mut head_map: HashMap<String, &FunctionMetrics> =
        head_fns.iter().map(|f| (f.key(), f)).collect();
    let moved = take_moved_functions(&mut base_map, &mut head_map);

    let mut changes: Vec<FunctionChange> = Vec::new();
    for (key, after) in &head_map {
        let Some(before) = base_map.get(key) else {
            continue;
        };
        let diffs: Vec<MetricChange> = DIFF_METRICS
            .iter()
            .filter_map(|&m| {
                let b = before.metric_value(m);
                let a = after.metric_value(m);
                (b != a).then(|| MetricChange::new(m, b, a))
            })
            .collect();
        if !diffs.is_empty() {
            changes.push(FunctionChange::from_function(after, diffs));
        }
    }

    let mut worse: Vec<FunctionChange> = changes.iter().filter(|c| c.worse).cloned().collect();
    worse.sort_by(|a, b| {
        cmp_ratio(b.largest_move(), a.largest_move()).then_with(|| a.key.cmp(&b.key))
    });

    let mut better: Vec<FunctionChange> = changes.iter().filter(|c| !c.worse).cloned().collect();
    better.sort_by(|a, b| {
        cmp_ratio(b.largest_move(), a.largest_move()).then_with(|| a.key.cmp(&b.key))
    });

    let mut added: Vec<FunctionMetrics> = head_map
        .iter()
        .filter(|(k, _)| !base_map.contains_key(*k))
        .map(|(_, &f)| f.clone())
        .collect();
    added.sort_by(|a, b| {
        b.cognitive
            .cmp(&a.cognitive)
            .then_with(|| b.lines.cmp(&a.lines))
            .then_with(|| a.key().cmp(&b.key()))
    });

    let mut removed: Vec<String> = base_map
        .keys()
        .filter(|k| !head_map.contains_key(*k))
        .cloned()
        .collect();
    removed.sort();

    let sig_worse: Vec<FunctionChange> =
        worse.iter().filter(|c| c.significant).cloned().collect();
    let sig_better: Vec<FunctionChange> =
        better.iter().filter(|c| c.significant).cloned().collect();
    let blocking_worse: Vec<FunctionChange> =
        worse.iter().filter(|c| c.blocking).cloned().collect();

    let added_outliers: Vec<FunctionMetrics> = added
        .iter()
        .filter(|f| f.cognitive >= OUTLIER_COGNITIVE || f.nesting >= OUTLIER_NESTING)
        .cloned()
        .collect();
    let blocking_outliers: Vec<FunctionMetrics> = added
        .iter()
        .filter(|f| f.cognitive >= BLOCK_OUTLIER_COGNITIVE || f.nesting >= BLOCK_OUTLIER_NESTING)
        .cloned()
        .collect();

    let moved_count = moved.len();
    let known_wrapper_keys: HashSet<String> = base_fns
        .iter()
        .filter(|f| f.trivial_wrapper)
        .map(FunctionMetrics::key)
        .chain(moved)
        .collect();
    let new_trivial_wrappers: Vec<FunctionMetrics> = head_fns
        .iter()
        .filter(|f| f.trivial_wrapper && !known_wrapper_keys.contains(&f.key()))
        .cloned()
        .collect();

    let base_lines: usize = base_fns.iter().map(|f| f.lines).sum();
    let head_lines: usize = head_fns.iter().map(|f| f.lines).sum();
    let base_erosion = compute_erosion(base_fns);
    let head_erosion = compute_erosion(head_fns);
    let has_function_delta = !worse.is_empty()
        || !better.is_empty()
        || !added.is_empty()
        || !removed.is_empty()
        || moved_count > 0
        || !new_trivial_wrappers.is_empty();
    let headline = build_diff_headline(
        worse.len(),
        better.len(),
        added.len(),
        removed.len(),
        moved_count,
        (base_lines, head_lines),
    );

    DiffReport {
        root: String::new(),
        base: None,
        files_compared: Vec::new(),
        headline,
        base_lines,
        head_lines,
        has_function_delta,
        worse,
        significant_worse: sig_worse,
        blocking_worse,
        better,
        significant_better: sig_better,
        added,
        added_outliers,
        blocking_outliers,
        new_trivial_wrappers,
        removed,
        erosion_before: base_erosion,
        erosion_after: head_erosion,
    }
}

pub fn diff_repo(
    root: &Path,
    base: Option<&str>,
    staged: bool,
    explicit_files: &[String],
    include_tests: bool,
) -> DiffReport {
    let resolved = real_path(root);
    let resolved_base = resolve_base_ref(&resolved, base);
    let mut files = changed_files(&resolved, resolved_base.as_deref(), staged, explicit_files);
    if !include_tests {
        files.retain(|f| !is_test_path(f));
    }
    let rel_refs: Vec<&str> = files.iter().map(String::as_str).collect();
    let base_blobs = read_git_blobs(&resolved, resolved_base.as_deref(), &rel_refs);
    let head_blobs = read_head_sources(&resolved, &rel_refs, staged);
    let mut base_fns = Vec::new();
    let mut head_fns = Vec::new();
    for (rel, (b_opt, h_opt)) in files
        .iter()
        .zip(base_blobs.into_iter().zip(head_blobs))
    {
        if let Some(b_src) = b_opt {
            base_fns.extend(analyze_source(rel, &b_src));
        }
        if let Some(h_src) = h_opt {
            head_fns.extend(analyze_source(rel, &h_src));
        }
    }
    let mut report = compare_function_sets(&base_fns, &head_fns);
    report.root = resolved.to_string_lossy().replace('\\', "/");
    report.base = resolved_base;
    report.files_compared = files;
    report
}
