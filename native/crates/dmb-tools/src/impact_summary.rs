use dmb_core::paths::real_path;
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::Path;

fn number(value: &Value, field: &str) -> Result<f64, String> {
    value
        .as_f64()
        .filter(|n| n.is_finite() && *n >= 0.0)
        .ok_or_else(|| format!("invalid measurement: {field}"))
}

fn count(value: &Value, field: &str) -> Result<u64, String> {
    value
        .as_u64()
        .ok_or_else(|| format!("invalid measurement: {field}"))
}

fn add_count(total: &mut u64, value: u64, field: &str) -> Result<(), String> {
    *total = total
        .checked_add(value)
        .ok_or_else(|| format!("measurement overflow: {field}"))?;
    Ok(())
}

fn sum(values: impl IntoIterator<Item = f64>, field: &str) -> Result<f64, String> {
    let total: f64 = values.into_iter().sum();
    if total.is_finite() {
        Ok(total)
    } else {
        Err(format!("measurement overflow: {field}"))
    }
}

#[derive(Clone, Copy)]
enum Total {
    Integer(u64),
    Fractional(f64),
}

impl Default for Total {
    fn default() -> Self {
        Self::Integer(0)
    }
}

impl Total {
    fn add(&mut self, value: &Value, field: &str) -> Result<(), String> {
        if let (Self::Integer(total), Some(integer)) = (&mut *self, value.as_u64()) {
            return add_count(total, integer, field);
        }
        let previous = match *self {
            Self::Integer(integer) => integer as f64,
            Self::Fractional(float) => float,
        };
        *self = Self::Fractional(sum([previous, number(value, field)?], field)?);
        Ok(())
    }

    fn json(self) -> Value {
        match self {
            Self::Integer(integer) => json!(integer),
            Self::Fractional(float) => json!(float),
        }
    }
}

fn hourly_rate(passed: usize, seconds: f64, complete: bool) -> Result<Option<f64>, String> {
    if !complete || seconds == 0.0 {
        return Ok(None);
    }
    let rate = 3600.0 * passed as f64 / seconds;
    if !rate.is_finite() {
        return Err("measurement overflow: hourly rate".into());
    }
    Ok(Some(rate))
}

#[derive(Default)]
struct Measurements {
    tokens: u64,
    token_rows: usize,
    cost: Total,
    cost_rows: usize,
    verification: Total,
    verification_rows: usize,
}

impl Measurements {
    fn observe(&mut self, row: &Value) -> Result<(), String> {
        if !row["tokens"].is_null() {
            add_count(&mut self.tokens, count(&row["tokens"], "tokens")?, "tokens")?;
            self.token_rows += 1;
        }
        if !row["cost"].is_null() {
            self.cost.add(&row["cost"], "cost")?;
            self.cost_rows += 1;
        }
        if !row["verification_seconds"].is_null() {
            self.verification
                .add(&row["verification_seconds"], "verification_seconds")?;
            self.verification_rows += 1;
        }
        Ok(())
    }
}

const EFFORT_SECONDS: [&str; 3] = ["active_seconds", "review_seconds", "rework_seconds"];

fn parse_effort(note: &Value) -> Result<([f64; 3], u64, u64), String> {
    if !note.as_object().is_some_and(|fields| {
        fields.len() == 5
            && EFFORT_SECONDS
                .into_iter()
                .chain(["correction_turns", "interventions"])
                .all(|key| fields.contains_key(key))
    }) {
        return Err("record every effort field, using explicit zero for no intervention".into());
    }
    let [active, review, rework] = EFFORT_SECONDS;
    Ok((
        [
            number(&note[active], active)?,
            number(&note[review], review)?,
            number(&note[rework], rework)?,
        ],
        count(&note["correction_turns"], "correction_turns")?,
        count(&note["interventions"], "interventions")?,
    ))
}

fn effort<'a>(
    rows: impl Iterator<Item = &'a Value>,
    notes: &serde_json::Map<String, Value>,
    passed: usize,
    assigned: usize,
) -> Result<Value, String> {
    let mut seconds = [0.0; 3];
    let mut corrections = 0;
    let mut interventions = 0;
    let mut recorded = 0;
    for row in rows {
        let id = row["attempt"].as_str().ok_or("missing attempt ID")?;
        let Some(note) = notes.get(id) else { continue };
        let (timing, turns, manual) = parse_effort(note)?;
        for ((total, elapsed), key) in seconds.iter_mut().zip(timing).zip(EFFORT_SECONDS) {
            *total = sum([*total, elapsed], key)?;
        }
        add_count(&mut corrections, turns, "correction_turns")?;
        add_count(&mut interventions, manual, "interventions")?;
        recorded += 1;
    }
    let total = sum(seconds, "operator seconds")?;
    let complete = recorded == assigned;
    Ok(
        json!({"active_seconds":seconds[0],"review_seconds":seconds[1],"rework_seconds":seconds[2],
        "correction_turns":corrections,"interventions":interventions,"recorded":recorded,"complete":complete,
        "corrections_per_verified":(complete && passed > 0).then(|| corrections as f64 / passed as f64),
        "accepted_per_operator_hour":hourly_rate(passed, total, complete)?}),
    )
}

#[derive(Default)]
struct Arm<'a> {
    statuses: BTreeMap<&'a str, usize>,
    successes: BTreeMap<&'a str, usize>,
    retried: BTreeSet<&'a str>,
    first: usize,
    first_passed: usize,
    durations: Vec<f64>,
    counts: [u64; 4],
    measurements: Measurements,
}

impl<'a> Arm<'a> {
    fn observe(&mut self, row: &'a Value) -> Result<(), String> {
        let status = row["status"].as_str().ok_or("missing attempt status")?;
        let task = row["task"].as_str().ok_or("missing task ID")?;
        let first = count(&row["trial"], "trial")? == 1;
        *self.statuses.entry(status).or_default() += 1;
        self.first += usize::from(first);
        self.first_passed += usize::from(first && status == "passed");
        if status == "passed" {
            *self.successes.entry(task).or_default() += 1;
        }
        if !row["wall_seconds"].is_null() {
            self.durations
                .push(number(&row["wall_seconds"], "wall_seconds")?);
        }
        for (total, field) in
            self.counts
                .iter_mut()
                .zip(["tool_calls", "helper_calls", "retries", "tool_denials"])
        {
            if let Some(value) = row.get(field) {
                let value = count(value, field)?;
                add_count(total, value, field)?;
                if field == "retries" && value != 0 {
                    self.retried.insert(task);
                }
            }
        }
        self.measurements.observe(row)
    }
}

fn summarize<'a>(
    rows: impl Iterator<Item = &'a Value> + Clone,
    notes: &serde_json::Map<String, Value>,
) -> Result<Value, String> {
    let mut arm = Arm::default();
    let mut assigned = 0;
    for row in rows.clone() {
        arm.observe(row)?;
        assigned += 1;
    }
    if arm.first == 0 {
        return Err("impact arm has no first trials".into());
    }
    arm.durations.sort_unstable_by(f64::total_cmp);
    let timed = arm.durations.len();
    let total = sum(arm.durations.iter().copied(), "worker_seconds")?;
    let passed = arm.statuses.get("passed").copied().unwrap_or(0);
    let m = arm.measurements;
    let tokens = (m.token_rows == assigned).then_some(m.tokens);
    let median = (timed > 0).then(|| {
        let lo = arm.durations[(timed - 1) / 2];
        let hi = arm.durations[timed / 2];
        lo.midpoint(hi)
    });
    let percentile = (timed > 0).then(|| arm.durations[timed - timed / 20 - 1]);
    Ok(
        json!({"assigned":assigned,"statuses":arm.statuses,"pass_rate":passed as f64 / assigned as f64,
        "first_run":arm.first_passed as f64 / arm.first as f64,
        "all_three":arm.successes.values().filter(|&&n| n == 3).count() as f64 / arm.first as f64,
        "observed_cost":(m.cost_rows > 0).then(|| m.cost.json()),"observed_tokens":(m.token_rows > 0).then_some(m.tokens),
        "observed_verification_seconds":(m.verification_rows > 0).then(|| m.verification.json()),
        "timed":timed,"worker_seconds":total,"p50_seconds":median,"p95_seconds":percentile,
        "accepted_per_worker_hour":hourly_rate(passed, total, timed == assigned)?,
        "tool_calls":arm.counts[0],"helper_calls":arm.counts[1],"retries":arm.counts[2],"tool_denials":arm.counts[3],
        "cost_estimate":(m.cost_rows == assigned).then(|| m.cost.json()),
        "verification_seconds":(m.verification_rows == assigned).then(|| m.verification.json()),"tokens":tokens,
        "tokens_per_verified":tokens.filter(|_| passed > 0).map(|n| n as f64 / passed as f64),
        "retried_tasks":arm.retried.len(),"effort":effort(rows,notes,passed,assigned)?}),
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn impact_effort_write_binds_attempt_and_never_replaces_notes() {
        let root = std::env::temp_dir().join(format!("dmb-effort-{}", uuid::Uuid::new_v4()));
        struct Cleanup(std::path::PathBuf);
        impl Drop for Cleanup {
            fn drop(&mut self) {
                let _ = fs::remove_dir_all(&self.0);
            }
        }
        let _cleanup = Cleanup(root.clone());
        let run = root.join(".scratch/impact").join(if cfg!(windows) { "RUN" } else { "run" });
        let attempt = run.join("a001");
        fs::create_dir_all(&attempt).unwrap();
        let plan = r#"{"assignments":[{"attempt":"a001","arm":"baseline"}]}"#;
        let digest = dmb_core::crypto::sha256_hex(plan.as_bytes());
        fs::write(run.join("digest.json"), json!(digest).to_string()).unwrap();
        let started = |arm| json!({"attempt":"a001","manifest":digest,"arm":arm}).to_string();
        let packet = json!({"run_id":"run","attempt":"a001","expected_plan_json":plan});
        let mut note = json!({"active_seconds":0.5,"review_seconds":0,"rework_seconds":0,
            "correction_turns":2,"interventions":0});
        let path = attempt.join("effort.json");
        fs::write(attempt.join("started.json"), started("candidate")).unwrap();
        assert!(write_effort(&root, &packet, &note)
            .unwrap_err()
            .contains("pinned assignment"));
        assert!(!path.exists());
        fs::write(attempt.join("started.json"), started("baseline")).unwrap();
        write_effort(&root, &packet, &note).unwrap();
        let original = fs::read(&path).unwrap();
        let persisted: Value = serde_json::from_slice(&original).unwrap();
        assert_eq!(persisted["manifest"], digest);
        assert_eq!(persisted["attempt"], "a001");
        assert_eq!(persisted["active_seconds"], 0.5);
        note["active_seconds"] = json!(1);
        assert!(write_effort(&root, &packet, &note)
            .unwrap_err()
            .contains("publishing effort note"));
        assert_eq!(fs::read(path).unwrap(), original);
        assert_eq!(fs::read_dir(&attempt).unwrap().count(), 2);
        let ambiguous = r#"{"assignments":[{"attempt":"a001","arm":"baseline"},{"attempt":"a001","arm":"candidate"}]}"#;
        let digest = dmb_core::crypto::sha256_hex(ambiguous.as_bytes());
        fs::write(run.join("digest.json"), json!(digest).to_string()).unwrap();
        fs::write(
            attempt.join("started.json"),
            json!({"attempt":"a001","manifest":digest,"arm":"baseline"}).to_string(),
        )
        .unwrap();
        let packet = json!({"run_id":"run","attempt":"a001","expected_plan_json":ambiguous});
        assert_eq!(
            write_effort(&root, &packet, &note).unwrap_err(),
            "duplicate pinned attempt ID"
        );
    }

    #[test]
    fn impact_effort_rejects_misspelled_fields_fractional_counts_and_boolean_time() {
        let note = json!({"active_seconds":0.5, "review_seconds":0, "rework_seconds":0,
            "correction_turns":2, "interventions":0});
        assert_eq!(parse_effort(&note).unwrap(), ([0.5, 0.0, 0.0], 2, 0));
        let mut bad = note.clone();
        bad["intervention"] = bad
            .as_object_mut()
            .unwrap()
            .remove("interventions")
            .unwrap();
        assert!(parse_effort(&bad)
            .unwrap_err()
            .contains("every effort field"));
        let mut bad = note.clone();
        bad["correction_turns"] = json!(1.5);
        assert!(parse_effort(&bad).unwrap_err().contains("correction_turns"));
        let mut bad = note;
        bad["active_seconds"] = json!(false);
        assert!(parse_effort(&bad).unwrap_err().contains("active_seconds"));
    }

    #[test]
    fn impact_bootstrap_rejects_missing_and_repeated_pairs() {
        let mut rows = Vec::new();
        for task in ["z", "a"] {
            for arm in ["baseline", "candidate"] {
                for trial in 1..=3 {
                    let status = if task == "z" && arm == "candidate" {
                        "passed"
                    } else {
                        "failed"
                    };
                    rows.push(json!({"task":task,"arm":arm,"trial":trial,"status":status}));
                }
            }
        }
        assert_eq!(paired_population(rows.iter()).unwrap(), [3, 0]);
        assert!(paired_population(rows[..11].iter())
            .unwrap_err()
            .contains("three trials"));
        rows[11]["trial"] = json!(1);
        assert!(paired_population(rows.iter())
            .unwrap_err()
            .contains("duplicate paired trial"));
    }

    #[test]
    fn impact_admission_requires_an_explicit_plan_mode() {
        let mut plan = json!({"settings":{},"assignments":[{"attempt":"a"}]});
        let mut record = json!({"attempt":"a","manifest":crate::review_score::digest(&plan),
            "status":"passed","exit":0,"contaminated":false,"oracle_passed":true,"wall_seconds":1});
        assert_eq!(
            attempt_indexes(
                &plan,
                &[record.clone()],
                &crate::review_score::digest(&plan)
            )
            .unwrap_err(),
            "invalid impact plan mode"
        );
        plan["settings"] = json!({"mode":"agent","model":"provider/model"});
        record["manifest"] = json!(crate::review_score::digest(&plan));
        assert!(attempt_indexes(
            &plan,
            &[record.clone()],
            &crate::review_score::digest(&plan)
        )
        .unwrap_err()
        .contains("model drift"));
        record["models"] = json!(["provider/model"]);
        assert_eq!(
            attempt_indexes(&plan, &[record], &crate::review_score::digest(&plan)).unwrap(),
            BTreeMap::from([("a", 0)])
        );
    }

    #[test]
    fn impact_summary_preserves_integer_totals_and_subnormal_median() {
        let smallest = f64::from_bits(1);
        let rows = [
            json!({"attempt":"a","task":"t","trial":1,"status":"failed","wall_seconds":smallest,"cost":9007199254740993_u64}),
            json!({"attempt":"b","task":"t","trial":2,"status":"missing","cost":1}),
        ];
        let result = summarize(rows.iter(), &Default::default()).unwrap();
        assert_eq!(result["cost_estimate"], json!(9007199254740994_u64));
        assert_eq!(result["p50_seconds"].as_f64(), Some(smallest));
        assert!(result["accepted_per_worker_hour"].is_null());
        let mut completed = rows[0].clone();
        completed["status"] = json!("passed");
        assert!(summarize(std::iter::once(&completed), &Default::default())
            .unwrap_err()
            .contains("hourly rate"));
    }
}

fn complete_tokens(group: &Value) -> Result<Option<u64>, String> {
    let rows = group.as_array().ok_or("expected rows in token group")?;
    let mut total = 0;
    let mut complete = !rows.is_empty();
    for row in rows {
        if row["tokens"].is_null() {
            complete = false;
        } else {
            add_count(&mut total, count(&row["tokens"], "tokens")?, "tokens")?;
        }
    }
    Ok(complete.then_some(total))
}

fn attempt_id(row: &Value) -> Result<&str, String> {
    row["attempt"]
        .as_str()
        .ok_or_else(|| "missing attempt ID".into())
}

fn validate_attempt(
    record: &Value,
    assignment: &Value,
    model: Option<&str>,
    id: &str,
) -> Result<(), String> {
    let identity = assignment.as_object().ok_or("invalid assignment")?;
    if identity
        .iter()
        .any(|(key, value)| record.get(key) != Some(value))
    {
        return Err(format!("arm/task identity changed for {id}"));
    }
    match record["status"].as_str() {
        Some("abandoned") => return Ok(()),
        Some("passed" | "failed" | "blocked" | "error" | "contaminated" | "model_drift") => (),
        _ => return Err(format!("invalid terminal status for {id}")),
    }
    number(&record["wall_seconds"], "wall_seconds")
        .map_err(|_| format!("invalid elapsed time: {id}"))?;
    if record["status"] == "passed" {
        if let Some(model) = model {
            if !matches!(record["models"].as_array().map(Vec::as_slice), Some([observed]) if observed == model)
            {
                return Err(format!("model drift in successful attempt: {id}"));
            }
        }
        if record["exit"].as_i64() != Some(0)
            || record["contaminated"] != false
            || record["oracle_passed"] != true
        {
            return Err(format!("inconsistent claimed success: {id}"));
        }
    }
    Ok(())
}

fn attempt_indexes<'a>(
    plan: &Value,
    records: &'a [Value],
    binding: &str,
) -> Result<BTreeMap<&'a str, usize>, String> {
    let settings = &plan["settings"];
    let model = match settings["mode"].as_str() {
        Some("controls") => None,
        Some("agent") => Some(
            settings["model"]
                .as_str()
                .filter(|model| !model.is_empty())
                .ok_or("missing plan model")?,
        ),
        _ => return Err("invalid impact plan mode".into()),
    };
    let assignments = plan["assignments"]
        .as_array()
        .ok_or("expected impact assignments")?;
    let mut expected = BTreeMap::new();
    for row in assignments {
        if expected.insert(attempt_id(row)?, row).is_some() {
            return Err("duplicate attempt in impact plan".into());
        }
    }
    let mut indexed = BTreeMap::new();
    for (index, record) in records.iter().enumerate() {
        let id = attempt_id(record)?;
        let unbound = || format!("duplicate, foreign or unbound attempt: {id}");
        let assignment = expected.get(id).ok_or_else(unbound)?;
        if record["manifest"] != binding || indexed.insert(id, index).is_some() {
            return Err(unbound());
        }
        validate_attempt(record, assignment, model, id)?;
    }
    Ok(indexed)
}

fn report_elapsed<'a>(rows: impl Iterator<Item = &'a Value>) -> Result<Option<f64>, String> {
    let mut range: Option<(f64, f64)> = None;
    for row in rows.filter(|row| row.get("ended").is_some()) {
        let start = number(&row["started"], "started")?;
        let end = number(&row["ended"], "ended")?;
        range = Some(range.map_or((start, end), |(lo, hi)| (lo.min(start), hi.max(end))));
    }
    Ok(range.map(|(lo, hi)| hi - lo))
}

fn paired_population<'a>(rows: impl Iterator<Item = &'a Value>) -> Result<Vec<i64>, String> {
    let mut tasks = BTreeMap::new();
    let mut pairs = Vec::new();
    for row in rows {
        let task = row["task"].as_str().ok_or("missing task ID")?;
        let trial = row["trial"]
            .as_u64()
            .filter(|trial| (1..=3).contains(trial))
            .ok_or("expected trial 1, 2, or 3")?;
        let (offset, direction) = match row["arm"].as_str() {
            Some("baseline") => (0, -1),
            Some("candidate") => (3, 1),
            _ => return Err("invalid impact assignment arm".into()),
        };
        let next = pairs.len();
        let index = *tasks.entry(task).or_insert(next);
        if index == next {
            pairs.push((0u8, 0i64));
        }
        let (seen, difference) = &mut pairs[index];
        let bit = 1 << (offset + trial - 1);
        if *seen & bit != 0 {
            return Err(format!("duplicate paired trial for {task}"));
        }
        *seen |= bit;
        if row["status"] == "passed" {
            *difference += direction;
        }
    }
    if pairs.is_empty() || pairs.iter().any(|(seen, _)| *seen != 0b11_1111) {
        return Err("impact bootstrap requires three trials per task and arm".into());
    }
    Ok(pairs
        .into_iter()
        .map(|(_, difference)| difference)
        .collect())
}

fn assemble_report(
    plan: &Value,
    records: &[Value],
    notes: &serde_json::Map<String, Value>,
    binding: Option<String>,
) -> Result<Value, String> {
    use std::borrow::Cow;
    let binding = binding.unwrap_or_else(|| crate::review_score::digest(plan));
    let indexed = attempt_indexes(plan, records, &binding)?;
    if notes.keys().any(|id| !indexed.contains_key(id.as_str())) {
        return Err("effort must reference an observed attempt".into());
    }
    let assignments = plan["assignments"]
        .as_array()
        .ok_or("expected impact assignments")?;
    let mut baseline = Vec::new();
    let mut candidate = Vec::new();
    let mut rows = Vec::with_capacity(assignments.len());
    for assignment in assignments {
        let id = attempt_id(assignment)?;
        let row = match indexed.get(id) {
            Some(&index) => Cow::Borrowed(&records[index]),
            None => {
                let mut missing = assignment.clone();
                missing["status"] = json!("missing");
                Cow::Owned(missing)
            }
        };
        let arm = match row["arm"].as_str() {
            Some("baseline") => &mut baseline,
            Some("candidate") => &mut candidate,
            _ => return Err("invalid impact assignment arm".into()),
        };
        arm.push(rows.len());
        rows.push(row);
    }
    let complete = rows.iter().all(|row| {
        !matches!(
            row["status"].as_str(),
            Some("missing" | "model_drift" | "abandoned")
        )
    });
    let paired = if complete {
        let differences = paired_population(rows.iter().map(|row| row.as_ref()))?;
        Some(crate::impact_bootstrap::paired_delta(
            &differences,
            &plan["seed"],
        )?)
    } else {
        None
    };
    let mut baseline = summarize(baseline.iter().map(|&index| rows[index].as_ref()), notes)?;
    let mut candidate = summarize(candidate.iter().map(|&index| rows[index].as_ref()), notes)?;
    let elapsed = report_elapsed(rows.iter().map(|row| row.as_ref()))?;
    let protocol = &plan["settings"]["confidence_protocol"];
    if protocol.as_f64() == Some(1.0) || protocol.as_bool() == Some(true) {
        for (index, (arm, summary)) in [("baseline", &mut baseline), ("candidate", &mut candidate)]
            .into_iter()
            .enumerate()
        {
            let mut calibration = crate::impact_calibration::calibration(
                records
                    .iter()
                    .filter(|row| row["arm"].as_str() == Some(arm)),
            )
            .map_err(|error| format!("cohort {}: {error}", index + 1))?;
            calibration["assigned"] = summary["assigned"].clone();
            summary["calibration"] = calibration;
        }
    }
    Ok(
        json!({"mode":plan["settings"]["mode"],"assigned":rows.len(),"complete":complete,
        "arms":{"baseline":baseline,"candidate":candidate},"elapsed_seconds":elapsed,"paired":paired}),
    )
}

fn manifest(cases: &Value, seed: &Value) -> Result<Value, String> {
    let cases = cases.as_object().ok_or("expected impact cases by ID")?;
    let ids: Vec<_> = cases.keys().map(|id| json!(id)).collect();
    let assignments = crate::impact_bootstrap::assignments(&ids, seed)?;
    let digests = cases
        .iter()
        .map(|(id, case)| {
            let data = case.as_str().ok_or("expected canonical case JSON")?;
            Ok((id, dmb_core::crypto::sha256_hex(data.as_bytes())))
        })
        .collect::<Result<BTreeMap<_, _>, String>>()?;
    Ok(json!({"schema": 1, "seed": seed, "cases": digests, "assignments": assignments}))
}

fn validate_manifest(plan: &Value, cases: &Value, pinned: &Value) -> Result<Value, String> {
    let changed = "changed corpus, runtime or assignments; start a fresh experiment";
    let plan = plan.as_str().ok_or(changed)?;
    if pinned.as_str() != Some(dmb_core::crypto::sha256_hex(plan.as_bytes()).as_str()) {
        return Err(changed.into());
    }
    #[derive(serde::Deserialize)]
    #[serde(deny_unknown_fields)]
    struct PinnedPlan {
        schema: u64,
        seed: Value,
        cases: Value,
        assignments: Value,
        #[serde(rename = "settings")]
        _settings: serde::de::IgnoredAny,
    }
    let plan: PinnedPlan = serde_json::from_str(plan).map_err(|_| changed)?;
    let expected = manifest(cases, &plan.seed).map_err(|_| changed)?;
    if plan.schema != 1
        || plan.cases != expected["cases"]
        || plan.assignments != expected["assignments"]
    {
        return Err(changed.into());
    }
    Ok(Value::Null)
}

fn write_effort(root: &Path, packet: &Value, note: &Value) -> Result<(), String> {
    parse_effort(note)?;
    let id = packet["run_id"]
        .as_str()
        .filter(|id| crate::impact_schedule::valid_id(id))
        .ok_or("invalid impact run ID")?;
    let attempt = packet["attempt"]
        .as_str()
        .filter(|attempt| {
            attempt.strip_prefix('a').is_some_and(|digits| {
                digits.len() == 3 && digits.bytes().all(|byte| byte.is_ascii_digit())
            })
        })
        .ok_or("invalid impact attempt ID")?;
    let root = real_path(root);
    let relative_run = Path::new(".scratch/impact").join(id);
    let folder = crate::impact_grade::evidence_directory(&root, &relative_run.join(attempt))?;
    let started = crate::impact_grade::read_artifact(&folder, "started.json")?
        .ok_or("missing started attempt")?;
    let started: Value = serde_json::from_slice(&started).map_err(|err| err.to_string())?;
    let pin = crate::impact_grade::read_artifact(&root.join(relative_run), "digest.json")?
        .ok_or("missing manifest pin")?;
    let digest: String = serde_json::from_slice(&pin).map_err(|err| err.to_string())?;
    let plan = packet["expected_plan_json"]
        .as_str()
        .ok_or("missing pinned plan")?;
    if dmb_core::crypto::sha256_hex(plan.as_bytes()) != digest {
        return Err("impact plan does not match its pin".into());
    }
    #[derive(serde::Deserialize)]
    struct AssignmentList {
        assignments: Vec<serde_json::Map<String, Value>>,
    }
    let plan: AssignmentList = serde_json::from_str(plan).map_err(|err| err.to_string())?;
    let mut matching = plan
        .assignments
        .iter()
        .filter(|row| row.get("attempt").and_then(Value::as_str) == Some(attempt));
    let assignment = matching.next().ok_or("unknown attempt")?;
    if matching.next().is_some() {
        return Err("duplicate pinned attempt ID".into());
    }
    if started["manifest"].as_str() != Some(&digest)
        || assignment
            .iter()
            .any(|(key, value)| started.get(key) != Some(value))
    {
        return Err("started attempt does not match the pinned assignment".into());
    }
    let mut data = note.clone();
    data["attempt"] = json!(attempt);
    data["manifest"] = json!(digest);
    let staged = folder.join(format!(".effort-{}.tmp", uuid::Uuid::new_v4()));
    let mut file = OpenOptions::new()
        .write(true)
        .create_new(true)
        .open(&staged)
        .map_err(|err| format!("staging effort note: {err}"))?;
    let result = writeln!(file, "{data:#}");
    drop(file);
    let result = result.and_then(|()| fs::hard_link(&staged, folder.join("effort.json")));
    let _ = fs::remove_file(staged);
    result.map_err(|err| format!("publishing effort note: {err}"))
}

fn report_from_disk(root: &Path, packet: &Value, source: &Value) -> Result<Value, String> {
    let directory = Path::new(source.as_str().ok_or("expected evidence run directory")?);
    let root = real_path(root);
    let absolute = crate::impact_grade::evidence_directory(&root, directory)?;
    let pin = crate::impact_grade::read_artifact(&absolute, "digest.json")?
        .ok_or("missing manifest pin")?;
    let pin: Value =
        serde_json::from_slice(&pin).map_err(|e| format!("reading manifest pin: {e}"))?;
    validate_manifest(
        &packet["expected_plan_json"],
        &packet["manifest_cases"],
        &pin,
    )?;
    let raw = packet["expected_plan_json"]
        .as_str()
        .ok_or("missing pinned plan")?;
    #[derive(serde::Deserialize, serde::Serialize)]
    struct Settings {
        mode: Value,
        #[serde(default)]
        model: Value,
        #[serde(default)]
        confidence_protocol: Value,
    }
    #[derive(serde::Deserialize, serde::Serialize)]
    struct ReportPlan {
        settings: Settings,
        seed: Value,
        assignments: Vec<Value>,
    }
    #[derive(serde::Deserialize)]
    struct Case {
        oracle: String,
    }
    let plan: ReportPlan =
        serde_json::from_str(raw).map_err(|e| format!("reading pinned report plan: {e}"))?;
    let plan = serde_json::to_value(plan).map_err(|e| e.to_string())?;
    let cases = packet["manifest_cases"]
        .as_object()
        .ok_or("expected impact cases")?;
    let oracles = cases
        .iter()
        .map(|(id, text)| {
            let case: Case =
                serde_json::from_str(text.as_str().ok_or("expected canonical case JSON")?)
                    .map_err(|e| e.to_string())?;
            Ok((id.clone(), case.oracle))
        })
        .collect::<Result<BTreeMap<_, _>, String>>()?;
    let mut attempts = Vec::new();
    for entry in fs::read_dir(absolute).map_err(|e| format!("reading evidence directory: {e}"))? {
        let name = entry.map_err(|e| e.to_string())?.file_name();
        if matches!(name.as_encoded_bytes(), [b'a', b'0'..=b'9', ..])
            || (cfg!(windows) && matches!(name.as_encoded_bytes(), [b'A', b'0'..=b'9', ..]))
        {
            attempts.push(name);
        }
    }
    attempts.sort_unstable();
    let mut records = Vec::with_capacity(attempts.len());
    let mut notes = serde_json::Map::new();
    for name in attempts {
        let (row, effort) =
            crate::impact_grade::read_attempt(&root, &directory.join(name), &oracles)?;
        if let Some(effort) = effort {
            notes.insert(attempt_id(&row)?.into(), effort);
        }
        records.push(row);
    }
    assemble_report(
        &plan,
        &records,
        &notes,
        Some(dmb_core::crypto::sha256_hex(raw.as_bytes())),
    )
}

pub(crate) fn from_stdin(root: &Path) -> Result<Value, String> {
    let packet: Value =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
    if let Some(note) = packet.get("effort_note") {
        write_effort(root, &packet, note)?;
        return Ok(Value::Null);
    }
    if let Some(source) = packet.get("evidence_source") {
        return report_from_disk(root, &packet, source);
    }
    if let Some(cases) = packet.get("manifest_cases") {
        return match packet.get("expected_plan_json") {
            Some(plan) => validate_manifest(plan, cases, &packet["pinned"]),
            None => manifest(cases, &packet["seed"]),
        };
    }
    if let Some(plan) = packet.get("plan") {
        let records = packet["records"]
            .as_array()
            .ok_or("expected impact attempts")?;
        if let Some(notes) = packet.get("notes") {
            return assemble_report(
                plan,
                records,
                notes.as_object().ok_or("expected effort notes")?,
                None,
            );
        }
        return Ok(json!(attempt_indexes(
            plan,
            records,
            &crate::review_score::digest(plan)
        )?));
    }
    if let Some(tasks) = packet.get("assignment_tasks") {
        return crate::impact_bootstrap::assignments(
            tasks.as_array().ok_or("expected assignment tasks")?,
            &packet["seed"],
        );
    }
    if let Some(groups) = packet.get("token_groups") {
        let totals = groups
            .as_array()
            .ok_or("expected token groups")?
            .iter()
            .map(complete_tokens)
            .collect::<Result<Vec<_>, _>>()?;
        return Ok(json!(totals));
    }
    if let Some(batch) = packet.get("batch") {
        let summaries = batch
            .as_array()
            .ok_or("expected summary batch")?
            .iter()
            .map(summarize_packet)
            .collect::<Result<Vec<_>, _>>()?;
        return Ok(Value::Array(summaries));
    }
    summarize_packet(&packet)
}

fn summarize_packet(packet: &Value) -> Result<Value, String> {
    let rows = packet["rows"].as_array().ok_or("expected impact rows")?;
    let notes = packet["notes"].as_object().ok_or("expected effort notes")?;
    summarize(rows.iter(), notes)
}
