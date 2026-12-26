use serde_json::{json, Value};

#[derive(Default)]
struct Sum {
    total: f64,
    correction: f64,
}

impl Sum {
    fn add(&mut self, value: f64) {
        let next = self.total + value;
        self.correction += if self.total.abs() >= value.abs() {
            (self.total - next) + value
        } else {
            (value - next) + self.total
        };
        self.total = next;
    }

    fn mean(&self, count: usize) -> f64 {
        (self.total + self.correction) / count as f64
    }
}

#[derive(Default)]
struct Bin {
    count: usize,
    predicted: Sum,
    passed: usize,
}

pub(crate) fn calibration<'a>(rows: impl Iterator<Item = &'a Value>) -> Result<Value, String> {
    let mut assigned = 0;
    let mut buckets: [Bin; 10] = Default::default();
    let mut covered = 0;
    let mut squared_error = Sum::default();
    for row in rows {
        assigned += 1;
        let row = row.as_object().ok_or("expected a calibration row object")?;
        let Some(value) = row.get("confidence").filter(|value| !value.is_null()) else {
            continue;
        };
        let passed = match row
            .get("status")
            .ok_or("missing calibration status")?
            .as_str()
        {
            Some("passed") => true,
            Some("failed") => false,
            _ => continue,
        };
        let predicted = value
            .as_f64()
            .filter(|p| (0.0..=1.0).contains(p))
            .ok_or("confidence must be a probability")?;
        let bin = &mut buckets[((predicted * 10.0) as usize).min(9)];
        bin.count += 1;
        bin.predicted.add(predicted);
        bin.passed += usize::from(passed);
        covered += 1;
        squared_error.add((predicted - f64::from(passed)).powi(2));
    }
    let mut weighted_error = 0.0;
    let bins: Vec<_> = buckets
        .iter()
        .enumerate()
        .filter(|(_, bin)| bin.count != 0)
        .map(|(index, bin)| {
            let predicted = bin.predicted.mean(bin.count);
            let observed = bin.passed as f64 / bin.count as f64;
            weighted_error += bin.count as f64 * (predicted - observed).abs();
            json!({"lower": index as f64 / 10.0, "count": bin.count,
                   "predicted": predicted, "observed": observed})
        })
        .collect();
    Ok(
        json!({"covered": covered, "assigned": assigned, "bins": bins,
        "brier": (covered != 0).then(|| squared_error.mean(covered)),
        "expected_calibration_error": (covered != 0).then(|| weighted_error / covered as f64)}),
    )
}

#[derive(serde::Deserialize)]
#[serde(untagged)]
enum Request {
    Rows(Vec<Value>),
    Batch { cohorts: Vec<Vec<Value>> },
}

pub(crate) fn from_stdin() -> Result<Value, String> {
    match serde_json::from_reader(std::io::stdin().lock()).map_err(|error| error.to_string())? {
        Request::Rows(rows) => calibration(rows.iter()),
        Request::Batch { cohorts } => cohorts
            .iter()
            .enumerate()
            .map(|(index, rows)| {
                calibration(rows.iter()).map_err(|error| format!("cohort {}: {error}", index + 1))
            })
            .collect::<Result<Vec<_>, _>>()
            .map(Value::Array),
    }
}
