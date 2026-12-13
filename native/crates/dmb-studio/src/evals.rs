use crate::harness::{self, RunRequest, RunResult};
use crate::store::{now_iso, ExampleRecord, ExperimentRecord, FeedbackRecord, RunRecord, Store};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::sync::Arc;
use std::time::Instant;
use uuid::Uuid;

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct RunSpec {
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub dataset_id: String,
    #[serde(default)]
    pub harness: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub model: String,
}

pub struct Runner {
    pub store: Arc<Store>,
    pub harness: Arc<harness::Manager>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum OracleKind { Exact, Contains, Json }

#[derive(Debug)]
struct Oracle { kind: OracleKind, expected: Value }

impl Oracle {
    fn from_outputs(dataset_type: &str, outputs: &Value) -> Result<Option<Self>, String> {
        let fields = match outputs.as_object() {
            Some(fields) => fields,
            None if outputs.is_null() => return Ok(None),
            None => return Err("example outputs must be an object".into()),
        };
        let kind = match dataset_type {
            "" | "kv" | "exact" => OracleKind::Exact,
            "contains" => OracleKind::Contains,
            "json" => OracleKind::Json,
            _ => return Err(format!("unsupported dataset oracle: {dataset_type}")),
        };
        let selected: Vec<_> = ["expected", "answer", "output", "contains", "target"]
            .iter().filter_map(|key| fields.get(*key).map(|v| (*key, v))).collect();
        if selected.len() > 1 { return Err("example has multiple expectations".into()); }
        let Some((key, expected)) = selected.first().copied() else { return Ok(None); };
        if expected.is_null() || expected.as_str().is_some_and(|s| s.trim().is_empty()) {
            return Ok(None);
        }
        let kind = if key == "contains" && matches!(dataset_type, "" | "kv" | "contains") {
            OracleKind::Contains
        } else { kind };
        if key == "contains" && kind != OracleKind::Contains {
            return Err("contains expectation conflicts with dataset oracle".into());
        }
        if kind != OracleKind::Json && !expected.is_string() {
            return Err("text oracle requires a string expectation".into());
        }
        Ok(Some(Self { kind, expected: expected.clone() }))
    }

    fn matches(&self, answer: &str) -> bool {
        match self.kind {
            OracleKind::Exact => answer.trim() == self.expected.as_str().unwrap().trim(),
            OracleKind::Contains => answer.contains(self.expected.as_str().unwrap()),
            OracleKind::Json => serde_json::from_str::<Value>(answer).is_ok_and(|v| v == self.expected),
        }
    }

    fn key(&self) -> &'static str {
        match self.kind { OracleKind::Exact => "exact", OracleKind::Contains => "contains", OracleKind::Json => "json" }
    }
}

#[derive(Default)]
struct Totals { assigned: usize, finished: usize, scored: usize, passed: usize, errors: usize, latency_ms: i64, failure_latency_ms: i64 }

impl Totals {
    fn summary(&self) -> Value {
        json!({"total": self.assigned, "finished": self.finished, "scored": self.scored,
            "unscored": self.finished - self.scored, "passed": self.passed, "errors": self.errors,
            "pass_rate": if self.scored > 0 { Some(self.passed as f64 / self.scored as f64) } else { None },
            "avg_ms": if self.finished > 0 { self.latency_ms / self.finished as i64 } else { 0 },
            "failure_latency_ms": self.failure_latency_ms,
            "avg_failure_ms": if self.errors > 0 { self.failure_latency_ms / self.errors as i64 } else { 0 }})
    }
}

impl Runner {
    pub fn new(store: Arc<Store>, harness: Arc<harness::Manager>) -> Self { Self { store, harness } }

    pub async fn run_dataset(&self, spec: RunSpec) -> Result<ExperimentRecord, String> {
        let dataset = self.store.list_datasets()?.into_iter().find(|d| d.id == spec.dataset_id)
            .ok_or_else(|| format!("dataset \"{}\" not found", spec.dataset_id))?;
        let examples = self.store.list_examples(&spec.dataset_id)?;
        if examples.is_empty() { return Err(format!("dataset \"{}\" has no examples", spec.dataset_id)); }
        let cases: Vec<_> = examples.into_iter().map(|ex| {
            Oracle::from_outputs(&dataset.data_type, &ex.outputs)
                .map(|oracle| (ex, oracle))
        }).collect::<Result<_, _>>()?;
        let chosen = self.harness.select_harness(&spec.harness)?;
        let exp_id = Uuid::new_v4().to_string();
        let name = if spec.name.is_empty() { format!("eval-{chosen}-{}", &exp_id[..6]) } else { spec.name };
        let mut exp = ExperimentRecord { id: exp_id, name, dataset_id: spec.dataset_id,
            harness: chosen.clone(), model: spec.model, status: "running".into(),
            summary: json!({"total": cases.len(), "finished": 0}), ..Default::default() };
        self.store.save_experiment(&mut exp)?;
        let mut totals = Totals { assigned: cases.len(), ..Default::default() };
        for (example, oracle) in cases {
            self.run_case(&mut exp, &chosen, example, oracle.as_ref(), &mut totals).await?;
        }
        exp.status = if totals.errors == 0 && totals.finished == totals.assigned { "completed" } else { "failed" }.into();
        exp.summary = totals.summary();
        exp.finished_at = now_iso();
        self.store.save_experiment(&mut exp)?;
        Ok(exp)
    }

    async fn run_case(&self, exp: &mut ExperimentRecord, chosen: &str, ex: ExampleRecord, oracle: Option<&Oracle>, totals: &mut Totals) -> Result<(), String> {
        let run_id = Uuid::new_v4().to_string();
        let start_time = now_iso();
        let started = Instant::now();
        let outcome = self.harness.run(RunRequest { harness: chosen.into(), model: exp.model.clone(),
            prompt: extract_prompt(&ex.inputs), ..Default::default() }).await;
        let latency_ms = started.elapsed().as_millis().min(i64::MAX as u128) as i64;
        let (answer, error) = outcome_parts(outcome, exp);
        let failed = !error.is_empty();
        let mut run = RunRecord { id: run_id.clone(), trace_id: run_id.clone(),
            session_name: format!("eval:{}", exp.name), name: format!("eval-case-{}", ex.id.chars().take(6).collect::<String>()),
            run_type: "chain".into(), status: if failed { "error" } else { "success" }.into(),
            harness: chosen.into(), provider: exp.provider.clone(), model: exp.model.clone(), start_time,
            end_time: now_iso(), latency_ms, inputs: ex.inputs,
            outputs: json!({"answer": answer, "expected": oracle.map(|o| &o.expected), "example_id": ex.id}),
            tags: vec!["eval".into(), exp.id.clone(), chosen.into()], error, ..Default::default() };
        self.store.upsert_run(&mut run)?;
        if let Some(oracle) = oracle {
            let passed = !failed && oracle.matches(&answer);
            let mut feedback = FeedbackRecord { run_id, key: oracle.key().into(), score: Some(if passed { 1.0 } else { 0.0 }),
                value: oracle.expected.clone(), source: "deepmode-eval".into(), ..Default::default() };
            self.store.create_feedback(&mut feedback)?;
            totals.scored += 1;
            totals.passed += usize::from(passed);
        }
        totals.finished += 1;
        totals.latency_ms += latency_ms;
        if failed { totals.errors += 1; totals.failure_latency_ms += latency_ms; }
        Ok(())
    }
}

fn outcome_parts(outcome: Result<RunResult, String>, exp: &mut ExperimentRecord) -> (String, String) {
    match outcome {
        Err(error) => (String::new(), if error.is_empty() { "provider error".into() } else { error }),
        Ok(result) => {
            if !result.provider.is_empty() { exp.provider = result.provider; }
            if !result.model.is_empty() { exp.model = result.model; }
            let error = if !result.failure_kind.is_empty() { result.failure_kind }
                else if result.exit_code != 0 { format!("provider exit code {}", result.exit_code) }
                else { String::new() };
            (result.final_text, error)
        }
    }
}

fn extract_prompt(val: &Value) -> String {
    if let Some(m) = val.as_object() {
        for k in ["prompt", "question", "input", "query", "text"] {
            if let Some(s) = m.get(k).and_then(|v| v.as_str()) {
                if !s.is_empty() { return s.to_string(); }
            }
        }
    }
    serde_json::to_string(val).unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn exact_and_explicit_contains_have_distinct_contracts() {
        let exact = Oracle::from_outputs("kv", &json!({"expected":"fixed"})).unwrap().unwrap();
        assert!(exact.matches(" fixed "));
        assert!(!exact.matches("not fixed"));
        assert!(!exact.matches("Fixed"));
        let contains = Oracle::from_outputs("kv", &json!({"contains":"fixed"})).unwrap().unwrap();
        assert!(contains.matches("not fixed"));
        assert!(!Oracle::from_outputs("kv", &json!({"expected":"1"})).unwrap().unwrap().matches("10"));
    }

    #[test]
    fn json_compares_structural_artifact_and_rejects_invalid_oracles() {
        let oracle = Oracle::from_outputs("json", &json!({"expected":{"a":1,"b":[2]}})).unwrap().unwrap();
        assert!(oracle.matches("{\"b\":[2],\"a\":1}"));
        assert!(!oracle.matches("{\"a\":1,\"b\":[2],\"extra\":true}"));
        assert!(!oracle.matches("not json"));
        assert!(Oracle::from_outputs("kv", &json!({"expected": 1})).is_err());
        assert!(Oracle::from_outputs("json", &json!({"contains":"x"})).is_err());
        assert!(Oracle::from_outputs("unknown", &json!({})).is_err());
        assert!(Oracle::from_outputs("kv", &json!({"expected":"x", "answer":"x"})).is_err());
    }

    #[tokio::test]
    async fn unavailable_provider_persists_every_attempt_without_passing() {
        use crate::config::RuntimeConfig;
        use crate::store::{DatasetRecord, RunFilter};
        use std::sync::RwLock;

        let store = Arc::new(Store::open(":memory:").unwrap());
        let mut dataset = DatasetRecord { name: "local".into(), ..Default::default() };
        store.create_dataset(&mut dataset).unwrap();
        for outputs in [json!({"expected":"fixed"}), json!({})] {
            let mut example = ExampleRecord { dataset_id: dataset.id.clone(), inputs: json!({"prompt":"fix"}), outputs, ..Default::default() };
            store.create_example(&mut example).unwrap();
        }
        let mut config = RuntimeConfig::default_for("");
        config.allowed_harnesses = vec!["direct".into()];
        let runner = Runner::new(store.clone(), Arc::new(harness::Manager::new(Arc::new(RwLock::new(config)), None)));
        let exp = runner.run_dataset(RunSpec { dataset_id: dataset.id, harness: "direct".into(), ..Default::default() }).await.unwrap();
        assert_eq!(exp.status, "failed");
        assert_eq!(exp.summary["finished"], 2);
        assert_eq!(exp.summary["errors"], 2);
        assert_eq!(exp.summary["passed"], 0);
        let runs = store.list_runs(RunFilter { session_name: format!("eval:{}", exp.name), ..Default::default() }).unwrap();
        assert_eq!(runs.len(), 2);
        for run in runs {
            assert_eq!(run.status, "error");
            assert!(!run.end_time.is_empty());
            let feedback = store.list_feedback(&run.id).unwrap();
            if run.outputs["expected"].is_null() { assert!(feedback.is_empty()); }
            else { assert_eq!(feedback[0].score, Some(0.0)); }
        }
    }

    #[tokio::test]
    async fn storage_failures_cannot_complete_experiments() {
        use crate::config::RuntimeConfig;
        use crate::store::DatasetRecord;
        use std::sync::RwLock;

        for trigger in [
            "CREATE TRIGGER deny_experiment BEFORE INSERT ON experiments BEGIN SELECT RAISE(FAIL, 'denied'); END;",
            "CREATE TRIGGER deny_run BEFORE INSERT ON runs BEGIN SELECT RAISE(FAIL, 'denied'); END;",
            "CREATE TRIGGER deny_feedback BEFORE INSERT ON feedback BEGIN SELECT RAISE(FAIL, 'denied'); END;",
            "CREATE TRIGGER deny_completion BEFORE UPDATE ON experiments BEGIN SELECT RAISE(FAIL, 'denied'); END;",
        ] {
            let store = Arc::new(Store::open(":memory:").unwrap());
            let mut dataset = DatasetRecord { name: "local".into(), ..Default::default() };
            store.create_dataset(&mut dataset).unwrap();
            let mut example = ExampleRecord { dataset_id: dataset.id.clone(), inputs: json!({"prompt":"fix"}), outputs: json!({"expected":"fixed"}), ..Default::default() };
            store.create_example(&mut example).unwrap();
            store.execute_test_sql(trigger);
            let mut config = RuntimeConfig::default_for("");
            config.allowed_harnesses = vec!["direct".into()];
            let runner = Runner::new(store.clone(), Arc::new(harness::Manager::new(Arc::new(RwLock::new(config)), None)));
            let result = runner.run_dataset(RunSpec { dataset_id: dataset.id, harness: "direct".into(), ..Default::default() }).await;
            assert!(result.is_err());
            assert!(store.list_experiments().unwrap().iter().all(|exp| exp.status != "completed"));
        }
    }

    #[test]
    fn empty_expectations_are_unscored_and_failures_are_separate() {
        assert!(Oracle::from_outputs("kv", &json!({"expected":"  "})).unwrap().is_none());
        assert!(Oracle::from_outputs("kv", &json!({})).unwrap().is_none());
        let totals = Totals { assigned: 2, finished: 2, scored: 1, passed: 0, errors: 1, latency_ms: 110, failure_latency_ms: 10 };
        assert_eq!(totals.summary()["avg_ms"], 55);
        assert_eq!(totals.summary()["avg_failure_ms"], 10);
        assert_eq!(totals.summary()["unscored"], 1);
        let mut exp = ExperimentRecord::default();
        let (_, error) = outcome_parts(Ok(RunResult { final_text: "fixed".into(), exit_code: 1, ..Default::default() }), &mut exp);
        assert!(!error.is_empty());
    }
}
