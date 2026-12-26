use super::*;

const QUANTITATIVE_HINTS: &[&str] = &[
    "latency", "throughput", "p95", "p99", "fps", "memory", "size", "speed", "faster", "slower",
    "ms", "kb", "mb", "gb", "%", "ratio", "score", "accuracy", "f1", "auc", "rmse", "mae",
    "coverage", "bundle", "startup", "time", "duration", "cost",
];

fn is_quantitative_criterion(text: &str) -> bool {
    let low = text.to_ascii_lowercase();
    QUANTITATIVE_HINTS.iter().any(|h| low.contains(h))
}

pub fn validate_contract(contract: &Value) -> Result<(), String> {
    let Some(obj) = contract.as_object() else {
        return Err("contract must be a JSON object".to_string());
    };
    for k in ["goal", "constraints"] {
        let s = obj.get(k).and_then(Value::as_str).unwrap_or("").trim();
        if s.is_empty() {
            return Err(format!("contract requires non-empty '{k}' string"));
        }
    }
    if let Some(budget) = obj.get("budget") {
        let Some(bobj) = budget.as_object() else {
            return Err("contract.budget must be an object".to_string());
        };
        if let Some(mi) = bobj.get("max_iterations") {
            if mi.as_u64().map(|v| v == 0).unwrap_or(true) || mi.is_boolean() {
                return Err("contract.budget.max_iterations must be a positive integer".to_string());
            }
        }
        if let Some(mc) = bobj.get("max_cost_usd") {
            if !mc.as_f64().map(|v| v > 0.0 && v.is_finite()).unwrap_or(false) || mc.is_boolean() {
                return Err("contract.budget.max_cost_usd must be a positive number".to_string());
            }
        }
    }
    Ok(())
}

fn validate_frontmatter_scalar(field: &str, value: &str) -> Result<(), String> {
    if value.contains('\r') || value.contains('\n') {
        return Err(format!(
            "frontmatter field '{field}' must be single-line (contains CR/LF)"
        ));
    }
    if value.chars().any(char::is_control) {
        return Err(format!(
            "frontmatter field '{field}' contains forbidden control character(s)"
        ));
    }
    let trimmed = value.trim();
    if trimmed == "---"
        || trimmed.starts_with("--- ")
        || trimmed.starts_with("---\t")
        || trimmed.ends_with(" ---")
        || trimmed.contains(" --- ")
    {
        return Err(format!(
            "frontmatter field '{field}' must not contain frontmatter delimiter '---'"
        ));
    }
    Ok(())
}

fn validate_candidate_frontmatter(obj: &Map<String, Value>) -> Result<(), String> {
    for k in ["goal", "check", "protect"] {
        let raw = obj.get(k).and_then(Value::as_str).unwrap_or("");
        validate_frontmatter_scalar(k, raw)?;
        if raw.trim().is_empty() {
            return Err(format!("candidate requires non-empty '{k}' string"));
        }
    }
    for opt_k in ["fast_check", "manifest", "constraints"] {
        if let Some(v) = obj.get(opt_k) {
            if v.is_null() {
                continue;
            }
            let raw = v
                .as_str()
                .ok_or_else(|| format!("candidate.{opt_k} must be a string"))?;
            validate_frontmatter_scalar(opt_k, raw)?;
        }
    }
    Ok(())
}

pub fn validate_candidate(candidate: &Value, contract: &Value) -> Result<(), String> {
    let Some(obj) = candidate.as_object() else {
        return Err("candidate must be a JSON object".to_string());
    };
    validate_candidate_frontmatter(obj)?;
    let max_iter = obj
        .get("max_iterations")
        .and_then(Value::as_u64)
        .filter(|_| !obj.get("max_iterations").map(Value::is_boolean).unwrap_or(false))
        .unwrap_or(0);
    if max_iter < 1 {
        return Err("candidate.max_iterations must be a positive integer".to_string());
    }
    if let Some(cap) = contract
        .get("budget")
        .and_then(|b| b.get("max_iterations"))
        .and_then(Value::as_u64)
    {
        if max_iter > cap {
            return Err(format!(
                "candidate.max_iterations ({max_iter}) exceeds contract budget cap ({cap})"
            ));
        }
    }
    if let Some(cost_cap) = contract
        .get("budget")
        .and_then(|b| b.get("max_cost_usd"))
        .and_then(Value::as_f64)
    {
        if let Some(cand_cost) = obj.get("max_cost_usd").and_then(Value::as_f64) {
            if cand_cost > cost_cap {
                return Err(format!(
                    "candidate.max_cost_usd ({cand_cost}) exceeds contract budget cap ({cost_cap})"
                ));
            }
        }
    }

    let Some(criteria) = obj.get("criteria").and_then(Value::as_array) else {
        return Err("candidate requires a non-empty 'criteria' array".to_string());
    };
    if criteria.is_empty() {
        return Err("candidate requires a non-empty 'criteria' array".to_string());
    }
    let mut has_quantitative = false;
    for (idx, c) in criteria.iter().enumerate() {
        let Some(cobj) = c.as_object() else {
            return Err(format!("candidate.criteria[{idx}] must be an object"));
        };
        let desc = cobj
            .get("description")
            .or_else(|| cobj.get("text"))
            .and_then(Value::as_str)
            .unwrap_or("")
            .trim();
        let metric = cobj.get("metric").and_then(Value::as_str).unwrap_or("").trim();
        let combined = format!("{desc} {metric}");
        if combined.trim().is_empty() {
            return Err(format!(
                "candidate.criteria[{idx}] requires non-empty 'description' or 'metric'"
            ));
        }
        let anti_gaming = cobj.get("anti_gaming").and_then(Value::as_str).unwrap_or("").trim();
        if anti_gaming.is_empty() {
            return Err(format!(
                "candidate.criteria[{idx}] requires non-empty 'anti_gaming' explanation"
            ));
        }
        if is_quantitative_criterion(&combined) {
            has_quantitative = true;
            for qk in ["denominator", "workload"] {
                let v = cobj.get(qk).and_then(Value::as_str).unwrap_or("").trim();
                if v.is_empty() {
                    return Err(format!(
                        "quantitative candidate.criteria[{idx}] requires non-empty '{qk}'"
                    ));
                }
            }
            let sc = cobj
                .get("sample_count")
                .and_then(Value::as_u64)
                .filter(|_| !cobj.get("sample_count").map(Value::is_boolean).unwrap_or(false))
                .unwrap_or(0);
            if sc < 1 {
                return Err(format!(
                    "quantitative candidate.criteria[{idx}] requires sample_count >= 1"
                ));
            }
        }
    }

    // Milestones DAG + baseline requirement for quantitative goals
    if let Some(ms_val) = obj.get("milestones") {
        let Some(ms) = ms_val.as_array() else {
            return Err("candidate.milestones must be an array".to_string());
        };
        let mut ids: HashSet<String> = HashSet::new();
        let mut deps: HashMap<String, Vec<String>> = HashMap::new();
        let mut baseline_ids: HashSet<String> = HashSet::new();
        for (idx, m) in ms.iter().enumerate() {
            let Some(mobj) = m.as_object() else {
                return Err(format!("candidate.milestones[{idx}] must be an object"));
            };
            let id = mobj.get("id").and_then(Value::as_str).unwrap_or("").trim();
            if id.is_empty() || !ids.insert(id.to_string()) {
                return Err(format!(
                    "candidate.milestones[{idx}] requires unique non-empty 'id'"
                ));
            }
            if mobj.get("kind").and_then(Value::as_str) == Some("baseline")
                || id.to_ascii_lowercase().contains("baseline")
            {
                baseline_ids.insert(id.to_string());
            }
            let after: Vec<String> = mobj
                .get("after")
                .and_then(Value::as_array)
                .map(|a| {
                    a.iter()
                        .filter_map(Value::as_str)
                        .map(|s| s.trim().to_string())
                        .collect()
                })
                .unwrap_or_default();
            deps.insert(id.to_string(), after);
        }
        // Check unknown deps & cycles via DFS
        for (id, ds) in &deps {
            for d in ds {
                if !ids.contains(d) {
                    return Err(format!(
                        "candidate milestone {id:?} depends on unknown milestone {d:?}"
                    ));
                }
            }
        }
        let mut color: HashMap<&str, u8> = HashMap::new();
        for id in &ids {
            if color.get(id.as_str()).copied().unwrap_or(0) != 0 {
                continue;
            }
            let mut stack: Vec<(&str, usize)> = vec![(id.as_str(), 0)];
            color.insert(id.as_str(), 1);
            while let Some((node, idx)) = stack.last_mut() {
                let dlist = &deps[*node];
                if *idx < dlist.len() {
                    let next = dlist[*idx].as_str();
                    *idx += 1;
                    match color.get(next).copied().unwrap_or(0) {
                        1 => return Err(format!("candidate.milestones contains a cycle involving {next:?}")),
                        0 => {
                            color.insert(next, 1);
                            stack.push((next, 0));
                        }
                        _ => {}
                    }
                } else {
                    color.insert(*node, 2);
                    stack.pop();
                }
            }
        }
        if has_quantitative && !ms.is_empty() && baseline_ids.is_empty() {
            return Err(
                "quantitative candidate with milestones requires a baseline milestone".to_string(),
            );
        }
        if has_quantitative && !baseline_ids.is_empty() {
            let non_base_has_dep = ms.iter().any(|m| {
                let id = m.get("id").and_then(Value::as_str).unwrap_or("");
                if baseline_ids.contains(id) {
                    return false;
                }
                deps.get(id)
                    .map(|ds| ds.iter().any(|d| baseline_ids.contains(d)))
                    .unwrap_or(false)
            });
            if ms.len() > baseline_ids.len() && !non_base_has_dep {
                return Err(
                    "quantitative candidate requires at least one post-baseline milestone depending on a baseline milestone".to_string(),
                );
            }
        }
    }
    Ok(())
}

pub fn evaluate_consensus(reviews: &[Value]) -> Result<Value, String> {
    if reviews.len() < 3 {
        return Err("consensus requires at least 3 reviews from distinct lenses".to_string());
    }
    let mut seen_lenses: BTreeSet<String> = BTreeSet::new();
    let mut approve = 0usize;
    let mut revise = 0usize;
    let mut reject = 0usize;
    let mut evidence_requests: Vec<Value> = Vec::new();
    let mut minority_notes: Vec<Value> = Vec::new();

    for r in reviews {
        let lens = r.get("lens").and_then(Value::as_str).unwrap_or("").trim();
        if !PLAN_LENSES.contains(&lens) {
            return Err(format!("unknown review lens {lens:?}"));
        }
        if !seen_lenses.insert(lens.to_string()) {
            return Err(format!("duplicate review lens {lens:?}"));
        }
        let verdict = r.get("verdict").and_then(Value::as_str).unwrap_or("").trim();
        match verdict {
            "approve" => approve += 1,
            "revise" => revise += 1,
            "reject" => reject += 1,
            _ => return Err(format!("invalid review verdict {verdict:?} for lens {lens}")),
        }
        if let Some(reqs) = r.get("evidence_requests").and_then(Value::as_array) {
            for er in reqs {
                if !er.is_null() {
                    evidence_requests.push(json!({ "lens": lens, "request": er }));
                }
            }
        }
    }

    let outcome = if !evidence_requests.is_empty() {
        "needs_context"
    } else if approve >= 2 {
        "approved"
    } else if reject >= 2 {
        "rejected"
    } else {
        "revise"
    };

    if outcome == "approved" {
        for r in reviews {
            if r.get("verdict").and_then(Value::as_str) != Some("approve") {
                minority_notes.push(json!({
                    "lens": r["lens"],
                    "verdict": r["verdict"],
                    "rationale": r.get("rationale").or_else(|| r.get("summary")).cloned().unwrap_or(json!("")),
                    "issues": r.get("issues").cloned().unwrap_or(json!([])),
                }));
            }
        }
    }

    Ok(json!({
        "outcome": outcome,
        "votes": {
            "approve": approve,
            "revise": revise,
            "reject": reject,
        },
        "lenses": seen_lenses.into_iter().collect::<Vec<_>>(),
        "evidence_requests": evidence_requests,
        "minority_report": minority_notes,
    }))
}

fn build_goal_frontmatter(candidate: &Value, contract: &Value) -> Result<Vec<String>, String> {
    let req_str = |src: &Value, key: &str, label: &str| -> Result<String, String> {
        let raw = src
            .get(key)
            .and_then(Value::as_str)
            .ok_or_else(|| format!("{label} requires '{key}' string"))?;
        validate_frontmatter_scalar(key, raw)?;
        Ok(raw.trim().to_string())
    };
    let goal = req_str(candidate, "goal", "candidate")?;
    let check = req_str(candidate, "check", "candidate")?;
    let protect = req_str(candidate, "protect", "candidate")?;
    let constraints = req_str(contract, "constraints", "contract")?;
    let max_iter = candidate["max_iterations"].as_u64().unwrap_or(8);

    let mut fm = vec![
        "---".to_string(),
        format!("goal: {goal}"),
        format!("check: {check}"),
    ];
    for opt_k in ["fast_check", "manifest"] {
        if let Some(raw) = candidate.get(opt_k).and_then(Value::as_str) {
            validate_frontmatter_scalar(opt_k, raw)?;
            let clean = raw.trim();
            if !clean.is_empty() {
                fm.push(format!("{opt_k}: {clean}"));
            }
        }
    }
    fm.push(format!("protect: {protect}"));
    fm.push("protect_configs: true".to_string());
    fm.push("forbid_slop: true".to_string());
    fm.push(format!("max_iterations: {max_iter}"));
    if let Some(cost) = candidate.get("max_cost_usd").and_then(Value::as_f64) {
        fm.push(format!("max_cost_usd: {cost}"));
    }
    fm.push(format!("constraints: {constraints}"));
    fm.push("---".to_string());
    Ok(fm)
}

pub fn compile_goal_markdown(
    candidate: &Value,
    contract: &Value,
    consensus_val: Option<&Value>,
) -> Result<String, String> {
    validate_contract(contract)?;
    validate_candidate(candidate, contract)?;
    let fm = build_goal_frontmatter(candidate, contract)?;

    let mut body = vec![
        "# Working Plan".to_string(),
        String::new(),
        "## Acceptance Criteria".to_string(),
    ];
    if let Some(criteria) = candidate.get("criteria").and_then(Value::as_array) {
        for (i, c) in criteria.iter().enumerate() {
            let desc = c
                .get("description")
                .or_else(|| c.get("text"))
                .and_then(Value::as_str)
                .unwrap_or("");
            let ag = c.get("anti_gaming").and_then(Value::as_str).unwrap_or("");
            body.push(format!("{}. {} (anti-gaming: {})", i + 1, desc, ag));
        }
    }
    if let Some(ms) = candidate.get("milestones").and_then(Value::as_array) {
        if !ms.is_empty() {
            body.push(String::new());
            body.push("## Milestones".to_string());
            for m in ms {
                let id = m.get("id").and_then(Value::as_str).unwrap_or("");
                let title = m.get("title").and_then(Value::as_str).unwrap_or(id);
                body.push(format!("- **{id}**: {title}"));
            }
        }
    }
    if let Some(cons) = consensus_val {
        if let Some(mr) = cons.get("minority_report").and_then(Value::as_array) {
            if !mr.is_empty() {
                body.push(String::new());
                body.push("## Minority Review Notes".to_string());
                for item in mr {
                    body.push(format!(
                        "- [{} / {}]: {}",
                        item["lens"].as_str().unwrap_or(""),
                        item["verdict"].as_str().unwrap_or(""),
                        item["rationale"].as_str().unwrap_or("")
                    ));
                }
            }
        }
    }
    body.push(String::new());
    let rendered = format!("{}\n{}", fm.join("\n"), body.join("\n"));
    // Round-trip verify through parse_goal_text!
    parse_goal_text(&rendered, "compiled-goal")?;
    Ok(rendered)
}

pub fn run_plan_rounds<F>(
    contract: &Value,
    max_rounds: usize,
    mut round_provider: F,
) -> Result<Value, String>
where
    F: FnMut(usize, Option<&Value>) -> Result<(Value, Vec<Value>), String>,
{
    validate_contract(contract)?;
    let mut last_feedback: Option<Value> = None;
    let mut history: Vec<Value> = Vec::new();
    for round in 1..=max_rounds.max(1) {
        let (candidate, reviews) = round_provider(round, last_feedback.as_ref())?;
        validate_candidate(&candidate, contract)?;
        let cons = evaluate_consensus(&reviews)?;
        let outcome = cons["outcome"].as_str().unwrap_or("revise").to_string();
        history.push(json!({
            "round": round,
            "candidate": candidate,
            "reviews": reviews,
            "consensus": cons,
        }));
        if outcome == "approved" {
            let markdown = compile_goal_markdown(&candidate, contract, Some(&cons))?;
            return Ok(json!({
                "status": "approved",
                "rounds": round,
                "consensus": cons,
                "candidate": candidate,
                "goal_markdown": markdown,
                "history": history,
            }));
        }
        if outcome == "needs_context" {
            return Ok(json!({
                "status": "needs_context",
                "rounds": round,
                "consensus": cons,
                "evidence_requests": cons["evidence_requests"],
                "history": history,
            }));
        }
        if outcome == "rejected" {
            return Ok(json!({
                "status": "rejected",
                "rounds": round,
                "consensus": cons,
                "history": history,
            }));
        }
        last_feedback = Some(cons);
    }
    Ok(json!({
        "status": "max_rounds_exceeded",
        "rounds": max_rounds.max(1),
        "history": history,
    }))
}
