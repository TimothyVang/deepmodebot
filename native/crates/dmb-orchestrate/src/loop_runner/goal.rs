use super::*;

#[derive(Debug, Clone)]
pub struct ParsedGoal {
    pub fields: BTreeMap<String, String>,
    pub frontmatter_sha256: String,
    pub body: String,
}

pub fn parse_bool_field(
    fields: &BTreeMap<String, String>,
    key: &str,
    default: bool,
    goal_label: &str,
) -> Result<bool, String> {
    let Some(raw) = fields.get(key) else {
        return Ok(default);
    };
    if raw.is_empty() {
        return Ok(default);
    }
    match raw.trim().to_ascii_lowercase().as_str() {
        "true" | "yes" | "1" => Ok(true),
        "false" | "no" | "0" => Ok(false),
        _ => Err(format!("{goal_label}: {key} must be true or false")),
    }
}

fn parse_frontmatter_fields(fm_raw: &str, goal_label: &str) -> Result<BTreeMap<String, String>, String> {
    let mut fields: BTreeMap<String, String> = BTreeMap::new();
    for line in fm_raw.lines() {
        if line.trim_start().starts_with('#') {
            continue;
        }
        let Some((k, v)) = line.split_once(':') else {
            continue;
        };
        let key = k.trim().to_string();
        if fields.contains_key(&key) {
            return Err(format!("{goal_label}: duplicate frontmatter key '{key}'"));
        }
        let mut val = v.trim().to_string();
        if val.len() >= 2
            && ((val.starts_with('"') && val.ends_with('"'))
                || (val.starts_with('\'') && val.ends_with('\'')))
        {
            val = val[1..val.len() - 1].to_string();
        }
        fields.insert(key, val);
    }
    Ok(fields)
}

pub fn parse_goal_text(text: &str, goal_label: &str) -> Result<ParsedGoal, String> {
    let Some(caps) = frontmatter_re().captures(text) else {
        return Err(format!("{goal_label}: missing frontmatter"));
    };
    let fm_raw = caps.get(1).map(|m| m.as_str()).unwrap_or("");
    let body = text[caps.get(0).expect("regex capture group").end()..].to_string();
    let fields = parse_frontmatter_fields(fm_raw, goal_label)?;
    DeliveryTarget::from_fields(&fields).map_err(|err| format!("{goal_label}: {err}"))?;
    let missing: Vec<&str> = REQUIRED_GOAL_FIELDS
        .iter()
        .copied()
        .filter(|k| fields.get(*k).map(|v| v.is_empty()).unwrap_or(true))
        .collect();
    if !missing.is_empty() {
        return Err(format!("{goal_label}: frontmatter needs {}", missing.join(", ")));
    }
    let max_iter_s = fields.get("max_iterations").map(String::as_str).unwrap_or("");
    if !is_uint_str(max_iter_s) || max_iter_s.parse::<usize>().unwrap_or(0) < 1 {
        return Err(format!("{goal_label}: max_iterations must be a positive integer"));
    }
    let stall_s = fields.get("stall_after").map(String::as_str).unwrap_or("3");
    if !is_uint_str(stall_s) || stall_s.parse::<usize>().unwrap_or(0) < 1 {
        return Err(format!("{goal_label}: stall_after must be a positive integer"));
    }
    for (k, default) in [
        ("iteration_minutes", "60"),
        ("check_minutes", "15"),
        ("fast_check_minutes", "5"),
    ] {
        let val = fields.get(k).map(String::as_str).unwrap_or(default);
        let parsed = val.parse::<f64>().unwrap_or(f64::NAN);
        if !(parsed > 0.0 && parsed.is_finite()) {
            return Err(format!("{goal_label}: {k} must be a positive finite number"));
        }
    }
    if let Some(cost_raw) = fields.get("max_cost_usd").filter(|s| !s.trim().is_empty()) {
        parse_positive_cost_usd(cost_raw, &format!("{goal_label}: max_cost_usd"))?;
    }
    for (k, default) in [
        ("forbid_slop", true),
        ("forbid_reward_hacks", true),
        ("protect_configs", true),
        ("revert_on_fail", false),
    ] {
        parse_bool_field(&fields, k, default, goal_label)?;
    }
    let retries = fields.get("rate_limit_retries").map(String::as_str).unwrap_or("2");
    if !is_uint_str(retries) {
        return Err(format!(
            "{goal_label}: rate_limit_retries must be a non-negative integer"
        ));
    }
    let cooldown = fields
        .get("cooldown_seconds")
        .map(String::as_str)
        .unwrap_or("0")
        .parse::<f64>()
        .unwrap_or(f64::NAN);
    if !(cooldown >= 0.0 && cooldown.is_finite()) {
        return Err(format!(
            "{goal_label}: cooldown_seconds must be a non-negative finite number"
        ));
    }
    let backoff = fields
        .get("rate_limit_backoff_seconds")
        .map(String::as_str)
        .unwrap_or("60")
        .parse::<f64>()
        .unwrap_or(f64::NAN);
    if !(backoff > 0.0 && backoff.is_finite()) {
        return Err(format!(
            "{goal_label}: rate_limit_backoff_seconds must be a positive finite number"
        ));
    }
    loop_state::validate_fields(&fields, goal_label)?;
    for args_key in [
        "harness_args",
        "escalate_harness_args",
        "fallback_harness_args",
        "reward_artifacts",
        "reward_references",
        "reward_producers",
    ] {
        if let Some(raw) = fields.get(args_key) {
            if let Err(err) = shlex_split(raw) {
                return Err(format!(
                    "{goal_label}: {args_key} has invalid shell quoting: {err}"
                ));
            }
        }
    }
    if let Some(ea) = fields.get("escalate_after") {
        if !is_uint_str(ea) || ea.parse::<usize>().unwrap_or(0) < 1 {
            return Err(format!("{goal_label}: escalate_after must be a positive integer"));
        }
        if fields
            .get("escalate_harness_args")
            .map(|s| s.trim().is_empty())
            .unwrap_or(true)
        {
            return Err(format!(
                "{goal_label}: escalate_after requires escalate_harness_args"
            ));
        }
    } else if fields.contains_key("escalate_harness_args") {
        return Err(format!(
            "{goal_label}: escalate_harness_args requires escalate_after"
        ));
    }
    if let Some(fb) = fields.get("fallback_harness_args") {
        if fb.trim().is_empty() {
            return Err(format!("{goal_label}: fallback_harness_args must not be empty"));
        }
    }
    if let Some(ce) = fields.get("checkpoint_every") {
        if !is_uint_str(ce) || ce.parse::<usize>().unwrap_or(0) < 1 {
            return Err(format!("{goal_label}: checkpoint_every must be a positive integer"));
        }
    }
    if let Some(sp) = fields.get("active_sprint") {
        if !is_uint_str(sp) || sp.parse::<usize>().unwrap_or(0) < 1 {
            return Err(format!("{goal_label}: active_sprint must be a positive integer"));
        }
    }
    if let Some(mode) = fields.get("mode") {
        let m = mode.trim().to_ascii_lowercase();
        if m != "repair" && m != "improve" {
            return Err(format!("{goal_label}: mode must be repair or improve"));
        }
    }
    if let Some(cycles) = fields.get("cycles") {
        if !is_uint_str(cycles) || cycles.parse::<usize>().unwrap_or(0) < 1 {
            return Err(format!("{goal_label}: cycles must be a positive integer"));
        }
    }
    let has_r_art = fields
        .get("reward_artifacts")
        .map(|s| !s.trim().is_empty())
        .unwrap_or(false);
    let has_r_ref = fields
        .get("reward_references")
        .map(|s| !s.trim().is_empty())
        .unwrap_or(false);
    let has_r_prod = fields
        .get("reward_producers")
        .map(|s| !s.trim().is_empty())
        .unwrap_or(false);
    if (has_r_ref || has_r_prod) && !has_r_art {
        return Err(format!(
            "{goal_label}: reward_references and reward_producers require reward_artifacts"
        ));
    }
    Ok(ParsedGoal {
        fields,
        frontmatter_sha256: sha256_hex(fm_raw.as_bytes()),
        body,
    })
}

pub fn parse_goal(goal_path: &Path) -> Result<ParsedGoal, String> {
    let text = fs::read_to_string(goal_path)
        .map_err(|e| format!("{}: failed to read goal file: {e}", goal_path.display()))?;
    parse_goal_text(&text, &goal_path.display().to_string())
}
