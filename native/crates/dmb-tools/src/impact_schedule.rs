use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::Path;
use std::time::{SystemTime, UNIX_EPOCH};

use dmb_core::paths::real_path;
use serde_json::{json, Value};

pub(crate) fn valid_id(id: &str) -> bool {
    id.len() <= 80
        && id.as_bytes().first().is_some_and(u8::is_ascii_lowercase)
        && id
            .bytes()
            .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
        && !matches!(id, "aux" | "con" | "nul" | "prn")
        && !(id.len() == 4
            && (id.starts_with("com") || id.starts_with("lpt"))
            && matches!(id.as_bytes()[3], b'1'..=b'9'))
}

#[derive(Debug)]
struct Timing {
    count: u64,
    wall: u64,
    interval: u64,
    delay: u64,
}

fn validate_limits(limits: &Value) -> Result<Timing, String> {
    let integer = |field: &str, minimum| {
        limits[field]
            .as_u64()
            .filter(|&value| value >= minimum)
            .ok_or_else(|| format!("invalid {field}"))
    };
    let count = integer("count", 1)?;
    let wall = integer("wall_seconds", 1)?;
    integer("max_attempts", 1)?;
    integer("min_free_mib", 1)?;
    let interval = integer("interval", 0)?;
    let delay = integer("delay", 0)?;
    let budget_valid = limits["budget"]
        .as_f64()
        .is_some_and(|n| n.is_finite() && n >= 0.0);
    if count > 100 || wall > 7 * 86400 || !budget_valid {
        return Err(
            "require finite nonnegative budget, at most 100 runs and a seven-day deadline".into(),
        );
    }
    let last_due = u128::from(delay) + u128::from(count - 1) * u128::from(interval);
    if last_due >= u128::from(wall) {
        return Err("schedule cannot fit inside wall deadline".into());
    }
    Ok(Timing {
        count,
        wall,
        interval,
        delay,
    })
}

fn plan_jobs(timing: Timing, id: &str, seed: &Value, now: u64) -> Result<Value, String> {
    if !valid_id(id) || !valid_id(&format!("{id}-job-{}", timing.count)) {
        return Err("invalid schedule or job identifier".into());
    }
    let seed = seed
        .as_u64()
        .map(i128::from)
        .or_else(|| seed.as_i64().map(i128::from))
        .ok_or("integer seed required within the supported 64-bit range")?;
    let deadline = now
        .checked_add(timing.wall)
        .ok_or("schedule deadline overflow")?;
    let mut jobs = Vec::with_capacity(timing.count as usize);
    for index in 0..timing.count {
        let job_seed = seed + i128::from(index);
        let job_seed = if job_seed < 0 {
            json!(job_seed as i64)
        } else {
            json!(u64::try_from(job_seed).map_err(|_| "schedule seed overflow")?)
        };
        jobs.push(json!({"id":format!("{id}-job-{}",index+1),
            "due":now + timing.delay + index * timing.interval,"seed":job_seed}));
    }
    Ok(json!({"jobs": jobs, "deadline": deadline}))
}

fn schedule_directory(root: &Path, id: &str) -> Result<std::path::PathBuf, String> {
    let relative = Path::new(".scratch/impact/schedules").join(id);
    crate::impact_grade::evidence_directory(&real_path(root), &relative)
}

fn claim(root: &Path, packet: &Value) -> Result<Value, String> {
    let id = packet["id"]
        .as_str()
        .filter(|id| valid_id(id))
        .ok_or("invalid schedule ID")?;
    let path = schedule_directory(root, id)?;
    let data =
        crate::impact_grade::read_artifact(&path, "plan.json")?.ok_or("missing schedule plan")?;
    let snapshot = dmb_core::crypto::sha256_hex(&data);
    if packet["snapshot"].as_str() != Some(snapshot.as_str()) {
        return Err("schedule plan changed before claim".into());
    }
    let plan: Value = serde_json::from_slice(&data).map_err(|error| error.to_string())?;
    let approval = packet["approval"]
        .as_str()
        .ok_or("missing schedule approval")?;
    if plan["id"] != id {
        return Err("approval is not bound to this schedule".into());
    }
    match plan["request"]["mode"].as_str() {
        Some("controls") => (),
        Some("campaign") if packet["allow_model_runs"] == true => (),
        Some("campaign") => {
            return Err("model schedule requires explicit --allow-model-runs".into())
        }
        _ => return Err("invalid schedule mode".into()),
    }
    let jobs = plan["jobs"]
        .as_array()
        .ok_or("schedule plan has no jobs array")?;
    job_ids(id, jobs).try_for_each(|job| job.map(|_| ()))?;
    match fs::symlink_metadata(path.join("cancel")) {
        Ok(_) => return Err("schedule cancelled".into()),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => (),
        Err(error) => return Err(format!("checking schedule cancellation: {error}")),
    }
    let now = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_err(|error| error.to_string())?;
    if plan["deadline"]
        .as_u64()
        .is_none_or(|deadline| now.as_secs() >= deadline)
    {
        return Err("wall deadline exceeded".into());
    }
    let marker = json!({"approval": approval, "snapshot": snapshot, "started": now.as_secs_f64()});
    publish_marker(&path, "claimed.json", &marker)?;
    Ok(Value::Null)
}

pub(crate) fn command(root: &Path, args: &[String]) -> Result<Value, String> {
    const USAGE: &str = "impact-schedule <status|cancel> --id ID; impact-schedule <validate-limits|plan-jobs|claim> (JSON on stdin)";
    if matches!(args, [flag] | [_, flag] if matches!(flag.as_str(), "-h" | "--help")) {
        return Ok(json!({"usage": USAGE}));
    }
    if let [action] = args {
        if action == "claim" {
            let packet = serde_json::from_reader(std::io::stdin().lock())
                .map_err(|error| error.to_string())?;
            return claim(root, &packet);
        }
        if matches!(action.as_str(), "validate-limits" | "plan-jobs") {
            let packet: Value = serde_json::from_reader(std::io::stdin().lock())
                .map_err(|error| error.to_string())?;
            if action == "validate-limits" {
                validate_limits(&packet)?;
                return Ok(Value::Null);
            }
            let timing = validate_limits(&packet["limits"])?;
            let id = packet["id"].as_str().ok_or("missing schedule ID")?;
            let now = SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .map_err(|e| e.to_string())?
                .as_secs();
            return plan_jobs(timing, id, &packet["seed"], now);
        }
    }
    let [action, flag, id] = args else {
        return Err(format!("expected {USAGE}"));
    };
    if flag != "--id" || !matches!(action.as_str(), "status" | "cancel") || !valid_id(id) {
        return Err("expected <status|cancel> --id ID with a portable schedule identifier".into());
    }
    let path = schedule_directory(root, id)?;
    let data =
        crate::impact_grade::read_artifact(&path, "plan.json")?.ok_or("missing schedule plan")?;
    let plan: Value = serde_json::from_slice(&data).map_err(|e| e.to_string())?;
    let jobs = plan["jobs"]
        .as_array()
        .ok_or("schedule plan has no jobs array")?;
    if plan["id"] != id.as_str() {
        return Err("schedule plan ID does not match requested ID".into());
    }
    let jobs = job_ids(id, jobs).collect::<Result<Vec<_>, _>>()?;
    if action == "cancel" {
        cancel(&path)?;
    }
    summarize(&path, id, &jobs)
}

fn job_ids<'a>(id: &'a str, jobs: &'a [Value]) -> impl Iterator<Item = Result<&'a str, String>> {
    jobs.iter().enumerate().map(move |(index, job)| {
        let name = job["id"].as_str().ok_or("schedule job has no ID")?;
        if name != format!("{id}-job-{}", index + 1) || !valid_id(name) {
            return Err("schedule plan has an invalid job ID".into());
        }
        Ok(name)
    })
}

fn cancel(path: &Path) -> Result<(), String> {
    if path.join("completed.json").exists() {
        return Err("schedule already completed".into());
    }
    if path.join("stopped.json").exists() {
        return Err("schedule already stopped".into());
    }
    let requested = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_err(|e| e.to_string())?
        .as_secs_f64();
    publish_marker(path, "cancel", &json!({"requested": requested}))
}

fn publish_marker(path: &Path, name: &str, value: &Value) -> Result<(), String> {
    let staged = path.join(format!(".schedule-{}.tmp", uuid::Uuid::new_v4()));
    let mut file = OpenOptions::new()
        .write(true)
        .create_new(true)
        .open(&staged)
        .map_err(|e| format!("staging {name}: {e}"))?;
    let written = writeln!(file, "{value}");
    drop(file);
    let published = written.and_then(|()| fs::hard_link(&staged, path.join(name)));
    let _ = fs::remove_file(&staged);
    published.map_err(|e| {
        if name == "claimed.json" && e.kind() == std::io::ErrorKind::AlreadyExists {
            "schedule already claimed".into()
        } else {
            format!("publishing {name}: {e}")
        }
    })
}

fn summarize(path: &Path, id: &str, jobs: &[&str]) -> Result<Value, String> {
    let state = [
        ("completed.json", "completed"),
        ("stopped.json", "stopped"),
        ("cancel", "cancel_requested"),
        ("claimed.json", "claimed"),
    ]
    .into_iter()
    .find(|(file, _)| path.join(file).exists())
    .map_or("prepared", |(_, state)| state);
    let count = |suffix| {
        jobs.iter()
            .filter(|job| path.join(format!("{job}.{suffix}.json")).is_file())
            .count()
    };
    Ok(
        json!({"id": id, "state": state, "scheduled": jobs.len(), "started": count("started"), "results": count("result")}),
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn schedule_limits_reject_deadline_equality_and_large_intervals() {
        let mut limits = json!({"count": 2, "wall_seconds": 120, "max_attempts": 4,
            "min_free_mib": 1, "interval": 119, "delay": 0, "budget": 0});
        assert!(validate_limits(&limits).is_ok());
        for interval in [120, u64::MAX] {
            limits["interval"] = json!(interval);
            limits["delay"] = json!(0);
            assert!(validate_limits(&limits).unwrap_err().contains("deadline"));
        }
        limits["count"] = json!(true);
        assert_eq!(validate_limits(&limits).unwrap_err(), "invalid count");
        limits["count"] = json!(1);
        limits["budget"] = json!(-0.5);
        assert!(validate_limits(&limits)
            .unwrap_err()
            .contains("nonnegative budget"));
    }

    #[test]
    fn schedule_jobs_preserve_due_order_and_seed_boundaries() {
        let timing = || Timing {
            count: 2,
            wall: 10,
            interval: 4,
            delay: 3,
        };
        assert_eq!(
            plan_jobs(timing(), "run", &json!(-1), 10).unwrap(),
            json!({"deadline":20,"jobs":[
            {"id":"run-job-1","due":13,"seed":-1},{"id":"run-job-2","due":17,"seed":0}]})
        );
        assert!(plan_jobs(timing(), "run", &json!(u64::MAX), 10)
            .unwrap_err()
            .contains("seed overflow"));
        assert!(plan_jobs(timing(), &"a".repeat(80), &json!(7), 10).is_err());
        assert!(plan_jobs(timing(), "run", &json!(7), u64::MAX).is_err());
    }

    #[test]
    fn schedule_control_status_and_cancel() {
        let root = std::env::temp_dir().join(format!("dmb-schedule-{}", uuid::Uuid::new_v4()));
        let path = root.join(".scratch/impact/schedules/check");
        fs::create_dir_all(&path).unwrap();
        struct Cleanup(std::path::PathBuf);
        impl Drop for Cleanup {
            fn drop(&mut self) {
                let _ = fs::remove_dir_all(&self.0);
            }
        }
        let _cleanup = Cleanup(root.clone());
        fs::write(
            path.join("plan.json"),
            r#"{"id":"check","jobs":[{"id":"check-job-1"},{"id":"check-job-2"}]}"#,
        )
        .unwrap();
        fs::write(path.join("check-job-1.started.json"), "{}").unwrap();
        fs::write(path.join("unrelated.started.json"), "{}").unwrap();
        fs::create_dir(path.join("check-job-2.result.json")).unwrap();
        let run = |action: &str| command(&root, &[action.into(), "--id".into(), "check".into()]);
        assert_eq!(
            run("status").unwrap(),
            json!({"id":"check","state":"prepared","scheduled":2,"started":1,"results":0})
        );
        fs::write(path.join("claimed.json"), "{}").unwrap();
        assert_eq!(run("status").unwrap()["state"], "claimed");
        assert_eq!(run("cancel").unwrap()["state"], "cancel_requested");
        let marker = fs::read(path.join("cancel")).unwrap();
        assert!(run("cancel").is_err());
        assert_eq!(fs::read(path.join("cancel")).unwrap(), marker);
        assert!(serde_json::from_slice::<Value>(&marker).unwrap()["requested"].is_number());
        fs::remove_file(path.join("cancel")).unwrap();
        fs::write(path.join("stopped.json"), "{}").unwrap();
        assert_eq!(run("status").unwrap()["state"], "stopped");
        assert!(run("cancel").unwrap_err().contains("already stopped"));
        assert!(!path.join("cancel").exists());
        fs::write(path.join("completed.json"), "[]").unwrap();
        assert_eq!(run("status").unwrap()["state"], "completed");
        assert!(run("cancel").unwrap_err().contains("already completed"));
    }
}
