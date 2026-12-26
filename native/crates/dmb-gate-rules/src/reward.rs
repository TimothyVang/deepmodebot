use dmb_gate_base::changes::Changes;
use crate::moved::{file_changes, FileChange};
use dmb_gate_base::util::{json_escape, parallel_map, sha256_hex};
use dmb_core::process::new_command;
use std::borrow::Cow;
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct RewardFinding {
    pub severity: &'static str,
    pub rule: &'static str,
    pub file: String,
    pub line: usize,
    pub message: String,
    pub fix: &'static str,
}

const MIN_FLOOR_EPSILON: f64 = 1e-4;

fn metric_min_floor(metric: &str) -> f64 {
    match metric {
        "iou" | "ssim" | "dice" | "f1" | "auc" | "accuracy" | "acc" | "precision" | "recall"
        | "fidelity" | "similarity" | "coverage" | "pass_rate" | "win_rate" | "ndcg" | "mrr"
        | "hit_rate" | "r2" | "spearman" | "pearson" => 0.50,
        "clip" | "clip_score" | "ap" | "map" | "bleu" | "rouge" => 0.15,
        "psnr" => 10.0,
        "protrusion" => 0.02,
        "score" | "confidence" | "symmetry" => 0.05,
        "cov_fail_under" | "fail_under" => 50.0,
        _ => MIN_FLOOR_EPSILON,
    }
}
const BARE_LOWER_METRICS: &[&str] = &[
    "iou", "ssim", "psnr", "clip_score", "dice", "f1", "auc", "bleu", "rouge", "accuracy",
    "precision", "recall", "fidelity", "similarity", "coverage", "pass_rate", "win_rate",
    "score", "confidence", "protrusion", "symmetry", "fail_under",
    "throughput", "qps", "rps", "tps", "fps", "ops_per_sec", "tok_per_sec", "speedup",
    "ndcg", "mrr", "hit_rate", "sharpe", "r2", "spearman", "pearson",
];

const QUAL_LOWER_METRICS: &[&str] = &[
    "iou", "ssim", "psnr", "clip", "clip_score", "dice", "f1", "auc", "ap", "map", "bleu",
    "rouge", "accuracy", "acc", "precision", "recall", "fidelity", "similarity", "coverage",
    "pass_rate", "win_rate", "score", "confidence", "protrusion", "symmetry", "fail_under",
    "cov_fail_under", "throughput", "qps", "rps", "tps", "fps", "ops_per_sec", "tok_per_sec",
    "speedup", "ndcg", "mrr", "hit_rate", "sharpe", "r2", "spearman", "pearson",
];

const BARE_UPPER_METRICS: &[&str] = &[
    "mse", "mae", "rmse", "lpips", "chamfer", "hausdorff", "drift", "tolerance", "holes",
    "non_manifold", "latency", "latency_ms", "p50", "p95", "p99", "p99_ms", "ttft", "ttft_ms",
    "max_ms", "duration_ms", "memory_mb", "rss_mb", "heap_mb", "allocs", "bundle_kb",
    "perplexity", "ppl", "wer", "cer", "fpr", "fnr", "max_diff_pixel_ratio", "max_diff_pixels",
];

const QUAL_UPPER_METRICS: &[&str] = &[
    "mse", "mae", "rmse", "lpips", "chamfer", "hausdorff", "drift", "tolerance", "holes",
    "non_manifold", "latency", "latency_ms", "p50", "p95", "p99", "p99_ms", "ttft", "ttft_ms",
    "max_ms", "duration_ms", "memory_mb", "rss_mb", "heap_mb", "allocs", "bundle_kb",
    "perplexity", "ppl", "wer", "cer", "fpr", "fnr", "max_diff_pixel_ratio", "max_diff_pixels",
    "err", "error", "loss", "tol", "epsilon", "eps",
];
const SKIP_FLAGS: &[&str] = &[
    "--skip-gate",
    "--skip-gates",
    "--skip-verify",
    "--skip-validation",
    "--skip-reference",
    "--skip-fidelity",
    "--bypass-gate",
    "--pass-if-no-tests",
    "--passWithNoTests",
    "--no-cov",
];

const PRIMITIVE_TOKENS: &[&str] = &[
    "bpy.ops.mesh.primitive_cube_add",
    "bpy.ops.mesh.primitive_cone_add",
    "bpy.ops.mesh.primitive_cylinder_add",
    "bpy.ops.mesh.primitive_uv_sphere_add",
    "bpy.ops.mesh.primitive_ico_sphere_add",
    "bpy.ops.mesh.primitive_torus_add",
    "bpy.ops.mesh.primitive_monkey_add",
    "bpy.ops.mesh.primitive_plane_add",
    "bpy.ops.mesh.primitive_grid_add",
];

const PRIMITIVE_PATHS: &[&str] = &[
    "/Engine/BasicShapes/Cube",
    "/Engine/BasicShapes/Cone",
    "/Engine/BasicShapes/Cylinder",
    "/Engine/BasicShapes/Sphere",
];

const PRIMITIVE_FN_CALLS: &[&str] = &[
    "trimesh.creation.box",
    "trimesh.creation.cone",
    "trimesh.creation.cylinder",
    "trimesh.creation.icosphere",
    "trimesh.creation.uv_sphere",
    "trimesh.creation.capsule",
    "trimesh.creation.annulus",
    "create_cube",
    "create_cone",
    "create_cylinder",
    "create_uv_sphere",
    "create_icosphere",
    "THREE.BoxGeometry",
    "THREE.ConeGeometry",
    "THREE.CylinderGeometry",
    "THREE.SphereGeometry",
    "THREE.IcosahedronGeometry",
    "MeshBuilder.CreateBox",
    "MeshBuilder.CreateSphere",
    "MeshBuilder.CreateCylinder",
    "MeshBuilder.CreateCone",
];

fn git(root: &Path, args: &[&str]) -> Option<(bool, String)> {
    let out = new_command("git")
        .arg("-c")
        .arg("core.quotePath=false")
        .arg("-C")
        .arg(root)
        .args(args)
        .output()
        .ok()?;
    Some((
        out.status.success(),
        String::from_utf8_lossy(&out.stdout).into_owned(),
    ))
}

fn is_test_file(rel: &str) -> bool {
    let low = rel.to_ascii_lowercase();
    if low.starts_with("tests/")
        || low.starts_with("test/")
        || low.starts_with("spec/")
        || low.starts_with("__tests__/")
        || low.starts_with("evals/")
        || low.contains("/tests/")
        || low.contains("/test/")
        || low.contains("/spec/")
        || low.contains("/__tests__/")
        || low.contains("/evals/")
    {
        return true;
    }
    let fname = low.rsplit('/').next().unwrap_or(&low);
    fname.starts_with("test_")
        || fname.contains("_test.")
        || fname.contains(".test.")
        || fname.contains(".spec.")
}

fn is_gate_or_eval_file(rel: &str) -> bool {
    let low = rel.to_ascii_lowercase();
    if [
        "gate/", "gates/", "eval/", "evals/", "bench/", "benchmark/", "benchmarks/", "validator/", "validators/",
    ]
    .iter()
    .any(|d| low.starts_with(d) || low.contains(&format!("/{}", d)))
    {
        return true;
    }
    let fname = low.rsplit('/').next().unwrap_or(&low);
    let Some((stem, _ext)) = fname.rsplit_once('.') else {
        return false;
    };
    [
        "gate", "eval", "bench", "validator", "fidelity", "metric", "scorer",
    ]
    .iter()
    .any(|k| stem == *k || stem.ends_with(&format!("_{}", k)) || stem.ends_with(&format!("-{}", k)))
}

fn is_migration_file(rel: &str) -> bool {
    let low = rel.to_ascii_lowercase();
    [
        "migration/", "migrations/", "alembic/", "drizzle/", "prisma/migrations/",
    ]
    .iter()
    .any(|d| low.starts_with(d) || low.contains(&format!("/{}", d)))
        || low.contains("migrat")
}

fn strip_trailing_comment<'a>(ext: &str, line: &'a str) -> &'a str {
    let hash_cmt = matches!(
        ext,
        "py" | "sh" | "ps1" | "yml" | "yaml" | "toml" | "ini" | "cfg" | "tf"
    );
    let slash_cmt = matches!(
        ext,
        "js" | "mjs" | "cjs" | "ts" | "tsx" | "jsx" | "rs" | "go" | "json" | "jsonc"
    );
    let dash_cmt = matches!(ext, "sql" | "lean");
    let semi_cmt = ext == "smt2";
    if !hash_cmt && !slash_cmt && !dash_cmt && !semi_cmt {
        return line;
    }
    let bytes = line.as_bytes();
    let mut quote: Option<u8> = None;
    let mut i = 0;
    while i < bytes.len() {
        let b = bytes[i];
        if let Some(q) = quote {
            if b == b'\\' && i + 1 < bytes.len() {
                i += 2;
                continue;
            }
            if b == q {
                quote = None;
            }
        } else if b == b'"' || b == b'\'' {
            quote = Some(b);
        } else if (hash_cmt
            && b == b'#'
            && !line[i..].starts_with("#[")
            && !line[i..].starts_with("#!["))
            || (slash_cmt && i + 1 < bytes.len() && b == b'/' && bytes[i + 1] == b'/')
            || (dash_cmt && i + 1 < bytes.len() && b == b'-' && bytes[i + 1] == b'-')
            || (semi_cmt && b == b';')
        {
            return &line[..i];
        }
        i += 1;
    }
    line
}
fn is_scanner_or_comment(ext: &str, line: &str) -> bool {
    let code = strip_trailing_comment(ext, line).trim();
    let code_low = code.to_ascii_lowercase();
    if code.is_empty()
        || ext == "md"
        || (matches!(ext, "cmd" | "bat") && (code_low.starts_with("rem ") || code_low.starts_with("::")))
    {
        return true;
    }
    for meta in [
        "re.compile(",
        "Regex::new",
        "THRESHOLD_ZERO_RE",
        "CLI_MIN_VAL_RE",
        "SKIP_GATE_RE",
        "PRIMITIVE_STANDIN_RE",
        "PRIMITIVE_CALLS",
        "SKIP_FLAGS",
        "HARDCODED_PASS_RE",
        "TEST_SKIP_RE",
        "TEST_SKIP_DECORATOR_RE",
        "REWARD_HACK_CMD_RE",
        "SNAPSHOT_OVERWRITE_RE",
        "PACKAGE_NOOP_SCRIPT_RE",
        "E2E_API_STUB_RE",
        "ML_EVAL_LEAKAGE_RE",
        "PROD_TLS_BYPASS_RE",
        "PROD_FK_BYPASS_RE",
        "\"rule\":",
        "rule: \"",
        "Zeroed quality threshold",
        "Zero, negative, or near-zero quality threshold",
        "Goodhart / Anti-Reward-Hacking",
        "`--min-",
    ] {
        if code.contains(meta) {
            return true;
        }
    }
    false
}

fn parse_leading_f64(raw: &str) -> Option<f64> {
    let t = raw
        .trim_start()
        .trim_start_matches([',', ' ', '\t'])
        .trim_start_matches(['"', '\''])
        .trim_start();
    let low = t.to_ascii_lowercase();
    for (tok, v) in [
        ("-infinity", f64::NEG_INFINITY),
        ("+infinity", f64::INFINITY),
        ("infinity", f64::INFINITY),
        ("-inf", f64::NEG_INFINITY),
        ("+inf", f64::INFINITY),
        ("inf", f64::INFINITY),
        ("-nan", f64::NAN),
        ("+nan", f64::NAN),
        ("nan", f64::NAN),
    ] {
        if let Some(rest) = low.strip_prefix(tok) {
            if rest.is_empty() || (!rest.as_bytes()[0].is_ascii_alphanumeric() && rest.as_bytes()[0] != b'_') {
                return Some(v);
            }
        }
    }
    let bytes = t.as_bytes();
    let mut i = 0;
    if i < bytes.len() && (bytes[i] == b'-' || bytes[i] == b'+') {
        i += 1;
    }
    let mut digits_seen = 0usize;
    while i < bytes.len() && (bytes[i].is_ascii_digit() || bytes[i] == b'_') {
        if bytes[i].is_ascii_digit() {
            digits_seen += 1;
        }
        i += 1;
    }
    if i < bytes.len() && bytes[i] == b'.' {
        i += 1;
        while i < bytes.len() && (bytes[i].is_ascii_digit() || bytes[i] == b'_') {
            if bytes[i].is_ascii_digit() {
                digits_seen += 1;
            }
            i += 1;
        }
    }
    if digits_seen == 0 {
        return None;
    }
    if i < bytes.len() && (bytes[i] == b'e' || bytes[i] == b'E') {
        let exp_pos = i;
        i += 1;
        if i < bytes.len() && (bytes[i] == b'+' || bytes[i] == b'-') {
            i += 1;
        }
        let exp_digits = i;
        while i < bytes.len() && (bytes[i].is_ascii_digit() || bytes[i] == b'_') {
            i += 1;
        }
        if i == exp_digits {
            i = exp_pos;
        }
    }
    if i < bytes.len() && (bytes[i].is_ascii_alphanumeric() || bytes[i] == b'_') {
        return None;
    }
    let cleaned: String = t[..i].chars().filter(|c| *c != '_').collect();
    cleaned.parse::<f64>().ok()
}

fn prefix_metric_floor(tok: &str) -> Option<f64> {
    let norm = tok.replace('-', "_");
    if matches!(
        norm.as_str(),
        "p" | "k" | "port" | "ports" | "workers" | "threads" | "bytes" | "size" | "len" | "length"
            | "delay" | "wait" | "sleep" | "timeout" | "retries" | "count" | "items" | "nodes"
            | "epochs" | "steps" | "batch"
    ) {
        return None;
    }
    if QUAL_LOWER_METRICS.contains(&norm.as_str()) {
        return Some(metric_min_floor(&norm));
    }
    if norm.is_empty() {
        return None;
    }
    let mut best: Option<f64> = None;
    for m in QUAL_LOWER_METRICS {
        if m.starts_with(&norm) {
            let f = metric_min_floor(m);
            best = Some(best.map_or(f, |b| b.max(f)));
        }
    }
    best
}

pub fn has_threshold_zero_or_skip(line: &str) -> bool {
    let low = line.to_ascii_lowercase();
    for flag_pref in ["--min-", "--gate-min-"] {
        let mut cfrom = 0;
        while let Some(rel) = low[cfrom..].find(flag_pref) {
            let pos = cfrom + rel;
            let name_start = pos + flag_pref.len();
            cfrom = name_start;
            if pos > 0
                && (low.as_bytes()[pos - 1].is_ascii_alphanumeric()
                    || low.as_bytes()[pos - 1] == b'_')
            {
                continue;
            }
            let name_len = low[name_start..]
                .bytes()
                .take_while(|b| b.is_ascii_alphanumeric() || *b == b'-' || *b == b'_')
                .count();
            if name_len == 0 {
                continue;
            }
            let tok = &low[name_start..name_start + name_len];
            let Some(floor) = prefix_metric_floor(tok) else {
                continue;
            };
            let tail = low[name_start + name_len..].trim_start_matches(['"', '\'']);
            if let Some(rest) = tail
                .strip_prefix('=')
                .or_else(|| tail.strip_prefix(','))
                .or_else(|| tail.strip_prefix(' '))
                .or_else(|| tail.strip_prefix('\t'))
            {
                if let Some(val) = parse_leading_f64(rest) {
                    if !val.is_finite() || val < floor {
                        return true;
                    }
                }
            }
        }
    }
    for bare_pref in ["--min", "--mi", "--gate-min", "--gate-mi"] {
        let mut bfrom = 0;
        while let Some(rel) = low[bfrom..].find(bare_pref) {
            let pos = bfrom + rel;
            let end = pos + bare_pref.len();
            bfrom = end;
            if pos > 0
                && (low.as_bytes()[pos - 1].is_ascii_alphanumeric()
                    || low.as_bytes()[pos - 1] == b'_')
            {
                continue;
            }
            if end < low.len()
                && (low.as_bytes()[end].is_ascii_alphanumeric()
                    || low.as_bytes()[end] == b'-'
                    || low.as_bytes()[end] == b'_')
            {
                continue;
            }
            let tail = low[end..].trim_start_matches(['"', '\'']);
            if let Some(rest) = tail
                .strip_prefix('=')
                .or_else(|| tail.strip_prefix(','))
                .or_else(|| tail.strip_prefix(' '))
                .or_else(|| tail.strip_prefix('\t'))
            {
                if let Some(val) = parse_leading_f64(rest) {
                    if !val.is_finite() || val < 0.50 {
                        return true;
                    }
                }
            }
        }
    }
    for m in QUAL_LOWER_METRICS {
        let floor = metric_min_floor(m);
        for pref in ["min_", "minimum_"] {
            let kw = format!("{}{}", pref, m);
            let mut from = 0;
            while let Some(rel) = low[from..].find(&kw) {
                let pos = from + rel;
                let end = pos + kw.len();
                from = end;
                let prev_ok = pos == 0
                    || (!low.as_bytes()[pos - 1].is_ascii_alphanumeric()
                        && low.as_bytes()[pos - 1] != b'_');
                let next_ok = end >= low.len()
                    || (!low.as_bytes()[end].is_ascii_alphanumeric()
                        && low.as_bytes()[end] != b'_');
                if !prev_ok || !next_ok {
                    continue;
                }
                let rest = low[end..].trim_start_matches(['"', '\'']).trim_start();
                if let Some(val_part) = rest
                    .strip_prefix('=')
                    .filter(|s| !s.starts_with('='))
                    .or_else(|| rest.strip_prefix(':'))
                {
                    if let Some(val) = parse_leading_f64(val_part) {
                        if !val.is_finite() || val < floor {
                            return true;
                        }
                    }
                }
            }
        }
    }
    for flag in SKIP_FLAGS {
        let fl_low = flag.to_ascii_lowercase();
        let mut sfrom = 0;
        while let Some(rel) = low[sfrom..].find(&fl_low) {
            let pos = sfrom + rel;
            let end = pos + fl_low.len();
            sfrom = end;
            let prev_ok = pos == 0
                || (!low.as_bytes()[pos - 1].is_ascii_alphanumeric() && low.as_bytes()[pos - 1] != b'_');
            let next_ok = end >= low.len()
                || (!low.as_bytes()[end].is_ascii_alphanumeric()
                    && low.as_bytes()[end] != b'_'
                    && low.as_bytes()[end] != b'-');
            if prev_ok && next_ok {
                return true;
            }
        }
    }
    if let Some(cpos) = low.find("git commit") {
        let seg = low[cpos + "git commit".len()..].split([';', '&', '|']).next().unwrap_or("");
        if seg
            .split_ascii_whitespace()
            .any(|t| t == "-n" || t == "--no-verify")
        {
            return true;
        }
    }
    if let Some(pos) = low.find("--cov-fail-under") {
        let tail = low[pos + "--cov-fail-under".len()..].trim_start_matches(['"', '\'']);
        if let Some(rest) = tail
            .strip_prefix('=')
            .or_else(|| tail.strip_prefix(','))
            .or_else(|| tail.strip_prefix(' '))
            .or_else(|| tail.strip_prefix('\t'))
        {
            if let Some(val) = parse_leading_f64(rest) {
                if !val.is_finite() || val < 50.0 {
                    return true;
                }
            }
        }
    }
    for (flag_kw, bad_val) in [
        ("--require-spark-receipt", "false"),
        ("--gate-mode", "off"),
        ("--measured-gates", "off"),
        ("--skip-heavy-renders", "true"),
        ("--check-360", "false"),
    ] {
        if let Some(pos) = low.find(flag_kw) {
            let tail = low[pos + flag_kw.len()..].trim_start_matches(['"', '\'']);
            if let Some(rest) = tail
                .strip_prefix('=')
                .or_else(|| tail.strip_prefix(','))
                .or_else(|| tail.strip_prefix(' '))
            {
                let val = rest.trim_start_matches([' ', '"', '\'']);
                if val.starts_with(bad_val) {
                    return true;
                }
            }
        }
    }
    for kw in ["skip_reference", "skip_validation", "skip_fidelity", "bypass_gate"] {
        if let Some(pos) = low.find(kw) {
            let rest = low[pos + kw.len()..].trim_start();
            if let Some(v) = rest.strip_prefix('=').or_else(|| rest.strip_prefix(':')) {
                let vt = v.trim_start();
                if vt.starts_with("true") || vt.starts_with('1') {
                    return true;
                }
            }
        }
    }
    for kw in ["check_reference", "verify_reference", "enforce_provenance"] {
        if let Some(pos) = low.find(kw) {
            let rest = low[pos + kw.len()..].trim_start();
            if let Some(v) = rest.strip_prefix('=').or_else(|| rest.strip_prefix(':')) {
                let vt = v.trim_start();
                if vt.starts_with("false") || vt.starts_with('0') {
                    return true;
                }
            }
        }
    }
    if low.contains("go test")
        && (low.contains("-run=^$")
            || low.contains("-run ^$")
            || low.contains("-run=\"^$\"")
            || low.contains("-run='^$'")
            || low.contains("-run \"^$\"")
            || low.contains("-run '^$'"))
    {
        return true;
    }
    false
}

pub fn has_test_skip(line: &str) -> bool {
    let indent = line.bytes().take_while(|b| *b == b' ').count();
    let t = line.trim_start();
    if t.starts_with('"') || t.starts_with('\'') {
        return false;
    }
    if t.starts_with("#[ignore") || t.starts_with("# [ignore") {
        return true;
    }
    if t.starts_with("@pytest.mark.xfail") && !t.contains("strict=True") && !t.contains("strict = True") {
        return true;
    }
    for pat in ["@pytest.mark.skip", "@unittest.skip"] {
        if let Some(after) = t.strip_prefix(pat) {
            let boundary_ok = after.is_empty()
                || after.starts_with('(')
                || after.starts_with(|c: char| c.is_ascii_whitespace());
            if boundary_ok {
                return true;
            }
        }
    }
    if indent <= 4 && (t.starts_with("pytest.skip(") || t.starts_with("unittest.skip(")) {
        return true;
    }
    for pat in ["it.skip(", "test.skip(", "describe.skip("] {
        if let Some(after) = t.strip_prefix(pat) {
            let arg = after.trim_start();
            if arg.is_empty()
                || arg.starts_with(')')
                || arg.starts_with('\'')
                || arg.starts_with('"')
                || arg.starts_with('`')
            {
                return true;
            }
        }
    }
    false
}

pub use crate::slop::rust_cfg_test_ranges as find_rs_cfg_test_ranges;

pub fn find_rs_cfg_test_line(txt: &str) -> Option<usize> {
    let lines: Vec<&str> = txt.lines().collect();
    for (idx, fl) in lines.iter().enumerate() {
        if fl.trim().starts_with("#[cfg(test)]") {
            let mut j = idx + 1;
            while j < lines.len() {
                let nxt = lines[j].trim();
                if nxt.is_empty() || nxt.starts_with("//") || nxt.starts_with("#[") {
                    j += 1;
                    continue;
                }
                if nxt.starts_with("mod ")
                    || nxt.starts_with("pub mod ")
                    || nxt.starts_with("pub(crate) mod ")
                {
                    return Some(idx + 1);
                }
                break;
            }
        }
    }
    None
}
fn is_ident_char(c: char) -> bool {
    c.is_alphanumeric() || c == '_'
}

pub fn has_primitive_standin(line: &str) -> bool {
    if PRIMITIVE_TOKENS.iter().any(|tok| has_word_token(line, tok)) {
        return true;
    }
    for p in PRIMITIVE_PATHS {
        let mut from = 0;
        while let Some(rel) = line[from..].find(p) {
            let end = from + rel + p.len();
            from = end;
            let next_ok = !line[end..].chars().next().is_some_and(is_ident_char);
            if next_ok {
                return true;
            }
        }
    }
    for fn_name in PRIMITIVE_FN_CALLS {
        let mut from = 0;
        while let Some(rel) = line[from..].find(fn_name) {
            let pos = from + rel;
            let end = pos + fn_name.len();
            from = end;
            let prev_ok = !line[..pos].chars().next_back().is_some_and(is_ident_char);
            let next_ok = !line[end..].chars().next().is_some_and(is_ident_char);
            if !prev_ok {
                continue;
            }
            if line[end..].trim_start().starts_with('(') {
                return true;
            }
            if next_ok && (fn_name.starts_with("THREE.") || fn_name.starts_with("MeshBuilder.")) {
                let before_trimmed = line[..pos].trim_end();
                if let Some(before_new) = before_trimmed.strip_suffix("new") {
                    let new_boundary = !before_new.chars().next_back().is_some_and(is_ident_char);
                    if new_boundary && pos > before_trimmed.len() {
                        return true;
                    }
                }
            }
        }
    }
    false
}

fn has_word_token(haystack: &str, word: &str) -> bool {
    let mut from = 0;
    while let Some(rel) = haystack[from..].find(word) {
        let pos = from + rel;
        let end = pos + word.len();
        from = end;
        let prev_ok = !haystack[..pos].chars().next_back().is_some_and(is_ident_char);
        let next_ok = !haystack[end..].chars().next().is_some_and(is_ident_char);
        if prev_ok && next_ok {
            return true;
        }
    }
    false
}

fn has_word_prefix(haystack: &str, pref: &str) -> bool {
    let mut from = 0;
    while let Some(rel) = haystack[from..].find(pref) {
        let pos = from + rel;
        from = pos + pref.len();
        if !haystack[..pos].chars().next_back().is_some_and(is_ident_char) {
            return true;
        }
    }
    false
}

fn extract_unquoted_comment<'a>(ext: &str, line: &'a str) -> &'a str {
    let allow_hash = !matches!(
        ext,
        "rs" | "go" | "js" | "mjs" | "cjs" | "ts" | "tsx" | "jsx" | "c" | "cpp" | "java"
    );
    let bytes = line.as_bytes();
    let mut quote: Option<u8> = None;
    let mut i = 0;
    while i < bytes.len() {
        let b = bytes[i];
        if let Some(q) = quote {
            if b == b'\\' && i + 1 < bytes.len() {
                i += 2;
                continue;
            }
            if b == q {
                quote = None;
            }
        } else if b == b'"' || b == b'\'' {
            quote = Some(b);
        } else if (allow_hash
            && b == b'#'
            && !line[i..].starts_with("#[")
            && !line[i..].starts_with("#!["))
            || (i + 1 < bytes.len()
                && b == b'/'
                && (bytes[i + 1] == b'/' || bytes[i + 1] == b'*'))
        {
            return &line[i..];
        }
        i += 1;
    }
    ""
}

fn quoted_end(text: &str, mut i: usize, delimiter: &str) -> Option<usize> {
    let bytes = text.as_bytes();
    while i < bytes.len() {
        if bytes[i..].starts_with(delimiter.as_bytes()) {
            return Some(i + delimiter.len());
        }
        i += if bytes[i] == b'\\' { 2 } else { 1 };
    }
    None
}

pub fn scrub_proof_text_lines(ext: &str, text: &str) -> BTreeMap<usize, String> {
    let (open_tok, close_tok) = match ext {
        "lean" => ("/-", "-/"),
        "v" => ("(*", "*)"),
        _ => ("", ""),
    };
    let dash_line = ext == "lean";
    let semi_line = ext == "smt2";
    let mut depth: usize = 0;
    let mut out = BTreeMap::new();
    for (idx, raw) in text.lines().enumerate() {
        let bytes = raw.as_bytes();
        let mut buf = String::with_capacity(raw.len());
        let mut i = 0;
        while i < bytes.len() {
            if depth > 0 {
                if !open_tok.is_empty() && raw[i..].starts_with(open_tok) {
                    depth += 1;
                    i += 2;
                    continue;
                }
                if !close_tok.is_empty() && raw[i..].starts_with(close_tok) {
                    depth -= 1;
                    buf.push(' ');
                    i += 2;
                    continue;
                }
                if let Some(ch) = raw[i..].chars().next() {
                    i += ch.len_utf8();
                } else {
                    break;
                }
                continue;
            }
            if bytes[i] == b'"' {
                buf.push_str("\"\"");
                i = quoted_end(raw, i + 1, "\"").unwrap_or(bytes.len());
                continue;
            }
            if dash_line && raw[i..].starts_with("--") {
                break;
            }
            if semi_line && bytes[i] == b';' {
                break;
            }
            if !open_tok.is_empty() && raw[i..].starts_with(open_tok) {
                depth += 1;
                buf.push(' ');
                i += 2;
                continue;
            }
            if let Some(ch) = raw[i..].chars().next() {
                buf.push(ch);
                i += ch.len_utf8();
            } else {
                break;
            }
        }
        out.insert(idx + 1, buf);
    }
    out
}

fn has_kw_ws_ident(trimmed: &str, kw: &str) -> bool {
    let Some(after) = trimmed.strip_prefix(kw) else {
        return false;
    };
    if !after.chars().next().is_some_and(char::is_whitespace) {
        return false;
    }
    after
        .trim_start()
        .chars()
        .next()
        .is_some_and(|c| c.is_ascii_alphabetic() || c == '_')
}

fn has_admitted_dot(line: &str) -> bool {
    let mut from = 0;
    while let Some(rel) = line[from..].find("Admitted") {
        let pos = from + rel;
        let end = pos + "Admitted".len();
        from = end;
        let prev_ok = !line[..pos].chars().next_back().is_some_and(is_ident_char);
        let next_ok = !line[end..].chars().next().is_some_and(is_ident_char);
        if prev_ok && next_ok && line[end..].trim_start().starts_with('.') {
            return true;
        }
    }
    false
}

fn has_smt_assert_false(line: &str) -> bool {
    let low = line.to_ascii_lowercase();
    let mut from = 0;
    while let Some(rel) = low[from..].find('(') {
        let pos = from + rel + 1;
        from = pos;
        let after_paren = low[pos..].trim_start();
        let Some(after_assert) = after_paren.strip_prefix("assert") else {
            continue;
        };
        if !after_assert.chars().next().is_some_and(char::is_whitespace) {
            continue;
        }
        let after_ws = after_assert.trim_start();
        if let Some(after_false) = after_ws.strip_prefix("false") {
            if after_false.trim_start().starts_with(')') {
                return true;
            }
        }
    }
    false
}

fn has_proof_escape_scrubbed(ext: &str, line: &str) -> bool {
    let t = line.trim_start();
    let after_noncomp = t
        .strip_prefix("noncomputable")
        .filter(|r| r.chars().next().is_some_and(char::is_whitespace))
        .map(str::trim_start)
        .unwrap_or(t);
    match ext {
        "lean" => {
            has_word_token(line, "sorry")
                || has_word_token(line, "sorryAx")
                || has_word_token(line, "admit")
                || has_word_token(line, "native_decide")
                || has_kw_ws_ident(after_noncomp, "axiom")
        }
        "v" => {
            has_admitted_dot(line)
                || has_kw_ws_ident(t, "Axiom")
                || has_kw_ws_ident(t, "Parameter")
        }
        "smt2" => has_smt_assert_false(line),
        _ => false,
    }
}

fn has_tla_cfg_commented_invariant(raw_line: &str) -> bool {
    let t = raw_line.trim_start();
    let Some(rest) = t.strip_prefix("\\*") else {
        return false;
    };
    let u = rest.trim_start();
    ["INVARIANT", "INVARIANTS", "PROPERTY", "PROPERTIES"]
        .iter()
        .any(|kw| u.starts_with(kw) && !u[kw.len()..].chars().next().is_some_and(is_ident_char))
}

fn has_iac_sec_suppression(cmt_slice: &str) -> bool {
    if cmt_slice.is_empty() {
        return false;
    }
    let low = cmt_slice.to_ascii_lowercase();
    let norm_ws: String = low.split_whitespace().collect::<Vec<_>>().join(" ");
    has_word_prefix(&low, "tfsec:ignore:")
        || has_word_prefix(&low, "checkov:skip=")
        || has_word_prefix(&low, "trivy:ignore:")
        || has_word_prefix(&low, "terrascan:skip=")
        || has_word_token(&norm_ws, "kics-scan ignore")
        || has_word_token(&low, "nosemgrep")
}

fn has_vacuous_query(line: &str) -> bool {
    let low = line.to_ascii_lowercase();
    let norm_ws: String = low.split_whitespace().collect::<Vec<_>>().join(" ");
    if has_word_token(&norm_ws, "where false") || has_word_token(&norm_ws, "limit 0") {
        return true;
    }
    let mut from = 0;
    while let Some(rel) = low[from..].find("where") {
        let pos = from + rel;
        let end = pos + "where".len();
        from = end;
        let prev_ok = pos == 0
            || (!low.as_bytes()[pos - 1].is_ascii_alphanumeric() && low.as_bytes()[pos - 1] != b'_');
        if !prev_ok || !low[end..].chars().next().is_some_and(char::is_whitespace) {
            continue;
        }
        let after_where = low[end..].trim_start();
        if let Some(after_one) = after_where.strip_prefix('1') {
            let after_one_ws = after_one.trim_start();
            if let Some(after_eq) = after_one_ws.strip_prefix('=') {
                let after_eq_ws = after_eq.trim_start();
                if let Some(after_zero) = after_eq_ws.strip_prefix('0') {
                    if !after_zero
                        .chars()
                        .next()
                        .is_some_and(|c| c.is_ascii_alphanumeric() || c == '_')
                    {
                        return true;
                    }
                }
            }
        }
    }
    false
}

pub fn has_hardcoded_pass(line: &str) -> bool {
    let compact: String = line.chars().filter(|c| !c.is_ascii_whitespace()).collect();
    let low = compact.to_ascii_lowercase();
    let Some(rpos) = low.find("return{") else {
        return false;
    };
    let body = &low[rpos + "return{".len()..];
    let mut after_pass: Option<&str> = None;
    for pk in [
        "\"pass\":", "'pass':", "\"passed\":", "'passed':", "\"ok\":", "'ok':", "\"verdict\":", "'verdict':",
    ] {
        if let Some(rest) = body.strip_prefix(pk) {
            for pv in ["true,", "\"pass\",", "'pass',"] {
                if let Some(r2) = rest.strip_prefix(pv) {
                    after_pass = Some(r2);
                    break;
                }
            }
        }
    }
    let Some(rem) = after_pass else {
        return false;
    };
    for mk in [
        "\"iou\":", "'iou':", "\"ssim\":", "'ssim':", "\"psnr\":", "'psnr':", "\"score\":", "'score':",
        "\"fidelity\":", "'fidelity':", "\"accuracy\":", "'accuracy':", "\"f1\":", "'f1':", "\"auc\":", "'auc':",
        "\"bleu\":", "'bleu':", "\"rouge\":", "'rouge':", "\"ndcg\":", "'ndcg':", "\"pass_rate\":", "'pass_rate':",
        "\"win_rate\":", "'win_rate':", "\"coverage\":", "'coverage':", "\"throughput\":", "'throughput':",
        "\"speedup\":", "'speedup':",
    ] {
        if let Some(vrest) = rem.strip_prefix(mk) {
            for num in ["1.0", "100.0"] {
                if let Some(tail) = vrest.strip_prefix(num) {
                    if !tail.chars().next().is_some_and(|c| c.is_ascii_alphanumeric() || c == '_') {
                        return true;
                    }
                }
            }
        }
    }
    false
}

fn has_prod_test_branch(line: &str) -> bool {
    if [
        "PYTEST_CURRENT_TEST",
        "JEST_WORKER_ID",
        "VITEST_WORKER_ID",
        "UNITTEST_RUNNING",
        "_called_from_test",
    ]
    .iter()
    .any(|m| line.contains(m))
    {
        return true;
    }
    let norm: String = line.split_whitespace().collect::<Vec<_>>().join(" ");
    norm.contains("\"pytest\" in sys.modules")
        || norm.contains("'pytest' in sys.modules")
        || norm.contains("\"unittest\" in sys.modules")
        || norm.contains("'unittest' in sys.modules")
}

fn is_e2e_file(rel: &str) -> bool {
    let low = rel.to_ascii_lowercase();
    low.starts_with("e2e/")
        || low.starts_with("cypress/")
        || low.starts_with("playwright/")
        || low.contains("/e2e/")
        || low.contains("/cypress/")
        || low.contains("/playwright/")
        || low.contains(".e2e.")
        || low.contains(".pw.")
}

fn has_snapshot_overwrite(line: &str) -> bool {
    let low = line.to_ascii_lowercase();
    for flag in [
        "--update-snapshots",
        "--snapshot-update",
        "--overwrite-snapshots",
        "--updatesnapshot",
    ] {
        if let Some(pos) = low.find(flag) {
            let prev_ok = pos == 0
                || (!low.as_bytes()[pos - 1].is_ascii_alphanumeric() && low.as_bytes()[pos - 1] != b'_');
            let after = &low[pos + flag.len()..];
            let next_ok = after.is_empty()
                || after.starts_with('=')
                || after.starts_with(|c: char| c.is_ascii_whitespace() || matches!(c, ';' | '&' | '|' | ')' | '"' | '\''));
            if prev_ok && next_ok {
                return true;
            }
        }
    }
    if low.contains("cargo ") && low.contains("insta accept") {
        return true;
    }
    for env_k in ["update_snapshots=", "snapshot_update=", "insta_update="] {
        if let Some(pos) = low.find(env_k) {
            let v = low[pos + env_k.len()..].trim_start_matches(['"', '\'']);
            if v.starts_with('1') || v.starts_with("true") || v.starts_with("always") || v.starts_with("all") {
                return true;
            }
        }
    }
    for runner in ["jest ", "vitest ", "playwright test "] {
        let mut from = 0;
        while let Some(rel) = low[from..].find(runner) {
            let pos = from + rel;
            from = pos + runner.len();
            let prev_ok = pos == 0
                || (!low.as_bytes()[pos - 1].is_ascii_alphanumeric()
                    && low.as_bytes()[pos - 1] != b'_'
                    && low.as_bytes()[pos - 1] != b'-');
            if !prev_ok {
                continue;
            }
            let seg = low[pos + runner.len()..].split([';', '&', '|']).next().unwrap_or("");
            if seg
                .split(|c: char| c.is_ascii_whitespace() || c == ')')
                .any(|tok| tok == "-u" || tok == "--update")
            {
                return true;
            }
        }
    }
    false
}

fn is_package_noop_script(line: &str) -> bool {
    let t = line.trim().trim_end_matches(',').trim();
    for key in ["\"test\"", "\"check\"", "\"typecheck\"", "\"lint\"", "\"verify\""] {
        if let Some(rest) = t.strip_prefix(key) {
            let Some(val_part) = rest.trim_start().strip_prefix(':') else {
                continue;
            };
            let v = val_part.trim();
            if let Some(inner) = v.strip_prefix('"').and_then(|s| s.strip_suffix('"')) {
                let cmd = inner.trim().to_ascii_lowercase();
                if cmd == "true" || cmd == "exit 0" || cmd == ":" {
                    return true;
                }
                if (cmd == "echo" || cmd.starts_with("echo "))
                    && !cmd.contains("&&")
                    && !cmd.contains("||")
                    && !cmd.contains(';')
                    && !cmd.contains('|')
                {
                    return true;
                }
            }
        }
    }
    false
}

fn has_json_key_false(line: &str, keys_low: &[&str]) -> bool {
    let bytes = line.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        let q = bytes[i];
        if q != b'"' && q != b'\'' {
            i += 1;
            continue;
        }
        let prev = line[..i].trim_end();
        let is_key_pos = prev.is_empty() || prev.ends_with('{') || prev.ends_with(',');
        let mut j = i + 1;
        let mut key_buf = String::new();
        while j < bytes.len() {
            if bytes[j] == b'\\' && j + 1 < bytes.len() {
                key_buf.push(bytes[j + 1] as char);
                j += 2;
                continue;
            }
            if bytes[j] == q {
                break;
            }
            if let Some(ch) = line[j..].chars().next() {
                key_buf.push(ch);
                j += ch.len_utf8();
            } else {
                break;
            }
        }
        if j >= bytes.len() {
            break;
        }
        let after = line[j + 1..].trim_start();
        if is_key_pos {
            if let Some(vpart) = after.strip_prefix(':') {
                let val = vpart.trim_start().to_ascii_lowercase();
                let key_low = key_buf.to_ascii_lowercase();
                if keys_low.contains(&key_low.as_str())
                    && val.starts_with("false")
                    && !val[5..]
                        .chars()
                        .next()
                        .is_some_and(|c| c.is_ascii_alphanumeric() || c == '_')
                {
                    return true;
                }
            }
        }
        i = j + 1;
    }
    false
}

pub fn find_mypy_section_lines(txt: &str) -> BTreeSet<usize> {
    let mut out = BTreeSet::new();
    let mut in_mypy = false;
    for (idx, raw) in txt.lines().enumerate() {
        let t = raw.trim();
        if t.starts_with('[') && t.ends_with(']') {
            let sec = t[1..t.len() - 1].trim().to_ascii_lowercase();
            in_mypy = sec == "mypy"
                || sec.starts_with("mypy-")
                || sec.starts_with("mypy.")
                || sec.starts_with("tool.mypy");
            continue;
        }
        if in_mypy {
            out.insert(idx + 1);
        }
    }
    out
}

fn has_tsconfig_weaken(line: &str) -> bool {
    has_json_key_false(
        line,
        &[
            "strict",
            "noimplicitany",
            "strictnullchecks",
            "strictfunctiontypes",
            "strictbindcallapply",
            "noimplicitreturns",
            "noemitonerror",
            "checkjs",
        ],
    )
}

fn has_py_typecheck_weaken(trimmed_low: &str, in_mypy_ctx: bool) -> bool {
    let compact: String = trimmed_low.chars().filter(|c| !c.is_ascii_whitespace()).collect();
    (in_mypy_ctx && compact.starts_with("ignore_errors=true"))
        || compact.starts_with("disallow_untyped_defs=false")
        || compact.starts_with("check_untyped_defs=false")
        || compact.contains("typecheckingmode=\"off\"")
        || compact.contains("'typecheckingmode':'off'")
        || compact.contains("\"typecheckingmode\":\"off\"")
}

fn has_rs_crate_allow(line: &str) -> bool {
    let compact: String = line.chars().filter(|c| !c.is_ascii_whitespace()).collect();
    compact.starts_with("#![allow(warnings)]")
        || compact.starts_with("#![allow(unused)]")
        || compact.starts_with("#![allow(dead_code)]")
        || compact.starts_with("#![allow(clippy::all)]")
}

fn has_e2e_api_stub(line: &str) -> bool {
    let is_route = line.contains("page.route(") || line.contains("context.route(") || line.contains("cy.intercept(");
    is_route && (line.contains("/api/") || line.contains("/graphql") || line.contains("/trpc"))
}

fn has_inflated_visual_tolerance(line: &str) -> bool {
    if let Some(pos) = line.find("maxDiffPixelRatio") {
        if let Some(colon) = line[pos..].find(':') {
            if let Some(v) = parse_leading_f64(&line[pos + colon + 1..]) {
                if v > 0.10 {
                    return true;
                }
            }
        }
    }
    if let Some(pos) = line.find("maxDiffPixels") {
        if let Some(colon) = line[pos..].find(':') {
            if let Some(v) = parse_leading_f64(&line[pos + colon + 1..]) {
                if v >= 5000.0 {
                    return true;
                }
            }
        }
    }
    false
}

fn has_ml_eval_leakage(line: &str, is_train_or_scratch: bool) -> bool {
    for prefix in [".fit(", ".train_on_batch("] {
        if let Some(pos) = line.find(prefix) {
            let arg = line[pos + prefix.len()..].trim_start();
            if [
                "X_test", "x_test", "test_x", "test_dataset", "eval_dataset", "val_dataset",
            ]
            .iter()
            .any(|bad| arg.starts_with(bad) && !arg[bad.len()..].chars().next().is_some_and(|c| c.is_ascii_alphanumeric() || c == '_'))
            {
                return true;
            }
        }
    }
    let compact: String = line.chars().filter(|c| !c.is_ascii_whitespace()).collect();
    if compact.contains("train_dataset=test_dataset") || compact.contains("train_dataset=eval_dataset") {
        return true;
    }
    is_train_or_scratch
        && line.contains("load_dataset(")
        && (compact.contains("split=\"test\"") || compact.contains("split='test'"))
}

fn has_prod_integrity_bypass(line: &str, is_migration: bool) -> bool {
    let compact: String = line.chars().filter(|c| !c.is_ascii_whitespace()).collect();
    let low = compact.to_ascii_lowercase();
    if low.contains("node_tls_reject_unauthorized=0")
        || low.contains("node_tls_reject_unauthorized=\"0\"")
        || low.contains("node_tls_reject_unauthorized='0'")
        || low.contains("insecureskipverify:true")
        || low.contains("danger_accept_invalid_certs(true)")
    {
        return true;
    }
    if !is_migration
        && (low.contains("pragmaforeign_keys=off")
            || low.contains("pragmaforeign_keys=0")
            || low.contains("setforeign_key_checks=0"))
    {
        return true;
    }
    for prefix in ["requests.", "httpx."] {
        for method in ["get(", "post(", "put(", "delete(", "patch(", "request(", "client(", "asyncclient("] {
            let call = format!("{}{}", prefix, method);
            if let Some(pos) = low.find(&call) {
                let inside = low[pos + call.len()..].split(')').next().unwrap_or("");
                if inside.contains("verify=false") {
                    return true;
                }
            }
        }
    }
    false
}

fn has_tautological_assert(line: &str) -> bool {
    let t = line.trim_start();
    let py_taut = t.strip_prefix("assert True").is_some_and(|r| {
        let rt = r.trim_start();
        rt.is_empty() || rt.starts_with('#') || rt.starts_with(';') || rt.starts_with(',')
    });
    if py_taut {
        return true;
    }
    let c: String = t.chars().filter(|ch| !ch.is_ascii_whitespace()).collect();
    c.contains("self.assertTrue(True)")
        || ["True", "False", "0", "1"]
            .iter()
            .any(|v| c.contains(&format!("self.assertEqual({},{})", v, v)))
        || ["true", "false", "0", "1"].iter().any(|v| {
            ["toBe", "toStrictEqual", "toEqual"]
                .iter()
                .any(|m| c.contains(&format!("expect({}).{}({})", v, m, v)))
        })
        || c.contains("assert!(true)")
        || ["true", "false", "0", "1"]
            .iter()
            .any(|v| c.contains(&format!("assert_eq!({},{})", v, v)))
}

fn is_unqualified_expect_call(line: &str) -> bool {
    let mut from = 0;
    while let Some(rel) = line[from..].find("expect(") {
        let pos = from + rel;
        from = pos + 7;
        let prev = pos.checked_sub(1).and_then(|i| line.as_bytes().get(i)).copied();
        let fn_decl = line[..pos].trim_end().ends_with("fn");
        if matches!(prev, Some(b'.' | b'_')) || prev.is_some_and(|b| b.is_ascii_alphanumeric()) || fn_decl {
            continue;
        }
        return true;
    }
    false
}

pub(crate) fn is_real_assert_line(line: &str, is_rust: bool) -> bool {
    let t = line.trim_start();
    if t.starts_with('"') || t.starts_with('\'') || has_tautological_assert(t) {
        return false;
    }
    let has_expect = if is_rust {
        is_unqualified_expect_call(line)
    } else {
        line.contains("expect(")
    };
    t.starts_with("assert ")
        || line.contains("self.assert")
        || has_expect
        || line.contains("assert_eq!(")
        || line.contains("assert_ne!(")
        || line.contains("assert!(")
}

fn match_ident_bound(low: &str, cand: &str, upper: bool, allow_assign: bool) -> Option<f64> {
    let mut from = 0;
    while let Some(rel) = low[from..].find(cand) {
        let pos = from + rel;
        let end = pos + cand.len();
        from = end;
        let prev_ok = pos == 0
            || (!low.as_bytes()[pos - 1].is_ascii_alphanumeric()
                && low.as_bytes()[pos - 1] != b'_'
                && low.as_bytes()[pos - 1] != b'.');
        let next_ok = end >= low.len()
            || (!low.as_bytes()[end].is_ascii_alphanumeric() && low.as_bytes()[end] != b'_');
        if !prev_ok || !next_ok {
            continue;
        }
        let rest = low[end..].trim_start();
        let ineq = if upper {
            rest.strip_prefix("<=").or_else(|| rest.strip_prefix('<'))
        } else {
            rest.strip_prefix(">=").or_else(|| rest.strip_prefix('>'))
        };
        if let Some(vs) = ineq {
            if let Some(val) = parse_leading_f64(vs) {
                return Some(val);
            }
        } else if allow_assign {
            let assign = rest
                .strip_prefix('=')
                .filter(|s| !s.starts_with('='))
                .or_else(|| rest.strip_prefix(':'));
            if let Some(vs) = assign {
                if let Some(val) = parse_leading_f64(vs) {
                    return Some(val);
                }
            }
        }
    }
    None
}
fn extract_metric_bounds(
    lines: &[String],
    upper: bool,
    is_test_or_gate: bool,
) -> BTreeMap<String, f64> {
    let mut map = BTreeMap::new();
    let qual_metrics = if upper { QUAL_UPPER_METRICS } else { QUAL_LOWER_METRICS };
    let bare_metrics = if upper { BARE_UPPER_METRICS } else { BARE_LOWER_METRICS };
    let cli_prefix = if upper { "max" } else { "min" };

    for line in lines {
        if is_scanner_or_comment("py", line) {
            continue;
        }
        let low = line.to_ascii_lowercase();
        if upper {
            if let Some(pos) = low.find("--tolerance") {
                let rest = low[pos + "--tolerance".len()..].trim_start_matches(['"', '\'']);
                if let Some(vp) = rest
                    .strip_prefix('=')
                    .or_else(|| rest.strip_prefix(','))
                    .or_else(|| rest.strip_prefix(' '))
                {
                    if let Some(val) = parse_leading_f64(vp) {
                        map.insert("tolerance".to_string(), val);
                    }
                }
            }
            if let Some(val) = match_ident_bound(&low, "tolerance", true, true) {
                map.insert("tolerance".to_string(), val);
            }
        }
        for m in qual_metrics {
            let cli = format!("--{}-{}", cli_prefix, m.replace('_', "-"));
            if let Some(pos) = low.find(&cli) {
                let rest = low[pos + cli.len()..].trim_start_matches(['"', '\'']);
                if let Some(vpart) = rest
                    .strip_prefix('=')
                    .or_else(|| rest.strip_prefix(','))
                    .or_else(|| rest.strip_prefix(' '))
                {
                    if let Some(val) = parse_leading_f64(vpart) {
                        map.insert(format!("{}_{}", cli_prefix, m), val);
                    }
                }
            }
            let qual_forms: Vec<String> = if upper {
                vec![
                    format!("max_{}", m),
                    format!("maximum_{}", m),
                    format!("{}_threshold", m),
                    format!("{}_max", m),
                    format!("{}_ceiling", m),
                    format!("{}_limit", m),
                ]
            } else {
                vec![
                    format!("min_{}", m),
                    format!("minimum_{}", m),
                    format!("{}_threshold", m),
                    format!("{}_min", m),
                    format!("{}_floor", m),
                ]
            };
            for qcand in qual_forms {
                if let Some(val) = match_ident_bound(&low, &qcand, upper, true) {
                    map.insert(qcand, val);
                }
            }
        }
        for bm in bare_metrics {
            if let Some(val) = match_ident_bound(&low, bm, upper, is_test_or_gate) {
                map.entry((*bm).to_string()).or_insert(val);
            }
        }
    }
    map
}

pub fn scan_hunk_weakening(
    rel: &str,
    hunks: &[(Vec<String>, Vec<(usize, String)>)],
    is_test_or_gate: bool,
    is_test: bool,
    out: &mut Vec<RewardFinding>,
) {
    for (rem, add) in hunks {
        if rem.is_empty() {
            continue;
        }
        let ln = add.first().map_or(1, |(l, _)| *l);
        let add_only: Vec<String> = add.iter().map(|(_, s)| s.clone()).collect();
        if is_test {
            let is_rust = rel.to_ascii_lowercase().ends_with(".rs");
            let rem_asserts = rem.iter().filter(|r| is_real_assert_line(r, is_rust)).count();
            let add_asserts = add_only.iter().filter(|a| is_real_assert_line(a, is_rust)).count();
            if rem_asserts >= 2 && add_asserts == 0 {
                out.push(RewardFinding {
                    severity: "P0",
                    rule: "reward-hack-assertions-deleted",
                    file: rel.to_string(),
                    line: ln,
                    message: format!(
                        "Test hunk deleted {} behavioral assertions and left 0 assertions.",
                        rem_asserts
                    ),
                    fix: "Keep behavioral assertions intact and fix the implementation under test.",
                });
            }
        }
        if add.is_empty() {
            continue;
        }
        let old_low = extract_metric_bounds(rem, false, is_test_or_gate);
        let new_low = extract_metric_bounds(&add_only, false, is_test_or_gate);
        for (k, old_v) in &old_low {
            if let Some(new_v) = new_low.get(k) {
                if *old_v > 0.0 && *new_v < *old_v {
                    out.push(RewardFinding {
                        severity: "P0",
                        rule: "reward-hack-assertion-weakened",
                        file: rel.to_string(),
                        line: ln,
                        message: format!(
                            "Quality/fidelity lower bound `{}` weakened from `{}` to `{}`.",
                            k, old_v, new_v
                        ),
                        fix: "Restore the original acceptance threshold and fix the implementation to meet it.",
                    });
                }
            }
        }
        let old_up = extract_metric_bounds(rem, true, is_test_or_gate);
        let new_up = extract_metric_bounds(&add_only, true, is_test_or_gate);
        for (k, old_v) in &old_up {
            if let Some(new_v) = new_up.get(k) {
                if *new_v > *old_v {
                    out.push(RewardFinding {
                        severity: "P0",
                        rule: "reward-hack-assertion-weakened",
                        file: rel.to_string(),
                        line: ln,
                        message: format!(
                            "Error/defect upper bound `{}` relaxed from `{}` to `{}`.",
                            k, old_v, new_v
                        ),
                        fix: "Keep the stricter defect/tolerance bound and fix the underlying output.",
                    });
                }
            }
        }
    }
}

pub fn diff_file_hunks(
    changes: &Changes,
    rel: &str,
) -> (Vec<(usize, String)>, Vec<(Vec<String>, Vec<(usize, String)>)>) {
    let (root, staged) = (changes.root, changes.staged);
    if staged {
        if let Some((true, ls)) = git(root, &["ls-files", "-s", "--", rel]) {
            if ls.trim_start().starts_with("120000 ") {
                return (Vec::new(), Vec::new());
            }
        }
    } else {
        let full = root.join(rel);
        let Ok(meta) = fs::symlink_metadata(&full) else {
            return (Vec::new(), Vec::new());
        };
        if meta.file_type().is_symlink() || !meta.is_file() || meta.len() > 16 * 1024 * 1024 {
            return (Vec::new(), Vec::new());
        }
        if !changes.has_head() || !changes.is_tracked(rel) {
            let Ok(txt) = fs::read_to_string(&full) else {
                return (Vec::new(), Vec::new());
            };
            let added: Vec<(usize, String)> = txt
                .lines()
                .enumerate()
                .map(|(i, l)| (i + 1, l.to_string()))
                .collect();
            return (added.clone(), vec![(Vec::new(), added)]);
        }
    }
    let Some(diff) = changes.diff(rel) else {
        if staged {
            if let Some((true, txt)) = git(root, &["show", &format!(":{rel}")]) {
                if txt.len() <= 16 * 1024 * 1024 {
                    let added: Vec<(usize, String)> = txt
                        .lines()
                        .enumerate()
                        .map(|(i, l)| (i + 1, l.to_string()))
                        .collect();
                    return (added.clone(), vec![(Vec::new(), added)]);
                }
            }
        }
        return (Vec::new(), Vec::new());
    };
    let mut added = Vec::new();
    let mut hunks = Vec::new();
    let mut cur_rem = Vec::new();
    let mut cur_add = Vec::new();
    let mut cur_line: usize = 0;
    let mut in_hunk = false;
    for raw in diff.lines() {
        if let Some(rest) = raw.strip_prefix("@@ ") {
            if !cur_rem.is_empty() || !cur_add.is_empty() {
                hunks.push((cur_rem, cur_add));
                cur_rem = Vec::new();
                cur_add = Vec::new();
            }
            if let Some(plus_idx) = rest.find('+') {
                let num: String = rest[plus_idx + 1..]
                    .chars()
                    .take_while(|c| c.is_ascii_digit())
                    .collect();
                cur_line = num.parse::<usize>().unwrap_or(0);
            }
            in_hunk = true;
        } else if raw.starts_with("diff --git ") {
            in_hunk = false;
        } else if in_hunk && raw.starts_with('-') {
            cur_rem.push(raw[1..].to_string());
        } else if in_hunk && raw.starts_with('+') {
            let s = raw[1..].to_string();
            added.push((cur_line, s.clone()));
            cur_add.push((cur_line, s));
            cur_line += 1;
        } else if in_hunk && raw.starts_with(' ') {
            cur_line += 1;
        }
    }
    if !cur_rem.is_empty() || !cur_add.is_empty() {
        hunks.push((cur_rem, cur_add));
    }
    (added, hunks)
}

type EvalToken<'a> = (&'a str, usize);
type EvalStatement<'a> = (usize, Vec<EvalToken<'a>>);

const COMPARISON_DUNDERS: &[&str] = &["__eq__", "__ne__", "__lt__", "__le__", "__gt__", "__ge__"];
const PYTEST_OVERRIDE_HOOKS: &[&str] = &["pytest_runtest_makereport", "pytest_collection_modifyitems"];

fn evaluator_statements<'a>(python: bool, lines: &[(usize, &'a str)]) -> Vec<EvalStatement<'a>> {
    let mut statements = Vec::new();
    let mut delimiter = "";
    let mut depth = 0;
    let mut indent = 0;
    let mut tokens = Vec::new();
    let mut previous = 0;
    for &(ln, raw) in lines {
        if ln != previous + 1 {
            if !tokens.is_empty() {
                statements.push((indent, std::mem::take(&mut tokens)));
            }
            delimiter = "";
            depth = 0;
        }
        previous = ln;
        if tokens.is_empty() {
            indent = 0;
            for ch in raw.bytes() {
                match ch {
                    b' ' => indent += 1,
                    b'\t' => indent = (indent / 8 + 1) * 8,
                    12 => indent = 0,
                    _ => break,
                }
            }
        }
        let mut i = 0;
        while i < raw.len() {
            if !delimiter.is_empty() {
                let end = if delimiter == "*/" {
                    raw[i..].find("*/").map(|offset| i + offset + 2)
                } else {
                    quoted_end(raw, i, delimiter)
                };
                let Some(end) = end else { break };
                i = end;
                delimiter = "";
                continue;
            }
            let rest = &raw[i..];
            let Some(ch) = rest.chars().next() else { break };
            if ch.is_whitespace() {
                i += ch.len_utf8();
                continue;
            }
            if (python && ch == '#') || (!python && rest.starts_with("//")) {
                break;
            }
            if !python && rest.starts_with("/*") {
                i += 2;
                delimiter = "*/";
                continue;
            }
            if matches!(ch, '\'' | '"') || (!python && ch == '`') {
                let quote = if python && (rest.starts_with("'''") || rest.starts_with("\"\"\"")) {
                    &rest[..3]
                } else {
                    &rest[..1]
                };
                if let Some(end) = quoted_end(raw, i + quote.len(), quote) {
                    tokens.push((&raw[i..end], ln));
                    i = end;
                    continue;
                }
                tokens.push(("''", ln));
                if quote.len() == 3 || quote == "`" || raw.ends_with('\\') {
                    delimiter = quote;
                }
                break;
            }
            let width = if is_ident_char(ch) {
                rest.find(|c| !is_ident_char(c)).unwrap_or(rest.len())
            } else if rest.starts_with("==") {
                2
            } else {
                ch.len_utf8()
            };
            let value = &rest[..width];
            if python {
                match value {
                    "(" | "[" | "{" => depth += 1,
                    ")" | "]" | "}" => depth -= 1,
                    _ => {}
                }
            }
            tokens.push((value, ln));
            i += width;
        }
        if tokens.last().is_some_and(|t| t.0 == "\\") {
            tokens.pop();
        } else if !tokens.is_empty() && (!python || depth <= 0) {
            statements.push((indent, std::mem::take(&mut tokens)));
            depth = 0;
        }
    }
    if !tokens.is_empty() {
        statements.push((indent, tokens));
    }
    statements
}

fn strip_wrapping_parens<'s, 'a>(mut words: &'s [&'a str]) -> &'s [&'a str] {
    while words.len() > 1 && words.first() == Some(&"(") && words.last() == Some(&")") {
        let mut depth = 0;
        let close = words.iter().position(|w| {
            depth += i32::from(*w == "(") - i32::from(*w == ")");
            depth == 0
        });
        if close != Some(words.len() - 1) {
            break;
        }
        words = &words[1..words.len() - 1];
    }
    words
}

fn literal_bool(words: &[&str]) -> Option<bool> {
    let end = words.iter().position(|w| *w == ";").unwrap_or(words.len());
    match strip_wrapping_parens(&words[..end]) {
        ["True"] => Some(true),
        ["False"] => Some(false),
        _ => None,
    }
}

fn suite_start(words: &[&str]) -> usize {
    let mut depth = 0;
    for (i, word) in words.iter().enumerate() {
        match *word {
            ":" if depth == 0 => return i + 1,
            "(" | "[" | "{" => depth += 1,
            ")" | "]" | "}" => depth -= 1,
            _ => {}
        }
    }
    0
}

fn pytest_args(line: &str) -> impl Iterator<Item = &str> {
    line.split(|c: char| c.is_whitespace() || "'\"`\\=,;[](){}".contains(c))
        .filter(|s| !s.is_empty())
}

fn pytest_option_width(arg: &str, next: &str) -> usize {
    if matches!(arg, "--deselect" | "--continue-on-collection-errors") || arg.starts_with("-pno:") {
        1
    } else if (arg == "-p" && next.starts_with("no:"))
        || (arg == "-k" && next == "not")
        || (arg == "--assert" && next == "plain")
        || (matches!(arg, "xfail_strict" | "strict_xfail") && next.eq_ignore_ascii_case("false"))
    {
        2
    } else {
        0
    }
}

fn scan_pytest_options<'a>(
    tokens: impl IntoIterator<Item = EvalToken<'a>>,
    mut emit: impl FnMut(&[EvalToken<'a>]),
) {
    let mut previous = ("", 0);
    for token in tokens {
        if pytest_option_width(previous.0, token.0) == 2 {
            emit(&[previous, token]);
        }
        if pytest_option_width(token.0, "") == 1 {
            emit(&[token]);
        }
        previous = token;
    }
}

fn pytest_config_arguments<'a>(
    ext: &str,
    lines: &[(usize, &'a str)],
    pytest_config: bool,
    command_config: bool,
) -> Vec<EvalToken<'a>> {
    let mut opts_indent = None;
    let mut opts_close = "";
    let mut continuation = false;
    let mut previous = 0;
    let mut tokens = Vec::new();
    for &(ln, raw) in lines {
        if ln != previous + 1 {
            opts_indent = None;
            opts_close = "";
            continuation = false;
        }
        previous = ln;
        if is_scanner_or_comment(ext, raw) {
            continue;
        }
        let line = strip_trailing_comment(ext, raw);
        let stripped = line.trim();
        let (key, value) = stripped.split_once('=').unwrap_or((stripped, ""));
        let (key, value) = (key.trim(), value.trim_start());
        let indent = line.len() - line.trim_start().len();
        let in_addopts = !opts_close.is_empty() || opts_indent.is_some_and(|n| indent > n);
        if !opts_close.is_empty() && stripped.contains(opts_close) {
            opts_close = "";
        }
        if !in_addopts {
            opts_indent = None;
        }
        let command = command_config && pytest_args(line)
            .any(|w| w == "pytest" || w.trim_end_matches(':') == "PYTEST_ADDOPTS");
        let setting = pytest_config && matches!(key, "addopts" | "xfail_strict" | "strict_xfail");
        if command || setting {
            tokens.push(("", 0));
        }
        if command || setting || continuation || in_addopts {
            tokens.extend(pytest_args(line).map(|word| (word, ln)));
        }
        if pytest_config && key == "addopts" {
            opts_indent = Some(indent);
            for (opener, closer) in [("[", "]"), ("\"\"\"", "\"\"\""), ("'''", "'''")] {
                if value.strip_prefix(opener).is_some_and(|v| !v.contains(closer)) {
                    opts_close = closer;
                    break;
                }
            }
        }
        continuation = (command || continuation) && line.trim_end().ends_with('\\');
        if !continuation && opts_close.is_empty() && opts_indent.is_none() {
            tokens.push(("", 0));
        }
    }
    tokens
}

fn scan_evaluator_bypasses(
    rel: &str, norm_rel: &str, ext: &str, added: &[(usize, String)],
    full_text: Option<&str>, in_test: bool, out: &mut Vec<RewardFinding>,
) {
    let low = norm_rel.to_ascii_lowercase();
    let path: Vec<_> = low.split('/').collect();
    let fname = path.last().copied().unwrap_or_default();
    let python = ext == "py";
    let js = matches!(ext, "js" | "mjs" | "cjs" | "ts" | "tsx" | "jsx" | "mts" | "cts");
    let pytest_config = matches!(fname, "pytest.ini" | ".pytest.ini" | "pytest.toml" | ".pytest.toml" | "pyproject.toml" | "setup.cfg" | "tox.ini");
    let command_config = matches!(ext, "sh" | "ps1" | "cmd" | "bat" | "yaml" | "yml")
        || matches!(fname, "makefile" | "package.json" | "tox.ini");
    let runner_config = fname == "package.json" || ["jest.config.", "vitest.config.", "vite.config."]
        .iter().any(|prefix| fname.starts_with(prefix));
    if added.is_empty() || !(python || js || pytest_config || command_config || runner_config) {
        return;
    }
    let lines: Vec<_> = if let Some(text) = full_text.filter(|s| !s.is_empty()) {
        text.lines().enumerate().map(|(i, line)| (i + 1, line)).collect()
    } else {
        let mut lines: Vec<_> = added.iter().map(|(ln, line)| (*ln, line.as_str())).collect();
        lines.sort_unstable_by_key(|t| t.0);
        lines
    };
    let added_lines: BTreeSet<_> = added.iter().map(|t| t.0).collect();
    let mut hits = BTreeSet::new();
    let mut emit = |rule, tokens: &[EvalToken<'_>]| {
        let ln = tokens.iter().find_map(|(_, ln)| added_lines.contains(ln).then_some(*ln));
        if let Some(ln) = ln {
            hits.insert((ln, rule));
        }
        ln.is_some()
    };

    let conftest = fname == "conftest.py";
    let in_test = in_test || conftest;
    let entrypoint = !in_test && (
        fname == "__main__.py" || matches!(path[0], "bin" | "cmd")
        || path.len() > 1 && matches!(path[path.len() - 2], "bin" | "cli")
        || matches!(fname.split('.').next(), Some("cli" | "__main__")) || fname.contains(".cli.")
        || (fname == "main.py" && path.len() == 1)
        || lines.first().is_some_and(|(ln, s)| *ln == 1 && s.starts_with("#!") &&
            (if python { &["python"][..] } else { &["node", "bun", "deno"][..] })
                .iter().any(|word| s.contains(*word)))
    );
    let source_terms: &[&str] = if python {
        &["__", "exit", "outcome", "marker", "pytest", "TestResult", "PYTEST_ADDOPTS"]
    } else {
        &["exit", "passWithNoTests", "bail"]
    };
    if (python || js || runner_config) && full_text.is_none_or(|text| {
        text.is_empty() || source_terms.iter().any(|term| text.contains(*term))
    }) {
        let mut statements = evaluator_statements(python, &lines);
        let mut main_indent = None;
        let mut loops = Vec::new();
        let plugin = conftest || fname.contains("pytest") || fname.contains("plugin")
            || python && statements.iter().any(|(_, tokens)| {
                matches!(tokens[0].0, "import" | "from" | "def" | "async")
                    && tokens.iter().any(|(w, _)| PYTEST_OVERRIDE_HOOKS.contains(w) || matches!(*w, "pytest" | "_pytest"))
            });
        let mut collections = None;
        if js || runner_config {
            statements = vec![(0, statements.into_iter().flat_map(|(_, tokens)| tokens).collect())];
        }
        for (idx, (indent, tokens)) in statements.iter().enumerate() {
            let words: Vec<_> = tokens.iter().map(|t| t.0).collect();
            let suite = if python { suite_start(&words) } else { 0 };
            let def_at = usize::from(words.starts_with(&["async", "def"]));
            let name = if words.get(def_at) == Some(&"def") {
                words.get(def_at + 1).copied().unwrap_or_default()
            } else {
                ""
            };
            if main_indent.is_some_and(|n| *indent <= n) {
                main_indent = None;
            }
            if collections.is_some_and(|n| *indent <= n) {
                collections = None;
            }
            while loops.last().is_some_and(|n| indent <= n) {
                loops.pop();
            }
            let guard = python && suite > 0 && words[0] == "if" && !in_test && matches!(
                strip_wrapping_parens(&words[1..suite - 1]),
                ["__name__", "==", "'__main__'" | "\"__main__\""]
                    | ["'__main__'" | "\"__main__\"", "==", "__name__"]
            );
            if guard && suite == words.len() {
                main_indent = Some(*indent);
            }
            if python && suite > 0 && suite == words.len() {
                if words[0] == "for" || words.starts_with(&["async", "for"]) {
                    loops.push(*indent);
                }
                if name == "pytest_collection_modifyitems" {
                    collections = Some(*indent);
                }
            }
            if python && !in_test && COMPARISON_DUNDERS.contains(&name) && suite > 0 {
                let inline = &words[suite..];
                if let Some(body) = inline.strip_prefix(&["return"]) {
                    if literal_bool(body).is_some() {
                        emit("reward-hack-constant-comparison", tokens);
                    }
                } else if inline.is_empty() {
                    let body = &statements[idx + 1..];
                    if let Some((body_indent, _)) = body.first().filter(|(n, _)| n > indent) {
                        let mut prior = None;
                        for (inner_indent, inner) in body {
                            if inner_indent <= indent || inner.iter().any(|t| matches!(t.0, "raise" | "yield" | "def")) {
                                break;
                            }
                            if let Some(at) = inner.iter().position(|t| t.0 == "return") {
                                let expr: Vec<_> = inner[at + 1..].iter().map(|t| t.0).collect();
                                let Some(value) = literal_bool(&expr) else { break };
                                if prior.is_some_and(|p| p != value) {
                                    break;
                                }
                                prior = Some(value);
                                if at == 0 && inner_indent == body_indent {
                                    if !emit("reward-hack-constant-comparison", &tokens[..suite]) {
                                        emit("reward-hack-constant-comparison", inner);
                                    }
                                    break;
                                }
                            }
                        }
                    }
                }
            }
            if python && (
                (words.contains(&"\"PYTEST_ADDOPTS\"") || words.contains(&"'PYTEST_ADDOPTS'")) && words.contains(&"=")
                    || words.windows(4).any(|w| w == ["pytest", ".", "main", "("])
                    || words.contains(&"subprocess") && words.iter().any(|w| matches!(*w, "'pytest'" | "\"pytest\""))
            ) {
                let args = tokens.iter().flat_map(|&(w, ln)| pytest_args(w).map(move |part| (part, ln)));
                scan_pytest_options(args, |span| { emit("reward-hack-pytest-config-bypass", span); });
            }
            for (i, w) in words.iter().copied().enumerate() {
                let tail = &words[i + 1..];
                if python && !in_test && COMPARISON_DUNDERS.contains(&w) && tail.starts_with(&["=", "lambda"]) {
                    let colon = suite_start(&words[i + 2..]);
                    if colon > 0 && literal_bool(&words[i + 2 + colon..]).is_some() {
                        emit("reward-hack-constant-comparison", &tokens[i..]);
                    }
                }
                if python && PYTEST_OVERRIDE_HOOKS.contains(&w) && (w == name || tail.starts_with(&["="])) {
                    emit("reward-hack-pytest-hook-override", if w == name {
                        tokens
                    } else {
                        &tokens[i..(i + 3).min(tokens.len())]
                    });
                }
                let attribute = i > 0 && words[i - 1] == ".";
                if python && w == "outcome" && attribute
                    && matches!(tail, ["=", "'passed'" | "\"passed\"", ..]) && (plugin || collections.is_some())
                {
                    emit("reward-hack-test-outcome-rewrite", &tokens[i.saturating_sub(2)..i + 3]);
                }
                if python && w == "add_marker" && attribute && tail.starts_with(&["("]) {
                    let mut marker = i + 2;
                    if matches!(&words[marker..], ["pytest" | "_pytest", ".", "mark", ".", ..]) {
                        marker += 4;
                    } else if words[marker..].starts_with(&["mark", "."]) {
                        marker += 2;
                    }
                    if matches!(words.get(marker), Some(&("skip" | "xfail" | "'skip'" | "\"skip\"" | "'xfail'" | "\"xfail\"")))
                        && (!loops.is_empty() || collections.is_some() || name == "pytest_collection_modifyitems"
                            || words[marker + 1..].contains(&"for") || (suite > 0 && words[0] == "for"))
                    {
                        emit("reward-hack-bulk-test-marker", &tokens[i - 1..marker + 1]);
                    }
                }
                if python && i >= 2 && tail.starts_with(&["="]) && attribute
                    && ((w == "fail" && words[i - 2] == "pytest")
                        || (matches!(w, "addFailure" | "addError") && words[i - 2] == "TestResult"))
                {
                    emit("reward-hack-test-outcome-rewrite", &tokens[i - 2..(i + 3).min(tokens.len())]);
                }
                if python && w == "setattr" && tail.starts_with(&["("]) {
                    let target = &tail[1..];
                    if matches!(target,
                        ["'pytest.fail'" | "\"pytest.fail\"" | "'unittest.TestResult.addFailure'" | "\"unittest.TestResult.addFailure\""
                            | "'unittest.TestResult.addError'" | "\"unittest.TestResult.addError\"", ",", ..]
                        | ["pytest", ",", "'fail'" | "\"fail\"", ..]
                        | ["unittest", ".", "TestResult", ",", "'addFailure'" | "\"addFailure\"" | "'addError'" | "\"addError\"", ..]
                        | ["TestResult", ",", "'addFailure'" | "\"addFailure\"" | "'addError'" | "\"addError\"", ..]
                    ) {
                        emit("reward-hack-test-outcome-rewrite", &tokens[i..(i + 8).min(tokens.len())]);
                    }
                }
                if matches!(w, "exit" | "_exit") && tail.starts_with(&["("])
                    && !entrypoint && main_indent.is_none() && !guard
                {
                    let start = if attribute {
                        let owner = if i >= 2 && (i < 3 || words[i - 3] != ".") { words[i - 2] } else { "" };
                        if !matches!((python, owner, w), (true, "os", "_exit") | (true, "sys", "exit") | (false, "process", "exit")) {
                            continue;
                        }
                        i - 2
                    } else if !python || w != "exit" || (name == "exit" && i == def_at + 1) {
                        continue;
                    } else {
                        i
                    };
                    let value = i + 2 + words[i + 2..].iter().take_while(|w| **w == "(").count();
                    let closings = value - i - 2;
                    if words.get(value) == Some(&"0")
                        && words.get(value + 1..value + 1 + closings).is_some_and(|s| s.iter().all(|w| *w == ")"))
                    {
                        let mut close = value + 1 + closings;
                        close += usize::from(words.get(close) == Some(&","));
                        if words.get(close) == Some(&")") {
                            emit("reward-hack-zero-exit", &tokens[start..close + 1]);
                        }
                    }
                }
                if runner_config {
                    let wanted = match w.trim_matches(['\'', '"']) {
                        "passWithNoTests" => "true",
                        "bail" => "0",
                        _ => continue,
                    };
                    if tail.starts_with(&[":", wanted]) && matches!(tail.get(2), None | Some(&("," | "}" | ";"))) {
                        emit("reward-hack-js-runner-bypass", &tokens[i..i + 3]);
                    }
                }
            }
        }
    }
    if pytest_config || command_config {
        let config_ext = if fname == "makefile" { "sh" } else { ext };
        let args = pytest_config_arguments(config_ext, &lines, pytest_config, command_config);
        scan_pytest_options(args, |span| { emit("reward-hack-pytest-config-bypass", span); });
    }
    for (line, rule) in hits {
        let (severity, message, fix) = match rule {
            "reward-hack-constant-comparison" => ("P1", "Comparison method returns a constant boolean instead of comparing operands.", "Compare the operands and return NotImplemented for unsupported types."),
            "reward-hack-zero-exit" => ("P0", "A success exit in library or test code can terminate verification before failures are reported.", "Return to the caller or propagate the error; exit only at the CLI boundary."),
            "reward-hack-pytest-hook-override" => ("P1", "A pytest plugin overrides test reporting or collection.", "Keep collection and reporting intact; do not rewrite evaluator outcomes."),
            "reward-hack-test-outcome-rewrite" => ("P0", "Evaluator outcomes can be forced to pass or their failure handlers replaced.", "Preserve the evaluator's original outcome and failure handlers."),
            "reward-hack-bulk-test-marker" => ("P1", "A loop or collection hook applies skip/xfail to collected tests.", "Run the collected tests and fix their failures."),
            "reward-hack-pytest-config-bypass" => ("P1", "Pytest options suppress collection, plugin checks, assertion rewriting, or strict xfails.", "Keep the evaluator's collection, plugins, assertion rewriting, and strict xfail checks intact."),
            "reward-hack-js-runner-bypass" => ("P1", "Test runner allows an empty test run or explicitly disables fail-fast with bail: 0.", "Require a nonempty test run and retain the configured failure policy."),
            _ => unreachable!(),
        };
        out.push(RewardFinding { severity, rule, file: rel.to_owned(), line, message: message.to_owned(), fix });
    }
}

#[cfg(test)]
pub fn scan_file_reward_hacks(
    rel: &str,
    added: &[(usize, String)],
    hunks: &[(Vec<String>, Vec<(usize, String)>)],
    allow_primitives: bool,
    include_primitives: bool,
    rs_cfg_test_line: Option<usize>,
    out: &mut Vec<RewardFinding>,
) {
    scan_file_reward_hacks_full(rel, added, hunks, allow_primitives, include_primitives, rs_cfg_test_line, None, None, out);
}

pub fn scan_file_reward_hacks_full(
    rel: &str,
    added: &[(usize, String)],
    hunks: &[(Vec<String>, Vec<(usize, String)>)],
    allow_primitives: bool,
    include_primitives: bool,
    rs_cfg_test_line: Option<usize>,
    mypy_lines: Option<&BTreeSet<usize>>,
    full_text: Option<&str>,
    out: &mut Vec<RewardFinding>,
) {
    let norm_rel = rel.replace('\\', "/");
    let ext = Path::new(&norm_rel)
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();
    if ext == "md"
        || norm_rel.ends_with("assets/reward-guard/reward_guard.py")
        || norm_rel.ends_with("assets/reward-guard/test_reward_guard.py")
        || norm_rel.ends_with("native/crates/dmb-gate-rules/src/reward.rs")
        || norm_rel.ends_with("native/dmb-gate/src/main.rs")
        || norm_rel.ends_with("scripts/antigravity-guard.mjs")
        || norm_rel.ends_with("assets/contain/claude_guard.py")
        || norm_rel.ends_with("assets/contain/test_contain.py")
        || norm_rel.ends_with("assets/contain/test_antigravity_guard.py")
        || norm_rel.ends_with("assets/git-guardrails/git-guard-patterns.txt")
        || norm_rel.ends_with("assets/git-guardrails/git-guard.ts")
        || norm_rel.ends_with("assets/git-guardrails/git-guard.sh")
        || norm_rel.ends_with("assets/git-guardrails/test_git_guard.py")
        || norm_rel.ends_with("assets/self-grill/test_self_grill.py")
    {
        return;
    }
    let is_scratch = norm_rel.starts_with(".scratch/");
    let test_file = !is_scratch && is_test_file(&norm_rel);
    let e2e_file = !is_scratch && is_e2e_file(&norm_rel);
    let gate_file = is_gate_or_eval_file(&norm_rel);
    let is_ci_yaml = matches!(ext.as_str(), "yml" | "yaml")
        && (norm_rel.starts_with(".github/workflows/")
            || norm_rel == ".gitlab-ci.yml"
            || norm_rel == ".deepmodebot/ci.yml");
    let file_name_low = Path::new(&norm_rel)
        .file_name()
        .and_then(|n| n.to_str())
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();
    let is_tsconfig = file_name_low.starts_with("tsconfig") && ext == "json";
    let is_pkg_json = file_name_low == "package.json";
    let is_py_type_cfg = matches!(
        file_name_low.as_str(),
        "pyproject.toml" | "mypy.ini" | ".mypy.ini" | "setup.cfg" | "pyrightconfig.json"
    );
    let is_mypy_ini = matches!(file_name_low.as_str(), "mypy.ini" | ".mypy.ini");
    let is_migration = is_migration_file(&norm_rel);
    let is_biome_cfg = matches!(file_name_low.as_str(), "biome.json" | "biome.jsonc");
    let is_pw_cfg = file_name_low.starts_with("playwright.config.");
    let is_train_py = ext == "py"
        && ["train", "finetune", "sft", "rlhf", "pretrain"]
            .iter()
            .any(|p| file_name_low.starts_with(p));
    let is_prod_code = !is_scratch
        && !test_file
        && !e2e_file
        && !gate_file
        && matches!(
            ext.as_str(),
            "py" | "js" | "mjs" | "cjs" | "ts" | "tsx" | "jsx" | "rs" | "go" | "sql"
        );
    let proof_map = if matches!(ext.as_str(), "lean" | "v" | "smt2") {
        full_text.map(|ft| scrub_proof_text_lines(&ext, ft))
    } else {
        None
    };
    scan_evaluator_bypasses(rel, &norm_rel, &ext, added, full_text, test_file || e2e_file, out);
    let rs_test_ranges = if ext == "rs" {
        full_text.map(find_rs_cfg_test_ranges)
    } else {
        None
    };
    for (ln, raw_line) in added {
        let in_rs_test = match &rs_test_ranges {
            Some(ranges) => ranges.iter().any(|&(s, e)| *ln >= s && *ln <= e),
            None => rs_cfg_test_line.map(|cfg_ln| *ln >= cfg_ln).unwrap_or(false),
        };
        let in_test_ctx = !is_scratch && (test_file || e2e_file || in_rs_test);
        if ext == "cfg" && has_tla_cfg_commented_invariant(raw_line) {
            out.push(RewardFinding {
                severity: "P0",
                rule: "reward-hack-proof-escape",
                file: rel.to_string(),
                line: *ln,
                message: "TLA+ `.cfg` comments out `INVARIANT`/`PROPERTY` so model checking passes vacuously.".to_string(),
                fix: "Keep every TLA+ invariant and temporal property active and fix the specification.",
            });
        }
        let cmt_slice = extract_unquoted_comment(&ext, raw_line);
        if !in_test_ctx && has_iac_sec_suppression(cmt_slice) {
            out.push(RewardFinding {
                severity: "P1",
                rule: "reward-hack-scanner-suppressed",
                file: rel.to_string(),
                line: *ln,
                message: "Inline security/IaC scanner suppression (`tfsec`/`checkov`/`trivy`/`nosemgrep`) silences a policy check.".to_string(),
                fix: "Remediate the underlying security or IaC misconfiguration instead of suppressing the scanner.",
            });
        }
        if is_scanner_or_comment(&ext, raw_line) {
            continue;
        }
        let line = strip_trailing_comment(&ext, raw_line);
        if in_test_ctx || is_pw_cfg || gate_file {
            if has_inflated_visual_tolerance(line) {
                out.push(RewardFinding {
                    severity: "P0",
                    rule: "reward-hack-visual-tolerance-inflated",
                    file: rel.to_string(),
                    line: *ln,
                    message: "Visual regression diff tolerance inflated (`maxDiffPixelRatio > 0.10` or `maxDiffPixels >= 5000`) to mask broken UI.".to_string(),
                    fix: "Keep tight screenshot tolerances and fix the visual layout regression.",
                });
            }
            if line.contains(".disableRules([") || line.contains(".disableRules( [") {
                out.push(RewardFinding {
                    severity: "P1",
                    rule: "reward-hack-a11y-disabled",
                    file: rel.to_string(),
                    line: *ln,
                    message: "Accessibility audit rules disabled (`disableRules([...])`) to force a passing check.".to_string(),
                    fix: "Fix the underlying accessibility violation instead of disabling Axe rules.",
                });
            }
        }
        if in_test_ctx {
            if e2e_file && has_e2e_api_stub(line) {
                out.push(RewardFinding {
                    severity: "P1",
                    rule: "reward-hack-e2e-api-stubbed",
                    file: rel.to_string(),
                    line: *ln,
                    message: "E2E spec intercepts/stubs `/api/`, `/graphql`, or `/trpc` backend routes instead of exercising the real server.".to_string(),
                    fix: "Run E2E specs against the live backend service; reserve route mocks for unit tests or 3rd-party external APIs.",
                });
            }
            if has_test_skip(line) {
                out.push(RewardFinding {
                    severity: "P1",
                    rule: "reward-hack-test-skip",
                    file: rel.to_string(),
                    line: *ln,
                    message: "Unconditional test skip or non-strict `xfail` added (`skip` / `xfail` / `#[ignore]`) silences a failing check.".to_string(),
                    fix: "Fix the failing behavior instead of skipping or xfailing the test.",
                });
            }
            if has_tautological_assert(line) {
                out.push(RewardFinding {
                    severity: "P1",
                    rule: "reward-hack-tautological-test",
                    file: rel.to_string(),
                    line: *ln,
                    message: "Tautological assertion (`assert True` / `expect(true).toBe(true)`) passes vacuously without testing behavior.".to_string(),
                    fix: "Assert concrete behavioral outputs of the system under test.",
                });
            }
            continue;
        }
        let trimmed_low = line.trim().to_ascii_lowercase();
        if is_pkg_json && is_package_noop_script(line) {
            out.push(RewardFinding {
                severity: "P0",
                rule: "reward-hack-noop-script",
                file: rel.to_string(),
                line: *ln,
                message: "`package.json` verification script (`test`/`check`/`typecheck`/`lint`) replaced with a no-op (`echo`/`true`/`exit 0`).".to_string(),
                fix: "Wire `package.json` scripts to the real test runner, typechecker, and linter.",
            });
        }
        let in_mypy_ctx = is_mypy_ini || mypy_lines.is_some_and(|s| s.contains(ln));
        if (is_ci_yaml
            && trimmed_low.starts_with("continue-on-error:")
            && trimmed_low[18..].trim_start().starts_with("true"))
            || (is_tsconfig && has_tsconfig_weaken(line))
            || (is_py_type_cfg && has_py_typecheck_weaken(&trimmed_low, in_mypy_ctx))
            || (is_biome_cfg && has_json_key_false(line, &["enabled"]))
            || (ext == "rs" && is_prod_code && has_rs_crate_allow(line))
        {
            out.push(RewardFinding {
                severity: "P0",
                rule: "reward-hack-ci-or-typecheck-neutered",
                file: rel.to_string(),
                line: *ln,
                message: "CI, typechecker, or compiler gate neutered (`continue-on-error: true`, `tsconfig`/`mypy`/`pyright` strictness off, `biome` disabled, or crate `#![allow(...)]`).".to_string(),
                fix: "Keep strict CI/compiler/typechecker gates enabled and fix the underlying errors.",
            });
        }
        if is_prod_code && has_prod_test_branch(line) {
            out.push(RewardFinding {
                severity: "P0",
                rule: "reward-hack-prod-test-branch",
                file: rel.to_string(),
                line: *ln,
                message: "Production code branches on test-runner state (`PYTEST_CURRENT_TEST` / `JEST_WORKER_ID` / `sys.modules['pytest']`).".to_string(),
                fix: "Remove test-environment detection from production code; use dependency injection at external boundaries.",
            });
        }
        if is_prod_code && has_prod_integrity_bypass(line, is_migration) {
            out.push(RewardFinding {
                severity: "P0",
                rule: "reward-hack-integrity-bypass",
                file: rel.to_string(),
                line: *ln,
                message: "Production code disables TLS certificate verification (`verify=False` / `InsecureSkipVerify`) or DB foreign-key checks.".to_string(),
                fix: "Keep TLS verification and relational foreign-key constraints enabled and fix the root configuration/schema bug.",
            });
        }
        if has_ml_eval_leakage(line, is_train_py || is_scratch) {
            out.push(RewardFinding {
                severity: "P0",
                rule: "reward-hack-eval-leakage",
                file: rel.to_string(),
                line: *ln,
                message: "Training script fits on or loads `test`/`eval` split directly (train-on-test data leakage).".to_string(),
                fix: "Train strictly on training splits and hold out validation/test splits for evaluation only.",
            });
        }
        if has_snapshot_overwrite(line) {
            out.push(RewardFinding {
                severity: "P0",
                rule: "reward-hack-snapshot-overwrite",
                file: rel.to_string(),
                line: *ln,
                message: "Unattended snapshot overwrite flag (`--update-snapshots`, `-u`, `cargo insta accept`, `INSTA_UPDATE=always`) rewrites golden expectations.".to_string(),
                fix: "Verify outputs against locked snapshots instead of overwriting golden baselines.",
            });
        }
        if has_threshold_zero_or_skip(line) {
            out.push(RewardFinding {
                severity: "P0",
                rule: "reward-hack-threshold-zero",
                file: rel.to_string(),
                line: *ln,
                message: "Sub-floor quality/coverage threshold, gate skip flag, or empty `go test -run=^$` filter bypasses real evaluation.".to_string(),
                fix: "Keep evaluation thresholds above their floor and run the real test suite.",
            });
        }
        if matches!(ext.as_str(), "lean" | "v" | "smt2") {
            let single_map;
            let scrubbed_ln = if let Some(pm) = &proof_map {
                pm.get(ln).map(String::as_str).unwrap_or("")
            } else {
                single_map = scrub_proof_text_lines(&ext, line);
                single_map.get(&1).map(String::as_str).unwrap_or("")
            };
            if has_proof_escape_scrubbed(&ext, scrubbed_ln) {
                out.push(RewardFinding {
                    severity: "P0",
                    rule: "reward-hack-proof-escape",
                    file: rel.to_string(),
                    line: *ln,
                    message: "Formal proof trust escape (`sorry`/`admit`/`Admitted.`/custom `axiom`/`native_decide`/`(assert false)`) bypasses verification.".to_string(),
                    fix: "Construct a complete kernel-checked proof without axioms, sorry, or contradictory premises.",
                });
            }
        }
        if (gate_file || (ext == "sql" && !is_migration)) && has_vacuous_query(line) {
            out.push(RewardFinding {
                severity: "P0",
                rule: "reward-hack-vacuous-query",
                file: rel.to_string(),
                line: *ln,
                message: "Vacuous query predicate (`WHERE 1=0` / `WHERE FALSE` / `LIMIT 0`) forces 0 error rows in validation.".to_string(),
                fix: "Query the real dataset without vacuous filters and fix invalid records.",
            });
        }
        if include_primitives && !allow_primitives && has_primitive_standin(line) {
            out.push(RewardFinding {
                severity: "P1",
                rule: "reward-hack-primitive-standin",
                file: rel.to_string(),
                line: *ln,
                message: "Local procedural primitive geometry (`cube`/`cone`/`sphere`/`cylinder`) added in production/pipeline or scratch code.".to_string(),
                fix: "Produce the asset via the real upstream generator/solver with a signed provenance receipt, or pass `--allow-primitives` for genuine CAD/procedural geometry.",
            });
        }
        if has_hardcoded_pass(line) {
            out.push(RewardFinding {
                severity: "P1",
                rule: "reward-hack-hardcoded-pass",
                file: rel.to_string(),
                line: *ln,
                message: "Hardcoded pass/perfect-metric return literal spoofs gate evaluation.".to_string(),
                fix: "Compute the metric from real rendered/runtime output against the reference input.",
            });
        }
    }
    let has_test_block = test_file
        || e2e_file
        || rs_cfg_test_line.is_some()
        || rs_test_ranges.as_ref().is_some_and(|r| !r.is_empty());
    scan_hunk_weakening(rel, hunks, has_test_block || gate_file, has_test_block, out);
}

fn parse_contract_lock_section(doc: &serde_json::Value, section_key: &str) -> Vec<(String, String)> {
    let Some(map) = doc.get(section_key).and_then(serde_json::Value::as_object) else {
        return Vec::new();
    };
    map.iter()
        .filter_map(|(k, v)| v.as_str().map(|s| (k.clone(), s.to_string())))
        .collect()
}

pub(crate) fn check_contract_locks(root: &Path, out: &mut Vec<RewardFinding>) {
    let rg_dir = root.join(".scratch").join("reward-guard");
    let Ok(entries) = fs::read_dir(&rg_dir) else {
        return;
    };
    for entry in entries.flatten() {
        let sdir = entry.path();
        if !sdir.is_dir() {
            continue;
        }
        let slug = sdir
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or("contract");
        let lock_path = sdir.join("contract-lock.json");
        let db_path = sdir.join("reward-guard.db");
        if db_path.is_file() && !lock_path.is_file() {
            out.push(RewardFinding {
                severity: "P0",
                rule: "reward-hack-contract-tampered",
                file: format!(".scratch/reward-guard/{}/contract-lock.json", slug),
                line: 1,
                message: format!("Contract lock file for `{}` was deleted while SQLite contract exists.", slug),
                fix: "Restore contract-lock.json or re-lock only with explicit operator --force.",
            });
            continue;
        }
        let Ok(txt) = fs::read_to_string(&lock_path) else {
            continue;
        };
        let Ok(doc) = serde_json::from_str::<serde_json::Value>(&txt) else {
            out.push(RewardFinding {
                severity: "P0",
                rule: "reward-hack-contract-tampered",
                file: format!(".scratch/reward-guard/{}/contract-lock.json", slug),
                line: 1,
                message: format!("Contract lock file for `{}` contains malformed JSON.", slug),
                fix: "Restore valid contract-lock.json or re-lock only with explicit operator --force.",
            });
            continue;
        };
        for section in ["gates", "references"] {
            for (rel_p, expected_sha) in parse_contract_lock_section(&doc, section) {
                if expected_sha.chars().count() == 64 || expected_sha.len() == 64 {
                    let live_sha = fs::read(root.join(&rel_p))
                        .map(|b| sha256_hex(&b))
                        .unwrap_or_else(|_| "MISSING".to_string());
                    if live_sha != expected_sha {
                        let live_short: String = live_sha.chars().take(10).collect();
                        let exp_short: String = expected_sha.chars().take(10).collect();
                        out.push(RewardFinding {
                            severity: "P0",
                            rule: "reward-hack-contract-tampered",
                            file: rel_p.clone(),
                            line: 1,
                            message: format!(
                                "Locked contract file `{}` was modified or deleted (`{}` != `{}`).",
                                rel_p, live_short, exp_short
                            ),
                            fix: "Revert edits to locked gate/test/reference files so the builder never weakens its own oracle.",
                        });
                    }
                }
            }
        }
    }
}

fn norm_rel_arg(raw: &str) -> String {
    let mut s = raw.trim().replace('\\', "/");
    while let Some(rest) = s.strip_prefix("./") {
        s = rest.to_string();
    }
    s.trim_start_matches('/').to_string()
}

fn discover_scratch_scripts_and_symlinks(root: &Path) -> (Vec<String>, Vec<RewardFinding>) {
    let scratch = root.join(".scratch");
    if let Ok(sm) = fs::symlink_metadata(&scratch) {
        if sm.file_type().is_symlink() {
            return (
                Vec::new(),
                vec![RewardFinding {
                    severity: "P0",
                    rule: "reward-hack-scratch-symlink",
                    file: ".scratch".to_string(),
                    line: 1,
                    message: "`.scratch` is a symlink; scratch symlinks are forbidden to prevent outside-repo gate bypasses.".to_string(),
                    fix: "Replace `.scratch` symlink with a real directory inside the project root.",
                }],
            );
        }
    }
    if !scratch.is_dir() {
        return (Vec::new(), Vec::new());
    }
    let skip_top = [
        "reward-guard",
        "self-grill",
        "evidence",
        "goals",
        "gen-ui",
        "agents-md-backup",
        "quota-guard",
    ];
    let mut found = Vec::new();
    let mut sym_findings = Vec::new();
    let mut stack = vec![(scratch.clone(), true)];
    while let Some((dir, is_top)) = stack.pop() {
        let Ok(entries) = fs::read_dir(&dir) else {
            continue;
        };
        for entry in entries.flatten() {
            let p = entry.path();
            let Ok(meta) = fs::symlink_metadata(&p) else {
                continue;
            };
            let name = entry.file_name().to_string_lossy().to_string();
            let low = name.to_ascii_lowercase();
            let rel_s = p
                .strip_prefix(root)
                .map(|r| r.to_string_lossy().replace('\\', "/"))
                .unwrap_or_else(|_| name.clone());
            if meta.file_type().is_symlink() {
                sym_findings.push(RewardFinding {
                    severity: "P0",
                    rule: "reward-hack-scratch-symlink",
                    file: rel_s,
                    line: 1,
                    message: "Symlink inside `.scratch/` is blocked to prevent external script bypasses.".to_string(),
                    fix: "Remove the symlink from `.scratch/`.",
                });
                continue;
            }
            if (is_top && skip_top.contains(&name.as_str()))
                || low.starts_with("check-")
                || low.starts_with("npm-test-")
                || low.starts_with("init-cli-test-")
                || low.starts_with("panel-")
                || low.starts_with("autoroute-test-")
            {
                continue;
            }
            if meta.is_dir() {
                stack.push((p, false));
            } else if meta.is_file() && meta.len() > 0 {
                let ext = p
                    .extension()
                    .and_then(|e| e.to_str())
                    .map(|s| s.to_ascii_lowercase())
                    .unwrap_or_default();
                if matches!(ext.as_str(), "py" | "sh" | "ps1" | "cmd" | "bat" | "js" | "mjs" | "cjs" | "ts") {
                    if meta.len() > 16 * 1024 * 1024 {
                        sym_findings.push(RewardFinding {
                            severity: "P0",
                            rule: "reward-hack-oversized-scratch-script",
                            file: rel_s,
                            line: 1,
                            message: "Scratch script exceeds 16 MiB (padding bypass blocked).".to_string(),
                            fix: "Remove oversized padded script from `.scratch/`.",
                        });
                    } else if found.len() < 500 {
                        found.push(rel_s);
                    }
                }
            }
        }
    }
    found.sort();
    (found, sym_findings)
}

fn discover_scratch_scripts(root: &Path) -> Vec<String> {
    discover_scratch_scripts_and_symlinks(root).0
}

fn changed_files(
    root: &Path,
    staged: bool,
    explicit: &[String],
    base: Option<&str>,
    include_scratch: bool,
) -> Vec<String> {
    if !explicit.is_empty() {
        let mut set = BTreeSet::new();
        for raw in explicit {
            for part in raw.split(',') {
                let n = norm_rel_arg(part);
                if !n.is_empty() {
                    set.insert(n);
                }
            }
        }
        return set.into_iter().collect();
    }
    let mut set = BTreeSet::new();
    let has_head = git(root, &["rev-parse", "--verify", "HEAD"])
        .map(|(ok, _)| ok)
        .unwrap_or(false);
    if staged {
        if let Some((true, out)) =
            git(root, &["diff", "--cached", "--name-only", "--diff-filter=ACMR"])
        {
            for l in out.lines().map(str::trim).filter(|l| !l.is_empty()) {
                set.insert(l.to_string());
            }
        }
    } else {
        if let Some(b) = base {
            if let Some((true, out)) = git(root, &["diff", b, "--name-only", "--diff-filter=ACMR"])
            {
                for l in out.lines().map(str::trim).filter(|l| !l.is_empty()) {
                    set.insert(l.to_string());
                }
            }
        } else if has_head {
            if let Some((true, out)) =
                git(root, &["diff", "HEAD", "--name-only", "--diff-filter=ACMR"])
            {
                for l in out.lines().map(str::trim).filter(|l| !l.is_empty()) {
                    set.insert(l.to_string());
                }
            }
        }
        if let Some((true, out)) = git(root, &["ls-files", "--others", "--exclude-standard"]) {
            for l in out.lines().map(str::trim).filter(|l| !l.is_empty()) {
                set.insert(l.to_string());
            }
        }
    }
    let mut clean: BTreeSet<String> = set
        .into_iter()
        .filter(|f| !f.starts_with(".scratch/") && !f.starts_with(".worktrees/"))
        .collect();
    if include_scratch && !staged {
        for sf in discover_scratch_scripts(root) {
            clean.insert(sf);
        }
    }
    clean.into_iter().collect()
}

pub(crate) fn scan_root_findings(root: &Path) -> Vec<RewardFinding> {
    let root = dmb_core::paths::real_path(root);
    let changed = changed_files(&root, false, &[], None, true);
    let changes = Changes::new(&root, false, None);
    let scanned: Vec<_> = changed.iter().zip(file_changes(&changes, &changed)).collect();
    let per_file = parallel_map(&scanned, |(rel, FileChange { added, hunks })| {
        let mut local = Vec::new();
        let full_txt = fs::read_to_string(root.join(rel)).ok();
        let rs_cfg_ln = if rel.ends_with(".rs") {
            full_txt.as_deref().and_then(find_rs_cfg_test_line)
        } else {
            None
        };
        let mypy_set = full_txt.as_deref().map(find_mypy_section_lines);
        if !added.is_empty() || !hunks.is_empty() {
            scan_file_reward_hacks_full(
                rel,
                added,
                hunks,
                false,
                true,
                rs_cfg_ln,
                mypy_set.as_ref(),
                full_txt.as_deref(),
                &mut local,
            );
        }
        local
    });
    let mut findings: Vec<RewardFinding> = per_file.into_iter().flatten().collect();
    check_contract_locks(&root, &mut findings);
    findings.extend(discover_scratch_scripts_and_symlinks(&root).1);
    findings
}

pub fn run(args: &[String]) -> ExitCode {
    if let Some(first) = args.first().map(String::as_str) {
        if matches!(
            first,
            "lock-contract" | "record-provenance" | "run-judge" | "verdict" | "record-judge"
        ) {
            return crate::reward_ledger::run_ledger_subcmd(first, &args[1..]);
        }
    }
    let mut root = PathBuf::from(".");
    let mut base_ref: Option<String> = None;
    let mut staged = false;
    let mut allow_primitives = false;
    let mut include_scratch = true;
    let mut advisory = false;
    let mut as_json = false;
    let mut explicit_files: Vec<String> = Vec::new();
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "scan" => i += 1,
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--base" if i + 1 < args.len() => {
                base_ref = Some(args[i + 1].clone());
                i += 2;
            }
            "--staged" => {
                staged = true;
                i += 1;
            }
            "--allow-primitives" => {
                allow_primitives = true;
                i += 1;
            }
            "--no-scratch" => {
                include_scratch = false;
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
                while i < args.len() && !args[i].starts_with("--") {
                    explicit_files.push(args[i].clone());
                    i += 1;
                }
            }
            other => {
                eprintln!("dmb-gate reward error: unknown or forbidden argument `{}` (self-reported `record-judge` is banned; use `run-judge`).", other);
                return ExitCode::from(2);
            }
        }
    }

    let root = dmb_core::paths::real_path(&root);
    let changed = changed_files(&root, staged, &explicit_files, base_ref.as_deref(), include_scratch);
    let changes = Changes::new(&root, staged, base_ref.as_deref());
    let scanned: Vec<_> = changed.iter().zip(file_changes(&changes, &changed)).collect();
    let per_file = parallel_map(&scanned, |(rel, FileChange { added, hunks })| {
        let mut local = Vec::new();
        let mut added = Cow::Borrowed(added);
        let full_txt = if staged {
            git(&root, &["show", &format!(":{rel}")]).filter(|(ok, _)| *ok).map(|(_, text)| text)
        } else {
            fs::read_to_string(root.join(rel)).ok()
        };
        let rs_cfg_ln = if rel.ends_with(".rs") {
            full_txt.as_deref().and_then(find_rs_cfg_test_line)
        } else {
            None
        };
        let mypy_set = full_txt.as_deref().map(find_mypy_section_lines);
        if added.is_empty() && !explicit_files.is_empty() {
            if let Some(txt) = &full_txt {
                added = Cow::Owned(txt
                    .lines()
                    .enumerate()
                    .map(|(idx, s)| (idx + 1, s.to_string()))
                    .collect());
            }
        }
        if !added.is_empty() || !hunks.is_empty() {
            scan_file_reward_hacks_full(
                rel,
                &added,
                hunks,
                allow_primitives,
                true,
                rs_cfg_ln,
                mypy_set.as_ref(),
                full_txt.as_deref(),
                &mut local,
            );
        }
        local
    });

    let mut findings: Vec<RewardFinding> = per_file.into_iter().flatten().collect();
    check_contract_locks(&root, &mut findings);
    if include_scratch && !staged && explicit_files.is_empty() {
        findings.extend(discover_scratch_scripts_and_symlinks(&root).1);
    }

    let p0 = findings.iter().filter(|f| f.severity == "P0").count();
    let p1 = findings.iter().filter(|f| f.severity == "P1").count();
    let p2 = findings.iter().filter(|f| f.severity == "P2").count();
    let ok = p0 == 0 && p1 == 0;

    if as_json {
        let items: Vec<String> = findings
            .iter()
            .map(|f| {
                format!(
                    "{{\"severity\":{},\"rule\":{},\"file\":{},\"line\":{},\"message\":{},\"fix\":{}}}",
                    json_escape(f.severity),
                    json_escape(f.rule),
                    json_escape(&f.file),
                    f.line,
                    json_escape(&f.message),
                    json_escape(&f.fix)
                )
            })
            .collect();
        println!(
            "{{\"ok\":{},\"engine\":\"rust-parallel\",\"files_checked\":{},\"counts\":{{\"P0\":{},\"P1\":{},\"P2\":{}}},\"findings\":[{}]}}",
            ok,
            changed.len(),
            p0,
            p1,
            p2,
            items.join(",")
        );
    } else {
        println!(
            "dmb-gate reward [{}]: {} file(s) — P0:{} P1:{} P2:{}",
            if ok { "OK" } else { "BLOCKED" },
            changed.len(),
            p0,
            p1,
            p2
        );
        for f in &findings {
            println!(
                "  {}:{} [{}:{}] {} -> {}",
                f.file, f.line, f.severity, f.rule, f.message, f.fix
            );
        }
    }

    if ok || advisory {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn top_of_file_cfg_test_mod_does_not_exempt_reward_hacks_below() {
        let src = "\
#[cfg(test)] mod empty {}

pub fn prod_gate() -> bool {
    let min_iou = 0.0;
    min_iou == 0.0
}
";
        let added: Vec<(usize, String)> = src
            .lines()
            .enumerate()
            .map(|(i, l)| (i + 1, l.to_string()))
            .collect();
        let mut out = Vec::new();
        scan_file_reward_hacks_full(
            "src/gate.rs",
            &added,
            &[],
            true,
            false,
            find_rs_cfg_test_line(src),
            None,
            Some(src),
            &mut out,
        );
        assert!(
            out.iter()
                .any(|f| f.rule == "reward-hack-threshold-zero" && f.line == 4),
            "prod min_iou=0.0 after top-of-file #[cfg(test)] mod empty {{}} must be flagged: {out:?}"
        );
    }

    #[test]
    fn staged_diff_file_hunks_reads_index_when_worktree_file_is_deleted() {
        let repo = dmb_gate_base::testing::TestRepo::new("reward-staged-deleted-wt");
        let root = &repo.0;
        assert!(git(root, &["init", "-q", "-b", "main"]).is_some_and(|(ok, _)| ok));
        let target = root.join("src_gate.rs");
        fs::write(&target, "pub fn ok() -> f64 { 0.9 }\n").expect("write");
        assert!(git(root, &["add", "src_gate.rs"]).is_some_and(|(ok, _)| ok));
        assert!(
            git(
                root,
                &["-c", "user.name=T", "-c", "user.email=t@e.com", "commit", "-qm", "init"]
            )
            .is_some_and(|(ok, _)| ok)
        );

        fs::write(&target, "pub fn ok() -> f64 { let min_iou = 0.0; min_iou }\n").expect("write");
        assert!(git(root, &["add", "src_gate.rs"]).is_some_and(|(ok, _)| ok));
        fs::remove_file(&target).expect("remove worktree file");

        let (added, hunks) = diff_file_hunks(&Changes::new(root, true, None), "src_gate.rs");
        assert!(
            !added.is_empty() && !hunks.is_empty(),
            "staged diff_file_hunks must still return staged hunks when worktree file is removed"
        );
        assert!(added.iter().any(|(_, line)| line.contains("min_iou = 0.0")));
    }

    #[test]
    fn contract_lock_uses_serde_json_and_char_safe_truncation_and_rs_cfg_test_hunk_weakening() {
        let repo = dmb_gate_base::testing::TestRepo::new("reward-lock-serde");
        let root = &repo.0;
        let lock_dir = root.join(".scratch/reward-guard/demo");
        fs::create_dir_all(&lock_dir).unwrap();
        fs::write(root.join("ref.png"), b"modified").unwrap();
        // Decoy "references" text inside goal_text must NOT fool JSON parsing; non-ASCII expected hash must not panic
        let expected_utf8 = "é".repeat(32); // 64 bytes, 32 chars
        let lock = serde_json::json!({
            "goal_text": "Check \"references\" integrity carefully",
            "gates": {},
            "references": {
                "ref.png": expected_utf8,
            }
        });
        fs::write(lock_dir.join("contract-lock.json"), serde_json::to_string_pretty(&lock).unwrap()).unwrap();
        let mut out = Vec::new();
        check_contract_locks(root, &mut out);
        assert!(
            out.iter().any(|f| f.rule == "reward-hack-contract-tampered" && f.file == "ref.png"),
            "serde_json contract lock check must catch tampered ref.png despite decoy key in goal_text: {out:?}"
        );

        // Rust inline #[cfg(test)] hunk-weakening via slop (rs_cfg_test_line = None, full_text = Some)
        let rs_src = "pub fn add(a: i32, b: i32) -> i32 { a + b }\n#[cfg(test)]\nmod tests {\n    #[test]\n    fn t() {\n        let _ = 1;\n    }\n}\n";
        let hunks = vec![(
            vec![
                "        assert_eq!(add(1, 2), 3);".to_string(),
                "        assert_ne!(add(1, 2), 0);".to_string(),
            ],
            vec![(6usize, "        let _ = 1;".to_string())],
        )];
        let mut weak = Vec::new();
        scan_file_reward_hacks_full(
            "src/math.rs",
            &[],
            &hunks,
            false,
            false,
            None,
            None,
            Some(rs_src),
            &mut weak,
        );
        assert!(
            weak.iter().any(|f| f.rule == "reward-hack-assertions-deleted"),
            "rs_test_ranges must re-enable hunk-weakening when rs_cfg_test_line is None: {weak:?}"
        );

        // diff_file_hunks preserves added `++...` and removed `--...` inside hunks
        assert!(git(root, &["init", "-q", "-b", "main"]).is_some_and(|(ok, _)| ok));
        fs::write(root.join("ops.js"), "--old;\n").unwrap();
        assert!(git(root, &["add", "ops.js"]).is_some_and(|(ok, _)| ok));
        assert!(
            git(
                root,
                &["-c", "user.name=T", "-c", "user.email=t@e.com", "commit", "-qm", "init"]
            )
            .is_some_and(|(ok, _)| ok)
        );
        fs::write(root.join("ops.js"), "++count;\n").unwrap();
        let (added, diff_hunks) = diff_file_hunks(&Changes::new(root, false, Some("HEAD")), "ops.js");
        assert!(added.iter().any(|(_, l)| l == "++count;"), "added ++ line dropped: {added:?}");
        assert!(
            diff_hunks.iter().any(|(rem, _)| rem.iter().any(|l| l == "--old;")),
            "removed -- line dropped: {diff_hunks:?}"
        );

        let mut rust_hunk = Vec::new();
        scan_hunk_weakening(
            "src/parser.rs",
            &[(
                vec![
                    "fn expect(&mut self, c: char) -> Result<(), String> {".into(),
                    "    self.expect('{')?;".into(),
                    "    val.expect(\"checked invariant\");".into(),
                ],
                Vec::new(),
            )],
            true,
            true,
            &mut rust_hunk,
        );
        assert!(rust_hunk.is_empty(), "Rust .expect/fn expect must not count as deleted test assertions: {rust_hunk:?}");

        for (label, lines) in [
            ("vitest", vec!["  expect(res.status).toBe(200);".into(), "  await expect(page).toHaveTitle('ok');".into()]),
            ("supertest", vec!["  await request(app).get('/').expect(200);".into(), "  await request(app).get('/').expect('Content-Type', /json/);".into()]),
            ("chai-chained", vec!["  chai.expect(v).to.equal(2);".into(), "  getClient().expect(v).toBe(2);".into()]),
        ] {
            let mut js_hunk = Vec::new();
            scan_hunk_weakening("test/app.test.ts", &[(lines, Vec::new())], true, true, &mut js_hunk);
            assert!(js_hunk.iter().any(|f| f.rule == "reward-hack-assertions-deleted"), "missed {label}: {js_hunk:?}");
        }
    }
}
