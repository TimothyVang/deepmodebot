use dmb_core::crypto::sha256_hex;
use dmb_core::process::{kill_process_tree, new_command, which};
use regex::Regex;
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::fs::{self, OpenOptions};
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::process::{ExitCode, Stdio};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::OnceLock;
use std::thread;
use std::time::{Duration, Instant};

struct F2pPatterns {
    test_js: Regex,
    worker: Regex,
    digest: Regex,
    syntax_broken: Regex,
    not_executed: Regex,
    missing_export: Regex,
    node_assertion: Regex,
    node_case_missing: Regex,
    py_exception: Regex,
    go_error: Regex,
    go_missing: Regex,
    pytest_summary: Regex,
    pytest_bad: Regex,
    pytest_counts: Regex,
    pytest_row: Regex,
    unittest_ran: Regex,
    unittest_end: Regex,
    unittest_row: Regex,
    node_row: Regex,
    cargo_summary: Regex,
    cargo_row: Regex,
    go_test_fn: Regex,
}

fn pats() -> &'static F2pPatterns {
    static P: OnceLock<F2pPatterns> = OnceLock::new();
    P.get_or_init(|| F2pPatterns {
        test_js: Regex::new(r"\.test\.(?:js|jsx|ts|tsx|mjs|cjs)$").expect("valid regex"),
        worker: Regex::new(r"^[A-Za-z0-9_][A-Za-z0-9._-]*$").expect("valid regex"),
        digest: Regex::new(r"^[0-9a-f]{64}$").expect("valid regex"),
        syntax_broken: Regex::new(
            r"(?im)^\s*(?:#\s+)?(?:E\s+)?(?:(?:\w+\.)?(?:SyntaxError|IndentationError|TabError):|ERROR at (?:setup|teardown)\b)",
        )
        .expect("valid regex"),
        not_executed: Regex::new(
            r"(?im)^\s*(?:ERROR collecting\b|(?:FAIL|#)\s+.*\[(?:build|setup) failed\])",
        )
        .expect("valid regex"),
        missing_export: Regex::new(
            r"(?m)^#? ?SyntaxError: The requested module .* does not provide an export named\b.*$",
        )
        .expect("valid regex"),
        node_assertion: Regex::new(r#"(?m)^\s*code: ['"]ERR_ASSERTION['"]\s*$"#).expect("valid regex"),
        node_case_missing: Regex::new(
            r#"(?m)^\s*error:\s*(?:\|-\s*\n\s*)?['"]?(?:Error:\s*)?(?:Cannot find module\b|[^\n]*\bis not a (?:function|constructor)\b|ReferenceError:\s*\S+ is not defined\b)"#,
        )
        .expect("valid regex"),
        py_exception: Regex::new(r"(?m)^(?:E\s+)?([A-Za-z_][\w.]*(?:Error|Exception)): (.*)$").expect("valid regex"),
        go_error: Regex::new(r"(?m)^.*?\.go:\d+:\d+: (.*)$").expect("valid regex"),
        go_missing: Regex::new(r"undefined: \S+|\S+ undefined \(type .+ has no field or method \w+\)").expect("valid regex"),
        pytest_summary: Regex::new(r"(?m)^=+\s*(.*?)\s+in\s+[\d.]+s\s*=+\s*$").expect("valid regex"),
        pytest_bad: Regex::new(r"\b(?:errors?|skipped|deselected|xfailed|xpassed)\b").expect("valid regex"),
        pytest_counts: Regex::new(r"(\d+) (passed|failed)\b").expect("valid regex"),
        pytest_row: Regex::new(r"(?m)^(\S.*?)::(.+?)\s+(PASSED|FAILED)(?:\s+\[\s*\d+%\])?\s*$").expect("valid regex"),
        unittest_ran: Regex::new(r"(?m)^Ran (\d+) tests? in [\d.]+s\s*$").expect("valid regex"),
        unittest_end: Regex::new(r"(?m)^(?:OK|FAILED \(failures=\d+\))\s*$").expect("valid regex"),
        unittest_row: Regex::new(r"(?m)^(\S+ \(.+?\))(?:\n[^\n]+)? \.\.\. (ok|FAIL)\s*$").expect("valid regex"),
        node_row: Regex::new(r"(?m)^([ \t]*)(ok|not ok) \d+ - (.+?)\s*$").expect("valid regex"),
        cargo_summary: Regex::new(
            r"(?m)^test result: (?:ok|FAILED)\. (\d+) passed; (\d+) failed; 0 ignored; \d+ measured; 0 filtered out;.*$",
        )
        .expect("valid regex"),
        cargo_row: Regex::new(r"(?m)^test (.+) \.\.\. (ok|FAILED)\s*$").expect("valid regex"),
        go_test_fn: Regex::new(r"(?m)^\s*func\s+((?:Test|Example|Fuzz)\w*)\s*\(").expect("valid regex"),
    })
}

pub(crate) fn git_bytes(root: &Path, args: &[&str]) -> Result<Vec<u8>, String> {
    let mut cmd = new_command("git");
    cmd.arg("-C").arg(root).args(args);
    let out = cmd.output().map_err(|e| format!("git spawn failed: {e}"))?;
    if !out.status.success() {
        let stderr = String::from_utf8_lossy(&out.stderr).trim().to_string();
        return Err(format!("git {}: {stderr}", args.first().copied().unwrap_or("")));
    }
    Ok(out.stdout)
}

pub(crate) fn git_paths(data: &[u8]) -> BTreeSet<String> {
    data.split(|&b| b == 0)
        .filter(|s| !s.is_empty())
        .map(|s| String::from_utf8_lossy(s).into_owned())
        .collect()
}

pub(crate) fn path_at(root: &Path, relative: &str) -> Result<PathBuf, String> {
    let parts: Vec<&str> = relative.split('/').collect();
    if parts
        .iter()
        .any(|p| matches!(*p, "" | "." | "..") || p.contains('\\') || p.contains(':'))
    {
        return Err(format!("invalid repo-relative path: {relative:?}"));
    }
    let mut cur = root.to_path_buf();
    for part in parts {
        cur.push(part);
        if let Ok(meta) = fs::symlink_metadata(&cur) {
            if meta.file_type().is_symlink() {
                return Err(format!("linked path is not allowed: {relative:?}"));
            }
            if !(meta.is_file() || meta.is_dir()) {
                return Err(format!("not a regular path: {relative:?}"));
            }
        }
    }
    Ok(cur)
}

pub(crate) fn is_scratch(path: &str) -> bool {
    path.split('/').next().unwrap_or("").eq_ignore_ascii_case(".scratch")
}

pub(crate) fn is_test(path: &str) -> bool {
    if is_scratch(path) {
        return false;
    }
    let parts: Vec<&str> = path.split('/').collect();
    let Some((&name, parents)) = parts.split_last() else {
        return false;
    };
    parents.iter().any(|p| matches!(*p, "tests" | "__tests__"))
        || (name.starts_with("test_") && name.ends_with(".py"))
        || name.ends_with("_test.py")
        || name.ends_with("_test.go")
        || pats().test_js.is_match(name)
}

pub(crate) fn read_test(root: &Path, path: &str) -> Result<Vec<u8>, String> {
    let file = path_at(root, path)?;
    if !file.is_file() {
        return Err(format!("not a regular test file: {path}"));
    }
    fs::read(&file).map_err(|e| format!("read {path}: {e}"))
}

fn frozen_path(root: &Path, worker: &str) -> Result<PathBuf, String> {
    if !pats().worker.is_match(worker) {
        return Err("invalid worker ID".to_string());
    }
    path_at(root, &format!(".scratch/f2p/{worker}.json"))
}

pub fn freeze(root: &Path, worker: &str) -> Result<Value, String> {
    let receipt = frozen_path(root, worker)?;
    let raw = git_bytes(
        root,
        &["ls-files", "-z", "--cached", "--others", "--exclude-standard"],
    )?;
    let mut tests = BTreeMap::new();
    for path in git_paths(&raw).into_iter().filter(|p| is_test(p)) {
        if path_at(root, &path)?.exists() {
            let data = read_test(root, &path)?;
            tests.insert(path, sha256_hex(&data));
        }
    }
    if let Some(parent) = receipt.parent() {
        fs::create_dir_all(parent).map_err(|e| e.to_string())?;
    }
    let mut fh = OpenOptions::new()
        .write(true)
        .create_new(true)
        .open(&receipt)
        .map_err(|e| format!("cannot create freeze receipt {}: {e}", receipt.display()))?;
    let body = format!("{}\n", serde_json::to_string_pretty(&tests).expect("valid json"));
    fh.write_all(body.as_bytes()).map_err(|e| e.to_string())?;
    let frozen_tests: Vec<String> = tests.keys().cloned().collect();
    Ok(json!({
        "ok": true,
        "violations": [],
        "path": receipt.to_string_lossy(),
        "frozen_tests": frozen_tests,
    }))
}

fn load_frozen(root: &Path, worker: Option<&str>) -> Result<BTreeMap<String, String>, String> {
    let Some(w) = worker else {
        return Ok(BTreeMap::new());
    };
    let path = frozen_path(root, w)?;
    let raw = fs::read_to_string(&path)
        .map_err(|_| format!("missing freeze receipt for {w}"))?;
    let parsed: BTreeMap<String, String> =
        serde_json::from_str(&raw).map_err(|_| format!("invalid freeze receipt for {w}"))?;
    for (k, v) in &parsed {
        if !is_test(k) || !pats().digest.is_match(v) {
            return Err(format!("invalid freeze receipt for {w}"));
        }
    }
    Ok(parsed)
}

fn edited_tests(root: &Path, digests: &BTreeMap<String, String>, rule: &str) -> Vec<String> {
    let mut violations = Vec::new();
    for (path, digest) in digests {
        let unchanged = read_test(root, path)
            .map(|b| sha256_hex(&b) == *digest)
            .unwrap_or(false);
        if !unchanged {
            violations.push(format!("{rule}: {path}"));
        }
    }
    violations
}

pub(crate) fn rust_target(root: &Path, path: &str) -> Option<(String, String)> {
    let p = Path::new(path);
    if p.extension().and_then(|e| e.to_str()) != Some("rs") {
        return None;
    }
    let name = p.file_name()?.to_str()?;
    let parent = p.parent()?;
    let grandparent = parent.parent();
    let entry = name == "main.rs"
        && grandparent
            .and_then(|g| g.file_name())
            .and_then(|n| n.to_str())
            == Some("tests");
    let tests_dir = if entry { grandparent? } else { parent };
    if tests_dir.file_name().and_then(|n| n.to_str()) != Some("tests") {
        return None;
    }
    let manifest_rel = match tests_dir.parent() {
        Some(dir) if !dir.as_os_str().is_empty() => dir.join("Cargo.toml"),
        _ => PathBuf::from("Cargo.toml"),
    };
    if !root.join(&manifest_rel).is_file() {
        return None;
    }
    let target_name = if entry {
        parent.file_name()?.to_str()?.to_string()
    } else {
        p.file_stem()?.to_str()?.to_string()
    };
    Some((
        target_name,
        manifest_rel.to_string_lossy().replace('\\', "/"),
    ))
}

fn runner_for(root: &Path, path: &str) -> Option<&'static str> {
    if path.ends_with(".py") {
        if root.join("pytest.ini").is_file()
            || root.join(".pytest.ini").is_file()
            || which("pytest").is_some()
        {
            return Some("pytest");
        }
        return Some("unittest");
    }
    if pats().test_js.is_match(path) {
        return Some("node");
    }
    if path.ends_with("_test.go") && root.join("go.mod").is_file() {
        return Some("go");
    }
    if rust_target(root, path).is_some() {
        return Some("cargo");
    }
    None
}

pub(crate) fn command_words(command: &str) -> Result<Vec<String>, String> {
    let mut words = Vec::new();
    let mut cur = String::new();
    let mut quote: Option<char> = None;
    let mut in_word = false;
    let chars: Vec<char> = command.chars().collect();
    let mut i = 0;
    while i < chars.len() {
        let ch = chars[i];
        if let Some(q) = quote {
            if !cfg!(windows) && ch == '\\' && q == '"' && i + 1 < chars.len() {
                cur.push(chars[i + 1]);
                i += 2;
                continue;
            }
            if ch == q {
                quote = None;
            } else {
                cur.push(ch);
            }
        } else if ch == '\'' || ch == '"' {
            quote = Some(ch);
            in_word = true;
        } else if !cfg!(windows) && ch == '\\' && i + 1 < chars.len() {
            cur.push(chars[i + 1]);
            in_word = true;
            i += 2;
            continue;
        } else if ch.is_whitespace() {
            if in_word {
                words.push(std::mem::take(&mut cur));
                in_word = false;
            }
        } else {
            cur.push(ch);
            in_word = true;
        }
        i += 1;
    }
    if quote.is_some() {
        return Err("unterminated quote in test command".to_string());
    }
    if in_word {
        words.push(cur);
    }
    if words.is_empty() {
        return Err("empty test command".to_string());
    }
    Ok(words)
}

fn default_python_exe() -> String {
    if which("python3").is_some() {
        "python3".to_string()
    } else if which("python").is_some() {
        "python".to_string()
    } else {
        "py".to_string()
    }
}

pub(crate) fn command_for(
    root: &Path,
    path: &str,
    data: &[u8],
    override_cmd: Option<&[String]>,
) -> Result<Option<(String, Vec<String>, BTreeSet<String>)>, String> {
    let file = format!("./{path}");
    let detected = runner_for(root, path);
    let (runner, mut argv) = if let Some(ov) = override_cmd {
        let mut a = ov.to_vec();
        let mut exe = Path::new(&a[0])
            .file_stem()
            .and_then(|s| s.to_str())
            .unwrap_or("")
            .to_ascii_lowercase();
        if matches!(exe.as_str(), "uv" | "poetry")
            && a.get(1).map(String::as_str) == Some("run")
            && a.len() > 2
        {
            exe = Path::new(&a[2])
                .file_stem()
                .and_then(|s| s.to_str())
                .unwrap_or("")
                .to_ascii_lowercase();
        }
        if (exe == "py" || exe.starts_with("python")) && a.iter().any(|x| x == "-m") {
            if let Some(pos) = a.iter().position(|x| x == "-m") {
                if let Some(m) = a.get(pos + 1) {
                    exe = m.to_ascii_lowercase();
                }
            }
        }
        let selectors = a.iter().filter(|x| x.as_str() == "{files}").count();
        if selectors > 1 {
            return Err("use {files} once as a separate argument".to_string());
        }
        if selectors == 1 {
            if let Some(pos) = a.iter().position(|x| x == "{files}") {
                a[pos] = file.clone();
            }
        }
        if detected.is_none() {
            return Ok(None);
        }
        if !matches!(exe.as_str(), "pytest" | "unittest" | "node" | "go" | "cargo") {
            if selectors == 1 {
                return Ok(Some(("auto".to_string(), a, BTreeSet::new())));
            }
            return Err("a test wrapper must take {files} as a separate argument".to_string());
        }
        (exe, a)
    } else {
        let Some(r) = detected else {
            return Ok(None);
        };
        let py = default_python_exe();
        let a = match r {
            "pytest" => vec![py, "-B".into(), "-m".into(), "pytest".into()],
            "unittest" => vec![py, "-B".into(), "-m".into(), "unittest".into()],
            "node" => vec!["node".into(), "--test".into()],
            "go" => vec!["go".into(), "test".into()],
            "cargo" => vec!["cargo".into(), "test".into()],
            _ => return Ok(None),
        };
        (r.to_string(), a)
    };

    let mut expected = BTreeSet::new();
    match runner.as_str() {
        "pytest" => {
            let split = argv.iter().position(|x| x == "--").unwrap_or(argv.len());
            let extra = [
                "-vv".to_string(),
                "--color=no".to_string(),
                "-o".to_string(),
                "console_output_style=classic".to_string(),
            ];
            for (k, item) in extra.into_iter().enumerate() {
                argv.insert(split + k, item);
            }
            if !argv.contains(&file) {
                argv.push(file);
            }
        }
        "unittest" => {
            if !argv.contains(&file) {
                if !argv.iter().any(|x| x == "discover") {
                    argv.push("discover".to_string());
                }
                let parent = Path::new(path)
                    .parent()
                    .map(|p| p.to_string_lossy().replace('\\', "/"))
                    .filter(|s| !s.is_empty())
                    .unwrap_or_else(|| ".".to_string());
                let fname = Path::new(path)
                    .file_name()
                    .and_then(|s| s.to_str())
                    .unwrap_or(path);
                argv.push("-s".to_string());
                argv.push(format!("./{parent}"));
                argv.push(format!("--pattern={fname}"));
            }
            argv.push("-v".to_string());
        }
        "node" => {
            let Some(pos) = argv.iter().position(|x| x == "--test") else {
                return Err("node command must use --test".to_string());
            };
            argv.insert(pos + 1, "--test-reporter=tap".to_string());
            if !argv.contains(&file) {
                argv.push(file);
            }
        }
        "go" => {
            if !path.ends_with("_test.go") || argv.contains(&file) {
                return Err("Go tests must run as a package, not as a file argument".to_string());
            }
            let src = String::from_utf8_lossy(data);
            for cap in pats().go_test_fn.captures_iter(&src) {
                expected.insert(cap[1].to_string());
            }
            if expected.is_empty() {
                return Err(format!("no Go test functions found in {path}"));
            }
            let pkg = Path::new(path)
                .parent()
                .map(|p| p.to_string_lossy().replace('\\', "/"))
                .filter(|s| !s.is_empty())
                .unwrap_or_else(|| ".".to_string());
            argv.retain(|a| a != "./...");
            let escaped: Vec<String> = expected.iter().map(|s| regex::escape(s)).collect();
            argv.push("-json".to_string());
            argv.push("-count=1".to_string());
            argv.push("-run".to_string());
            argv.push(format!("^({})$", escaped.join("|")));
            argv.push(if pkg == "." {
                ".".to_string()
            } else {
                format!("./{pkg}")
            });
        }
        "cargo" => {
            let Some((name, manifest)) = rust_target(root, path) else {
                return Err("Cargo tests must run as an integration target, not as a file argument".to_string());
            };
            if argv.contains(&file) {
                return Err("Cargo tests must run as an integration target, not as a file argument".to_string());
            }
            let split = argv.iter().position(|x| x == "--").unwrap_or(argv.len());
            let extra = [
                "--manifest-path".to_string(),
                manifest,
                "--test".to_string(),
                name,
                "--color".to_string(),
                "never".to_string(),
            ];
            for (k, item) in extra.into_iter().enumerate() {
                argv.insert(split + k, item);
            }
        }
        _ => {}
    }
    Ok(Some((runner, argv, expected)))
}

pub(crate) fn run_test_cmd(
    argv: &[String],
    cwd: &Path,
    workspace: &Path,
    timeout_s: f64,
    cargo_target: &Path,
) -> (Option<i32>, String) {
    let Some((prog, rest)) = argv.split_first() else {
        return (Some(1), "empty command".to_string());
    };
    let mut cmd = new_command(prog);
    cmd.args(rest)
        .current_dir(cwd)
        .env("TMPDIR", workspace)
        .env("TMP", workspace)
        .env("TEMP", workspace)
        .env("PYTHONDONTWRITEBYTECODE", "1")
        .env("PYTHONIOENCODING", "utf-8")
        .env("NO_COLOR", "1")
        .env("CARGO_TARGET_DIR", cargo_target)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());

    let mut child = match cmd.spawn() {
        Ok(c) => c,
        Err(e) => return (Some(1), format!("failed to spawn {prog}: {e}")),
    };
    let stdout = child.stdout.take();
    let stderr = child.stderr.take();
    let t_out = thread::spawn(move || {
        let mut buf = Vec::new();
        if let Some(mut s) = stdout {
            let _ = s.read_to_end(&mut buf);
        }
        buf
    });
    let t_err = thread::spawn(move || {
        let mut buf = Vec::new();
        if let Some(mut s) = stderr {
            let _ = s.read_to_end(&mut buf);
        }
        buf
    });

    let deadline = Instant::now() + Duration::from_secs_f64(timeout_s.max(0.1));
    let mut exit_code: Option<i32> = None;
    let mut timed_out = false;
    loop {
        match child.try_wait() {
            Ok(Some(st)) => {
                exit_code = Some(st.code().unwrap_or(1));
                break;
            }
            Ok(None) => {
                if Instant::now() >= deadline {
                    timed_out = true;
                    kill_process_tree(child.id());
                    let _ = child.kill();
                    let _ = child.wait();
                    break;
                }
                thread::sleep(Duration::from_millis(25));
            }
            Err(_) => {
                exit_code = Some(1);
                break;
            }
        }
    }
    let out_b = t_out.join().unwrap_or_default();
    let err_b = t_err.join().unwrap_or_default();
    if timed_out {
        return (None, "test command timed out".to_string());
    }
    let mut combined = String::from_utf8_lossy(&out_b).into_owned();
    let err_s = String::from_utf8_lossy(&err_b);
    if !err_s.is_empty() {
        if !combined.is_empty() && !combined.ends_with('\n') {
            combined.push('\n');
        }
        combined.push_str(&err_s);
    }
    (exit_code, combined)
}

pub(crate) fn node_assertion_count(output: &str) -> usize {
    pats().node_assertion.find_iter(output).count()
}

pub(crate) fn node_case_missing_count(output: &str) -> usize {
    pats().node_case_missing.find_iter(output).count()
}

pub(crate) fn syntax_broken(output: &str) -> bool {
    let scrubbed = pats().missing_export.replace_all(output, "");
    pats().syntax_broken.is_match(&scrubbed)
}

pub(crate) fn not_executed(output: &str) -> bool {
    pats().not_executed.is_match(output)
}

pub(crate) fn python_missing(output: &str) -> bool {
    for cap in pats().py_exception.captures_iter(output) {
        let name = cap[1].rsplit('.').next().unwrap_or(&cap[1]);
        let msg = &cap[2];
        if matches!(name, "ImportError" | "ModuleNotFoundError" | "NameError") {
            return true;
        }
        if name == "AttributeError" && (msg.contains("has no attribute") || msg.contains("object has no attribute")) {
            return true;
        }
    }
    false
}

pub(crate) fn missing_symbol_failure(runner: &str, code: i32, output: &str) -> bool {
    match runner {
        "pytest" | "unittest" => code != 0 && python_missing(output),
        "node" => {
            code != 0
                && (pats().missing_export.is_match(output) || node_case_missing_count(output) > 0)
        }
        "go" => {
            code != 0
                && pats()
                    .go_error
                    .captures_iter(output)
                    .any(|c| pats().go_missing.is_match(&c[1]))
        }
        "cargo" => {
            code != 0
                && ["error[E0425]", "error[E0432]", "error[E0433]", "error[E0599]"]
                    .iter()
                    .any(|e| output.contains(e))
        }
        "auto" => {
            code != 0
                && (python_missing(output)
                    || pats().missing_export.is_match(output)
                    || ["error[E0425]", "error[E0432]", "error[E0433]", "error[E0599]"]
                        .iter()
                        .any(|e| output.contains(e)))
        }
        _ => false,
    }
}

fn single_match_int(re: &Regex, text: &str) -> Option<usize> {
    let matches: Vec<_> = re.captures_iter(text).collect();
    if matches.len() != 1 {
        return None;
    }
    matches[0].get(1)?.as_str().parse::<usize>().ok()
}

pub(crate) fn executed(
    runner: &str,
    output: &str,
    file: &str,
    expected: &BTreeSet<String>,
) -> Option<Vec<(String, bool)>> {
    let p = pats();
    if runner == "auto" {
        let mut cands = Vec::new();
        for r in ["pytest", "unittest", "node", "cargo"] {
            if let Some(c) = executed(r, output, file, expected) {
                if !c.is_empty() {
                    cands.push(c);
                }
            }
        }
        return if cands.len() == 1 {
            cands.into_iter().next()
        } else {
            None
        };
    }
    match runner {
        "pytest" => {
            let sums: Vec<_> = p.pytest_summary.captures_iter(output).collect();
            if sums.len() != 1 {
                return None;
            }
            let sum_txt = &sums[0][1];
            if p.pytest_bad.is_match(sum_txt) {
                return None;
            }
            let mut passed_exp = 0usize;
            let mut failed_exp = 0usize;
            for c in p.pytest_counts.captures_iter(sum_txt) {
                let n: usize = c[1].parse().ok()?;
                if &c[2] == "passed" {
                    passed_exp = n;
                } else {
                    failed_exp = n;
                }
            }
            let mut cases = Vec::new();
            for cap in p.pytest_row.captures_iter(output) {
                let norm_f = cap[1].replace('\\', "/");
                let norm_f = norm_f.strip_prefix("./").unwrap_or(&norm_f);
                if norm_f != file {
                    return None;
                }
                cases.push((cap[2].to_string(), &cap[3] == "FAILED"));
            }
            let fail_cnt = cases.iter().filter(|(_, f)| *f).count();
            let pass_cnt = cases.len() - fail_cnt;
            if fail_cnt != failed_exp || pass_cnt != passed_exp {
                return None;
            }
            Some(cases)
        }
        "unittest" => {
            let total = single_match_int(&p.unittest_ran, output)?;
            if !p.unittest_end.is_match(output) {
                return None;
            }
            let stem = Path::new(file).file_stem()?.to_str()?;
            let mut cases = Vec::new();
            for cap in p.unittest_row.captures_iter(output) {
                let name = cap[1].to_string();
                if !name.contains(&format!("({stem}.")) && !name.contains(&format!(".{stem}.")) {
                    return None;
                }
                cases.push((name, &cap[2] == "FAIL"));
            }
            if cases.len() != total {
                return None;
            }
            Some(cases)
        }
        "node" => {
            let re_total = Regex::new(r"(?m)^# tests (\d+)\s*$").expect("valid regex");
            let re_pass = Regex::new(r"(?m)^# pass (\d+)\s*$").expect("valid regex");
            let re_fail = Regex::new(r"(?m)^# fail (\d+)\s*$").expect("valid regex");
            let total = single_match_int(&re_total, output)?;
            let pass = single_match_int(&re_pass, output)?;
            let fail = single_match_int(&re_fail, output)?;
            for st in ["cancelled", "skipped", "todo"] {
                let re_st = Regex::new(&format!(r"(?m)^# {st} (\d+)\s*$")).expect("valid regex");
                if single_match_int(&re_st, output) != Some(0) {
                    return None;
                }
            }
            let mut cases = Vec::new();
            for cap in p.node_row.captures_iter(output) {
                let name = cap[3].to_string();
                if name.replace('\\', "/").ends_with(file) {
                    return None;
                }
                cases.push((format!("{}{}", &cap[1], name), &cap[2] == "not ok"));
            }
            let fail_cnt = cases.iter().filter(|(_, f)| *f).count();
            let pass_cnt = cases.len() - fail_cnt;
            if total != cases.len()
                || pass != pass_cnt
                || fail != fail_cnt
                || fail != (node_assertion_count(output) + node_case_missing_count(output))
            {
                return None;
            }
            Some(cases)
        }
        "cargo" => {
            let caps: Vec<_> = p.cargo_summary.captures_iter(output).collect();
            if caps.len() != 1 {
                return None;
            }
            let exp_pass: usize = caps[0][1].parse().ok()?;
            let exp_fail: usize = caps[0][2].parse().ok()?;
            let mut cases = Vec::new();
            for cap in p.cargo_row.captures_iter(output) {
                cases.push((cap[1].to_string(), &cap[2] == "FAILED"));
            }
            let fail_cnt = cases.iter().filter(|(_, f)| *f).count();
            let pass_cnt = cases.len() - fail_cnt;
            if exp_pass != pass_cnt || exp_fail != fail_cnt {
                return None;
            }
            Some(cases)
        }
        "go" => {
            let mut packages = BTreeSet::new();
            let mut cases = Vec::new();
            for line in output.lines() {
                if !line.starts_with('{') {
                    continue;
                }
                let Ok(ev) = serde_json::from_str::<Value>(line) else {
                    return None;
                };
                let action = ev.get("Action").and_then(Value::as_str).unwrap_or("");
                if matches!(action, "build-fail" | "skip") || ev.get("FailedBuild").is_some() {
                    return None;
                }
                if let Some(test_name) = ev.get("Test").and_then(Value::as_str) {
                    if let Some(pkg) = ev.get("Package").and_then(Value::as_str) {
                        packages.insert(pkg.to_string());
                    }
                    if matches!(action, "pass" | "fail") {
                        cases.push((test_name.to_string(), action == "fail"));
                    }
                }
            }
            let top_names: BTreeSet<String> = cases
                .iter()
                .map(|(n, _)| n.split('/').next().unwrap_or(n).to_string())
                .collect();
            if packages.len() != 1 || (!expected.is_empty() && top_names != *expected) {
                return None;
            }
            Some(cases)
        }
        _ => None,
    }
}

pub(crate) struct TempWorkspace {
    pub path: PathBuf,
}

impl TempWorkspace {
    pub fn new(parent: &Path, prefix: &str) -> Result<Self, String> {
        static SEQ: AtomicUsize = AtomicUsize::new(0);
        fs::create_dir_all(parent).map_err(|e| e.to_string())?;
        let name = format!(
            "{prefix}{}-{}",
            std::process::id(),
            SEQ.fetch_add(1, Ordering::Relaxed)
        );
        let path = parent.join(name);
        fs::create_dir_all(&path).map_err(|e| e.to_string())?;
        Ok(Self { path })
    }
}

impl Drop for TempWorkspace {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.path);
    }
}

pub(crate) struct DetachedWorktree {
    root: PathBuf,
    pub path: PathBuf,
}

impl DetachedWorktree {
    pub fn create(root: &Path, git_ref: &str, dest: &Path, hooks_dir: &Path) -> Result<Self, String> {
        let hooks = hooks_dir.to_string_lossy().replace('\\', "/");
        let dest_s = dest.to_string_lossy().into_owned();
        git_bytes(
            root,
            &[
                "-c",
                &format!("core.hooksPath={hooks}"),
                "worktree",
                "add",
                "--detach",
                &dest_s,
                git_ref,
            ],
        )?;
        Ok(Self {
            root: root.to_path_buf(),
            path: dest.to_path_buf(),
        })
    }
}

impl Drop for DetachedWorktree {
    fn drop(&mut self) {
        let dest_s = self.path.to_string_lossy().into_owned();
        let _ = git_bytes(&self.root, &["worktree", "remove", "--force", &dest_s]);
        let _ = git_bytes(&self.root, &["worktree", "prune"]);
    }
}

fn run_phase(
    target_root: &Path,
    workspace: &Path,
    commands: &BTreeMap<String, (String, Vec<String>, BTreeSet<String>)>,
    timeout_s: f64,
    expect_fail: bool,
    cargo_target: &Path,
) -> (BTreeMap<String, Option<BTreeSet<String>>>, Value, Option<String>) {
    let mut case_ids: BTreeMap<String, Option<BTreeSet<String>>> = BTreeMap::new();
    let mut runs = Vec::new();
    let mut phase_err: Option<String> = None;

    for (path, (runner, argv, expected)) in commands {
        let (code, output) = run_test_cmd(argv, target_root, workspace, timeout_s, cargo_target);
        let tail: String = if output.len() > 2000 {
            output.chars().rev().take(2000).collect::<String>().chars().rev().collect()
        } else {
            output.clone()
        };
        if code.is_none() {
            runs.push(json!({"file": path, "runner": runner, "exit_code": null, "cause": "timeout", "output": tail}));
            phase_err = Some(format!("{path} timed out"));
            break;
        }
        let code_val = code.expect("checked invariant");
        let broken = syntax_broken(&output);
        let unexec = not_executed(&output);
        let cases = if broken || unexec {
            None
        } else {
            executed(runner, &output, path, expected)
        };
        if expect_fail {
            if let Some(ref c) = cases {
                let fail_codes: &[i32] = match runner.as_str() {
                    "cargo" => &[101],
                    "auto" => &[1, 101],
                    _ => &[1],
                };
                let failed_n = c.iter().filter(|(_, f)| *f).count();
                if failed_n > 0 && fail_codes.contains(&code_val) {
                    let is_missing_symbol = (matches!(runner.as_str(), "pytest" | "unittest" | "auto")
                        && python_missing(&output))
                        || (runner == "node" && node_case_missing_count(&output) > 0);
                    let cause = if is_missing_symbol {
                        "missing-symbol"
                    } else {
                        "assertion"
                    };
                    case_ids.insert(path.clone(), Some(c.iter().map(|(n, _)| n.clone()).collect()));
                    runs.push(json!({"file": path, "runner": runner, "exit_code": code_val, "cause": cause, "executed": c.len(), "failed": failed_n}));
                    continue;
                }
                if failed_n == 0 && code_val == 0 {
                    runs.push(json!({"file": path, "runner": runner, "exit_code": 0, "cause": "passed-on-base"}));
                    phase_err = Some(format!("{path} passed on BASE"));
                    break;
                }
            }
            if !broken && missing_symbol_failure(runner, code_val, &output) {
                case_ids.insert(path.clone(), None);
                runs.push(json!({"file": path, "runner": runner, "exit_code": code_val, "cause": "missing-symbol"}));
                continue;
            }
            runs.push(json!({"file": path, "runner": runner, "exit_code": code_val, "cause": "error", "output": tail}));
            phase_err = Some(format!("{path} did not fail cleanly on BASE (exit {code_val})"));
            break;
        } else {
            if let Some(ref c) = cases {
                let failed_n = c.iter().filter(|(_, f)| *f).count();
                if !c.is_empty() && failed_n == 0 && code_val == 0 {
                    case_ids.insert(path.clone(), Some(c.iter().map(|(n, _)| n.clone()).collect()));
                    runs.push(json!({"file": path, "runner": runner, "exit_code": 0, "executed": c.len(), "passed": c.len()}));
                    continue;
                }
            }
            runs.push(json!({"file": path, "runner": runner, "exit_code": code_val, "output": tail}));
            phase_err = Some(format!("{path} failed on HEAD (exit {code_val})"));
            break;
        }
    }

    let cause = if expect_fail && phase_err.is_none() {
        if runs.iter().any(|r| r.get("cause").and_then(Value::as_str) == Some("missing-symbol")) {
            Some("missing-symbol")
        } else {
            Some("assertion")
        }
    } else {
        None
    };
    let summary = json!({"runs": runs, "cause": cause});
    (case_ids, summary, phase_err)
}

pub fn verify(
    root: &Path,
    base_ref: &str,
    test_cmd: Option<&str>,
    worker: Option<&str>,
    timeout_s: f64,
) -> Value {
    let mut violations: Vec<String> = Vec::new();
    let mut new_tests: Vec<String> = Vec::new();
    let mut base_result = Value::Null;
    let mut head_result = Value::Null;

    let res: Result<(), String> = (|| {
        if !timeout_s.is_finite() || timeout_s <= 0.0 {
            return Err("test timeout must be positive and finite".to_string());
        }
        let resolved = dmb_core::paths::real_path(root);
        let top_b = git_bytes(&resolved, &["rev-parse", "--show-toplevel"])?;
        let top = dmb_core::paths::real_path(Path::new(
            String::from_utf8_lossy(&top_b).trim(),
        ));
        if dmb_core::paths::norm_compare_key(&resolved) != dmb_core::paths::norm_compare_key(&top) {
            return Err("--root must be the Git worktree root".to_string());
        }
        let frozen = load_frozen(&resolved, worker)?;
        violations.extend(edited_tests(&resolved, &frozen, "frozen-test-edited"));
        if !violations.is_empty() {
            return Ok(());
        }
        let base_sha = String::from_utf8_lossy(&git_bytes(
            &resolved,
            &["rev-parse", "--verify", "--end-of-options", &format!("{base_ref}^{{commit}}")],
        )?)
        .trim()
        .to_string();
        if !git_bytes(&resolved, &["ls-files", "--unmerged", "-z"])?.is_empty() {
            return Err("unmerged index".to_string());
        }
        let mut changed = git_paths(&git_bytes(
            &resolved,
            &["diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", &base_sha, "--"],
        )?);
        changed.extend(git_paths(&git_bytes(
            &resolved,
            &["ls-files", "--others", "--exclude-standard", "-z"],
        )?));

        let mut tests: BTreeMap<String, Vec<u8>> = BTreeMap::new();
        for p in changed.iter().filter(|p| is_test(p)) {
            if path_at(&resolved, p)?.exists() {
                tests.insert(p.clone(), read_test(&resolved, p)?);
            }
        }
        new_tests = tests.keys().cloned().collect();
        if tests.is_empty() {
            let has_non_doc = changed.iter().any(|p| {
                let ext = Path::new(p)
                    .extension()
                    .and_then(|e| e.to_str())
                    .map(|s| s.to_ascii_lowercase())
                    .unwrap_or_default();
                !is_scratch(p) && !is_test(p) && !matches!(ext.as_str(), "md" | "rst" | "adoc")
            });
            if has_non_doc {
                violations.push(
                    "no-new-tests: non-test changes have no added or modified tests".to_string(),
                );
            }
            return Ok(());
        }
        let override_words = match test_cmd {
            Some(c) => Some(command_words(c)?),
            None => None,
        };
        let mut commands = BTreeMap::new();
        for (p, data) in &tests {
            if let Some(cmd) = command_for(&resolved, p, data, override_words.as_deref())? {
                commands.insert(p.clone(), cmd);
            }
        }
        if commands.is_empty() {
            violations.push("no-new-tests: no runnable changed test files".to_string());
            return Ok(());
        }
        let tmp_parent = path_at(&resolved, ".scratch/tmp")?;
        let ws = TempWorkspace::new(&tmp_parent, "f2p-")?;
        let hooks = ws.path.join("no-hooks");
        fs::create_dir_all(&hooks).map_err(|e| e.to_string())?;
        let red_cases = {
            let checkout_dir = ws.path.join("base");
            let wt = DetachedWorktree::create(&resolved, &base_sha, &checkout_dir, &hooks)?;
            for (p, data) in &tests {
                let dest = path_at(&wt.path, p)?;
                if let Some(parent) = dest.parent() {
                    fs::create_dir_all(parent).map_err(|e| e.to_string())?;
                }
                fs::write(&dest, data).map_err(|e| e.to_string())?;
            }
            let (rc, summary, err) = run_phase(
                &wt.path,
                &ws.path,
                &commands,
                timeout_s,
                true,
                &wt.path.join(".f2p-cargo-target"),
            );
            base_result = summary;
            if let Some(e) = err {
                violations.push(format!("base-not-clean-failure: {e}"));
                None
            } else {
                Some(rc)
            }
        };
        if let Some(red_cases) = red_cases {
            let (green_cases, summary, err) = run_phase(
                &resolved,
                &ws.path,
                &commands,
                timeout_s,
                false,
                &ws.path.join("head-cargo-target"),
            );
            head_result = summary;
            if let Some(e) = err {
                violations.push(format!("head-not-pass: {e}"));
            } else if red_cases.iter().any(|(p, r)| {
                r.is_some() && green_cases.get(p).and_then(|g| g.as_ref()) != r.as_ref()
            }) {
                violations.push(
                    "test-selection-changed: BASE and HEAD executed different test cases".to_string(),
                );
            }
        }
        violations.extend(edited_tests(&resolved, &frozen, "frozen-test-edited"));
        let non_frozen: BTreeMap<String, String> = tests
            .iter()
            .filter(|(p, _)| !frozen.contains_key(*p))
            .map(|(p, d)| (p.clone(), sha256_hex(d)))
            .collect();
        violations.extend(edited_tests(
            &resolved,
            &non_frozen,
            "test-edited-during-verify",
        ));
        Ok(())
    })();

    if let Err(e) = res {
        violations.push(format!("f2p-error: {e}"));
    }
    let ok = violations.is_empty();
    json!({
        "ok": ok,
        "violations": violations,
        "new_tests": new_tests,
        "base_result": base_result,
        "head_result": head_result,
    })
}

pub fn run(args: &[String]) -> ExitCode {
    let options = if args.first().is_some_and(|a| matches!(a.as_str(), "freeze" | "verify")) { &args[1..] } else { args };
    if let Some(code) = dmb_gate_base::util::gate_args("f2p", options, "dmb gate f2p <verify|freeze> [--root DIR] [--base REF] [--test-cmd CMD] [--worker ID] [--timeout SECONDS] [--json]", &["--json"], &["--root", "--base", "--test-cmd", "--worker", "--timeout"], 0, false, false) { return code; }
    let Some(action) = args.first().map(String::as_str) else {
        eprintln!("Usage: dmb-gate f2p <verify|freeze> --root DIR ...");
        return ExitCode::from(2);
    };
    let mut root = PathBuf::from(".");
    let mut base = String::new();
    let mut test_cmd: Option<String> = None;
    let mut worker: Option<String> = None;
    let mut timeout: f64 = 60.0;
    let mut as_json = false;

    let mut i = 1;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--base" if i + 1 < args.len() => {
                base = args[i + 1].clone();
                i += 2;
            }
            "--test-cmd" if i + 1 < args.len() => {
                test_cmd = Some(args[i + 1].clone());
                i += 2;
            }
            "--worker" if i + 1 < args.len() => {
                worker = Some(args[i + 1].clone());
                i += 2;
            }
            "--timeout" if i + 1 < args.len() => {
                timeout = args[i + 1].parse().unwrap_or(60.0);
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            _ => i += 1,
        }
    }

    let result = match action {
        "freeze" => {
            let Some(w) = worker.as_deref() else {
                eprintln!("f2p freeze requires --worker");
                return ExitCode::from(2);
            };
            match freeze(&dmb_core::paths::real_path(&root), w) {
                Ok(v) => v,
                Err(e) => json!({"ok": false, "violations": [format!("f2p-error: {e}")]}),
            }
        }
        "verify" => {
            if base.is_empty() {
                eprintln!("f2p verify requires --base");
                return ExitCode::from(2);
            }
            verify(&root, &base, test_cmd.as_deref(), worker.as_deref(), timeout)
        }
        other => {
            eprintln!("dmb-gate f2p: unknown subcommand '{other}' (expected verify or freeze)");
            return ExitCode::from(2);
        }
    };
    let ok = result.get("ok").and_then(Value::as_bool).unwrap_or(false);
    if as_json {
        println!("{}", serde_json::to_string(&result).expect("valid json"));
    } else if ok {
        if action == "freeze" {
            println!("f2p: frozen {}", result.get("path").and_then(Value::as_str).unwrap_or(""));
        } else {
            println!("f2p: ok");
        }
    } else if let Some(viols) = result.get("violations").and_then(Value::as_array) {
        for v in viols {
            if let Some(s) = v.as_str() {
                eprintln!("{s}");
            }
        }
    }
    if ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_cargo_pytest_node_and_go_test_outputs() {
        let cargo_out = "running 2 tests\ntest alpha ... ok\ntest beta ... FAILED\n\ntest result: FAILED. 1 passed; 1 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.01s\n";
        let c = executed("cargo", cargo_out, "tests/a.rs", &BTreeSet::new()).unwrap();
        assert_eq!(c, vec![("alpha".into(), false), ("beta".into(), true)]);

        let pytest_out = "tests/test_x.py::test_ok PASSED [ 50%]\ntests/test_x.py::test_bad FAILED [100%]\n=== 1 failed, 1 passed in 0.04s ===\n";
        let p = executed("pytest", pytest_out, "tests/test_x.py", &BTreeSet::new()).unwrap();
        assert_eq!(p, vec![("test_ok".into(), false), ("test_bad".into(), true)]);

        let node_out = "TAP version 13\nok 1 - adds\nnot ok 2 - fails\n  ---\n  code: 'ERR_ASSERTION'\n  ...\n# tests 2\n# pass 1\n# fail 1\n# cancelled 0\n# skipped 0\n# todo 0\n";
        let n = executed("node", node_out, "a.test.mjs", &BTreeSet::new()).unwrap();
        assert_eq!(n, vec![("adds".into(), false), ("fails".into(), true)]);

        assert!(is_test("tests/foo.rs"));
        assert!(is_test("pkg/a_test.go"));
        assert!(is_test("src/util.test.ts"));
        assert!(!is_test(".scratch/test_x.py"));
    }

    #[test]
    fn freeze_creates_receipt_and_blocks_duplicate_or_edited_tests() {
        let repo = dmb_gate_base::testing::TestRepo::new("f2p-freeze");
        git_bytes(&repo.0, &["init", "-q", "-b", "main"]).unwrap();
        fs::write(repo.0.join("test_a.py"), "def test_one(): assert True\n").unwrap();
        let res = freeze(&repo.0, "w1").unwrap();
        assert_eq!(res["ok"], true);
        // Second freeze for same worker refuses overwrite
        assert!(freeze(&repo.0, "w1").is_err());
        let digests = load_frozen(&repo.0, Some("w1")).unwrap();
        assert!(edited_tests(&repo.0, &digests, "frozen-test-edited").is_empty());
        fs::write(repo.0.join("test_a.py"), "def test_one(): assert False\n").unwrap();
        let viols = edited_tests(&repo.0, &digests, "frozen-test-edited");
        assert_eq!(viols, vec!["frozen-test-edited: test_a.py"]);
    }
}
