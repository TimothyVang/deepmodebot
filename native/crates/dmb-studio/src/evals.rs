use crate::harness::{self, RunRequest};
use crate::store::{now_iso, ExperimentRecord, FeedbackRecord, RunRecord, Store};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::sync::Arc;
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

impl Runner {
    pub fn new(store: Arc<Store>, harness: Arc<harness::Manager>) -> Self {
        Self { store, harness }
    }

    pub async fn run_dataset(&self, spec: RunSpec) -> Result<ExperimentRecord, String> {
        let examples = self.store.list_examples(&spec.dataset_id)?;
        if examples.is_empty() {
            return Err(format!("dataset \"{}\" has no examples", spec.dataset_id));
        }
        let chosen = self.harness.select_harness(&spec.harness)?;
        let exp_id = Uuid::new_v4().to_string();
        let name = if spec.name.is_empty() {
            format!("eval-{chosen}-{}", &exp_id[..6])
        } else {
            spec.name.clone()
        };
        let mut exp = ExperimentRecord {
            id: exp_id,
            name,
            dataset_id: spec.dataset_id,
            harness: chosen.clone(),
            provider: String::new(),
            model: spec.model.clone(),
            status: "running".to_string(),
            summary: json!({}),
            created_at: String::new(),
            finished_at: String::new(),
        };
        let _ = self.store.save_experiment(&mut exp);

        let mut passed = 0usize;
        let total = examples.len();
        let mut total_ms = 0i64;

        for ex in examples {
            let prompt = extract_prompt(&ex.inputs);
            let expected = extract_expected(&ex.outputs);
            let run_id = Uuid::new_v4().to_string();
            let start_iso = now_iso();

            let outcome = self
                .harness
                .run(RunRequest {
                    harness: chosen.clone(),
                    model: spec.model.clone(),
                    prompt,
                    ..Default::default()
                })
                .await;

            let mut ans = String::new();
            let mut err_str = String::new();
            let mut status = "success".to_string();
            let mut dur_ms = 0i64;

            match outcome {
                Ok(res) => {
                    ans = res.final_text;
                    dur_ms = res.duration_ms;
                    total_ms += dur_ms;
                    if !res.provider.is_empty() {
                        exp.provider = res.provider;
                    }
                    if !res.model.is_empty() {
                        exp.model = res.model;
                    }
                }
                Err(e) => {
                    status = "error".to_string();
                    err_str = e;
                }
            }

            let mut run = RunRecord {
                id: run_id.clone(),
                trace_id: run_id.clone(),
                session_name: format!("eval:{}", exp.name),
                name: format!("eval-case-{}", ex.id.chars().take(6).collect::<String>()),
                run_type: "chain".to_string(),
                status: status.clone(),
                harness: chosen.clone(),
                provider: exp.provider.clone(),
                model: exp.model.clone(),
                start_time: start_iso,
                end_time: now_iso(),
                latency_ms: dur_ms,
                inputs: ex.inputs,
                outputs: json!({"answer": ans, "expected": expected}),
                tags: vec!["eval".to_string(), exp.id.clone(), chosen.clone()],
                error: err_str,
                ..Default::default()
            };
            let _ = self.store.upsert_run(&mut run);

            let score = if status == "success" && score_answer(&ans, &expected) {
                passed += 1;
                1.0
            } else {
                0.0
            };
            let mut fb = FeedbackRecord {
                id: String::new(),
                run_id,
                key: "exact_or_contains".to_string(),
                score: Some(score),
                value: Value::Null,
                comment: format!("expected=\"{expected}\""),
                source: "deepmode-eval".to_string(),
                created_at: String::new(),
            };
            let _ = self.store.create_feedback(&mut fb);
        }

        let avg_ms = if total > 0 {
            total_ms / total as i64
        } else {
            0
        };
        exp.status = "completed".to_string();
        exp.summary = json!({
            "total": total,
            "passed": passed,
            "pass_rate": if total > 0 { passed as f64 / total as f64 } else { 0.0 },
            "avg_ms": avg_ms,
        });
        exp.finished_at = now_iso();
        let _ = self.store.save_experiment(&mut exp);
        Ok(exp)
    }
}

fn extract_prompt(val: &Value) -> String {
    if let Some(m) = val.as_object() {
        for k in ["prompt", "question", "input", "query", "text"] {
            if let Some(s) = m.get(k).and_then(|v| v.as_str()) {
                if !s.is_empty() {
                    return s.to_string();
                }
            }
        }
    }
    serde_json::to_string(val).unwrap_or_default()
}

fn extract_expected(val: &Value) -> String {
    if let Some(m) = val.as_object() {
        for k in ["expected", "answer", "output", "contains", "target"] {
            if let Some(s) = m.get(k).and_then(|v| v.as_str()) {
                if !s.is_empty() {
                    return s.to_string();
                }
            }
        }
    }
    String::new()
}

fn score_answer(answer: &str, expected: &str) -> bool {
    if expected.trim().is_empty() {
        return !answer.trim().is_empty();
    }
    answer
        .to_lowercase()
        .contains(&expected.trim().to_lowercase())
}

#[cfg(test)]
mod tests {
    #[test]
    fn utf8_eval_case_id_truncation_is_char_safe() {
        let id = "🚀αβγδεζηθ";
        let short: String = id.chars().take(6).collect();
        assert_eq!(short, "🚀αβγδε");
    }
}
