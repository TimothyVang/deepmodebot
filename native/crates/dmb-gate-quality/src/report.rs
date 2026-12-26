use super::*;

pub fn format_overview(report: &ScanReport, metrics: &[String]) -> String {
    let ov = &report.overview;
    let er = &report.erosion;
    let mut lines = vec![
        "Overview".to_string(),
        format!("  functions   {}", fmt_with_commas(ov.functions as u128)),
        format!("  files       {}", fmt_with_commas(ov.files as u128)),
        format!("  lines       {}", fmt_with_commas(ov.lines as u128)),
        format!("  test files  {}", fmt_with_commas(ov.test_files as u128)),
        format!("  test lines  {}", fmt_with_commas(ov.test_lines as u128)),
        String::new(),
        "Complexity".to_string(),
        format!("  {:<12} {:>8} {:>10} {:>10}  worst", "metric", "total", "avg", "max"),
    ];
    for m in metrics {
        let Some(row) = report.complexity.get(m) else {
            continue;
        };
        let tot = match row.total {
            None => "-".to_string(),
            Some(v) => fmt_int(v as u128),
        };
        let loc = match &row.worst {
            Some(w) => format!("{}  {}:{}", w.name, w.file, w.line),
            None => "-".to_string(),
        };
        lines.push(format!(
            "  {:<12} {:>8} {:>10} {:>10}  {}",
            m,
            tot,
            fmt_avg(row.avg),
            fmt_int(row.max as u128),
            loc
        ));
    }
    lines.push(String::new());
    lines.push("Erosion & Anti-Gaming (directional; do not hill-climb)".to_string());
    lines.push(format!(
        "  high-CC mass (CC>{HIGH_CC_THRESHOLD})  {:.1}% (mass={:.1})",
        er.high_cc_mass_pct, er.mass_cc
    ));
    lines.push(format!(
        "  top-20% cognitive    {:.1}%",
        er.top20_cognitive_share_pct
    ));
    lines.push(format!(
        "  trivial wrappers     {} (tiny <=3L fns: {:.1}%)",
        er.trivial_wrappers_count, er.tiny_functions_pct
    ));
    lines.push(String::new());
    lines.push("More detail: --files, --functions [PATHS...], or `diff --base <ref>`".to_string());
    lines.join("\n")
}

pub fn format_functions(
    report: &ScanReport,
    metrics: &[String],
    show_all: bool,
    top: usize,
) -> String {
    let primary = metrics.first().map(String::as_str).unwrap_or("cognitive");
    let mut fns: Vec<&FunctionMetrics> = report.functions.iter().collect();
    fns.sort_by(|a, b| {
        b.metric_value(primary)
            .cmp(&a.metric_value(primary))
            .then_with(|| b.cognitive.cmp(&a.cognitive))
            .then_with(|| b.lines.cmp(&a.lines))
            .then_with(|| a.key().cmp(&b.key()))
    });
    let total = fns.len();
    let shown: Vec<&FunctionMetrics> = if show_all {
        fns
    } else {
        fns.into_iter().take(top).collect()
    };
    let header_cols = metrics
        .iter()
        .map(|m| format!("{m:>10}"))
        .collect::<Vec<_>>()
        .join("  ");
    let mut lines = vec![
        format!("Functions, worst {primary} first ({} of {total})", shown.len()),
        format!("  {header_cols}  {:<32}  location", "function"),
    ];
    for fn_m in &shown {
        let vals = metrics
            .iter()
            .map(|m| format!("{:>10}", fmt_int(fn_m.metric_value(m))))
            .collect::<Vec<_>>()
            .join("  ");
        let flag = if fn_m.trivial_wrapper { " [wrapper]" } else { "" };
        lines.push(format!(
            "  {vals}  {:<32}  {}:{}{flag}",
            fn_m.name, fn_m.file, fn_m.line
        ));
    }
    if shown.is_empty() {
        lines.push("  (no functions found)".to_string());
    }
    lines.join("\n")
}

pub fn format_files(report: &ScanReport, show_all: bool, top: usize) -> String {
    let mut rows: Vec<&FileSummary> = report.files.iter().collect();
    rows.sort_by(|a, b| {
        b.cognitive_max
            .cmp(&a.cognitive_max)
            .then_with(|| b.cognitive_total.cmp(&a.cognitive_total))
            .then_with(|| a.file.cmp(&b.file))
    });
    let total = rows.len();
    let shown: Vec<&FileSummary> = if show_all {
        rows
    } else {
        rows.into_iter().take(top).collect()
    };
    let mut lines = vec![
        format!(
            "Files, worst max-cognitive first ({} of {total})",
            shown.len()
        ),
        format!(
            "  {:>7}  {:>7}  {:>7}  {:>4}  {:>4}  {:>6}  {:>4}  file",
            "max_cog", "tot_cog", "max_cyc", "nest", "fns", "lines", "wrap"
        ),
    ];
    for r in &shown {
        lines.push(format!(
            "  {:>7}  {:>7}  {:>7}  {:>4}  {:>4}  {:>6}  {:>4}  {}",
            r.cognitive_max,
            r.cognitive_total,
            r.cyclomatic_max,
            r.nesting_max,
            r.functions,
            r.lines,
            r.trivial_wrappers,
            r.file
        ));
    }
    if shown.is_empty() {
        lines.push("  (no files found)".to_string());
    }
    lines.join("\n")
}

pub fn format_diff_markdown(diff: &DiffReport, max_rows: usize) -> String {
    let mut lines = vec![
        "### Code Quality Delta".to_string(),
        String::new(),
        diff.headline.clone(),
        String::new(),
    ];
    if !diff.significant_worse.is_empty()
        || !diff.significant_better.is_empty()
        || !diff.added_outliers.is_empty()
    {
        lines.push("| Function | Location | Change |".to_string());
        lines.push("| --- | --- | --- |".to_string());
        for item in diff.significant_worse.iter().take(max_rows) {
            let ch = item
                .changes
                .iter()
                .map(MetricChange::label)
                .collect::<Vec<_>>()
                .join(", ");
            lines.push(format!(
                "| `{}` | `{}:{}` | **Worse**: {ch} |",
                item.name, item.file, item.line
            ));
        }
        for fn_m in diff.added_outliers.iter().take(max_rows) {
            lines.push(format!(
                "| `{}` | `{}:{}` | **New outlier**: cognitive {}, cyclomatic {}, nesting {}, lines {} |",
                fn_m.name, fn_m.file, fn_m.line, fn_m.cognitive, fn_m.cyclomatic, fn_m.nesting, fn_m.lines
            ));
        }
        for item in diff.significant_better.iter().take(max_rows) {
            let ch = item
                .changes
                .iter()
                .map(MetricChange::label)
                .collect::<Vec<_>>()
                .join(", ");
            lines.push(format!(
                "| `{}` | `{}:{}` | **Better**: {ch} |",
                item.name, item.file, item.line
            ));
        }
        lines.push(String::new());
    }
    lines.push(format!(
        "- High-CC mass (CC>{HIGH_CC_THRESHOLD}): `{:.1}%` -> `{:.1}%` | Trivial wrappers: `{}` -> `{}`",
        diff.erosion_before.high_cc_mass_pct,
        diff.erosion_after.high_cc_mass_pct,
        diff.erosion_before.trivial_wrappers_count,
        diff.erosion_after.trivial_wrappers_count
    ));
    lines.push("- Guidance: metrics point at code worth a second look; do not hill-climb numbers or fragment functions into trivial wrappers.".to_string());
    lines.join("\n")
}

pub fn format_brief_summary(diff: &DiffReport, acks: &[AckEntry]) -> String {
    if diff.files_compared.is_empty() {
        return String::new();
    }
    let has_signal = !diff.significant_worse.is_empty()
        || !diff.added_outliers.is_empty()
        || !diff.new_trivial_wrappers.is_empty();
    let base_text = if !has_signal && diff.significant_better.is_empty() {
        format!(
            "Code Quality Delta: {} (no significant complexity regressions; high-CC mass {:.1}%).",
            diff.headline, diff.erosion_after.high_cc_mass_pct
        )
    } else {
        format_diff_markdown(diff, 8)
    };
    if acks.is_empty() {
        return base_text;
    }
    let mut ack_lines = vec![
        String::new(),
        "### Acknowledged Complexity Tradeoffs (Prosecutor audit required)".to_string(),
    ];
    for item in acks {
        ack_lines.push(format!(
            "- `{}` (cognitive={}, cyclomatic={}, nesting={}): {}",
            item.fn_key,
            item.metrics.cognitive,
            item.metrics.cyclomatic,
            item.metrics.nesting,
            item.reason
        ));
    }
    format!("{base_text}\n{}", ack_lines.join("\n"))
}
