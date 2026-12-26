use serde::Deserialize;
use serde_json::{json, Value};

#[derive(Deserialize)]
struct Comparison {
    delivered: Value,
    proposal: Value,
    result: Value,
    exit_code: i32,
}

fn text<'a>(decision: &'a Value, key: &str) -> Result<&'a str, String> {
    decision[key]
        .as_str()
        .ok_or_else(|| format!("missing or invalid decision field: {key}"))
}

fn production_status(result: &Value, model: &str, exit_code: i32) -> Option<&'static str> {
    let run_id = result["run_id"].as_str().filter(|id| !id.is_empty())?;
    let reported = result["model"].as_str()?;
    if reported != model
        && !result["provider"].as_str().is_some_and(|provider| {
            model
                .strip_prefix(provider)
                .and_then(|rest| rest.strip_prefix('/'))
                == Some(reported)
        })
    {
        return None;
    }
    let mut latest = None;
    let mut failed = false;
    let mut passed = false;
    for gate in result["gate_verdicts"].as_array()? {
        if gate["run_id"].as_str() != Some(run_id) {
            continue;
        }
        let number = &gate["attempt"];
        let Some(attempt) = number
            .as_i64()
            .map(i128::from)
            .or_else(|| number.as_u64().map(i128::from))
        else {
            continue;
        };
        if latest.is_some_and(|previous| attempt < previous) {
            continue;
        }
        if latest != Some(attempt) {
            latest = Some(attempt);
            failed = false;
            passed = true;
        }
        let ok = gate["ok"].as_bool();
        failed |= ok == Some(false);
        passed &= ok == Some(true) && gate["exit_code"].as_i64() == Some(0);
    }
    if failed {
        Some("failed")
    } else if passed
        && exit_code == 0
        && result["ok"].as_bool() == Some(true)
        && result["status"].as_str() == Some("success")
    {
        Some("passed")
    } else {
        None
    }
}

fn compare(input: Comparison) -> Result<Value, String> {
    let Comparison {
        delivered,
        proposal,
        result,
        exit_code,
    } = input;
    if text(&delivered, "lane")? != text(&proposal, "lane")? {
        return Err("shadow must cover the same lane".into());
    }
    let mut same = true;
    for key in ["model", "ref", "profile", "arm"] {
        same &= text(&delivered, key)? == text(&proposal, key)?;
    }
    let probability = |decision: &Value| {
        decision["confidence"]
            .as_f64()
            .filter(|p| (0.0..=1.0).contains(p))
            .ok_or("confidence must be a probability")
    };
    let delta = probability(&proposal)? - probability(&delivered)?;
    let status = production_status(&result, text(&delivered, "model")?, exit_code);
    Ok(json!({
        "production": delivered, "shadow": proposal, "same_decision": same,
        "historical_probability_delta": delta, "production_status": status,
        "shadow_executed": false, "shadow_status": null,
    }))
}

pub(crate) fn from_stdin() -> Result<Value, String> {
    compare(serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?)
}
