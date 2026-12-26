use dmb_gate_rules::guardrails::strip_py_comments_and_strings;
use dmb_gate_base::util::{normalize_rel, parallel_map, SKIP_DIRS};
use regex::Regex;
use serde::Serialize;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

const FIRST_PARTY_ACTION_OWNERS: &[&str] = &["actions", "github"];
const WRANGLER_CONFIG_NAMES: &[&str] = &["wrangler.toml", "wrangler.json", "wrangler.jsonc"];
const CODE_EXTS: &[&str] = &[
    "py", "js", "ts", "mjs", "cjs", "jsx", "tsx", "svelte", "vue", "go", "rs",
];

#[derive(Clone, Debug, Serialize, PartialEq, Eq)]
pub struct SecFinding {
    pub file: String,
    pub line: usize,
    pub severity: &'static str,
    pub rule: &'static str,
    pub cwe: &'static str,
    pub message: String,
}

#[derive(Clone, Debug, Serialize)]
pub struct SecReport {
    pub ok: bool,
    pub files_scanned: usize,
    pub errors: usize,
    pub warnings: usize,
    pub findings: Vec<SecFinding>,
}

struct SecPatterns {
    prt: Regex,
    pr_head: Regex,
    uses: Regex,
    sha40: Regex,
    run_line: Regex,
    untrusted_gh_expr: Regex,
    wrangler_kv: Regex,
    env_secret: Regex,
    yaml_load: Regex,
    pickle_load: Regex,
    secret_eq: Regex,
    sql_fstring: Regex,
    sql_template: Regex,
    subprocess_shell: Regex,
    cmd_exec_template: Regex,
    xss_inner_html: Regex,
    ssrf_fetch: Regex,
    tls_verify_disabled: Regex,
    client_env_secret: Regex,
    llm_browser_key: Regex,
    hardcoded_secret: Regex,
}

fn sec_patterns() -> &'static SecPatterns {
    static PATS: OnceLock<SecPatterns> = OnceLock::new();
    PATS.get_or_init(|| SecPatterns {
        prt: Regex::new(r"(?m)^\s*pull_request_target\s*:").expect("valid regex"),
        pr_head: Regex::new(r"github\.event\.pull_request\.head\.(?:sha|ref)").expect("valid regex"),
        uses: Regex::new(r##"^\s*-?\s*uses:\s*['"]?([^'"#\s]+)['"]?"##).expect("valid regex"),
        sha40: Regex::new(r"(?i)^[0-9a-f]{40}$").expect("valid regex"),
        run_line: Regex::new(r"^\s*-?\s*run\s*:").expect("valid regex"),
        untrusted_gh_expr: Regex::new(
            r"(?i)\$\{\{\s*github\.event\.(?:issue\.title|issue\.body|pull_request\.title|pull_request\.body|pull_request\.head\.ref|pull_request\.head\.label|comment\.body|review\.body|commits\[[^\]]*\]\.message|head_commit\.message|discussion\.title|discussion\.body)\s*\}\}",
        )
        .expect("valid regex"),
        wrangler_kv: Regex::new(r#"(?i)['"]?([A-Za-z0-9_]+)['"]?\s*[:=]\s*['"]([^'"]{6,})['"]"#).expect("valid regex"),
        env_secret: Regex::new(
            r"^\s*(?:export\s+)?(?:NEXT_PUBLIC|VITE|EXPO_PUBLIC|NUXT_PUBLIC)_[A-Z0-9_]*(?:SECRET|PRIVATE_KEY|SERVICE_ROLE|DATABASE_URL|WEBHOOK_SECRET)[A-Z0-9_]*\s*=",
        )
        .expect("valid regex"),
        yaml_load: Regex::new(r"\byaml\.load\s*\(([^)]*)\)").expect("valid regex"),
        pickle_load: Regex::new(r"\bpickle\.loads?\s*\(").expect("valid regex"),
        secret_eq: Regex::new(
            r"\b(?:hmac_digest|expected_sig|expected_hmac|webhook_sig|signature_hex)\s*(?:===|!==|==|!=)\s*\w+",
        )
        .expect("valid regex"),
        sql_fstring: Regex::new(
            r#"(?i)\b(?:cursor|conn|db|session)\.execute\s*\(\s*f['"](?:SELECT|INSERT|UPDATE|DELETE|DROP)\b"#,
        )
        .expect("valid regex"),
        sql_template: Regex::new(
            r"(?i)\b(?:db|pool|client|conn|sql)\.(?:query|execute)\s*\(\s*`\s*(?:SELECT|INSERT|UPDATE|DELETE|DROP)\b[^`]*\$\{",
        )
        .expect("valid regex"),
        subprocess_shell: Regex::new(
            r#"\bsubprocess\.(?:run|Popen|call|check_output|check_call)\s*\(\s*f['"].*shell\s*=\s*True"#,
        )
        .expect("valid regex"),
        cmd_exec_template: Regex::new(r"\b(?:exec|execSync)\s*\(\s*`[^`]*\$\{").expect("valid regex"),
        xss_inner_html: Regex::new(
            r"(?:dangerouslySetInnerHTML\s*=\s*\{\s*\{\s*__html\s*:|\.innerHTML\s*=\s*(?:`[^`]*\$\{|[^'`;\n]+\+))",
        )
        .expect("valid regex"),
        ssrf_fetch: Regex::new(
            r#"(?:requests\.(?:get|post|put|delete|request)\s*\(\s*f['"]https?://|fetch\s*\(\s*`https?://[^`]*\$\{(?:req\.|request\.|url|target))"#,
        )
        .expect("valid regex"),
        tls_verify_disabled: Regex::new(
            r#"(?:verify\s*=\s*False\b|rejectUnauthorized\s*:\s*false\b|NODE_TLS_REJECT_UNAUTHORIZED\s*=\s*['"]0['"]|InsecureSkipVerify\s*:\s*true\b|danger_accept_invalid_certs\s*\(\s*true\s*\))"#,
        )
        .expect("valid regex"),
        client_env_secret: Regex::new(
            r"\b(?:NEXT_PUBLIC|VITE|EXPO_PUBLIC|NUXT_PUBLIC)_[A-Z0-9_]*(?:SECRET|PRIVATE_KEY|SERVICE_ROLE|DATABASE_URL|WEBHOOK_SECRET)[A-Z0-9_]*\b",
        )
        .expect("valid regex"),
        llm_browser_key: Regex::new(r"\bdangerouslyAllowBrowser\s*:\s*true\b").expect("valid regex"),
        hardcoded_secret: Regex::new(concat!(
            r"(?:\bAKIA[0-9A-Z]{16}\b|\bghp_[A-Za-z0-9]{36}\b|\bsk_live_[A-Za-z0-9]{16,}\b|",
            "-----BEGIN ",
            "[A-Z ]*",
            "PRIVATE KEY-----)",
        ))
        .expect("valid regex"),
    })
}

pub fn audit_workflow_yaml(text: &str, rel: &str) -> Vec<SecFinding> {
    let pats = sec_patterns();
    let mut findings = Vec::new();
    if pats.prt.is_match(text) && pats.pr_head.is_match(text) {
        findings.push(SecFinding {
            file: rel.to_string(),
            line: 1,
            severity: "error",
            rule: "gha-prt-untrusted-checkout",
            cwe: "CWE-829",
            message: "Workflow triggers on pull_request_target and checks out untrusted PR head code with base secrets".to_string(),
        });
    }
    let mut in_run_block = false;
    let mut run_indent = 0usize;
    for (idx, line) in text.lines().enumerate() {
        let ln = idx + 1;
        let stripped = line.trim_start();
        let indent = line.len() - stripped.len();
        if in_run_block && !stripped.is_empty() && !stripped.starts_with('#') && indent <= run_indent {
            in_run_block = false;
        }
        if let Some(cap) = pats.uses.captures(line) {
            let ref_spec = &cap[1];
            if !ref_spec.starts_with("./") && !ref_spec.starts_with("docker://") {
                if let Some((action_path, git_ref)) = ref_spec.rsplit_once('@') {
                    let owner = action_path.split('/').next().unwrap_or("").to_ascii_lowercase();
                    if !FIRST_PARTY_ACTION_OWNERS.contains(&owner.as_str())
                        && !pats.sha40.is_match(git_ref)
                    {
                        findings.push(SecFinding {
                            file: rel.to_string(),
                            line: ln,
                            severity: "warning",
                            rule: "gha-unpinned-action",
                            cwe: "CWE-829",
                            message: format!(
                                "Third-party action '{ref_spec}' is not pinned to an immutable 40-char commit SHA"
                            ),
                        });
                    }
                }
            }
        }
        if pats.run_line.is_match(line) {
            in_run_block = true;
            run_indent = indent;
            if pats.untrusted_gh_expr.is_match(line) {
                findings.push(SecFinding {
                    file: rel.to_string(),
                    line: ln,
                    severity: "error",
                    rule: "gha-script-injection",
                    cwe: "CWE-78",
                    message: "Untrusted GitHub event field interpolated directly into shell `run:`; pass via `env:` instead".to_string(),
                });
            }
        } else if in_run_block && pats.untrusted_gh_expr.is_match(line) {
            findings.push(SecFinding {
                file: rel.to_string(),
                line: ln,
                severity: "error",
                rule: "gha-script-injection",
                cwe: "CWE-78",
                message: "Untrusted GitHub event field interpolated inside multi-line `run:` block; pass via `env:` instead".to_string(),
            });
        }
    }
    findings
}

fn is_wrangler_secret_line(line: &str) -> bool {
    let pats = sec_patterns();
    const SECRET_TOKENS: &[&str] = &[
        "SECRET",
        "PRIVATE_KEY",
        "PASSWORD",
        "SERVICE_ROLE",
        "API_KEY",
        "AUTH_TOKEN",
        "DATABASE_URL",
    ];
    const SAFE_SUFFIXES: &[&str] = &[
        "_HEADER", "_POLICY", "_NAME", "_ENV", "_FORMAT", "_LENGTH", "_TTL", "_ENABLED",
        "_PREFIX", "_MODE", "_PATH",
    ];
    for cap in pats.wrangler_kv.captures_iter(line) {
        let key = cap[1].to_ascii_uppercase();
        let val = cap[2].trim();
        let is_secret_key = SECRET_TOKENS.iter().any(|t| key.contains(t))
            && !SAFE_SUFFIXES.iter().any(|s| key.ends_with(s));
        let is_placeholder = val.starts_with('<')
            || val.starts_with("${")
            || val.to_ascii_uppercase().starts_with("YOUR_")
            || val.to_ascii_uppercase().starts_with("REPLACE_")
            || val.to_ascii_uppercase().starts_with("CHANGE_ME");
        if is_secret_key && !is_placeholder {
            return true;
        }
    }
    false
}

fn strip_c_like_comments(text: &str) -> Vec<(usize, String)> {
    let bytes = text.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut state = dmb_gate_base::util::CScanState::Normal;
    let mut i = 0;
    while i < bytes.len() {
        i = dmb_gate_base::util::advance_c_like_scanner(bytes, i, &mut state, true, true, &mut out);
    }
    String::from_utf8_lossy(&out)
        .lines()
        .enumerate()
        .map(|(idx, l)| (idx + 1, l.to_string()))
        .collect()
}
fn scan_raw_rust_string_end(bytes: &[u8], i: usize) -> Option<usize> {
    let mut j = if bytes[i] == b'b' && bytes.get(i + 1) == Some(&b'r') {
        i + 2
    } else if bytes[i] == b'r' {
        i + 1
    } else {
        return None;
    };
    if i > 0 && (bytes[i - 1].is_ascii_alphanumeric() || bytes[i - 1] == b'_') {
        return None;
    }
    let mut hashes = 0usize;
    while j < bytes.len() && bytes[j] == b'#' {
        hashes += 1;
        j += 1;
    }
    if bytes.get(j) != Some(&b'"') {
        return None;
    }
    j += 1;
    while j < bytes.len() {
        if bytes[j] == b'"'
            && j + hashes < bytes.len()
            && bytes[j + 1..=j + hashes].iter().all(|b| *b == b'#')
        {
            return Some(j + 1 + hashes);
        }
        j += 1;
    }
    Some(j)
}

fn scan_quoted_rust_string_end(bytes: &[u8], start: usize) -> usize {
    let mut j = start + 1;
    while j < bytes.len() {
        if bytes[j] == b'\\' && j + 1 < bytes.len() {
            j += 2;
            continue;
        }
        if bytes[j] == b'"' {
            return j + 1;
        }
        j += 1;
    }
    j
}

fn strip_rust_string_literals(line: &str) -> String {
    let bytes = line.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        if let Some(end) = scan_raw_rust_string_end(bytes, i) {
            out.resize(out.len() + (end - i), b' ');
            i = end;
        } else if bytes[i] == b'"' {
            let end = scan_quoted_rust_string_end(bytes, i);
            out.resize(out.len() + (end - i), b' ');
            i = end;
        } else {
            out.push(bytes[i]);
            i += 1;
        }
    }
    String::from_utf8_lossy(&out).into_owned()
}

pub fn scan_code_text(rel: &str, ext: &str, text: &str) -> Vec<SecFinding> {
    let pats = sec_patterns();
    let mut findings = Vec::new();
    let lines = if ext == "py" {
        strip_py_comments_and_strings(text, true)
    } else {
        strip_c_like_comments(text)
    };
    let raw_lines: Vec<&str> = text.lines().collect();
    let rs_test_ranges = (ext == "rs").then(|| dmb_gate_rules::slop::rust_cfg_test_ranges(text));

    for (ln, line) in &lines {
        if line.trim().is_empty() {
            continue;
        }
        if let Some(ref ranges) = rs_test_ranges {
            if ranges.iter().any(|&(s, e)| *ln >= s && *ln <= e) {
                continue;
            }
        }
        let raw_line = raw_lines.get(ln.saturating_sub(1)).copied().unwrap_or("");
        if ext == "py" {
            for cap in pats.yaml_load.captures_iter(line) {
                let args = &cap[1];
                if !args.contains("SafeLoader") && !args.contains("CSafeLoader") {
                    findings.push(SecFinding {
                        file: rel.to_string(),
                        line: *ln,
                        severity: "error",
                        rule: "unsafe-yaml-load",
                        cwe: "CWE-502",
                        message: "yaml.load() without SafeLoader executes arbitrary Python objects; use yaml.safe_load()".to_string(),
                    });
                }
            }
            if pats.pickle_load.is_match(line) {
                findings.push(SecFinding {
                    file: rel.to_string(),
                    line: *ln,
                    severity: "warning",
                    rule: "unsafe-pickle-loads",
                    cwe: "CWE-502",
                    message: "pickle.load/loads executes arbitrary code on untrusted bytes; verify trust boundary".to_string(),
                });
            }
            if pats.sql_fstring.is_match(line) {
                findings.push(SecFinding {
                    file: rel.to_string(),
                    line: *ln,
                    severity: "error",
                    rule: "sql-fstring-interpolation",
                    cwe: "CWE-89",
                    message: "SQL query built via Python f-string inside .execute(); bind parameters instead".to_string(),
                });
            }
            if pats.subprocess_shell.is_match(line) {
                findings.push(SecFinding {
                    file: rel.to_string(),
                    line: *ln,
                    severity: "warning",
                    rule: "subprocess-shell-fstring",
                    cwe: "CWE-78",
                    message: "subprocess call combines f-string command interpolation with shell=True; pass an argv list with shell=False".to_string(),
                });
            }
        }
        if matches!(ext, "py" | "js" | "ts" | "mjs" | "cjs") && pats.secret_eq.is_match(line) {
            findings.push(SecFinding {
                file: rel.to_string(),
                line: *ln,
                severity: "error",
                rule: "non-constant-time-secret-eq",
                cwe: "CWE-208",
                message: "Comparing cryptographic MAC/signature digests with == leaks timing; use hmac.compare_digest / crypto.timingSafeEqual".to_string(),
            });
        }
        if matches!(ext, "js" | "ts" | "mjs" | "cjs" | "jsx" | "tsx") && pats.sql_template.is_match(line) {
            findings.push(SecFinding {
                file: rel.to_string(),
                line: *ln,
                severity: "error",
                rule: "sql-template-interpolation",
                cwe: "CWE-89",
                message: "SQL query built via template literal interpolation; use parameterized placeholders".to_string(),
            });
        }
        if matches!(ext, "js" | "ts" | "mjs" | "cjs") && pats.cmd_exec_template.is_match(line) {
            findings.push(SecFinding {
                file: rel.to_string(),
                line: *ln,
                severity: "warning",
                rule: "command-injection-exec",
                cwe: "CWE-78",
                message: "Shell command built via template literal interpolation; use execFile/spawn with an argument array".to_string(),
            });
        }
        if matches!(ext, "js" | "ts" | "jsx" | "tsx" | "svelte" | "vue") && pats.xss_inner_html.is_match(line) {
            if !line.contains("DOMPurify") && !line.contains("sanitize") {
                findings.push(SecFinding {
                    file: rel.to_string(),
                    line: *ln,
                    severity: "warning",
                    rule: "xss-inner-html",
                    cwe: "CWE-79",
                    message: "Unsanitized HTML sink (dangerouslySetInnerHTML / innerHTML); sanitize with DOMPurify or render text nodes".to_string(),
                });
            }
        }
        if matches!(ext, "py" | "js" | "ts" | "mjs" | "cjs") && pats.ssrf_fetch.is_match(line) {
            findings.push(SecFinding {
                file: rel.to_string(),
                line: *ln,
                severity: "warning",
                rule: "ssrf-unvalidated-fetch",
                cwe: "CWE-918",
                message: "Outbound HTTP request interpolates dynamic URL; validate host against an allowlist and block private IPs".to_string(),
            });
        }
        let tls_line = if ext == "rs" {
            std::borrow::Cow::Owned(strip_rust_string_literals(line))
        } else {
            std::borrow::Cow::Borrowed(line.as_str())
        };
        if pats.tls_verify_disabled.is_match(&tls_line) {
            findings.push(SecFinding {
                file: rel.to_string(),
                line: *ln,
                severity: "error",
                rule: "tls-verify-disabled",
                cwe: "CWE-295",
                message: "TLS certificate verification is disabled; remove bypass and configure trusted CA roots".to_string(),
            });
        }
        if matches!(ext, "py" | "js" | "ts" | "mjs" | "cjs" | "jsx" | "tsx" | "svelte" | "vue")
            && pats.client_env_secret.is_match(line)
        {
            findings.push(SecFinding {
                file: rel.to_string(),
                line: *ln,
                severity: "error",
                rule: "client-bundle-secret-env",
                cwe: "CWE-200",
                message: "Client-bundled public env prefix exposes server secret/key/DB credential to browser bundles; keep server-only".to_string(),
            });
        }
        if matches!(ext, "js" | "ts" | "mjs" | "cjs" | "jsx" | "tsx" | "svelte" | "vue")
            && pats.llm_browser_key.is_match(line)
        {
            findings.push(SecFinding {
                file: rel.to_string(),
                line: *ln,
                severity: "error",
                rule: "llm-sdk-browser-key-exposure",
                cwe: "CWE-798",
                message: "LLM SDK dangerouslyAllowBrowser: true leaks provider API keys to browser clients; proxy via server route".to_string(),
            });
        }
        // Check raw line for hardcoded secrets (skip regex definitions / comments)
        let trimmed_raw = raw_line.trim_start();
        if !trimmed_raw.starts_with('#')
            && !trimmed_raw.starts_with("//")
            && !raw_line.contains("Regex::new")
            && !raw_line.contains("re.compile")
            && pats.hardcoded_secret.is_match(raw_line)
        {
            findings.push(SecFinding {
                file: rel.to_string(),
                line: *ln,
                severity: "error",
                rule: "hardcoded-secret-literal",
                cwe: "CWE-798",
                message: "Hardcoded secret or private key material detected; load from secret manager or environment".to_string(),
            });
        }
    }
    findings
}

fn is_ignored_test_fname(fname: &str) -> bool {
    let low = fname.to_ascii_lowercase();
    low.starts_with("test_")
        || low.ends_with("_test.py")
        || low.ends_with("_test.go")
        || low.ends_with(".test.ts")
        || low.ends_with(".test.js")
        || low.ends_with(".test.mjs")
        || low.ends_with(".test.tsx")
}

pub fn scan_repo(root: &Path) -> SecReport {
    let resolved = dmb_core::paths::real_path(root);
    let mut findings = Vec::new();
    let mut files_scanned = 0usize;

    let wf_dir = resolved.join(".github").join("workflows");
    if wf_dir.is_dir() {
        let mut wf_files: Vec<PathBuf> = fs::read_dir(&wf_dir)
            .into_iter()
            .flatten()
            .flatten()
            .map(|e| e.path())
            .filter(|p| {
                matches!(
                    p.extension().and_then(|e| e.to_str()).map(|s| s.to_ascii_lowercase()).as_deref(),
                    Some("yml" | "yaml")
                )
            })
            .collect();
        wf_files.sort();
        for wf in wf_files {
            if let Ok(text) = fs::read_to_string(&wf) {
                files_scanned += 1;
                let rel = normalize_rel(&resolved, &wf);
                findings.extend(audit_workflow_yaml(&text, &rel));
            }
        }
    }

    let mut skip = SKIP_DIRS.to_vec();
    skip.push("vendor");
    let all_files = dmb_gate_base::util::walk_files(&resolved, None, &skip);
    let pats = sec_patterns();

    let per_file: Vec<(usize, Vec<SecFinding>)> = parallel_map(&all_files, |p| {
        let Some(fname) = p.file_name().and_then(|s| s.to_str()) else {
            return (0, Vec::new());
        };
        if is_ignored_test_fname(fname) {
            return (0, Vec::new());
        }
        let rel = normalize_rel(&resolved, p);
        let low_name = fname.to_ascii_lowercase();
        let mut local = Vec::new();

        if WRANGLER_CONFIG_NAMES.contains(&low_name.as_str()) {
            let Ok(text) = fs::read_to_string(p) else {
                return (0, Vec::new());
            };
            for (idx, line) in text.lines().enumerate() {
                let s = line.trim_start();
                if s.starts_with('#') || s.starts_with("//") {
                    continue;
                }
                if is_wrangler_secret_line(line) {
                    local.push(SecFinding {
                        file: rel.clone(),
                        line: idx + 1,
                        severity: "error",
                        rule: "wrangler-vars-secret",
                        cwe: "CWE-798",
                        message: "Plaintext secret/key configured in Wrangler config; store via `wrangler secret put` instead of `vars`".to_string(),
                    });
                }
            }
            return (1, local);
        }
        if low_name.starts_with(".env") {
            let Ok(text) = fs::read_to_string(p) else {
                return (0, Vec::new());
            };
            for (idx, line) in text.lines().enumerate() {
                if pats.env_secret.is_match(line) {
                    local.push(SecFinding {
                        file: rel.clone(),
                        line: idx + 1,
                        severity: "error",
                        rule: "client-bundle-secret-env",
                        cwe: "CWE-200",
                        message: "Client-exposed env variable holds a secret/private/DB credential; drop the public prefix".to_string(),
                    });
                }
            }
            return (1, local);
        }
        let ext = p
            .extension()
            .and_then(|e| e.to_str())
            .map(|s| s.to_ascii_lowercase())
            .unwrap_or_default();
        if !CODE_EXTS.contains(&ext.as_str()) {
            return (0, Vec::new());
        }
        let Ok(meta) = fs::metadata(p) else {
            return (0, Vec::new());
        };
        if meta.len() > 2_000_000 {
            return (0, Vec::new());
        }
        let Ok(text) = fs::read_to_string(p) else {
            return (0, Vec::new());
        };
        local.extend(scan_code_text(&rel, &ext, &text));
        (1, local)
    });

    for (cnt, lf) in per_file {
        files_scanned += cnt;
        findings.extend(lf);
    }
    findings.sort_by(|a, b| a.file.cmp(&b.file).then_with(|| a.line.cmp(&b.line)).then_with(|| a.rule.cmp(b.rule)));
    let errors = findings.iter().filter(|f| f.severity == "error").count();
    let warnings = findings.iter().filter(|f| f.severity == "warning").count();
    SecReport {
        ok: errors == 0,
        files_scanned,
        errors,
        warnings,
        findings,
    }
}

pub fn run(args: &[String]) -> ExitCode {
    if let Some(code) = dmb_gate_base::util::gate_args("sec", args, "dmb gate sec [PATH] [--root DIR] [--strict] [--advisory] [--json]", &["--strict", "--advisory", "--json"], &["--root"], 1, false, false) { return code; }
    let mut root = PathBuf::from(".");
    let mut strict = false;
    let mut advisory = false;
    let mut as_json = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--strict" => {
                strict = true;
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
            other if !other.starts_with('-') => {
                root = PathBuf::from(other);
                i += 1;
            }
            _ => i += 1,
        }
    }

    let mut rep = scan_repo(&root);
    let failed = !rep.ok || (strict && rep.warnings > 0);
    rep.ok = !failed;
    if as_json {
        println!("{}", serde_json::to_string_pretty(&rep).expect("valid json"));
    } else {
        let status = if failed { "FAIL" } else { "OK" };
        println!(
            "dmb-gate sec [{}]: {} file(s), {} error(s), {} warning(s)",
            status, rep.files_scanned, rep.errors, rep.warnings
        );
        for f in &rep.findings {
            println!(
                "  [{}] {}:{} ({} / {}): {}",
                f.severity.to_ascii_uppercase(),
                f.file,
                f.line,
                f.rule,
                f.cwe,
                f.message
            );
        }
    }
    if failed && !advisory {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn detects_gha_sast_secrets_tls_xss_ssrf_and_wrangler() {
        let repo = dmb_gate_base::testing::TestRepo::new("sec");
        fs::create_dir_all(repo.0.join(".github/workflows")).unwrap();
        fs::write(
            repo.0.join(".github/workflows/ci.yml"),
            "on:\n  pull_request_target:\njobs:\n  build:\n    steps:\n      - uses: thirdparty/action@v1\n        with:\n          ref: ${{ github.event.pull_request.head.sha }}\n      - run: echo ${{ github.event.issue.title }}\n",
        )
        .unwrap();
        fs::write(
            repo.0.join("wrangler.toml"),
            "[vars]\nSTRIPE_SECRET_KEY = \"supersecretvalue123\"\n",
        )
        .unwrap();
        fs::write(
            repo.0.join("app.py"),
            "import yaml, pickle, subprocess, requests\n\
             yaml.load(raw)\n\
             pickle.loads(buf)\n\
             if expected_hmac == user_sig: pass\n\
             cursor.execute(f\"SELECT * FROM users WHERE id={uid}\")\n\
             subprocess.run(f\"ls {path}\", shell=True)\n\
             requests.get(f\"https://{host}/a\", verify=False)\n",
        )
        .unwrap();
        fs::write(
            repo.0.join("web.tsx"),
            "const a = { dangerouslyAllowBrowser: true };\n\
             const b = process.env.NEXT_PUBLIC_STRIPE_SECRET;\n\
             el.innerHTML = `<b>${user}</b>`;\n",
        )
        .unwrap();

        let rep = scan_repo(&repo.0);
        assert!(!rep.ok);
        let rules: Vec<&str> = rep.findings.iter().map(|f| f.rule).collect();
        for expected in [
            "gha-prt-untrusted-checkout",
            "gha-unpinned-action",
            "gha-script-injection",
            "wrangler-vars-secret",
            "unsafe-yaml-load",
            "unsafe-pickle-loads",
            "non-constant-time-secret-eq",
            "sql-fstring-interpolation",
            "subprocess-shell-fstring",
            "ssrf-unvalidated-fetch",
            "tls-verify-disabled",
            "llm-sdk-browser-key-exposure",
            "client-bundle-secret-env",
            "xss-inner-html",
        ] {
            assert!(rules.contains(&expected), "missing {expected} in {rules:?}");
        }
        assert!(rep.findings.iter().all(|f| f.cwe.starts_with("CWE-")));
    }

    #[test]
    fn string_literal_glob_or_url_does_not_blind_c_like_comment_stripping() {
        let ts = concat!(
            "const a = \"https://example.com/*\";\n",
            "const b = 'https://example.com/*';\n",
            "const c = `https://example.com/*`;\n",
            "const d = \"escaped \\\" quote https://example.com/*\";\n",
            "/* real block comment: el.innerHTML = `<b>${ignored}</b>`; */\n",
            "el.innerHTML = `<b>${user}</b>`;\n",
        );
        let findings = scan_code_text("app.ts", "ts", ts);
        let xss_lines: Vec<usize> = findings
            .iter()
            .filter(|f| f.rule == "xss-inner-html")
            .map(|f| f.line)
            .collect();
        assert_eq!(xss_lines, vec![6], "string-embedded `/*` must not blind line 6: {findings:?}");
    }

    #[test]
    fn rust_tls_scan_ignores_string_literals_and_cfg_test_but_flags_real_bypass() {
        let rs = r#"
pub fn scanner_rule(low: &str) -> bool {
    let msg = "Production code disables TLS (verify=False / InsecureSkipVerify)";
    let _ = msg;
    low.contains("danger_accept_invalid_certs(true)")
}
pub fn real_bypass() {
    let _ = Client::builder().danger_accept_invalid_certs(true);
}
#[cfg(test)]
mod tests {
    #[test]
    fn fixture() {
        let _ = "requests.get(url, verify=False)";
        let _ = Client::builder().danger_accept_invalid_certs(true);
    }
}
"#;
        let findings = scan_code_text("src/scanner.rs", "rs", rs);
        let tls_lines: Vec<usize> = findings
            .iter()
            .filter(|f| f.rule == "tls-verify-disabled")
            .map(|f| f.line)
            .collect();
        assert_eq!(
            tls_lines,
            vec![8],
            "only real production danger_accept_invalid_certs(true) on line 8 should trigger: {findings:?}"
        );
    }
}
