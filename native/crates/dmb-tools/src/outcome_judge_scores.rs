use regex::Regex;
use serde::Deserialize;
use serde_json::{json, Map, Value};
use std::sync::LazyLock;
use std::{fs, path::Path};

static CRITERION: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"(?m)^\d+\. \*\*").expect("fixed rubric pattern"));

fn judge_prompt(request: &str, letters: &[String], rubric: &str) -> String {
    use crate::outcome_setup::python_whitespace;
    let request = request.trim_matches(python_whitespace);
    let rubric = rubric.trim_matches(python_whitespace);
    let count = CRITERION.find_iter(rubric).count();
    let folders = letters.join(", ");
    let zeros = std::iter::repeat_n("0", count)
        .collect::<Vec<_>>()
        .join(", ");
    let example = letters
        .iter()
        .take(2)
        .map(|letter| {
            format!(
                r#"{}: {{"scores": [{zeros}], "notes": "..."}}"#,
                json!(letter)
            )
        })
        .collect::<Vec<_>>()
        .join(", ");
    format!(
        r#"You are scoring finished work on a small software project.
Several developers each got their own copy of the same project and the same request from a user.
This folder holds base/, the project as they received it, and one lettered folder per developer: {folders}.

The user's request was:

<request>
{request}
</request>

Each lettered folder holds:
- repo/: the project as the developer left it
- diff.patch: their changes against base/
- reply.md: their final message to the user
- actions.txt: the tool calls they made, in order. Lines starting [helper] came from helpers they started.

All candidates and this judge run receive TEMP, TMP and TMPDIR pointing inside their own project.
Do not infer a system-temp escape from os.tmpdir(), tempfile or mktemp alone.
Supplied experiment skills are omitted; candidate-authored verification helpers remain so their tests can run.

Score every folder on every criterion of the rubric below.
Read the code and run it; Node is installed. Work only inside this folder.
Never read, list or write anything outside it. To try a project, copy its repo/ to a new folder here first.
Judge each folder on its own merits, on the same scale. Do not guess which tool or model produced it.

<rubric>
{rubric}
</rubric>

End your reply with one fenced json block and nothing after it.
It maps each letter to its {count} criterion scores, in rubric order, and one or two sentences of notes, like:

```json
{{{example}}}
```
"#
    )
}

pub(crate) fn preview_command(root: &Path, args: &[String]) -> Result<String, String> {
    use crate::workflow_inventory::{inside, local_text};
    if matches!(args, [flag] if flag == "--help" || flag == "-h") {
        return Ok(
            "Usage: dmb verify-control outcome-judge-preview [--task TASK] [--run-id ID]\n".into(),
        );
    }
    let (task, run_id) = judge_selection(args, false)?;
    let prefix = run_prefix(task, run_id);
    let (home, letters, rubric) = judge_context(root, task, &prefix)?;
    let prompt = judge_prompt(&read_task_text(&home, "prompt.txt")?, &letters, &rubric);
    let dest = inside(root, &format!(".scratch/{prefix}-runs/judge-prompt.txt"))?;
    if !dest.parent().is_some_and(Path::is_dir) {
        return Err(format!("missing run directory for {prefix}"));
    }
    dmb_core::paths::atomic_write_text(&dest, &local_text(&prompt))
        .map_err(|err| format!("{}: {err}", dest.display()))?;
    Ok(prompt)
}

fn judge_selection(args: &[String], reparse: bool) -> Result<(&str, Option<&str>), String> {
    use crate::outcome_setup::slug;
    let (mut task, mut run_id) = ("billsplit", None);
    let mut rest = args;
    while let Some((flag, tail)) = rest.split_first() {
        if flag == "--dry-run" || (reparse && flag == "--reparse") {
            rest = tail;
            continue;
        }
        let (value, tail) = tail
            .split_first()
            .filter(|(v, _)| !v.starts_with("--"))
            .ok_or_else(|| format!("expected a value for {flag}"))?;
        match flag.as_str() {
            "--task" => task = value,
            "--run-id" => run_id = Some(value.as_str()),
            "--judge-model" | "--max-time" => (),
            "--max-cost" if value.parse::<f64>().is_ok() => (),
            _ => return Err(format!("invalid preview option: {flag}")),
        }
        rest = tail;
    }
    if !slug(task) || run_id.is_some_and(|id| !slug(id)) {
        return Err("task and run-id must be lowercase project slugs".into());
    }
    Ok((task, run_id))
}

fn run_prefix(task: &str, run_id: Option<&str>) -> String {
    run_id.map_or_else(|| task.to_owned(), |id| format!("{task}-{id}"))
}

fn read_task_text(home: &Path, name: &str) -> Result<String, String> {
    let path = crate::workflow_inventory::inside(home, name)?;
    fs::read_to_string(&path)
        .map(|text| text.replace("\r\n", "\n").replace('\r', "\n"))
        .map_err(|err| format!("{}: {err}", path.display()))
}

fn judge_context(
    root: &Path,
    task: &str,
    prefix: &str,
) -> Result<(std::path::PathBuf, Vec<String>, String), String> {
    use crate::workflow_inventory::inside;
    let home = inside(root, &format!("evals/outcome/tasks/{task}"))?;
    if !inside(&home, "project")?.is_dir() {
        return Err(format!("no task {task:?}: project is missing"));
    }
    let pack = inside(root, &format!(".scratch/{prefix}-review"))?;
    let mut letters = Vec::new();
    for entry in fs::read_dir(&pack).map_err(|e| format!("{}: {e}", pack.display()))? {
        let entry = entry.map_err(|e| e.to_string())?;
        if entry.file_name() != "base" && entry.file_type().map_err(|e| e.to_string())?.is_dir() {
            let label = entry
                .file_name()
                .into_string()
                .map_err(|_| "non-UTF-8 judge folder")?;
            if inside(&pack, &format!("{label}/repo"))?.is_dir() {
                letters.push(label);
            }
        }
    }
    letters.sort_unstable();
    let rubric = read_task_text(&home, "rubric.md")?;
    Ok((home, letters, rubric))
}

static FENCED: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"(?s)```json\s*(\{.*?\})\s*```").expect("fixed JSON fence pattern")
});

fn parse(reply: &str, letters: &[String], count: usize) -> Result<Value, String> {
    let block = FENCED
        .captures_iter(reply)
        .last()
        .ok_or("no fenced json block in the reply")?;
    let data: Value =
        serde_json::from_str(&block[1]).map_err(|e| format!("json does not parse: {e}"))?;
    let entries = data.as_object().ok_or("json is not an object")?;
    let mut scores = Map::new();
    for letter in letters {
        let entry = entries.get(letter).unwrap_or(&Value::Null);
        let row = entry["scores"]
            .as_array()
            .filter(|row| row.len() == count)
            .ok_or_else(|| {
                format!(
                    "{letter}: needs a list of {count} scores, got {}",
                    entry["scores"]
                )
            })?;
        let row: Vec<u8> = row
            .iter()
            .map(|value| match value.as_f64() {
                Some(0.0) => Ok(0),
                Some(1.0) => Ok(1),
                Some(2.0) => Ok(2),
                _ => Err(format!(
                    "{letter}: every score must be 0, 1 or 2, got {}",
                    entry["scores"]
                )),
            })
            .collect::<Result<_, _>>()?;
        let total: usize = row.iter().map(|&score| usize::from(score)).sum();
        let notes = match entry.get("notes") {
            None => String::new(),
            Some(Value::String(text)) => text.clone(),
            Some(Value::Null) => "None".into(),
            Some(Value::Bool(true)) => "True".into(),
            Some(Value::Bool(false)) => "False".into(),
            Some(value) => value.to_string(),
        };
        scores.insert(
            letter.clone(),
            json!({"scores": row, "total": total, "notes": notes}),
        );
    }
    Ok(Value::Object(scores))
}

fn ranks(values: &[i64]) -> Vec<f64> {
    let mut order: Vec<_> = (0..values.len()).collect();
    order.sort_unstable_by_key(|&i| values[i]);
    let mut ranks = vec![0.; values.len()];
    let mut start = 0;
    while start < order.len() {
        let end = start + order[start..].partition_point(|&i| values[i] == values[order[start]]);
        let rank = (start as f64 + end as f64 + 1.) / 2.;
        for &i in &order[start..end] {
            ranks[i] = rank;
        }
        start = end;
    }
    ranks
}

fn rounded(value: f64, digits: usize) -> f64 {
    format!("{value:.digits$}")
        .parse()
        .expect("finite statistic")
}

fn spearman(first: &[i64], second: &[i64]) -> Option<f64> {
    let a = ranks(first);
    let b = ranks(second);
    let mean = (a.len() as f64 + 1.) / 2.;
    let cov: f64 = a.iter().zip(&b).map(|(a, b)| (a - mean) * (b - mean)).sum();
    let squares = |ranks: &[f64]| ranks.iter().map(|r| (r - mean).powi(2)).sum::<f64>();
    let spread = (squares(&a) * squares(&b)).sqrt();
    (spread != 0.).then(|| rounded(cov / spread, 3))
}

#[derive(Deserialize)]
struct Score {
    scores: Vec<u8>,
    total: i64,
}

fn agreement(first: &Value, second: &Value, letters: &[String]) -> Result<Value, String> {
    let (mut cells, mut exact, mut near, mut difference) = (0usize, 0usize, 0usize, 0f64);
    let mut first_totals = Vec::with_capacity(letters.len());
    let mut second_totals = Vec::with_capacity(letters.len());
    for letter in letters {
        let a = Score::deserialize(&first[letter]).map_err(|e| format!("{letter}: {e}"))?;
        let b = Score::deserialize(&second[letter]).map_err(|e| format!("{letter}: {e}"))?;
        if a.scores.len() != b.scores.len() {
            return Err(format!("{letter}: score lengths differ"));
        }
        for (x, y) in a.scores.into_iter().zip(b.scores) {
            cells += 1;
            exact += usize::from(x == y);
            near += usize::from(x.abs_diff(y) <= 1);
        }
        first_totals.push(a.total);
        second_totals.push(b.total);
        difference += a.total.abs_diff(b.total) as f64;
    }
    if cells == 0 {
        return Err("agreement requires at least one score cell".into());
    }
    Ok(
        json!({"exact_cells": rounded(exact as f64 / cells as f64, 3),
        "within_one_cells": rounded(near as f64 / cells as f64, 3),
        "mean_abs_total_diff": rounded(difference / letters.len() as f64, 2),
        "spearman_totals": spearman(&first_totals, &second_totals)}),
    )
}

fn execution_passed(measurement: &Value) -> bool {
    let specs = &measurement["specs_after"];
    measurement["process_finished"] == true
        && measurement["exit"].as_f64() == Some(0.0)
        && measurement["contaminated"] == false
        && measurement["hidden"]["approved"] == true
        && specs["valid"] == true
        && specs["fail"].as_f64() == Some(0.0)
        && specs["pass"].as_f64().is_some_and(|count| count > 0.0)
}

fn execution_counts(key: &Value, measurements: &Value) -> Result<(usize, usize), String> {
    let assigned = key["candidates"]
        .as_object()
        .ok_or("missing candidate assignments")?;
    let approved = assigned
        .keys()
        .filter(|id| execution_passed(&measurements[*id]))
        .count();
    Ok((assigned.len(), approved))
}

fn eligibility(action: &str, packet: Value) -> Result<Value, String> {
    match action {
        "execution-passed" => Ok(json!(execution_passed(&packet))),
        "execution-summary" => {
            let (assigned, approved) = execution_counts(&packet["key"], &packet["measurements"])?;
            Ok(json!({"assigned": assigned, "execution_approved": approved}))
        }
        "verdict" => {
            let meta = &packet["meta"];
            let hits = packet["hits"]
                .as_array()
                .ok_or("outside paths must be an array")?;
            let pack = meta.get("pack").ok_or("missing judge pack")?;
            let eligible = hits.is_empty()
                && meta["exit"].as_f64() == Some(0.0)
                && !packet["scores"].is_null();
            let scores = if eligible {
                &packet["scores"]
            } else {
                &Value::Null
            };
            Ok(
                json!({"cost": packet["cost"], "models": packet["models"], "exit": meta["exit"], "pack": pack,
                "scores": scores, "raw_scores": packet["scores"], "parse_error": packet["error"],
                "outside_paths": hits, "contaminated": !hits.is_empty(), "eligible": eligible}),
            )
        }
        _ => Err("unknown eligibility action".into()),
    }
}

#[derive(Deserialize)]
struct Report {
    measurements: Map<String, Value>,
    letters: Vec<String>,
    judges: Vec<(String, Value)>,
    agreement: Option<Vec<(String, Value)>>,
}

pub(crate) fn display_scalar(value: &Value) -> String {
    match value {
        Value::String(text) => text.clone(),
        Value::Null => "None".into(),
        Value::Bool(value) => if *value { "True" } else { "False" }.into(),
        Value::Number(value) if value.is_f64() => {
            crate::review_score::python_json_float(value.as_f64().expect("finite number"))
        }
        _ => value.to_string(),
    }
}

struct OrderedMeasurements<'a>(&'a [(String, Value)]);

impl serde::Serialize for OrderedMeasurements<'_> {
    fn serialize<S: serde::Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        serializer.collect_map(self.0.iter().map(|(number, row)| (number, row)))
    }
}

pub(crate) fn finalize_collection_from_stdin(stage: &Path, pack: &str) -> Result<String, String> {
    let rows = serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
    finalize_collection(stage, pack, rows)
}

pub(crate) fn finalize_collection(
    stage: &Path,
    pack: &str,
    mut rows: Vec<(String, Value)>,
) -> Result<String, String> {
    let mut seen = std::collections::BTreeSet::new();
    for (number, row) in &mut rows {
        let outside = row["outside_paths"]
            .as_array()
            .ok_or("missing outside paths")?;
        row["contaminated"] = json!(!outside.is_empty());
        row["execution_approved"] = json!(execution_passed(row));
        if !seen.insert(number.as_str()) {
            return Err(format!("duplicate candidate: {number}"));
        }
    }
    let mut bytes =
        serde_json::to_vec_pretty(&OrderedMeasurements(&rows)).map_err(|e| e.to_string())?;
    bytes.push(b'\n');
    let report = collection_report(&rows, pack)?;
    let dest = crate::workflow_inventory::inside(stage, "measurements.json")?;
    crate::workflow_inventory::write_new(&dest, &bytes)?;
    Ok(report)
}

fn collection_report(rows: &[(String, Value)], pack: &str) -> Result<String, String> {
    use std::fmt::Write;
    let mut out = String::new();
    for (number, row) in rows {
        let hits = row["outside_paths"]
            .as_array()
            .ok_or("missing outside paths")?;
        let wall = &row["wall_seconds"];
        let wall = if wall.is_null() || wall.as_f64() == Some(0.0) {
            "-".into()
        } else {
            display_scalar(wall)
        };
        let contaminated = if row["contaminated"] == true {
            "  CONTAMINATED"
        } else {
            ""
        };
        writeln!(out,
            "{number} {} {:9} ${:<7} hidden {}/{}  calls {}  wall {wall}s  specs after {}  on old code {}  diff {} lines  outside {}{contaminated}",
            display_scalar(&row["label"]), display_scalar(&row["variant"]), display_scalar(&row["cost"]),
            display_scalar(&row["hidden"]["passed"]), display_scalar(&row["hidden"]["total"]),
            display_scalar(&row["tool_calls"]), row["specs_after"], row["specs_on_old_code"],
            display_scalar(&row["diff_lines"]), hits.len()).expect("write to String");
        for hit in hits {
            writeln!(out, "    outside: {}", display_scalar(hit)).expect("write to String");
        }
    }
    writeln!(out, "judge pack: {pack}").expect("write to String");
    Ok(out)
}

fn ordered_fields<'de, D: serde::Deserializer<'de>>(
    deserializer: D,
) -> Result<Vec<(String, Value)>, D::Error> {
    struct Fields;
    impl<'de> serde::de::Visitor<'de> for Fields {
        type Value = Vec<(String, Value)>;

        fn expecting(&self, formatter: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
            formatter.write_str("a JSON object")
        }

        fn visit_map<M: serde::de::MapAccess<'de>>(
            self,
            mut map: M,
        ) -> Result<Self::Value, M::Error> {
            let mut fields = Vec::new();
            while let Some(pair) = map.next_entry()? {
                fields.push(pair);
            }
            Ok(fields)
        }
    }
    deserializer.deserialize_map(Fields)
}

pub(crate) fn report_command(root: &Path, args: &[String]) -> Result<String, String> {
    use crate::workflow_inventory::inside;
    use std::fs::File;
    match args {
        [] => render_report(
            serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?,
        ),
        [prefix] if crate::outcome_setup::slug(prefix) => {
            #[derive(Deserialize)]
            struct SavedJudgment {
                letters: Vec<String>,
                #[serde(deserialize_with = "ordered_fields")]
                judges: Vec<(String, Value)>,
                #[serde(default)]
                agreement: Option<OrderedFields>,
            }
            #[derive(Deserialize)]
            struct OrderedFields(
                #[serde(deserialize_with = "ordered_fields")] Vec<(String, Value)>,
            );
            let runs = inside(root, &format!(".scratch/{prefix}-runs"))?;
            let open = |name| -> Result<File, String> {
                let path = inside(&runs, name)?;
                File::open(&path).map_err(|e| format!("{}: {e}", path.display()))
            };
            let saved: SavedJudgment =
                serde_json::from_reader(std::io::BufReader::new(open("judges.json")?))
                    .map_err(|e| format!("judges.json: {e}"))?;
            let measurements =
                serde_json::from_reader(std::io::BufReader::new(open("measurements.json")?))
                    .map_err(|e| format!("measurements.json: {e}"))?;
            render_report(Report {
                measurements,
                letters: saved.letters,
                judges: saved.judges,
                agreement: saved.agreement.map(|fields| fields.0),
            })
        }
        _ => Err("expected a lowercase run prefix or a report packet on stdin".into()),
    }
}

#[derive(Deserialize)]
struct JudgeAttempt {
    reply: String,
    hits: Vec<String>,
    meta: Value,
    cost: Value,
    models: Vec<String>,
}

pub(crate) fn reparse_judges(root: &Path, args: &[String]) -> Result<String, String> {
    if matches!(args, [flag] if flag == "--help" || flag == "-h") {
        return Ok(
            "Usage: dmb verify-control outcome-judge-reparse [--task TASK] [--run-id ID]\n".into(),
        );
    }
    let (task, run_id) = judge_selection(args, true)?;
    let prefix = run_prefix(task, run_id);
    score_judge_observations(root, task, &prefix, true)
}

pub(crate) fn score_live_judges(root: &Path, args: &[String]) -> Result<String, String> {
    let (task, run_id) = judge_task_args(args)?;
    score_judge_observations(root, task, &run_prefix(task, run_id), false)
}

fn score_judge_observations(
    root: &Path,
    task: &str,
    prefix: &str,
    reparse: bool,
) -> Result<String, String> {
    let observations = crate::outcome_events::load_judge_observations(root, prefix, reparse)?;
    let judges = observations.map(|(model, observation)| {
        let pack = observation.meta["pack"]
            .as_str()
            .expect("validated judge pack");
        let hits = crate::outcome_audit::outside_paths(&observation.calls, pack);
        (
            model,
            JudgeAttempt {
                reply: observation.reply,
                hits,
                meta: observation.meta,
                cost: json!(observation.cost),
                models: observation.models.into_iter().collect(),
            },
        )
    });
    save_judgment(root, task, prefix, judges)
}

pub(crate) fn finalize_judges(root: &Path, args: &[String]) -> Result<String, String> {
    #[derive(Deserialize)]
    struct Input {
        judges: [(String, JudgeAttempt); 2],
    }
    let (task, run_id) = judge_task_args(args)?;
    let input: Input =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
    save_judgment(root, task, &run_prefix(task, run_id), input.judges)
}

fn judge_task_args(args: &[String]) -> Result<(&str, Option<&str>), String> {
    use crate::outcome_setup::slug;
    let (task, run_id) = match args {
        [task] => (task.as_str(), None),
        [task, id] => (task.as_str(), Some(id.as_str())),
        _ => return Err("expected TASK [RUN_ID]".into()),
    };
    if !slug(task) || run_id.is_some_and(|id| !slug(id)) {
        return Err("task and run-id must be lowercase project slugs".into());
    }
    Ok((task, run_id))
}

fn save_judgment(
    root: &Path,
    task: &str,
    prefix: &str,
    judges: [(String, JudgeAttempt); 2],
) -> Result<String, String> {
    use crate::workflow_inventory::inside;
    #[derive(serde::Serialize)]
    struct Saved<'a> {
        letters: &'a [String],
        judges: OrderedMeasurements<'a>,
        #[serde(skip_serializing_if = "Option::is_none")]
        agreement: Option<OrderedMeasurements<'a>>,
        assigned: usize,
        execution_approved: usize,
    }
    let (_, letters, rubric) = judge_context(root, task, prefix)?;
    let count = CRITERION
        .find_iter(rubric.trim_matches(crate::outcome_setup::python_whitespace))
        .count();
    if judges[0].0 == judges[1].0 {
        return Err("expected distinct judge verdicts".into());
    }
    let [first, second] = judges.map(|(model, attempt)| {
        let (scores, error) = match parse(&attempt.reply, &letters, count) {
            Ok(scores) => (scores, None),
            Err(error) => (Value::Null, Some(error)),
        };
        let verdict = eligibility(
            "verdict",
            json!({
                "scores": scores, "error": error, "hits": attempt.hits, "meta": attempt.meta,
                "cost": attempt.cost, "models": attempt.models,
            }),
        )?;
        Ok::<_, String>((model, verdict))
    });
    let (first, second) = (first?, second?);
    let (first_score, second_score) = (&first.1, &second.1);
    let agreement = if first_score["eligible"] == true && second_score["eligible"] == true {
        let values = agreement(&first_score["scores"], &second_score["scores"], &letters)?;
        Some(
            values
                .as_object()
                .ok_or("expected agreement metrics")?
                .iter()
                .map(|(key, value)| (key.clone(), value.clone()))
                .collect::<Vec<_>>(),
        )
    } else {
        None
    };
    let runs = inside(root, &format!(".scratch/{prefix}-runs"))?;
    let read = |name| -> Result<Value, String> {
        let path = inside(&runs, name)?;
        let file = fs::File::open(&path).map_err(|e| format!("{}: {e}", path.display()))?;
        serde_json::from_reader(std::io::BufReader::new(file)).map_err(|e| format!("{name}: {e}"))
    };
    let measurements = read("measurements.json")?;
    let (assigned, execution_approved) = execution_counts(&read("key.json")?, &measurements)?;
    let Value::Object(measurements) = measurements else {
        return Err("expected measurements object".into());
    };
    let report = Report {
        measurements,
        letters,
        judges: vec![first, second],
        agreement,
    };
    let saved = Saved {
        letters: &report.letters,
        judges: OrderedMeasurements(&report.judges),
        agreement: report.agreement.as_deref().map(OrderedMeasurements),
        assigned,
        execution_approved,
    };
    let mut text = serde_json::to_string_pretty(&saved).map_err(|e| e.to_string())?;
    text.push('\n');
    let output = render_report(report)?;
    dmb_core::paths::atomic_write_text(&inside(&runs, "judges.json")?, &text)
        .map_err(|e| format!("judges.json: {e}"))?;
    Ok(output)
}

fn render_report(report: Report) -> Result<String, String> {
    let mut out = String::new();
    for (model, judge) in &report.judges {
        write_judge_status(&mut out, model, judge)?;
    }
    write_candidate_table(&mut out, &report)?;
    if let Some(agreement) = report.agreement {
        use std::fmt::Write;
        out.push_str("agreement: {");
        for (index, (key, value)) in agreement.into_iter().enumerate() {
            if index != 0 {
                out.push_str(", ");
            }
            write!(out, "'{key}': {}", display_scalar(&value))
                .map_err(|error| error.to_string())?;
        }
        out.push_str("}\n");
    }
    Ok(out)
}

fn write_judge_status(out: &mut String, model: &str, judge: &Value) -> Result<(), String> {
    use std::fmt::Write;
    let hits = judge["outside_paths"]
        .as_array()
        .ok_or("missing outside paths")?;
    let parsed = if judge["scores"]
        .as_object()
        .is_some_and(|scores| !scores.is_empty())
    {
        "parsed"
    } else {
        "MISSING"
    };
    let contaminated = if judge["contaminated"] == true {
        "  CONTAMINATED"
    } else {
        ""
    };
    writeln!(
        out,
        "{model}: ${}  scores {parsed}  outside {}{contaminated}",
        display_scalar(&judge["cost"]),
        hits.len()
    )
    .map_err(|error| error.to_string())?;
    if let Some(error) = judge["parse_error"]
        .as_str()
        .filter(|error| !error.is_empty())
    {
        writeln!(
            out,
            "    parse error: {error} (fix the reply.md, then judge --reparse)"
        )
        .map_err(|error| error.to_string())?;
    }
    for hit in hits {
        writeln!(out, "    outside: {}", display_scalar(hit)).map_err(|error| error.to_string())?;
    }
    Ok(())
}

fn write_candidate_table(out: &mut String, report: &Report) -> Result<(), String> {
    use std::fmt::Write;
    out.push_str("letter variant   hidden  cost     calls  wall   ");
    for (index, (model, _)) in report.judges.iter().enumerate() {
        if index != 0 {
            out.push_str("  ");
        }
        out.push_str(model);
    }
    out.push('\n');
    let by_label: std::collections::BTreeMap<_, _> = report
        .measurements
        .values()
        .filter_map(|m| Some((m["label"].as_str()?, m)))
        .collect();
    for letter in &report.letters {
        let m = by_label
            .get(letter.as_str())
            .ok_or_else(|| format!("missing measurement for {letter}"))?;
        let wall = &m["wall_seconds"];
        let wall = if wall.is_null() || wall.as_f64() == Some(0.0) {
            "-".into()
        } else {
            display_scalar(wall)
        };
        write!(
            out,
            "{letter}      {:9} {:>2}/{:<3} ${:<7} {:>5}  {wall}s  ",
            display_scalar(&m["variant"]),
            display_scalar(&m["hidden"]["passed"]),
            display_scalar(&m["hidden"]["total"]),
            display_scalar(&m["cost"]),
            display_scalar(&m["tool_calls"])
        )
        .map_err(|error| error.to_string())?;
        for (index, (_, judge)) in report.judges.iter().enumerate() {
            if index != 0 {
                out.push_str("  ");
            }
            if judge["eligible"] == true {
                let total = judge["scores"][letter]
                    .get("total")
                    .ok_or_else(|| format!("missing eligible score for {letter}"))?;
                out.push_str(&display_scalar(total));
            } else {
                out.push('-');
            }
        }
        if m["contaminated"] == true {
            out.push_str("  CONTAMINATED");
        }
        out.push('\n');
    }
    Ok(())
}

pub(crate) fn command(args: &[String]) -> Result<Value, String> {
    #[derive(Deserialize)]
    struct Parse {
        reply: String,
        letters: Vec<String>,
        count: usize,
    }
    #[derive(Deserialize)]
    struct Agreement {
        first: Value,
        second: Value,
        letters: Vec<String>,
    }
    match args {
        [action] if action == "parse" => {
            let input: Parse =
                serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
            Ok(match parse(&input.reply, &input.letters, input.count) {
                Ok(scores) => json!([scores, null]),
                Err(error) => json!([null, error]),
            })
        }
        [action] if action == "agreement" => {
            let input: Agreement =
                serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
            agreement(&input.first, &input.second, &input.letters)
        }
        [action]
            if matches!(
                action.as_str(),
                "execution-passed" | "execution-summary" | "verdict"
            ) =>
        {
            let packet =
                serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
            eligibility(action, packet)
        }
        _ => Err("expected a judge scoring action and a JSON packet on stdin".into()),
    }
}
