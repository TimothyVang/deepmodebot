use regex::Regex;
use serde::Deserialize;
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::sync::LazyLock;

static SUBTEST: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"\A( *)# Subtest: (.+)\z").expect("valid TAP subtest pattern"));
static PLAN: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"\A( *)1\.\.(\d+)(?:[\s\x1f]+#.*)?\z").expect("valid TAP plan pattern")
});
static RESULT: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"(?i)\A( *)(not )?ok (\d+)(?: - (.*?))?(?:[\s\x1f]+#[\s\x1f]*(SK[Iİı]P|TODO)((?:[^\p{L}\p{N}_].*)?))?\z").expect("valid TAP result pattern")
});
static MALFORMED: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"\A[\s\x1f]*(?:not ok|ok|Bail out!|1\.\.)").expect("valid malformed TAP pattern")
});
static DECIMAL: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"\A\p{Nd}\z").expect("valid decimal pattern"));

fn decimal_count(text: &str) -> Option<usize> {
    if text.is_ascii() {
        return text.parse().ok();
    }
    text.chars().try_fold(0usize, |number, digit| {
        let value = match digit.to_digit(10) {
            Some(value) => value,
            None => {
                let mut start = u32::from(digit);
                while char::from_u32(start - 1)
                    .is_some_and(|ch| DECIMAL.is_match(ch.encode_utf8(&mut [0; 4])))
                {
                    start -= 1;
                }
                (u32::from(digit) - start) % 10
            }
        };
        number.checked_mul(10)?.checked_add(value as usize)
    })
}

#[derive(Default)]
struct Frame {
    prefix: String,
    count: usize,
    ordered: bool,
    plan: Option<usize>,
}

#[derive(Default)]
struct TapReport {
    frames: BTreeMap<usize, Frame>,
    pending: BTreeSet<usize>,
    names: BTreeSet<String>,
    results: Vec<Value>,
    errors: Vec<&'static str>,
    passed: usize,
    duplicate: bool,
    diagnostic_depth: Option<usize>,
    last_result_depth: Option<usize>,
}

impl TapReport {
    fn diagnostic(&mut self, line: &str) -> bool {
        let marker = line.trim_start_matches(' ');
        let depth = line.len() - marker.len();
        if let Some(open_depth) = self.diagnostic_depth {
            if marker.trim_end() == "..." && depth == open_depth {
                self.diagnostic_depth = None;
            }
            return true;
        }
        if line.is_empty() {
            return true;
        }
        let previous = self.last_result_depth.take();
        if depth > 0 && marker.trim_end() == "---" {
            if !previous.is_some_and(|result_depth| depth == result_depth + 2) {
                self.errors.push("unattached TAP diagnostic");
            }
            self.diagnostic_depth = Some(depth);
            return true;
        }
        false
    }

    fn subtest(&mut self, depth: usize, label: &str) {
        if !self.frames.contains_key(&depth) {
            self.errors.push("orphan TAP subtest");
            return;
        }
        if !self.pending.insert(depth) {
            self.errors.push("overlapping TAP subtest");
            return;
        }
        let prefix = self
            .frames
            .get(&depth)
            .map_or("", |frame| frame.prefix.as_str());
        self.frames.insert(
            depth + 4,
            Frame {
                prefix: format!("{prefix}{label} / "),
                ..Frame::default()
            },
        );
    }

    fn plan(&mut self, depth: usize, plan: Option<usize>) {
        let Some(frame) = self.frames.get_mut(&depth) else {
            self.errors.push("orphan TAP plan");
            return;
        };
        if frame.plan.is_some() || plan != Some(frame.count) || (frame.count != 0 && !frame.ordered)
        {
            self.errors.push("invalid TAP plan");
        }
        frame.plan = Some(plan.unwrap_or(usize::MAX));
    }

    fn result(&mut self, cap: &regex::Captures<'_>) {
        let depth = cap[1].len();
        let Some(frame) = self.frames.get_mut(&depth) else {
            self.errors.push("orphan TAP result");
            return;
        };
        if frame.plan.is_some() {
            self.errors.push("result after TAP plan");
        }
        self.last_result_depth = Some(depth);
        frame.count += 1;
        frame.ordered =
            (frame.count == 1 || frame.ordered) && decimal_count(&cap[3]) == Some(frame.count);
        let label = cap.get(4).map_or("", |m| m.as_str());
        if label.is_empty() {
            self.errors.push("unnamed TAP result");
        }
        let name = format!("{}{label}", frame.prefix);
        if self.pending.remove(&depth) {
            if self.pending.range(depth + 1..).next().is_some() {
                self.errors.push("unfinished nested TAP subtest");
            }
            if self
                .frames
                .remove(&(depth + 4))
                .is_some_and(|child| child.count > 0 && child.plan != Some(child.count))
            {
                self.errors.push("missing nested TAP plan");
            }
        }
        self.duplicate |= !self.names.insert(name.clone());
        let directive = cap.get(5).map(|m| m.as_str());
        let ok = cap.get(2).is_none() && directive.is_none();
        self.passed += usize::from(ok);
        let reason = cap.get(6).map_or("", |m| {
            m.as_str()
                .trim_matches(|ch: char| ch.is_whitespace() || ch == '\u{1f}')
        });
        self.results.push(json!({"name": name, "ok": ok, "executed": directive.is_none(), "directive": directive, "reason": reason}));
    }

    fn finish(mut self, exit: i64) -> Value {
        if self.results.is_empty()
            || !self
                .frames
                .get(&0)
                .is_some_and(|root| root.plan == Some(root.count))
        {
            self.errors.push("missing TAP results or plan");
        }
        if !self.pending.is_empty() {
            self.errors.push("unfinished TAP subtest");
        }
        if self.diagnostic_depth.is_some() {
            self.errors.push("unterminated TAP diagnostic");
        }
        if self.duplicate {
            self.errors.push("duplicate TAP identity");
        }
        let valid = self.errors.is_empty() && exit == 0;
        let passed = if valid { self.passed } else { 0 };
        json!({"exit": exit, "pass": passed, "fail": self.results.len() - passed, "results": self.results, "valid": valid, "errors": self.errors})
    }
}

pub(crate) fn parse(stdout: &str, exit: i64) -> Value {
    let mut report = TapReport {
        frames: BTreeMap::from([(0, Frame::default())]),
        ..TapReport::default()
    };
    for line in stdout.split([
        '\n', '\r', '\u{b}', '\u{c}', '\u{1c}', '\u{1d}', '\u{1e}', '\u{85}', '\u{2028}',
        '\u{2029}',
    ]) {
        if report.diagnostic(line) {
            continue;
        }
        if let Some(cap) = SUBTEST.captures(line) {
            report.subtest(cap[1].len(), &cap[2]);
        } else if let Some(cap) = PLAN.captures(line) {
            report.plan(cap[1].len(), decimal_count(&cap[2]));
        } else if let Some(cap) = RESULT.captures(line) {
            report.result(&cap);
        } else if MALFORMED.is_match(line) {
            report.errors.push("malformed TAP result");
        }
    }
    report.finish(exit)
}

fn oracle_json(value: &Value, out: &mut String) {
    use std::fmt::Write;
    match value {
        Value::Object(map) => {
            out.push('{');
            let fields: BTreeMap<_, _> = map.iter().collect();
            for (index, (key, value)) in fields.into_iter().enumerate() {
                if index != 0 {
                    out.push_str(", ");
                }
                oracle_scalar(&serde_json::to_string(key).expect("string key"), out);
                out.push_str(": ");
                oracle_json(value, out);
            }
            out.push('}');
        }
        Value::Array(items) => {
            out.push('[');
            for (index, item) in items.iter().enumerate() {
                if index != 0 {
                    out.push_str(", ");
                }
                oracle_json(item, out);
            }
            out.push(']');
        }
        Value::Number(number) if number.is_f64() => {
            out.push_str(&crate::review_score::python_json_float(
                number.as_f64().expect("finite JSON float"),
            ));
        }
        _ => oracle_scalar(&value.to_string(), out),
    }

    fn oracle_scalar(serialized: &str, out: &mut String) {
        for unit in serialized.encode_utf16() {
            if unit < 127 {
                out.push(char::from(unit as u8));
            } else {
                write!(out, "\\u{unit:04x}").expect("write to string");
            }
        }
    }
}

#[derive(Deserialize)]
struct Oracle {
    digest: String,
    required: Vec<String>,
    baseline_required: Vec<String>,
    maintenance: Vec<String>,
    fixes: Vec<String>,
}

#[derive(Deserialize)]
struct TestRow {
    name: String,
    ok: bool,
}

#[derive(Deserialize)]
struct TestReport {
    valid: bool,
    results: Vec<TestRow>,
}

impl TestReport {
    fn names(&self) -> BTreeSet<&str> {
        self.results.iter().map(|r| r.name.as_str()).collect()
    }
    fn passing(&self) -> BTreeSet<&str> {
        self.results
            .iter()
            .filter(|r| self.valid && r.ok)
            .map(|r| r.name.as_str())
            .collect()
    }
}

fn required_pass(report: &TestReport, required: &[String]) -> bool {
    let required: BTreeSet<_> = required.iter().map(String::as_str).collect();
    !required.is_empty() && report.names() == required && required.is_subset(&report.passing())
}

pub(crate) fn verdict_from_stdin() -> Result<Value, String> {
    #[derive(Deserialize)]
    struct Input {
        result: Value,
        baseline: Value,
        oracle: Value,
    }
    let input: Input =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
    verdict(input.result, input.baseline, input.oracle)
}

pub(crate) fn oracle_digest(oracle: &mut Value) -> Result<String, String> {
    let digest = oracle
        .as_object_mut()
        .ok_or("invalid frozen oracle")?
        .remove("digest");
    let mut payload = String::new();
    oracle_json(oracle, &mut payload);
    if let Some(digest) = digest {
        oracle
            .as_object_mut()
            .expect("oracle object")
            .insert("digest".into(), digest);
    }
    Ok(dmb_core::crypto::sha256_hex(payload.as_bytes()))
}

pub(crate) fn digest_from_stdin() -> Result<Value, String> {
    let mut oracle = serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
    Ok(Value::String(oracle_digest(&mut oracle)?))
}

pub(crate) fn verdict(result: Value, baseline: Value, mut oracle: Value) -> Result<Value, String> {
    let expected = oracle_digest(&mut oracle)?;
    if oracle["digest"] != expected {
        return Err("frozen oracle digest mismatch".into());
    }
    let oracle: Oracle = serde_json::from_value(oracle).map_err(|e| e.to_string())?;
    let tests = TestReport::deserialize(&result).map_err(|e| e.to_string())?;
    let baseline_report = TestReport::deserialize(&baseline).map_err(|e| e.to_string())?;
    let required: BTreeSet<_> = oracle.required.iter().map(String::as_str).collect();
    let identities_match = tests.names() == required;
    let passing = if identities_match {
        tests.passing()
    } else {
        BTreeSet::new()
    };
    let baseline_ok = required_pass(&baseline_report, &oracle.baseline_required);
    let maintenance_ok = identities_match
        && tests.valid
        && oracle
            .maintenance
            .iter()
            .all(|id| passing.contains(id.as_str()));
    let fixes_ok =
        !oracle.fixes.is_empty() && oracle.fixes.iter().all(|id| passing.contains(id.as_str()));
    let (passed, failed): (Vec<_>, Vec<_>) = oracle
        .required
        .iter()
        .partition(|id| passing.contains(id.as_str()));
    let exit = result.get("exit").ok_or("missing result exit")?;
    let errors = result.get("errors").ok_or("missing result errors")?;
    Ok(
        json!({"passed": required.intersection(&passing).count(), "total": oracle.required.len(),
        "exit": exit, "failed": failed, "passing": passed, "results": result["results"],
        "valid": tests.valid && identities_match, "errors": errors, "baseline": baseline,
        "baseline_preserved": baseline_ok, "maintenance_preserved": maintenance_ok,
        "fixes_passed": fixes_ok, "approved": baseline_ok && maintenance_ok && fixes_ok, "oracle_digest": oracle.digest}),
    )
}

pub(crate) fn from_stdin() -> Result<Value, String> {
    #[derive(Deserialize)]
    struct Input {
        stdout: String,
        code: i64,
    }
    let input: Input =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|e| e.to_string())?;
    Ok(parse(&input.stdout, input.code))
}
