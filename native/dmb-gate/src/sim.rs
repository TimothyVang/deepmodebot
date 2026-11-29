//! Self-Improvement Memory gate (arXiv:2611.18856), the native twin of `assets/sim/sim.py check`.
//! Same activation, rules, digests and findings as the Python gate; `test_sim.py` runs both on the same repos.

use crate::slop::Finding;
use crate::util::{json_escape, sha256_hex};
use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode};

pub const SIM_REL: &str = ".deepmodebot/sim.json";

const SKIP_SEGMENTS: &[&str] = &[".git", ".scratch", ".worktrees", "node_modules", "__pycache__"];
const HARNESS_NAMES: &[&str] = &[
    "agents.md", "agents.override.md", "agents.local.md", "agent.md", "claude.md", "claude.local.md", "gemini.md",
    ".cursorrules", ".windsurfrules", ".clinerules", ".roorules", ".rules",
];
const HARNESS_FILES: &[&str] = &[".github/copilot-instructions.md", ".deepmodebot/policy.xml", ".deepmodebot/ci.yml"];
const HARNESS_DIRS: &[&str] = &[
    ".omp/", ".claude/", ".agents/", ".agent/", ".codex/", ".gemini/", ".cursor/rules/", ".windsurf/rules/",
    ".devin/", ".roo/rules/", ".kiro/steering/", ".continue/rules/", ".amazonq/rules/", ".github/instructions/",
];
const FIX_INIT: &str = "Run `sim.py init` and record harness edits.";
const FIX_RECORD: &str = "Run `sim.py read`, `sim.py propose` before evaluating, then `sim.py record` with the evolve-set outcome.";

#[derive(Clone, Debug, PartialEq)]
pub enum Json {
    Null,
    Bool(bool),
    Int(i64),
    Float(f64),
    Str(String),
    Arr(Vec<Json>),
    Obj(BTreeMap<String, Json>),
}

impl Json {
    fn get(&self, key: &str) -> Option<&Json> {
        match self {
            Json::Obj(map) => map.get(key),
            _ => None,
        }
    }
    fn as_arr(&self) -> Option<&Vec<Json>> {
        match self {
            Json::Arr(items) => Some(items),
            _ => None,
        }
    }
    fn as_int(&self) -> Option<i64> {
        match self {
            Json::Int(n) => Some(*n),
            _ => None,
        }
    }
    fn truthy(&self) -> bool {
        match self {
            Json::Null => false,
            Json::Bool(b) => *b,
            Json::Int(n) => *n != 0,
            Json::Float(f) => *f != 0.0,
            Json::Str(s) => !s.is_empty(),
            Json::Arr(a) => !a.is_empty(),
            Json::Obj(o) => !o.is_empty(),
        }
    }
}

/// Python `str(value)` for the scalars SIM stores.
fn py_str(value: &Json) -> String {
    match value {
        Json::Null => "None".to_string(),
        Json::Bool(true) => "True".to_string(),
        Json::Bool(false) => "False".to_string(),
        Json::Int(n) => n.to_string(),
        Json::Float(f) => format!("{:?}", f),
        Json::Str(s) => s.clone(),
        other => serialize(other),
    }
}

/// Python `str(value or "")`.
fn py_text(value: Option<&Json>) -> String {
    match value {
        Some(v) if v.truthy() => py_str(v),
        _ => String::new(),
    }
}

/// Python `str(att.get(key, default))`: a missing key gives the default, an explicit null gives "None".
fn py_get(obj: &Json, key: &str, default: &str) -> String {
    obj.get(key).map(py_str).unwrap_or_else(|| default.to_string())
}

struct Parser {
    chars: Vec<char>,
    pos: usize,
}

pub fn parse_json(src: &str) -> Result<Json, String> {
    let mut p = Parser { chars: src.chars().collect(), pos: 0 };
    p.ws();
    let value = p.value()?;
    p.ws();
    if p.pos != p.chars.len() {
        return Err(format!("trailing data at char {}", p.pos));
    }
    Ok(value)
}

impl Parser {
    fn peek(&self) -> Option<char> {
        self.chars.get(self.pos).copied()
    }
    fn ws(&mut self) {
        while matches!(self.peek(), Some(' ' | '\t' | '\n' | '\r')) {
            self.pos += 1;
        }
    }
    fn expect(&mut self, c: char) -> Result<(), String> {
        if self.peek() == Some(c) {
            self.pos += 1;
            Ok(())
        } else {
            Err(format!("expected {:?} at char {}", c, self.pos))
        }
    }
    fn literal(&mut self, word: &str, value: Json) -> Result<Json, String> {
        for c in word.chars() {
            self.expect(c)?;
        }
        Ok(value)
    }
    fn value(&mut self) -> Result<Json, String> {
        match self.peek() {
            Some('{') => self.object(),
            Some('[') => self.array(),
            Some('"') => self.string().map(Json::Str),
            Some('t') => self.literal("true", Json::Bool(true)),
            Some('f') => self.literal("false", Json::Bool(false)),
            Some('n') => self.literal("null", Json::Null),
            Some(c) if c == '-' || c.is_ascii_digit() => self.number(),
            _ => Err(format!("unexpected input at char {}", self.pos)),
        }
    }
    fn object(&mut self) -> Result<Json, String> {
        self.expect('{')?;
        let mut map = BTreeMap::new();
        self.ws();
        if self.peek() == Some('}') {
            self.pos += 1;
            return Ok(Json::Obj(map));
        }
        loop {
            self.ws();
            let key = self.string()?;
            self.ws();
            self.expect(':')?;
            self.ws();
            let value = self.value()?;
            map.insert(key, value);
            self.ws();
            match self.peek() {
                Some(',') => self.pos += 1,
                Some('}') => {
                    self.pos += 1;
                    return Ok(Json::Obj(map));
                }
                _ => return Err(format!("expected ',' or '}}' at char {}", self.pos)),
            }
        }
    }
    fn array(&mut self) -> Result<Json, String> {
        self.expect('[')?;
        let mut items = Vec::new();
        self.ws();
        if self.peek() == Some(']') {
            self.pos += 1;
            return Ok(Json::Arr(items));
        }
        loop {
            self.ws();
            items.push(self.value()?);
            self.ws();
            match self.peek() {
                Some(',') => self.pos += 1,
                Some(']') => {
                    self.pos += 1;
                    return Ok(Json::Arr(items));
                }
                _ => return Err(format!("expected ',' or ']' at char {}", self.pos)),
            }
        }
    }
    fn hex4(&mut self) -> Result<u32, String> {
        let mut n = 0u32;
        for _ in 0..4 {
            let c = self.peek().ok_or("truncated \\u escape")?;
            n = n * 16 + c.to_digit(16).ok_or("bad \\u escape")?;
            self.pos += 1;
        }
        Ok(n)
    }
    fn string(&mut self) -> Result<String, String> {
        self.expect('"')?;
        let mut out = String::new();
        loop {
            let c = self.peek().ok_or("unterminated string")?;
            self.pos += 1;
            match c {
                '"' => return Ok(out),
                '\\' => {
                    let e = self.peek().ok_or("unterminated escape")?;
                    self.pos += 1;
                    match e {
                        '"' => out.push('"'),
                        '\\' => out.push('\\'),
                        '/' => out.push('/'),
                        'b' => out.push('\u{8}'),
                        'f' => out.push('\u{c}'),
                        'n' => out.push('\n'),
                        'r' => out.push('\r'),
                        't' => out.push('\t'),
                        'u' => {
                            let hi = self.hex4()?;
                            let code = if (0xD800..0xDC00).contains(&hi)
                                && self.peek() == Some('\\')
                                && self.chars.get(self.pos + 1) == Some(&'u')
                            {
                                self.pos += 2;
                                let lo = self.hex4()?;
                                0x10000 + ((hi - 0xD800) << 10) + (lo.wrapping_sub(0xDC00) & 0x3FF)
                            } else {
                                hi
                            };
                            out.push(char::from_u32(code).unwrap_or('\u{FFFD}'));
                        }
                        _ => return Err(format!("bad escape at char {}", self.pos)),
                    }
                }
                c => out.push(c),
            }
        }
    }
    fn number(&mut self) -> Result<Json, String> {
        let start = self.pos;
        while matches!(self.peek(), Some(c) if c == '-' || c == '+' || c == '.' || c == 'e' || c == 'E' || c.is_ascii_digit()) {
            self.pos += 1;
        }
        let text: String = self.chars[start..self.pos].iter().collect();
        if !text.contains(['.', 'e', 'E']) {
            if let Ok(n) = text.parse::<i64>() {
                return Ok(Json::Int(n));
            }
        }
        text.parse::<f64>().map(Json::Float).map_err(|_| format!("bad number {:?}", text))
    }
}

fn serialize(value: &Json) -> String {
    match value {
        Json::Null => "null".to_string(),
        Json::Bool(b) => b.to_string(),
        Json::Int(n) => n.to_string(),
        Json::Float(f) => format!("{:?}", f),
        Json::Str(s) => json_escape(s),
        Json::Arr(items) => format!("[{}]", items.iter().map(serialize).collect::<Vec<_>>().join(",")),
        Json::Obj(map) => format!(
            "{{{}}}",
            map.iter().map(|(k, v)| format!("{}:{}", json_escape(k), serialize(v))).collect::<Vec<_>>().join(",")
        ),
    }
}

pub fn norm_rel(raw: &str) -> String {
    let mut s = raw.trim().replace('\\', "/");
    while let Some(rest) = s.strip_prefix("./") {
        s = rest.to_string();
    }
    s.trim_start_matches('/').to_string()
}

fn normalize_ws(text: &str) -> String {
    text.split_whitespace().collect::<Vec<_>>().join(" ")
}

fn normalize_cause(text: &str) -> String {
    normalize_ws(text).to_lowercase()
}

/// Python `fnmatch.fnmatchcase`: `*` crosses `/`, `?` is one char, `[...]` and `[!...]` are char sets.
pub fn fnmatch(name: &str, pat: &str) -> bool {
    fn set_match(pat: &[char], mut i: usize, c: char) -> Option<(bool, usize)> {
        let negate = matches!(pat.get(i), Some('!'));
        if negate {
            i += 1;
        }
        let start = i;
        let mut hit = false;
        while i < pat.len() && (pat[i] != ']' || i == start) {
            if i + 2 < pat.len() && pat[i + 1] == '-' && pat[i + 2] != ']' {
                hit |= pat[i] <= c && c <= pat[i + 2];
                i += 3;
            } else {
                hit |= pat[i] == c;
                i += 1;
            }
        }
        if i >= pat.len() {
            return None;
        }
        Some((hit != negate, i + 1))
    }
    fn rec(n: &[char], p: &[char]) -> bool {
        let (mut ni, mut pi) = (0, 0);
        let (mut star_p, mut star_n) = (usize::MAX, 0);
        while ni < n.len() {
            let step = match p.get(pi) {
                Some('*') => {
                    star_p = pi;
                    star_n = ni;
                    pi += 1;
                    continue;
                }
                Some('?') => Some(pi + 1),
                Some('[') => match set_match(p, pi + 1, n[ni]) {
                    Some((true, next)) => Some(next),
                    Some((false, _)) => None,
                    None => (n[ni] == '[').then_some(pi + 1),
                },
                Some(&c) => (c == n[ni]).then_some(pi + 1),
                None => None,
            };
            match step {
                Some(next) => {
                    pi = next;
                    ni += 1;
                }
                None if star_p != usize::MAX => {
                    pi = star_p + 1;
                    star_n += 1;
                    ni = star_n;
                }
                None => return false,
            }
        }
        p[pi..].iter().all(|&c| c == '*')
    }
    rec(&name.chars().collect::<Vec<_>>(), &pat.chars().collect::<Vec<_>>())
}

/// `TEST_PATH_RE` in sim.py: a tests/spec folder segment, or a `test_*.ext`, `*_test.ext`, `*.test.ext`, `*.spec.ext` file.
fn is_test_path(rel: &str) -> bool {
    let low = rel.to_lowercase();
    let parts: Vec<&str> = low.split('/').collect();
    let (base, dirs) = parts.split_last().unwrap_or((&"", &[]));
    if dirs.iter().any(|d| matches!(*d, "test" | "tests" | "spec" | "__tests__")) {
        return true;
    }
    if let Some(rest) = base.strip_prefix("test_") {
        if rest.char_indices().any(|(i, c)| c == '.' && i > 0 && i + 1 < rest.len()) {
            return true;
        }
    }
    ["_test.", ".test.", ".spec."].iter().any(|mark| {
        base.match_indices(mark).any(|(i, m)| i > 0 && i + m.len() < base.len())
    })
}

pub struct PolicyConfig {
    pub required: bool,
    pub include: Vec<String>,
    pub exclude: Vec<String>,
}

fn xml_attr(tag: &str, key: &str) -> Option<String> {
    let needle = format!("{}=\"", key);
    let mut search = 0;
    while let Some(found) = tag[search..].find(&needle) {
        let at = search + found;
        let boundary = at == 0 || tag[..at].ends_with(|c: char| c.is_whitespace());
        let start = at + needle.len();
        if boundary {
            return tag[start..].find('"').map(|end| tag[start..start + end].to_string());
        }
        search = start;
    }
    None
}

pub fn policy_config(root: &Path) -> PolicyConfig {
    let mut cfg = PolicyConfig { required: false, include: Vec::new(), exclude: Vec::new() };
    let path = root.join(".deepmodebot/policy.xml");
    if fs::symlink_metadata(&path).map(|m| m.file_type().is_symlink()).unwrap_or(true) {
        return cfg;
    }
    let Ok(xml) = fs::read_to_string(&path) else { return cfg };
    let mut from = 0;
    while let Some(found) = xml[from..].find("<sim") {
        let at = from + found;
        let after = xml[at + 4..].chars().next();
        if matches!(after, Some(c) if c.is_whitespace() || c == '/' || c == '>') {
            let end = xml[at..].find('>').map(|e| at + e).unwrap_or(xml.len());
            let tag = &xml[at..end];
            let required = xml_attr(tag, "required").unwrap_or_default().trim().to_lowercase();
            cfg.required = matches!(required.as_str(), "true" | "1" | "yes");
            let split = |v: Option<String>| -> Vec<String> {
                v.unwrap_or_default().split(',').map(norm_rel).filter(|s| !s.is_empty()).collect()
            };
            cfg.include = split(xml_attr(tag, "paths"));
            cfg.exclude = split(xml_attr(tag, "exclude"));
            break;
        }
        from = at + 4;
    }
    cfg
}

pub fn is_harness_file(rel_raw: &str, include: &[String], exclude: &[String]) -> bool {
    let rel = norm_rel(rel_raw);
    if rel.is_empty() || rel == SIM_REL || rel.split('/').any(|s| SKIP_SEGMENTS.contains(&s)) || is_test_path(&rel) {
        return false;
    }
    let low = rel.to_lowercase();
    if exclude.iter().any(|p| fnmatch(&low, &p.to_lowercase())) {
        return false;
    }
    if include.iter().any(|p| fnmatch(&low, &p.to_lowercase())) {
        return true;
    }
    let base = low.rsplit('/').next().unwrap_or("");
    if HARNESS_NAMES.contains(&base) || HARNESS_FILES.contains(&low.as_str()) {
        return true;
    }
    let slashed = format!("/{}", low);
    HARNESS_DIRS.iter().any(|d| low.starts_with(d) || slashed.contains(&format!("/{}", d)))
}

fn proposal_digest(att: &Json) -> String {
    let mut files: Vec<String> = att
        .get("files")
        .and_then(Json::as_arr)
        .map(|fs| fs.iter().map(|f| norm_rel(&py_str(f))).filter(|f| !f.is_empty()).collect())
        .unwrap_or_default();
    files.sort();
    files.dedup();
    let mut predicted: Vec<String> = att
        .get("predicted")
        .and_then(Json::as_arr)
        .map(|ps| ps.iter().map(|p| py_str(p).trim().to_string()).filter(|p| !p.is_empty()).collect())
        .unwrap_or_default();
    predicted.sort();
    predicted.dedup();
    let round = match att.get("round") {
        Some(Json::Int(n)) => *n,
        Some(Json::Float(f)) => *f as i64,
        Some(Json::Bool(b)) => *b as i64,
        Some(Json::Str(s)) => s.trim().parse().unwrap_or(0),
        _ => 0,
    };
    let payload = [
        "dmb-sim-proposal-v1".to_string(),
        normalize_cause(&py_text(att.get("cause_key"))),
        format!("round={}", round),
        format!("sample={}", py_get(att, "sample", "").trim()),
        format!("domain={}", py_get(att, "domain", "").trim()),
        format!("benchmark={}", py_text(att.get("benchmark")).trim()),
        format!("policy={}", py_get(att, "policy", "").trim()),
        format!("what={}", normalize_ws(&py_text(att.get("what")))),
        format!("files={}", files.join(",")),
        format!("predicted={}", predicted.join(",")),
    ]
    .join("\n");
    sha256_hex(payload.as_bytes())
}

fn finding(severity: &'static str, rule: &'static str, file: &str, message: String, fix: &'static str) -> Finding {
    Finding { severity, rule, file: file.to_string(), line: 1, message, fix }
}

fn is_problem_id(pid: &str) -> Option<u64> {
    let digits = pid.strip_prefix('P')?;
    if digits.is_empty() || digits.starts_with('0') || !digits.bytes().all(|b| b.is_ascii_digit()) {
        return None;
    }
    digits.parse().ok()
}

fn validate_attempt(pid: &str, idx: usize, att: &Json, out: &mut Vec<Finding>) {
    let at = format!("{} attempt[{}]", pid, idx);
    if !matches!(att, Json::Obj(_)) {
        out.push(finding("P0", "sim-schema-invalid", SIM_REL, format!("{} must be an object.", at), "Record attempts with `sim.py record`."));
        return;
    }
    let split = att.get("split").filter(|v| v.truthy()).map(py_str).unwrap_or_else(|| "evolve".to_string());
    if split.trim().to_lowercase() != "evolve" {
        out.push(finding("P0", "sim-holdout-leakage", SIM_REL, format!("{} uses split={:?}.", at, split),
            "SIM takes evolve-set feedback only; keep held-out evaluation outside the loop."));
    }
    if att.get("accepted") != Some(&Json::Bool(true)) {
        out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} is not an accepted edit.", at),
            "SIM stores the selected candidate only; record rejected ones with `--no-accepted`."));
    }
    if normalize_ws(&py_text(att.get("what"))).chars().count() < 15 {
        out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} lacks the modification and rationale (`what`).", at),
            "State what changed and why."));
    }
    let files_ok = att.get("files").and_then(Json::as_arr).map(|fs| {
        !fs.is_empty() && fs.iter().all(|f| matches!(f, Json::Str(s) if !norm_rel(s).is_empty()))
    });
    if files_ok != Some(true) {
        out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} needs a non-empty `files` list.", at),
            "List the harness files the edit changed."));
    }
    let (passed, total) = (att.get("passed").and_then(Json::as_int), att.get("total").and_then(Json::as_int));
    let trials_ok = matches!((passed, total), (Some(p), Some(t)) if 0 <= p && p <= t && t > 0);
    if !trials_ok {
        let show = |v: Option<&Json>| v.map(py_str).unwrap_or_else(|| "None".to_string());
        out.push(finding("P1", "sim-schema-invalid", SIM_REL,
            format!("{} has invalid passed/total ({}/{}).", at, show(att.get("passed")), show(att.get("total"))),
            "Record evolve-set trials with 0 <= passed <= total and total > 0."));
    }
    if normalize_ws(&py_text(att.get("domain"))).is_empty() || normalize_ws(&py_text(att.get("policy"))).is_empty() {
        out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} lacks `domain` or `policy` provenance.", at),
            "Record the benchmark domain and the policy model that executed the tasks."));
    }
    let lists: Vec<Option<&Vec<Json>>> = ["predicted", "fixed", "missed"].iter().map(|k| att.get(k).and_then(Json::as_arr)).collect();
    let (Some(pred), Some(fixed), Some(missed)) = (lists[0], lists[1], lists[2]) else {
        out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} needs `predicted`, `fixed`, `missed` lists.", at),
            "Record predictions before evaluation and both outcome lists after it."));
        return;
    };
    let overlap = fixed.iter().any(|f| missed.contains(f));
    let dropped = pred.iter().any(|p| !fixed.contains(p) && !missed.contains(p));
    if overlap || dropped {
        out.push(finding("P1", "sim-prediction-mismatch", SIM_REL, format!("{} drops or double-counts a prediction.", at),
            "Keep each predicted task in exactly one of `fixed` or `missed`, unresolved ones included."));
    }
    if !att.get("backfilled").map(Json::truthy).unwrap_or(false) {
        let sha = py_text(att.get("proposal_sha256"));
        let well_formed = sha.len() == 64 && sha.bytes().all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b));
        if !well_formed || sha != proposal_digest(att) {
            out.push(finding("P1", "sim-proposal-digest-invalid", SIM_REL,
                format!("{} does not match its pre-evaluation proposal digest.", at),
                "Stage with `sim.py propose` before evaluating, then `sim.py record`; never hand-edit attempts."));
        }
    }
}

pub fn validate_store(data: &Json) -> Vec<Finding> {
    let mut out = Vec::new();
    let next_id = data.get("next_id").and_then(Json::as_int);
    if !matches!(next_id, Some(n) if n >= 1) {
        out.push(finding("P0", "sim-schema-invalid", SIM_REL, "`next_id` must be a positive integer.".into(), "Run `sim.py init`."));
    }
    if !matches!(data.get("aliases"), Some(Json::Obj(_))) {
        out.push(finding("P0", "sim-schema-invalid", SIM_REL, "`aliases` must be an object.".into(), "Set `aliases` to `{}`."));
    }
    let Some(problems) = data.get("problems").and_then(Json::as_arr) else {
        out.push(finding("P0", "sim-schema-invalid", SIM_REL, "`problems` must be a list.".into(), "Restore the SIM store."));
        return out;
    };
    let carried_mode = data.get("carried_from").and_then(|c| c.get("mode")).map(|m| py_text(Some(m))).unwrap_or_default();
    let mut seen_ids: Vec<String> = Vec::new();
    let mut seen_causes: BTreeMap<String, String> = BTreeMap::new();
    let mut max_num = 0u64;
    for (idx, prob) in problems.iter().enumerate() {
        let pid = if matches!(prob, Json::Obj(_)) { py_text(prob.get("id")) } else { String::new() };
        let num = is_problem_id(&pid);
        if num.is_none() || seen_ids.contains(&pid) {
            out.push(finding("P0", "sim-schema-invalid", SIM_REL,
                format!("problems[{}] has an invalid or duplicate id {:?}.", idx, pid), "Use unique ids P1, P2, ..."));
            continue;
        }
        seen_ids.push(pid.clone());
        max_num = max_num.max(num.unwrap_or(0));
        let cause = normalize_cause(&py_text(prob.get("name")));
        if cause.chars().count() < 8 {
            out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} needs a specific root-cause `name`.", pid),
                "Name the recurring harness problem (8+ characters)."));
        } else if let Some(first) = seen_causes.get(&cause) {
            out.push(finding("P1", "sim-unmerged-duplicate-cause", SIM_REL, format!("{} repeats the root cause of {}.", pid, first),
                "Merge entries with identical root-cause text and keep the id in `aliases`."));
        } else {
            seen_causes.insert(cause, pid.clone());
        }
        match prob.get("attempts").and_then(Json::as_arr) {
            Some(atts) if !atts.is_empty() || carried_mode == "problem-only" => {
                for (a_idx, att) in atts.iter().enumerate() {
                    validate_attempt(&pid, a_idx, att, &mut out);
                }
            }
            _ => out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("{} has no recorded attempts.", pid),
                "Open a problem only by recording an accepted attempt.")),
        }
    }
    if let Some(n) = next_id {
        if max_num as i64 >= n {
            out.push(finding("P1", "sim-schema-invalid", SIM_REL, format!("`next_id` must exceed P{}.", max_num),
                if max_num == 0 { "Set it to 1." } else { "Set it above the highest problem id." }));
        }
    }
    out
}

fn resolve_alias(aliases: Option<&Json>, pid: &str) -> String {
    let mut cur = pid.trim().to_string();
    let mut seen: Vec<String> = Vec::new();
    while let Some(next) = aliases.and_then(|a| a.get(&cur)) {
        if seen.contains(&cur) {
            break;
        }
        seen.push(cur.clone());
        cur = py_str(next).trim().to_string();
    }
    cur
}

/// Committed attempts are immutable; returns history findings and the attempts the current store adds.
pub fn compare_with_base(base: &Json, cur: &Json) -> (Vec<Finding>, Vec<Json>) {
    let mut out = Vec::new();
    if let (Some(b), Some(c)) = (base.get("next_id").and_then(Json::as_int), cur.get("next_id").and_then(Json::as_int)) {
        if c < b {
            out.push(finding("P0", "sim-history-tamper", SIM_REL, "`next_id` went backwards.".into(), "Keep `next_id` monotonic."));
        }
    }
    let aliases = cur.get("aliases").filter(|a| matches!(a, Json::Obj(_)));
    let mut cur_by_id: Vec<(String, &Json)> = Vec::new();
    for prob in cur.get("problems").and_then(Json::as_arr).into_iter().flatten() {
        if matches!(prob, Json::Obj(_)) {
            let id = py_get(prob, "id", "None");
            match cur_by_id.iter_mut().find(|(k, _)| *k == id) {
                Some(slot) => slot.1 = prob,
                None => cur_by_id.push((id, prob)),
            }
        }
    }
    let mut expected: BTreeMap<String, Vec<&Json>> = BTreeMap::new();
    for bprob in base.get("problems").and_then(Json::as_arr).into_iter().flatten() {
        if !matches!(bprob, Json::Obj(_)) {
            continue;
        }
        let bid = py_get(bprob, "id", "None");
        let target = resolve_alias(aliases, &bid);
        if !cur_by_id.iter().any(|(k, _)| *k == target) {
            out.push(finding("P0", "sim-history-tamper", SIM_REL, format!("Committed problem {} was removed.", bid),
                "SIM is append-only; merge duplicates through `aliases` instead of deleting."));
            continue;
        }
        let atts = bprob.get("attempts").and_then(Json::as_arr).into_iter().flatten().filter(|a| matches!(a, Json::Obj(_)));
        expected.entry(target).or_default().extend(atts);
    }
    let mut new_attempts = Vec::new();
    for (pid, prob) in &cur_by_id {
        let mut pending = expected.get(pid).cloned().unwrap_or_default();
        for att in prob.get("attempts").and_then(Json::as_arr).into_iter().flatten() {
            if !matches!(att, Json::Obj(_)) {
                continue;
            }
            match pending.iter().position(|p| *p == att) {
                Some(i) => {
                    pending.remove(i);
                }
                None => new_attempts.push(att.clone()),
            }
        }
        if !pending.is_empty() {
            out.push(finding("P0", "sim-history-tamper", SIM_REL, format!("Committed attempts under {} were deleted or rewritten.", pid),
                "Restore them; record a new attempt to revise, replace, or remove an edit."));
        }
    }
    (out, new_attempts)
}

fn git(root: &Path, args: &[&str]) -> Option<String> {
    let out = Command::new("git").arg("-C").arg(root).args(args).output().ok()?;
    out.status.success().then(|| String::from_utf8_lossy(&out.stdout).into_owned())
}

fn lines_of(text: Option<String>) -> Vec<String> {
    text.unwrap_or_default().lines().map(norm_rel).filter(|l| !l.is_empty()).collect()
}

pub fn changed_files(root: &Path, staged: bool, base_ref: Option<&str>) -> Vec<String> {
    let mut found: Vec<String> = if staged {
        lines_of(git(root, &["diff", "--cached", "--name-only", "--diff-filter=ACMRD"]))
    } else {
        let reference = base_ref.unwrap_or("HEAD");
        let mut v = if git(root, &["rev-parse", "--verify", reference]).is_some() {
            lines_of(git(root, &["diff", reference, "--name-only", "--diff-filter=ACMRD"]))
        } else {
            lines_of(git(root, &["diff", "--cached", "--name-only", "--diff-filter=ACMRD"]))
        };
        v.extend(lines_of(git(root, &["ls-files", "--others", "--exclude-standard"])));
        v
    };
    found.sort();
    found.dedup();
    found
}

fn base_store(root: &Path, base_ref: Option<&str>) -> Option<Json> {
    let reference = base_ref.unwrap_or("HEAD");
    git(root, &["rev-parse", "--verify", reference])?;
    let blob = git(root, &["show", &format!("{}:{}", reference, SIM_REL)])?;
    parse_json(&blob).ok().filter(|v| matches!(v, Json::Obj(_)))
}

fn main_root(root: &Path) -> PathBuf {
    let common = git(root, &["rev-parse", "--path-format=absolute", "--git-common-dir"]).map(|s| PathBuf::from(s.trim()));
    match common {
        Some(c) if c.file_name().map(|n| n == ".git").unwrap_or(false)
            && !root.components().any(|p| p.as_os_str() == ".scratch") => c.parent().map(Path::to_path_buf).unwrap_or_else(|| root.to_path_buf()),
        _ => root.to_path_buf(),
    }
}

pub struct SimReport {
    pub enforced: bool,
    pub harness_files_changed: Vec<String>,
    pub findings: Vec<Finding>,
}

impl SimReport {
    fn count(&self, sev: &str) -> usize {
        self.findings.iter().filter(|f| f.severity == sev).count()
    }
    pub fn ok(&self) -> bool {
        self.count("P0") == 0 && self.count("P1") == 0
    }
}

fn report(enforced: bool, harness: Vec<String>, findings: Vec<Finding>) -> SimReport {
    SimReport { enforced, harness_files_changed: harness, findings }
}

pub fn check(root: &Path, changed: Option<&[String]>, staged: bool, base_ref: Option<&str>) -> SimReport {
    let cfg = policy_config(root);
    let store = root.join(SIM_REL);
    let store_meta = fs::symlink_metadata(&store).ok();
    let base = base_store(root, base_ref);
    let enforced = store_meta.is_some() || cfg.required;
    if !(enforced || base.is_some()) {
        return report(false, Vec::new(), Vec::new());
    }
    if store_meta.as_ref().map(|m| m.file_type().is_symlink()).unwrap_or(false) {
        return report(true, Vec::new(), vec![finding("P0", "sim-schema-invalid", SIM_REL, "SIM store must not be a symlink.".into(), "Use a regular file.")]);
    }
    let text = if staged {
        git(root, &["show", &format!(":{}", SIM_REL)])
    } else {
        fs::read_to_string(&store).ok()
    };
    let Some(text) = text else {
        let (sev, rule) = if base.is_some() { ("P0", "sim-history-tamper") } else { ("P1", "sim-missing-store") };
        return report(true, Vec::new(), vec![finding(sev, rule, SIM_REL, format!("`{}` is missing.", SIM_REL), FIX_INIT)]);
    };
    let cur = match parse_json(&text) {
        Ok(v @ Json::Obj(_)) => v,
        Ok(_) => return report(true, Vec::new(), vec![finding("P0", "sim-schema-invalid", SIM_REL, "Invalid JSON: root must be an object".into(), "Restore the store from git.")]),
        Err(e) => return report(true, Vec::new(), vec![finding("P0", "sim-schema-invalid", SIM_REL, format!("Invalid JSON: {}", e), "Restore the store from git.")]),
    };
    let mut findings = validate_store(&cur);
    let new_attempts = match &base {
        Some(b) => {
            let (history, added) = compare_with_base(b, &cur);
            findings.extend(history);
            added
        }
        None => cur.get("problems").and_then(Json::as_arr).into_iter().flatten()
            .flat_map(|p| p.get("attempts").and_then(Json::as_arr).into_iter().flatten())
            .filter(|a| matches!(a, Json::Obj(_))).cloned().collect(),
    };
    let files: Vec<String> = match changed {
        Some(list) => list.iter().map(|f| norm_rel(f)).collect(),
        None => changed_files(root, staged, base_ref),
    };
    let harness: Vec<String> = files.into_iter().filter(|f| is_harness_file(f, &cfg.include, &cfg.exclude)).collect();
    if base.is_some() {
        let uncovered: Vec<&String> = harness.iter().filter(|f| {
            !new_attempts.iter().any(|att| {
                att.get("files").and_then(Json::as_arr).into_iter().flatten().any(|p| {
                    let pat = norm_rel(&py_str(p));
                    **f == pat || fnmatch(f, &pat)
                })
            })
        }).collect();
        if let Some(first) = uncovered.first() {
            let shown: Vec<&str> = uncovered.iter().take(5).map(|s| s.as_str()).collect();
            findings.push(finding("P1", "sim-missing-update", first,
                format!("Harness edit not recorded in SIM ({} file(s): {}).", uncovered.len(), shown.join(", ")), FIX_RECORD));
        }
    }
    if !staged {
        let dir = main_root(root).join(".scratch/sim/proposals");
        let mut entries: Vec<PathBuf> = fs::read_dir(&dir).into_iter().flatten().flatten().map(|e| e.path())
            .filter(|p| p.extension().map(|e| e == "json").unwrap_or(false)).collect();
        entries.sort();
        for path in entries {
            let Some(prop) = fs::read_to_string(&path).ok().and_then(|t| parse_json(&t).ok()) else { continue };
            let split = prop.get("split").filter(|v| v.truthy()).map(py_str).unwrap_or_else(|| "evolve".into()).trim().to_lowercase();
            if split != "evolve" {
                let name = path.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
                findings.push(finding("P0", "sim-holdout-leakage", &format!(".scratch/sim/proposals/{}", name),
                    format!("Staged proposal uses split {:?}.", split), "Delete it and stage from evolve-set feedback."));
            }
        }
    }
    report(true, harness, findings)
}

pub fn run(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let (mut staged, mut advisory, mut as_json) = (false, false, false);
    let mut base: Option<String> = None;
    let mut files: Option<Vec<String>> = None;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "check" => i += 1,
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--base" if i + 1 < args.len() => {
                base = Some(args[i + 1].clone());
                i += 2;
            }
            "--staged" => {
                staged = true;
                i += 1;
            }
            "--advisory" => {
                advisory = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            "--files" => {
                i += 1;
                let list = files.get_or_insert_with(Vec::new);
                while i < args.len() && !args[i].starts_with("--") {
                    list.extend(args[i].split(',').map(str::trim).filter(|s| !s.is_empty()).map(String::from));
                    i += 1;
                }
            }
            other => {
                eprintln!("dmb-gate sim: unknown argument {:?} (init/read/propose/record/transfer live in sim.py)", other);
                return ExitCode::from(2);
            }
        }
    }
    let root = fs::canonicalize(&root).unwrap_or(root);
    let res = check(&root, files.as_deref(), staged, base.as_deref());
    let (p0, p1, p2) = (res.count("P0"), res.count("P1"), res.count("P2"));
    if as_json {
        let items: Vec<String> = res.findings.iter().map(|f| format!(
            "{{\"severity\":{},\"rule\":{},\"file\":{},\"line\":{},\"message\":{},\"fix\":{}}}",
            json_escape(f.severity), json_escape(f.rule), json_escape(&f.file), f.line, json_escape(&f.message), json_escape(f.fix)
        )).collect();
        let harness: Vec<String> = res.harness_files_changed.iter().map(|h| json_escape(h)).collect();
        println!(
            "{{\"ok\":{},\"engine\":\"rust-parallel\",\"enforced\":{},\"sim_file\":{},\"harness_files_changed\":[{}],\"counts\":{{\"P0\":{},\"P1\":{},\"P2\":{}}},\"findings\":[{}]}}",
            res.ok(), res.enforced, json_escape(SIM_REL), harness.join(","), p0, p1, p2, items.join(",")
        );
    } else {
        println!(
            "dmb-gate sim [{}]: enforced={} harness_files={} P0:{} P1:{} P2:{}",
            if res.ok() { "OK" } else { "BLOCKED" }, res.enforced, res.harness_files_changed.len(), p0, p1, p2
        );
        for f in &res.findings {
            println!("  {}:{} [{}:{}] {} -> {}", f.file, f.line, f.severity, f.rule, f.message, f.fix);
        }
    }
    if res.ok() || advisory {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn obj(src: &str) -> Json {
        parse_json(src).expect("valid test JSON")
    }

    #[test]
    fn proposal_digest_matches_python_sim_py() {
        let att = obj(r#"{"cause_key":"  Premature  Completion ","round":3,"sample":" s2 ","domain":"coding","benchmark":"tb4",
            "policy":"gemini","what":"Gate  completion\n on evidence.","files":["./b.md","a\\x.py","b.md"],"predicted":["t2","t1","t1"]}"#);
        assert_eq!(proposal_digest(&att), "a3dedd7a14c6858ada865b5d27bf812474af97d677dfe5f5cff2bd3f30c11d02");
        let att2 = obj(r#"{"round":3,"sample":" s2 ","domain":"coding","benchmark":null,"policy":"gemini",
            "what":"Gate  completion\n on evidence.","files":["./b.md","a\\x.py","b.md"],"predicted":["t2","t1","t1"]}"#);
        assert_eq!(proposal_digest(&att2), "2da420bda35514955d99baa80dca6edd4648b0be6f2670e69481b3c899447e52");
    }

    #[test]
    fn json_parser_handles_escapes_numbers_and_rejects_garbage() {
        let v = obj(r#"{"a":[1,-2.5e1,true,null],"s":"x\"\u00e9\ud83d\ude00\n"}"#);
        assert_eq!(v.get("a"), Some(&Json::Arr(vec![Json::Int(1), Json::Float(-25.0), Json::Bool(true), Json::Null])));
        assert_eq!(v.get("s"), Some(&Json::Str("x\"é😀\n".into())));
        assert!(parse_json("{\"a\":1,}").is_err());
        assert!(parse_json("[1] 2").is_err());
        assert_ne!(obj("{\"n\":5}"), obj("{\"n\":5.0}"));
        assert_eq!(obj("{\"a\":1,\"b\":2}"), obj("{\"b\":2,\"a\":1}"));
    }

    #[test]
    fn harness_and_test_paths_match_sim_py() {
        assert!(is_harness_file("AGENTS.md", &[], &[]));
        assert!(is_harness_file("sub/.omp/skills/x/SKILL.md", &[], &[]));
        assert!(is_harness_file(".deepmodebot/policy.xml", &[], &[]));
        assert!(!is_harness_file(".deepmodebot/sim.json", &[], &[]));
        assert!(!is_harness_file("app.py", &[], &[]));
        let inc = vec!["plugins/*/skills/*".to_string()];
        assert!(is_harness_file("plugins/p/skills/s/references/x.md", &inc, &[]));
        assert!(!is_harness_file("plugins/p/skills/s/assets/test_x.py", &inc, &[]));
        assert!(!is_harness_file("plugins/p/skills/s/tests/x.py", &inc, &[]));
        assert!(!is_harness_file("AGENTS.md", &[], &["agents.md".to_string()]));
        assert!(is_test_path("src/a.spec.ts") && is_test_path("test_a.py") && !is_test_path("test_") && !is_test_path("contest.py"));
        assert!(fnmatch("gates/completion.py", "gates/*") && fnmatch("a/b/c", "a*c") && fnmatch("x1", "x[0-9]") && !fnmatch("x", "x?"));
    }

    #[test]
    fn validation_and_history_catch_tampering() {
        let att = r#"{"round":1,"sample":"s1","accepted":true,"backfilled":false,"what":"Gate completion on executed evidence.",
            "files":["AGENTS.md"],"predicted":["t1"],"fixed":["t1"],"missed":[],"passed":1,"total":1,"domain":"coding",
            "benchmark":"","policy":"m","split":"evolve","cause_key":"completion without evidence","proposal_sha256":"SHA"}"#;
        let mut a = obj(att);
        let sha = proposal_digest(&a);
        if let Json::Obj(m) = &mut a {
            m.insert("proposal_sha256".into(), Json::Str(sha));
        }
        let store = |atts: Vec<Json>| {
            let mut root = BTreeMap::new();
            let mut prob = BTreeMap::new();
            prob.insert("id".into(), Json::Str("P1".into()));
            prob.insert("name".into(), Json::Str("completion without evidence".into()));
            prob.insert("opened_round".into(), Json::Int(1));
            prob.insert("attempts".into(), Json::Arr(atts));
            root.insert("next_id".into(), Json::Int(2));
            root.insert("aliases".into(), Json::Obj(BTreeMap::new()));
            root.insert("problems".into(), Json::Arr(vec![Json::Obj(prob)]));
            Json::Obj(root)
        };
        let good = store(vec![a.clone()]);
        assert!(validate_store(&good).is_empty(), "{:?}", validate_store(&good));

        let mut forged = a.clone();
        let mut leaked = a.clone();
        if let (Json::Obj(f), Json::Obj(l)) = (&mut forged, &mut leaked) {
            f.insert("predicted".into(), Json::Arr(vec![]));
            l.insert("split".into(), Json::Str("held_out".into()));
        }
        let rules = |s: &Json| validate_store(s).iter().map(|f| f.rule).collect::<Vec<_>>();
        assert!(rules(&store(vec![forged.clone()])).contains(&"sim-proposal-digest-invalid"));
        assert!(rules(&store(vec![leaked])).contains(&"sim-holdout-leakage"));

        let (hist, added) = compare_with_base(&good, &store(vec![a.clone(), forged.clone()]));
        assert!(hist.is_empty() && added == vec![forged.clone()]);
        let (hist, _) = compare_with_base(&good, &store(vec![forged]));
        assert!(hist.iter().any(|f| f.rule == "sim-history-tamper"));
    }
}
