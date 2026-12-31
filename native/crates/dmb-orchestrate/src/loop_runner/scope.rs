use super::*;

pub fn load_manifest(
    manifest_arg: &str,
    root: &Path,
    source_label: &str,
) -> Result<(String, Value), String> {
    let p = Path::new(manifest_arg);
    let full = if p.is_absolute() {
        lex_clean(p)
    } else {
        lex_clean(&root.join(p))
    };
    let Some(rel) = rel_inside_root(&full, root) else {
        return Err(format!(
            "{source_label}: manifest path {manifest_arg:?} must live inside the project root"
        ));
    };
    if !full.is_file() {
        return Err(format!(
            "{source_label}: manifest path {manifest_arg:?} does not exist"
        ));
    }
    let raw = fs::read_to_string(&full)
        .map_err(|e| format!("{source_label}: cannot read manifest {rel:?}: {e}"))?;
    let data: Value = serde_json::from_str(&raw)
        .map_err(|e| format!("{source_label}: invalid JSON in manifest {rel:?}: {e}"))?;
    validate_manifest_value(&data, source_label)?;
    Ok((rel, data))
}

fn validate_seed_ledger(
    ledger: &Value,
    slice_ids: &HashSet<String>,
    source_label: &str,
) -> Result<(), String> {
    let text = |v: &Value, key: &str| {
        v.get(key).and_then(Value::as_str).unwrap_or("").trim().to_string()
    };
    if text(ledger, "underlying_job").is_empty() {
        return Err(format!(
            "{source_label}: manifest 'seed_ledger' requires a non-empty 'underlying_job' string"
        ));
    }
    let Some(candidates) = ledger.get("candidates").and_then(Value::as_array) else {
        return Err(format!(
            "{source_label}: seed_ledger requires a 'candidates' array"
        ));
    };
    let mut targets = slice_ids.clone();
    let mut seen: HashSet<String> = HashSet::new();
    for (idx, cand) in candidates.iter().enumerate() {
        let n = idx + 1;
        let id = text(cand, "id");
        if id.is_empty() || text(cand, "ref").is_empty() {
            return Err(format!(
                "{source_label}: seed_ledger candidate #{n} requires non-empty 'id' and 'ref' strings"
            ));
        }
        if !SEED_STATUSES.contains(&text(cand, "status").as_str()) {
            return Err(format!(
                "{source_label}: seed_ledger candidate #{n} ({id}) 'status' must be one of {}",
                SEED_STATUSES.join(", ")
            ));
        }
        if cand.get("pinned").is_some_and(|p| !p.is_boolean()) {
            return Err(format!(
                "{source_label}: seed_ledger candidate #{n} ({id}) 'pinned' must be a boolean"
            ));
        }
        if !seen.insert(id.clone()) {
            return Err(format!("{source_label}: duplicate seed_ledger candidate id {id:?}"));
        }
        targets.insert(id);
    }
    for cand in candidates.iter().filter(|c| text(c, "status") == "superseded") {
        let id = text(cand, "id");
        if cand.get("pinned").and_then(Value::as_bool) == Some(true) {
            return Err(format!(
                "{source_label}: seed_ledger candidate {id:?} is pinned by the user and cannot be 'superseded'"
            ));
        }
        let replaced_by = text(cand, "replaced_by");
        if replaced_by == id || !targets.contains(&replaced_by) {
            return Err(format!(
                "{source_label}: superseded seed_ledger candidate {id:?} requires 'replaced_by' naming another candidate or slice id"
            ));
        }
        if text(cand, "evidence").is_empty() {
            return Err(format!(
                "{source_label}: superseded seed_ledger candidate {id:?} requires non-empty 'evidence'"
            ));
        }
    }
    Ok(())
}

fn validate_coverage(coverage: &Value, has_inventory: bool, source_label: &str) -> Result<(), String> {
    let text = |v: &Value, key: &str| {
        v.get(key).and_then(Value::as_str).unwrap_or("").trim().to_string()
    };
    if !has_inventory {
        return Err(format!(
            "{source_label}: 'coverage' requires a non-empty 'inventory' of the collected items"
        ));
    }
    let Some(sources) = coverage
        .get("sources")
        .and_then(Value::as_array)
        .filter(|s| !s.is_empty())
    else {
        return Err(format!("{source_label}: coverage requires a non-empty 'sources' array"));
    };
    let mut seen: HashSet<String> = HashSet::new();
    for (idx, source) in sources.iter().enumerate() {
        let n = idx + 1;
        let id = text(source, "id");
        if id.is_empty() {
            return Err(format!(
                "{source_label}: coverage source #{n} requires a non-empty 'id' string"
            ));
        }
        let status = text(source, "status");
        if !COVERAGE_SOURCE_STATUSES.contains(&status.as_str()) {
            return Err(format!(
                "{source_label}: coverage source #{n} ({id}) 'status' must be one of {}",
                COVERAGE_SOURCE_STATUSES.join(", ")
            ));
        }
        if status != "pending" && text(source, "evidence").is_empty() {
            return Err(format!(
                "{source_label}: coverage source #{n} ({id}) status '{status}' requires non-empty 'evidence'"
            ));
        }
        if !seen.insert(id.clone()) {
            return Err(format!("{source_label}: duplicate coverage source id {id:?}"));
        }
    }
    let Some(sweeps) = coverage.get("sweeps").and_then(Value::as_array) else {
        return Err(format!("{source_label}: coverage requires a 'sweeps' array"));
    };
    for (idx, sweep) in sweeps.iter().enumerate() {
        let counted = ["new_sources", "new_items"]
            .iter()
            .all(|key| sweep.get(*key).is_some_and(Value::is_u64));
        if text(sweep, "query").is_empty() || !counted {
            return Err(format!(
                "{source_label}: coverage sweep #{} requires a 'query' string and non-negative integer 'new_sources' and 'new_items'",
                idx + 1
            ));
        }
    }
    if !matches!(text(coverage, "artifacts").as_str(), "required" | "none") {
        return Err(format!(
            "{source_label}: coverage 'artifacts' must be 'required' or 'none'"
        ));
    }
    Ok(())
}

fn artifact_present(raw: &str, root: &Path) -> bool {
    let path = root.join(raw);
    if rel_inside_root(&path, root).is_none() {
        return false;
    }
    match std::fs::metadata(&path) {
        Ok(meta) if meta.is_dir() => {
            std::fs::read_dir(&path).is_ok_and(|mut entries| entries.next().is_some())
        }
        Ok(meta) => meta.len() > 0,
        Err(_) => false,
    }
}

/// Reasons a collect-everything manifest is not finished; empty without a `coverage` object.
fn coverage_gaps(manifest_data: &Value, root: &Path) -> Vec<String> {
    let Some(coverage) = manifest_data.get("coverage").filter(|c| !c.is_null()) else {
        return Vec::new();
    };
    let list = |v: &Value, key: &str| v.get(key).and_then(Value::as_array).cloned().unwrap_or_default();
    let text = |v: &Value, key: &str| {
        v.get(key).and_then(Value::as_str).unwrap_or("").trim().to_string()
    };
    let mut gaps: Vec<String> = list(coverage, "sources")
        .iter()
        .filter(|s| text(s, "status") == "pending")
        .map(|s| format!("source {} is still pending", text(s, "id")))
        .collect();

    let sweeps = list(coverage, "sweeps");
    let dry = |s: &Value| ["new_sources", "new_items"].iter().all(|k| s[*k].as_u64() == Some(0));
    let saturated = match sweeps.as_slice() {
        [.., a, b] => {
            dry(a) && dry(b) && !text(a, "query").eq_ignore_ascii_case(&text(b, "query"))
        }
        _ => false,
    };
    if !saturated {
        gaps.push(
            "the last two sweeps must use different queries and both find 0 new sources and 0 new items"
                .to_string(),
        );
    }

    if text(coverage, "artifacts") == "required" {
        gaps.extend(
            list(manifest_data, "inventory")
                .iter()
                .filter(|i| text(i, "status") == "included")
                .filter(|i| {
                    let artifact = text(i, "artifact");
                    artifact.is_empty() || !artifact_present(&artifact, root)
                })
                .map(|i| format!("item {} has no downloaded 'artifact' under the root", text(i, "id"))),
        );
    }
    gaps
}

pub fn validate_manifest_value(data: &Value, source_label: &str) -> Result<(), String> {
    let Some(obj) = data.as_object() else {
        return Err(format!("{source_label}: manifest must be a JSON object"));
    };
    let product = obj.get("product").and_then(Value::as_str).unwrap_or("");
    if product.trim().is_empty() {
        return Err(format!(
            "{source_label}: manifest requires a non-empty 'product' string"
        ));
    }
    if let Some(sg) = obj.get("sme_gate") {
        let valid = sg
            .as_str()
            .map(|s| SME_GATE_VALUES.contains(&s))
            .unwrap_or(false);
        if !valid {
            return Err(format!(
                "{source_label}: manifest 'sme_gate' must be one of {}",
                SME_GATE_VALUES.join(", ")
            ));
        }
    }
    let Some(slices) = obj.get("slices").and_then(Value::as_array) else {
        return Err(format!(
            "{source_label}: manifest requires a non-empty 'slices' array"
        ));
    };
    if slices.is_empty() {
        return Err(format!(
            "{source_label}: manifest requires a non-empty 'slices' array"
        ));
    }
    let mut seen_ids: HashSet<String> = HashSet::new();
    for (idx, item) in slices.iter().enumerate() {
        let n = idx + 1;
        let Some(s_obj) = item.as_object() else {
            return Err(format!("{source_label}: slice #{n} must be an object"));
        };
        for key in ["id", "title", "check"] {
            let v = s_obj.get(key).and_then(Value::as_str).unwrap_or("");
            if v.trim().is_empty() {
                return Err(format!(
                    "{source_label}: slice #{n} requires a non-empty '{key}' string"
                ));
            }
        }
        let sid = s_obj["id"].as_str().expect("checked invariant").trim().to_string();
        if !seen_ids.insert(sid.clone()) {
            return Err(format!("{source_label}: duplicate slice id {sid:?}"));
        }
        if let Some(sp) = s_obj.get("sprint") {
            let ok = sp.as_i64().map(|v| v >= 1).unwrap_or(false) && !sp.is_boolean();
            if !ok {
                return Err(format!(
                    "{source_label}: slice #{n} ({sid}) 'sprint' must be a positive integer"
                ));
            }
        }
        if let Some(sg) = s_obj.get("sme_gate") {
            let ok = sg
                .as_str()
                .map(|s| SME_GATE_VALUES.contains(&s))
                .unwrap_or(false);
            if !ok {
                return Err(format!(
                    "{source_label}: slice #{n} ({sid}) 'sme_gate' must be one of {}",
                    SME_GATE_VALUES.join(", ")
                ));
            }
        }
    }

    if let Some(ledger) = obj.get("seed_ledger") {
        validate_seed_ledger(ledger, &seen_ids, source_label)?;
    }

    if let Some(inv_val) = obj.get("inventory") {
        let Some(inv_arr) = inv_val.as_array() else {
            return Err(format!("{source_label}: manifest 'inventory' must be an array"));
        };
        let mut seen_inv: HashSet<String> = HashSet::new();
        let mut parsed_inv: Vec<(usize, String, String, &Map<String, Value>)> = Vec::new();
        for (idx, item) in inv_arr.iter().enumerate() {
            let n = idx + 1;
            let Some(i_obj) = item.as_object() else {
                return Err(format!("{source_label}: inventory item #{n} must be an object"));
            };
            let iid = i_obj.get("id").and_then(Value::as_str).unwrap_or("").trim();
            if iid.is_empty() {
                return Err(format!(
                    "{source_label}: inventory item #{n} requires a non-empty 'id' string"
                ));
            }
            if !seen_inv.insert(iid.to_string()) {
                return Err(format!("{source_label}: duplicate inventory id {iid:?}"));
            }
            let status = i_obj.get("status").and_then(Value::as_str).unwrap_or("");
            if !INVENTORY_STATUSES.contains(&status) {
                return Err(format!(
                    "{source_label}: inventory item #{n} ({iid}) 'status' must be one of {}",
                    INVENTORY_STATUSES.join(", ")
                ));
            }
            parsed_inv.push((n, iid.to_string(), status.to_string(), i_obj));
        }
        for (idx, iid, status, item) in parsed_inv {
            match status.as_str() {
                "duplicate" => {
                    let target = item.get("duplicate_of").and_then(Value::as_str).unwrap_or("").trim();
                    if target.is_empty() {
                        return Err(format!(
                            "{source_label}: inventory item #{idx} ({iid}) status 'duplicate' requires 'duplicate_of'"
                        ));
                    }
                    if target == iid {
                        return Err(format!(
                            "{source_label}: inventory item #{idx} ({iid}) cannot be a duplicate of itself"
                        ));
                    }
                    if !seen_ids.contains(target) && !seen_inv.contains(target) {
                        return Err(format!(
                            "{source_label}: inventory item #{idx} ({iid}) 'duplicate_of' {target:?} must match a slice or inventory id"
                        ));
                    }
                }
                "non_target" => {
                    let reason = item.get("reason").and_then(Value::as_str).unwrap_or("").trim();
                    if reason.is_empty() {
                        return Err(format!(
                            "{source_label}: inventory item #{idx} ({iid}) status 'non_target' requires a non-empty 'reason'"
                        ));
                    }
                }
                "blocked" => {
                    for req_key in ["evidence", "unblock"] {
                        let v = item.get(req_key).and_then(Value::as_str).unwrap_or("").trim();
                        if v.is_empty() {
                            return Err(format!(
                                "{source_label}: inventory item #{idx} ({iid}) status 'blocked' requires '{req_key}'"
                            ));
                        }
                    }
                    if let Some(attempts) = item.get("attempts") {
                        if !attempts.is_null() {
                            let valid_int = attempts.as_i64().map(|v| v >= 0).unwrap_or(false)
                                && !attempts.is_boolean();
                            let valid_list = attempts
                                .as_array()
                                .map(|a| a.iter().all(|e| e.as_str().map(|s| !s.trim().is_empty()).unwrap_or(false)))
                                .unwrap_or(false);
                            if !valid_int && !valid_list {
                                return Err(format!(
                                    "{source_label}: inventory item #{idx} ({iid}) 'attempts' must be a non-negative integer or list of non-empty strings"
                                ));
                            }
                        }
                    }
                }
                "included" => {
                    if let Some(linked) = item.get("slice") {
                        if !linked.is_null() {
                            let l = linked.as_str().unwrap_or("").trim();
                            if l.is_empty() {
                                return Err(format!(
                                    "{source_label}: inventory item #{idx} ({iid}) 'slice' must be a non-empty string"
                                ));
                            }
                            if !seen_ids.contains(l) {
                                return Err(format!(
                                    "{source_label}: inventory item #{idx} ({iid}) 'slice' {l:?} must match a slice id"
                                ));
                            }
                        }
                    }
                }
                _ => {}
            }
        }
    }
    if let Some(coverage) = obj.get("coverage").filter(|c| !c.is_null()) {
        let has_inventory = obj
            .get("inventory")
            .and_then(Value::as_array)
            .is_some_and(|items| !items.is_empty());
        validate_coverage(coverage, has_inventory, source_label)?;
    }
    Ok(())
}

pub fn partition_manifest_slices(
    manifest_data: &Value,
    active_sprint: Option<i64>,
) -> (Vec<Value>, Vec<Value>) {
    let slices = manifest_data
        .get("slices")
        .and_then(Value::as_array)
        .cloned()
        .unwrap_or_default();
    let Some(sp) = active_sprint else {
        return (slices, Vec::new());
    };
    let mut active = Vec::new();
    let mut deferred = Vec::new();
    for item in slices {
        let s = item.get("sprint").and_then(Value::as_i64).unwrap_or(1);
        if s <= sp {
            active.push(item);
        } else {
            deferred.push(item);
        }
    }
    (active, deferred)
}

pub fn summarize_inventory(manifest_data: &Value) -> (BTreeMap<String, usize>, Vec<String>) {
    let mut counts: BTreeMap<String, usize> = INVENTORY_STATUSES
        .iter()
        .map(|s| ((*s).to_string(), 0usize))
        .collect();
    let mut pending_ids = Vec::new();
    if let Some(inv) = manifest_data.get("inventory").and_then(Value::as_array) {
        for item in inv {
            let status = item.get("status").and_then(Value::as_str).unwrap_or("");
            if let Some(c) = counts.get_mut(status) {
                *c += 1;
            }
            if status == "pending" {
                if let Some(id) = item.get("id").and_then(Value::as_str) {
                    pending_ids.push(id.trim().to_string());
                }
            }
        }
    }
    (counts, pending_ids)
}

pub fn active_sme_blockers(manifest_data: &Value, active_slices: &[Value]) -> Vec<String> {
    let mut blockers = Vec::new();
    if manifest_data.get("sme_gate").and_then(Value::as_str) == Some("required") {
        blockers.push("manifest".to_string());
    }
    for item in active_slices {
        if item.get("sme_gate").and_then(Value::as_str) == Some("required") {
            let sid = item.get("id").and_then(Value::as_str).unwrap_or("").trim();
            blockers.push(format!("slice:{sid}"));
        }
    }
    blockers
}

fn append_manifest_scope_lines(
    lines: &mut Vec<String>,
    manifest_data: &Value,
    deferred_slices: &[Value],
    inv_counts: &BTreeMap<String, usize>,
    pending_ids: &[String],
    coverage_gaps: &[String],
) {
    if !deferred_slices.is_empty() {
        let mut deferred_ids = Vec::new();
        for item in deferred_slices {
            let sp = item.get("sprint").and_then(Value::as_i64).unwrap_or(1);
            let sid = item.get("id").and_then(Value::as_str).unwrap_or("").trim();
            let title = item.get("title").and_then(Value::as_str).unwrap_or("").trim();
            deferred_ids.push(sid.to_string());
            lines.push(format!("  [DEFERRED sprint {sp}] {sid}: {title}"));
        }
        lines.push(format!(
            "  (total scope incomplete: {} slice(s) remain deferred in later sprints: {})",
            deferred_ids.len(),
            deferred_ids.join(", ")
        ));
    }
    if manifest_data.get("inventory").is_some() {
        let parts: Vec<String> = INVENTORY_STATUSES
            .iter()
            .map(|s| format!("{s}={}", inv_counts.get(*s).copied().unwrap_or(0)))
            .collect();
        lines.push(format!("Inventory: {}", parts.join(", ")));
    }
    if !pending_ids.is_empty() {
        lines.push(format!(
            "[inventory gate failed] {} unclassified pending inventory item(s): {}",
            pending_ids.len(),
            pending_ids.join(", ")
        ));
    }
    if !coverage_gaps.is_empty() {
        lines.push(format!("[coverage gate failed] {} gap(s):", coverage_gaps.len()));
        lines.extend(coverage_gaps.iter().map(|gap| format!("  - {gap}")));
    }
}

pub fn build_scope_summary(
    manifest_rel: &str,
    manifest_data: &Value,
    active_sprint: Option<i64>,
    manifest_summary: Option<&Value>,
    sprint_source: Option<&str>,
) -> Value {
    let (active_slices, deferred_slices) = partition_manifest_slices(manifest_data, active_sprint);
    let deferred_ids: Vec<String> = deferred_slices
        .iter()
        .map(|i| i.get("id").and_then(Value::as_str).unwrap_or("").trim().to_string())
        .collect();
    let (inv_counts, pending_ids) = summarize_inventory(manifest_data);
    let sme_blockers = active_sme_blockers(manifest_data, &active_slices);
    let total_slices = manifest_data
        .get("slices")
        .and_then(Value::as_array)
        .map(|a| a.len())
        .unwrap_or(0);
    let mut obj = json!({
        "manifest": manifest_rel,
        "active_sprint": active_sprint,
        "passed_slices": manifest_summary.and_then(|s| s.get("passed")).and_then(Value::as_u64).unwrap_or(0),
        "active_slices": active_slices.len(),
        "total_slices": total_slices,
        "deferred_slices": deferred_ids,
        "scope_complete": manifest_summary.and_then(|s| s.get("scope_complete")).and_then(Value::as_bool).unwrap_or(false),
        "inventory_counts": inv_counts,
        "pending_inventory": pending_ids,
        "sme_gate_blocked": !sme_blockers.is_empty(),
        "sme_gate_blockers": sme_blockers,
    });
    if let Some(src) = sprint_source {
        obj.as_object_mut()
            .expect("checked invariant")
            .insert("active_sprint_source".to_string(), json!(src));
    }
    obj
}

pub fn evaluate_manifest(
    manifest_data: &Value,
    root: &Path,
    protect: &[String],
    minutes: f64,
    active_sprint: Option<i64>,
) -> (Option<i32>, String, Value) {
    let product = manifest_data
        .get("product")
        .and_then(Value::as_str)
        .unwrap_or("");
    let total_slices = manifest_data
        .get("slices")
        .and_then(Value::as_array)
        .map(|a| a.len())
        .unwrap_or(0);
    let (active_slices, deferred_slices) = partition_manifest_slices(manifest_data, active_sprint);
    let deferred_ids: Vec<String> = deferred_slices
        .iter()
        .map(|i| i.get("id").and_then(Value::as_str).unwrap_or("").trim().to_string())
        .collect();
    let (inv_counts, pending_ids) = summarize_inventory(manifest_data);
    let sme_blockers = active_sme_blockers(manifest_data, &active_slices);
    let coverage_gaps = coverage_gaps(manifest_data, root);

    let make_summary = |passed: usize, ready: bool, results: Vec<Value>| -> Value {
        let scope_complete = ready && deferred_ids.is_empty();
        let avg_score = if results.is_empty() {
            0.0
        } else {
            let sum: f64 = results
                .iter()
                .map(|r| r.get("score").and_then(Value::as_f64).unwrap_or(0.0))
                .sum();
            ((sum / results.len() as f64) * 10.0).round() / 10.0
        };
        json!({
            "product": product,
            "passed": passed,
            "total": active_slices.len(),
            "total_slices": total_slices,
            "active_sprint": active_sprint,
            "deferred_slices": deferred_ids,
            "ready": ready,
            "scope_complete": scope_complete,
            "avg_spec_score": avg_score,
            "sme_gate_blocked": !sme_blockers.is_empty(),
            "sme_gate_blockers": sme_blockers,
            "inventory_counts": inv_counts,
            "pending_inventory": pending_ids,
            "coverage_gaps": coverage_gaps,
            "slices": results,
        })
    };

    if !sme_blockers.is_empty() {
        let mut lines = vec![
            format!("[manifest blocked by sme_gate] Product: {product}"),
            format!("  {SME_GATE_MESSAGE} (blocked by: {})", sme_blockers.join(", ")),
        ];
        append_manifest_scope_lines(&mut lines, manifest_data, &deferred_slices, &inv_counts, &pending_ids, &coverage_gaps);
        return (Some(1), format!("{}\n", lines.join("\n")), make_summary(0, false, vec![]));
    }

    if let Some(sp) = active_sprint {
        if active_slices.is_empty() {
            let mut lines = vec![format!(
                "[manifest failed] no slices match active_sprint <= {sp} ({} deferred of {total_slices} total) for Product: {product}",
                deferred_ids.len()
            )];
            append_manifest_scope_lines(&mut lines, manifest_data, &deferred_slices, &inv_counts, &pending_ids, &coverage_gaps);
            return (Some(1), format!("{}\n", lines.join("\n")), make_summary(0, false, vec![]));
        }
    }

    let mut results: Vec<Value> = Vec::new();
    let mut first_failure: Option<(String, String, i32, String)> = None;
    let mut passed = 0usize;

    for item in &active_slices {
        let sid = item.get("id").and_then(Value::as_str).unwrap_or("").trim().to_string();
        let title = item.get("title").and_then(Value::as_str).unwrap_or("").trim().to_string();
        let cmd = item.get("check").and_then(Value::as_str).unwrap_or("").trim().to_string();
        let (s_code, s_out) = match feedback_check(&cmd, root, protect, minutes) {
            Ok(result) => result,
            Err(reason) => {
                let mut summary = make_summary(passed, false, results);
                summary["invalid_feedback"] = json!(true);
                return (Some(4), format!("Slice {sid}: {reason}"), summary);
            }
        };
        let tail_line = s_out
            .lines()
            .rev()
            .map(str::trim)
            .find(|l| !l.is_empty())
            .unwrap_or("");
        let slice_score = match s_code {
            Some(0) => 100,
            None => 0,
            Some(_) => 50,
        };
        let gap_to_100 = match s_code {
            Some(0) => String::new(),
            None => "timed out; optimize or fix hang".to_string(),
            Some(c) => {
                let tail_cap: String = tail_line.chars().take(160).collect();
                format!(
                    "exit {c}: {}",
                    if tail_cap.is_empty() {
                        "check failed"
                    } else {
                        &tail_cap
                    }
                )
            }
        };
        let mut entry = json!({
            "id": sid,
            "title": title,
            "exit": s_code,
            "passed": s_code == Some(0),
            "score": slice_score,
            "gap_to_100": gap_to_100,
            "output": s_out,
        });
        if item.get("sprint").is_some() || active_sprint.is_some() {
            entry.as_object_mut().expect("checked invariant").insert(
                "sprint".to_string(),
                json!(item.get("sprint").and_then(Value::as_i64).unwrap_or(1)),
            );
        }
        if s_code.is_none() {
            results.push(entry);
            let mut lines = vec![format!("[manifest timeout on {sid}] Product: {product}")];
            for r in &results {
                let tag = if r["passed"].as_bool().unwrap_or(false) {
                    "PASS".to_string()
                } else if r["exit"].is_null() {
                    "TIMEOUT".to_string()
                } else {
                    format!("FAIL exit {}", r["exit"])
                };
                lines.push(format!(
                    "  [{tag}] {} ({}/100): {}",
                    r["id"].as_str().unwrap_or(""),
                    r["score"],
                    r["title"].as_str().unwrap_or("")
                ));
            }
            append_manifest_scope_lines(&mut lines, manifest_data, &deferred_slices, &inv_counts, &pending_ids, &coverage_gaps);
            if !s_out.trim().is_empty() {
                lines.push(format!("\nTimed-out slice ({sid}) output:\n{s_out}"));
            }
            return (None, format!("{}\n", lines.join("\n")), make_summary(passed, false, results));
        }
        if s_code == Some(0) {
            passed += 1;
        } else if first_failure.is_none() {
            first_failure = Some((sid.clone(), title.clone(), s_code.unwrap_or(1), s_out.clone()));
        }
        results.push(entry);
    }

    let active_total = active_slices.len();
    let header = match active_sprint {
        Some(sp) if !deferred_ids.is_empty() => format!(
            "[manifest sprint {sp}: {passed}/{active_total} active slices green; {} deferred of {total_slices} total] Product: {product}",
            deferred_ids.len()
        ),
        Some(sp) => format!("[manifest sprint {sp}: {passed}/{active_total} slices green] Product: {product}"),
        None => format!("[manifest {passed}/{active_total} slices green] Product: {product}"),
    };
    let mut lines = vec![header];
    for r in &results {
        let tag = if r["passed"].as_bool().unwrap_or(false) {
            "PASS".to_string()
        } else {
            format!("FAIL exit {}", r["exit"])
        };
        let gap = r["gap_to_100"].as_str().unwrap_or("");
        let gap_suffix = if gap.is_empty() {
            String::new()
        } else {
            format!(" | left_to_100: {gap}")
        };
        lines.push(format!(
            "  [{tag}] {} ({}/100): {}{gap_suffix}",
            r["id"].as_str().unwrap_or(""),
            r["score"],
            r["title"].as_str().unwrap_or("")
        ));
    }
    append_manifest_scope_lines(&mut lines, manifest_data, &deferred_slices, &inv_counts, &pending_ids, &coverage_gaps);
    if let Some((fid, ftitle, fcode, fout)) = first_failure {
        lines.push(format!(
            "\nFirst failing slice ({fid} - {ftitle}):\n{}",
            fout.trim_end()
        ));
        let exit_val = if fcode == 0 { 1 } else { fcode };
        return (
            Some(exit_val),
            format!("{}\n", lines.join("\n")),
            make_summary(passed, false, results),
        );
    }
    if !pending_ids.is_empty() || !coverage_gaps.is_empty() {
        return (
            Some(1),
            format!("{}\n", lines.join("\n")),
            make_summary(passed, false, results),
        );
    }
    (
        Some(0),
        format!("{}\n", lines.join("\n")),
        make_summary(passed, true, results),
    )
}

pub fn init_manifest_file(
    path: &Path,
    product: &str,
    slices: Vec<Value>,
    force: bool,
) -> Result<Value, String> {
    if path.exists() && !force {
        return Err(format!(
            "manifest {} already exists (use --force to overwrite)",
            path.display()
        ));
    }
    let data = json!({
        "product": product,
        "sme_gate": "none",
        "slices": slices,
    });
    validate_manifest_value(&data, "manifest init")?;
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent).map_err(|e| format!("create dir failed: {e}"))?;
    }
    let text = format!("{}\n", serde_json::to_string_pretty(&data).unwrap_or_default());
    fs::write(path, text).map_err(|e| format!("write manifest failed: {e}"))?;
    Ok(data)
}

pub fn add_manifest_slice(path: &Path, slice: Value) -> Result<Value, String> {
    let raw = fs::read_to_string(path).map_err(|e| format!("read manifest failed: {e}"))?;
    let mut data: Value =
        serde_json::from_str(&raw).map_err(|e| format!("parse manifest failed: {e}"))?;
    let arr = data
        .as_object_mut()
        .and_then(|o| o.get_mut("slices"))
        .and_then(Value::as_array_mut)
        .ok_or_else(|| "manifest missing slices array".to_string())?;
    arr.push(slice);
    validate_manifest_value(&data, "manifest add")?;
    let text = format!("{}\n", serde_json::to_string_pretty(&data).unwrap_or_default());
    fs::write(path, text).map_err(|e| format!("write manifest failed: {e}"))?;
    Ok(data)
}

pub fn update_manifest_slice(
    path: &Path,
    slice_id: &str,
    title: Option<&str>,
    check: Option<&str>,
    sprint: Option<i64>,
    sme_gate: Option<&str>,
) -> Result<Value, String> {
    let raw = fs::read_to_string(path).map_err(|e| format!("read manifest failed: {e}"))?;
    let mut data: Value =
        serde_json::from_str(&raw).map_err(|e| format!("parse manifest failed: {e}"))?;
    let arr = data
        .as_object_mut()
        .and_then(|o| o.get_mut("slices"))
        .and_then(Value::as_array_mut)
        .ok_or_else(|| "manifest missing slices array".to_string())?;
    let mut found = false;
    for item in arr.iter_mut() {
        if item.get("id").and_then(Value::as_str).map(str::trim) == Some(slice_id.trim()) {
            let obj = item.as_object_mut().expect("checked invariant");
            if let Some(t) = title {
                obj.insert("title".to_string(), json!(t));
            }
            if let Some(c) = check {
                obj.insert("check".to_string(), json!(c));
            }
            if let Some(sp) = sprint {
                obj.insert("sprint".to_string(), json!(sp));
            }
            if let Some(sg) = sme_gate {
                obj.insert("sme_gate".to_string(), json!(sg));
            }
            found = true;
            break;
        }
    }
    if !found {
        return Err(format!("slice id {slice_id:?} not found in manifest"));
    }
    validate_manifest_value(&data, "manifest update")?;
    let text = format!("{}\n", serde_json::to_string_pretty(&data).unwrap_or_default());
    fs::write(path, text).map_err(|e| format!("write manifest failed: {e}"))?;
    Ok(data)
}
