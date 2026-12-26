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

// ---------------------------------------------------------------------------
// Python Standalone Tokenizer, Statement Parser, and Complexity Analyzer
// ---------------------------------------------------------------------------

#[derive(Debug, Clone, PartialEq, Eq)]
enum PyTokKind {
    Ident(String),
    StringLit,
    FString(Vec<Vec<PyTok>>),
    NumberLit,
    Op(String),
    Newline,
    Indent,
    Dedent,
}

#[derive(Debug, Clone, PartialEq, Eq)]
struct PyTok {
    kind: PyTokKind,
    line: usize,
}

impl PyTok {
    fn is_ident(&self, expected: &str) -> bool {
        matches!(&self.kind, PyTokKind::Ident(s) if s == expected)
    }

    fn is_op(&self, expected: &str) -> bool {
        matches!(&self.kind, PyTokKind::Op(s) if s == expected)
    }

    fn as_ident(&self) -> Option<&str> {
        match &self.kind {
            PyTokKind::Ident(s) => Some(s.as_str()),
            _ => None,
        }
    }

    fn as_op(&self) -> Option<&str> {
        match &self.kind {
            PyTokKind::Op(s) => Some(s.as_str()),
            _ => None,
        }
    }
}

const PY_NON_CALL_KEYWORDS: &[&str] = &[
    "if", "elif", "else", "for", "while", "return", "yield", "raise", "assert", "del", "and",
    "or", "not", "in", "is", "lambda", "with", "except", "finally", "try", "class", "def",
    "async", "await", "import", "from", "as", "global", "nonlocal", "pass", "break", "continue",
];

fn is_py_string_prefix(s: &str) -> bool {
    if s.is_empty() || s.len() > 2 {
        return false;
    }
    let lower = s.to_ascii_lowercase();
    matches!(
        lower.as_str(),
        "r" | "u" | "b" | "f" | "rb" | "br" | "rf" | "fr"
    )
}

fn tokenize_python(text: &str) -> Option<Vec<PyTok>> {
    tokenize_python_depth(text, 0)
}

fn tokenize_python_depth(text: &str, fstr_depth: usize) -> Option<Vec<PyTok>> {
    let text = text.strip_prefix('\u{FEFF}').unwrap_or(text);
    let bytes = text.as_bytes();
    let n = bytes.len();
    let mut pos = 0usize;
    let mut line = 1usize;
    let mut tokens: Vec<PyTok> = Vec::new();
    let mut indent_stack: Vec<usize> = vec![0];
    let mut bracket_depth: usize = 0;
    let mut at_line_start = true;

    while pos < n {
        if at_line_start && bracket_depth == 0 {
            let mut col = 0usize;
            let mut scan = pos;
            while scan < n {
                match bytes[scan] {
                    b' ' => {
                        col += 1;
                        scan += 1;
                    }
                    b'\t' => {
                        col = ((col / 8) + 1) * 8;
                        scan += 1;
                    }
                    b'\x0c' => {
                        scan += 1;
                    }
                    _ => break,
                }
            }
            if scan >= n {
                break;
            }
            if bytes[scan] == b'#' {
                pos = scan;
                while pos < n && bytes[pos] != b'\n' {
                    pos += 1;
                }
                if pos < n && bytes[pos] == b'\n' {
                    pos += 1;
                    line += 1;
                }
                continue;
            }
            if bytes[scan] == b'\r' || bytes[scan] == b'\n' {
                if bytes[scan] == b'\r' && scan + 1 < n && bytes[scan + 1] == b'\n' {
                    pos = scan + 2;
                } else {
                    pos = scan + 1;
                }
                line += 1;
                continue;
            }
            pos = scan;
            at_line_start = false;
            let top = *indent_stack.last().unwrap_or(&0);
            if col > top {
                indent_stack.push(col);
                tokens.push(PyTok {
                    kind: PyTokKind::Indent,
                    line,
                });
            } else if col < top {
                while let Some(&cur) = indent_stack.last() {
                    if cur <= col {
                        break;
                    }
                    indent_stack.pop();
                    tokens.push(PyTok {
                        kind: PyTokKind::Dedent,
                        line,
                    });
                }
                if *indent_stack.last().unwrap_or(&0) != col {
                    return None;
                }
            }
            continue;
        }

        let b = bytes[pos];
        if b == b' ' || b == b'\t' || b == b'\x0c' {
            pos += 1;
            continue;
        }
        if b == b'#' {
            while pos < n && bytes[pos] != b'\n' {
                pos += 1;
            }
            continue;
        }
        if b == b'\\' {
            let mut next = pos + 1;
            if next < n && bytes[next] == b'\r' {
                next += 1;
            }
            if next < n && bytes[next] == b'\n' {
                pos = next + 1;
                line += 1;
                continue;
            }
            pos += 1;
            continue;
        }
        if b == b'\r' || b == b'\n' {
            let tok_line = line;
            if b == b'\r' && pos + 1 < n && bytes[pos + 1] == b'\n' {
                pos += 2;
            } else {
                pos += 1;
            }
            line += 1;
            if bracket_depth == 0 {
                if !matches!(tokens.last().map(|t| &t.kind), None | Some(PyTokKind::Newline)) {
                    tokens.push(PyTok {
                        kind: PyTokKind::Newline,
                        line: tok_line,
                    });
                }
                at_line_start = true;
            }
            continue;
        }

        // String literal (with optional prefix like r, f, b, rf, br)
        if b == b'"' || b == b'\'' {
            let tok_line = line;
            let Some((next_pos, added_lines)) = scan_py_string(bytes, pos) else {
                return None;
            };
            pos = next_pos;
            line += added_lines;
            tokens.push(PyTok {
                kind: PyTokKind::StringLit,
                line: tok_line,
            });
            continue;
        }

        if b.is_ascii_alphabetic() || b == b'_' || b >= 0x80 {
            let start = pos;
            let tok_line = line;
            let ch_slice = &text[start..];
            let mut end = start;
            for ch in ch_slice.chars() {
                if ch.is_alphanumeric() || ch == '_' {
                    end += ch.len_utf8();
                } else {
                    break;
                }
            }
            if end == start {
                let step = ch_slice.chars().next().map_or(1, char::len_utf8);
                pos += step;
                continue;
            }
            let word = &text[start..end];
            if end < n && (bytes[end] == b'"' || bytes[end] == b'\'') && is_py_string_prefix(word)
            {
                let Some((next_pos, added_lines)) = scan_py_string(bytes, end) else {
                    return None;
                };
                let is_fstr = word.bytes().any(|c| c == b'f' || c == b'F');
                let kind = if is_fstr {
                    let raw_lit = &text[end..next_pos];
                    let exprs = extract_py_fstring_exprs(raw_lit, fstr_depth);
                    if exprs.is_empty() {
                        PyTokKind::StringLit
                    } else {
                        PyTokKind::FString(exprs)
                    }
                } else {
                    PyTokKind::StringLit
                };
                pos = next_pos;
                line += added_lines;
                tokens.push(PyTok {
                    kind,
                    line: tok_line,
                });
                continue;
            }
            pos = end;
            tokens.push(PyTok {
                kind: PyTokKind::Ident(word.to_string()),
                line: tok_line,
            });
            continue;
        }

        if b.is_ascii_digit()
            || (b == b'.' && pos + 1 < n && bytes[pos + 1].is_ascii_digit())
        {
            let tok_line = line;
            pos += 1;
            while pos < n {
                let c = bytes[pos];
                let is_num_char = c.is_ascii_alphanumeric()
                    || c == b'_'
                    || c == b'.'
                    || ((c == b'+' || c == b'-')
                        && pos > 0
                        && matches!(bytes[pos - 1], b'e' | b'E'));
                if is_num_char {
                    pos += 1;
                } else {
                    break;
                }
            }
            tokens.push(PyTok {
                kind: PyTokKind::NumberLit,
                line: tok_line,
            });
            continue;
        }

        // Operators and punctuation
        let tok_line = line;
        if matches!(b, b'(' | b'[' | b'{') {
            bracket_depth += 1;
            pos += 1;
            tokens.push(PyTok {
                kind: PyTokKind::Op((b as char).to_string()),
                line: tok_line,
            });
            continue;
        }
        if matches!(b, b')' | b']' | b'}') {
            bracket_depth = bracket_depth.saturating_sub(1);
            pos += 1;
            tokens.push(PyTok {
                kind: PyTokKind::Op((b as char).to_string()),
                line: tok_line,
            });
            continue;
        }

        let op = if pos + 2 < n {
            match &bytes[pos..pos + 3] {
                b"**=" | b"//=" | b"<<=" | b">>=" | b"..." => {
                    pos += 3;
                    Some(String::from_utf8_lossy(&bytes[pos - 3..pos]).into_owned())
                }
                _ => None,
            }
        } else {
            None
        };
        let op = match op {
            Some(s) => s,
            None => {
                if pos + 1 < n {
                    match &bytes[pos..pos + 2] {
                        b"==" | b"!=" | b"<=" | b">=" | b"**" | b"//" | b"<<" | b">>" | b"->"
                        | b":=" | b"+=" | b"-=" | b"*=" | b"/=" | b"%=" | b"&=" | b"|=" | b"^="
                        | b"@=" => {
                            pos += 2;
                            String::from_utf8_lossy(&bytes[pos - 2..pos]).into_owned()
                        }
                        _ => {
                            pos += 1;
                            (b as char).to_string()
                        }
                    }
                } else {
                    pos += 1;
                    (b as char).to_string()
                }
            }
        };
        tokens.push(PyTok {
            kind: PyTokKind::Op(op),
            line: tok_line,
        });
    }

    if bracket_depth != 0 {
        return None;
    }

    if !matches!(tokens.last().map(|t| &t.kind), None | Some(PyTokKind::Newline)) {
        tokens.push(PyTok {
            kind: PyTokKind::Newline,
            line,
        });
    }
    while indent_stack.len() > 1 {
        indent_stack.pop();
        tokens.push(PyTok {
            kind: PyTokKind::Dedent,
            line,
        });
    }
    Some(tokens)
}

fn scan_py_string(bytes: &[u8], start: usize) -> Option<(usize, usize)> {
    let n = bytes.len();
    let quote = bytes[start];
    let triple = start + 2 < n && bytes[start + 1] == quote && bytes[start + 2] == quote;
    let mut pos = start + if triple { 3 } else { 1 };
    let mut added_lines = 0usize;
    while pos < n {
        let c = bytes[pos];
        if c == b'\\' {
            if pos + 1 < n {
                if bytes[pos + 1] == b'\n' {
                    added_lines += 1;
                } else if bytes[pos + 1] == b'\r' && pos + 2 < n && bytes[pos + 2] == b'\n' {
                    added_lines += 1;
                    pos += 3;
                    continue;
                }
                pos += 2;
                continue;
            }
            return None;
        }
        if c == b'\n' {
            if !triple {
                return None;
            }
            added_lines += 1;
            pos += 1;
            continue;
        }
        if c == quote {
            if triple {
                if pos + 2 < n && bytes[pos + 1] == quote && bytes[pos + 2] == quote {
                    return Some((pos + 3, added_lines));
                }
                pos += 1;
                continue;
            }
            return Some((pos + 1, added_lines));
        }
        pos += 1;
    }
    None
}

fn extract_py_fstring_exprs(raw_lit: &str, depth: usize) -> Vec<Vec<PyTok>> {
    if depth >= 8 || raw_lit.len() < 2 {
        return Vec::new();
    }
    let bytes = raw_lit.as_bytes();
    let quote = bytes[0];
    let triple = bytes.len() >= 6 && bytes[1] == quote && bytes[2] == quote;
    let delim = if triple { 3 } else { 1 };
    if raw_lit.len() < delim * 2 {
        return Vec::new();
    }
    let inner = &raw_lit[delim..raw_lit.len() - delim];
    let ib = inner.as_bytes();
    let n = ib.len();
    let mut exprs: Vec<Vec<PyTok>> = Vec::new();
    let mut i = 0usize;
    while i < n {
        if ib[i] == b'{' {
            if i + 1 < n && ib[i + 1] == b'{' {
                i += 2;
                continue;
            }
            let expr_start = i + 1;
            let mut cur = expr_start;
            let mut expr_end: Option<usize> = None;
            let mut brace_depth = 0usize;
            while cur < n {
                let c = ib[cur];
                if c == b'"' || c == b'\'' {
                    if let Some((next_p, _)) = scan_py_string(ib, cur) {
                        cur = next_p;
                        continue;
                    }
                    cur += 1;
                    continue;
                }
                if c == b'(' || c == b'[' || c == b'{' {
                    brace_depth += 1;
                    cur += 1;
                    continue;
                }
                if c == b')' || c == b']' {
                    brace_depth = brace_depth.saturating_sub(1);
                    cur += 1;
                    continue;
                }
                if c == b'}' {
                    if brace_depth == 0 {
                        if expr_end.is_none() {
                            expr_end = Some(cur);
                        }
                        cur += 1;
                        break;
                    }
                    brace_depth = brace_depth.saturating_sub(1);
                    cur += 1;
                    continue;
                }
                if brace_depth == 0
                    && expr_end.is_none()
                    && (c == b':' || (c == b'!' && cur + 1 < n && ib[cur + 1] != b'='))
                {
                    expr_end = Some(cur);
                }
                cur += 1;
            }
            if let Some(end_idx) = expr_end {
                let mut src = inner[expr_start..end_idx].trim();
                if let Some(stripped) = src.strip_suffix('=') {
                    if !src.ends_with("==")
                        && !src.ends_with("!=")
                        && !src.ends_with("<=")
                        && !src.ends_with(">=")
                        && !src.ends_with(":=")
                    {
                        src = stripped.trim();
                    }
                }
                if !src.is_empty() {
                    if let Some(toks) = tokenize_python_depth(src, depth + 1) {
                        let cleaned: Vec<PyTok> = toks
                            .into_iter()
                            .filter(|t| {
                                !matches!(
                                    t.kind,
                                    PyTokKind::Newline | PyTokKind::Indent | PyTokKind::Dedent
                                )
                            })
                            .collect();
                        if !cleaned.is_empty() {
                            exprs.push(cleaned);
                        }
                    }
                }
            }
            i = cur;
            continue;
        }
        if ib[i] == b'}' && i + 1 < n && ib[i + 1] == b'}' {
            i += 2;
            continue;
        }
        i += 1;
    }
    exprs
}

#[derive(Debug, Clone)]
struct PyParams {
    pos_args: Vec<String>,
    kwonly_args: Vec<String>,
    has_vararg: bool,
    has_kwarg: bool,
}

impl PyParams {
    fn param_count(&self, is_method: bool) -> usize {
        let mut pos_len = self.pos_args.len();
        if is_method && self.pos_args.first().map(String::as_str).is_some_and(|s| s == "self" || s == "cls") {
            pos_len = pos_len.saturating_sub(1);
        }
        pos_len + self.kwonly_args.len() + usize::from(self.has_vararg) + usize::from(self.has_kwarg)
    }

    fn wrapper_params(&self) -> Vec<String> {
        self.pos_args
            .iter()
            .chain(self.kwonly_args.iter())
            .filter(|a| a.as_str() != "self" && a.as_str() != "cls")
            .cloned()
            .collect()
    }
}

#[derive(Debug, Clone)]
struct PyMatchCase {
    is_wildcard: bool,
    guard: Vec<PyTok>,
    body: Vec<PyStmt>,
}

#[derive(Debug, Clone)]
enum PyStmt {
    Class {
        name: String,
        body: Vec<PyStmt>,
    },
    Func {
        name: String,
        decorators: Vec<String>,
        params: PyParams,
        line: usize,
        end_line: usize,
        body: Vec<PyStmt>,
    },
    If {
        test: Vec<PyTok>,
        body: Vec<PyStmt>,
        orelse: Vec<PyStmt>,
    },
    Loop {
        cond_or_iter: Vec<PyTok>,
        body: Vec<PyStmt>,
        orelse: Vec<PyStmt>,
    },
    Try {
        body: Vec<PyStmt>,
        handlers: Vec<Vec<PyStmt>>,
        orelse: Vec<PyStmt>,
        finalbody: Vec<PyStmt>,
    },
    Match {
        subject: Vec<PyTok>,
        cases: Vec<PyMatchCase>,
    },
    With {
        items_expr: Vec<PyTok>,
        body: Vec<PyStmt>,
    },
    Return {
        expr: Vec<PyTok>,
    },
    Raise {
        expr: Vec<PyTok>,
    },
    Pass,
    Docstring,
    Simple {
        expr: Vec<PyTok>,
    },
}

struct PyParser<'a> {
    toks: &'a [PyTok],
    pos: usize,
}

impl<'a> PyParser<'a> {
    fn new(toks: &'a [PyTok]) -> Self {
        Self { toks, pos: 0 }
    }

    fn peek(&self) -> Option<&'a PyTok> {
        self.toks.get(self.pos)
    }

    fn peek_n(&self, offset: usize) -> Option<&'a PyTok> {
        self.toks.get(self.pos + offset)
    }

    fn skip_newlines(&mut self) {
        while let Some(tok) = self.peek() {
            if matches!(tok.kind, PyTokKind::Newline) {
                self.pos += 1;
            } else {
                break;
            }
        }
    }

    fn find_line_end(&self, start: usize) -> usize {
        let mut i = start;
        while i < self.toks.len() {
            if matches!(
                self.toks[i].kind,
                PyTokKind::Newline | PyTokKind::Indent | PyTokKind::Dedent
            ) {
                break;
            }
            i += 1;
        }
        i
    }

    fn find_top_colon(&self, start: usize, end: usize) -> Option<usize> {
        let mut depth = 0usize;
        let mut i = start;
        while i < end {
            match self.toks[i].as_op() {
                Some("(" | "[" | "{") => depth += 1,
                Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
                Some(":") if depth == 0 => return Some(i),
                _ => {}
            }
            i += 1;
        }
        None
    }

    fn parse_block(&mut self) -> (Vec<PyStmt>, usize) {
        let mut stmts = Vec::new();
        let mut last_line = 0usize;
        let mut pending_decorators: Vec<String> = Vec::new();
        loop {
            self.skip_newlines();
            let Some(tok) = self.peek() else {
                break;
            };
            if matches!(tok.kind, PyTokKind::Dedent) {
                self.pos += 1;
                break;
            }
            if matches!(tok.kind, PyTokKind::Indent) {
                self.pos += 1;
                continue;
            }
            if tok.is_op("@") {
                let line_end = self.find_line_end(self.pos);
                if let Some(dname) = extract_py_decorator_name(&self.toks[self.pos + 1..line_end]) {
                    pending_decorators.push(dname);
                }
                if line_end > self.pos {
                    last_line = last_line.max(self.toks[line_end - 1].line);
                }
                self.pos = line_end;
                continue;
            }
            let decs = std::mem::take(&mut pending_decorators);
            let (mut parsed, stmt_end_line) = self.parse_stmt(decs);
            last_line = last_line.max(stmt_end_line);
            stmts.append(&mut parsed);
        }
        (stmts, last_line)
    }

    fn parse_suite(&mut self, after_colon: usize, line_end: usize) -> (Vec<PyStmt>, usize) {
        if after_colon < line_end {
            let inline = &self.toks[after_colon..line_end];
            let end_line = inline.last().map(|t| t.line).unwrap_or(0);
            self.pos = line_end;
            return (parse_py_simple_line(inline), end_line);
        }
        self.pos = line_end;
        self.skip_newlines();
        if matches!(self.peek().map(|t| &t.kind), Some(PyTokKind::Indent)) {
            self.pos += 1;
            return self.parse_block();
        }
        (Vec::new(), 0)
    }

    fn parse_stmt(&mut self, decorators: Vec<String>) -> (Vec<PyStmt>, usize) {
        let Some(tok) = self.peek() else {
            return (Vec::new(), 0);
        };
        let is_async = tok.is_ident("async");
        let kw_tok = if is_async {
            self.peek_n(1)
        } else {
            Some(tok)
        };
        if let Some(kw) = kw_tok {
            if kw.is_ident("def") {
                return self.parse_func(is_async, decorators);
            }
            if !is_async && kw.is_ident("class") {
                return self.parse_class();
            }
            if !is_async && kw.is_ident("if") {
                return self.parse_if();
            }
            if kw.is_ident("for") || (!is_async && kw.is_ident("while")) {
                return self.parse_loop(is_async);
            }
            if !is_async && kw.is_ident("try") {
                return self.parse_try();
            }
            if kw.is_ident("with") {
                return self.parse_with(is_async);
            }
            if !is_async && kw.is_ident("match") && self.looks_like_match_stmt() {
                return self.parse_match();
            }
        }
        let line_end = self.find_line_end(self.pos);
        let slice = &self.toks[self.pos..line_end];
        let end_line = slice.last().map(|t| t.line).unwrap_or(tok.line);
        self.pos = line_end;
        (parse_py_simple_line(slice), end_line)
    }

    fn looks_like_match_stmt(&self) -> bool {
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(self.pos + 1, line_end) else {
            return false;
        };
        if colon <= self.pos + 1 {
            return false;
        }
        // Check that after newline there is an Indent followed by `case`.
        let mut scan = line_end;
        while scan < self.toks.len() && matches!(self.toks[scan].kind, PyTokKind::Newline) {
            scan += 1;
        }
        if scan >= self.toks.len() || !matches!(self.toks[scan].kind, PyTokKind::Indent) {
            return false;
        }
        scan += 1;
        while scan < self.toks.len() && matches!(self.toks[scan].kind, PyTokKind::Newline) {
            scan += 1;
        }
        scan < self.toks.len() && self.toks[scan].is_ident("case")
    }

    fn parse_func(&mut self, is_async: bool, decorators: Vec<String>) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let kw_pos = if is_async { self.pos + 1 } else { self.pos };
        let line_end = self.find_line_end(self.pos);
        let Some(name) = self
            .toks
            .get(kw_pos + 1)
            .and_then(PyTok::as_ident)
            .map(str::to_string)
        else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let open_p = kw_pos + 2;
        let mut params = PyParams {
            pos_args: Vec::new(),
            kwonly_args: Vec::new(),
            has_vararg: false,
            has_kwarg: false,
        };
        let mut search_colon_from = open_p;
        if open_p < line_end && self.toks[open_p].is_op("(") {
            let mut depth = 0usize;
            let mut close_p = open_p;
            for idx in open_p..line_end {
                match self.toks[idx].as_op() {
                    Some("(") => depth += 1,
                    Some(")") => {
                        depth = depth.saturating_sub(1);
                        if depth == 0 {
                            close_p = idx;
                            break;
                        }
                    }
                    _ => {}
                }
            }
            if close_p > open_p {
                params = parse_py_params(&self.toks[open_p + 1..close_p]);
                search_colon_from = close_p + 1;
            }
        }
        let Some(colon) = self.find_top_colon(search_colon_from, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let header_end_line = self.toks[colon].line;
        let (body, body_end) = self.parse_suite(colon + 1, line_end);
        let end_line = body_end.max(header_end_line).max(start_line);
        (
            vec![PyStmt::Func {
                name,
                decorators,
                params,
                line: start_line,
                end_line,
                body,
            }],
            end_line,
        )
    }

    fn parse_class(&mut self) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let line_end = self.find_line_end(self.pos);
        let Some(name) = self
            .toks
            .get(self.pos + 1)
            .and_then(PyTok::as_ident)
            .map(str::to_string)
        else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let Some(colon) = self.find_top_colon(self.pos + 2, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let header_end = self.toks[colon].line;
        let (body, body_end) = self.parse_suite(colon + 1, line_end);
        let end_line = body_end.max(header_end).max(start_line);
        (vec![PyStmt::Class { name, body }], end_line)
    }

    fn parse_if(&mut self) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(self.pos + 1, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let test = self.toks[self.pos + 1..colon].to_vec();
        let (body, mut end_line) = self.parse_suite(colon + 1, line_end);
        end_line = end_line.max(start_line);
        let mut orelse = Vec::new();
        self.skip_newlines();
        if let Some(next) = self.peek() {
            if next.is_ident("elif") {
                let (elif_stmts, elif_end) = self.parse_if();
                end_line = end_line.max(elif_end);
                orelse = elif_stmts;
            } else if next.is_ident("else") {
                let e_line_end = self.find_line_end(self.pos);
                if let Some(e_colon) = self.find_top_colon(self.pos + 1, e_line_end) {
                    let (else_body, else_end) = self.parse_suite(e_colon + 1, e_line_end);
                    end_line = end_line.max(else_end);
                    orelse = else_body;
                } else {
                    self.pos = e_line_end;
                }
            }
        }
        (vec![PyStmt::If { test, body, orelse }], end_line)
    }

    fn parse_loop(&mut self, is_async: bool) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let kw_pos = if is_async { self.pos + 1 } else { self.pos };
        let is_for = self.toks[kw_pos].is_ident("for");
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(kw_pos + 1, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let header = &self.toks[kw_pos + 1..colon];
        let cond_or_iter = if is_for {
            let mut depth = 0usize;
            let mut in_idx = None;
            for (i, t) in header.iter().enumerate() {
                match t.as_op() {
                    Some("(" | "[" | "{") => depth += 1,
                    Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
                    _ if depth == 0 && t.is_ident("in") => {
                        in_idx = Some(i);
                        break;
                    }
                    _ => {}
                }
            }
            match in_idx {
                Some(idx) => header[idx + 1..].to_vec(),
                None => header.to_vec(),
            }
        } else {
            header.to_vec()
        };
        let (body, mut end_line) = self.parse_suite(colon + 1, line_end);
        end_line = end_line.max(start_line);
        let mut orelse = Vec::new();
        self.skip_newlines();
        if self.peek().is_some_and(|t| t.is_ident("else")) {
            let e_line_end = self.find_line_end(self.pos);
            if let Some(e_colon) = self.find_top_colon(self.pos + 1, e_line_end) {
                let (else_body, else_end) = self.parse_suite(e_colon + 1, e_line_end);
                end_line = end_line.max(else_end);
                orelse = else_body;
            } else {
                self.pos = e_line_end;
            }
        }
        (
            vec![PyStmt::Loop {
                cond_or_iter,
                body,
                orelse,
            }],
            end_line,
        )
    }

    fn parse_try(&mut self) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(self.pos + 1, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let (body, mut end_line) = self.parse_suite(colon + 1, line_end);
        end_line = end_line.max(start_line);
        let mut handlers = Vec::new();
        let mut orelse = Vec::new();
        let mut finalbody = Vec::new();
        loop {
            self.skip_newlines();
            let Some(next) = self.peek() else {
                break;
            };
            if next.is_ident("except") {
                let h_end = self.find_line_end(self.pos);
                if let Some(h_colon) = self.find_top_colon(self.pos + 1, h_end) {
                    let (h_body, he) = self.parse_suite(h_colon + 1, h_end);
                    end_line = end_line.max(he);
                    handlers.push(h_body);
                } else {
                    self.pos = h_end;
                }
            } else if next.is_ident("else") {
                let e_end = self.find_line_end(self.pos);
                if let Some(e_colon) = self.find_top_colon(self.pos + 1, e_end) {
                    let (e_body, ee) = self.parse_suite(e_colon + 1, e_end);
                    end_line = end_line.max(ee);
                    orelse = e_body;
                } else {
                    self.pos = e_end;
                }
            } else if next.is_ident("finally") {
                let f_end = self.find_line_end(self.pos);
                if let Some(f_colon) = self.find_top_colon(self.pos + 1, f_end) {
                    let (f_body, fe) = self.parse_suite(f_colon + 1, f_end);
                    end_line = end_line.max(fe);
                    finalbody = f_body;
                } else {
                    self.pos = f_end;
                }
            } else {
                break;
            }
        }
        (
            vec![PyStmt::Try {
                body,
                handlers,
                orelse,
                finalbody,
            }],
            end_line,
        )
    }

    fn parse_with(&mut self, is_async: bool) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let kw_pos = if is_async { self.pos + 1 } else { self.pos };
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(kw_pos + 1, line_end) else {
            self.pos = line_end;
            return (Vec::new(), start_line);
        };
        let items_expr = self.toks[kw_pos + 1..colon].to_vec();
        let (body, body_end) = self.parse_suite(colon + 1, line_end);
        let end_line = body_end.max(start_line);
        (vec![PyStmt::With { items_expr, body }], end_line)
    }

    fn parse_match(&mut self) -> (Vec<PyStmt>, usize) {
        let start_line = self.toks[self.pos].line;
        let line_end = self.find_line_end(self.pos);
        let Some(colon) = self.find_top_colon(self.pos + 1, line_end) else {
            self.pos = line_end.max(self.pos + 1);
            return (Vec::new(), start_line);
        };
        let subject = self.toks[self.pos + 1..colon].to_vec();
        self.pos = line_end;
        self.skip_newlines();
        let mut cases = Vec::new();
        let mut end_line = start_line;
        if matches!(self.peek().map(|t| &t.kind), Some(PyTokKind::Indent)) {
            self.pos += 1;
            loop {
                self.skip_newlines();
                let Some(tok) = self.peek() else {
                    break;
                };
                if matches!(tok.kind, PyTokKind::Dedent) {
                    self.pos += 1;
                    break;
                }
                if matches!(tok.kind, PyTokKind::Indent) {
                    self.pos += 1;
                    continue;
                }
                if tok.is_ident("case") {
                    let c_end = self.find_line_end(self.pos);
                    if let Some(c_colon) = self.find_top_colon(self.pos + 1, c_end) {
                        let header = &self.toks[self.pos + 1..c_colon];
                        let (pat_slice, guard_slice) = split_py_case_guard(header);
                        let is_wildcard = guard_slice.is_empty()
                            && pat_slice.len() == 1
                            && pat_slice[0].as_ident().is_some_and(|name| {
                                name != "True" && name != "False" && name != "None"
                            });
                        let (c_body, ce) = self.parse_suite(c_colon + 1, c_end);
                        end_line = end_line.max(ce);
                        cases.push(PyMatchCase {
                            is_wildcard,
                            guard: guard_slice.to_vec(),
                            body: c_body,
                        });
                        continue;
                    }
                }
                let skip_end = self.find_line_end(self.pos);
                self.pos = skip_end.max(self.pos + 1);
            }
        }
        (vec![PyStmt::Match { subject, cases }], end_line)
    }
}

fn split_py_case_guard(header: &[PyTok]) -> (&[PyTok], &[PyTok]) {
    let mut depth = 0usize;
    for (i, tok) in header.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && tok.is_ident("if") => {
                return (&header[..i], &header[i + 1..]);
            }
            _ => {}
        }
    }
    (header, &[])
}

fn extract_py_decorator_name(slice: &[PyTok]) -> Option<String> {
    let mut last_ident: Option<String> = None;
    for tok in slice {
        if tok.is_op("(") {
            break;
        }
        if let Some(name) = tok.as_ident() {
            last_ident = Some(name.to_string());
        } else if !tok.is_op(".") {
            break;
        }
    }
    last_ident
}

fn parse_py_params(inner: &[PyTok]) -> PyParams {
    let mut pos_args = Vec::new();
    let mut kwonly_args = Vec::new();
    let mut has_vararg = false;
    let mut has_kwarg = false;
    let mut after_star = false;

    let mut chunks: Vec<&[PyTok]> = Vec::new();
    let mut start = 0usize;
    let mut depth = 0usize;
    for (i, tok) in inner.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            Some(",") if depth == 0 => {
                chunks.push(&inner[start..i]);
                start = i + 1;
            }
            _ => {}
        }
    }
    if start < inner.len() {
        chunks.push(&inner[start..]);
    }

    for chunk in chunks {
        if chunk.is_empty() {
            continue;
        }
        if chunk.len() == 1 && chunk[0].is_op("/") {
            continue;
        }
        if chunk.len() == 1 && chunk[0].is_op("*") {
            after_star = true;
            continue;
        }
        if chunk[0].is_op("**") {
            has_kwarg = true;
            continue;
        }
        if chunk[0].is_op("*") {
            has_vararg = true;
            after_star = true;
            continue;
        }
        if let Some(name) = chunk[0].as_ident() {
            if after_star {
                kwonly_args.push(name.to_string());
            } else {
                pos_args.push(name.to_string());
            }
        }
    }

    PyParams {
        pos_args,
        kwonly_args,
        has_vararg,
        has_kwarg,
    }
}

fn parse_py_simple_line(slice: &[PyTok]) -> Vec<PyStmt> {
    let mut out = Vec::new();
    let mut start = 0usize;
    let mut depth = 0usize;
    for (i, tok) in slice.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            Some(";") if depth == 0 => {
                if let Some(stmt) = parse_py_one_simple(&slice[start..i]) {
                    out.push(stmt);
                }
                start = i + 1;
            }
            _ => {}
        }
    }
    if start < slice.len() {
        if let Some(stmt) = parse_py_one_simple(&slice[start..]) {
            out.push(stmt);
        }
    }
    out
}

fn parse_py_one_simple(slice: &[PyTok]) -> Option<PyStmt> {
    if slice.is_empty() {
        return None;
    }
    if slice.len() == 1 && slice[0].is_ident("pass") {
        return Some(PyStmt::Pass);
    }
    if slice.len() == 1 && matches!(slice[0].kind, PyTokKind::StringLit) {
        return Some(PyStmt::Docstring);
    }
    if slice[0].is_ident("return") {
        return Some(PyStmt::Return {
            expr: slice[1..].to_vec(),
        });
    }
    if slice[0].is_ident("raise") {
        return Some(PyStmt::Raise {
            expr: slice[1..].to_vec(),
        });
    }
    Some(PyStmt::Simple {
        expr: slice.to_vec(),
    })
}

fn find_matching_py_close(toks: &[PyTok], open_idx: usize) -> Option<usize> {
    let open = toks.get(open_idx)?.as_op()?;
    let close = match open {
        "(" => ")",
        "[" => "]",
        "{" => "}",
        _ => return None,
    };
    let mut depth = 0usize;
    for (i, tok) in toks.iter().enumerate().skip(open_idx) {
        if tok.is_op(open) {
            depth += 1;
        } else if tok.is_op(close) {
            depth = depth.saturating_sub(1);
            if depth == 0 {
                return Some(i);
            }
        }
    }
    None
}

fn unwrap_outer_parens(mut slice: &[PyTok]) -> &[PyTok] {
    while slice.len() >= 2 && slice[0].is_op("(") {
        if find_matching_py_close(slice, 0) == Some(slice.len() - 1) {
            let inner = &slice[1..slice.len() - 1];
            // Do not unwrap tuple or generator expression
            let mut depth = 0usize;
            let mut is_tuple_or_gen = false;
            for tok in inner {
                match tok.as_op() {
                    Some("(" | "[" | "{") => depth += 1,
                    Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
                    Some(",") if depth == 0 => {
                        is_tuple_or_gen = true;
                        break;
                    }
                    _ if depth == 0 && tok.is_ident("for") => {
                        is_tuple_or_gen = true;
                        break;
                    }
                    _ => {}
                }
            }
            if is_tuple_or_gen {
                break;
            }
            slice = inner;
        } else {
            break;
        }
    }
    slice
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum PyBoolOp {
    And,
    Or,
}

fn split_top_level_keyword<'a>(toks: &'a [PyTok], kw: &str) -> Vec<&'a [PyTok]> {
    let mut parts = Vec::new();
    let mut start = 0usize;
    let mut depth = 0usize;
    let mut i = 0usize;
    while i < toks.len() {
        let tok = &toks[i];
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && tok.is_ident("lambda") => {
                // Lambda runs until end of this slice (at depth 0)
                break;
            }
            _ if depth == 0 && tok.is_ident(kw) => {
                parts.push(&toks[start..i]);
                start = i + 1;
            }
            _ => {}
        }
        i += 1;
    }
    parts.push(&toks[start..]);
    parts
}

fn find_top_ternary(toks: &[PyTok]) -> Option<(usize, usize)> {
    let mut depth = 0usize;
    let mut if_pos: Option<usize> = None;
    let mut nested_if = 0usize;
    for (i, tok) in toks.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && tok.is_ident("lambda") => break,
            _ if depth == 0 && tok.is_ident("for") => return None,
            _ if depth == 0 && tok.is_ident("if") => {
                if if_pos.is_none() {
                    if_pos = Some(i);
                } else {
                    nested_if += 1;
                }
            }
            _ if depth == 0 && tok.is_ident("else") => {
                if let Some(ip) = if_pos {
                    if nested_if == 0 {
                        return Some((ip, i));
                    }
                    nested_if = nested_if.saturating_sub(1);
                }
            }
            _ => {}
        }
    }
    None
}

fn py_bool_stats(expr: &[PyTok], parent_op: Option<PyBoolOp>) -> (usize, usize) {
    let slice = unwrap_outer_parens(expr);
    if slice.is_empty() || slice[0].is_ident("lambda") {
        return (0, 0);
    }

    // Split on top-level `if ... else ...` first so ternary branches don't merge boolean runs
    if let Some((if_idx, else_idx)) = find_top_ternary(slice) {
        let (r1, d1) = py_bool_stats(&slice[..if_idx], None);
        let (r2, d2) = py_bool_stats(&slice[if_idx + 1..else_idx], None);
        let (r3, d3) = py_bool_stats(&slice[else_idx + 1..], None);
        return (r1 + r2 + r3, d1 + d2 + d3);
    }

    // Check top-level `or` (lower precedence than `and`)
    let or_parts = split_top_level_keyword(slice, "or");
    if or_parts.len() > 1 {
        let mut runs = usize::from(parent_op != Some(PyBoolOp::Or));
        let mut decisions = or_parts.len() - 1;
        for part in or_parts {
            let (r, d) = py_bool_stats(part, Some(PyBoolOp::Or));
            runs += r;
            decisions += d;
        }
        return (runs, decisions);
    }

    // Check top-level `and`
    let and_parts = split_top_level_keyword(slice, "and");
    if and_parts.len() > 1 {
        let mut runs = usize::from(parent_op != Some(PyBoolOp::And));
        let mut decisions = and_parts.len() - 1;
        for part in and_parts {
            let (r, d) = py_bool_stats(part, Some(PyBoolOp::And));
            runs += r;
            decisions += d;
        }
        return (runs, decisions);
    }

    // Recurse into bracketed groups and comma-separated sub-expressions (skipping lambda bodies)
    let mut runs = 0usize;
    let mut decisions = 0usize;
    let mut i = 0usize;
    while i < slice.len() {
        if slice[i].is_ident("lambda") {
            break;
        }
        if let PyTokKind::FString(exprs) = &slice[i].kind {
            for sub in exprs {
                let (r, d) = py_bool_stats(sub, None);
                runs += r;
                decisions += d;
            }
            i += 1;
            continue;
        }
        if matches!(slice[i].as_op(), Some("(" | "[" | "{")) {
            if let Some(close) = find_matching_py_close(slice, i) {
                let inner = &slice[i + 1..close];
                for part in split_py_top_commas(inner) {
                    let (r, d) = py_bool_stats(part, None);
                    runs += r;
                    decisions += d;
                }
                i = close + 1;
                continue;
            }
        }
        i += 1;
    }
    (runs, decisions)
}

fn split_py_top_commas(slice: &[PyTok]) -> Vec<&[PyTok]> {
    let mut parts = Vec::new();
    let mut start = 0usize;
    let mut depth = 0usize;
    for (i, tok) in slice.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            Some(",") if depth == 0 => {
                parts.push(&slice[start..i]);
                start = i + 1;
            }
            _ => {}
        }
    }
    if start < slice.len() {
        parts.push(&slice[start..]);
    }
    parts
}

fn find_first_top_for(slice: &[PyTok]) -> Option<usize> {
    let mut depth = 0usize;
    for (i, tok) in slice.iter().enumerate() {
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && tok.is_ident("lambda") => return None,
            _ if depth == 0 && tok.is_ident("for") => return Some(i),
            _ if depth == 0 && tok.is_ident("async") => {
                if slice.get(i + 1).is_some_and(|t| t.is_ident("for")) {
                    return Some(i);
                }
            }
            _ => {}
        }
    }
    None
}

struct PyComprehension<'a> {
    elem: &'a [PyTok],
    generators: Vec<(&'a [PyTok], Vec<&'a [PyTok]>)>,
}

fn parse_py_comprehension<'a>(inner: &'a [PyTok]) -> Option<PyComprehension<'a>> {
    let first_for = find_first_top_for(inner)?;
    let elem = &inner[..first_for];
    let mut generators: Vec<(&'a [PyTok], Vec<&'a [PyTok]>)> = Vec::new();
    let mut pos = first_for;
    let n = inner.len();
    while pos < n {
        if inner[pos].is_ident("async") && pos + 1 < n && inner[pos + 1].is_ident("for") {
            pos += 2;
        } else if inner[pos].is_ident("for") {
            pos += 1;
        } else {
            break;
        }
        // Skip target up to `in` at depth 0
        let mut depth = 0usize;
        while pos < n {
            match inner[pos].as_op() {
                Some("(" | "[" | "{") => depth += 1,
                Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
                _ if depth == 0 && inner[pos].is_ident("in") => {
                    pos += 1;
                    break;
                }
                _ => {}
            }
            pos += 1;
        }
        let iter_start = pos;
        let iter_end = find_comp_clause_end(inner, pos);
        let iter_expr = &inner[iter_start..iter_end];
        pos = iter_end;

        let mut ifs: Vec<&'a [PyTok]> = Vec::new();
        while pos < n && inner[pos].is_ident("if") {
            pos += 1;
            let f_start = pos;
            let f_end = find_comp_clause_end(inner, pos);
            ifs.push(&inner[f_start..f_end]);
            pos = f_end;
        }
        generators.push((iter_expr, ifs));
    }
    Some(PyComprehension { elem, generators })
}

fn find_comp_clause_end(inner: &[PyTok], start: usize) -> usize {
    let mut depth = 0usize;
    let mut i = start;
    while i < inner.len() {
        match inner[i].as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && inner[i].is_ident("for") => return i,
            _ if depth == 0
                && inner[i].is_ident("async")
                && inner.get(i + 1).is_some_and(|t| t.is_ident("for")) =>
            {
                return i;
            }
            _ if depth == 0 && inner[i].is_ident("if") => {
                // Distinguish comprehension filter `if` vs ternary `if ... else ...`:
                // if there is a top-level `else` before the next `for` or end, it's ternary.
                if !has_top_else_before_for(inner, i + 1) {
                    return i;
                }
            }
            _ => {}
        }
        i += 1;
    }
    inner.len()
}

fn has_top_else_before_for(inner: &[PyTok], start: usize) -> bool {
    let mut depth = 0usize;
    for (offset, tok) in inner[start..].iter().enumerate() {
        let idx = start + offset;
        match tok.as_op() {
            Some("(" | "[" | "{") => depth += 1,
            Some(")" | "]" | "}") => depth = depth.saturating_sub(1),
            _ if depth == 0 && tok.is_ident("else") => return true,
            _ if depth == 0 && tok.is_ident("for") => return false,
            _ if depth == 0
                && tok.is_ident("async")
                && inner.get(idx + 1).is_some_and(|t| t.is_ident("for")) =>
            {
                return false;
            }
            _ => {}
        }
    }
    false
}

struct PyFunctionAnalyzer {
    cognitive: usize,
    cyclomatic: usize,
    max_nesting: usize,
    explicit_exits: usize,
    callees: HashSet<String>,
}

impl PyFunctionAnalyzer {
    fn new() -> Self {
        Self {
            cognitive: 0,
            cyclomatic: 1,
            max_nesting: 0,
            explicit_exits: 0,
            callees: HashSet::new(),
        }
    }

    fn measure(mut self, body: &[PyStmt]) -> (usize, usize, usize, u128, usize, usize) {
        let npath = self.walk_block(body, 0);
        let implicit_exit = usize::from(!matches!(
            body.last(),
            Some(PyStmt::Return { .. } | PyStmt::Raise { .. })
        ));
        let exits = self.explicit_exits + implicit_exit;
        (
            self.cognitive,
            self.cyclomatic,
            self.max_nesting,
            npath,
            exits,
            self.callees.len(),
        )
    }

    fn record_depth(&mut self, depth: usize) {
        if depth > self.max_nesting {
            self.max_nesting = depth;
        }
    }

    fn walk_block(&mut self, stmts: &[PyStmt], depth: usize) -> u128 {
        let mut paths = 1u128;
        for stmt in stmts {
            let sp = self.walk_stmt(stmt, depth);
            paths = npath_mul(paths, sp);
        }
        paths
    }

    fn walk_expr(&mut self, expr: &[PyTok], depth: usize) -> u128 {
        if expr.is_empty() {
            return 0;
        }
        let (runs, decisions) = py_bool_stats(expr, None);
        self.cognitive += runs;
        self.cyclomatic += decisions;
        self.scan_expr_nodes(expr, depth);
        decisions as u128
    }

    fn scan_expr_nodes(&mut self, expr: &[PyTok], depth: usize) {
        let slice = unwrap_outer_parens(expr);
        if slice.is_empty() {
            return;
        }

        // Check lambda at top level
        if slice[0].is_ident("lambda") {
            let mut l_depth = 0usize;
            for (i, tok) in slice.iter().enumerate().skip(1) {
                match tok.as_op() {
                    Some("(" | "[" | "{") => l_depth += 1,
                    Some(")" | "]" | "}") => l_depth = l_depth.saturating_sub(1),
                    Some(":") if l_depth == 0 => {
                        self.record_depth(depth + 1);
                        self.scan_expr_nodes(&slice[i + 1..], depth + 1);
                        return;
                    }
                    _ => {}
                }
            }
            return;
        }

        // Check ternary `a if cond else b` at top level
        if let Some((if_idx, else_idx)) = find_top_ternary(slice) {
            self.cognitive += 1 + depth;
            self.cyclomatic += 1;
            self.record_depth(depth + 1);
            self.scan_expr_nodes(&slice[..if_idx], depth + 1);
            self.scan_expr_nodes(&slice[if_idx + 1..else_idx], depth + 1);
            self.scan_expr_nodes(&slice[else_idx + 1..], depth + 1);
            return;
        }

        // Scan linear tokens for nested lambdas, calls, and bracket groups/comprehensions
        let mut i = 0usize;
        while i < slice.len() {
            if slice[i].is_ident("lambda") {
                self.scan_expr_nodes(&slice[i..], depth);
                return;
            }
            if let PyTokKind::FString(exprs) = &slice[i].kind {
                for sub in exprs {
                    self.scan_expr_nodes(sub, depth);
                }
                i += 1;
                continue;
            }
            if let Some(op) = slice[i].as_op() {
                if op == "(" || op == "[" || op == "{" {
                    if op == "(" && i > 0 {
                        if let Some(callee) = slice[i - 1].as_ident() {
                            let is_attr = i >= 2 && slice[i - 2].is_op(".");
                            if is_attr || !PY_NON_CALL_KEYWORDS.contains(&callee) {
                                self.callees.insert(callee.to_string());
                            }
                        }
                    }
                    if let Some(close) = find_matching_py_close(slice, i) {
                        let inner = &slice[i + 1..close];
                        if let Some(comp) = parse_py_comprehension(inner) {
                            let mut comp_depth = depth;
                            for (idx, (iter_expr, ifs)) in comp.generators.iter().enumerate() {
                                if idx > 0 {
                                    self.cognitive += 1 + comp_depth;
                                    self.cyclomatic += 1;
                                    comp_depth += 1;
                                    self.record_depth(comp_depth);
                                }
                                self.scan_expr_nodes(iter_expr, comp_depth);
                                for flt in ifs {
                                    if idx > 0 {
                                        self.cognitive += 1 + comp_depth;
                                        self.cyclomatic += 1;
                                    }
                                    self.scan_expr_nodes(flt, comp_depth);
                                }
                            }
                            self.scan_expr_nodes(comp.elem, comp_depth);
                        } else {
                            for part in split_py_top_commas(inner) {
                                self.scan_expr_nodes(part, depth);
                            }
                        }
                        i = close + 1;
                        continue;
                    }
                }
            }
            i += 1;
        }
    }

    fn walk_stmt(&mut self, stmt: &PyStmt, depth: usize) -> u128 {
        match stmt {
            PyStmt::If { test, body, orelse } => self.walk_if(test, body, orelse, depth, false),
            PyStmt::Loop {
                cond_or_iter,
                body,
                orelse,
            } => {
                self.cognitive += 1 + depth;
                self.cyclomatic += 1;
                self.record_depth(depth + 1);
                let cond_extra = self.walk_expr(cond_or_iter, depth);
                let body_paths = self.walk_block(body, depth + 1);
                let else_paths = if !orelse.is_empty() {
                    self.cognitive += 1;
                    self.walk_block(orelse, depth + 1)
                } else {
                    0
                };
                npath_add(npath_add(npath_add(body_paths, 1), cond_extra), else_paths)
            }
            PyStmt::Try {
                body,
                handlers,
                orelse,
                finalbody,
            } => {
                let body_paths = self.walk_block(body, depth);
                let mut handler_paths = 0u128;
                for h in handlers {
                    self.cognitive += 1 + depth;
                    self.cyclomatic += 1;
                    self.record_depth(depth + 1);
                    let hp = self.walk_block(h, depth + 1);
                    handler_paths = npath_add(handler_paths, hp);
                }
                let else_paths = if orelse.is_empty() {
                    1
                } else {
                    self.walk_block(orelse, depth)
                };
                let final_paths = if finalbody.is_empty() {
                    1
                } else {
                    self.walk_block(finalbody, depth)
                };
                npath_mul(
                    npath_add(npath_mul(body_paths, else_paths), handler_paths),
                    final_paths,
                )
            }
            PyStmt::Match { subject, cases } => {
                self.cognitive += 1 + depth;
                self.record_depth(depth + 1);
                self.walk_expr(subject, depth);
                self.cyclomatic += cases.len().saturating_sub(1);
                let mut has_wildcard = false;
                let mut case_paths = 0u128;
                for c in cases {
                    if c.is_wildcard {
                        has_wildcard = true;
                    }
                    let guard_extra = if !c.guard.is_empty() {
                        self.cyclomatic += 1;
                        self.walk_expr(&c.guard, depth + 1)
                    } else {
                        0
                    };
                    let cp = self.walk_block(&c.body, depth + 1);
                    case_paths = npath_add(case_paths, npath_add(cp, guard_extra));
                }
                npath_add(case_paths, if has_wildcard { 0 } else { 1 })
            }
            PyStmt::With { items_expr, body } => {
                self.walk_expr(items_expr, depth);
                self.walk_block(body, depth)
            }
            PyStmt::Return { expr } | PyStmt::Raise { expr } => {
                self.explicit_exits += 1;
                self.walk_expr(expr, depth);
                1
            }
            PyStmt::Func { .. } | PyStmt::Class { .. } | PyStmt::Pass | PyStmt::Docstring => 1,
            PyStmt::Simple { expr } => {
                self.walk_expr(expr, depth);
                1
            }
        }
    }

    fn walk_if(
        &mut self,
        test: &[PyTok],
        body: &[PyStmt],
        orelse: &[PyStmt],
        depth: usize,
        is_elif: bool,
    ) -> u128 {
        self.cognitive += if is_elif { 1 } else { 1 + depth };
        self.cyclomatic += 1;
        self.record_depth(depth + 1);
        let cond_extra = self.walk_expr(test, depth);
        let body_paths = self.walk_block(body, depth + 1);
        if orelse.is_empty() {
            return npath_add(npath_add(body_paths, 1), cond_extra);
        }
        if orelse.len() == 1 {
            if let PyStmt::If {
                test: e_test,
                body: e_body,
                orelse: e_orelse,
            } = &orelse[0]
            {
                let else_paths = self.walk_if(e_test, e_body, e_orelse, depth, true);
                return npath_add(npath_add(body_paths, else_paths), cond_extra);
            }
        }
        self.cognitive += 1;
        let else_paths = self.walk_block(orelse, depth + 1);
        npath_add(npath_add(body_paths, else_paths), cond_extra)
    }
}

fn py_is_exempt_wrapper_fn(name: &str, decorators: &[String]) -> bool {
    if name.starts_with("__") && name.ends_with("__") {
        return true;
    }
    decorators
        .iter()
        .any(|d| matches!(d.as_str(), "abstractmethod" | "overload" | "property"))
}

fn py_is_trivial_wrapper(
    name: &str,
    decorators: &[String],
    params: &PyParams,
    body: &[PyStmt],
) -> bool {
    if py_is_exempt_wrapper_fn(name, decorators) {
        return false;
    }
    let mut slice = body;
    if matches!(slice.first(), Some(PyStmt::Docstring)) {
        slice = &slice[1..];
    }
    let stmts: Vec<&PyStmt> = slice
        .iter()
        .filter(|s| !matches!(s, PyStmt::Pass))
        .collect();
    if stmts.len() != 1 {
        return false;
    }
    let expr = match stmts[0] {
        PyStmt::Return { expr } | PyStmt::Simple { expr } => expr,
        _ => return false,
    };
    if expr.len() < 3 || !expr.last().is_some_and(|t| t.is_op(")")) {
        return false;
    }
    // Must be `<ident (. ident)*> ( <args> )` with zero extra calls or operators
    let Some(open_p) = expr.iter().position(|t| t.is_op("(")) else {
        return false;
    };
    if find_matching_py_close(expr, open_p) != Some(expr.len() - 1) {
        return false;
    }
    let head = &expr[..open_p];
    if head.is_empty() {
        return false;
    }
    let mut callee_name = "";
    for (idx, tok) in head.iter().enumerate() {
        if idx % 2 == 0 {
            let Some(ident) = tok.as_ident() else {
                return false;
            };
            if PY_NON_CALL_KEYWORDS.contains(&ident) {
                return false;
            }
            callee_name = ident;
        } else if !tok.is_op(".") {
            return false;
        }
    }
    if head.len() % 2 == 0
        || callee_name.is_empty()
        || BUILTIN_WRAPPER_CALLEES.contains(&callee_name)
    {
        return false;
    }

    let fn_params = params.wrapper_params();
    if fn_params.is_empty() {
        return false;
    }
    let param_set: HashSet<&str> = fn_params.iter().map(String::as_str).collect();
    let inner = &expr[open_p + 1..expr.len() - 1];
    if inner.is_empty() {
        return false;
    }
    let mut call_args: Vec<&str> = Vec::new();
    for chunk in split_py_top_commas(inner) {
        if chunk.is_empty() {
            continue;
        }
        if chunk.len() == 1 {
            let Some(ident) = chunk[0].as_ident() else {
                return false;
            };
            call_args.push(ident);
        } else if chunk.len() == 3 && chunk[1].is_op("=") {
            if chunk[0].as_ident().is_none() {
                return false;
            }
            let Some(val_ident) = chunk[2].as_ident() else {
                return false;
            };
            call_args.push(val_ident);
        } else {
            return false;
        }
    }
    if call_args.len() != fn_params.len() {
        return false;
    }
    call_args.iter().all(|a| param_set.contains(a))
}

pub fn analyze_python(rel: &str, text: &str) -> Vec<FunctionMetrics> {
    let Some(toks) = tokenize_python(text) else {
        return Vec::new();
    };
    let mut parser = PyParser::new(&toks);
    let (body, _) = parser.parse_block();
    let raw_lines: Vec<&str> = text.lines().collect();
    let mut results = Vec::new();

    fn visit(
        stmts: &[PyStmt],
        prefix: &str,
        in_class: bool,
        rel: &str,
        raw_lines: &[&str],
        results: &mut Vec<FunctionMetrics>,
    ) {
        for stmt in stmts {
            match stmt {
                PyStmt::Class { name, body } => {
                    let cls_prefix = if prefix.is_empty() {
                        name.clone()
                    } else {
                        format!("{prefix}.{name}")
                    };
                    visit(body, &cls_prefix, true, rel, raw_lines, results);
                }
                PyStmt::Func {
                    name,
                    decorators,
                    params,
                    line,
                    end_line,
                    body,
                } => {
                    let qname = if prefix.is_empty() {
                        name.clone()
                    } else {
                        format!("{prefix}.{name}")
                    };
                    let analyzer = PyFunctionAnalyzer::new();
                    let (cog, cyc, nest, npath_raw, exits, fan_out) = analyzer.measure(body);
                    let npath = npath_raw.max(1).min(NPATH_TEXT_CAP);
                    let sloc = count_code_lines(raw_lines, *line, *end_line, ".py");
                    let trivial = py_is_trivial_wrapper(name, decorators, params, body);
                    results.push(FunctionMetrics {
                        name: qname.clone(),
                        file: rel.to_string(),
                        line: *line,
                        end_line: *end_line,
                        cognitive: cog,
                        cyclomatic: cyc,
                        nesting: nest,
                        npath: npath as u64,
                        npath_str: (npath > NPATH_SAFE_JS_MAX).then(|| npath.to_string()),
                        exits: exits.max(1),
                        lines: sloc.max(1),
                        params: params.param_count(in_class),
                        fan_out,
                        trivial_wrapper: trivial,
                    });
                    visit(body, &qname, false, rel, raw_lines, results);
                }
                PyStmt::If { body, orelse, .. } => {
                    visit(body, prefix, in_class, rel, raw_lines, results);
                    visit(orelse, prefix, in_class, rel, raw_lines, results);
                }
                PyStmt::Loop { body, orelse, .. } => {
                    visit(body, prefix, in_class, rel, raw_lines, results);
                    visit(orelse, prefix, in_class, rel, raw_lines, results);
                }
                PyStmt::Try {
                    body,
                    handlers,
                    orelse,
                    finalbody,
                } => {
                    visit(body, prefix, in_class, rel, raw_lines, results);
                    for h in handlers {
                        visit(h, prefix, in_class, rel, raw_lines, results);
                    }
                    visit(orelse, prefix, in_class, rel, raw_lines, results);
                    visit(finalbody, prefix, in_class, rel, raw_lines, results);
                }
                PyStmt::With { body, .. } => {
                    visit(body, prefix, in_class, rel, raw_lines, results);
                }
                PyStmt::Match { cases, .. } => {
                    for c in cases {
                        visit(&c.body, prefix, in_class, rel, raw_lines, results);
                    }
                }
                _ => {}
            }
        }
    }

    visit(&body, "", false, rel, &raw_lines, &mut results);
    results
}

// ---------------------------------------------------------------------------
// Brace-delimited Language Analyzer (TS/JS/Rust/Go/BAML/Java/C/C++/C#/etc.)
// ---------------------------------------------------------------------------

fn skip_rust_nested_comment(bytes: &[u8], start: usize) -> (usize, usize) {
    let n = bytes.len();
    let mut depth = 1usize;
    let mut pos = start + 2;
    let mut added_lines = 0usize;
    while pos < n && depth > 0 {
        if bytes[pos] == b'\n' {
            added_lines += 1;
            pos += 1;
            continue;
        }
        if pos + 1 < n && bytes[pos] == b'/' && bytes[pos + 1] == b'*' {
            depth += 1;
            pos += 2;
            continue;
        }
        if pos + 1 < n && bytes[pos] == b'*' && bytes[pos + 1] == b'/' {
            depth -= 1;
            pos += 2;
            continue;
        }
        pos += 1;
    }
    (pos, added_lines)
}

fn skip_js_regex_literal(bytes: &[u8], start: usize) -> Option<usize> {
    let n = bytes.len();
    let mut pos = start + 1;
    let mut in_class = false;
    while pos < n {
        let ch = bytes[pos];
        if ch == b'\n' || ch == b'\r' {
            return None;
        }
        if ch == b'\\' {
            if pos + 1 >= n || bytes[pos + 1] == b'\n' || bytes[pos + 1] == b'\r' {
                return None;
            }
            pos += 2;
            continue;
        }
        if ch == b'[' {
            in_class = true;
        } else if ch == b']' {
            in_class = false;
        } else if ch == b'/' && !in_class {
            let mut end = pos + 1;
            while end < n && bytes[end].is_ascii_alphabetic() {
                end += 1;
            }
            return Some(end);
        }
        pos += 1;
    }
    None
}

fn try_scan_rust_raw_string(bytes: &[u8], start: usize) -> Option<(usize, usize)> {
    let n = bytes.len();
    if start >= n || bytes[start] != b'r' {
        return None;
    }
    let mut pos = start + 1;
    let mut hashes = 0usize;
    while pos < n && bytes[pos] == b'#' {
        hashes += 1;
        pos += 1;
    }
    if hashes == 0 || pos >= n || bytes[pos] != b'"' {
        return None;
    }
    pos += 1;
    let mut added_lines = 0usize;
    while pos < n {
        if bytes[pos] == b'\n' {
            added_lines += 1;
            pos += 1;
            continue;
        }
        if bytes[pos] == b'"' {
            let mut matched = 0usize;
            while matched < hashes && pos + 1 + matched < n && bytes[pos + 1 + matched] == b'#' {
                matched += 1;
            }
            if matched == hashes {
                return Some((pos + 1 + hashes, added_lines));
            }
        }
        pos += 1;
    }
    Some((n, added_lines))
}

fn try_scan_rust_char_literal(bytes: &[u8], start: usize) -> Option<usize> {
    let n = bytes.len();
    if start + 2 >= n || bytes[start] != b'\'' {
        return None;
    }
    let next = bytes[start + 1];
    if next == b'\n' || next == b'\r' || next == b'\'' {
        return None;
    }
    if next == b'\\' {
        let mut p = start + 2;
        while p < n && p < start + 14 {
            if bytes[p] == b'\n' || bytes[p] == b'\r' {
                return None;
            }
            if bytes[p] == b'\'' && p > start + 2 {
                return Some(p + 1);
            }
            p += 1;
        }
        return None;
    }
    // UTF-8 single character followed by closing `'`
    let rest = std::str::from_utf8(&bytes[start + 1..]).ok()?;
    let ch = rest.chars().next()?;
    let after = start + 1 + ch.len_utf8();
    if after < n && bytes[after] == b'\'' {
        Some(after + 1)
    } else {
        None
    }
}

fn track_bracket(
    val: &str,
    idx: usize,
    stack: &mut Vec<usize>,
    closes: &mut HashMap<usize, usize>,
    tokens: &[String],
) {
    match val {
        "{" | "(" | "[" => stack.push(idx),
        "}" | ")" | "]" => {
            let expected = match val {
                "}" => "{",
                ")" => "(",
                "]" => "[",
                _ => return,
            };
            if let Some(&top) = stack.last() {
                if tokens.get(top).map(String::as_str) == Some(expected) {
                    stack.pop();
                    closes.insert(top, idx);
                }
            }
        }
        _ => {}
    }
}

fn tokenize_brace(text: &str, ext: &str) -> (Vec<String>, Vec<usize>, HashMap<usize, usize>) {
    let bytes = text.as_bytes();
    let n = bytes.len();
    let mut tokens: Vec<String> = Vec::new();
    let mut lines: Vec<usize> = Vec::new();
    let mut closes: HashMap<usize, usize> = HashMap::new();
    let mut stack: Vec<usize> = Vec::new();
    let mut line = 1usize;
    let mut pos = 0usize;

    while pos < n {
        let b = bytes[pos];
        if b == b'\n' {
            line += 1;
            pos += 1;
            continue;
        }
        if b.is_ascii_whitespace() {
            pos += 1;
            continue;
        }

        // Line comment `//...`
        if b == b'/' && pos + 1 < n && bytes[pos + 1] == b'/' {
            pos += 2;
            while pos < n && bytes[pos] != b'\n' {
                pos += 1;
            }
            continue;
        }

        // Block comment `/* ... */` (nested in Rust)
        if b == b'/' && pos + 1 < n && bytes[pos + 1] == b'*' {
            if ext == ".rs" {
                let (next_pos, added) = skip_rust_nested_comment(bytes, pos);
                pos = next_pos;
                line += added;
            } else {
                pos += 2;
                while pos < n {
                    if bytes[pos] == b'\n' {
                        line += 1;
                        pos += 1;
                        continue;
                    }
                    if pos + 1 < n && bytes[pos] == b'*' && bytes[pos + 1] == b'/' {
                        pos += 2;
                        break;
                    }
                    pos += 1;
                }
            }
            continue;
        }

        // Rust raw strings `r#"..."#`
        if b == b'r' {
            if let Some((next_pos, added)) = try_scan_rust_raw_string(bytes, pos) {
                let tok_line = line;
                pos = next_pos;
                line += added;
                tokens.push("<lit>".to_string());
                lines.push(tok_line);
                continue;
            }
        }

        // Double-quoted string literal
        if b == b'"' {
            let tok_line = line;
            pos += 1;
            while pos < n {
                if bytes[pos] == b'\\' {
                    if pos + 1 < n {
                        if bytes[pos + 1] == b'\n' {
                            line += 1;
                        }
                        pos += 2;
                        continue;
                    }
                    pos += 1;
                    break;
                }
                if bytes[pos] == b'\n' {
                    line += 1;
                }
                if bytes[pos] == b'"' {
                    pos += 1;
                    break;
                }
                pos += 1;
            }
            tokens.push("<lit>".to_string());
            lines.push(tok_line);
            continue;
        }

        // Single-quoted literal (in Rust, distinguish char literals from `'lifetime`)
        if b == b'\'' {
            if ext == ".rs" {
                if let Some(next_pos) = try_scan_rust_char_literal(bytes, pos) {
                    tokens.push("<lit>".to_string());
                    lines.push(line);
                    pos = next_pos;
                    continue;
                }
                pos += 1;
                continue;
            }
            let tok_line = line;
            let mut scan = pos + 1;
            let mut closed = false;
            while scan < n {
                if bytes[scan] == b'\n' || bytes[scan] == b'\r' {
                    break;
                }
                if bytes[scan] == b'\\' {
                    if scan + 1 < n && bytes[scan + 1] != b'\n' {
                        scan += 2;
                        continue;
                    }
                    break;
                }
                if bytes[scan] == b'\'' {
                    scan += 1;
                    closed = true;
                    break;
                }
                scan += 1;
            }
            if closed {
                pos = scan;
                tokens.push("<lit>".to_string());
                lines.push(tok_line);
            } else {
                pos += 1;
            }
            continue;
        }

        // Backtick literal (Go raw string has no backslash escape; JS template literal does)
        if b == b'`' {
            let tok_line = line;
            pos += 1;
            while pos < n {
                if ext != ".go" && bytes[pos] == b'\\' {
                    if pos + 1 < n {
                        if bytes[pos + 1] == b'\n' {
                            line += 1;
                        }
                        pos += 2;
                        continue;
                    }
                    pos += 1;
                    break;
                }
                if bytes[pos] == b'\n' {
                    line += 1;
                }
                if bytes[pos] == b'`' {
                    pos += 1;
                    break;
                }
                pos += 1;
            }
            tokens.push("<lit>".to_string());
            lines.push(tok_line);
            continue;
        }

        // Numeric literal
        if b.is_ascii_digit() {
            let tok_line = line;
            if b == b'0'
                && pos + 1 < n
                && matches!(bytes[pos + 1], b'x' | b'X' | b'b' | b'B' | b'o' | b'O')
            {
                pos += 2;
                while pos < n && (bytes[pos].is_ascii_hexdigit() || bytes[pos] == b'_') {
                    pos += 1;
                }
            } else {
                pos += 1;
                while pos < n && (bytes[pos].is_ascii_digit() || bytes[pos] == b'_') {
                    pos += 1;
                }
                if pos + 1 < n && bytes[pos] == b'.' && bytes[pos + 1].is_ascii_digit() {
                    pos += 1;
                    while pos < n && (bytes[pos].is_ascii_digit() || bytes[pos] == b'_') {
                        pos += 1;
                    }
                }
            }
            tokens.push("<lit>".to_string());
            lines.push(tok_line);
            continue;
        }

        // Identifier / keyword
        if b.is_ascii_alphabetic() || b == b'_' || b == b'$' {
            let start = pos;
            let tok_line = line;
            pos += 1;
            while pos < n
                && (bytes[pos].is_ascii_alphanumeric() || bytes[pos] == b'_' || bytes[pos] == b'$')
            {
                pos += 1;
            }
            let val = text[start..pos].to_string();
            tokens.push(val);
            lines.push(tok_line);
            continue;
        }

        // JS/TS regex literal `/pattern/flags`
        if b == b'/'
            && JS_EXTS.contains(&ext)
            && (tokens.is_empty()
                || tokens
                    .last()
                    .is_some_and(|prev| JS_REGEX_PREV.contains(&prev.as_str())))
        {
            if let Some(end_re) = skip_js_regex_literal(bytes, pos) {
                tokens.push("<lit>".to_string());
                lines.push(line);
                pos = end_re;
                continue;
            }
        }

        // Multi-char operators
        let tok_line = line;
        let two_char = if pos + 1 < n {
            match &bytes[pos..pos + 2] {
                b"=>" => Some("=>"),
                b"->" => Some("->"),
                b"::" => Some("::"),
                b"??" => Some("??"),
                b"?." => Some("?."),
                b"&&" => Some("&&"),
                b"||" => Some("||"),
                b"==" => Some("=="),
                b"!=" => Some("!="),
                b"<=" => Some("<="),
                b">=" => Some(">="),
                _ => None,
            }
        } else {
            None
        };
        if let Some(op) = two_char {
            pos += 2;
            tokens.push(op.to_string());
            lines.push(tok_line);
            continue;
        }

        // Single-char operators & brackets matching BRACE_TOKEN_RE
        if matches!(
            b,
            b'{' | b'}'
                | b'('
                | b')'
                | b'['
                | b']'
                | b';'
                | b','
                | b'?'
                | b':'
                | b'='
                | b'.'
                | b'<'
                | b'>'
                | b'/'
        ) || (b == b'*' && JS_EXTS.contains(&ext) && tokens.last().is_some_and(|token| token == "function")) {
            let val = (b as char).to_string();
            let idx = tokens.len();
            track_bracket(&val, idx, &mut stack, &mut closes, &tokens);
            tokens.push(val);
            lines.push(tok_line);
            pos += 1;
            continue;
        }

        // Skip other punctuation (e.g. +, -, *, &, !, ~, ^, %, @, #) matching BRACE_TOKEN_RE
        pos += 1;
    }

    (tokens, lines, closes)
}

fn skip_generic_angles(tokens: &[String], idx: usize, limit: usize) -> usize {
    if idx >= limit || tokens[idx] != "<" {
        return idx;
    }
    let mut depth = 0usize;
    let mut cursor = idx;
    while cursor < limit {
        match tokens[cursor].as_str() {
            "<" => depth += 1,
            ">" => {
                depth = depth.saturating_sub(1);
                if depth == 0 {
                    return cursor + 1;
                }
            }
            "{" | "}" | ";" => return idx,
            _ => {}
        }
        cursor += 1;
    }
    idx
}

fn find_body_brace(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    start: usize,
    limit: usize,
) -> Option<usize> {
    let mut cursor = start;
    while cursor < limit {
        match tokens[cursor].as_str() {
            "{" => return closes.contains_key(&cursor).then_some(cursor),
            ";" | "}" => return None,
            "(" | "[" => {
                if let Some(&end) = closes.get(&cursor) {
                    cursor = end + 1;
                    continue;
                }
            }
            _ => {}
        }
        cursor += 1;
    }
    None
}

fn is_self_param(inner: &[String]) -> bool {
    let slices: Vec<&str> = inner.iter().map(String::as_str).collect();
    matches!(
        slices.as_slice(),
        ["void"] | ["self"] | ["&", "self"] | ["&", "mut", "self"] | ["mut", "self"]
    )
}

fn count_brace_params(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    open_paren: usize,
) -> usize {
    let close_paren = closes.get(&open_paren).copied().unwrap_or(open_paren);
    if close_paren <= open_paren + 1 {
        return 0;
    }
    let inner = &tokens[open_paren + 1..close_paren];
    if is_self_param(inner) {
        return 0;
    }
    let mut count = 1usize;
    let mut depth = 0usize;
    let first_is_self = inner.first().map(String::as_str) == Some("self")
        || (inner.len() >= 2 && inner[0] == "&" && inner[1] == "self")
        || (inner.len() >= 3 && inner[0] == "&" && inner[1] == "mut" && inner[2] == "self");
    for tok in inner {
        match tok.as_str() {
            "(" | "[" | "{" | "<" => depth += 1,
            ")" | "]" | "}" | ">" => depth = depth.saturating_sub(1),
            "," if depth == 0 => count += 1,
            _ => {}
        }
    }
    if inner.last().map(String::as_str) == Some(",") {
        count = count.saturating_sub(1);
    }
    if first_is_self {
        count = count.saturating_sub(1);
    }
    count
}

fn extract_param_ident(chunk: &[String]) -> Option<String> {
    let mut head: Vec<&str> = Vec::new();
    let mut depth = 0usize;
    for tok in chunk {
        match tok.as_str() {
            "(" | "[" | "{" | "<" => depth += 1,
            ")" | "]" | "}" | ">" => depth = depth.saturating_sub(1),
            ":" | "=" if depth == 0 => break,
            s if depth == 0 => head.push(s),
            _ => {}
        }
    }
    head.into_iter()
        .filter(|&t| {
            is_ident(t)
                && !MODIFIER_KEYWORDS.contains(&t)
                && !matches!(t, "self" | "this" | "mut" | "ref" | "in" | "out")
        })
        .next_back()
        .map(str::to_string)
}

fn brace_param_names(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    open_paren: usize,
) -> Vec<String> {
    let close_paren = closes.get(&open_paren).copied().unwrap_or(open_paren);
    if close_paren <= open_paren + 1 {
        return Vec::new();
    }
    let inner = &tokens[open_paren + 1..close_paren];
    if is_self_param(inner) {
        return Vec::new();
    }
    let mut chunks: Vec<Vec<String>> = vec![Vec::new()];
    let mut depth = 0usize;
    for tok in inner {
        match tok.as_str() {
            "(" | "[" | "{" | "<" => depth += 1,
            ")" | "]" | "}" | ">" => depth = depth.saturating_sub(1),
            "," if depth == 0 => {
                chunks.push(Vec::new());
                continue;
            }
            _ => {}
        }
        if let Some(last) = chunks.last_mut() {
            last.push(tok.clone());
        }
    }
    let mut names = Vec::new();
    for chunk in chunks {
        if chunk.is_empty() || is_self_param(&chunk) {
            continue;
        }
        if let Some(ident) = extract_param_ident(&chunk) {
            names.push(ident);
        }
    }
    names
}

fn is_function_keyword(tokens: &[String], i: usize) -> bool {
    tokens.get(i).is_some_and(|token| token == "function")
        && !matches!(tokens.get(i.wrapping_sub(1)).map(String::as_str), Some("." | "?."))
}

fn keyword_declaration(tokens: &[String], i: usize, ext: &str) -> bool {
    tokens[i] != "function" || !JS_EXTS.contains(&ext) || is_function_keyword(tokens, i)
}

fn generator_start(tokens: &[String], i: usize) -> bool {
    is_function_keyword(tokens, i) && tokens.get(i + 1).is_some_and(|token| token == "*")
}

fn match_keyword_func(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    i: usize,
    limit: usize,
    ext: &str,
) -> Option<(String, usize, usize, usize)> {
    let mut cursor = i + 1 + usize::from(JS_EXTS.contains(&ext) && generator_start(tokens, i));
    let mut receiver = String::new();
    if tokens[i] == "func" && cursor < limit && tokens[cursor] == "(" {
        if let Some(&recv_end) = closes.get(&cursor) {
            if let Some(last_word) = tokens[cursor + 1..recv_end]
                .iter()
                .filter(|t| is_rust_ident(t))
                .next_back()
            {
                receiver = last_word.clone();
            }
            cursor = recv_end + 1;
        }
    }
    if cursor >= limit || !is_ident(&tokens[cursor]) {
        return None;
    }
    let name = &tokens[cursor];
    if CONTROL_KEYWORDS.contains(&name.as_str()) {
        return None;
    }
    cursor = skip_generic_angles(tokens, cursor + 1, limit);
    if cursor >= limit || tokens[cursor] != "(" {
        return None;
    }
    let close_p = *closes.get(&cursor)?;
    let open_p = cursor;
    let body = find_body_brace(tokens, closes, close_p + 1, limit)?;
    let body_close = *closes.get(&body)?;
    let full_name = if receiver.is_empty() {
        name.clone()
    } else {
        format!("{receiver}.{name}")
    };
    Some((full_name, open_p, body, body_close))
}

fn match_arrow_func(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    i: usize,
    limit: usize,
) -> Option<(String, usize, usize, usize)> {
    if i + 3 >= limit || !matches!(tokens[i].as_str(), "const" | "let" | "var") {
        return None;
    }
    let name = &tokens[i + 1];
    if !is_ident(name) || CONTROL_KEYWORDS.contains(&name.as_str()) {
        return None;
    }
    let mut cursor = i + 2;
    while cursor < limit && !matches!(tokens[cursor].as_str(), "=" | ";" | "{" | "}") {
        cursor = closes.get(&cursor).copied().unwrap_or(cursor) + 1;
    }
    if cursor >= limit || tokens[cursor] != "=" {
        return None;
    }
    cursor += 1;
    if cursor < limit && tokens[cursor] == "async" {
        cursor += 1;
    }
    cursor = skip_generic_angles(tokens, cursor, limit);
    if cursor >= limit || tokens[cursor] != "(" {
        return None;
    }
    let open_p = cursor;
    let close_p = *closes.get(&open_p)?;
    let mut after = close_p + 1;
    while after < limit && !matches!(tokens[after].as_str(), "=>" | ";" | "{" | "}") {
        after = closes.get(&after).copied().unwrap_or(after) + 1;
    }
    if after >= limit || tokens[after] != "=>" || after + 1 >= limit || tokens[after + 1] != "{" {
        return None;
    }
    let body = after + 1;
    let body_close = *closes.get(&body)?;
    Some((name.clone(), open_p, body, body_close))
}

fn match_method_or_c_func(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    i: usize,
    limit: usize,
    ext: &str,
) -> Option<(String, usize, usize, usize)> {
    let name = &tokens[i];
    if !is_ident(name)
        || CONTROL_KEYWORDS.contains(&name.as_str())
        || MODIFIER_KEYWORDS.contains(&name.as_str())
    {
        return None;
    }
    if i > 0
        && matches!(
            tokens[i - 1].as_str(),
            "." | "::" | "->" | "return" | "throw" | "new" | "=" | ":" | "," | "("
        )
    {
        return None;
    }
    let cursor = skip_generic_angles(tokens, i + 1, limit);
    if cursor >= limit || tokens[cursor] != "(" {
        return None;
    }
    let open_p = cursor;
    let close_p = *closes.get(&open_p)?;
    let after_p = close_p + 1;
    if after_p >= limit {
        return None;
    }
    let body = if tokens[after_p] == "{" {
        Some(after_p)
    } else if matches!(
        tokens[after_p].as_str(),
        ":" | "->" | "throws" | "where" | "const" | "noexcept" | "override"
    ) {
        find_body_brace(tokens, closes, after_p, limit)
    } else {
        None
    }?;
    let body_close = *closes.get(&body)?;
    if JS_EXTS.contains(&ext) && i > 0 && matches!(tokens[i - 1].as_str(), "else" | "=>" | "*") {
        return None;
    }
    Some((name.clone(), open_p, body, body_close))
}

fn enter_type_scope(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    i: usize,
    hi: usize,
    scope: &str,
) -> Option<(String, usize, usize)> {
    let mut cursor = i + 1;
    let mut type_name = String::new();
    while cursor < hi && !matches!(tokens[cursor].as_str(), "{" | ";") {
        if tokens[cursor] == "<" {
            let nxt = skip_generic_angles(tokens, cursor, hi);
            cursor = if nxt > cursor { nxt } else { cursor + 1 };
            continue;
        }
        if tokens[cursor] == "for" && tokens[i] == "impl" {
            cursor += 1;
            if cursor < hi && is_rust_ident(&tokens[cursor]) {
                type_name = tokens[cursor].clone();
            }
            cursor += 1;
            continue;
        }
        if type_name.is_empty()
            && is_ident(&tokens[cursor])
            && !matches!(tokens[cursor].as_str(), "implements" | "extends")
        {
            type_name = tokens[cursor].clone();
        }
        cursor += 1;
    }
    if cursor >= hi || tokens[cursor] != "{" {
        return None;
    }
    let body_close = *closes.get(&cursor)?;
    let full = if !scope.is_empty() && !type_name.is_empty() {
        format!("{scope}.{type_name}")
    } else if !type_name.is_empty() {
        type_name
    } else {
        scope.to_string()
    };
    Some((full, cursor, body_close))
}

type BraceFunction = (String, usize, usize, usize, usize);

fn nested_generators(
    tokens: &[String], lines: &[usize], closes: &HashMap<usize, usize>,
    range: std::ops::Range<usize>, name: &str, out: &mut Vec<BraceFunction>,
) {
    let mut scopes = vec![(range.end, name.to_owned())];
    for i in range {
        if !is_function_keyword(tokens, i) { continue; }
        while scopes.last().is_some_and(|(end, _)| i >= *end) { scopes.pop(); }
        let Some((end, scope)) = scopes.last() else { break };
        if let Some((child, params, open, close)) = match_keyword_func(tokens, closes, i, *end, ".js") {
            let name = format!("{scope}.{child}");
            if generator_start(tokens, i) {
                out.push((name.clone(), lines[i], params, open, close));
            }
            scopes.push((close, name));
        }
    }
}

fn extract_brace_functions(
    tokens: &[String],
    lines: &[usize],
    closes: &HashMap<usize, usize>,
    ext: &str,
) -> Vec<(String, usize, usize, usize, usize)> {
    let mut found = Vec::new();
    let mut seen_bodies: HashSet<usize> = HashSet::new();

    fn scan_range(
        lo: usize,
        hi: usize,
        scope: &str,
        tokens: &[String],
        lines: &[usize],
        closes: &HashMap<usize, usize>,
        ext: &str,
        found: &mut Vec<(String, usize, usize, usize, usize)>,
        seen_bodies: &mut HashSet<usize>,
    ) {
        let mut i = lo;
        while i < hi {
            let tok = tokens[i].as_str();
            if matches!(
                tok,
                "class" | "struct" | "impl" | "interface" | "trait" | "namespace"
            ) && i + 1 < hi
            {
                if let Some((new_scope, body_open, body_close)) =
                    enter_type_scope(tokens, closes, i, hi, scope)
                {
                    scan_range(
                        body_open + 1,
                        body_close,
                        &new_scope,
                        tokens,
                        lines,
                        closes,
                        ext,
                        found,
                        seen_bodies,
                    );
                    i = body_close + 1;
                    continue;
                }
            }
            let matched = if FUNC_INTRO_KEYWORDS.contains(&tok) {
                keyword_declaration(tokens, i, ext).then(|| match_keyword_func(tokens, closes, i, hi, ext)).flatten()
            } else if matches!(tok, "const" | "let" | "var") && JS_EXTS.contains(&ext) {
                match_arrow_func(tokens, closes, i, hi)
            } else if !matches!(ext, ".rs" | ".go" | ".baml" | ".zig") {
                match_method_or_c_func(tokens, closes, i, hi, ext)
            } else {
                None
            };
            if let Some((name, open_p, body_open, body_close)) = matched {
                if seen_bodies.insert(body_open) {
                    let qname = if !scope.is_empty() && !name.contains('.') {
                        format!("{scope}.{name}")
                    } else {
                        name
                    };
                    found.push((qname, lines[i], open_p, body_open, body_close));
                }
                i = body_close + 1;
                continue;
            }
            i += 1;
        }
    }

    scan_range(
        0,
        tokens.len(),
        "",
        tokens,
        lines,
        closes,
        ext,
        &mut found,
        &mut seen_bodies,
    );
    found
}

struct BraceBodyAnalyzer<'a> {
    tokens: &'a [String],
    closes: &'a HashMap<usize, usize>,
    ext: &'a str,
    cognitive: usize,
    cyclomatic: usize,
    max_nesting: usize,
    explicit_exits: usize,
    callees: HashSet<String>,
}

impl<'a> BraceBodyAnalyzer<'a> {
    fn new(tokens: &'a [String], closes: &'a HashMap<usize, usize>, ext: &'a str) -> Self {
        Self {
            tokens,
            closes,
            ext,
            cognitive: 0,
            cyclomatic: 1,
            max_nesting: 0,
            explicit_exits: 0,
            callees: HashSet::new(),
        }
    }

    fn measure(
        mut self,
        body_open: usize,
        body_close: usize,
        param_names: &[String],
    ) -> (usize, usize, usize, u128, usize, usize, bool) {
        let npath = self.walk_block(body_open + 1, body_close, 0);
        let implicit_exit = usize::from(!self.ends_unconditionally(body_open + 1, body_close));
        let trivial = self.is_trivial_wrapper(body_open + 1, body_close, param_names);
        (
            self.cognitive,
            self.cyclomatic,
            self.max_nesting,
            npath,
            self.explicit_exits + implicit_exit,
            self.callees.len(),
            trivial,
        )
    }

    fn record_depth(&mut self, depth: usize) {
        if depth > self.max_nesting {
            self.max_nesting = depth;
        }
    }

    fn ends_unconditionally(&self, lo: usize, hi: usize) -> bool {
        if lo >= hi {
            return false;
        }
        let mut idx = hi;
        while idx > lo && self.tokens[idx - 1] == ";" {
            idx -= 1;
        }
        if idx <= lo {
            return false;
        }
        let mut scan = lo;
        let mut last_stmt = lo;
        while scan < hi {
            let tok = self.tokens[scan].as_str();
            if matches!(tok, "{" | "(" | "[") {
                if let Some(&end) = self.closes.get(&scan) {
                    scan = end + 1;
                    continue;
                }
            }
            if tok == ";" && scan + 1 < hi {
                last_stmt = scan + 1;
            }
            scan += 1;
        }
        last_stmt < hi && matches!(self.tokens[last_stmt].as_str(), "return" | "throw")
    }

    fn is_trivial_wrapper(&self, lo: usize, hi: usize, param_names: &[String]) -> bool {
        if self.cognitive > 0 || self.cyclomatic > 1 || self.max_nesting > 0 || param_names.is_empty()
        {
            return false;
        }
        let mut slice_toks: Vec<&str> = self.tokens[lo..hi]
            .iter()
            .map(String::as_str)
            .filter(|&t| t != ";")
            .collect();
        if slice_toks.is_empty() {
            return false;
        }
        if slice_toks[0] == "return" {
            slice_toks.remove(0);
        }
        if slice_toks.len() < 3 || slice_toks.last().copied() != Some(")") {
            return false;
        }
        let Some(paren_pos) = slice_toks.iter().position(|&t| t == "(") else {
            return false;
        };
        let head = &slice_toks[..paren_pos];
        if head.is_empty()
            || head
                .iter()
                .any(|&t| t != "." && t != "::" && !is_ident(t))
        {
            return false;
        }
        if BUILTIN_WRAPPER_CALLEES.contains(&head[0])
            || head
                .last()
                .is_some_and(|h| BUILTIN_WRAPPER_CALLEES.contains(h))
        {
            return false;
        }
        let inner = &slice_toks[paren_pos + 1..slice_toks.len() - 1];
        if inner.is_empty() {
            return false;
        }
        let args: Vec<&str> = inner.iter().copied().filter(|&t| t != ",").collect();
        if args.len() != param_names.len() {
            return false;
        }
        if inner.iter().any(|&t| t != "," && !is_ident(t)) {
            return false;
        }
        let param_set: HashSet<&str> = param_names.iter().map(String::as_str).collect();
        args.iter().all(|a| param_set.contains(a))
    }

    fn record_callee_before(&mut self, i: usize, lo: usize) {
        if i <= lo {
            return;
        }
        let prev = self.tokens[i - 1].as_str();
        if !CONTROL_KEYWORDS.contains(&prev) && is_ident(prev) {
            self.callees.insert(prev.to_string());
        }
    }

    fn scan_condition(&mut self, lo: usize, hi: usize) -> u128 {
        let mut last_logic = "";
        let mut bool_decisions = 0u128;
        for i in lo..hi {
            let tok = self.tokens[i].as_str();
            if tok == "&&" || tok == "||" {
                bool_decisions += 1;
                self.cyclomatic += 1;
                if tok != last_logic {
                    self.cognitive += 1;
                    last_logic = tok;
                }
                continue;
            }
            if tok == "??" || tok == "?." {
                self.cyclomatic += 1;
                continue;
            }
            if tok == "?" && (self.ext == ".rs" || (i + 1 < hi && self.tokens[i + 1] != ".")) {
                self.cyclomatic += 1;
                self.cognitive += usize::from(self.ext != ".rs");
                continue;
            }
            if tok == "(" {
                self.record_callee_before(i, lo);
                continue;
            }
            if tok == "{" || tok == "}" {
                last_logic = "";
            }
        }
        bool_decisions
    }

    fn next_stmt_end(&self, i: usize, hi: usize) -> usize {
        let mut cursor = i;
        while cursor < hi {
            let tok = self.tokens[cursor].as_str();
            if tok == ";" {
                return cursor + 1;
            }
            if tok == "{" {
                if let Some(&end) = self.closes.get(&cursor) {
                    return end + 1;
                }
            }
            if tok == "(" || tok == "[" {
                if let Some(&end) = self.closes.get(&cursor) {
                    cursor = end + 1;
                    continue;
                }
            }
            cursor += 1;
        }
        hi
    }

    fn walk_branch_body(&mut self, start: usize, hi: usize, depth: usize) -> (u128, usize) {
        if start < hi && self.tokens[start] == "{" {
            if let Some(&end) = self.closes.get(&start) {
                return (self.walk_block(start + 1, end, depth), end + 1);
            }
        }
        let stmt_end = self.next_stmt_end(start, hi);
        (self.walk_block(start, stmt_end, depth), stmt_end)
    }

    fn step_simple_token(
        &mut self,
        tok: &'a str,
        i: usize,
        lo: usize,
        depth: usize,
        last_logic: &'a str,
    ) -> &'a str {
        if tok == "return" || tok == "throw" {
            self.explicit_exits += 1;
            return "";
        }
        if tok == "&&" || tok == "||" {
            self.cyclomatic += 1;
            if tok != last_logic {
                self.cognitive += 1;
                return tok;
            }
            return last_logic;
        }
        if tok == "??" || tok == "?." {
            self.cyclomatic += 1;
            return last_logic;
        }
        if tok == "?" {
            self.cyclomatic += 1;
            if self.ext != ".rs" {
                self.cognitive += 1 + depth;
                self.record_depth(depth + 1);
                return "";
            }
            return last_logic;
        }
        if tok == "(" {
            self.record_callee_before(i, lo);
            return last_logic;
        }
        if tok == ";" || tok == "," {
            return "";
        }
        last_logic
    }

    fn nested_generator_end(&self, start: usize, end: usize) -> Option<usize> {
        if !JS_EXTS.contains(&self.ext) || !generator_start(self.tokens, start) { return None; }
        match_keyword_func(self.tokens, self.closes, start, end, self.ext).map(|(_, _, _, close)| close)
    }

    fn walk_block(&mut self, lo: usize, hi: usize, depth: usize) -> u128 {
        let mut paths = 1u128;
        let mut i = lo;
        let mut last_logic = "";
        while i < hi {
            let tok = self.tokens[i].as_str();
            if let Some(end) = self.nested_generator_end(i, hi) {
                i = end + 1;
                last_logic = "";
                continue;
            }
            if tok == "if" {
                let (branch_paths, next_i) = self.walk_if_chain(i, hi, depth, false);
                paths = npath_mul(paths, branch_paths);
                i = next_i;
                last_logic = "";
                continue;
            }
            if matches!(tok, "for" | "while" | "loop") {
                let (loop_paths, next_i) = self.walk_loop(i, hi, depth);
                paths = npath_mul(paths, loop_paths);
                i = next_i;
                last_logic = "";
                continue;
            }
            if tok == "do" {
                let (loop_paths, next_i) = self.walk_do_while(i, hi, depth);
                paths = npath_mul(paths, loop_paths);
                i = next_i;
                last_logic = "";
                continue;
            }
            if tok == "switch" || tok == "match" {
                let (sw_paths, next_i) = self.walk_switch_match(i, hi, depth);
                paths = npath_mul(paths, sw_paths);
                i = next_i;
                last_logic = "";
                continue;
            }
            if tok == "try" {
                let (try_paths, next_i) = self.walk_try(i, hi, depth);
                paths = npath_mul(paths, try_paths);
                i = next_i;
                last_logic = "";
                continue;
            }
            if tok == "=>" && i + 1 < hi && self.tokens[i + 1] == "{" {
                if let Some(&end) = self.closes.get(&(i + 1)) {
                    self.record_depth(depth + 1);
                    self.walk_block(i + 2, end, depth + 1);
                    i = end + 1;
                    last_logic = "";
                    continue;
                }
            }
            if tok == "{" {
                if let Some(&end) = self.closes.get(&i) {
                    let sub = self.walk_block(i + 1, end, depth);
                    paths = npath_mul(paths, sub);
                    i = end + 1;
                    continue;
                }
            }
            last_logic = self.step_simple_token(tok, i, lo, depth, last_logic);
            i += 1;
        }
        paths
    }

    fn walk_if_chain(&mut self, i: usize, hi: usize, depth: usize, is_elif: bool) -> (u128, usize) {
        self.cognitive += if is_elif { 1 } else { 1 + depth };
        self.cyclomatic += 1;
        self.record_depth(depth + 1);
        let mut cursor = i + 1;
        let mut cond_extra = 0u128;
        if cursor < hi && self.tokens[cursor] == "(" {
            if let Some(&end) = self.closes.get(&cursor) {
                cond_extra = self.scan_condition(cursor + 1, end);
                cursor = end + 1;
            }
        } else if let Some(body_start) = find_body_brace(self.tokens, self.closes, cursor, hi) {
            cond_extra = self.scan_condition(cursor, body_start);
            cursor = body_start;
        }
        let (body_paths, mut cursor) = self.walk_branch_body(cursor, hi, depth + 1);
        if cursor < hi && self.tokens[cursor] == "else" {
            if cursor + 1 < hi && self.tokens[cursor + 1] == "if" {
                let (else_paths, next_c) = self.walk_if_chain(cursor + 1, hi, depth, true);
                return (npath_add(npath_add(body_paths, else_paths), cond_extra), next_c);
            }
            self.cognitive += 1;
            let (else_paths, next_c) = self.walk_branch_body(cursor + 1, hi, depth + 1);
            cursor = next_c;
            return (npath_add(npath_add(body_paths, else_paths), cond_extra), cursor);
        }
        (npath_add(npath_add(body_paths, 1), cond_extra), cursor)
    }

    fn walk_loop(&mut self, i: usize, hi: usize, depth: usize) -> (u128, usize) {
        self.cognitive += 1 + depth;
        self.cyclomatic += 1;
        self.record_depth(depth + 1);
        let mut cursor = i + 1;
        let mut cond_extra = 0u128;
        if cursor < hi && self.tokens[cursor] == "(" {
            if let Some(&end) = self.closes.get(&cursor) {
                cond_extra = self.scan_condition(cursor + 1, end);
                cursor = end + 1;
            }
        } else if let Some(body_start) = find_body_brace(self.tokens, self.closes, cursor, hi) {
            cond_extra = self.scan_condition(cursor, body_start);
            cursor = body_start;
        }
        let (body_paths, cursor) = self.walk_branch_body(cursor, hi, depth + 1);
        (npath_add(npath_add(body_paths, 1), cond_extra), cursor)
    }

    fn walk_do_while(&mut self, i: usize, hi: usize, depth: usize) -> (u128, usize) {
        self.cognitive += 1 + depth;
        self.cyclomatic += 1;
        self.record_depth(depth + 1);
        let (body_paths, mut cursor) = self.walk_branch_body(i + 1, hi, depth + 1);
        let mut cond_extra = 0u128;
        if cursor < hi && self.tokens[cursor] == "while" {
            cursor += 1;
            if cursor < hi && self.tokens[cursor] == "(" {
                if let Some(&end) = self.closes.get(&cursor) {
                    cond_extra = self.scan_condition(cursor + 1, end);
                    cursor = end + 1;
                }
            }
            if cursor < hi && self.tokens[cursor] == ";" {
                cursor += 1;
            }
        }
        (npath_add(npath_add(body_paths, 1), cond_extra), cursor)
    }

    fn walk_switch_match(&mut self, i: usize, hi: usize, depth: usize) -> (u128, usize) {
        let is_match = self.tokens[i] == "match";
        self.cognitive += 1 + depth;
        self.record_depth(depth + 1);
        let mut cursor = i + 1;
        if cursor < hi && self.tokens[cursor] == "(" {
            if let Some(&end) = self.closes.get(&cursor) {
                self.scan_condition(cursor + 1, end);
                cursor = end + 1;
            }
        }
        let Some(body_start) = find_body_brace(self.tokens, self.closes, cursor, hi) else {
            return (1, cursor);
        };
        let Some(&body_end) = self.closes.get(&body_start) else {
            return (1, cursor);
        };
        let (arm_count, arm_paths) = self.walk_arms(body_start + 1, body_end, depth + 1, is_match);
        self.cyclomatic += if is_match {
            arm_count.saturating_sub(1)
        } else {
            arm_count
        };
        (arm_paths.max(1), body_end + 1)
    }

    fn walk_arms(&mut self, lo: usize, hi: usize, depth: usize, is_match: bool) -> (usize, u128) {
        let mut arm_count = 0usize;
        let mut total_paths = 0u128;
        let mut j = lo;
        while j < hi {
            let tok = self.tokens[j].as_str();
            if is_match && tok == "=>" {
                arm_count += 1;
                let (arm_p, next_j) = self.walk_match_arm_rhs(j + 1, hi, depth);
                total_paths = npath_add(total_paths, arm_p);
                j = next_j;
                continue;
            }
            if !is_match && (tok == "case" || tok == "default") {
                if tok == "case" {
                    arm_count += 1;
                }
                while j < hi && self.tokens[j] != ":" {
                    j += 1;
                }
                let arm_start = (j + 1).min(hi);
                let arm_end = next_switch_arm(self.tokens, self.closes, arm_start, hi);
                let ap = self.walk_block(arm_start, arm_end, depth);
                total_paths = npath_add(total_paths, ap);
                j = arm_end;
                continue;
            }
            if matches!(tok, "{" | "(" | "[") {
                if let Some(&end) = self.closes.get(&j) {
                    j = end + 1;
                    continue;
                }
            }
            j += 1;
        }
        (arm_count, total_paths)
    }

    fn walk_match_arm_rhs(&mut self, start: usize, hi: usize, depth: usize) -> (u128, usize) {
        if start < hi && self.tokens[start] == "{" {
            if let Some(&end) = self.closes.get(&start) {
                let p = self.walk_block(start + 1, end, depth);
                let mut nxt = end + 1;
                if nxt < hi && self.tokens[nxt] == "," {
                    nxt += 1;
                }
                return (p, nxt);
            }
        }
        let mut cursor = start;
        while cursor < hi && self.tokens[cursor] != "," {
            if matches!(self.tokens[cursor].as_str(), "{" | "(" | "[") {
                if let Some(&end) = self.closes.get(&cursor) {
                    cursor = end + 1;
                    continue;
                }
            }
            cursor += 1;
        }
        let p = self.walk_block(start, cursor, depth);
        let next = cursor + usize::from(cursor < hi && self.tokens[cursor] == ",");
        (p, next)
    }

    fn walk_try(&mut self, i: usize, hi: usize, depth: usize) -> (u128, usize) {
        let (body_paths, mut cursor) = self.walk_branch_body(i + 1, hi, depth);
        let mut catch_paths = 0u128;
        while cursor < hi && self.tokens[cursor] == "catch" {
            self.cognitive += 1 + depth;
            self.cyclomatic += 1;
            self.record_depth(depth + 1);
            cursor += 1;
            if cursor < hi && self.tokens[cursor] == "(" {
                if let Some(&end) = self.closes.get(&cursor) {
                    cursor = end + 1;
                }
            }
            let (cp, next_c) = self.walk_branch_body(cursor, hi, depth + 1);
            catch_paths = npath_add(catch_paths, cp);
            cursor = next_c;
        }
        let mut final_paths = 1u128;
        if cursor < hi && self.tokens[cursor] == "finally" {
            let (fp, next_c) = self.walk_branch_body(cursor + 1, hi, depth);
            final_paths = fp;
            cursor = next_c;
        }
        (npath_mul(npath_add(body_paths, catch_paths), final_paths), cursor)
    }
}

fn next_switch_arm(
    tokens: &[String],
    closes: &HashMap<usize, usize>,
    lo: usize,
    hi: usize,
) -> usize {
    let mut cursor = lo;
    while cursor < hi {
        let tok = tokens[cursor].as_str();
        if tok == "case" || tok == "default" {
            return cursor;
        }
        if matches!(tok, "{" | "(" | "[") {
            if let Some(&end) = closes.get(&cursor) {
                cursor = end + 1;
                continue;
            }
        }
        cursor += 1;
    }
    hi
}

/// Token ranges of Rust `impl From<..> for ..` bodies. The trait dictates that `from` takes one value
/// and returns the converted one, so a body that only wraps it has no caller to be inlined into.
fn from_impl_bodies(tokens: &[String], closes: &HashMap<usize, usize>, ext: &str) -> Vec<(usize, usize)> {
    if ext != ".rs" {
        return Vec::new();
    }
    let limit = tokens.len();
    let body_of = |impl_at: usize| {
        let from_at = skip_generic_angles(tokens, impl_at + 1, limit);
        if tokens.get(from_at)? != "From" {
            return None;
        }
        let for_at = skip_generic_angles(tokens, from_at + 1, limit);
        if tokens.get(for_at)? != "for" {
            return None;
        }
        let open = find_body_brace(tokens, closes, for_at, limit)?;
        Some((open, closes[&open]))
    };
    (0..limit).filter(|&i| tokens[i] == "impl").filter_map(body_of).collect()
}

fn encloses(ranges: &[(usize, usize)], position: usize) -> bool {
    ranges.iter().any(|&(open, close)| open < position && position < close)
}

pub fn analyze_brace(rel: &str, text: &str, ext: &str) -> Vec<FunctionMetrics> {
    let (tokens, tok_lines, closes) = tokenize_brace(text, ext);
    if tokens.is_empty() {
        return Vec::new();
    }
    let raw_lines: Vec<&str> = text.lines().collect();
    let from_impls = from_impl_bodies(&tokens, &closes, ext);
    let mut results = Vec::new();
    let mut functions = extract_brace_functions(&tokens, &tok_lines, &closes, ext);
    if JS_EXTS.contains(&ext) {
        let mut generators = Vec::new();
        for (name, _, params, _, close) in &functions {
            nested_generators(&tokens, &tok_lines, &closes, params + 1..*close, name, &mut generators);
        }
        functions.extend(generators);
    }
    for (qname, start_line, open_p, body_open, body_close) in functions {
        let end_line = tok_lines[body_close];
        let param_names = brace_param_names(&tokens, &closes, open_p);
        let analyzer = BraceBodyAnalyzer::new(&tokens, &closes, ext);
        let (cog, cyc, nest, npath_raw, exits, fan_out, trivial) =
            analyzer.measure(body_open, body_close, &param_names);
        let npath = npath_raw.max(1).min(NPATH_TEXT_CAP);
        let sloc = count_code_lines(&raw_lines, start_line, end_line, ext);
        results.push(FunctionMetrics {
            name: qname,
            file: rel.to_string(),
            line: start_line,
            end_line,
            cognitive: cog,
            cyclomatic: cyc,
            nesting: nest,
            npath: npath as u64,
            npath_str: (npath > NPATH_SAFE_JS_MAX).then(|| npath.to_string()),
            exits: exits.max(1),
            lines: sloc.max(1),
            params: count_brace_params(&tokens, &closes, open_p),
            fan_out,
            trivial_wrapper: trivial && !encloses(&from_impls, body_open),
        });
    }
    results
}

#[cfg(test)]
#[test]
fn named_js_generators_report_their_own_paths() {
    let functions = analyze_source("preview.js", r#"
        function mount(flag) {
            function* cues(items) {
                for (const item of items) { if (item.ready) yield item; }
            }
            if (flag) return cues([]);
        }
        async function* frames(ready) { if (ready) yield 1; }
        obj.function * topLevel()
        { if (ready) hit(); }
        function variants(g = function* start() { if (ready) yield 0; }) {
            function* branch() { function* leaf() { if (ready) yield 1; } }
            function helper() { return obj.function * function* inline() { if (ready) yield 2; }; }
            obj.function * ordinary()
            { if (ready) hit(); }
        }
    "#);
    let complexity = |name| functions.iter().find(|row| row.name == name).unwrap().cyclomatic;
    assert_eq!(complexity("mount"), 2);
    assert_eq!(complexity("mount.cues"), 3);
    assert_eq!(complexity("frames"), 2);
    assert_eq!(complexity("variants"), 2);
    assert_eq!(complexity("variants.start"), 2);
    assert_eq!(complexity("variants.branch"), 1);
    assert_eq!(complexity("variants.branch.leaf"), 2);
    assert_eq!(complexity("variants.helper.inline"), 2);
    assert_eq!(functions.len(), 8);
    assert!(!functions.iter().any(|row| row.name.ends_with("ordinary") || row.name == "topLevel"));
}

pub fn analyze_source(rel: &str, text: &str) -> Vec<FunctionMetrics> {
    let ext = file_ext_lower(rel);
    if PYTHON_EXTS.contains(&ext.as_str()) {
        return analyze_python(rel, text);
    }
    if BRACE_EXTS.contains(&ext.as_str()) {
        return analyze_brace(rel, text, &ext);
    }
    Vec::new()
}

// ---------------------------------------------------------------------------
// Repository Walking, Rollups, Erosion Metrics, and Git Diff Comparison
// ---------------------------------------------------------------------------

fn iter_source_files(root: &Path, paths: &[String]) -> Vec<PathBuf> {
    let targets: Vec<PathBuf> = if paths.is_empty() {
        vec![root.to_path_buf()]
    } else {
        paths.iter().map(|p| root.join(p)).collect()
    };
    let mut found: Vec<PathBuf> = Vec::new();
    let mut seen: BTreeSet<PathBuf> = BTreeSet::new();

    for target in targets {
        if !target.exists() {
            continue;
        }
        if target.is_file() {
            let size = fs::metadata(&target).ok().map(|m| m.len());
            if is_analyzable_source_file(&target.to_string_lossy(), size) && seen.insert(target.clone()) {
                found.push(target);
            }
            continue;
        }
        let mut stack = vec![target];
        while let Some(dir) = stack.pop() {
            let Ok(entries) = fs::read_dir(&dir) else {
                continue;
            };
            let mut dirs = Vec::new();
            let mut files = Vec::new();
            for entry in entries.flatten() {
                let path = entry.path();
                let Ok(ft) = entry.file_type() else {
                    continue;
                };
                if ft.is_symlink() {
                    continue;
                }
                let name = entry.file_name();
                let name_s = name.to_string_lossy();
                if ft.is_dir() {
                    if !SKIP_DIRS.contains(&name_s.as_ref()) {
                        dirs.push(path);
                    }
                } else if ft.is_file() {
                    let size = entry.metadata().ok().map(|m| m.len());
                    if is_analyzable_source_file(&name_s, size) {
                        files.push(path);
                    }
                }
            }
            dirs.sort();
            files.sort();
            for fp in files {
                if seen.insert(fp.clone()) {
                    found.push(fp);
                }
            }
            for d in dirs.into_iter().rev() {
                stack.push(d);
            }
        }
    }
    found.sort();
    found
}

pub fn compute_erosion(functions: &[FunctionMetrics]) -> ErosionMetrics {
    let mut total_mass = 0.0f64;
    let mut high_cc_mass = 0.0f64;
    for fn_m in functions {
        let mass = (fn_m.cyclomatic as f64) * (fn_m.lines.max(1) as f64).sqrt();
        total_mass += mass;
        if fn_m.cyclomatic > HIGH_CC_THRESHOLD {
            high_cc_mass += mass;
        }
    }
    let high_cc_pct = if total_mass > 0.0 {
        high_cc_mass / total_mass
    } else {
        0.0
    };
    let mut cog_vals: Vec<usize> = functions
        .iter()
        .map(|f| f.cognitive)
        .filter(|&c| c > 0)
        .collect();
    cog_vals.sort_by(|a, b| b.cmp(a));
    let top20_share = if cog_vals.len() > 1 {
        let top_n = ((0.2 * cog_vals.len() as f64).ceil() as usize).max(1);
        let top_sum: usize = cog_vals.iter().take(top_n).sum();
        let all_sum: usize = cog_vals.iter().sum();
        if all_sum > 0 {
            (top_sum as f64) / (all_sum as f64)
        } else {
            0.0
        }
    } else {
        0.0
    };
    let wrappers: Vec<String> = functions
        .iter()
        .filter(|f| f.trivial_wrapper)
        .map(|f| format!("{} ({}:{})", f.name, f.file, f.line))
        .collect();
    let tiny_count = functions.iter().filter(|f| f.lines <= 3).count();
    let tiny_pct = if !functions.is_empty() {
        (tiny_count as f64) / (functions.len() as f64)
    } else {
        0.0
    };
    ErosionMetrics {
        mass_cc: round_2(total_mass),
        high_cc_mass_pct: round_1(high_cc_pct * 100.0),
        top20_cognitive_share_pct: round_1(top20_share * 100.0),
        trivial_wrappers_count: wrappers.len(),
        trivial_wrappers: wrappers.into_iter().take(10).collect(),
        tiny_functions_pct: round_1(tiny_pct * 100.0),
    }
}

fn summarize_metrics(
    functions: &[FunctionMetrics],
    metrics: &[&str],
) -> BTreeMap<String, MetricSummary> {
    let mut summary = BTreeMap::new();
    for &m in metrics {
        if functions.is_empty() {
            summary.insert(
                m.to_string(),
                MetricSummary {
                    total: if is_non_additive(m) { None } else { Some(0) },
                    avg: 0.0,
                    max: 0,
                    worst: None,
                },
            );
            continue;
        }
        let vals: Vec<u128> = functions.iter().map(|f| f.metric_value(m)).collect();
        let worst_fn = functions.iter().max_by(|a, b| {
            a.metric_value(m)
                .cmp(&b.metric_value(m))
                .then_with(|| a.cognitive.cmp(&b.cognitive))
                .then_with(|| a.lines.cmp(&b.lines))
                .then_with(|| a.key().cmp(&b.key()))
        });
        let total = if is_non_additive(m) {
            None
        } else {
            Some(
                vals.iter()
                    .fold(0u128, |acc, &v| acc.saturating_add(v))
                    .min(u64::MAX as u128) as u64,
            )
        };
        let (max_val, worst) = match worst_fn {
            Some(w) => (
                w.metric_value(m).min(u64::MAX as u128) as u64,
                Some(WorstLocation {
                    name: w.name.clone(),
                    file: w.file.clone(),
                    line: w.line,
                }),
            ),
            None => (0, None),
        };
        summary.insert(
            m.to_string(),
            MetricSummary {
                total,
                avg: safe_avg(&vals),
                max: max_val,
                worst,
            },
        );
    }
    summary
}

fn ast_cache_schema() -> &'static str {
    static SCHEMA: std::sync::OnceLock<String> = std::sync::OnceLock::new();
    SCHEMA.get_or_init(|| {
        let analyzer_hash = sha256_hex(include_bytes!("lib.rs"));
        format!("deepmodebot.ast-cache.v1:{}:{}", dmb_core::VERSION, &analyzer_hash[..16])
    })
}

#[derive(Debug, Clone, Serialize, Deserialize)]
struct CachedAstEntry {
    sha256: String,
    is_test: bool,
    sloc: usize,
    summary: Option<FileSummary>,
    functions: Option<Vec<FunctionMetrics>>,
}

#[derive(Debug, Default, Serialize, Deserialize)]
struct AstCacheDisk<T = BTreeMap<String, CachedAstEntry>> {
    schema: String,
    checksum: String,
    entries: T,
}

fn ast_cache_file(resolved_root: &Path, paths: &[String]) -> Option<PathBuf> {
    if !paths.is_empty() || std::env::var("DMB_NO_AST_CACHE").ok().as_deref() == Some("1") {
        return None;
    }
    let rel = ".scratch/code-quality/ast-cache-v1.json";
    let file = resolved_root.join(rel);
    if !cache_location_safe(&file) || !resolved_root.join(".git").exists() {
        return None;
    }
    (dmb_git(resolved_root, &["check-ignore", "-q", "--", rel]).code == 0).then_some(file)
}

fn cache_location_safe(file: &Path) -> bool {
    let Some(dir) = file.parent() else { return false };
    let Some(scratch) = dir.parent() else { return false };
    let valid_or_absent = |path: &Path, is_dir: bool| match fs::symlink_metadata(path) {
        Ok(meta) => if is_dir { meta.is_dir() } else { meta.is_file() },
        Err(err) => err.kind() == std::io::ErrorKind::NotFound,
    };
    fs::symlink_metadata(scratch).is_ok_and(|meta| meta.is_dir())
        && valid_or_absent(dir, true)
        && valid_or_absent(file, false)
}

fn load_ast_cache(cache_path: Option<&Path>) -> BTreeMap<String, CachedAstEntry> {
    let Some(p) = cache_path else {
        return BTreeMap::new();
    };
    fs::read_to_string(p).ok().and_then(|text| {
        let disk: AstCacheDisk<&serde_json::value::RawValue> = serde_json::from_str(&text).ok()?;
        let entries = disk.entries.get();
        if disk.schema != ast_cache_schema() || disk.checksum != sha256_hex(entries.as_bytes()) {
            return None;
        }
        serde_json::from_str(entries).ok()
    }).unwrap_or_default()
}

fn update_ast_cache(
    cache_path: &Path,
    outcomes: &[Option<(String, CachedAstEntry, bool)>],
    previous_count: usize,
) {
    let valid = outcomes.iter().flatten();
    if !valid.clone().any(|(_, _, changed)| *changed) && valid.clone().count() == previous_count {
        return;
    }
    if !cache_location_safe(cache_path) {
        return;
    }
    let rows = valid.map(|(rel, entry, _)| (rel, entry)).collect::<BTreeMap<_, _>>();
    let Ok(entries) = serde_json::value::to_raw_value(&rows) else { return };
    let disk = AstCacheDisk {
        schema: ast_cache_schema().to_string(),
        checksum: sha256_hex(entries.get().as_bytes()),
        entries,
    };
    if let Ok(payload) = serde_json::to_vec(&disk) {
        let _ = dmb_core::paths::atomic_write_bytes(cache_path, &payload);
    }
}

fn build_file_summary(rel: String, is_test: bool, file_sloc: usize, fns: &[FunctionMetrics]) -> FileSummary {
    FileSummary {
        file: rel,
        is_test,
        lines: file_sloc,
        functions: fns.len(),
        cognitive_total: fns.iter().map(|f| f.cognitive).sum(),
        cognitive_max: fns.iter().map(|f| f.cognitive).max().unwrap_or(0),
        cyclomatic_total: fns.iter().map(|f| f.cyclomatic).sum(),
        cyclomatic_max: fns.iter().map(|f| f.cyclomatic).max().unwrap_or(0),
        nesting_max: fns.iter().map(|f| f.nesting).max().unwrap_or(0),
        npath_max: fns.iter().map(|f| f.npath).max().unwrap_or(0),
        exits_total: fns.iter().map(|f| f.exits).sum(),
        trivial_wrappers: fns.iter().filter(|f| f.trivial_wrapper).count(),
    }
}

fn analyze_one_source_file(
    resolved: &Path,
    fp: &Path,
    include_tests: bool,
    prior_cache: Option<&BTreeMap<String, CachedAstEntry>>,
) -> Option<(String, CachedAstEntry, bool)> {
    let rel = fp
        .strip_prefix(resolved)
        .unwrap_or(fp)
        .to_string_lossy()
        .replace('\\', "/");
    if is_skipped_artifact(&rel) {
        return None;
    }
    let is_test = is_test_path(&rel);
    let want_full = !is_test || include_tests;
    let text = read_capped_source_file(fp)?;
    let content_sha = prior_cache.map(|_| sha256_hex(text.as_bytes())).unwrap_or_default();
    if let Some(hit) = prior_cache.and_then(|cache| cache.get(&rel)) {
        if hit.sha256 == content_sha && hit.is_test == is_test
            && (!want_full || (hit.summary.is_some() && hit.functions.is_some()))
        {
            return Some((rel, hit.clone(), false));
        }
    }
    let ext = file_ext_lower(&rel);
    let raw_lines: Vec<&str> = text.lines().collect();
    let file_sloc = count_code_lines(&raw_lines, 1, raw_lines.len(), &ext);
    let (summary, functions) = if want_full {
        let fns = analyze_source(&rel, &text);
        let sum = build_file_summary(rel.clone(), is_test, file_sloc, &fns);
        (Some(sum), Some(fns))
    } else {
        (None, None)
    };
    Some((
        rel,
        CachedAstEntry {
            sha256: content_sha,
            is_test,
            sloc: file_sloc,
            summary,
            functions,
        },
        true,
    ))
}

pub fn analyze_root(root: &Path, paths: &[String], include_tests: bool) -> ScanReport {
    let resolved = real_path(root);
    let files = iter_source_files(&resolved, paths);
    let cache_path = ast_cache_file(&resolved, paths);
    let prior_cache = load_ast_cache(cache_path.as_deref());
    let active_cache = cache_path.as_ref().map(|_| &prior_cache);
    let outcomes = parallel_map(&files, |fp| {
        analyze_one_source_file(&resolved, fp, include_tests, active_cache)
    });

    if let Some(path) = cache_path {
        update_ast_cache(&path, &outcomes, prior_cache.len());
    }
    let mut prod_functions = Vec::new();
    let mut file_summaries = Vec::new();
    let mut prod_files = 0usize;
    let mut prod_lines = 0usize;
    let mut test_files = 0usize;
    let mut test_lines = 0usize;
    for (_, entry, _) in outcomes.into_iter().flatten() {
        if entry.is_test && !include_tests {
            test_files += 1;
            test_lines += entry.sloc;
        } else if let (Some(summary), Some(functions)) = (entry.summary, entry.functions) {
            prod_files += 1;
            prod_lines += summary.lines;
            file_summaries.push(summary);
            prod_functions.extend(functions);
        }
    }

    ScanReport {
        root: resolved.to_string_lossy().replace('\\', "/"),
        overview: OverviewSummary {
            functions: prod_functions.len(),
            files: prod_files,
            lines: prod_lines,
            test_files,
            test_lines,
        },
        complexity: summarize_metrics(&prod_functions, DEFAULT_METRICS),
        erosion: compute_erosion(&prod_functions),
        files: file_summaries,
        functions: prod_functions,
    }
}

fn is_git_repo(root: &Path) -> bool {
    if root.join(".git").exists() {
        return true;
    }
    dmb_git(root, &["rev-parse", "--is-inside-work-tree"]).code == 0
}

fn resolve_base_ref(root: &Path, explicit: Option<&str>) -> Option<String> {
    if let Some(b) = explicit {
        if !b.trim().is_empty() {
            return Some(b.to_string());
        }
    }
    let status = dmb_git(root, &["status", "--porcelain"]);
    if status.code == 0 && !status.stdout.trim().is_empty() {
        let head = dmb_git(root, &["rev-parse", "--verify", "HEAD"]);
        if head.code == 0 {
            return Some("HEAD".to_string());
        }
    }
    for &cand in BRANCH_BASES {
        let mb = dmb_git(root, &["merge-base", "HEAD", cand]);
        if mb.code == 0 && !mb.stdout.trim().is_empty() {
            return Some(mb.stdout.trim().to_string());
        }
    }
    let prev = dmb_git(root, &["rev-parse", "--verify", "HEAD~1"]);
    if prev.code == 0 && !prev.stdout.trim().is_empty() {
        Some(prev.stdout.trim().to_string())
    } else {
        None
    }
}

fn collect_git_nul_paths(root: &Path, args: &[&str], rels: &mut BTreeSet<String>) {
    let res = dmb_git(root, args);
    if res.code != 0 {
        return;
    }
    for entry in res.stdout.split('\0') {
        let t = entry.trim_matches(['\r', '\n']);
        if !t.is_empty() {
            rels.insert(t.to_string());
        }
    }
}

fn changed_files(
    root: &Path,
    base: Option<&str>,
    staged: bool,
    explicit_files: &[String],
) -> Vec<String> {
    if !explicit_files.is_empty() {
        let mut set = BTreeSet::new();
        for p in explicit_files {
            let mut norm = p.trim().replace('\\', "/");
            while let Some(stripped) = norm.strip_prefix("./") {
                norm = stripped.to_string();
            }
            if !norm.is_empty() {
                set.insert(norm);
            }
        }
        return set.into_iter().collect();
    }
    let mut rels = BTreeSet::new();
    if staged {
        collect_git_nul_paths(root, &["diff", "--cached", "--no-renames", "--name-only", "-z"], &mut rels);
    } else {
        let mut untracked = BTreeSet::new();
        std::thread::scope(|scope| {
            scope.spawn(|| {
                collect_git_nul_paths(
                    root,
                    &["ls-files", "--others", "--exclude-standard", "-z"],
                    &mut untracked,
                )
            });
            if let Some(b) = base {
                collect_git_nul_paths(root, &["diff", "--no-renames", "--name-only", "-z", b], &mut rels);
            }
        });
        rels.append(&mut untracked);
    }
    rels.into_iter()
        .filter(|r| !is_skipped_artifact(r) && is_supported_ext(&file_ext_lower(r)))
        .collect()
}

fn read_git_blobs(root: &Path, git_ref: Option<&str>, rels: &[&str]) -> Vec<Option<String>> {
    let mut out = vec![None; rels.len()];
    let Some(r) = git_ref else {
        return out;
    };
    let wanted: Vec<usize> = (0..rels.len()).filter(|&i| !is_skipped_artifact(rels[i])).collect();
    let specs: Vec<String> = wanted.iter().map(|&i| format!("{r}:{}", rels[i])).collect();
    dmb_core::git::for_each_git_blob(root, &specs, MAX_SOURCE_BYTES, |n, content| {
        out[wanted[n]] = content.map(|b| String::from_utf8_lossy(&b).into_owned());
    });
    out
}

fn read_head_sources(root: &Path, rels: &[&str], staged: bool) -> Vec<Option<String>> {
    if staged {
        return read_git_blobs(root, Some(""), rels);
    }
    rels.iter()
        .map(|rel| {
            if is_skipped_artifact(rel) {
                None
            } else {
                read_capped_source_file(&root.join(rel))
            }
        })
        .collect()
}

fn build_diff_headline(
    worse: usize,
    better: usize,
    added: usize,
    removed: usize,
    moved: usize,
    (base_lines, head_lines): (usize, usize),
) -> String {
    if [worse, better, added, removed, moved] == [0; 5] {
        return "No function changed complexity.".to_string();
    }
    let w_part = if worse == 0 {
        "No function got worse".to_string()
    } else {
        format!(
            "{worse} function{} got worse",
            if worse == 1 { "" } else { "s" }
        )
    };
    let mut parts = vec![if better > 0 {
        format!("{w_part}, {better} got better.")
    } else {
        format!("{w_part}.")
    }];
    let arrivals: Vec<String> = [(added, "new"), (removed, "removed"), (moved, "moved")].into_iter()
        .filter(|(count, _)| *count > 0).map(|(count, what)| format!("{count} {what}")).collect();
    if !arrivals.is_empty() {
        parts.push(format!("{}.", arrivals.join(", ")));
    }
    if base_lines != head_lines {
        parts.push(format!(
            "Function lines {} -> {}.",
            fmt_with_commas(base_lines as u128),
            fmt_with_commas(head_lines as u128)
        ));
    }
    parts.join(" ")
}

/// Takes out the functions that left one place and arrived in another with the same name and metrics,
/// and returns their new keys. Each one that left explains one arrival, so a copy still counts as new.
fn take_moved_functions(
    base: &mut HashMap<String, &FunctionMetrics>,
    head: &mut HashMap<String, &FunctionMetrics>,
) -> HashSet<String> {
    let shape = |f: &FunctionMetrics| {
        (f.name.clone(), [f.cognitive, f.cyclomatic, f.nesting, f.exits, f.lines, f.params, f.fan_out], f.npath, f.trivial_wrapper)
    };
    let mut left: HashMap<_, Vec<String>> = HashMap::new();
    for (key, function) in base.iter().filter(|(key, _)| !head.contains_key(*key)) {
        left.entry(shape(function)).or_default().push(key.clone());
    }
    let mut arrived: Vec<String> = head.keys().filter(|key| !base.contains_key(*key)).cloned().collect();
    arrived.sort();
    arrived.retain(|key| {
        let old = left.get_mut(&shape(head[key])).and_then(Vec::pop);
        if let Some(old) = &old {
            base.remove(old);
            head.remove(key);
        }
        old.is_some()
    });
    arrived.into_iter().collect()
}

pub fn compare_function_sets(
    base_fns: &[FunctionMetrics],
    head_fns: &[FunctionMetrics],
) -> DiffReport {
    let mut base_map: HashMap<String, &FunctionMetrics> =
        base_fns.iter().map(|f| (f.key(), f)).collect();
    let mut head_map: HashMap<String, &FunctionMetrics> =
        head_fns.iter().map(|f| (f.key(), f)).collect();
    let moved = take_moved_functions(&mut base_map, &mut head_map);

    let mut changes: Vec<FunctionChange> = Vec::new();
    for (key, after) in &head_map {
        let Some(before) = base_map.get(key) else {
            continue;
        };
        let diffs: Vec<MetricChange> = DIFF_METRICS
            .iter()
            .filter_map(|&m| {
                let b = before.metric_value(m);
                let a = after.metric_value(m);
                (b != a).then(|| MetricChange::new(m, b, a))
            })
            .collect();
        if !diffs.is_empty() {
            changes.push(FunctionChange::from_function(after, diffs));
        }
    }

    let mut worse: Vec<FunctionChange> = changes.iter().filter(|c| c.worse).cloned().collect();
    worse.sort_by(|a, b| {
        cmp_ratio(b.largest_move(), a.largest_move()).then_with(|| a.key.cmp(&b.key))
    });

    let mut better: Vec<FunctionChange> = changes.iter().filter(|c| !c.worse).cloned().collect();
    better.sort_by(|a, b| {
        cmp_ratio(b.largest_move(), a.largest_move()).then_with(|| a.key.cmp(&b.key))
    });

    let mut added: Vec<FunctionMetrics> = head_map
        .iter()
        .filter(|(k, _)| !base_map.contains_key(*k))
        .map(|(_, &f)| f.clone())
        .collect();
    added.sort_by(|a, b| {
        b.cognitive
            .cmp(&a.cognitive)
            .then_with(|| b.lines.cmp(&a.lines))
            .then_with(|| a.key().cmp(&b.key()))
    });

    let mut removed: Vec<String> = base_map
        .keys()
        .filter(|k| !head_map.contains_key(*k))
        .cloned()
        .collect();
    removed.sort();

    let sig_worse: Vec<FunctionChange> =
        worse.iter().filter(|c| c.significant).cloned().collect();
    let sig_better: Vec<FunctionChange> =
        better.iter().filter(|c| c.significant).cloned().collect();
    let blocking_worse: Vec<FunctionChange> =
        worse.iter().filter(|c| c.blocking).cloned().collect();

    let added_outliers: Vec<FunctionMetrics> = added
        .iter()
        .filter(|f| f.cognitive >= OUTLIER_COGNITIVE || f.nesting >= OUTLIER_NESTING)
        .cloned()
        .collect();
    let blocking_outliers: Vec<FunctionMetrics> = added
        .iter()
        .filter(|f| f.cognitive >= BLOCK_OUTLIER_COGNITIVE || f.nesting >= BLOCK_OUTLIER_NESTING)
        .cloned()
        .collect();

    let moved_count = moved.len();
    let known_wrapper_keys: HashSet<String> = base_fns
        .iter()
        .filter(|f| f.trivial_wrapper)
        .map(FunctionMetrics::key)
        .chain(moved)
        .collect();
    let new_trivial_wrappers: Vec<FunctionMetrics> = head_fns
        .iter()
        .filter(|f| f.trivial_wrapper && !known_wrapper_keys.contains(&f.key()))
        .cloned()
        .collect();

    let base_lines: usize = base_fns.iter().map(|f| f.lines).sum();
    let head_lines: usize = head_fns.iter().map(|f| f.lines).sum();
    let base_erosion = compute_erosion(base_fns);
    let head_erosion = compute_erosion(head_fns);
    let has_function_delta = !worse.is_empty()
        || !better.is_empty()
        || !added.is_empty()
        || !removed.is_empty()
        || moved_count > 0
        || !new_trivial_wrappers.is_empty();
    let headline = build_diff_headline(
        worse.len(),
        better.len(),
        added.len(),
        removed.len(),
        moved_count,
        (base_lines, head_lines),
    );

    DiffReport {
        root: String::new(),
        base: None,
        files_compared: Vec::new(),
        headline,
        base_lines,
        head_lines,
        has_function_delta,
        worse,
        significant_worse: sig_worse,
        blocking_worse,
        better,
        significant_better: sig_better,
        added,
        added_outliers,
        blocking_outliers,
        new_trivial_wrappers,
        removed,
        erosion_before: base_erosion,
        erosion_after: head_erosion,
    }
}

pub fn diff_repo(
    root: &Path,
    base: Option<&str>,
    staged: bool,
    explicit_files: &[String],
    include_tests: bool,
) -> DiffReport {
    let resolved = real_path(root);
    let resolved_base = resolve_base_ref(&resolved, base);
    let mut files = changed_files(&resolved, resolved_base.as_deref(), staged, explicit_files);
    if !include_tests {
        files.retain(|f| !is_test_path(f));
    }
    let rel_refs: Vec<&str> = files.iter().map(String::as_str).collect();
    let base_blobs = read_git_blobs(&resolved, resolved_base.as_deref(), &rel_refs);
    let head_blobs = read_head_sources(&resolved, &rel_refs, staged);
    let mut base_fns = Vec::new();
    let mut head_fns = Vec::new();
    for (rel, (b_opt, h_opt)) in files
        .iter()
        .zip(base_blobs.into_iter().zip(head_blobs))
    {
        if let Some(b_src) = b_opt {
            base_fns.extend(analyze_source(rel, &b_src));
        }
        if let Some(h_src) = h_opt {
            head_fns.extend(analyze_source(rel, &h_src));
        }
    }
    let mut report = compare_function_sets(&base_fns, &head_fns);
    report.root = resolved.to_string_lossy().replace('\\', "/");
    report.base = resolved_base;
    report.files_compared = files;
    report
}

// ---------------------------------------------------------------------------
// Formatting (CLI overview, --files, --functions, diff markdown & brief)
// ---------------------------------------------------------------------------

pub fn format_overview(report: &ScanReport, metrics: &[String]) -> String {
    let ov = &report.overview;
    let er = &report.erosion;
    let mut lines = vec![
        "Overview".to_string(),
        format!("  functions   {}", fmt_with_commas(ov.functions as u128)),
        format!("  files       {}", fmt_with_commas(ov.files as u128)),
        format!("  lines       {}", fmt_with_commas(ov.lines as u128)),
        format!("  test files  {}", fmt_with_commas(ov.test_files as u128)),
        format!("  test lines  {}", fmt_with_commas(ov.test_lines as u128)),
        String::new(),
        "Complexity".to_string(),
        format!("  {:<12} {:>8} {:>10} {:>10}  worst", "metric", "total", "avg", "max"),
    ];
    for m in metrics {
        let Some(row) = report.complexity.get(m) else {
            continue;
        };
        let tot = match row.total {
            None => "-".to_string(),
            Some(v) => fmt_int(v as u128),
        };
        let loc = match &row.worst {
            Some(w) => format!("{}  {}:{}", w.name, w.file, w.line),
            None => "-".to_string(),
        };
        lines.push(format!(
            "  {:<12} {:>8} {:>10} {:>10}  {}",
            m,
            tot,
            fmt_avg(row.avg),
            fmt_int(row.max as u128),
            loc
        ));
    }
    lines.push(String::new());
    lines.push("Erosion & Anti-Gaming (directional; do not hill-climb)".to_string());
    lines.push(format!(
        "  high-CC mass (CC>{HIGH_CC_THRESHOLD})  {:.1}% (mass={:.1})",
        er.high_cc_mass_pct, er.mass_cc
    ));
    lines.push(format!(
        "  top-20% cognitive    {:.1}%",
        er.top20_cognitive_share_pct
    ));
    lines.push(format!(
        "  trivial wrappers     {} (tiny <=3L fns: {:.1}%)",
        er.trivial_wrappers_count, er.tiny_functions_pct
    ));
    lines.push(String::new());
    lines.push("More detail: --files, --functions [PATHS...], or `diff --base <ref>`".to_string());
    lines.join("\n")
}

pub fn format_functions(
    report: &ScanReport,
    metrics: &[String],
    show_all: bool,
    top: usize,
) -> String {
    let primary = metrics.first().map(String::as_str).unwrap_or("cognitive");
    let mut fns: Vec<&FunctionMetrics> = report.functions.iter().collect();
    fns.sort_by(|a, b| {
        b.metric_value(primary)
            .cmp(&a.metric_value(primary))
            .then_with(|| b.cognitive.cmp(&a.cognitive))
            .then_with(|| b.lines.cmp(&a.lines))
            .then_with(|| a.key().cmp(&b.key()))
    });
    let total = fns.len();
    let shown: Vec<&FunctionMetrics> = if show_all {
        fns
    } else {
        fns.into_iter().take(top).collect()
    };
    let header_cols = metrics
        .iter()
        .map(|m| format!("{m:>10}"))
        .collect::<Vec<_>>()
        .join("  ");
    let mut lines = vec![
        format!("Functions, worst {primary} first ({} of {total})", shown.len()),
        format!("  {header_cols}  {:<32}  location", "function"),
    ];
    for fn_m in &shown {
        let vals = metrics
            .iter()
            .map(|m| format!("{:>10}", fmt_int(fn_m.metric_value(m))))
            .collect::<Vec<_>>()
            .join("  ");
        let flag = if fn_m.trivial_wrapper { " [wrapper]" } else { "" };
        lines.push(format!(
            "  {vals}  {:<32}  {}:{}{flag}",
            fn_m.name, fn_m.file, fn_m.line
        ));
    }
    if shown.is_empty() {
        lines.push("  (no functions found)".to_string());
    }
    lines.join("\n")
}

pub fn format_files(report: &ScanReport, show_all: bool, top: usize) -> String {
    let mut rows: Vec<&FileSummary> = report.files.iter().collect();
    rows.sort_by(|a, b| {
        b.cognitive_max
            .cmp(&a.cognitive_max)
            .then_with(|| b.cognitive_total.cmp(&a.cognitive_total))
            .then_with(|| a.file.cmp(&b.file))
    });
    let total = rows.len();
    let shown: Vec<&FileSummary> = if show_all {
        rows
    } else {
        rows.into_iter().take(top).collect()
    };
    let mut lines = vec![
        format!(
            "Files, worst max-cognitive first ({} of {total})",
            shown.len()
        ),
        format!(
            "  {:>7}  {:>7}  {:>7}  {:>4}  {:>4}  {:>6}  {:>4}  file",
            "max_cog", "tot_cog", "max_cyc", "nest", "fns", "lines", "wrap"
        ),
    ];
    for r in &shown {
        lines.push(format!(
            "  {:>7}  {:>7}  {:>7}  {:>4}  {:>4}  {:>6}  {:>4}  {}",
            r.cognitive_max,
            r.cognitive_total,
            r.cyclomatic_max,
            r.nesting_max,
            r.functions,
            r.lines,
            r.trivial_wrappers,
            r.file
        ));
    }
    if shown.is_empty() {
        lines.push("  (no files found)".to_string());
    }
    lines.join("\n")
}

pub fn format_diff_markdown(diff: &DiffReport, max_rows: usize) -> String {
    let mut lines = vec![
        "### Code Quality Delta".to_string(),
        String::new(),
        diff.headline.clone(),
        String::new(),
    ];
    if !diff.significant_worse.is_empty()
        || !diff.significant_better.is_empty()
        || !diff.added_outliers.is_empty()
    {
        lines.push("| Function | Location | Change |".to_string());
        lines.push("| --- | --- | --- |".to_string());
        for item in diff.significant_worse.iter().take(max_rows) {
            let ch = item
                .changes
                .iter()
                .map(MetricChange::label)
                .collect::<Vec<_>>()
                .join(", ");
            lines.push(format!(
                "| `{}` | `{}:{}` | **Worse**: {ch} |",
                item.name, item.file, item.line
            ));
        }
        for fn_m in diff.added_outliers.iter().take(max_rows) {
            lines.push(format!(
                "| `{}` | `{}:{}` | **New outlier**: cognitive {}, cyclomatic {}, nesting {}, lines {} |",
                fn_m.name, fn_m.file, fn_m.line, fn_m.cognitive, fn_m.cyclomatic, fn_m.nesting, fn_m.lines
            ));
        }
        for item in diff.significant_better.iter().take(max_rows) {
            let ch = item
                .changes
                .iter()
                .map(MetricChange::label)
                .collect::<Vec<_>>()
                .join(", ");
            lines.push(format!(
                "| `{}` | `{}:{}` | **Better**: {ch} |",
                item.name, item.file, item.line
            ));
        }
        lines.push(String::new());
    }
    lines.push(format!(
        "- High-CC mass (CC>{HIGH_CC_THRESHOLD}): `{:.1}%` -> `{:.1}%` | Trivial wrappers: `{}` -> `{}`",
        diff.erosion_before.high_cc_mass_pct,
        diff.erosion_after.high_cc_mass_pct,
        diff.erosion_before.trivial_wrappers_count,
        diff.erosion_after.trivial_wrappers_count
    ));
    lines.push("- Guidance: metrics point at code worth a second look; do not hill-climb numbers or fragment functions into trivial wrappers.".to_string());
    lines.join("\n")
}

pub fn format_brief_summary(diff: &DiffReport, acks: &[AckEntry]) -> String {
    if diff.files_compared.is_empty() {
        return String::new();
    }
    let has_signal = !diff.significant_worse.is_empty()
        || !diff.added_outliers.is_empty()
        || !diff.new_trivial_wrappers.is_empty();
    let base_text = if !has_signal && diff.significant_better.is_empty() {
        format!(
            "Code Quality Delta: {} (no significant complexity regressions; high-CC mass {:.1}%).",
            diff.headline, diff.erosion_after.high_cc_mass_pct
        )
    } else {
        format_diff_markdown(diff, 8)
    };
    if acks.is_empty() {
        return base_text;
    }
    let mut ack_lines = vec![
        String::new(),
        "### Acknowledged Complexity Tradeoffs (Prosecutor audit required)".to_string(),
    ];
    for item in acks {
        ack_lines.push(format!(
            "- `{}` (cognitive={}, cyclomatic={}, nesting={}): {}",
            item.fn_key,
            item.metrics.cognitive,
            item.metrics.cyclomatic,
            item.metrics.nesting,
            item.reason
        ));
    }
    format!("{base_text}\n{}", ack_lines.join("\n"))
}

// ---------------------------------------------------------------------------
// Fail-Closed Enforcement: Receipts, Justified Acks, Verdict & Hook Check
// ---------------------------------------------------------------------------

fn is_symlink(path: &Path) -> bool {
    fs::symlink_metadata(path)
        .map(|m| m.file_type().is_symlink())
        .unwrap_or(false)
}

pub fn code_quality_enabled(root: &Path) -> bool {
    if let Ok(v) = std::env::var("DEEPMODEBOT_CODE_QUALITY") {
        let low = v.trim().to_ascii_lowercase();
        if matches!(low.as_str(), "0" | "false" | "off") {
            return false;
        }
    }
    let cfg_path = root.join(".deepmodebot.json");
    if cfg_path.is_file() && !is_symlink(&cfg_path) {
        if let Ok(raw) = fs::read_to_string(&cfg_path) {
            if let Ok(val) = serde_json::from_str::<Value>(&raw) {
                if val.get("codeQuality").and_then(Value::as_bool) == Some(false) {
                    return false;
                }
            }
        }
    }
    true
}

fn state_dir(root: &Path, create: bool) -> Result<PathBuf, String> {
    if is_symlink(root) {
        return Err(format!("refusing symlinked root: {}", root.display()));
    }
    let scratch = root.join(".scratch");
    if is_symlink(&scratch) {
        return Err(format!(
            "refusing symlinked .scratch dir: {}",
            scratch.display()
        ));
    }
    let cq_dir = scratch.join("code-quality");
    if is_symlink(&cq_dir) {
        return Err(format!(
            "refusing symlinked code-quality dir: {}",
            cq_dir.display()
        ));
    }
    if create {
        fs::create_dir_all(&scratch).map_err(|e| format!("mkdir .scratch: {e}"))?;
        let gi = scratch.join(".gitignore");
        if !gi.exists() {
            let _ = fs::write(&gi, "*\n");
        }
        fs::create_dir_all(&cq_dir).map_err(|e| format!("mkdir code-quality: {e}"))?;
    }
    Ok(cq_dir)
}

fn sha256_text(text: Option<&str>) -> String {
    let Some(s) = text else {
        return "MISSING".to_string();
    };
    let norm = s.replace("\r\n", "\n");
    sha256_hex(norm.as_bytes())
}

fn compute_code_tree_sha(
    root: &Path,
    base: Option<&str>,
    files: &[String],
    staged: bool,
) -> String {
    let mut sorted: Vec<&str> = files.iter().map(String::as_str).collect();
    sorted.sort_unstable();
    let checkout = real_path(root);
    let revision = base.map(|reference| {
        dmb_git(root, &["rev-parse", "--verify", "--end-of-options", reference]).stdout
    }).unwrap_or_default();
    let mut buf = format!("checkout:{checkout:?}\nbase:{}\nmode:{}\n",
        revision.trim(), if staged { "staged" } else { "worktree" });
    let base_blobs = read_git_blobs(root, base, &sorted);
    let head_blobs = read_head_sources(root, &sorted, staged);
    for (rel, (b_src, h_src)) in sorted
        .into_iter()
        .zip(base_blobs.into_iter().zip(head_blobs))
    {
        let b_hash = sha256_text(b_src.as_deref());
        let h_hash = sha256_text(h_src.as_deref());
        buf.push_str(&format!("{rel}|{b_hash}|{h_hash}\n"));
    }
    sha256_hex(buf.as_bytes())
}

fn staged_differs_from_worktree(root: &Path, include_tests: bool) -> bool {
    let mut staged_files = changed_files(root, None, true, &[]);
    if !include_tests {
        staged_files.retain(|f| !is_test_path(f));
    }
    let rel_refs: Vec<&str> = staged_files.iter().map(String::as_str).collect();
    let idx_blobs = read_head_sources(root, &rel_refs, true);
    let wt_blobs = read_head_sources(root, &rel_refs, false);
    for (idx_opt, wt_opt) in idx_blobs.into_iter().zip(wt_blobs) {
        let idx_src = idx_opt.unwrap_or_default().replace("\r\n", "\n");
        let wt_src = wt_opt.unwrap_or_default().replace("\r\n", "\n");
        if idx_src != wt_src {
            return true;
        }
    }
    false
}

fn receipt_digest(
    code_tree_sha: &str,
    mode: &str,
    staged: bool,
    base: &str,
    files: &[String],
) -> String {
    let mut sorted: Vec<&str> = files.iter().map(String::as_str).collect();
    sorted.sort_unstable();
    let files_json = json_array_ascii(&sorted);
    let payload = format!(
        "dmb-cq-receipt-v1|{code_tree_sha}|{mode}|{}|{base}|{files_json}",
        usize::from(staged)
    );
    sha256_hex(payload.as_bytes())
}

fn ack_digest(fn_key: &str, metrics: &DiffMetricValues, reason: &str) -> String {
    let m_json = format!(
        "{{\"cognitive\":{},\"cyclomatic\":{},\"exits\":{},\"nesting\":{},\"npath\":{}}}",
        metrics.cognitive, metrics.cyclomatic, metrics.exits, metrics.nesting, metrics.npath
    );
    let payload = format!("dmb-cq-ack-v1|{fn_key}|{m_json}|{reason}");
    sha256_hex(payload.as_bytes())
}

pub fn record_receipt(
    root: &Path,
    diff: &DiffReport,
    mode: &str,
    staged: bool,
) -> Result<Option<Receipt>, String> {
    let resolved = real_path(root);
    if diff.files_compared.is_empty() || !is_git_repo(&resolved) {
        return Ok(None);
    }
    let tree_sha = compute_code_tree_sha(&resolved, diff.base.as_deref(), &diff.files_compared, staged);
    write_receipt(&resolved, diff, mode, staged, tree_sha).map(Some)
}

fn write_receipt(
    root: &Path,
    diff: &DiffReport,
    mode: &str,
    staged: bool,
    tree_sha: String,
) -> Result<Receipt, String> {
    let mut files = diff.files_compared.clone();
    files.sort();
    let base = diff.base.clone().unwrap_or_default();
    let digest = receipt_digest(&tree_sha, mode, staged, &base, &files);
    let receipt = Receipt {
        version: 1,
        mode: mode.to_string(),
        staged,
        base,
        files_compared: files,
        code_tree_sha: tree_sha,
        has_function_delta: diff.has_function_delta,
        blocking_worse_count: diff.blocking_worse.len(),
        blocking_outliers_count: diff.blocking_outliers.len(),
        new_trivial_wrappers_count: diff.new_trivial_wrappers.len(),
        observed_utc: now_iso8601(),
        receipt_sha256: digest,
    };
    let dir = state_dir(root, true)?;
    let path = dir.join("receipt.json");
    if is_symlink(&path) {
        return Err(format!("refusing symlinked receipt: {}", path.display()));
    }
    let serialized =
        serde_json::to_string_pretty(&receipt).map_err(|e| format!("serialize receipt: {e}"))?;
    atomic_write_text(&path, &format!("{serialized}\n"))
        .map_err(|e| format!("write receipt: {e}"))?;
    Ok(receipt)
}

fn load_receipt(root: &Path) -> (Option<Receipt>, bool) {
    let Ok(cq_dir) = state_dir(root, false) else {
        return (None, true);
    };
    let path = cq_dir.join("receipt.json");
    if is_symlink(&path) {
        return (None, true);
    }
    if !path.is_file() {
        return (None, false);
    }
    let Ok(raw) = fs::read_to_string(&path) else {
        return (None, true);
    };
    let Ok(data) = serde_json::from_str::<Receipt>(&raw) else {
        return (None, true);
    };
    let expected = receipt_digest(
        &data.code_tree_sha,
        &data.mode,
        data.staged,
        &data.base,
        &data.files_compared,
    );
    if data.receipt_sha256 != expected {
        return (None, true);
    }
    (Some(data), false)
}

fn validate_ack_reason(reason: &str) -> Result<String, String> {
    let clean = reason
        .split_whitespace()
        .collect::<Vec<_>>()
        .join(" ")
        .trim()
        .to_string();
    if clean.chars().count() < MIN_ACK_REASON_CHARS {
        return Err(format!(
            "ack --reason must explain the concrete engineering tradeoff (at least {MIN_ACK_REASON_CHARS} characters)."
        ));
    }
    if ack_vague_re().is_match(&clean) {
        return Err(format!(
            "vague boilerplate ack --reason rejected ({clean:?}); state the concrete invariant or tradeoff."
        ));
    }
    let distinct_words: HashSet<String> = word_re()
        .find_iter(&clean)
        .map(|m| m.as_str().to_ascii_lowercase())
        .collect();
    if distinct_words.len() < 3 {
        return Err(
            "ack --reason must contain a concrete tradeoff explanation (at least 3 distinct words)."
                .to_string(),
        );
    }
    Ok(clean)
}

pub fn load_acks(root: &Path) -> (BTreeMap<String, AckEntry>, bool) {
    let Ok(cq_dir) = state_dir(root, false) else {
        return (BTreeMap::new(), true);
    };
    let path = cq_dir.join("acks.json");
    if is_symlink(&path) {
        return (BTreeMap::new(), true);
    }
    if !path.is_file() {
        return (BTreeMap::new(), false);
    }
    let Ok(raw) = fs::read_to_string(&path) else {
        return (BTreeMap::new(), true);
    };
    let Ok(root_val) = serde_json::from_str::<Value>(&raw) else {
        return (BTreeMap::new(), true);
    };
    let Some(acks_obj) = root_val.get("acks").and_then(Value::as_object) else {
        return (BTreeMap::new(), true);
    };
    let mut valid = BTreeMap::new();
    for (key, entry_val) in acks_obj {
        let Some(obj) = entry_val.as_object() else {
            return (BTreeMap::new(), true);
        };
        if obj.get("fn_key").and_then(Value::as_str) != Some(key.as_str()) {
            return (BTreeMap::new(), true);
        }
        let Some(metrics_val) = obj.get("metrics") else {
            return (BTreeMap::new(), true);
        };
        let Some(metrics) = DiffMetricValues::from_value(metrics_val) else {
            return (BTreeMap::new(), true);
        };
        let reason = obj
            .get("reason")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        if validate_ack_reason(&reason).is_err() {
            return (BTreeMap::new(), true);
        }
        let saved_sha = obj
            .get("ack_sha256")
            .and_then(Value::as_str)
            .unwrap_or("");
        if saved_sha != ack_digest(key, &metrics, &reason) {
            return (BTreeMap::new(), true);
        }
        let entry = AckEntry {
            fn_key: key.clone(),
            file: obj
                .get("file")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            name: obj
                .get("name")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            line: obj.get("line").and_then(Value::as_u64).unwrap_or(0) as usize,
            metrics,
            reason,
            acked_utc: obj
                .get("acked_utc")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string(),
            ack_sha256: saved_sha.to_string(),
        };
        valid.insert(key.clone(), entry);
    }
    (valid, false)
}

#[derive(Clone)]
struct SelectableCandidate {
    key: String,
    file: String,
    name: String,
    line: usize,
    metrics: DiffMetricValues,
}

fn match_selector(
    selector: &str,
    items: &[SelectableCandidate],
) -> Result<Option<SelectableCandidate>, String> {
    let norm = selector.trim().replace('\\', "/");
    if let Some(exact) = items.iter().find(|it| it.key == norm) {
        return Ok(Some(exact.clone()));
    }
    let mut by_name: Vec<&SelectableCandidate> =
        items.iter().filter(|it| it.name == norm).collect();
    // Deduplicate by key (e.g. a function present in both blocking_worse and significant_worse)
    let mut seen_keys = HashSet::new();
    by_name.retain(|it| seen_keys.insert(it.key.clone()));
    if by_name.len() == 1 {
        return Ok(Some(by_name[0].clone()));
    }
    if by_name.len() > 1 {
        let keys = by_name
            .iter()
            .map(|it| it.key.as_str())
            .collect::<Vec<_>>()
            .join(", ");
        return Err(format!(
            "ambiguous --fn {selector:?}; specify full key: {keys}"
        ));
    }
    Ok(None)
}

pub fn record_ack(
    root: &Path,
    fn_selector: &str,
    reason: &str,
    base: Option<&str>,
    staged: bool,
) -> Result<AckEntry, String> {
    record_ack_with_files(root, fn_selector, reason, base, staged, &[])
}

pub fn record_ack_with_files(
    root: &Path,
    fn_selector: &str,
    reason: &str,
    base: Option<&str>,
    staged: bool,
    explicit_files: &[String],
) -> Result<AckEntry, String> {
    let resolved = real_path(root);
    let clean_reason = validate_ack_reason(reason)?;
    let diff = diff_repo(&resolved, base, staged, explicit_files, false);
    let wrapper_cands: Vec<SelectableCandidate> = diff
        .new_trivial_wrappers
        .iter()
        .map(|w| SelectableCandidate {
            key: w.key(),
            file: w.file.clone(),
            name: w.name.clone(),
            line: w.line,
            metrics: w.diff_metrics(),
        })
        .collect();
    if match_selector(fn_selector, &wrapper_cands)?.is_some() {
        return Err(format!(
            "trivial pass-through wrapper {fn_selector:?} cannot be acknowledged; inline it or extract a cohesive helper with real logic."
        ));
    }

    let mut candidates = Vec::new();
    for c in diff
        .blocking_worse
        .iter()
        .chain(diff.significant_worse.iter())
    {
        candidates.push(SelectableCandidate {
            key: c.key.clone(),
            file: c.file.clone(),
            name: c.name.clone(),
            line: c.line,
            metrics: c.metrics.clone(),
        });
    }
    for f in diff
        .blocking_outliers
        .iter()
        .chain(diff.added_outliers.iter())
    {
        candidates.push(SelectableCandidate {
            key: f.key(),
            file: f.file.clone(),
            name: f.name.clone(),
            line: f.line,
            metrics: f.diff_metrics(),
        });
    }
    let Some(target) = match_selector(fn_selector, &candidates)? else {
        let mut avail: Vec<String> = candidates
            .iter()
            .map(|c| c.key.clone())
            .collect::<BTreeSet<_>>()
            .into_iter()
            .collect();
        avail.truncate(8);
        let hint = if avail.is_empty() {
            " (no regressions or outliers in current diff)".to_string()
        } else {
            format!(" (current candidates: {})", avail.join(", "))
        };
        return Err(format!(
            "function {fn_selector:?} not found in current complexity regressions/outliers{hint}"
        ));
    };

    let (mut acks, tampered) = load_acks(&resolved);
    if tampered {
        acks.clear();
    }
    let sha = ack_digest(&target.key, &target.metrics, &clean_reason);
    let entry = AckEntry {
        fn_key: target.key.clone(),
        file: target.file,
        name: target.name,
        line: target.line,
        metrics: target.metrics,
        reason: clean_reason,
        acked_utc: now_iso8601(),
        ack_sha256: sha,
    };
    acks.insert(target.key, entry.clone());

    let dir = state_dir(&resolved, true)?;
    let acks_path = dir.join("acks.json");
    if is_symlink(&acks_path) {
        return Err(format!(
            "refusing symlinked acks file: {}",
            acks_path.display()
        ));
    }
    let payload = json!({
        "version": 1,
        "acks": acks,
    });
    let serialized =
        serde_json::to_string_pretty(&payload).map_err(|e| format!("serialize acks: {e}"))?;
    atomic_write_text(&acks_path, &format!("{serialized}\n"))
        .map_err(|e| format!("write acks: {e}"))?;
    let _ = record_receipt(&resolved, &diff, "ack", staged)?;
    Ok(entry)
}

fn check_receipt_freshness(
    root: &Path,
    live_tree_sha: &str,
    eval_staged: bool,
) -> (bool, String) {
    let (receipt, tampered) = load_receipt(root);
    if tampered {
        return (
            false,
            "Anti-tamper: `.scratch/code-quality/receipt.json` failed integrity verification."
                .to_string(),
        );
    }
    let Some(rcpt) = receipt else {
        return (
            false,
            "Missing fresh code-quality receipt for changed production functions.".to_string(),
        );
    };
    if rcpt.code_tree_sha != live_tree_sha {
        let kind = if eval_staged {
            "staged index"
        } else {
            "working tree"
        };
        return (
            false,
            format!(
                "Stale code-quality receipt: production code in {kind} changed after the last `dmb gate quality` run."
            ),
        );
    }
    (true, String::new())
}

#[allow(clippy::too_many_arguments)]
fn format_gate_block_reason(
    eval_staged: bool,
    receipt_issue: &str,
    acks_tampered: bool,
    wrappers: &[FunctionMetrics],
    unacked_worse: &[FunctionChange],
    unacked_outliers: &[FunctionMetrics],
    stale_items: &[StaleAckItem],
) -> String {
    let mut lines = vec!["deepmodebot code-quality gate blocked:".to_string()];
    let staged_flag = if eval_staged { " --staged" } else { "" };
    if acks_tampered {
        lines.push(
            "- Anti-tamper: `.scratch/code-quality/acks.json` failed integrity verification. Re-record justifications via `dmb gate quality ack`."
                .to_string(),
        );
    }
    for w in wrappers.iter().take(5) {
        lines.push(format!(
            "- Hard block (anti-gaming trivial wrapper): `{}` ({}:{}) is a pass-through forwarding wrapper. Inline it or replace with cohesive logic (cannot be acknowledged).",
            w.key(), w.file, w.line
        ));
    }
    for item in unacked_worse.iter().take(5) {
        let deltas = item
            .changes
            .iter()
            .map(|c| {
                format!(
                    "{} {}->{}",
                    c.metric,
                    fmt_int(c.before as u128),
                    fmt_int(c.after as u128)
                )
            })
            .collect::<Vec<_>>()
            .join(", ");
        lines.push(format!(
            "- Unacked regression: `{}` ({}:{}): {deltas}",
            item.key, item.file, item.line
        ));
    }
    for fn_m in unacked_outliers.iter().take(5) {
        lines.push(format!(
            "- Unacked severe outlier: `{}` ({}:{}): cognitive={}, cyclomatic={}, nesting={}, lines={}",
            fn_m.key(), fn_m.file, fn_m.line, fn_m.cognitive, fn_m.cyclomatic, fn_m.nesting, fn_m.lines
        ));
    }
    for item in stale_items.iter().take(5) {
        lines.push(format!(
            "- Stale ack (function worsened after acknowledgement): `{}` ({}:{})",
            item.key(),
            item.file(),
            item.line()
        ));
    }
    if !receipt_issue.is_empty() {
        lines.push(format!("- {receipt_issue}"));
    }
    let sample_key = unacked_worse
        .first()
        .map(|c| c.key.clone())
        .or_else(|| unacked_outliers.first().map(FunctionMetrics::key))
        .or_else(|| stale_items.first().map(StaleAckItem::key));
    if let Some(sample) = sample_key {
        lines.push(format!(
            "Fix: Simplify the hotspot(s) and re-run `dmb gate quality diff --root .{staged_flag}`, OR justify an irreducible tradeoff via `dmb gate quality ack --root .{staged_flag} --fn \"{sample}\" --reason \"<concrete tradeoff>\"`."
        ));
    } else if !receipt_issue.is_empty() {
        lines.push(format!(
            "Fix: Run `dmb gate quality diff --root .{staged_flag}` and inspect the complexity delta before continuing."
        ));
    }
    lines.join("\n")
}

pub fn evaluate_gate(
    root: &Path,
    base: Option<&str>,
    staged: bool,
    explicit_files: &[String],
    require_receipt: bool,
    check_staged_mismatch: bool,
) -> GateVerdict {
    evaluate_gate_full(
        root,
        base,
        staged,
        explicit_files,
        require_receipt,
        check_staged_mismatch,
        false,
    )
}

pub fn evaluate_gate_full(
    root: &Path,
    base: Option<&str>,
    staged: bool,
    explicit_files: &[String],
    require_receipt: bool,
    check_staged_mismatch: bool,
    include_tests: bool,
) -> GateVerdict {
    let resolved = real_path(root);
    if explicit_files.is_empty() && !is_git_repo(&resolved) {
        return GateVerdict {
            passed: true,
            block: false,
            verdict: "NOT_GIT_REPO".to_string(),
            status: String::new(),
            reason: String::new(),
            staged_checked: false,
            code_tree_sha: String::new(),
            receipt_fresh: true,
            acks_tampered: false,
            new_trivial_wrappers: Vec::new(),
            unacked_regressions: Vec::new(),
            unacked_outliers: Vec::new(),
            stale_acks: Vec::new(),
            acked: Vec::new(),
            diff: None,
        };
    }

    let eval_staged = staged
        || (check_staged_mismatch
            && explicit_files.is_empty()
            && staged_differs_from_worktree(&resolved, include_tests));
    let diff = diff_repo(&resolved, base, eval_staged, explicit_files, include_tests);
    if diff.files_compared.is_empty() {
        return GateVerdict {
            passed: true,
            block: false,
            verdict: "NO_CODE_CHANGES".to_string(),
            status: String::new(),
            reason: String::new(),
            staged_checked: eval_staged,
            code_tree_sha: String::new(),
            receipt_fresh: true,
            acks_tampered: false,
            new_trivial_wrappers: Vec::new(),
            unacked_regressions: Vec::new(),
            unacked_outliers: Vec::new(),
            stale_acks: Vec::new(),
            acked: Vec::new(),
            diff: Some(diff),
        };
    }
    if !diff.has_function_delta {
        return GateVerdict {
            passed: true,
            block: false,
            verdict: "NO_FUNCTION_CHANGES".to_string(),
            status: String::new(),
            reason: String::new(),
            staged_checked: eval_staged,
            code_tree_sha: String::new(),
            receipt_fresh: true,
            acks_tampered: false,
            new_trivial_wrappers: Vec::new(),
            unacked_regressions: Vec::new(),
            unacked_outliers: Vec::new(),
            stale_acks: Vec::new(),
            acked: Vec::new(),
            diff: Some(diff),
        };
    }

    let live_sha = compute_code_tree_sha(
        &resolved,
        diff.base.as_deref(),
        &diff.files_compared,
        eval_staged,
    );
    let (acks, acks_tampered) = load_acks(&resolved);

    let mut unacked_worse = Vec::new();
    let mut stale_items = Vec::new();
    let mut acked_list = Vec::new();
    for item in &diff.blocking_worse {
        match acks.get(&item.key) {
            None => unacked_worse.push(item.clone()),
            Some(saved) if saved.metrics.covers(&item.metrics) => acked_list.push(saved.clone()),
            Some(_) => stale_items.push(StaleAckItem::Change(item.clone())),
        }
    }

    let mut unacked_outliers = Vec::new();
    for fn_m in &diff.blocking_outliers {
        let key = fn_m.key();
        let m = fn_m.diff_metrics();
        match acks.get(&key) {
            None => unacked_outliers.push(fn_m.clone()),
            Some(saved) if saved.metrics.covers(&m) => acked_list.push(saved.clone()),
            Some(_) => stale_items.push(StaleAckItem::Outlier(fn_m.clone())),
        }
    }

    let wrappers = diff.new_trivial_wrappers.clone();
    let (receipt_fresh, receipt_issue) = if require_receipt {
        check_receipt_freshness(&resolved, &live_sha, eval_staged)
    } else {
        (true, String::new())
    };

    let blocked = acks_tampered
        || !wrappers.is_empty()
        || !unacked_worse.is_empty()
        || !unacked_outliers.is_empty()
        || !stale_items.is_empty()
        || !receipt_fresh;

    let reason = if blocked {
        format_gate_block_reason(
            eval_staged,
            &receipt_issue,
            acks_tampered,
            &wrappers,
            &unacked_worse,
            &unacked_outliers,
            &stale_items,
        )
    } else {
        String::new()
    };

    let verdict_code = if !blocked {
        "CODE_QUALITY_PASSED"
    } else if !wrappers.is_empty() {
        "TRIVIAL_WRAPPER_BLOCKED"
    } else if !unacked_worse.is_empty() || !unacked_outliers.is_empty() || !stale_items.is_empty() {
        "UNACKED_COMPLEXITY"
    } else {
        "RECEIPT_REQUIRED"
    };
    let status = if !blocked {
        "cq ok".to_string()
    } else {
        format!("cq blocked ({})", verdict_code.to_ascii_lowercase())
    };

    GateVerdict {
        passed: !blocked,
        block: blocked,
        verdict: verdict_code.to_string(),
        status,
        reason,
        staged_checked: eval_staged,
        code_tree_sha: live_sha,
        receipt_fresh,
        acks_tampered,
        new_trivial_wrappers: wrappers,
        unacked_regressions: unacked_worse,
        unacked_outliers,
        stale_acks: stale_items,
        acked: acked_list,
        diff: Some(diff),
    }
}

pub fn hook_check(
    root: &Path,
    event: &str,
    base: Option<&str>,
    staged: bool,
    require_receipt: bool,
) -> HookCheckResult {
    let resolved = real_path(root);
    if !code_quality_enabled(&resolved) {
        return HookCheckResult {
            block: false,
            reason: String::new(),
            status: String::new(),
            verdict: "CODE_QUALITY_DISABLED".to_string(),
        };
    }
    let res = evaluate_gate(
        &resolved,
        base,
        staged,
        &[],
        require_receipt,
        event == "pre-ship",
    );
    res.into()
}

pub fn check_omp_stop(root: &Path, deadline: Instant) -> HookCheckResult {
    let mut verdict = evaluate_gate(root, None, false, &[], true, false);
    if refresh_stale_worktree_receipt(root, &verdict, deadline) {
        let resolved = real_path(root);
        let (fresh, _) = check_receipt_freshness(&resolved, &verdict.code_tree_sha, false);
        if fresh {
            verdict.passed = true;
            verdict.block = false;
            verdict.receipt_fresh = true;
            verdict.verdict = "CODE_QUALITY_PASSED".to_string();
            verdict.status = "cq ok".to_string();
            verdict.reason.clear();
        } else {
            verdict = evaluate_gate(root, None, false, &[], true, false);
        }
    }
    verdict.into()
}

fn refresh_stale_worktree_receipt(root: &Path, verdict: &GateVerdict, deadline: Instant) -> bool {
    if verdict.verdict != "RECEIPT_REQUIRED" || verdict.acks_tampered {
        return false;
    }
    let (Some(previous), false) = load_receipt(root) else {
        return false;
    };
    let Some(diff) = &verdict.diff else {
        return false;
    };
    if previous.staged
        || previous.code_tree_sha == verdict.code_tree_sha
        || Instant::now() >= deadline
    {
        return false;
    }
    write_receipt(root, diff, "diff", false, verdict.code_tree_sha.clone()).is_ok()
}

fn maybe_record_scan_receipt(root: &Path, report: &ScanReport, paths: &[String], no_receipt: bool) {
    if no_receipt || !is_git_repo(root) {
        return;
    }
    let dirty = dmb_git(root, &["status", "--porcelain"]);
    if dirty.code != 0 || dirty.stdout.trim().is_empty() {
        return;
    }
    let diff = diff_repo(root, None, false, &[], false);
    if diff.files_compared.is_empty() {
        return;
    }
    let scanned: HashSet<&str> = report.files.iter().map(|r| r.file.as_str()).collect();
    if paths.is_empty()
        || diff
            .files_compared
            .iter()
            .all(|f| scanned.contains(f.as_str()))
    {
        let _ = record_receipt(root, &diff, "scan", false);
    }
}

// ---------------------------------------------------------------------------
// CLI Interface
// ---------------------------------------------------------------------------

fn print_quality_help() {
    println!(
        "dmb-gate quality (alias: codequality) — standalone polyglot complexity backpressure engine\n\
         Usage:\n\
           dmb-gate quality [scan] [--root DIR] [--files | --functions] [--metrics LIST] [--top N] [--all] [--include-tests] [--no-receipt] [--json] [PATHS...]\n\
           dmb-gate quality diff [--root DIR] [--base REF] [--staged] [--files a,b] [--include-tests] [--no-receipt] [--markdown] [--brief] [--json]\n\
           dmb-gate quality ack --root DIR --fn <file::name> --reason \"<tradeoff>\" [--base REF] [--staged] [--files a,b] [--json]\n\
           dmb-gate quality verdict [--root DIR] [--base REF] [--staged] [--files a,b] [--require-receipt] [--include-tests] [--json]\n\
           dmb-gate quality hook-check --root DIR --event <pre-ship|stop> [--base REF] [--staged] [--dirty] [--require-receipt] [--json]"
    );
}

fn take_flag_value(args: &[String], idx: &mut usize, flag: &str) -> Result<String, String> {
    if let Some((_, val)) = args[*idx].split_once('=') {
        return Ok(val.to_string());
    }
    if *idx + 1 >= args.len() {
        return Err(format!("missing value for {flag}"));
    }
    *idx += 1;
    Ok(args[*idx].clone())
}

fn flag_name(arg: &str) -> &str {
    arg.split_once('=').map_or(arg, |(k, _)| k)
}

fn parse_metrics_arg(raw: Option<&str>) -> Result<Vec<String>, String> {
    let Some(s) = raw else {
        return Ok(DEFAULT_METRICS.iter().map(|m| (*m).to_string()).collect());
    };
    let picked: Vec<String> = s
        .split(',')
        .map(|part| part.trim().to_ascii_lowercase().replace('-', "_"))
        .filter(|part| !part.is_empty())
        .collect();
    let bad: Vec<&str> = picked
        .iter()
        .map(String::as_str)
        .filter(|m| !FUNCTION_METRICS.contains(m))
        .collect();
    if !bad.is_empty() {
        return Err(format!(
            "unknown metric(s): {} (valid: {})",
            bad.join(", "),
            FUNCTION_METRICS.join(", ")
        ));
    }
    if picked.is_empty() {
        Ok(DEFAULT_METRICS.iter().map(|m| (*m).to_string()).collect())
    } else {
        Ok(picked)
    }
}

fn split_csv_files(raw: &str) -> Vec<String> {
    raw.split(',')
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(str::to_string)
        .collect()
}

fn check_root_exists(root_str: &str) -> Result<PathBuf, String> {
    let p = real_path(Path::new(root_str));
    if !p.exists() {
        return Err(format!("root does not exist: {}", p.display()));
    }
    Ok(p)
}

fn cmd_scan(args: &[String]) -> ExitCode {
    let mut root_str = ".".to_string();
    let mut show_files = false;
    let mut show_functions = false;
    let mut metrics_raw: Option<String> = None;
    let mut show_all = false;
    let mut top = DEFAULT_TOP;
    let mut include_tests = false;
    let mut no_receipt = false;
    let mut json_out = false;
    let mut paths: Vec<String> = Vec::new();

    let mut i = 0usize;
    while i < args.len() {
        let arg = &args[i];
        match flag_name(arg) {
            "-h" | "--help" => {
                print_quality_help();
                return ExitCode::SUCCESS;
            }
            "--root" => match take_flag_value(args, &mut i, "--root") {
                Ok(v) => root_str = v,
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--files" => show_files = true,
            "--functions" => show_functions = true,
            "--metrics" => match take_flag_value(args, &mut i, "--metrics") {
                Ok(v) => metrics_raw = Some(v),
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--all" => show_all = true,
            "--top" => match take_flag_value(args, &mut i, "--top") {
                Ok(v) => match v.parse::<usize>() {
                    Ok(n) => top = n,
                    Err(_) => {
                        eprintln!("error: invalid --top value: {v}");
                        return ExitCode::from(2);
                    }
                },
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--include-tests" => include_tests = true,
            "--no-receipt" => no_receipt = true,
            "--json" => json_out = true,
            other if other.starts_with('-') => {
                eprintln!("error: unknown flag: {other}");
                return ExitCode::from(2);
            }
            _ => paths.push(arg.clone()),
        }
        i += 1;
    }

    if show_files && show_functions {
        eprintln!("error: --files and --functions are mutually exclusive");
        return ExitCode::from(2);
    }

    let metrics = match parse_metrics_arg(metrics_raw.as_deref()) {
        Ok(m) => m,
        Err(e) => {
            eprintln!("error: {e}");
            return ExitCode::from(2);
        }
    };
    let root = match check_root_exists(&root_str) {
        Ok(r) => r,
        Err(e) => {
            eprintln!("error: {e}");
            return ExitCode::from(2);
        }
    };

    let report = analyze_root(&root, &paths, include_tests);
    maybe_record_scan_receipt(&root, &report, &paths, no_receipt);

    if json_out {
        match serde_json::to_string_pretty(&report) {
            Ok(s) => println!("{s}"),
            Err(e) => {
                eprintln!("error: serialize report: {e}");
                return ExitCode::from(2);
            }
        }
        return ExitCode::SUCCESS;
    }

    if show_functions {
        println!("{}", format_functions(&report, &metrics, show_all, top));
    } else if show_files {
        println!("{}", format_files(&report, show_all, top));
    } else {
        println!("{}", format_overview(&report, &metrics));
    }
    ExitCode::SUCCESS
}

fn cmd_diff(args: &[String]) -> ExitCode {
    let mut root_str = ".".to_string();
    let mut base: Option<String> = None;
    let mut staged = false;
    let mut explicit: Vec<String> = Vec::new();
    let mut include_tests = false;
    let mut no_receipt = false;
    let mut brief = false;
    let mut json_out = false;

    let mut i = 0usize;
    while i < args.len() {
        let arg = &args[i];
        match flag_name(arg) {
            "-h" | "--help" => {
                print_quality_help();
                return ExitCode::SUCCESS;
            }
            "--root" => match take_flag_value(args, &mut i, "--root") {
                Ok(v) => root_str = v,
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--base" => match take_flag_value(args, &mut i, "--base") {
                Ok(v) => base = Some(v),
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--staged" => staged = true,
            "--files" => match take_flag_value(args, &mut i, "--files") {
                Ok(v) => explicit.extend(split_csv_files(&v)),
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--include-tests" => include_tests = true,
            "--no-receipt" => no_receipt = true,
            "--markdown" => {}
            "--brief" => brief = true,
            "--json" => json_out = true,
            other => {
                eprintln!("error: unknown argument: {other}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }

    let root = match check_root_exists(&root_str) {
        Ok(r) => r,
        Err(e) => {
            eprintln!("error: {e}");
            return ExitCode::from(2);
        }
    };

    let res = diff_repo(&root, base.as_deref(), staged, &explicit, include_tests);
    if !no_receipt && explicit.is_empty() {
        if let Err(e) = record_receipt(&root, &res, "diff", staged) {
            eprintln!("error: {e}");
            return ExitCode::from(2);
        }
    }

    if json_out {
        match serde_json::to_string_pretty(&res) {
            Ok(s) => println!("{s}"),
            Err(e) => {
                eprintln!("error: serialize diff: {e}");
                return ExitCode::from(2);
            }
        }
    } else if brief {
        let (acks_map, _) = load_acks(&root);
        let changed: HashSet<&str> = res.files_compared.iter().map(String::as_str).collect();
        let active: Vec<AckEntry> = acks_map
            .into_values()
            .filter(|a| changed.is_empty() || changed.contains(a.file.as_str()))
            .collect();
        println!("{}", format_brief_summary(&res, &active));
    } else {
        println!("{}", format_diff_markdown(&res, 12));
    }
    ExitCode::SUCCESS
}

fn cmd_ack(args: &[String]) -> ExitCode {
    let mut root_str = ".".to_string();
    let mut fn_sel: Option<String> = None;
    let mut reason: Option<String> = None;
    let mut base: Option<String> = None;
    let mut staged = false;
    let mut explicit: Vec<String> = Vec::new();
    let mut json_out = false;

    let mut i = 0usize;
    while i < args.len() {
        let arg = &args[i];
        match flag_name(arg) {
            "-h" | "--help" => {
                print_quality_help();
                return ExitCode::SUCCESS;
            }
            "--root" => match take_flag_value(args, &mut i, "--root") {
                Ok(v) => root_str = v,
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--fn" => match take_flag_value(args, &mut i, "--fn") {
                Ok(v) => fn_sel = Some(v),
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--reason" => match take_flag_value(args, &mut i, "--reason") {
                Ok(v) => reason = Some(v),
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--base" => match take_flag_value(args, &mut i, "--base") {
                Ok(v) => base = Some(v),
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--staged" => staged = true,
            "--files" => match take_flag_value(args, &mut i, "--files") {
                Ok(v) => explicit.extend(split_csv_files(&v)),
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--json" => json_out = true,
            other => {
                eprintln!("error: unknown argument: {other}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }

    let Some(fn_selector) = fn_sel else {
        eprintln!("error: --fn is required");
        return ExitCode::from(2);
    };
    let Some(reason_str) = reason else {
        eprintln!("error: --reason is required");
        return ExitCode::from(2);
    };
    let root = match check_root_exists(&root_str) {
        Ok(r) => r,
        Err(e) => {
            eprintln!("error: {e}");
            return ExitCode::from(2);
        }
    };

    match record_ack_with_files(
        &root,
        &fn_selector,
        &reason_str,
        base.as_deref(),
        staged,
        &explicit,
    ) {
        Ok(entry) => {
            if json_out {
                let mut payload = Map::new();
                payload.insert("ok".to_string(), Value::Bool(true));
                payload.insert(
                    "ack".to_string(),
                    serde_json::to_value(&entry).unwrap_or(Value::Null),
                );
                let out = serde_json::to_string_pretty(&Value::Object(payload))
                    .unwrap_or_else(|_| "{}".to_string());
                println!("{out}");
            } else {
                println!(
                    "Acknowledged {} (metrics=cognitive:{}, cyclomatic:{}, nesting:{}, npath:{}, exits:{}): {}",
                    entry.fn_key,
                    entry.metrics.cognitive,
                    entry.metrics.cyclomatic,
                    entry.metrics.nesting,
                    entry.metrics.npath,
                    entry.metrics.exits,
                    entry.reason
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("error: {e}");
            ExitCode::from(2)
        }
    }
}

fn cmd_verdict(args: &[String]) -> ExitCode {
    let mut root_str = ".".to_string();
    let mut base: Option<String> = None;
    let mut staged = false;
    let mut explicit: Vec<String> = Vec::new();
    let mut require_receipt = false;
    let mut include_tests = false;
    let mut json_out = false;

    let mut i = 0usize;
    while i < args.len() {
        let arg = &args[i];
        match flag_name(arg) {
            "-h" | "--help" => {
                print_quality_help();
                return ExitCode::SUCCESS;
            }
            "--root" => match take_flag_value(args, &mut i, "--root") {
                Ok(v) => root_str = v,
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--base" => match take_flag_value(args, &mut i, "--base") {
                Ok(v) => base = Some(v),
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--staged" => staged = true,
            "--files" => match take_flag_value(args, &mut i, "--files") {
                Ok(v) => explicit.extend(split_csv_files(&v)),
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--require-receipt" => require_receipt = true,
            "--include-tests" => include_tests = true,
            "--strict" => {}
            "--json" => json_out = true,
            other => {
                eprintln!("error: unknown argument: {other}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }

    let root = match check_root_exists(&root_str) {
        Ok(r) => r,
        Err(e) => {
            eprintln!("error: {e}");
            return ExitCode::from(2);
        }
    };

    let res = evaluate_gate_full(
        &root,
        base.as_deref(),
        staged,
        &explicit,
        require_receipt,
        false,
        include_tests,
    );
    if json_out {
        match serde_json::to_string_pretty(&res) {
            Ok(s) => println!("{s}"),
            Err(e) => {
                eprintln!("error: serialize verdict: {e}");
                return ExitCode::from(2);
            }
        }
    } else if res.block {
        println!("{}", res.reason);
    } else {
        let st = if res.status.is_empty() {
            "clean"
        } else {
            res.status.as_str()
        };
        println!("{}: {st}", res.verdict);
    }
    if res.passed {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

fn cmd_hook_check(args: &[String]) -> ExitCode {
    let mut root_str = ".".to_string();
    let mut event: Option<String> = None;
    let mut base: Option<String> = None;
    let mut staged = false;
    let mut require_receipt = true;

    let mut i = 0usize;
    while i < args.len() {
        let arg = &args[i];
        match flag_name(arg) {
            "-h" | "--help" => {
                print_quality_help();
                return ExitCode::SUCCESS;
            }
            "--root" => match take_flag_value(args, &mut i, "--root") {
                Ok(v) => root_str = v,
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--event" => match take_flag_value(args, &mut i, "--event") {
                Ok(v) => event = Some(v),
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--base" => match take_flag_value(args, &mut i, "--base") {
                Ok(v) => base = Some(v),
                Err(e) => {
                    eprintln!("error: {e}");
                    return ExitCode::from(2);
                }
            },
            "--staged" => staged = true,
            "--dirty" | "--json" => {}
            "--require-receipt" => require_receipt = true,
            "--no-require-receipt" => require_receipt = false,
            other => {
                eprintln!("error: unknown argument: {other}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }

    let event_str = match event.as_deref() {
        Some(ev @ ("pre-ship" | "stop")) => ev,
        Some(other) => {
            eprintln!("error: invalid --event {other:?} (expected pre-ship or stop)");
            return ExitCode::from(2);
        }
        None => {
            eprintln!("error: --event is required (pre-ship or stop)");
            return ExitCode::from(2);
        }
    };
    let root = match check_root_exists(&root_str) {
        Ok(r) => r,
        Err(e) => {
            eprintln!("error: {e}");
            return ExitCode::from(2);
        }
    };

    let payload = hook_check(&root, event_str, base.as_deref(), staged, require_receipt);
    println!(
        "{}",
        serde_json::to_string(&payload).unwrap_or_else(|_| "{}".to_string())
    );
    ExitCode::SUCCESS
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(first) = args.first() else {
        return cmd_scan(&[]);
    };
    match first.as_str() {
        "-h" | "--help" | "help" => {
            print_quality_help();
            ExitCode::SUCCESS
        }
        "scan" => cmd_scan(&args[1..]),
        "diff" => cmd_diff(&args[1..]),
        "ack" => cmd_ack(&args[1..]),
        "verdict" => cmd_verdict(&args[1..]),
        "hook-check" => cmd_hook_check(&args[1..]),
        _ => cmd_scan(args),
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
