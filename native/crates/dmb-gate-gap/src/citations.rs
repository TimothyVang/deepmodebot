use super::*;

fn fence_marker(line: &str) -> Option<(char, usize)> {
    let t = line.trim_start();
    let ch = t.chars().next().filter(|c| matches!(c, '`' | '~'))?;
    let n = t.chars().take_while(|&c| c == ch).count();
    (n >= 3).then_some((ch, n))
}

fn heading_level(line: &str) -> Option<usize> {
    let t = line.trim_start();
    let n = t.bytes().take_while(|&b| b == b'#').count();
    ((1..=6).contains(&n) && t[n..].chars().next().is_none_or(char::is_whitespace)).then_some(n)
}

fn find_code_span_end(chars: &[char], start: usize) -> (usize, Option<usize>) {
    let run = chars[start..].iter().take_while(|&&c| c == '`').count();
    let mut j = start + run;
    while j < chars.len() {
        if chars[j] == '`' {
            let r = chars[j..].iter().take_while(|&&c| c == '`').count();
            if r == run {
                return (run, Some(j + r));
            }
            j += r;
        } else {
            j += 1;
        }
    }
    (run, None)
}

fn strip_inline_code(line: &str) -> String {
    let chars: Vec<char> = line.chars().collect();
    let mut out = String::with_capacity(line.len());
    let mut i = 0;
    while i < chars.len() {
        if chars[i] != '`' {
            out.push(chars[i]);
            i += 1;
            continue;
        }
        let (run, close) = find_code_span_end(&chars, i);
        match close {
            Some(end) => {
                out.push(' ');
                i = end;
            }
            None => {
                out.extend(&chars[i..i + run]);
                i += run;
            }
        }
    }
    out
}

fn first_code_span(text: &str) -> Option<String> {
    let start = text.find('`')?;
    let run = text[start..].bytes().take_while(|&b| b == b'`').count();
    let fence = &text[start..start + run];
    let body_start = start + run;
    let end = text[body_start..].find(fence)? + body_start;
    Some(text[body_start..end].trim().to_string())
}

static REFERENCES_HEADING_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"(?i)^#{1,4}\s*(?:references|sources|bibliography|works\s+cited)\s*$").expect("valid regex")
});
static INLINE_CITATION_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"\[(\d+(?:\s*,\s*\d+)*)\]").expect("valid regex"));
static REFERENCE_ENTRY_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"^\s*(?:[-*+]\s+)?(?:\[(\d+)\]:?|(\d+)[.)])\s+(.+?)\s*$").expect("valid regex")
});
static URL_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r#"https?://[^\s<>`\]\)"']+"#).expect("valid regex"));

fn reference_entry_target(text: &str) -> String {
    if let Some(m) = URL_RE.find(text) {
        return m.as_str().trim_end_matches(['.', ',', ';', ':']).to_string();
    }
    first_code_span(text).unwrap_or_else(|| text.trim().to_string())
}

struct ReportScan {
    pub(crate) inline: BTreeSet<usize>,
    section: Option<(usize, usize)>,
    pub(crate) entries: Vec<(usize, String)>,
}

fn scan_fences_and_headings(lines: &[&str]) -> (Vec<bool>, Vec<usize>) {
    let mut in_code = vec![false; lines.len()];
    let mut headings = Vec::new();
    let mut fence: Option<(char, usize)> = None;
    for (i, line) in lines.iter().enumerate() {
        if let Some((ch, n)) = fence {
            in_code[i] = true;
            let closes = fence_marker(line).is_some_and(|(c, m)| {
                c == ch && m >= n && line.trim_start().trim_start_matches(c).trim().is_empty()
            });
            if closes {
                fence = None;
            }
        } else if let Some(marker) = fence_marker(line) {
            in_code[i] = true;
            fence = Some(marker);
        } else if heading_level(line).is_some() {
            headings.push(i);
        }
    }
    (in_code, headings)
}

fn parse_ref_entry(line: &str) -> Option<(usize, String)> {
    let caps = REFERENCE_ENTRY_RE.captures(line)?;
    let n = caps
        .get(1)
        .or_else(|| caps.get(2))
        .and_then(|m| m.as_str().parse::<usize>().ok())
        .unwrap_or(usize::MAX);
    Some((n, reference_entry_target(&caps[3])))
}

fn scan_report(text: &str) -> ReportScan {
    let lines: Vec<&str> = text.lines().collect();
    let (in_code, headings) = scan_fences_and_headings(&lines);
    let section = headings
        .iter()
        .position(|&i| REFERENCES_HEADING_RE.is_match(lines[i].trim_end()))
        .map(|pos| (headings[pos], headings.get(pos + 1).copied().unwrap_or(lines.len())));
    let mut inline = BTreeSet::new();
    let mut entries = Vec::new();
    for (i, line) in lines.iter().enumerate() {
        if in_code[i] || section.is_some_and(|(s, _)| i == s) {
            continue;
        }
        if section.is_some_and(|(s, e)| i > s && i < e) {
            if let Some(entry) = parse_ref_entry(line) {
                entries.push(entry);
            }
            continue;
        }
        for caps in INLINE_CITATION_RE.captures_iter(&strip_inline_code(line)) {
            for num in caps[1].split(',') {
                inline.insert(num.trim().parse::<usize>().unwrap_or(usize::MAX));
            }
        }
    }
    ReportScan { inline, section, entries }
}

fn build_citation_remap(entries: &[(usize, String)], refs: &[String]) -> BTreeMap<usize, usize> {
    let canonical_idx: BTreeMap<String, usize> = refs
        .iter()
        .enumerate()
        .map(|(i, r)| (normalize_reference(r), i + 1))
        .collect();
    let mut remap = BTreeMap::new();
    for (old_n, target) in entries {
        if let Some(&new_n) = canonical_idx.get(&normalize_reference(target)) {
            remap.insert(*old_n, new_n);
        }
    }
    remap
}

fn remap_inline_citations_in_segment(seg: &str, remap: &BTreeMap<usize, usize>) -> String {
    INLINE_CITATION_RE
        .replace_all(seg, |caps: &regex::Captures<'_>| {
            let mapped: Vec<String> = caps[1]
                .split(',')
                .map(|part| {
                    let trimmed = part.trim();
                    match trimmed.parse::<usize>().ok().and_then(|n| remap.get(&n)) {
                        Some(new_n) => new_n.to_string(),
                        None => trimmed.to_string(),
                    }
                })
                .collect();
            format!("[{}]", mapped.join(", "))
        })
        .into_owned()
}

fn remap_line_outside_inline_code(line: &str, remap: &BTreeMap<usize, usize>) -> String {
    if remap.is_empty() || !line.contains('[') {
        return line.to_string();
    }
    let chars: Vec<char> = line.chars().collect();
    let mut out = String::with_capacity(line.len());
    let mut seg = String::new();
    let mut i = 0;
    while i < chars.len() {
        if chars[i] != '`' {
            seg.push(chars[i]);
            i += 1;
            continue;
        }
        let (run, close) = find_code_span_end(&chars, i);
        match close {
            Some(end) => {
                if !seg.is_empty() {
                    out.push_str(&remap_inline_citations_in_segment(&seg, remap));
                    seg.clear();
                }
                out.extend(&chars[i..end]);
                i = end;
            }
            None => {
                seg.extend(&chars[i..i + run]);
                i += run;
            }
        }
    }
    if !seg.is_empty() {
        out.push_str(&remap_inline_citations_in_segment(&seg, remap));
    }
    out
}

fn repaired_report(text: &str, scan: &ReportScan, refs: &[String]) -> String {
    let lines: Vec<&str> = text.lines().collect();
    let (in_code, _) = scan_fences_and_headings(&lines);
    let remap = build_citation_remap(&scan.entries, refs);
    let needs_remap = remap.iter().any(|(k, v)| k != v);
    let map_line = |idx: usize, l: &str| {
        if !needs_remap || in_code[idx] {
            l.to_string()
        } else {
            remap_line_outside_inline_code(l, &remap)
        }
    };
    let block = references_block(refs);
    let mut out: Vec<String> = Vec::with_capacity(lines.len() + block.len() + 2);
    match scan.section {
        Some((start, end)) => {
            out.extend((0..start).map(|i| map_line(i, lines[i])));
            out.extend(block);
            if end < lines.len() {
                out.push(String::new());
                out.extend((end..lines.len()).map(|i| map_line(i, lines[i])));
            }
        }
        None => {
            let keep = lines.iter().rposition(|l| !l.trim().is_empty()).map_or(0, |p| p + 1);
            out.extend((0..keep).map(|i| map_line(i, lines[i])));
            if !out.is_empty() {
                out.push(String::new());
            }
            out.extend(block);
        }
    }
    let mut body = out.join("\n");
    body.push('\n');
    body
}

fn citation_audit(scan: &ReportScan, refs: &[String]) -> Value {
    let n = refs.len();
    let invalid_inline: Vec<usize> = scan.inline.iter().copied().filter(|&k| k < 1 || k > n).collect();
    let unmatched: Vec<Value> = scan
        .entries
        .iter()
        .filter_map(|(k, target)| {
            let expected = k.checked_sub(1).and_then(|i| refs.get(i));
            let matched = expected.is_some_and(|e| normalize_reference(e) == normalize_reference(target));
            (!matched).then(|| json!({"n": k, "target": target, "expected": expected}))
        })
        .collect();
    let uncited: Vec<Value> = refs
        .iter()
        .enumerate()
        .filter(|(i, _)| !scan.inline.contains(&(i + 1)))
        .map(|(i, r)| json!({"n": i + 1, "ref": r}))
        .collect();
    json!({
        "ok": invalid_inline.is_empty() && unmatched.is_empty(),
        "canonical_count": n,
        "has_references_section": scan.section.is_some(),
        "inline_refs": scan.inline,
        "invalid_inline": invalid_inline,
        "llm_ref_entries": scan.entries.len(),
        "unmatched_refs": unmatched.len(),
        "unmatched": unmatched,
        "uncited_canonical": uncited,
    })
}

pub fn check_research_citations(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
    report: &Path,
    repair: bool,
) -> Result<Value, String> {
    let (safe_root, ledger_path, ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    let file = if report.is_absolute() {
        real_path(report)
    } else {
        real_path(&safe_root.join(report))
    };
    if !inside(&file, &safe_root) {
        return Err(format!(
            "report path {} escapes root {}",
            file.display(),
            safe_root.display()
        ));
    }
    let text = fs::read_to_string(&file).map_err(|e| format!("cannot read report {}: {e}", file.display()))?;
    let refs = canonical_references(&ledger);
    let scan = scan_report(&text);
    let mut audit = citation_audit(&scan, &refs);
    let canonical_set: BTreeSet<String> = refs.iter().map(|r| normalize_reference(r)).collect();
    let hallucinated: Vec<Value> = scan
        .entries
        .iter()
        .filter(|(_, target)| !canonical_set.contains(&normalize_reference(target)))
        .map(|(n, target)| json!({"n": n, "target": target}))
        .collect();
    let mut changed = false;
    if repair {
        let fixed = repaired_report(&text, &scan, &refs);
        if fixed != text {
            atomic_write_text(&file, &fixed).map_err(|e| e.to_string())?;
            changed = true;
        }
        let pre = json!({
            "invalid_inline": audit["invalid_inline"].clone(),
            "unmatched_refs": audit["unmatched_refs"].clone(),
            "hallucinated_refs": hallucinated.len(),
        });
        audit = citation_audit(&scan_report(&fixed), &refs);
        audit["pre_repair"] = pre;
        if !hallucinated.is_empty() {
            audit["ok"] = json!(false);
            audit["hallucinated_refs"] = json!(hallucinated);
        }
    } else if !hallucinated.is_empty() {
        audit["hallucinated_refs"] = json!(hallucinated);
    }
    audit["file"] = json!(file.to_string_lossy());
    audit["canonical"] = json!(refs);
    audit["repaired"] = json!(repair);
    audit["changed"] = json!(changed);
    append_research_audit(
        &ledger_path,
        &ledger.slug,
        "check-citations",
        &file.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default(),
        json!({"ok": audit["ok"].clone(), "repaired": repair, "changed": changed}),
    );
    Ok(audit)
}

fn count_by<'a>(items: impl Iterator<Item = &'a str>) -> BTreeMap<String, usize> {
    let mut out = BTreeMap::new();
    for k in items {
        *out.entry(k.to_string()).or_insert(0) += 1;
    }
    out
}

pub fn research_status(
    dir_arg: Option<&Path>,
    root_arg: Option<&Path>,
    slug_arg: Option<&str>,
) -> Result<Value, String> {
    let (safe_root, _, ledger) = load_research_ledger(dir_arg, root_arg, slug_arg)?;
    let assessment = assess_research_ledger(&ledger, &safe_root, true, false, None);
    let q = &ledger.questions;
    let by_status = |s: &str| q.iter().filter(|x| x.status == s).count();
    let resolved = by_status("resolved");
    let discarded = by_status("discarded");
    let high_open = q.iter().filter(|x| x.priority == "high" && x.is_open()).count();
    let closed_ratio = if q.is_empty() {
        0.0
    } else {
        round4((resolved + discarded) as f64 / q.len() as f64)
    };
    let next_question = q
        .iter()
        .filter(|x| x.is_open())
        .min_by_key(|x| QUESTION_PRIORITIES.iter().position(|p| *p == x.priority).unwrap_or(QUESTION_PRIORITIES.len()))
        .map(|x| json!({"id": x.id, "question": x.question, "priority": x.priority, "status": x.status}));
    let supports: Vec<f64> = assessment.supports.values().map(|s| s.score).collect();
    let local_support_avg = (!supports.is_empty()).then(|| round4(supports.iter().sum::<f64>() / supports.len() as f64));
    let open_contradictions = ledger.contradictions.iter().filter(|x| x.status == "open").count();
    let mut blockers = assessment.violations;
    if !assessment.uncovered.is_empty() {
        blockers.push(format!(
            "uncovered scope entities: {}",
            assessment.uncovered.join(", ")
        ));
    }
    let gap_counts = |p: &str| ledger.gaps.iter().filter(|g| g.priority == p).count();
    Ok(json!({
        "ok": true,
        "slug": ledger.slug,
        "question": ledger.question,
        "questions": {
            "total": q.len(),
            "resolved": resolved,
            "pending": by_status("pending"),
            "in_progress": by_status("in_progress"),
            "failed": by_status("failed"),
            "discarded": discarded,
            "high_open": high_open,
            "closed_ratio": closed_ratio,
            "coverage_floor_ok": q.is_empty() || (high_open == 0 && resolved > 0),
            "next_question": next_question,
        },
        "claims": {
            "total": ledger.claims.len(),
            "by_tier": count_by(ledger.claims.iter().map(|c| c.evidence_tier.as_str())),
            "by_disconfirmation": count_by(ledger.claims.iter().map(|c| c.disconfirmation_result.as_str())),
            "by_curation": count_by(ledger.claims.iter().map(|c| c.curation_status.as_str())),
            "local_support_avg": local_support_avg,
        },
        "contradictions": {
            "open": open_contradictions,
            "resolved": ledger.contradictions.len() - open_contradictions,
        },
        "gaps": {"P0": gap_counts("P0"), "P1": gap_counts("P1"), "P2": gap_counts("P2")},
        "scope_entities": assessment.scope_entities,
        "uncovered_scope_entities": assessment.uncovered,
        "warnings": assessment.warnings,
        "ready": blockers.is_empty(),
        "blockers": blockers,
    }))
}
