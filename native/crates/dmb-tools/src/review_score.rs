use dmb_core::crypto::sha256_hex;
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::path::Path;

fn array<'a>(value: &'a Value, name: &str) -> Result<&'a [Value], String> {
    value
        .as_array()
        .map(Vec::as_slice)
        .ok_or_else(|| format!("{name} must be an array"))
}

fn text<'a>(value: &'a Value, name: &str) -> Result<&'a str, String> {
    value
        .as_str()
        .filter(|value| !value.is_empty())
        .ok_or_else(|| format!("missing or invalid {name}"))
}

fn optional_array<'a>(value: &'a Value, key: &str) -> Result<&'a [Value], String> {
    value.get(key).map_or(Ok(&[]), |value| array(value, key))
}

fn canonical_json(value: &Value, out: &mut Vec<u8>) {
    match value {
        Value::Object(values) => {
            out.push(b'{');
            let mut fields: Vec<_> = values.iter().collect();
            fields.sort_unstable_by(|(a, _), (b, _)| a.cmp(b));
            for (index, (key, value)) in fields.into_iter().enumerate() {
                if index != 0 {
                    out.push(b',');
                }
                serde_json::to_writer(&mut *out, key).expect("serialize JSON key into Vec");
                out.push(b':');
                canonical_json(value, out);
            }
            out.push(b'}');
        }
        Value::Array(values) => {
            out.push(b'[');
            for (index, value) in values.iter().enumerate() {
                if index != 0 {
                    out.push(b',');
                }
                canonical_json(value, out);
            }
            out.push(b']');
        }
        Value::Number(number) if number.is_f64() => {
            out.extend_from_slice(
                python_json_float(number.as_f64().expect("finite JSON float")).as_bytes(),
            );
        }
        _ => serde_json::to_writer(out, value).expect("serialize JSON scalar into Vec"),
    }
}

pub(crate) fn python_json_float(number: f64) -> String {
    let rendered = format!("{number:?}");
    let Some((mantissa, exp)) = rendered.split_once('e') else {
        return rendered;
    };
    let exp: i32 = exp.parse().expect("float exponent");
    format!("{mantissa}e{exp:+03}")
}

pub(crate) fn digest(value: &Value) -> String {
    let mut bytes = Vec::new();
    canonical_json(value, &mut bytes);
    sha256_hex(&bytes)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn digest_uses_legacy_unicode_and_float_spelling() {
        let value = json!({"évidence": [1e-7, 1e16, 1e-4, -0.0, 1.0]});
        assert_eq!(
            digest(&value),
            sha256_hex("{\"évidence\":[1e-07,1e+16,0.0001,-0.0,1.0]}".as_bytes())
        );
    }
}

fn validate_corpus(corpus: &Value) -> Result<(), String> {
    if corpus["schema"] != 1 {
        return Err("unsupported corpus schema".into());
    }
    let mut ids = BTreeSet::new();
    let mut labels = BTreeSet::new();
    let mut projects = BTreeMap::new();
    let mut pairs = BTreeMap::<_, Vec<_>>::new();
    let mut bug_count = 0;
    let slug = regex::Regex::new(r"(?i-u)^[a-z0-9][a-z0-9_-]*$").expect("fixed regex");
    let device =
        regex::Regex::new(r"(?i-u)^(?:con|prn|aux|nul|com[1-9]|lpt[1-9])$").expect("fixed regex");
    let oid = regex::Regex::new(r"^(?:[0-9a-f]{40}|[0-9a-f]{64})$").expect("fixed regex");
    for c in array(&corpus["cases"], "cases")? {
        let id = c["id"]
            .as_str()
            .ok_or("case ids must be portable directory slugs")?;
        if !slug.is_match(id) || device.is_match(id) {
            return Err("case ids must be portable directory slugs".into());
        }
        if !ids.insert(id.to_ascii_lowercase()) {
            return Err("duplicate case id".into());
        }
        let split = text(&c["split"], "split")?;
        let kind = text(&c["kind"], "kind")?;
        if !matches!(split, "calibration" | "holdout") || !matches!(kind, "bug" | "clean") {
            return Err(format!("invalid case classification: {id}"));
        }
        text(&c["diff"], "diff")?;
        text(&c["source_url"], "source URL")?;
        if !oid.is_match(text(&c["commit"], "commit")?) {
            return Err(format!("case commit must be a full object ID: {id}"));
        }
        let is_bug = kind == "bug";
        validate_labels(c, id, is_bug, &mut labels)?;
        bug_count += usize::from(is_bug);
        let project = text(&c["project"], "project")?;
        if *projects.entry(project).or_insert(split) != split {
            return Err(format!("project {project} crosses calibration and holdout"));
        }
        pairs
            .entry(text(&c["pair"], "matched-patch pair")?)
            .or_default()
            .push(c);
        validate_case_context(&c["context"], id, &oid)?;
    }
    if bug_count < 4
        || !projects.values().any(|split| *split == "calibration")
        || !projects.values().any(|split| *split == "holdout")
    {
        return Err(
            "corpus requires at least four bugs across two projects and project-separated splits"
                .into(),
        );
    }
    for (pair, members) in pairs {
        validate_pair(pair, &members)?;
    }
    Ok(())
}

fn validate_labels<'a>(
    case: &'a Value,
    id: &str,
    is_bug: bool,
    labels: &mut BTreeSet<&'a str>,
) -> Result<(), String> {
    let expected = optional_array(case, "expected_bugs")?;
    if !is_bug {
        return if expected.is_empty() {
            Ok(())
        } else {
            Err(format!("clean control has expected bug labels: {id}"))
        };
    }
    if expected.is_empty() {
        return Err(format!("bug case has no expected label: {id}"));
    }
    let case_labels = expected
        .iter()
        .map(|label| text(label, "expected bug label"))
        .collect::<Result<BTreeSet<_>, _>>()?;
    if case_labels.len() != expected.len() || !labels.is_disjoint(&case_labels) {
        return Err(format!("expected bug labels must be globally unique: {id}"));
    }
    labels.extend(case_labels);
    Ok(())
}

fn validate_case_context(context: &Value, id: &str, oid: &regex::Regex) -> Result<(), String> {
    if context["repository"].is_string()
        && ["base", "head"]
            .iter()
            .all(|key| context[key].as_str().is_some_and(|s| oid.is_match(s)))
    {
        Ok(())
    } else {
        Err(format!(
            "missing or invalid case-pinned context metadata: {id}"
        ))
    }
}

fn validate_pair(pair: &str, members: &[&Value]) -> Result<(), String> {
    let [a, b] = members else {
        return Err(format!("invalid matched-patch pair: {pair}"));
    };
    let (reverse, forward) = if a["input_direction"] == "reverse-repair" {
        (*a, *b)
    } else {
        (*b, *a)
    };
    if reverse["input_direction"] != "reverse-repair"
        || forward["input_direction"] != "forward-repair"
        || reverse["project"] != forward["project"]
        || reverse["split"] != forward["split"]
    {
        return Err(format!("invalid matched-patch pair: {pair}"));
    }
    let (before, after) = (&reverse["context"], &forward["context"]);
    if before["repository"] != after["repository"]
        || before["base"] != reverse["commit"]
        || after["head"] != forward["commit"]
        || before["head"] != after["base"]
        || reverse["commit"] != forward["commit"]
    {
        return Err(format!(
            "paired context must match immutable forward and reverse patch heads: {pair}"
        ));
    }
    Ok(())
}

fn validate_scoring_receipt<'a>(
    item: &'a Value,
    result: &'a Value,
    case: &'a Value,
    id: &str,
) -> Result<(&'a str, &'a [Value], &'a [Value]), String> {
    let status = text(&result["status"], "case status")?;
    if item["status"] != status || item["error"] != result["error"] {
        return Err(format!("adjudication changed run status or error for {id}"));
    }
    let expected = optional_array(case, "expected_bugs")?;
    if array(&item["expected_bugs"], "expected_bugs")? != expected {
        return Err(format!("adjudication changed expected labels for {id}"));
    }
    let originals = optional_array(result, "findings")?;
    let findings = array(&item["findings"], "findings")?;
    if findings.len() != originals.len() {
        return Err(format!("adjudication changed finding count for {id}"));
    }
    for (row, original) in findings.iter().zip(originals) {
        if row.get("finding") != Some(original) || row["finding_sha256"] != digest(original) {
            return Err(format!("adjudication changed model finding for {id}"));
        }
    }
    Ok((status, expected, findings))
}

fn count_findings(
    findings: &[Value],
    expected: &[Value],
    id: &str,
) -> Result<(usize, usize), String> {
    let mut mapped = BTreeSet::new();
    for row in findings {
        let decision = row["adjudication"].as_str();
        let target = &row["maps_to"];
        if row["rationale"]
            .as_str()
            .is_none_or(|s| s.trim().is_empty())
        {
            return Err(format!("pending or unsupported adjudication for {id}"));
        }
        match decision {
            Some("true_positive") if expected.contains(target) => {
                mapped.insert(text(target, "bug label")?);
            }
            Some("true_positive") => {
                return Err(format!("true positive must map to an expected bug in {id}"))
            }
            Some("false_positive") if target.is_null() => (),
            Some("false_positive") => {
                return Err(format!(
                    "false positive must not map to an expected bug in {id}"
                ))
            }
            _ => return Err(format!("pending or unsupported adjudication for {id}")),
        }
    }
    Ok((mapped.len(), findings.len() - mapped.len()))
}

#[derive(Default)]
struct Totals {
    tp: usize,
    fp: usize,
    expected: usize,
    clean: usize,
    clean_fp: usize,
    valid_expected: usize,
    valid_clean: usize,
    failed_bug: usize,
    failed_clean: usize,
    invalid: Vec<Value>,
}

impl Totals {
    fn add(&mut self, item: &Value, result: &Value, case: &Value, id: &str) -> Result<(), String> {
        let (status, expected, findings) = validate_scoring_receipt(item, result, case, id)?;
        let bug = case["kind"] == "bug";
        if bug {
            self.expected += expected.len();
        } else {
            self.clean += 1;
        }
        if status != "valid" {
            if !findings.is_empty() {
                return Err(format!("failed case {id} must not contain findings"));
            }
            if bug {
                self.failed_bug += 1;
            } else {
                self.failed_clean += 1;
            }
            self.invalid.push(json!({"case_id": id, "error": result["error"].as_str().filter(|s| !s.is_empty()).unwrap_or(status)}));
            return Ok(());
        }
        if bug {
            self.valid_expected += expected.len();
        } else {
            self.valid_clean += 1;
        }
        let (tp, fp) = count_findings(findings, expected, id)?;
        self.tp += tp;
        self.fp += fp;
        self.clean_fp += usize::from(!bug && fp != 0);
        Ok(())
    }

    fn metrics(self) -> Value {
        let ratio = |a: usize, b: usize| (b != 0).then(|| a as f64 / b as f64);
        json!({"true_positives": self.tp, "false_positives": self.fp, "missed_expected_bugs": self.expected - self.tp,
            "precision": ratio(self.tp, self.tp + self.fp), "bug_recall": ratio(self.tp, self.expected),
            "clean_case_false_positive_rate": ratio(self.clean_fp, self.valid_clean),
            "expected_bug_denominator_including_failures": self.expected, "valid_expected_bug_denominator": self.valid_expected,
            "valid_true_positives": self.tp, "clean_case_attempts": self.clean, "valid_clean_cases": self.valid_clean,
            "failed_bug_cases": self.failed_bug, "failed_clean_cases": self.failed_clean, "invalid_cases": self.invalid})
    }
}

fn score(
    run: &Value,
    adjudication: &Value,
    corpus: &Value,
    run_digest: &str,
) -> Result<Value, String> {
    let identity = [
        "model_requested",
        "model_observed",
        "cli",
        "mode",
        "settings",
        "corpus_sha256",
    ];
    if adjudication["run_sha256"] != run_digest
        || identity.iter().any(|key| adjudication[key] != run[key])
    {
        return Err(
            "adjudication does not match exact run/corpus/model/CLI version/mode/settings".into(),
        );
    }
    if run["corpus_sha256"] != digest(corpus) {
        return Err("current corpus differs from the corpus bound to the run".into());
    }
    let results = optional_array(run, "results")?;
    let worksheets = array(&adjudication["cases"], "adjudication cases")?;
    if !worksheets
        .iter()
        .map(|row| &row["case_id"])
        .eq(results.iter().map(|row| &row["case_id"]))
    {
        return Err("adjudication must contain exactly one row for every run case in order".into());
    }
    let cases = scoring_cases(corpus)?;
    let mut totals = Totals::default();
    let mut seen = BTreeSet::new();
    for (item, result) in worksheets.iter().zip(results) {
        let id = text(&result["case_id"], "case id")?;
        if !seen.insert(id) {
            return Err(format!("duplicate run case: {id}"));
        }
        totals.add(
            item,
            result,
            cases.get(id).ok_or_else(|| format!("unknown case {id}"))?,
            id,
        )?;
    }
    Ok(totals.metrics())
}

fn scoring_cases(corpus: &Value) -> Result<BTreeMap<&str, &Value>, String> {
    let mut cases = BTreeMap::new();
    let mut ids = BTreeSet::new();
    let mut labels = BTreeSet::new();
    for case in array(&corpus["cases"], "corpus cases")? {
        let id = text(&case["id"], "case id")?;
        if !ids.insert(id.to_ascii_lowercase()) {
            return Err(format!("duplicate corpus case: {id}"));
        }
        let is_bug = match case["kind"].as_str() {
            Some("bug") => true,
            Some("clean") => false,
            _ => return Err(format!("invalid case classification: {id}")),
        };
        validate_labels(case, id, is_bug, &mut labels)?;
        cases.insert(id, case);
    }
    Ok(cases)
}

fn read(path: &Path) -> Result<Vec<u8>, String> {
    std::fs::read(path).map_err(|e| format!("{}: {e}", path.display()))
}

fn parse(bytes: &[u8]) -> Result<Value, String> {
    serde_json::from_slice(bytes).map_err(|e| e.to_string())
}

pub(crate) fn load_corpus(path: &Path) -> Result<Value, String> {
    let corpus = parse(&read(path)?)?;
    validate_corpus(&corpus)?;
    Ok(corpus)
}

pub(crate) fn prepare(root: &Path, corpus: &str) -> Result<String, String> {
    let corpus = if corpus == "-" {
        let corpus = serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
        validate_corpus(&corpus)?;
        corpus
    } else {
        load_corpus(&root.join(corpus))?
    };
    let count = array(&corpus["cases"], "corpus cases")?.len();
    Ok(format!("validated {count} cases; canonical corpus sha256 {}\nNo downloads or target code execution performed.\n", digest(&corpus)))
}

pub(crate) fn from_files(root: &Path, run: &str, adjudication: &str) -> Result<Value, String> {
    let bytes = read(&root.join(run))?;
    let run = parse(&bytes)?;
    let adjudication = parse(&read(&root.join(adjudication))?)?;
    let corpus = parse(&read(
        &root.join(text(&run["corpus_path"], "corpus path")?),
    )?)?;
    validate_corpus(&corpus)?;
    score(&run, &adjudication, &corpus, &sha256_hex(&bytes))
}

pub(crate) fn adjudicate(
    root: &Path,
    run_file: &str,
    output: &str,
) -> Result<std::path::PathBuf, String> {
    use dmb_core::paths::{inside, real_path};
    use std::io::Write;
    let scratch = real_path(&root.join(".scratch/review-runs"));
    let out = real_path(&root.join(output));
    if out == scratch || !inside(&out, &scratch) || !inside(&scratch, &real_path(root)) {
        return Err("adjudication output must be under .scratch/review-runs".into());
    }
    let bytes = read(&root.join(run_file))?;
    let run = parse(&bytes)?;
    let corpus = parse(&read(
        &root.join(text(&run["corpus_path"], "corpus path")?),
    )?)?;
    validate_corpus(&corpus)?;
    if run["corpus_sha256"] != digest(&corpus) {
        return Err("current corpus differs from the corpus bound to the run".into());
    }
    let cases = scoring_cases(&corpus)?;
    let mut observed = BTreeSet::new();
    let mut worksheets = Vec::new();
    let mut seen = BTreeSet::new();
    for result in array(&run["results"], "run results")? {
        let id = text(&result["case_id"], "case id")?;
        if !seen.insert(id) {
            return Err(format!("duplicate run case: {id}"));
        }
        let case = cases.get(id).ok_or_else(|| format!("unknown case {id}"))?;
        if let Some(model) = result["model_observed"].as_str().filter(|s| !s.is_empty()) {
            observed.insert(model);
        }
        let findings: Vec<_> = optional_array(result, "findings")?
            .iter()
            .map(|finding| {
                json!({
                    "finding_sha256": digest(finding), "finding": finding, "maps_to": null,
                    "adjudication": "", "rationale": ""
                })
            })
            .collect();
        worksheets.push(json!({"case_id": id, "status": text(&result["status"], "case status")?,
            "error": result["error"], "expected_bugs": optional_array(case, "expected_bugs")?, "findings": findings}));
    }
    let worksheet = json!({"schema": 1, "run_sha256": sha256_hex(&bytes),
        "corpus_sha256": run["corpus_sha256"], "model_requested": run["model_requested"],
        "model_observed": observed, "cli": run["cli"], "mode": run["mode"],
        "settings": run["settings"], "cases": worksheets});
    std::fs::create_dir_all(out.parent().ok_or("missing output directory")?)
        .map_err(|e| e.to_string())?;
    let mut file = std::fs::OpenOptions::new()
        .write(true)
        .create_new(true)
        .open(&out)
        .map_err(|e| format!("{}: {e}", out.display()))?;
    serde_json::to_writer_pretty(&mut file, &worksheet).map_err(|e| e.to_string())?;
    file.write_all(b"\n").map_err(|e| e.to_string())?;
    Ok(out)
}

const BINDING_FIELDS: [&str; 8] = [
    "schema", "base", "head", "patch_sha256", "changed_paths", "context", "dependencies", "files",
];

fn hex_id(value: &Value, widths: &[usize]) -> bool {
    value.as_str().is_some_and(|id| {
        widths.contains(&id.len()) && id.bytes().all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
    })
}

fn valid_binding(binding: &Value) -> bool {
    binding["schema"].as_u64() == Some(1)
        && hex_id(&binding["base"], &[40, 64])
        && hex_id(&binding["head"], &[40, 64])
        && hex_id(&binding["patch_sha256"], &[64])
        && binding["changed_paths"].as_array().is_some_and(|paths| paths.iter().all(Value::is_string))
        && ["context", "dependencies", "files"].iter().all(|key| binding[*key].is_object())
}

pub(crate) fn portable_review_path(path: &str) -> Result<&str, String> {
    let reserved = |part: &str| {
        let stem = part.split('.').next().unwrap_or_default().to_ascii_uppercase();
        matches!(stem.as_str(), "CON" | "PRN" | "AUX" | "NUL")
            || (stem.len() == 4 && (stem.starts_with("COM") || stem.starts_with("LPT"))
                && matches!(stem.as_bytes()[3], b'1'..=b'9'))
    };
    if path.bytes().any(|b| b < 32 || b"\\:<>\"|?*".contains(&b))
        || path.split('/').any(|part| part.is_empty() || part.ends_with(['.', ' '])
            || part.eq_ignore_ascii_case(".git") || reserved(part))
    {
        return Err("paths must be portable, canonical repository-relative files".into());
    }
    Ok(path)
}

fn binding_tree(repo: &Path, revision: &str) -> Result<BTreeMap<String, Value>, String> {
    use crate::github_app::review_context::git_bounded;
    if !hex_id(&json!(revision), &[40, 64]) {
        return Err("base and head require full lowercase commit object IDs".into());
    }
    let object = format!("{revision}^{{commit}}");
    let resolved = git_bounded(repo, &["rev-parse", "--verify", &object], 256, 30)?;
    if std::str::from_utf8(&resolved).map_err(|e| e.to_string())?.trim() != revision {
        return Err("revision must identify a commit, not a tag".into());
    }
    let tree = git_bounded(repo, &["ls-tree", "-rz", "--full-tree", revision], 16 * 1024 * 1024, 30)?;
    let tree = std::str::from_utf8(&tree).map_err(|e| e.to_string())?;
    let mut entries = BTreeMap::new();
    let mut folded = BTreeSet::new();
    for row in tree.split_terminator('\0') {
        let (meta, path) = row.split_once('\t').ok_or("invalid Git tree record")?;
        portable_review_path(path)?;
        let mut fields = meta.split_ascii_whitespace();
        let mode = fields.next().ok_or("missing Git mode")?;
        if !matches!(mode, "100644" | "100755") || fields.next() != Some("blob") {
            return Err(format!("unsupported non-regular Git tree entry: {path}"));
        }
        let blob = fields.next().ok_or("missing Git blob ID")?;
        if !folded.insert(path.to_lowercase()) || entries.len() == 10_000 {
            return Err(format!("case-colliding path or Git tree file limit exceeded: {path}"));
        }
        entries.insert(path.to_owned(), json!({"blob":blob,"mode":mode}));
    }
    Ok(entries)
}

fn binding_context(input: &Value, base: &BTreeMap<String, Value>, head: &BTreeMap<String, Value>) -> Result<Value, String> {
    let mut context = BTreeMap::new();
    for value in optional_array(input, "context")? {
        let path = portable_review_path(text(value, "context path")?)?;
        if !base.contains_key(path) && !head.contains_key(path) {
            return Err(format!("context input absent from both pinned trees: {path}"));
        }
        if context.insert(path, json!({"base":base.get(path),"head":head.get(path)})).is_some() {
            return Err("context must be a unique list of repository paths".into());
        }
    }
    Ok(json!(context))
}

fn declared_dependencies(deps: &Value, base: &BTreeMap<String, Value>, head: &BTreeMap<String, Value>) -> Result<Value, String> {
    let mut dependencies = BTreeMap::new();
    for dep in array(deps, "file dependencies")? {
        let dep = portable_review_path(text(dep, "dependency path")?)?;
        if !base.contains_key(dep) && !head.contains_key(dep) {
            return Err(format!("declared dependency absent from pinned trees: {dep}"));
        }
        if dependencies.insert(dep, head.get(dep)).is_some() {
            return Err("file dependency paths must be unique lists".into());
        }
    }
    Ok(json!(dependencies))
}

fn binding_files(spec: Option<&Value>, base: &BTreeMap<String, Value>, head: &BTreeMap<String, Value>) -> Result<Value, String> {
    let mut declared = BTreeMap::new();
    if let Some(spec) = spec.filter(|value| !value.is_null()) {
        for (path, deps) in spec.as_object().ok_or("file_dependencies must map paths to dependency lists")? {
            portable_review_path(path)?;
            if !base.contains_key(path) && !head.contains_key(path) {
                return Err(format!("reviewed file absent from pinned trees: {path}"));
            }
            declared.insert(path, declared_dependencies(deps, base, head)?);
        }
    }
    let files: BTreeMap<_, _> = base.keys().chain(head.keys()).collect::<BTreeSet<_>>().into_iter().map(|path| {
        let before = base.get(path).unwrap_or(&Value::Null);
        let after = head.get(path).unwrap_or(&Value::Null);
        (path, json!({"base_blob":before["blob"],"head_blob":after["blob"],
            "base_mode":before["mode"],"head_mode":after["mode"],"dependencies":declared.get(path)}))
    }).collect();
    Ok(json!(files))
}

pub(crate) fn create_review_evidence(root: &Path, output: &str, result: &Value) -> Result<(), String> {
    use dmb_core::paths::{inside, real_path};
    use std::io::Write;
    let scratch = real_path(&root.join(".scratch"));
    let output = real_path(&root.join(output));
    if output == scratch || !inside(&output, &scratch) || scratch == real_path(root) || !inside(&scratch, root) {
        return Err("evidence output must remain under .scratch".into());
    }
    std::fs::create_dir_all(output.parent().ok_or("missing output directory")?).map_err(|e| e.to_string())?;
    let mut file = std::fs::OpenOptions::new().write(true).create_new(true).open(&output).map_err(|e| e.to_string())?;
    serde_json::to_writer_pretty(&mut file, result).map_err(|e| e.to_string())?;
    file.write_all(b"\n").map_err(|e| e.to_string())
}

pub(crate) fn bind_change_command(root: &Path, args: &[String]) -> Result<Value, String> {
    use crate::github_app::review_context::git_bounded;
    let mut context = Vec::new();
    let mut flags = BTreeMap::new();
    let mut pairs = args.chunks_exact(2);
    for pair in &mut pairs {
        match pair[0].as_str() {
            "--context" => context.push(&pair[1]),
            flag if matches!(flag, "--repo" | "--base" | "--head" | "--dependencies" | "--file-dependencies" | "--out") => {
                if flags.insert(flag, pair[1].as_str()).is_some() {
                    return Err(format!("repeated argument: {flag}"));
                }
            }
            flag => return Err(format!("unexpected argument: {flag}")),
        }
    }
    if !pairs.remainder().is_empty() {
        return Err("expected a value after each option".into());
    }
    let required = |key| flags.get(key).copied().ok_or_else(|| format!("{key} is required"));
    let repo = root.join(required("--repo")?);
    let base = required("--base")?;
    let head = required("--head")?;
    let load = |path: &str| parse(&read(&root.join(path))?);
    let dependencies = load(required("--dependencies")?)?;
    if !dependencies.as_object().is_some_and(|values| values.iter().all(|(key, val)| !key.is_empty() && val.as_str().is_some_and(|s| !s.is_empty()))) {
        return Err("dependencies must map names to exact nonempty version or digest bindings".into());
    }
    let file_dependencies = flags.get("--file-dependencies").map(|path| load(path)).transpose()?;
    let before = binding_tree(&repo, base)?;
    let after = binding_tree(&repo, head)?;
    let context = binding_context(&json!({"context": context}), &before, &after)?;
    let files = binding_files(file_dependencies.as_ref(), &before, &after)?;
    let changed = before.keys().chain(after.keys()).filter(|path| before.get(*path) != after.get(*path)).collect::<BTreeSet<_>>();
    let attr_source = format!("--attr-source={head}");
    let empty = if cfg!(windows) { "core.attributesFile=NUL" } else { "core.attributesFile=/dev/null" };
    let patch = git_bounded(&repo, &[
        "-c", empty, "-c", "core.quotePath=true", "-c", "diff.suppressBlankEmpty=false",
        &attr_source, "diff", "--patch", "--no-ext-diff", "--no-textconv", "--binary",
        "--full-index", "--no-renames", "--no-color", "--no-relative", "--src-prefix=a/",
        "--dst-prefix=b/", "--diff-algorithm=myers", "--no-indent-heuristic", "--unified=3",
        "--inter-hunk-context=0", "-O/dev/null", base, head, "--",
    ], 16 * 1024 * 1024, 30)?;
    let result = json!({"schema":1,"base":base,"head":head,"patch_sha256":sha256_hex(&patch),"changed_paths":changed,
        "context":context,"dependencies":dependencies,"files":files});
    if let Some(output) = flags.get("--out") {
        create_review_evidence(root, output, &result)?;
    }
    Ok(result)
}

fn unchanged_diagnostic_path(previous: &Value, current: &Value, path: &str) -> bool {
    let old = &previous["files"][path];
    let new = &current["files"][path];
    old.is_object() && new.is_object()
        && hex_id(&old["head_blob"], &[40, 64]) && old["head_blob"] == new["head_blob"]
        && matches!(old["head_mode"].as_str(), Some("100644" | "100755"))
        && old["head_mode"] == new["head_mode"]
        && old["dependencies"].is_object() && old["dependencies"] == new["dependencies"]
}

fn changed_paths(binding: &Value) -> Result<BTreeSet<&str>, String> {
    optional_array(binding, "changed_paths")?.iter()
        .map(|path| portable_review_path(text(path, "changed path")?))
        .collect()
}

fn stale_binding_fields(previous: &Value, current: &Value) -> Result<Vec<&'static str>, String> {
    let bindings = [previous, current];
    let [Some(old), Some(new)] = bindings.map(Value::as_object) else {
        return Err("incremental bindings must be objects".into());
    };
    let mut stale: Vec<_> = BINDING_FIELDS.into_iter().filter(|key| old.get(*key).is_none() || old.get(*key) != new.get(*key)).collect();
    if !bindings.into_iter().all(valid_binding) {
        stale.push("invalid_binding");
    }
    if [old, new].into_iter().any(|obj| obj.len() != BINDING_FIELDS.len() || !BINDING_FIELDS.iter().all(|key| obj.contains_key(*key))) {
        stale.push("binding_schema");
    }
    Ok(stale)
}

fn incremental_review(previous: &Value, current: &Value, diagnostics: &[Value]) -> Result<Value, String> {
    let stale = stale_binding_fields(previous, current)?;
    let old_paths = changed_paths(previous)?;
    let new_paths = changed_paths(current)?;
    if !diagnostics.iter().all(|item| item.is_object() && item.get("file").is_none_or(|file| file.is_null() || file.is_string())) {
        return Err("incremental diagnostics must be finding records with optional string file paths".into());
    }
    let mode = if stale.is_empty() { "reuse" }
        else if previous["head"] == current["base"] && !stale.iter().any(|key| matches!(*key, "schema" | "context" | "dependencies" | "invalid_binding" | "binding_schema")) { "delta" }
        else { "full" };
    let mut paths = if mode == "reuse" { BTreeSet::new() } else { new_paths };
    let mut carried = Vec::new();
    if mode == "full" {
        paths.extend(old_paths);
    }
    if mode != "reuse" {
        for item in diagnostics {
            let Some(path) = item["file"].as_str() else { continue };
            if mode == "delta" {
                portable_review_path(path)?;
                if unchanged_diagnostic_path(previous, current, path) {
                    let finding: serde_json::Map<_, _> = ["id", "file", "line", "severity", "claim", "evidence"].into_iter()
                        .filter_map(|key| item.get(key).map(|value| (key.to_owned(), value.clone()))).collect();
                    carried.push(json!({"finding": finding, "source_head": previous["head"], "target_head": current["head"], "approval": false}));
                    continue;
                }
            }
            paths.insert(path);
        }
    }
    Ok(json!({"mode": mode, "stale_fields": stale, "binding_sha256": digest(current),
        "carry_forward": carried, "review_paths": paths, "carry_votes": false, "carry_approval": false,
        "review_base": current["base"], "review_head": current["head"]}))
}

pub(crate) fn parse_incremental_input(bytes: &[u8]) -> Result<Value, String> {
    static TOKENS: std::sync::LazyLock<regex::bytes::Regex> = std::sync::LazyLock::new(|| {
        regex::bytes::Regex::new(r#""(?:[^"\\]|\\.)*"|(-?[0-9]+)(?:[.][0-9]+)?(?:[eE][+-]?[0-9]+)?"#)
            .expect("fixed JSON token regex")
    });
    let value = parse(bytes)?;
    for m in TOKENS.captures_iter(bytes) {
        let (Some(token), Some(integer)) = (m.get(0), m.get(1)) else { continue };
        if integer.end() != token.end() {
            continue;
        }
        let text = std::str::from_utf8(integer.as_bytes()).map_err(|e| e.to_string())?;
        if text.parse::<i64>().is_err() && text.parse::<u64>().is_err() {
            return Err("incremental evidence contains an integer outside the supported lossless range".into());
        }
    }
    Ok(value)
}

#[test]
fn incremental_review_rejects_rounded_integers() {
    assert!(parse_incremental_input(br#"{"value":18446744073709551616}"#).is_err());
    assert!(parse_incremental_input(br#"{"value":-9223372036854775809}"#).is_err());
    assert!(parse_incremental_input(br#"{"value":18446744073709551615,"text":"18446744073709551616"}"#).is_ok());
}

pub(crate) fn exact_fields(value: &Value, fields: &[&str]) -> bool {
    value.as_object().is_some_and(|object| {
        object.len() == fields.len() && fields.iter().all(|key| object.contains_key(*key))
    })
}

pub(crate) fn receipt_test_ids(commands: &[Value]) -> Result<Vec<(usize, &str)>, String> {
    let mut tests = Vec::new();
    for (index, command) in commands.iter().enumerate() {
        let fields: &[&str] = match command["type"].as_str() {
            Some("consumer_verifier") => &["type", "test_id"],
            Some("text_contains") => &["type", "path", "text"],
            Some("json_equals") => &["type", "path", "pointer", "expected"],
            Some("python_compiles") => &["type", "path"],
            _ => return Err("unsupported reproduction command".into()),
        };
        if !exact_fields(command, fields) {
            return Err("unknown or missing reproduction command fields".into());
        }
        if command["type"] == "consumer_verifier" {
            let id = text(&command["test_id"], "test identity")?;
            if id.trim().is_empty() {
                return Err("consumer verifier requires a test identity".into());
            }
            tests.push((index, id));
            continue;
        }
        portable_review_path(text(&command["path"], "probe path")?)?;
        if command["type"] == "text_contains" {
            text(&command["text"], "probe text")?;
        }
        if command["type"] == "json_equals" {
            let pointer = command["pointer"].as_str().ok_or("missing JSON pointer")?;
            if (!pointer.is_empty() && !pointer.starts_with('/'))
                || pointer.split('~').skip(1).any(|part| !part.starts_with(['0', '1']))
            {
                return Err("json_equals requires a canonical JSON pointer".into());
            }
        }
    }
    Ok(tests)
}

pub(crate) fn validate_consumer_binding(receipt: &Value, tests: &[(usize, &str)]) -> Result<(), String> {
    let verifier = &receipt["verifier"];
    let approval = &receipt["verifier_approval_sha256"];
    if tests.is_empty() {
        return if verifier.is_null() && approval.is_null() { Ok(()) }
            else { Err("verifier authorization supplied without a consumer command".into()) };
    }
    if !exact_fields(verifier, &["schema", "script", "script_sha256", "test_id", "finding_sha256", "base", "head"])
        || verifier["schema"].as_u64() != Some(1)
        || !verifier["script"].as_str().is_some_and(|path| !path.trim().is_empty())
        || !hex_id(&verifier["script_sha256"], &[64])
        || approval.as_str() != Some(&digest(verifier))
        || ["finding_sha256", "base", "head"].iter().any(|key| verifier[*key] != receipt[*key])
        || tests.iter().any(|(_, id)| verifier["test_id"].as_str() != Some(id))
    {
        return Err("consumer execution requires matching independent verifier approval".into());
    }
    Ok(())
}

fn consumer_trials(outcomes: &Value, count: usize, tests: &[(usize, &str)]) -> Result<(bool, bool), String> {
    let rows = array(outcomes, "reproduction trials")?;
    let [first, second] = rows else { return Err("incomplete reproduction trials".into()) };
    let columns = |row: &Value| {
        let row = array(row, "reproduction trial")?;
        if row.len() != count || !row.iter().all(Value::is_boolean) {
            return Err("incomplete reproduction trials".to_owned());
        }
        Ok(tests.iter().map(|(index, _)| row[*index] == true).collect::<Vec<_>>())
    };
    let first = columns(first)?;
    let second = columns(second)?;
    Ok((first == second, first.into_iter().all(|observed| observed)))
}

pub(crate) fn reproduction_status(receipt: &Value, count: usize, tests: &[(usize, &str)]) -> Result<&'static str, String> {
    let (base_stable, base_pass) = consumer_trials(&receipt["base_outcomes"], count, tests)?;
    let (head_stable, head_pass) = consumer_trials(&receipt["head_outcomes"], count, tests)?;
    Ok(match (base_stable && head_stable && !tests.is_empty(), base_pass, head_pass) {
        (true, true, false) => "reproduced",
        (true, false, true) => "fixed",
        _ => "inconclusive",
    })
}

fn verified_review_status(receipt: &Value) -> Result<&str, String> {
    let mut unsigned = receipt.clone();
    unsigned.as_object_mut().ok_or("reproduction receipt must be an object")?.remove("receipt_sha256");
    if receipt["receipt_sha256"].as_str() != Some(&digest(&unsigned)) {
        return Err("reproduction receipt digest mismatch".into());
    }
    let plan = ["schema", "case_id", "finding_sha256", "base", "head", "commands"].into_iter()
        .map(|key| receipt.get(key).cloned().map(|value| (key.to_owned(), value)).ok_or("missing plan field"))
        .collect::<Result<serde_json::Map<_, _>, _>>()?;
    if receipt["plan_sha256"].as_str() != Some(&digest(&Value::Object(plan))) {
        return Err("operator approval must equal the canonical plan SHA-256".into());
    }
    let commands = array(&receipt["commands"], "reproduction commands")?;
    if receipt["schema"].as_u64() != Some(1)
        || !receipt["case_id"].as_str().is_some_and(|id| !id.trim().is_empty())
        || !hex_id(&receipt["finding_sha256"], &[64])
        || !(1..=100).contains(&commands.len())
    {
        return Err("invalid typed reproduction plan".into());
    }
    let tests = receipt_test_ids(commands)?;
    validate_consumer_binding(receipt, &tests)?;
    let status = text(&receipt["status"], "reproduction status")?;
    if receipt["actionable"].as_bool() != Some(status == "reproduced") {
        return Err("reproduction actionability contradicts its status".into());
    }
    if status != "blocked" && status != reproduction_status(receipt, commands.len(), &tests)? {
        return Err("reproduction status contradicts trial outcomes".into());
    }
    Ok(status)
}

type ReviewFindingKey<'a> = (&'a str, &'a str);

fn reliability_findings(adjudication: &Value) -> Result<BTreeMap<ReviewFindingKey<'_>, bool>, String> {
    let mut known = BTreeMap::new();
    for case in array(&adjudication["cases"], "adjudication cases")? {
        let id = text(&case["case_id"], "case id")?;
        let mut mapped = BTreeSet::new();
        for row in array(&case["findings"], "adjudication findings")? {
            let hash = text(&row["finding_sha256"], "finding digest")?;
            let positive = row["adjudication"] == "true_positive"
                && mapped.insert(text(&row["maps_to"], "expected bug")?);
            *known.entry((id, hash)).or_insert(false) |= positive;
        }
    }
    Ok(known)
}

pub(crate) fn reliability_receipt_binding(run: &Value, receipt: &Value, case: &str) -> Result<(), String> {
    let binding = &run["context_bindings"][case];
    if !binding.is_object() || ["base", "head"].into_iter().any(|side| {
        !hex_id(&binding[side], &[40, 64]) || binding[side] != receipt[side]
    }) {
        return Err("reproduction must match the pinned review context binding".into());
    }
    Ok(())
}

fn reliability(packet: &Value) -> Result<Value, String> {
    let run = &packet["run"];
    let adjudication = &packet["adjudication"];
    let run_digest = text(&packet["run_digest"], "run digest")?;
    let mut metrics = score(run, adjudication, &packet["corpus"], run_digest)?;
    let known = reliability_findings(adjudication)?;
    let positives = known.values().filter(|&&positive| positive).count();
    let mut seen = BTreeSet::new();
    let mut statuses = BTreeMap::from([("reproduced", 0), ("fixed", 0), ("inconclusive", 0), ("blocked", 0)]);
    let (mut covered, mut reproduced) = (0, 0);
    for receipt in array(&packet["reproductions"], "reproductions")? {
        let status = verified_review_status(receipt)?;
        let id = text(&receipt["case_id"], "case id")?;
        let hash = text(&receipt["finding_sha256"], "finding digest")?;
        reliability_receipt_binding(run, receipt, id)?;
        let key = (id, hash);
        let stale = "reproduction is stale, duplicated, or not bound to this adjudicated run";
        let positive = *known.get(&key).ok_or(stale)?;
        if receipt["run_sha256"] != run_digest || !seen.insert(key) {
            return Err(stale.into());
        }
        *statuses.get_mut(status).ok_or("invalid reproduction status")? += 1;
        covered += usize::from(positive);
        reproduced += usize::from(positive && status == "reproduced");
    }
    let ratio = |count| (positives != 0).then(|| count as f64 / positives as f64);
    metrics["reproduction_statuses"] = json!(statuses);
    metrics["verified_positive_findings"] = json!(positives);
    metrics["reproduced_positive_findings"] = json!(reproduced);
    metrics["reproducibility"] = json!(ratio(reproduced));
    metrics["reproduction_coverage"] = json!(ratio(covered));
    Ok(metrics)
}

pub(crate) fn reliability_command(root: &Path, args: &[String]) -> Result<Value, String> {
    use std::io::Read;
    if matches!(args, [flag] if flag == "--stdin") {
        let mut bytes = Vec::new();
        std::io::stdin().lock().read_to_end(&mut bytes).map_err(|e| e.to_string())?;
        return reliability(&parse_incremental_input(&bytes)?);
    }
    let [run, adjudication, rest @ ..] = args else {
        return Err("expected RUN ADJUDICATION [--reproduction FILE] [--out FILE]".into());
    };
    let load = |path: &str| parse_incremental_input(&read(&root.join(path))?);
    let bytes = read(&root.join(run))?;
    let run = parse_incremental_input(&bytes)?;
    let corpus = load(text(&run["corpus_path"], "corpus path")?)?;
    let mut receipts = Vec::new();
    let mut output = None;
    let mut pairs = rest.chunks_exact(2);
    for pair in &mut pairs {
        match pair[0].as_str() {
            "--reproduction" => receipts.push(load(&pair[1])?),
            "--out" if output.is_none() => output = Some(pair[1].as_str()),
            flag => return Err(format!("unexpected or repeated argument: {flag}")),
        }
    }
    if !pairs.remainder().is_empty() {
        return Err("expected option-value pairs".into());
    }
    let result = reliability(&json!({"run":run,"adjudication":load(adjudication)?,"corpus":corpus,
        "run_digest":sha256_hex(&bytes),"reproductions":receipts}))?;
    if let Some(path) = output {
        create_review_evidence(root, path, &result)?;
    }
    Ok(result)
}

fn unresolved_review_blockers<'a>(previous: &'a Value, binding: &Value, findings: &'a [Value], resolutions: &[Value]) -> Result<Vec<&'a Value>, String> {
    let mut blockers = Vec::new();
    for finding in optional_array(previous, "open_blockers")?.iter().chain(findings.iter().filter(|f| matches!(f["severity"].as_str(), Some("P0" | "P1")))) {
        if !finding.is_object() {
            return Err("invalid open blocker".into());
        }
        let identity = digest(finding);
        if let Some((_, item)) = blockers.iter_mut().find(|(id, _)| *id == identity) {
            *item = finding;
        } else {
            blockers.push((identity, finding));
        }
    }
    for receipt in resolutions {
        if verified_review_status(receipt)? != "fixed" || receipt["base"] != previous["binding"]["head"]
            || receipt["head"] != binding["head"] || !hex_id(&receipt["base"], &[40, 64])
            || !hex_id(&receipt["head"], &[40, 64])
        {
            return Err("resolution must prove a fixed blocker between the previous and current heads".into());
        }
        let index = blockers.iter().position(|(id, _)| receipt["finding_sha256"].as_str() == Some(id))
            .ok_or("resolution refers to an unknown blocker")?;
        blockers.remove(index);
    }
    Ok(blockers.into_iter().map(|(_, finding)| finding).collect())
}

fn convergence(packet: &Value) -> Result<Value, String> {
    let previous = &packet["previous"];
    let binding = &packet["binding"];
    let findings = array(&packet["findings"], "findings")?;
    if !previous.is_object() || !binding.is_object() || !findings.iter().all(Value::is_object) {
        return Err("invalid convergence inputs".into());
    }
    let max_rounds = packet.get("max_rounds").map_or(Some(3), Value::as_u64).filter(|round| *round > 0)
        .ok_or("max_rounds must be a positive integer")?;
    let round = previous.get("round").map_or(Some(0), Value::as_u64).and_then(|round| round.checked_add(1))
        .ok_or("invalid previous review round")?;
    let scope = array(&packet["scope"], "scope")?.iter()
        .map(|value| portable_review_path(text(value, "scope path")?)).collect::<Result<BTreeSet<_>, _>>()?;
    let creep: Vec<_> = changed_paths(binding)?.difference(&scope).copied().collect();
    let blockers = unresolved_review_blockers(previous, binding, findings, array(&packet["resolutions"], "resolutions")?)?;
    let empty = json!({});
    let review = incremental_review(previous.get("binding").unwrap_or(&empty), binding, &[])?;
    let converged = creep.is_empty() && blockers.is_empty() && findings.is_empty() && review["mode"] == "reuse";
    let status = if !creep.is_empty() { "scope_creep" } else if converged { "converged" }
        else if round > max_rounds { "exhausted" } else { "continue" };
    Ok(json!({"schema":1,"binding":binding,"round":round,"status":status,"converged":converged,
        "open_blockers":blockers,"scope_creep":creep,"review":review}))
}

pub(crate) fn convergence_command(root: &Path, args: &[String]) -> Result<Value, String> {
    use std::io::Read;
    if matches!(args, [flag] if flag == "--stdin") {
        let mut bytes = Vec::new();
        std::io::stdin().lock().read_to_end(&mut bytes).map_err(|e| e.to_string())?;
        return convergence(&parse_incremental_input(&bytes)?);
    }
    let load = |path: &str| parse_incremental_input(&read(&root.join(path))?);
    let mut flags = BTreeMap::new();
    let mut scope = Vec::new();
    let mut receipts = Vec::new();
    let mut pairs = args.chunks_exact(2);
    for pair in &mut pairs {
        let (flag, value) = (pair[0].as_str(), pair[1].as_str());
        match flag {
            "--scope" => scope.push(value),
            "--resolution" => receipts.push(value),
            "--previous" | "--binding" | "--findings" | "--max-rounds" | "--out" => {
                if flags.insert(flag, value).is_some() {
                    return Err(format!("repeated argument: {flag}"));
                }
            }
            _ => return Err(format!("unexpected argument: {flag}")),
        }
    }
    if !pairs.remainder().is_empty() || scope.is_empty() {
        return Err("expected option-value pairs and at least one --scope PATH".into());
    }
    let required = |flag| flags.get(flag).copied().ok_or_else(|| format!("{flag} FILE is required"));
    let max_rounds = flags.get("--max-rounds").map_or(Ok(3), |value| {
        value.parse::<u64>().map_err(|_| "max_rounds must be a positive integer")
    })?;
    let resolutions = receipts.into_iter().map(load).collect::<Result<Vec<_>, _>>()?;
    let result = convergence(&json!({
        "previous": load(required("--previous")?)?, "binding": load(required("--binding")?)?,
        "findings": load(required("--findings")?)?, "scope": scope,
        "resolutions": resolutions, "max_rounds": max_rounds,
    }))?;
    if let Some(output) = flags.get("--out") {
        create_review_evidence(root, output, &result)?;
    }
    Ok(result)
}

pub(crate) fn incremental_command(root: &Path, args: &[String]) -> Result<Value, String> {
    use std::io::Read;
    if matches!(args, [flag] if flag == "--stdin") {
        let mut bytes = Vec::new();
        std::io::stdin().lock().read_to_end(&mut bytes).map_err(|e| e.to_string())?;
        let packet = parse_incremental_input(&bytes)?;
        return incremental_review(&packet["previous"], &packet["binding"], match &packet["findings"] {
            Value::Null => &[],
            value => array(value, "incremental diagnostics")?,
        });
    }
    let mut files = BTreeMap::new();
    let mut pairs = args.chunks_exact(2);
    for pair in &mut pairs {
        if !matches!(pair[0].as_str(), "--previous" | "--binding" | "--findings" | "--out")
            || files.insert(pair[0].as_str(), pair[1].as_str()).is_some()
        {
            return Err(format!("unexpected or repeated argument: {}", pair[0]));
        }
    }
    if !pairs.remainder().is_empty() {
        return Err("expected a value after each option".into());
    }
    let load = |path: &str| parse_incremental_input(&read(&root.join(path))?);
    let previous = load(files.get("--previous").ok_or("--previous FILE is required")?)?;
    let current = load(files.get("--binding").ok_or("--binding FILE is required")?)?;
    let diagnostics = files.get("--findings").map(|path| load(path)).transpose()?;
    let result = incremental_review(&previous, &current, match &diagnostics {
        None | Some(Value::Null) => &[],
        Some(value) => array(value, "incremental diagnostics")?,
    })?;
    if let Some(output) = files.get("--out") {
        create_review_evidence(root, output, &result)?;
    }
    Ok(result)
}

#[cfg(test)]
#[test]
fn incremental_review_refuses_votes_and_rechecks_drift() {
    let previous = json!({"schema": 1, "base": "a".repeat(40), "head": "b".repeat(40),
        "patch_sha256": "c".repeat(64), "changed_paths": ["a.js"], "context": {}, "dependencies": {},
        "files": {"a.js": {"head_blob": "d".repeat(40), "head_mode": "100644", "dependencies": {}}}});
    let mut current = previous.clone();
    let diagnostics = [json!({"file": "a.js", "claim": "check", "approval": true, "votes": [1]})];
    assert_eq!(incremental_review(&previous, &current, &diagnostics).unwrap()["mode"], "reuse");
    current["base"] = previous["head"].clone();
    current["head"] = json!("e".repeat(40));
    current["changed_paths"] = json!(["b.js"]);
    let delta = incremental_review(&previous, &current, &diagnostics).unwrap();
    assert_eq!(delta["mode"], "delta");
    assert_eq!(delta["carry_forward"][0]["finding"], json!({"file": "a.js", "claim": "check"}));
    assert_eq!(delta["carry_forward"][0]["approval"], false);
    let mut incomplete_old = previous.clone();
    let mut incomplete_new = current.clone();
    for binding in [&mut incomplete_old, &mut incomplete_new] {
        binding["files"]["a.js"].as_object_mut().unwrap().remove("head_mode");
    }
    let incomplete = incremental_review(&incomplete_old, &incomplete_new, &diagnostics).unwrap();
    assert_eq!(incomplete["carry_forward"], json!([]));
    assert_eq!(incomplete["review_paths"], json!(["a.js", "b.js"]));
    current["files"]["a.js"]["head_mode"] = json!("100755");
    let drift = incremental_review(&previous, &current, &diagnostics).unwrap();
    assert_eq!(drift["carry_forward"], json!([]));
    assert_eq!(drift["review_paths"], json!(["a.js", "b.js"]));
    current["dependencies"] = json!({"compiler":"new"});
    assert_eq!(incremental_review(&previous, &current, &diagnostics).unwrap()["mode"], "full");
    current["changed_paths"] = json!({"b.js": true});
    assert!(incremental_review(&previous, &current, &diagnostics).is_err());
}

pub(crate) fn from_stdin() -> Result<Value, String> {
    let packet: Value =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
    score(
        &packet["run"],
        &packet["adjudication"],
        &packet["corpus"],
        text(&packet["run_digest"], "run digest")?,
    )
}
