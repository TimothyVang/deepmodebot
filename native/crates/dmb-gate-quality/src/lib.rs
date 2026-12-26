use dmb_gate_base::util::parallel_map;
use dmb_core::crypto::sha256_hex;
use dmb_core::git::git as dmb_git;
use dmb_core::paths::{atomic_write_text, real_path};
use dmb_core::time::now_iso8601;
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Map, Value};
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;
use std::time::Instant;

mod brace;
mod cli;
mod gate;
mod python;
mod repo;
mod report;

pub use brace::*;
pub use cli::*;
pub use gate::*;
pub use python::*;
pub use repo::*;
pub use report::*;

pub const DEFAULT_TOP: usize = 10;
pub const BRANCH_STEP: u128 = 3;
pub const DEPTH_STEP: u128 = 2;
pub const NPATH_STEP: u128 = 4;
pub const HIGH_CC_THRESHOLD: usize = 10;
pub const OUTLIER_COGNITIVE: usize = 15;
pub const OUTLIER_NESTING: usize = 4;
pub const NPATH_TEXT_CAP: u128 = 1_000_000_000_000_000_000;
pub const NPATH_SAFE_JS_MAX: u128 = (1u128 << 53) - 1;
pub const BLOCK_COGNITIVE_DELTA: u128 = 4;
pub const BLOCK_COGNITIVE_HOT_DELTA: u128 = 3;
pub const BLOCK_COGNITIVE_HOT_FLOOR: u128 = 15;
pub const BLOCK_CYCLOMATIC_DELTA: u128 = 4;
pub const BLOCK_NESTING_DELTA: u128 = 2;
pub const BLOCK_NESTING_FLOOR: u128 = 3;
pub const BLOCK_EXITS_DELTA: u128 = 3;
pub const BLOCK_EXITS_FLOOR: u128 = 5;
pub const BLOCK_NPATH_RATIO: u128 = 4;
pub const BLOCK_NPATH_FLOOR: u128 = 256;
pub const BLOCK_OUTLIER_COGNITIVE: usize = 25;
pub const BLOCK_OUTLIER_NESTING: usize = 5;
pub const MIN_ACK_REASON_CHARS: usize = 15;
pub const MAX_SOURCE_BYTES: u64 = 2 * 1024 * 1024;
const SKIP_BUNDLE_SUFFIXES: &[&str] = &[".min.js", ".min.mjs", ".min.cjs", ".bundle.js", ".js.map"];

pub const FUNCTION_METRICS: &[&str] = &[
    "cognitive",
    "cyclomatic",
    "nesting",
    "npath",
    "exits",
    "lines",
    "params",
    "fan_out",
];
pub const DEFAULT_METRICS: &[&str] = &[
    "cognitive",
    "cyclomatic",
    "nesting",
    "npath",
    "exits",
    "lines",
];
pub const DIFF_METRICS: &[&str] = &["cognitive", "cyclomatic", "nesting", "npath", "exits"];
const BRANCH_BASES: &[&str] = &["origin/HEAD", "origin/main", "origin/master", "main", "master"];

const PYTHON_EXTS: &[&str] = &[".py", ".pyw"];
const JS_EXTS: &[&str] = &[".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"];
const BRACE_EXTS: &[&str] = &[
    ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".rs", ".go", ".java", ".c", ".cc", ".cpp",
    ".cxx", ".h", ".hpp", ".cs", ".baml", ".swift", ".kt", ".kts", ".zig",
];

const SKIP_DIRS: &[&str] = &[
    ".git",
    ".hg",
    ".svn",
    ".scratch",
    ".worktrees",
    ".venv",
    "venv",
    "node_modules",
    "dist",
    "build",
    "target",
    "out",
    ".next",
    ".nuxt",
    "__pycache__",
    ".mypy_cache",
    ".pytest_cache",
    ".ruff_cache",
    "vendor",
    "third_party",
    ".deepmodebot",
    "coverage",
];

const CONTROL_KEYWORDS: &[&str] = &[
    "if",
    "else",
    "for",
    "while",
    "do",
    "loop",
    "switch",
    "match",
    "catch",
    "try",
    "finally",
    "with",
    "synchronized",
    "unsafe",
    "defer",
    "return",
    "throw",
    "new",
    "delete",
    "typeof",
    "sizeof",
    "await",
    "yield",
    "case",
    "default",
    "select",
    "go",
    "else if",
    "class",
    "struct",
    "enum",
    "trait",
    "impl",
    "interface",
    "namespace",
    "module",
    "package",
    "import",
    "export",
    "type",
    "typedef",
    "using",
    "macro_rules",
];

const FUNC_INTRO_KEYWORDS: &[&str] = &["function", "fn", "func", "fun", "def"];

const MODIFIER_KEYWORDS: &[&str] = &[
    "pub",
    "public",
    "private",
    "protected",
    "internal",
    "static",
    "async",
    "export",
    "default",
    "const",
    "constexpr",
    "inline",
    "virtual",
    "override",
    "final",
    "abstract",
    "extern",
    "unsafe",
    "mut",
    "readonly",
    "sealed",
    "open",
    "suspend",
    "operator",
    "infix",
    "tailrec",
];

const JS_REGEX_PREV: &[&str] = &[
    "=", "(", "[", "{", ",", ":", ";", "!", "?", "&&", "||", "=>", "return", "case", "throw",
    "typeof", "in", "of",
];

const BUILTIN_WRAPPER_CALLEES: &[&str] = &[
    // Python builtins
    "abs",
    "aiter",
    "all",
    "anext",
    "any",
    "ascii",
    "bin",
    "bool",
    "breakpoint",
    "bytearray",
    "bytes",
    "callable",
    "chr",
    "classmethod",
    "compile",
    "complex",
    "delattr",
    "dict",
    "dir",
    "divmod",
    "enumerate",
    "eval",
    "exec",
    "filter",
    "float",
    "format",
    "frozenset",
    "getattr",
    "globals",
    "hasattr",
    "hash",
    "help",
    "hex",
    "id",
    "input",
    "int",
    "isinstance",
    "issubclass",
    "iter",
    "len",
    "list",
    "locals",
    "map",
    "max",
    "memoryview",
    "min",
    "next",
    "object",
    "oct",
    "open",
    "ord",
    "pow",
    "print",
    "property",
    "range",
    "repr",
    "reversed",
    "round",
    "set",
    "setattr",
    "slice",
    "sorted",
    "staticmethod",
    "str",
    "sum",
    "super",
    "tuple",
    "type",
    "vars",
    "zip",
    "__import__",
    "ArithmeticError",
    "AssertionError",
    "AttributeError",
    "BaseException",
    "BaseExceptionGroup",
    "BlockingIOError",
    "BrokenPipeError",
    "BufferError",
    "BytesWarning",
    "ChildProcessError",
    "ConnectionAbortedError",
    "ConnectionError",
    "ConnectionRefusedError",
    "ConnectionResetError",
    "DeprecationWarning",
    "EOFError",
    "EncodingWarning",
    "EnvironmentError",
    "Exception",
    "ExceptionGroup",
    "FileExistsError",
    "FileNotFoundError",
    "FloatingPointError",
    "FutureWarning",
    "GeneratorExit",
    "IOError",
    "ImportError",
    "ImportWarning",
    "IndentationError",
    "IndexError",
    "InterruptedError",
    "IsADirectoryError",
    "KeyError",
    "KeyboardInterrupt",
    "LookupError",
    "MemoryError",
    "ModuleNotFoundError",
    "NameError",
    "NotADirectoryError",
    "NotImplementedError",
    "OSError",
    "OverflowError",
    "PendingDeprecationWarning",
    "PermissionError",
    "ProcessLookupError",
    "RecursionError",
    "ReferenceError",
    "ResourceWarning",
    "RuntimeError",
    "RuntimeWarning",
    "StopAsyncIteration",
    "StopIteration",
    "SyntaxError",
    "SyntaxWarning",
    "SystemError",
    "SystemExit",
    "TabError",
    "TimeoutError",
    "TypeError",
    "UnboundLocalError",
    "UnicodeDecodeError",
    "UnicodeEncodeError",
    "UnicodeError",
    "UnicodeTranslateError",
    "UnicodeWarning",
    "UserWarning",
    "ValueError",
    "Warning",
    "WindowsError",
    "ZeroDivisionError",
    // JS / TS / Rust builtins
    "String",
    "Number",
    "Boolean",
    "BigInt",
    "Symbol",
    "Array",
    "Object",
    "JSON",
    "Math",
    "Date",
    "RegExp",
    "Error",
    "Promise",
    "Map",
    "Set",
    "parseInt",
    "parseFloat",
    "encodeURIComponent",
    "decodeURIComponent",
    "Ok",
    "Err",
    "Some",
    "Box",
    "Arc",
    "Rc",
    "Vec",
    "Path",
    "PathBuf",
];

fn test_file_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(
            r"(?i)(?:^|/)(?:tests?|specs?|__tests__|fixtures?)/|(?:^|/)(?:test_[^/]+|[^/]+(?:_test|\.test|\.spec))\.[^/]+$",
        )
        .expect("valid test_file_re")
    })
}

fn ack_vague_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(
            r"(?i)^(?:ok|okay|fine|good|lgtm|wip|todo|fixme|skip|ignore|ignored|approved|accepted|needed|required|necessary|complex|complicated|hard|tricky|legacy|existing|refactor later|looks good|will fix|wontfix|n/?a|none|done|same|temp|temporary)[\s.!?,;:-]*$",
        )
        .expect("valid ack_vague_re")
    })
}

fn word_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"[A-Za-z0-9_]+").expect("valid word_re"))
}

fn is_ident(s: &str) -> bool {
    let mut chars = s.chars();
    let Some(first) = chars.next() else {
        return false;
    };
    if !(first.is_ascii_alphabetic() || first == '_' || first == '$') {
        return false;
    }
    chars.all(|c| c.is_ascii_alphanumeric() || c == '_' || c == '$')
}

fn is_rust_ident(s: &str) -> bool {
    let mut chars = s.chars();
    let Some(first) = chars.next() else {
        return false;
    };
    if !(first.is_ascii_alphabetic() || first == '_') {
        return false;
    }
    chars.all(|c| c.is_ascii_alphanumeric() || c == '_')
}

fn is_supported_ext(ext: &str) -> bool {
    PYTHON_EXTS.contains(&ext) || BRACE_EXTS.contains(&ext)
}

fn is_skipped_artifact(path_str: &str) -> bool {
    let low = path_str.to_ascii_lowercase();
    SKIP_BUNDLE_SUFFIXES.iter().any(|suffix| low.ends_with(suffix))
}

fn is_analyzable_source_file(path_str: &str, size_bytes: Option<u64>) -> bool {
    let ext = file_ext_lower(path_str);
    !is_skipped_artifact(path_str)
        && is_supported_ext(&ext)
        && size_bytes.is_some_and(|n| n <= MAX_SOURCE_BYTES)
}

fn read_capped_source_file(fp: &Path) -> Option<String> {
    let meta = fs::metadata(fp).ok()?;
    if !meta.is_file() || meta.len() > MAX_SOURCE_BYTES {
        return None;
    }
    let bytes = fs::read(fp).ok()?;
    (bytes.len() as u64 <= MAX_SOURCE_BYTES).then(|| String::from_utf8_lossy(&bytes).into_owned())
}

fn file_ext_lower(path_str: &str) -> String {
    Path::new(path_str)
        .extension()
        .and_then(|s| s.to_str())
        .map(|s| format!(".{}", s.to_ascii_lowercase()))
        .unwrap_or_default()
}

fn is_non_additive(metric: &str) -> bool {
    metric == "nesting" || metric == "npath"
}

fn npath_add(a: u128, b: u128) -> u128 {
    a.saturating_add(b).min(NPATH_TEXT_CAP)
}

fn npath_mul(a: u128, b: u128) -> u128 {
    a.saturating_mul(b).min(NPATH_TEXT_CAP)
}

pub fn approx_log10(value: u128) -> u32 {
    if value == 0 {
        return 0;
    }
    if value >= NPATH_TEXT_CAP {
        return 18;
    }
    let bits = 128u32.saturating_sub(value.leading_zeros());
    ((bits.saturating_sub(1)) as f64 * std::f64::consts::LOG10_2) as u32
}

fn fmt_with_commas(value: u128) -> String {
    let s = value.to_string();
    let len = s.len();
    if len <= 3 {
        return s;
    }
    let mut out = String::with_capacity(len + len / 3);
    for (idx, ch) in s.chars().enumerate() {
        if idx > 0 && (len - idx) % 3 == 0 {
            out.push(',');
        }
        out.push(ch);
    }
    out
}

pub fn fmt_int(value: u128) -> String {
    if value >= NPATH_TEXT_CAP {
        format!(">1e{}", approx_log10(value))
    } else {
        fmt_with_commas(value)
    }
}

pub fn fmt_avg(value: f64) -> String {
    if !value.is_finite() {
        return ">1e308".to_string();
    }
    if value >= 1e6 {
        let exp = value.log10().floor() as i32;
        let mantissa = value / 10f64.powi(exp);
        format!("{mantissa:.1}e+{exp:02}")
    } else {
        format!("{value:.1}")
    }
}

fn safe_avg(vals: &[u128]) -> f64 {
    if vals.is_empty() {
        return 0.0;
    }
    let total = vals.iter().fold(0u128, |acc, &v| acc.saturating_add(v));
    let avg = (total as f64) / (vals.len() as f64);
    if avg >= 1e15 {
        avg
    } else {
        round_1(avg)
    }
}

fn round_1(v: f64) -> f64 {
    (v * 10.0).round() / 10.0
}

fn round_2(v: f64) -> f64 {
    (v * 100.0).round() / 100.0
}

pub fn is_test_path(rel: &str) -> bool {
    let norm = rel.replace('\\', "/");
    test_file_re().is_match(&norm)
}

fn brace_line_step(stripped: &str, in_block: bool) -> (bool, usize) {
    if in_block {
        let Some((_, tail)) = stripped.split_once("*/") else {
            return (true, 0);
        };
        let t = tail.trim();
        return (false, usize::from(!t.is_empty() && !t.starts_with("//")));
    }
    if stripped.starts_with("//") {
        return (false, 0);
    }
    if let Some(rest) = stripped.strip_prefix("/*") {
        let Some((_, tail)) = rest.split_once("*/") else {
            return (true, 0);
        };
        let t = tail.trim();
        return (false, usize::from(!t.is_empty() && !t.starts_with("//")));
    }
    (false, 1)
}

fn count_code_lines(lines: &[&str], start: usize, end: usize, ext: &str) -> usize {
    let lo = start.saturating_sub(1).min(lines.len());
    let hi = end.min(lines.len());
    if lo >= hi {
        return 0;
    }
    if PYTHON_EXTS.contains(&ext) {
        return lines[lo..hi]
            .iter()
            .filter(|raw| {
                let s = raw.trim();
                !s.is_empty() && !s.starts_with('#')
            })
            .count();
    }
    let mut count = 0usize;
    let mut in_block = false;
    for raw in &lines[lo..hi] {
        let s = raw.trim();
        if s.is_empty() {
            continue;
        }
        let (next_block, delta) = brace_line_step(s, in_block);
        in_block = next_block;
        count += delta;
    }
    count
}

fn json_escape_ascii(s: &str) -> String {
    let mut out = String::with_capacity(s.len() + 2);
    out.push('"');
    for ch in s.chars() {
        match ch {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\x08' => out.push_str("\\b"),
            '\x0c' => out.push_str("\\f"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '\t' => out.push_str("\\t"),
            c if (c as u32) < 0x20 => out.push_str(&format!("\\u{:04x}", c as u32)),
            c if c.is_ascii() => out.push(c),
            c => {
                let mut buf = [0u16; 2];
                for unit in c.encode_utf16(&mut buf) {
                    out.push_str(&format!("\\u{:04x}", unit));
                }
            }
        }
    }
    out.push('"');
    out
}

fn json_array_ascii(items: &[&str]) -> String {
    let mut out = String::from("[");
    for (idx, item) in items.iter().enumerate() {
        if idx > 0 {
            out.push(',');
        }
        out.push_str(&json_escape_ascii(item));
    }
    out.push(']');
    out
}

// ---------------------------------------------------------------------------
// Core Data Structures
// ---------------------------------------------------------------------------

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct FunctionMetrics {
    pub name: String,
    pub file: String,
    pub line: usize,
    pub end_line: usize,
    pub cognitive: usize,
    pub cyclomatic: usize,
    pub nesting: usize,
    pub npath: u64,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub npath_str: Option<String>,
    pub exits: usize,
    pub lines: usize,
    pub params: usize,
    pub fan_out: usize,
    #[serde(default)]
    pub trivial_wrapper: bool,
}

impl FunctionMetrics {
    pub fn key(&self) -> String {
        format!("{}::{}", self.file, self.name)
    }

    pub fn metric_value(&self, metric: &str) -> u128 {
        match metric {
            "cognitive" => self.cognitive as u128,
            "cyclomatic" => self.cyclomatic as u128,
            "nesting" => self.nesting as u128,
            "npath" => self.npath as u128,
            "exits" => self.exits as u128,
            "lines" => self.lines as u128,
            "params" => self.params as u128,
            "fan_out" => self.fan_out as u128,
            _ => 0,
        }
    }

    pub fn diff_metrics(&self) -> DiffMetricValues {
        DiffMetricValues {
            cognitive: self.cognitive as u64,
            cyclomatic: self.cyclomatic as u64,
            nesting: self.nesting as u64,
            npath: self.npath,
            exits: self.exits as u64,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct FileSummary {
    pub file: String,
    pub is_test: bool,
    pub lines: usize,
    pub functions: usize,
    pub cognitive_total: usize,
    pub cognitive_max: usize,
    pub cyclomatic_total: usize,
    pub cyclomatic_max: usize,
    pub nesting_max: usize,
    pub npath_max: u64,
    pub exits_total: usize,
    pub trivial_wrappers: usize,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct ErosionMetrics {
    pub mass_cc: f64,
    pub high_cc_mass_pct: f64,
    pub top20_cognitive_share_pct: f64,
    pub trivial_wrappers_count: usize,
    pub trivial_wrappers: Vec<String>,
    pub tiny_functions_pct: f64,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct WorstLocation {
    pub name: String,
    pub file: String,
    pub line: usize,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct MetricSummary {
    pub total: Option<u64>,
    pub avg: f64,
    pub max: u64,
    pub worst: Option<WorstLocation>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct OverviewSummary {
    pub functions: usize,
    pub files: usize,
    pub lines: usize,
    pub test_files: usize,
    pub test_lines: usize,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct ScanReport {
    pub root: String,
    pub overview: OverviewSummary,
    pub complexity: BTreeMap<String, MetricSummary>,
    pub erosion: ErosionMetrics,
    pub files: Vec<FileSummary>,
    pub functions: Vec<FunctionMetrics>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct DiffMetricValues {
    pub cognitive: u64,
    pub cyclomatic: u64,
    pub nesting: u64,
    pub npath: u64,
    pub exits: u64,
}

impl DiffMetricValues {
    fn from_value(v: &Value) -> Option<Self> {
        let obj = v.as_object()?;
        let get_u64 = |k: &str| obj.get(k).and_then(|val| val.as_u64()).unwrap_or(0);
        Some(Self {
            cognitive: get_u64("cognitive"),
            cyclomatic: get_u64("cyclomatic"),
            nesting: get_u64("nesting"),
            npath: get_u64("npath"),
            exits: get_u64("exits"),
        })
    }

    fn covers(&self, current: &Self) -> bool {
        current.cognitive <= self.cognitive
            && current.cyclomatic <= self.cyclomatic
            && current.nesting <= self.nesting
            && current.npath <= self.npath
            && current.exits <= self.exits
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct MetricChange {
    pub metric: String,
    pub before: u64,
    pub after: u64,
    pub significant: bool,
}

impl MetricChange {
    pub fn new(metric: impl Into<String>, before: u128, after: u128) -> Self {
        let m = metric.into();
        let b = before.min(NPATH_TEXT_CAP) as u64;
        let a = after.min(NPATH_TEXT_CAP) as u64;
        let sig = Self::is_significant(&m, b as u128, a as u128);
        Self {
            metric: m,
            before: b,
            after: a,
            significant: sig,
        }
    }

    fn is_significant(metric: &str, before: u128, after: u128) -> bool {
        let smaller = before.min(after);
        let larger = before.max(after);
        let step = larger - smaller;
        if metric == "npath" {
            larger >= smaller.saturating_mul(2) && step >= NPATH_STEP
        } else if metric == "nesting" || metric == "exits" {
            step >= DEPTH_STEP
        } else {
            step >= BRANCH_STEP
        }
    }

    pub fn significant(&self) -> bool {
        Self::is_significant(&self.metric, self.before as u128, self.after as u128)
    }

    pub fn blocking_regression(&self) -> bool {
        let before = self.before as u128;
        let after = self.after as u128;
        if after <= before {
            return false;
        }
        let step = after - before;
        match self.metric.as_str() {
            "cognitive" => {
                step >= BLOCK_COGNITIVE_DELTA
                    || (after >= BLOCK_COGNITIVE_HOT_FLOOR && step >= BLOCK_COGNITIVE_HOT_DELTA)
            }
            "cyclomatic" => step >= BLOCK_CYCLOMATIC_DELTA,
            "nesting" => step >= BLOCK_NESTING_DELTA && after >= BLOCK_NESTING_FLOOR,
            "exits" => step >= BLOCK_EXITS_DELTA && after >= BLOCK_EXITS_FLOOR,
            "npath" => {
                after >= BLOCK_NPATH_FLOOR
                    && after >= before.max(1).saturating_mul(BLOCK_NPATH_RATIO)
            }
            _ => false,
        }
    }

    fn ratio(&self, worse: bool) -> (u128, u128) {
        if worse {
            (self.after as u128, (self.before as u128).max(1))
        } else {
            (self.before as u128, (self.after as u128).max(1))
        }
    }

    pub fn label(&self) -> String {
        format!(
            "{} {} -> {}",
            self.metric,
            fmt_int(self.before as u128),
            fmt_int(self.after as u128)
        )
    }
}

fn cmp_ratio(a: (u128, u128), b: (u128, u128)) -> std::cmp::Ordering {
    let lhs = a.0.saturating_mul(b.1);
    let rhs = b.0.saturating_mul(a.1);
    lhs.cmp(&rhs)
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct FunctionChange {
    pub key: String,
    pub name: String,
    pub file: String,
    pub line: usize,
    pub worse: bool,
    pub significant: bool,
    pub blocking: bool,
    pub metrics: DiffMetricValues,
    pub changes: Vec<MetricChange>,
}

impl FunctionChange {
    pub fn from_function(function: &FunctionMetrics, changes: Vec<MetricChange>) -> Self {
        let worse = changes.iter().any(|c| c.after > c.before);
        let significant = changes.iter().any(MetricChange::significant);
        let blocking = changes.iter().any(MetricChange::blocking_regression);
        Self {
            key: function.key(),
            name: function.name.clone(),
            file: function.file.clone(),
            line: function.line,
            worse,
            significant,
            blocking,
            metrics: function.diff_metrics(),
            changes,
        }
    }

    fn largest_move(&self) -> (u128, u128) {
        let mut best = (0u128, 1u128);
        for c in &self.changes {
            let r = c.ratio(self.worse);
            if cmp_ratio(r, best) == std::cmp::Ordering::Greater {
                best = r;
            }
        }
        best
    }

    pub fn summary_text(&self) -> String {
        let prefix = if self.worse { "Worse" } else { "Better" };
        let details = self
            .changes
            .iter()
            .map(MetricChange::label)
            .collect::<Vec<_>>()
            .join(", ");
        format!("{prefix}: {details}")
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct DiffReport {
    pub root: String,
    pub base: Option<String>,
    pub files_compared: Vec<String>,
    pub headline: String,
    pub base_lines: usize,
    pub head_lines: usize,
    pub has_function_delta: bool,
    pub worse: Vec<FunctionChange>,
    pub significant_worse: Vec<FunctionChange>,
    pub blocking_worse: Vec<FunctionChange>,
    pub better: Vec<FunctionChange>,
    pub significant_better: Vec<FunctionChange>,
    pub added: Vec<FunctionMetrics>,
    pub added_outliers: Vec<FunctionMetrics>,
    pub blocking_outliers: Vec<FunctionMetrics>,
    pub new_trivial_wrappers: Vec<FunctionMetrics>,
    pub removed: Vec<String>,
    pub erosion_before: ErosionMetrics,
    pub erosion_after: ErosionMetrics,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct AckEntry {
    pub fn_key: String,
    pub file: String,
    pub name: String,
    pub line: usize,
    pub metrics: DiffMetricValues,
    pub reason: String,
    pub acked_utc: String,
    pub ack_sha256: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Receipt {
    pub version: u32,
    pub mode: String,
    pub staged: bool,
    pub base: String,
    pub files_compared: Vec<String>,
    pub code_tree_sha: String,
    pub has_function_delta: bool,
    pub blocking_worse_count: usize,
    pub blocking_outliers_count: usize,
    pub new_trivial_wrappers_count: usize,
    pub observed_utc: String,
    pub receipt_sha256: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(untagged)]
pub enum StaleAckItem {
    Change(FunctionChange),
    Outlier(FunctionMetrics),
}

impl StaleAckItem {
    pub fn key(&self) -> String {
        match self {
            Self::Change(c) => c.key.clone(),
            Self::Outlier(f) => f.key(),
        }
    }

    pub fn file(&self) -> &str {
        match self {
            Self::Change(c) => &c.file,
            Self::Outlier(f) => &f.file,
        }
    }

    pub fn name(&self) -> &str {
        match self {
            Self::Change(c) => &c.name,
            Self::Outlier(f) => &f.name,
        }
    }

    pub fn line(&self) -> usize {
        match self {
            Self::Change(c) => c.line,
            Self::Outlier(f) => f.line,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct GateVerdict {
    pub passed: bool,
    pub block: bool,
    pub verdict: String,
    pub status: String,
    pub reason: String,
    pub staged_checked: bool,
    pub code_tree_sha: String,
    pub receipt_fresh: bool,
    pub acks_tampered: bool,
    pub new_trivial_wrappers: Vec<FunctionMetrics>,
    pub unacked_regressions: Vec<FunctionChange>,
    pub unacked_outliers: Vec<FunctionMetrics>,
    pub stale_acks: Vec<StaleAckItem>,
    pub acked: Vec<AckEntry>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub diff: Option<DiffReport>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct HookCheckResult {
    pub block: bool,
    pub reason: String,
    pub status: String,
    pub verdict: String,
}

impl From<GateVerdict> for HookCheckResult {
    fn from(result: GateVerdict) -> Self {
        Self {
            block: result.block,
            reason: result.reason,
            status: result.status,
            verdict: result.verdict,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::atomic::{AtomicUsize, Ordering};

    struct TempRepo(PathBuf);

    impl TempRepo {
        fn new(tag: &str) -> Self {
            static COUNTER: AtomicUsize = AtomicUsize::new(0);
            let dir = std::env::temp_dir().join(format!(
                "dmb-cq-test-{tag}-{}-{}",
                std::process::id(),
                COUNTER.fetch_add(1, Ordering::Relaxed)
            ));
            let _ = fs::remove_dir_all(&dir);
            fs::create_dir_all(&dir).expect("create temp test dir");
            Self(dir)
        }

        fn init_git(&self) {
            assert_eq!(dmb_git(&self.0, &["init"]).code, 0);
            assert_eq!(
                dmb_git(&self.0, &["config", "user.email", "test@example.com"]).code,
                0
            );
            assert_eq!(dmb_git(&self.0, &["config", "user.name", "Test"]).code, 0);
        }

        fn commit_all(&self, msg: &str) {
            assert_eq!(dmb_git(&self.0, &["add", "."]).code, 0);
            assert_eq!(dmb_git(&self.0, &["commit", "-m", msg]).code, 0);
        }
    }

    impl Drop for TempRepo {
        fn drop(&mut self) {
            let _ = fs::remove_dir_all(&self.0);
        }
    }

    fn init_py_repo(tag: &str) -> TempRepo {
        let repo = TempRepo::new(tag);
        repo.init_git();
        fs::create_dir_all(repo.0.join("src")).expect("mkdir src");
        fs::write(
            repo.0.join("src").join("app.py"),
            "X = 1\n\ndef handle(x):\n    if x > 0:\n        return x\n    return 0\n",
        )
        .expect("write app.py");
        repo.commit_all("base");
        repo
    }

    #[test]
    fn read_git_blobs_skips_missing_generated_and_oversized_files() {
        let repo = TempRepo::new("batched-blobs");
        repo.init_git();
        fs::write(repo.0.join("app.js"), "function realFn(x) { return x + 1; }\n").unwrap();
        fs::write(repo.0.join("vendor.min.js"), "function minified(x){return x?1:0;}\n").unwrap();
        let huge = format!("function hugeFn() {{\n{}\n}}\n", "  let x = 1;\n".repeat(200_000));
        assert!(huge.len() as u64 > MAX_SOURCE_BYTES);
        fs::write(repo.0.join("huge.js"), &huge).unwrap();
        repo.commit_all("blobs");

        let batched = read_git_blobs(
            &repo.0,
            Some("HEAD"),
            &["app.js", "missing.js", "vendor.min.js", "huge.js"],
        );
        assert_eq!(batched[0].as_deref(), Some("function realFn(x) { return x + 1; }\n"));
        assert!(batched[1].is_none());
        assert!(batched[2].is_none());
        assert!(batched[3].is_none());
    }

    #[test]
    fn python_cognitive_and_nesting_drop_with_guard_clauses() {
        let nested = "\
def cost_bad(o):
    if o.paid:
        if o.in_stock:
            if o.express:
                return 20
            else:
                return 5
        else:
            return 0
    else:
        return 0
";
        let flat = "\
def cost_good(o):
    if not o.paid or not o.in_stock:
        return 0
    if o.express:
        return 20
    return 5
";
        let bad = &analyze_source("order.py", nested)[0];
        let good = &analyze_source("order.py", flat)[0];
        assert_eq!(bad.cognitive, 9);
        assert_eq!(bad.nesting, 3);
        assert_eq!(good.cognitive, 3);
        assert_eq!(good.nesting, 1);
        assert!(good.cognitive < bad.cognitive);
    }

    #[test]
    fn python_npath_multiplies_sequential_branches_and_caps_huge_npath() {
        let seq = "\
def flags(a, b, c):
    out = []
    if a:
        out.append(\"a\")
    if b:
        out.append(\"b\")
    if c:
        out.append(\"c\")
    return out
";
        let fn_m = &analyze_source("flags.py", seq)[0];
        assert_eq!(fn_m.npath, 8);
        assert_eq!(fn_m.cyclomatic, 4);

        let mut many_ifs = String::from("def huge(xs):\n");
        for i in 0..1100 {
            many_ifs.push_str(&format!("    if xs[{i}]:\n        pass\n"));
        }
        many_ifs.push_str("    return 1\n");
        let huge = &analyze_source("huge.py", &many_ifs)[0];
        assert_eq!(huge.npath as u128, NPATH_TEXT_CAP);
        assert!(huge.npath_str.is_some());
        assert!(fmt_int(huge.npath as u128).starts_with(">1e"));
        let avg = safe_avg(&[huge.npath as u128, 1]);
        assert!(fmt_avg(avg).contains("e+"));
    }

    #[test]
    fn python_comprehension_mirrors_functional_pipeline_not_imperative_loop() {
        let imperative = "\
def active_names_bad(users):
    out = []
    for u in users:
        if u.active:
            out.append(u.name)
    return out
";
        let functional = "\
def active_names_good(users):
    return [u.name for u in users if u.active]
";
        let bad = &analyze_source("users.py", imperative)[0];
        let good = &analyze_source("users.py", functional)[0];
        assert_eq!(bad.cognitive, 3);
        assert_eq!(good.cognitive, 0);
    }

    #[test]
    fn python_try_match_lambda_bool_runs_and_nested_defs() {
        let src = "\
class Svc:
    @property
    def val(self):
        return helper(self)

    async def process(self, items, flag):
        '''Docstring with def fake(): pass'''
        try:
            for item in items:
                if (item.a and item.b) or (item.c and item.d):
                    match item.kind:
                        case 'x':
                            return 1
                        case 'y' if flag:
                            return 2
                        case _:
                            return 0
        except ValueError:
            return -1
        finally:
            cleanup()
        fn = lambda z: z if z > 0 else 0
        return fn(1)
";
        let fns: HashMap<String, FunctionMetrics> = analyze_source("svc.py", src)
            .into_iter()
            .map(|f| (f.name.clone(), f))
            .collect();
        assert!(fns.contains_key("Svc.val"));
        assert!(!fns["Svc.val"].trivial_wrapper);
        assert_eq!(fns["Svc.val"].params, 0);

        let proc_fn = &fns["Svc.process"];
        assert_eq!(proc_fn.params, 2);
        // for (+1 @0), if (+2 @1), bool runs (or +1, and +1, and +1 = +3), match (+3 @2), except (+1 @0), lambda ternary (+2 @1)
        assert!(proc_fn.cognitive >= 10);
        assert!(proc_fn.nesting >= 3);
        assert!(proc_fn.exits >= 5);
        assert!(proc_fn.fan_out >= 2);
    }

    #[test]
    fn python_trivial_wrapper_detected_and_real_helper_not_flagged() {
        let src = "\
def shipping_cost(weight, dist):
    return 2.5 + weight * 0.8 + dist * 0.01

def calculate_shipping(weight, dist):
    return shipping_cost(weight, dist)

def discounted_shipping(weight, dist):
    return shipping_cost(weight, dist) * 0.9

def coerce(x):
    return int(x)
";
        let fns: HashMap<String, FunctionMetrics> = analyze_source("ship.py", src)
            .into_iter()
            .map(|f| (f.name.clone(), f))
            .collect();
        assert!(!fns["shipping_cost"].trivial_wrapper);
        assert!(fns["calculate_shipping"].trivial_wrapper);
        assert!(!fns["discounted_shipping"].trivial_wrapper);
        assert!(!fns["coerce"].trivial_wrapper);
    }

    #[test]
    fn rust_from_impls_are_not_trivial_wrappers_but_other_forwarders_are() {
        let wrappers = |rel: &str, src: &str| -> Vec<String> {
            analyze_source(rel, src).into_iter().filter(|f| f.trivial_wrapper).map(|f| f.name).collect()
        };
        for header in [
            "impl From<io::Error> for Error",
            "impl<T> From<Vec<Vec<T>>> for Error",
            "impl<'a> From<&'a str> for Error<'a>",
        ] {
            let src = format!("{header} {{\n    fn from(value: X) -> Self {{\n        Self::Io(value)\n    }}\n}}\n");
            assert_eq!(analyze_source("e.rs", &src).len(), 1, "{header}");
            assert!(wrappers("e.rs", &src).is_empty(), "{header}");
        }
        for header in ["impl Error", "impl Convert<From> for Error", "impl Load for From<Error>"] {
            let src = format!("{header} {{\n    fn from(value: X) -> Self {{\n        Self::Io(value)\n    }}\n}}\n");
            assert_eq!(wrappers("e.rs", &src).len(), 1, "{header}");
        }
        let after = "impl From<A> for B {\n    fn from(a: A) -> Self {\n        Self(a)\n    }\n}\n\nfn load(path: P) -> R {\n    read(path)\n}\n";
        assert_eq!(wrappers("e.rs", after), ["load"]);
    }

    #[test]
    fn structural_erosion_high_cc_mass_share() {
        let mut branches = String::new();
        for i in 0..12 {
            branches.push_str(&format!("    if x == {i}:\n        return {i}\n"));
        }
        let src = format!("def god(x):\n{branches}    return -1\n\ndef simple(x):\n    return x + 1\n");
        let fns = analyze_source("app.py", &src);
        let er = compute_erosion(&fns);
        assert!(er.high_cc_mass_pct > 80.0);
        assert!(er.mass_cc > 0.0);
    }

    #[test]
    fn brace_languages_ts_rust_go_baml_extraction_and_metrics() {
        let ts_src = "\
export function costBad(o: Order): number {
  if (o.paid) {
    if (o.inStock) {
      if (o.express) { return 20; } else { return 5; }
    } else { return 0; }
  } else { return 0; }
}

export const activeNames = (users: User[]) => {
  return users.filter(u => u.active).map(u => u.name);
};
";
        let ts_fns: HashMap<String, FunctionMetrics> = analyze_source("order.ts", ts_src)
            .into_iter()
            .map(|f| (f.name.clone(), f))
            .collect();
        assert!(ts_fns.contains_key("costBad"));
        assert!(ts_fns.contains_key("activeNames"));
        assert_eq!(ts_fns["costBad"].cognitive, 9);
        assert_eq!(ts_fns["costBad"].nesting, 3);
        assert_eq!(ts_fns["activeNames"].cognitive, 0);

        let rs_src = "\
/* nested /* comment with if (x) {} */ still comment */
pub fn dispatch(code: u32) -> &'static str {
    match code {
        1 => \"one\",
        2 => \"two\",
        3 => \"three\",
        _ => \"other\",
    }
}

pub fn with_lifetimes<'a, 'b>(x: &'a str, y: &'b str) -> &'a str {
    if x.len() > y.len() { x } else { y }
}
";
        let rs_fns: HashMap<String, FunctionMetrics> = analyze_source("lib.rs", rs_src)
            .into_iter()
            .map(|f| (f.name.clone(), f))
            .collect();
        assert_eq!(rs_fns["dispatch"].cognitive, 1);
        assert_eq!(rs_fns["dispatch"].cyclomatic, 4);
        assert_eq!(rs_fns["with_lifetimes"].params, 2);
        assert_eq!(rs_fns["with_lifetimes"].cognitive, 2);

        let go_src = "\
func (s *Store) Check(a bool, b bool, c bool) string {
    res := \"\"
    if a { res += \"a\" }
    if b { res += \"b\" }
    if c { res += \"c\" }
    return res
}
";
        let go_fns: HashMap<String, FunctionMetrics> = analyze_source("store.go", go_src)
            .into_iter()
            .map(|f| (f.name.clone(), f))
            .collect();
        assert_eq!(go_fns["Store.Check"].npath, 8);

        let baml_src = "\
function label(status: Status) -> string {
    match (status) {
        Status.Open => \"open\",
        Status.Paused => \"paused\",
        Status.Closed => \"closed\",
    }
}
";
        let baml_fns: HashMap<String, FunctionMetrics> = analyze_source("status.baml", baml_src)
            .into_iter()
            .map(|f| (f.name.clone(), f))
            .collect();
        assert_eq!(baml_fns["label"].exits, 1);
    }

    #[test]
    fn unmatched_angle_and_js_regex_literal_with_quotes_do_not_desync() {
        let weird_tsx = "class Widget extends Base<Props { render() { return <div />; } }\n";
        let fns = analyze_source("widget.tsx", weird_tsx);
        assert!(fns.len() <= 2);

        let regex_ts = "\
const RE = /(?:^|[\\s])['\"]?--min['\"]?/gi;
const RAW = String.raw`(?:foo|bar)['\"]?baz`;
function alpha(x: number): number { return x > 0 ? x : 0; }
function beta(y: number): number { return y + 1; }
";
        let names: BTreeSet<String> = analyze_source("guard.ts", regex_ts)
            .into_iter()
            .map(|f| f.name)
            .collect();
        assert_eq!(
            names,
            BTreeSet::from(["alpha".to_string(), "beta".to_string()])
        );

        let repo = TempRepo::new("path-filter");
        fs::write(repo.0.join("a.py"), "def only_a(x):\n    return x\n").expect("write a.py");
        fs::write(repo.0.join("b.py"), "def only_b(x):\n    return x\n").expect("write b.py");
        let rep = analyze_root(&repo.0, &["a.py".to_string()], false);
        let fn_names: Vec<&str> = rep.functions.iter().map(|f| f.name.as_str()).collect();
        assert_eq!(fn_names, vec!["only_a"]);
    }

    #[test]
    fn significance_thresholds_match_compare_contract() {
        assert!(!MetricChange::new("cognitive", 4, 6).significant());
        assert!(MetricChange::new("cognitive", 4, 7).significant());
        assert!(!MetricChange::new("nesting", 2, 3).significant());
        assert!(MetricChange::new("nesting", 2, 4).significant());
        assert!(!MetricChange::new("npath", 1, 2).significant());
        assert!(!MetricChange::new("npath", 6, 10).significant());
        assert!(MetricChange::new("npath", 4, 8).significant());
    }

    #[test]
    fn impact_quality_binds_receipts_to_checkout_even_with_identical_files() {
        let first = init_py_repo("quality-first");
        let other = init_py_repo("quality-other");
        let files = vec!["src/app.py".to_string()];
        let fingerprint = |root: &Path| compute_code_tree_sha(root, None, &files, false);
        assert_ne!(fingerprint(&first.0), fingerprint(&other.0));
        assert_eq!(fingerprint(&first.0), fingerprint(&first.0.join(".")));
    }

    #[test]
    fn fail_closed_receipt_staleness_staged_mismatch_and_anti_tamper() {
        let repo = init_py_repo("receipt");
        let app = repo.0.join("src").join("app.py");

        // Constant-only edit has zero function delta -> never blocks.
        fs::write(
            &app,
            "X = 2\n\ndef handle(x):\n    if x > 0:\n        return x\n    return 0\n",
        )
        .expect("write const edit");
        let const_chk = hook_check(&repo.0, "stop", None, false, true);
        assert!(!const_chk.block);
        assert_eq!(const_chk.verdict, "NO_FUNCTION_CHANGES");

        // Adding a clean function requires a fresh receipt.
        let clean_src = "X = 2\n\ndef handle(x):\n    if x > 0:\n        return x\n    return 0\n\ndef fmt(x):\n    return str(x)\n";
        fs::write(&app, clean_src).expect("write clean_src");
        let no_rcpt = evaluate_gate(&repo.0, None, false, &[], true, false);
        assert!(!no_rcpt.passed);
        assert_eq!(no_rcpt.verdict, "RECEIPT_REQUIRED");

        // Running diff records fresh receipt (and builtin str(x) is NOT flagged as trivial wrapper).
        let diff = diff_repo(&repo.0, None, false, &[], false);
        assert!(diff.new_trivial_wrappers.is_empty());
        record_receipt(&repo.0, &diff, "diff", false).expect("record receipt");
        let ok_rcpt = evaluate_gate(&repo.0, None, false, &[], true, false);
        assert!(ok_rcpt.passed);
        assert_eq!(ok_rcpt.verdict, "CODE_QUALITY_PASSED");

        // Staging identical bytes keeps receipt fresh.
        assert_eq!(dmb_git(&repo.0, &["add", "src/app.py"]).code, 0);
        let after_add = hook_check(&repo.0, "pre-ship", None, false, true);
        assert!(!after_add.block);

        // Sneak-staging a function while reverting worktree clean is caught by pre-ship mismatch check.
        fs::write(
            &app,
            format!("{clean_src}\ndef sneak(a, b):\n    return handle(a)\n"),
        )
        .expect("write sneak");
        assert_eq!(dmb_git(&repo.0, &["add", "src/app.py"]).code, 0);
        fs::write(&app, clean_src).expect("revert worktree");
        let sneak_chk = hook_check(&repo.0, "pre-ship", None, false, true);
        assert!(sneak_chk.block);

        // Tampering with receipt.json is rejected by anti-tamper digest verification.
        let rcpt_path = repo.0.join(".scratch").join("code-quality").join("receipt.json");
        let mut rcpt_val: Value =
            serde_json::from_str(&fs::read_to_string(&rcpt_path).expect("read receipt"))
                .expect("parse receipt");
        rcpt_val["mode"] = Value::String("forged".to_string());
        fs::write(&rcpt_path, serde_json::to_string(&rcpt_val).expect("ser"))
            .expect("write tampered");
        let tamper_chk = hook_check(&repo.0, "stop", None, false, true);
        assert!(tamper_chk.block);
        assert!(tamper_chk.reason.contains("Anti-tamper"));
    }

    #[test]
    fn trivial_wrapper_hard_blocked_and_unackable_across_python_and_ts() {
        let repo = init_py_repo("wrappers");
        fs::write(
            repo.0.join("src").join("helper.py"),
            "def _impl(a, b):\n    return a + b\n\n\
             def forward_wrapper(a, b):\n    return _impl(a, b)\n\n\
             def coerce(x):\n    return int(x)\n",
        )
        .expect("write helper.py");
        fs::write(
            repo.0.join("src").join("helper.ts"),
            "function core(a: number, b: number) { return a + b; }\n\
             export function wrapTs(a: number, b: number) { return core(a, b); }\n\
             export function toNum(v: string) { return Number(v); }\n\
             export function withConst(a: number) { return core(a, 1); }\n",
        )
        .expect("write helper.ts");

        let verdict = evaluate_gate(&repo.0, None, false, &[], false, false);
        assert!(!verdict.passed);
        assert_eq!(verdict.verdict, "TRIVIAL_WRAPPER_BLOCKED");
        let names: BTreeSet<String> = verdict
            .new_trivial_wrappers
            .iter()
            .map(|w| w.name.clone())
            .collect();
        assert_eq!(
            names,
            BTreeSet::from(["forward_wrapper".to_string(), "wrapTs".to_string()])
        );

        let ack_err = record_ack(
            &repo.0,
            "src/helper.py::forward_wrapper",
            "Attempting to excuse a pure pass-through wrapper function",
            None,
            false,
        )
        .expect_err("trivial wrapper must not be ackable");
        assert!(ack_err.contains("cannot be acknowledged"));
    }

    #[test]
    fn severe_regression_requires_ack_and_invalidates_on_worsening() {
        let repo = init_py_repo("ack-flow");
        let app = repo.0.join("src").join("app.py");
        fs::write(
            &app,
            "X = 1\n\ndef handle(x, a, b, c):\n\
             \x20   if x > 0:\n\
             \x20       if a:\n\
             \x20           if b:\n\
             \x20               if c:\n\
             \x20                   return 1\n\
             \x20               else:\n\
             \x20                   return 2\n\
             \x20   return 0\n",
        )
        .expect("write worse handle");

        let blocked = evaluate_gate(&repo.0, None, false, &[], false, false);
        assert!(!blocked.passed);
        assert_eq!(blocked.verdict, "UNACKED_COMPLEXITY");

        for bad_reason in ["ok", "too short", "complex"] {
            assert!(
                record_ack(&repo.0, "src/app.py::handle", bad_reason, None, false).is_err(),
                "expected vague reason {bad_reason:?} to fail"
            );
        }

        let ack = record_ack(
            &repo.0,
            "src/app.py::handle",
            "Protocol frame state transitions stay inline to preserve zero-allocation parser layout",
            None,
            false,
        )
        .expect("concrete ack succeeds");
        assert_eq!(ack.fn_key, "src/app.py::handle");

        let passed = evaluate_gate(&repo.0, None, false, &[], true, false);
        assert!(passed.passed);
        assert_eq!(passed.verdict, "CODE_QUALITY_PASSED");

        // Worsening the acked function invalidates the ack automatically.
        fs::write(
            &app,
            "X = 1\n\ndef handle(x, a, b, c, d):\n\
             \x20   if x > 0:\n\
             \x20       if a:\n\
             \x20           if b:\n\
             \x20               if c:\n\
             \x20                   if d:\n\
             \x20                       return 3\n\
             \x20                   return 1\n\
             \x20               else:\n\
             \x20                   return 2\n\
             \x20   return 0\n",
        )
        .expect("write even worse handle");
        let stale = evaluate_gate(&repo.0, None, false, &[], false, false);
        assert!(!stale.passed);
        assert_eq!(stale.stale_acks.len(), 1);
    }

    #[test]
    fn cli_end_to_end_matches_init_cli_contract_and_opt_out() {
        let repo = TempRepo::new("init-cli");
        repo.init_git();
        fs::write(
            repo.0.join("app.ts"),
            "export function score(x: number): number { return x > 0 ? x : 0; }\n",
        )
        .expect("write app.ts");
        repo.commit_all("init");

        let root_s = repo.0.to_string_lossy().into_owned();
        let scan_rep = analyze_root(&repo.0, &[], false);
        assert_eq!(scan_rep.overview.functions, 1);
        assert_eq!(scan_rep.functions[0].name, "score");
        assert_eq!(
            run_cli(&["--root".into(), root_s.clone(), "--json".into()]),
            ExitCode::SUCCESS
        );

        fs::write(
            repo.0.join("app.ts"),
            "export function score(x: number, a: boolean, b: boolean, c: boolean): number {\n\
               if (x > 0) { if (a) { if (b) { if (c) { return 1; } else { return 2; } } } }\n\
               return 0;\n\
             }\n",
        )
        .expect("worsen app.ts");

        assert_eq!(
            run_cli(&[
                "verdict".into(),
                "--root".into(),
                root_s.clone(),
                "--require-receipt".into(),
                "--json".into()
            ]),
            ExitCode::from(1)
        );
        let diff = diff_repo(&repo.0, Some("HEAD"), false, &[], false);
        assert_eq!(diff.significant_worse.len(), 1);
        assert_eq!(diff.significant_worse[0].name, "score");
        assert_eq!(
            run_cli(&[
                "diff".into(),
                "--root".into(),
                root_s.clone(),
                "--base".into(),
                "HEAD".into(),
                "--json".into()
            ]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            run_cli(&[
                "ack".into(),
                "--root".into(),
                root_s.clone(),
                "--fn".into(),
                "app.ts::score".into(),
                "--reason".into(),
                "Inline protocol dispatch keeps state transitions flat and zero-copy".into(),
            ]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            run_cli(&[
                "verdict".into(),
                "--root".into(),
                root_s.clone(),
                "--require-receipt".into(),
                "--json".into()
            ]),
            ExitCode::SUCCESS
        );

        // Opt-out via .deepmodebot.json {"codeQuality": false}
        fs::write(
            repo.0.join(".deepmodebot.json"),
            r#"{"codeQuality": false}"#,
        )
        .expect("write opt-out");
        assert!(!code_quality_enabled(&repo.0));
        let disabled = hook_check(&repo.0, "stop", None, false, true);
        assert!(!disabled.block);
        assert_eq!(disabled.verdict, "CODE_QUALITY_DISABLED");
    }

    #[test]
    fn python_fstrings_and_soft_keyword_calls_match_ast_metrics() {
        let src = "\
def fmt_msg(worse, status, pat):
    m = pat.match(status or '')
    return f\"{worse} item{'s' if worse != 1 else ''}: {status or 'ok'} ({helper(m)})\"
";
        let fns = analyze_source("fmt.py", src);
        assert_eq!(fns.len(), 1);
        let f = &fns[0];
        assert_eq!(f.name, "fmt_msg");
        // `or` (+1), f-string ternary (+1), f-string `or` (+1) => cognitive 3, cyclomatic 4
        assert_eq!(f.cognitive, 3);
        assert_eq!(f.cyclomatic, 4);
        assert_eq!(f.nesting, 1);
        // callees: `match` and `helper`
        assert_eq!(f.fan_out, 2);
    }

    #[test]
    fn polyglot_cpp_java_kotlin_swift_zig_and_formatters_work() {
        let cpp = "int clamp(int x, int lo, int hi) { if (x < lo) { return lo; } else if (x > hi) { return hi; } return x; }\n";
        let java = "public class Calc { public int sum(int[] xs) { int s = 0; for (int x : xs) { if (x > 0) { s += x; } } return s; } }\n";
        let kt = "fun sign(x: Int): Int { if (x > 0) { return 1 } else if (x < 0) { return -1 } else { return 0 } }\n";
        let swift = "func check(a: Bool, b: Bool) -> Int { if a && b { return 1 } return 0 }\n";
        let zig = "pub fn pick(x: i32) i32 { if (x > 0) { return x; } return 0; }\n";

        let cpp_f = &analyze_source("math.cxx", cpp)[0];
        assert_eq!(cpp_f.name, "clamp");
        assert_eq!(cpp_f.cognitive, 2);
        assert_eq!(cpp_f.cyclomatic, 3);

        let java_f = &analyze_source("Calc.java", java)[0];
        assert_eq!(java_f.name, "Calc.sum");
        assert_eq!(java_f.cognitive, 3);
        assert_eq!(java_f.nesting, 2);

        let kt_f = &analyze_source("sign.kts", kt)[0];
        assert_eq!(kt_f.name, "sign");
        assert_eq!(kt_f.cognitive, 3);

        let swift_f = &analyze_source("check.swift", swift)[0];
        assert_eq!(swift_f.name, "check");
        assert_eq!(swift_f.cognitive, 2);
        assert_eq!(swift_f.cyclomatic, 3);

        let zig_f = &analyze_source("pick.zig", zig)[0];
        assert_eq!(zig_f.name, "pick");
        assert_eq!(zig_f.cognitive, 1);

        let diff = compare_function_sets(
            &analyze_source("math.cxx", "int clamp(int x) { return x; }\n"),
            &analyze_source("math.cxx", cpp),
        );
        let md = format_diff_markdown(&diff, 8);
        assert!(md.contains("Code Quality Delta"));
        let mut diff_with_file = diff.clone();
        diff_with_file.files_compared = vec!["math.cxx".to_string()];
        let brief = format_brief_summary(&diff_with_file, &[]);
        assert!(brief.contains("Code Quality Delta"));
    }

    #[test]
    fn a_moved_function_is_not_new_but_a_copy_or_a_grown_one_is() {
        let nested = |depth: usize| format!(
            "pub fn deep(x: i32) -> i32 {{\n{}x\n{}}}\n", "if x > 0 {\n".repeat(depth), "} else { 0 }\n".repeat(depth)
        );
        let at = |file: &str, depth: usize| analyze_source(file, &nested(depth));
        let moved = compare_function_sets(&at("old.rs", 9), &at("new.rs", 9));
        assert!(moved.blocking_outliers.is_empty() && moved.added.is_empty() && moved.removed.is_empty());
        assert!(moved.headline.contains("1 moved"), "{}", moved.headline);

        let copied = compare_function_sets(&at("old.rs", 9), &[at("old.rs", 9), at("new.rs", 9)].concat());
        assert_eq!(copied.blocking_outliers.len(), 1);
        let twice = compare_function_sets(&at("old.rs", 9), &[at("new.rs", 9), at("newer.rs", 9)].concat());
        assert_eq!(twice.blocking_outliers.len(), 1);
        let grown = compare_function_sets(&at("old.rs", 8), &at("new.rs", 9));
        assert_eq!((grown.blocking_outliers.len(), grown.removed.len()), (1, 1));

        let mut wrapper = at("new.rs", 1);
        wrapper[0].trivial_wrapper = true;
        assert_eq!(compare_function_sets(&at("old.rs", 1), &wrapper).new_trivial_wrappers.len(), 1);
    }

    #[test]
    fn python_tokenizer_handles_bom_and_non_ascii_punctuation_without_panic() {
        let src = "\u{FEFF}def greet(name):\n    # em-dash — arrow → emoji 🚀\n    x = 1  — → 🚀\n    if name:\n        return name\n    return ''\n";
        let fns = analyze_source("utf8_punct.py", src);
        assert_eq!(fns.len(), 1);
        assert_eq!(fns[0].name, "greet");
        assert_eq!(fns[0].cognitive, 1);
    }

    #[test]
    fn python_malformed_match_with_unexpected_indent_terminates() {
        let src = "\
def broken_match(x):
    match x:
        case 1
            y = 2
        case _:
            return x
";
        let fns = analyze_source("malformed_match.py", src);
        assert_eq!(fns.len(), 1);
        assert_eq!(fns[0].name, "broken_match");
    }

    #[test]
    fn rust_question_mark_stays_low_complexity_and_minified_or_oversized_or_vague_acks_handled() {
        let rs_src = "\
pub fn load_chain(raw: &str) -> Result<String, String> {
    let a = step_one(raw)?;
    let b = step_two(&a)?.trim().to_string();
    let c = step_three(&b)?;
    let d = step_four(&c)?;
    Ok(step_five(&d)?)
}

pub fn guarded_chain(raw: &str, active: bool) -> Result<String, String> {
    if active && check_ready(raw)? {
        let a = step_one(raw)?;
        let b = step_two(&a)?;
        return Ok(step_three(&b)?);
    }
    Ok(String::new())
}
";
        let rs_fns: HashMap<String, FunctionMetrics> = analyze_source("chain.rs", rs_src)
            .into_iter()
            .map(|f| (f.name.clone(), f))
            .collect();
        assert_eq!(rs_fns["load_chain"].cognitive, 0, "Rust `?` chain must not inflate cognitive");
        assert_eq!(rs_fns["load_chain"].nesting, 0, "Rust `?` chain must not inflate nesting");
        assert_eq!(rs_fns["guarded_chain"].cognitive, 2, "only `if` + `&&` should contribute to cognitive");
        assert_eq!(rs_fns["guarded_chain"].nesting, 1, "Rust `?` inside `if` must not bump nesting");

        // JS ternary still counts as a nesting branch.
        let js_fns = analyze_source("ternary.js", "function pick(a, b) { return a ? b : 0; }\n");
        assert_eq!(js_fns[0].cognitive, 1);
        assert_eq!(js_fns[0].nesting, 1);

        // Minified/bundle artifacts and >2 MiB files are skipped.
        let repo = dmb_gate_base::testing::TestRepo::new("cq-skip-artifacts");
        fs::write(repo.0.join("app.js"), "function realFn(x) { return x + 1; }\n").unwrap();
        fs::write(repo.0.join("vendor.min.js"), "function minified(x){return x?1:0;}\n").unwrap();
        fs::write(repo.0.join("vendor.min.mjs"), "export function minMjs(x){return x?1:0;}\n").unwrap();
        fs::write(repo.0.join("dist.bundle.js"), "function bundled(x){return x?1:0;}\n").unwrap();
        fs::write(repo.0.join("app.js.map"), "{\"version\":3}\n").unwrap();
        let huge = format!("function hugeFn() {{\n{}\n}}\n", "  let x = 1;\n".repeat(200_000));
        assert!(huge.len() as u64 > MAX_SOURCE_BYTES);
        fs::write(repo.0.join("huge.js"), &huge).unwrap();

        let report = analyze_root(&repo.0, &[], false);
        let scanned_files: Vec<&str> = report.files.iter().map(|f| f.file.as_str()).collect();
        assert_eq!(scanned_files, vec!["app.js"], "only app.js should be scanned: {scanned_files:?}");
        let head_reads = read_head_sources(
            &repo.0,
            &["vendor.min.js", "dist.bundle.js", "huge.js"],
            false,
        );
        assert!(head_reads.iter().all(Option::is_none));

        // Hand-edited vague/short/repetitive acks in acks.json (even with recomputed digest) must be flagged as tampered.
        let cq_dir = state_dir(&repo.0, true).unwrap();
        let metrics = DiffMetricValues {
            cognitive: 20,
            cyclomatic: 10,
            nesting: 4,
            npath: 64,
            exits: 2,
        };
        for bad_reason in ["refactor later...", "too short", "same same same same"] {
            let forged_sha = ack_digest("app.js::realFn", &metrics, bad_reason);
            let acks_json = json!({
                "acks": {
                    "app.js::realFn": {
                        "fn_key": "app.js::realFn",
                        "file": "app.js",
                        "name": "realFn",
                        "line": 1,
                        "metrics": metrics,
                        "reason": bad_reason,
                        "acked_utc": "2026-01-01T00:00:00Z",
                        "ack_sha256": forged_sha,
                    }
                }
            });
            fs::write(cq_dir.join("acks.json"), serde_json::to_string_pretty(&acks_json).unwrap()).unwrap();
            let (loaded, tampered) = load_acks(&repo.0);
            assert!(tampered, "hand-edited invalid ack {bad_reason:?} must be flagged as tampered");
            assert!(loaded.is_empty());
        }
    }

    #[test]
    fn changed_files_collects_untracked_and_non_ascii_on_commitless_repo() {
        assert_eq!(approx_log10(0), 0);
        assert_eq!(approx_log10(1024), 3);
        let repo = dmb_gate_base::testing::TestRepo::new("cq-commitless-utf8");
        assert_eq!(dmb_git(&repo.0, &["init", "-q"]).code, 0);
        fs::write(repo.0.join("café.rs"), "pub fn ok() -> i32 { 1 }\n").unwrap();
        let files = changed_files(&repo.0, None, false, &[]);
        assert!(
            files.iter().any(|f| f == "café.rs"),
            "expected untracked non-ASCII file on commitless repo, got {files:?}"
        );
    }

    #[test]
    fn ast_cache_preserves_clean_repos_and_invalidates_on_same_size_edits() {
        let clean_repo = dmb_gate_base::testing::TestRepo::new("cq-ast-cache-clean");
        assert_eq!(dmb_git(&clean_repo.0, &["init", "-q"]).code, 0);
        fs::write(clean_repo.0.join(".gitignore"), ".scratch/\n").unwrap();
        fs::write(clean_repo.0.join("lib.rs"), "pub fn alpha(x: i32) -> i32 { if x > 0 { x } else { 0 } }\n").unwrap();
        let r_clean = analyze_root(&clean_repo.0, &[], false);
        assert!(!clean_repo.0.join(".scratch").exists(), "must not create .scratch on untouched directory");
        assert_eq!(r_clean.overview.functions, 1);

        fs::create_dir_all(clean_repo.0.join(".scratch")).unwrap();
        let r1 = analyze_root(&clean_repo.0, &[], false);
        let cache_file = clean_repo.0.join(".scratch/code-quality/ast-cache-v1.json");
        assert!(cache_file.is_file(), "expected ast-cache-v1.json when .scratch exists");
        let disk: AstCacheDisk = serde_json::from_str(&fs::read_to_string(&cache_file).unwrap()).unwrap();
        assert_eq!(disk.entries["lib.rs"].sha256, sha256_hex(&fs::read(clean_repo.0.join("lib.rs")).unwrap()));
        let r2 = analyze_root(&clean_repo.0, &[], false);
        assert_eq!(r1, r2, "cached ScanReport must match cold ScanReport identically");

        let old_time = std::time::SystemTime::now() - std::time::Duration::from_secs(10);
        fs::File::options().write(true).open(clean_repo.0.join("lib.rs")).unwrap().set_modified(old_time).unwrap();
        let r_old1 = analyze_root(&clean_repo.0, &[], false);
        assert_eq!(r_old1, r1, "mtime changes alone must not affect metrics");
        let src = clean_repo.0.join("lib.rs");
        let old_len = fs::metadata(&src).unwrap().len();
        fs::write(&src, "pub fn alpha(x: i32) -> i32 { x + 1                     }\n").unwrap();
        assert_eq!(fs::metadata(&src).unwrap().len(), old_len);
        fs::File::options().write(true).open(&src).unwrap().set_modified(old_time).unwrap();
        let r3 = analyze_root(&clean_repo.0, &[], false);
        assert!(r3.functions[0].cyclomatic < r1.functions[0].cyclomatic, "same-byte-length edit must invalidate cache");

        fs::create_dir_all(clean_repo.0.join("tests")).unwrap();
        fs::write(clean_repo.0.join("tests/t_test.rs"), "pub fn helper() -> i32 { 42 }\n").unwrap();
        let r_no_t = analyze_root(&clean_repo.0, &[], false);
        assert_eq!(r_no_t.overview.test_files, 1);
        assert_eq!(r_no_t.overview.functions, 1);
        let r_with_t = analyze_root(&clean_repo.0, &[], true);
        assert_eq!(r_with_t.overview.functions, 2, "include_tests=true must upgrade test-only cached entry");
        let mut forged: AstCacheDisk = serde_json::from_slice(&fs::read(&cache_file).unwrap()).unwrap();
        forged.entries.get_mut("lib.rs").unwrap().functions = Some(Vec::new());
        let bytes = serde_json::to_vec(&forged).unwrap();
        fs::write(&cache_file, &bytes).unwrap();
        assert_eq!(analyze_root(&clean_repo.0, &[], true), r_with_t, "corrupt metrics must be recomputed");
        assert_ne!(fs::read(&cache_file).unwrap(), bytes);
        let mut stale: AstCacheDisk = serde_json::from_slice(&fs::read(&cache_file).unwrap()).unwrap();
        stale.schema = "old-analyzer".into();
        fs::write(&cache_file, serde_json::to_vec(&stale).unwrap()).unwrap();
        assert!(load_ast_cache(Some(&cache_file)).is_empty());
        forged.checksum = sha256_hex(&serde_json::to_vec(&forged.entries).unwrap());
        let bytes = serde_json::to_vec(&forged).unwrap();
        fs::write(&cache_file, &bytes).unwrap();
        assert_eq!(dmb_git(&clean_repo.0, &["add", "-f", ".scratch/code-quality/ast-cache-v1.json"]).code, 0);
        assert_eq!(analyze_root(&clean_repo.0, &[], true), r_with_t);
        assert_eq!(fs::read(cache_file).unwrap(), bytes, "never overwrite a tracked cache");
    }
}
