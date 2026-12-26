use dmb_gate_base::util::{json_escape, normalize_rel, parallel_map, walk_files, SKIP_DIRS};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

const SCAN_EXTS: &[&str] = &[
    "py", "go", "rs", "cs", "fs", "ts", "tsx", "js", "jsx", "mjs", "java", "kt", "c", "cc",
    "cxx", "cpp", "h", "hpp", "zig", "sql",
];

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct PerfFinding {
    pub rule_id: &'static str,
    pub severity: &'static str,
    pub file: String,
    pub line: usize,
    pub message: &'static str,
}

fn is_test_path(rel: &str) -> bool {
    let low = rel.to_ascii_lowercase();
    low.contains("/tests/")
        || low.contains("/test/")
        || low.starts_with("test_")
        || low.contains("/test_")
        || low.contains("_test.")
        || low.contains(".test.")
        || low.contains(".spec.")
}

pub fn scan_text(rel: &str, text: &str) -> Vec<PerfFinding> {
    let mut out = Vec::new();
    let ext = Path::new(rel)
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();

    if matches!(ext.as_str(), "ts" | "tsx" | "js" | "jsx" | "mjs") {
        scan_js_perf(rel, text, &ext, &mut out);
    }

    let mut in_async_py = false;
    let mut async_indent = 0usize;
    let mut loop_indent: Option<usize> = None;
    for (idx, raw) in text.lines().enumerate() {
        let ln = idx + 1;
        let trim = raw.trim();
        if trim.is_empty() || trim.starts_with('#') || trim.starts_with("//") || trim.starts_with('*') {
            continue;
        }
        let low = trim.to_ascii_lowercase();
        let indent = raw.len() - raw.trim_start().len();

        // Line-based high-scale rules
        if ext == "go" && (trim.contains("gin-contrib/gzip") || trim.contains("gzip.Gzip(")) {
            out.push(PerfFinding {
                rule_id: "PERF-GO-001",
                severity: "high",
                file: rel.to_string(),
                line: ln,
                message: "gin-contrib/gzip allocates ~1 MB flate writer before DB wait; prefer gzhttp.",
            });
        }
        if ext == "py" && trim.contains("statement_cache_size=0") && !text.contains("name=") {
            out.push(PerfFinding {
                rule_id: "PERF-PY-001",
                severity: "high",
                file: rel.to_string(),
                line: ln,
                message: "asyncpg statement_cache_size=0 forces re-planning unless named prepared statements are used.",
            });
        }
        if matches!(ext.as_str(), "cs" | "fs")
            && trim.contains("new GZipStream(")
            && !trim.contains("leaveOpen")
        {
            out.push(PerfFinding {
                rule_id: "PERF-NET-001",
                severity: "high",
                file: rel.to_string(),
                line: ln,
                message: "GZipStream without leaveOpen: true closes backing MemoryStream.",
            });
        }
        let is_pattern_def = trim.contains("re.compile(") || trim.contains("low.contains(");
        if !is_pattern_def
            && low.contains("pragma")
            && low.contains("mmap_size")
            && !low.contains("mmap_size = 0")
            && !low.contains("mmap_size=0")
            && !low.contains("mmap_size={")
        {
            out.push(PerfFinding {
                rule_id: "PERF-SQLITE-001",
                severity: "high",
                file: rel.to_string(),
                line: ln,
                message: "SQLite mmap_size > 0 adds WAL-index probe overhead; prefer mmap_size=0.",
            });
        }
        if !is_pattern_def && low.contains("pragma") && low.contains("synchronous") && low.contains("full") {
            out.push(PerfFinding {
                rule_id: "PERF-SQLITE-002",
                severity: "medium",
                file: rel.to_string(),
                line: ln,
                message: "SQLite synchronous=FULL fsyncs every commit; use synchronous=NORMAL in WAL mode.",
            });
        }
        if !is_pattern_def && low.contains("select ") && low.contains(" limit ") && low.contains(" offset ") {
            out.push(PerfFinding {
                rule_id: "PERF-DB-002",
                severity: "medium",
                file: rel.to_string(),
                line: ln,
                message: "SQL OFFSET pagination scans O(N) skipped rows; prefer keyset pagination.",
            });
        }
        if matches!(ext.as_str(), "cpp" | "cc" | "cxx" | "hpp" | "h")
            && trim.contains("std::unordered_map<")
        {
            out.push(PerfFinding {
                rule_id: "PERF-CPP-001",
                severity: "medium",
                file: rel.to_string(),
                line: ln,
                message: "std::unordered_map allocates per-node heap entries; prefer flat hash maps.",
            });
        }

        // Python structural hot-path checks (async blocking & N+1 / await-in-loop)
        if ext == "py" {
            if trim.starts_with("async def ") {
                in_async_py = true;
                async_indent = indent;
            } else if (trim.starts_with("def ") || trim.starts_with("class ")) && indent <= async_indent {
                in_async_py = false;
            }
            if trim.starts_with("for ") || trim.starts_with("async for ") || trim.starts_with("while ") {
                loop_indent = Some(indent);
            } else if let Some(li) = loop_indent {
                if indent <= li {
                    loop_indent = None;
                }
            }
            if in_async_py
                && (trim.contains("time.sleep(")
                    || trim.contains("subprocess.run(")
                    || trim.contains("requests.get(")
                    || trim.contains("requests.post("))
            {
                out.push(PerfFinding {
                    rule_id: "PERF-ASYNC-001",
                    severity: "high",
                    file: rel.to_string(),
                    line: ln,
                    message: "Blocking sync call inside `async def` stalls the event loop.",
                });
            }
            if let Some(li) = loop_indent {
                if indent > li {
                    let is_py_db = (trim.contains(".execute(")
                        || trim.contains(".fetch(")
                        || trim.contains(".fetchrow(")
                        || trim.contains(".fetchval(")
                        || trim.contains(".find_one(")
                        || trim.contains(".find_unique(")
                        || trim.contains(".scalar(")
                        || trim.contains(".scalars("))
                        && !trim.contains("executemany(")
                        && !is_pattern_def;
                    if is_py_db {
                        out.push(PerfFinding {
                            rule_id: "PERF-DB-001",
                            severity: "high",
                            file: rel.to_string(),
                            line: ln,
                            message: "Database/ORM query inside a loop triggers N+1 round trips; batch with `ANY($1)` or `IN (...)`.",
                        });
                    } else if trim.contains("await ")
                        && !trim.contains(".sleep(")
                        && !trim.contains(".wait_closed(")
                        && !trim.contains(".drain(")
                        && !trim.contains(".aclose(")
                        && !trim.contains(".close(")
                        && !is_pattern_def
                    {
                        out.push(PerfFinding {
                            rule_id: "PERF-ASYNC-002",
                            severity: "high",
                            file: rel.to_string(),
                            line: ln,
                            message: "Serial `await` inside loop causes N+1 latency waterfall; batch IDs or bound concurrency.",
                        });
                    }
                }
            }
        }
    }
    out
}

fn invoked_in_place(mut expr: tree_sitter::Node<'_>, source: &str, db: bool) -> bool {
    while let Some(wrapper) = expr.parent().filter(|p| js_runtime_operand(*p) == Some(expr)) {
        expr = wrapper;
    }
    let Some(parent) = expr.parent() else { return false };
    if parent.child_by_field_name("function") == Some(expr) {
        return true;
    }
    if !db || parent.kind() != "arguments" || js_child(parent, false) != Some(expr) {
        return false;
    }
    parent.parent()
        .and_then(js_call_property)
        .is_some_and(|method| matches!(&source[method.byte_range()],
            "forEach" | "map" | "flatMap" | "filter" | "reduce" | "reduceRight"
            | "some" | "every" | "find" | "findIndex" | "sort"))
}

fn inside_js_loop(mut node: tree_sitter::Node<'_>, source: &str, db: bool) -> bool {
    while let Some(parent) = node.parent() {
        match parent.kind() {
            "while_statement" | "do_statement" => return true,
            "for_statement" if parent.child_by_field_name("initializer") != Some(node) => return true,
            "for_in_statement" if parent.child_by_field_name("left") == Some(node)
                || parent.child_by_field_name("body") == Some(node) => return true,
            "arrow_function" | "function_expression" | "function_declaration"
            | "method_definition" | "generator_function" | "generator_function_declaration" => {
                if !invoked_in_place(parent, source, db) {
                    return false;
                }
            }
            _ => {}
        }
        node = parent;
    }
    false
}

fn js_child(node: tree_sitter::Node<'_>, only: bool) -> Option<tree_sitter::Node<'_>> {
    let mut cursor = node.walk();
    let mut children = node.named_children(&mut cursor).filter(|n| !n.is_extra());
    let first = children.next()?;
    (!only || children.next().is_none()).then_some(first)
}

fn js_runtime_operand(node: tree_sitter::Node<'_>) -> Option<tree_sitter::Node<'_>> {
    if node.has_error() {
        return None;
    }
    match node.kind() {
        "parenthesized_expression" | "non_null_expression" => js_child(node, true),
        "as_expression" | "satisfies_expression" => js_child(node, false),
        "type_assertion" | "instantiation_expression" => {
            let mut cursor = node.walk();
            let mut runtime = node.named_children(&mut cursor)
                .filter(|child| !child.is_extra() && child.kind() != "type_arguments");
            runtime.next().filter(|_| runtime.next().is_none())
        }
        _ => None,
    }
}

fn js_expression(mut node: tree_sitter::Node<'_>) -> tree_sitter::Node<'_> {
    while !node.has_error() {
        let inner = match node.kind() {
            "statement_block" | "expression_statement" | "return_statement" => js_child(node, true),
            _ => js_runtime_operand(node),
        };
        let Some(inner) = inner else { break };
        node = inner;
    }
    node
}

fn ordinary_arguments(node: tree_sitter::Node<'_>) -> Option<tree_sitter::Node<'_>> {
    node.child_by_field_name("arguments").filter(|args| args.kind() == "arguments")
}

fn timer_executor<'a>(value: tree_sitter::Node<'a>, source: &str) -> Option<(tree_sitter::Node<'a>, tree_sitter::Node<'a>)> {
    let constructor = value.child_by_field_name("constructor")?;
    if js_identifier(js_expression(constructor), source).as_deref() != Some("Promise") {
        return None;
    }
    let executor = js_expression(js_child(ordinary_arguments(value)?, true)?);
    if !matches!(executor.kind(), "arrow_function" | "function_expression") {
        return None;
    }
    let resolve = if let Some(param) = executor.child_by_field_name("parameter") {
        plain_timer_parameter(param)?
    } else {
        let params = executor.child_by_field_name("parameters")?;
        let mut cursor = params.walk();
        let mut bindings = params.named_children(&mut cursor).filter(|n| !n.is_extra());
        let resolve = plain_timer_parameter(bindings.next()?)?;
        let name = js_identifier(resolve, source)?;
        if !bindings.all(|param| distinct_timer_parameter(param, &name, source)) {
            return None;
        }
        resolve
    };
    let call = js_expression(executor.child_by_field_name("body")?);
    let callee = js_identifier(js_expression(call.child_by_field_name("function")?), source)?;
    timer_wrapper_bindings(executor, &callee, source).then_some((resolve, call))
}

fn js_identifier<'a>(node: tree_sitter::Node<'_>, source: &'a str) -> Option<std::borrow::Cow<'a, str>> {
    if node.kind() != "identifier" {
        return None;
    }
    let text = &source[node.byte_range()];
    if !text.contains('\\') {
        return Some(std::borrow::Cow::Borrowed(text));
    }
    let mut decoded = String::with_capacity(text.len());
    let mut rest = text;
    while let Some((prefix, escape)) = rest.split_once('\\') {
        decoded.push_str(prefix);
        let unicode = escape.strip_prefix('u')?;
        let (hex, tail) = if let Some(braced) = unicode.strip_prefix('{') {
            braced.split_once('}')?
        } else {
            unicode.split_at_checked(4)?
        };
        decoded.push(char::from_u32(u32::from_str_radix(hex, 16).ok()?)?);
        rest = tail;
    }
    decoded.push_str(rest);
    Some(std::borrow::Cow::Owned(decoded))
}

fn plain_timer_parameter(param: tree_sitter::Node<'_>) -> Option<tree_sitter::Node<'_>> {
    inert_timer_parameter(param).filter(|binding| {
        param.kind() != "rest_pattern"
            && param.child_by_field_name("pattern").is_none_or(|p| p.kind() != "rest_pattern")
            && binding.kind() == "identifier"
    })
}

fn inert_timer_parameter(mut param: tree_sitter::Node<'_>) -> Option<tree_sitter::Node<'_>> {
    if matches!(param.kind(), "required_parameter" | "optional_parameter") {
        if param.child_by_field_name("value").is_some() {
            return None;
        }
        param = param.child_by_field_name("pattern")?;
    }
    if param.kind() == "rest_pattern" {
        param = js_child(param, true)?;
    }
    (param.kind() == "identifier").then_some(param)
}

fn distinct_timer_parameter(param: tree_sitter::Node<'_>, resolve: &str, source: &str) -> bool {
    inert_timer_parameter(param).and_then(|binding| js_identifier(binding, source))
        .is_some_and(|name| name != resolve)
}

fn timer_wrapper_bindings(callback: tree_sitter::Node<'_>, resolve: &str, source: &str) -> bool {
    let distinct = |node: tree_sitter::Node<'_>| js_identifier(node, source).is_some_and(|name| name != resolve);
    if callback.child_by_field_name("name").is_some_and(|name| !distinct(name)) {
        return false;
    }
    let unshadowed = |node| distinct_timer_parameter(node, resolve, source);
    if let Some(param) = callback.child_by_field_name("parameter") {
        return unshadowed(param);
    }
    let Some(params) = callback.child_by_field_name("parameters") else { return false };
    let mut cursor = params.walk();
    let mut bindings = params.named_children(&mut cursor).filter(|n| !n.is_extra());
    bindings.all(unshadowed)
}

fn resolves_only(callback: tree_sitter::Node<'_>, resolve: &str, source: &str, forwards_value: bool) -> bool {
    let callback = js_expression(callback);
    if callback.kind() == "identifier" {
        return !forwards_value && js_identifier(callback, source).is_some_and(|name| name == resolve);
    }
    if !matches!(callback.kind(), "arrow_function" | "function_expression") {
        return false;
    }
    if !timer_wrapper_bindings(callback, resolve, source) {
        return false;
    }
    let Some(call) = callback.child_by_field_name("body").map(js_expression) else { return false };
    call.kind() == "call_expression"
        && call.child_by_field_name("function").and_then(|f| js_identifier(js_expression(f), source))
            .is_some_and(|name| name == resolve)
        && ordinary_arguments(call).is_some_and(|args| js_child(args, false).is_none())
}

fn pure_timer_promise(value: tree_sitter::Node<'_>, source: &str) -> bool {
    let Some((resolve, call)) = timer_executor(value, source) else { return false };
    let Some(timer) = call.child_by_field_name("function") else { return false };
    let timer_name = js_identifier(js_expression(timer), source);
    let (max_args, forwards_value) = match timer_name.as_deref() {
        Some("setTimeout") => (2, false),
        Some("requestAnimationFrame") => (1, true),
        _ => return false,
    };
    let Some(args) = ordinary_arguments(call) else { return false };
    let Some(callback) = js_child(args, false) else { return false };
    let Some(resolve) = js_identifier(resolve, source) else { return false };
    if !resolves_only(callback, &resolve, source, forwards_value) {
        return false;
    }
    let mut cursor = args.walk();
    let mut remaining = args.named_children(&mut cursor).filter(|n| !n.is_extra()).skip(1);
    remaining.by_ref().take(max_args - 1).all(pure_timer_arguments) && remaining.next().is_none()
}

fn erased_timer_subtree(node: tree_sitter::Node<'_>) -> bool {
    node.parent().is_some_and(|parent| match parent.kind() {
        "as_expression" | "satisfies_expression" => node.is_named() && !node.is_extra()
            && js_child(parent, false) != Some(node),
        "type_assertion" | "instantiation_expression" => node.kind() == "type_arguments",
        "arrow_function" | "function_expression" => matches!(node.kind(), "type_annotation" | "type_parameters"),
        _ => false,
    })
}

fn pure_timer_arguments(args: tree_sitter::Node<'_>) -> bool {
    let mut cursor = args.walk();
    loop {
        let node = cursor.node();
        let skip_children = if node.kind() == "formal_parameters" {
            let mut params = node.walk();
            if !node.named_children(&mut params).filter(|n| !n.is_extra())
                .all(|param| inert_timer_parameter(param).is_some()) {
                return false;
            }
            true
        } else {
            erased_timer_subtree(node)
        };
        if node.is_missing() || node.is_error() || node.kind() == "delete" || (!skip_children && node.is_named() && !node.is_extra()
            && !matches!(node.kind(), "arguments" | "identifier" | "property_identifier"
                | "number" | "string" | "string_fragment" | "escape_sequence" | "template_string"
                | "template_substitution" | "true" | "false" | "null" | "undefined" | "this"
                | "parenthesized_expression" | "unary_expression" | "binary_expression"
                | "ternary_expression" | "member_expression" | "subscript_expression"
                | "arrow_function" | "function_expression" | "statement_block"
                | "expression_statement" | "return_statement" | "as_expression" | "satisfies_expression"
                | "type_assertion" | "non_null_expression" | "instantiation_expression")) {
            return false;
        }
        if !skip_children && cursor.goto_first_child() {
            continue;
        }
        while !cursor.goto_next_sibling() {
            if !cursor.goto_parent() {
                return true;
            }
        }
    }
}

fn js_direct_timer(call: tree_sitter::Node<'_>, callee: tree_sitter::Node<'_>, source: &str) -> bool {
    matches!(js_identifier(js_expression(callee), source).as_deref(),
        Some("sleep" | "setTimeout" | "requestAnimationFrame"))
        && ordinary_arguments(call).is_some_and(pure_timer_arguments)
}

fn extends_js_call(node: tree_sitter::Node<'_>) -> bool {
    node.parent().is_some_and(|parent| match parent.kind() {
        "call_expression" => parent.child_by_field_name("function") == Some(node),
        "member_expression" | "subscript_expression" => parent.child_by_field_name("object") == Some(node),
        _ => false,
    })
}

fn js_timer(value: tree_sitter::Node<'_>, source: &str) -> bool {
    let value = js_expression(value);
    match value.kind() {
        "null" => true,
        "call_expression" => value.child_by_field_name("function")
            .is_some_and(|callee| js_direct_timer(value, callee, source)),
        "new_expression" => pure_timer_promise(value, source),
        _ => false,
    }
}

fn serial_js_await(node: tree_sitter::Node<'_>, source: &str) -> bool {
    match node.kind() {
        "await_expression" => js_child(node, false).is_some_and(|v| !js_timer(v, source)),
        "call_expression" if node.child_by_field_name("function").is_some_and(|n| &source[n.byte_range()] == "await") => {
            let Some(operand) = ordinary_arguments(node).and_then(|args| js_child(args, true)) else { return true };
            if let Some(call) = node.parent().filter(|parent| parent.kind() == "call_expression"
                && parent.child_by_field_name("function") == Some(node))
            {
                return extends_js_call(call) || !js_direct_timer(call, operand, source);
            }
            extends_js_call(node) || !js_timer(operand, source)
        }
        _ => false,
    }
}

fn js_call_property(node: tree_sitter::Node<'_>) -> Option<tree_sitter::Node<'_>> {
    let callee = js_expression(node.child_by_field_name("function")?);
    callee.child_by_field_name("property")
}

fn js_db_call(node: tree_sitter::Node<'_>, source: &str) -> bool {
    js_call_property(node).is_some_and(|method| matches!(&source[method.byte_range()],
            "query" | "execute" | "findUnique" | "findFirst" | "findMany" | "findOne"))
}

fn report_js_loop_hit(out: &mut Vec<PerfFinding>, rel: &str, line: usize, db: bool) {
    let (rule_id, message) = if db {
        ("PERF-DB-001", "Database/ORM query inside loop triggers N+1 round trips; batch queries.")
    } else {
        ("PERF-ASYNC-002", "Serial `await` inside loop causes latency waterfall; batch or bound concurrency.")
    };
    if let Some(last) = out.last_mut().filter(|last| last.line == line) {
        if db {
            last.rule_id = rule_id;
            last.message = message;
        }
    } else {
        out.push(PerfFinding { rule_id, severity: "high", file: rel.to_string(), line, message });
    }
}

fn scan_js_perf(rel: &str, text: &str, ext: &str, out: &mut Vec<PerfFinding>) {
    if !text.contains("for") && !text.contains("while") {
        return;
    }
    let language = match ext {
        "ts" => tree_sitter_typescript::LANGUAGE_TYPESCRIPT,
        "tsx" => tree_sitter_typescript::LANGUAGE_TSX,
        _ => tree_sitter_javascript::LANGUAGE,
    };
    let mut parser = tree_sitter::Parser::new();
    parser.set_language(&language.into()).expect("compatible pinned JS grammar");
    let Some(tree) = parser.parse(text, None) else { return };
    let mut cursor = tree.walk();
    loop {
        let node = cursor.node();
        let db = node.kind() == "call_expression" && js_db_call(node, text);
        let serial = serial_js_await(node, text);
        if (db || serial) && inside_js_loop(node, text, db) {
            report_js_loop_hit(out, rel, node.start_position().row + 1, db);
        }
        if cursor.goto_first_child() {
            continue;
        }
        while !cursor.goto_next_sibling() {
            if !cursor.goto_parent() {
                return;
            }
        }
    }
}

pub fn run(args: &[String]) -> ExitCode {
    if let Some(code) = dmb_gate_base::util::gate_args("perf", args, "dmb gate perf [--root DIR] [--files PATH...] [--fail-on-high] [--include-tests] [--json]", &["--fail-on-high", "--include-tests", "--json"], &["--root"], 0, true, false) { return code; }
    let mut root = PathBuf::from(".");
    let mut fail_on_high = false;
    let mut as_json = false;
    let mut include_tests = false;
    let mut explicit_files: Vec<String> = Vec::new();

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--fail-on-high" => {
                fail_on_high = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            "--include-tests" => {
                include_tests = true;
                i += 1;
            }
            "--files" => {
                i += 1;
                while i < args.len() && !args[i].starts_with("--") {
                    explicit_files.push(args[i].clone());
                    i += 1;
                }
            }
            _ => i += 1,
        }
    }
    let root = dmb_core::paths::real_path(&root);
    let targets: Vec<PathBuf> = if !explicit_files.is_empty() {
        explicit_files
            .into_iter()
            .map(|f| {
                let p = PathBuf::from(&f);
                let joined = if p.is_absolute() { p } else { root.join(p) };
                dmb_core::paths::real_path(&joined)
            })
            .filter(|p| p.is_file())
            .collect()
    } else {
        walk_files(&root, Some(SCAN_EXTS), SKIP_DIRS)
            .into_iter()
            .filter(|p| include_tests || !is_test_path(&normalize_rel(&root, p)))
            .collect()
    };

    let per_file = parallel_map(&targets, |p| {
        let rel = normalize_rel(&root, p);
        let Ok(txt) = fs::read_to_string(p) else {
            return Vec::new();
        };
        scan_text(&rel, &txt)
    });
    let mut findings: Vec<PerfFinding> = per_file.into_iter().flatten().collect();
    findings.sort_by(|a, b| a.file.cmp(&b.file).then_with(|| a.line.cmp(&b.line)));

    if as_json {
        let items: Vec<String> = findings
            .iter()
            .map(|f| {
                format!(
                    "{{\"rule_id\":{},\"severity\":{},\"file\":{},\"line\":{},\"message\":{}}}",
                    json_escape(f.rule_id),
                    json_escape(f.severity),
                    json_escape(&f.file),
                    f.line,
                    json_escape(f.message)
                )
            })
            .collect();
        println!(
            "{{\"engine\":\"rust-parallel\",\"files\":{},\"findings\":[{}]}}",
            targets.len(),
            items.join(",")
        );
    } else {
        println!(
            "dmb-gate perf: scanned {} files, {} findings",
            targets.len(),
            findings.len()
        );
        for f in &findings {
            println!(
                "  [{}] {} {}:{} - {}",
                f.severity.to_ascii_uppercase(),
                f.rule_id,
                f.file,
                f.line,
                f.message
            );
        }
    }

    if fail_on_high && findings.iter().any(|f| f.severity == "high") {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn js_perf_ignores_trivia_but_checks_arguments_and_repeated_conditions() {
        let source = r#"async function run(urls) {
  for (const url of urls) {
    await /* pacing */ new Promise(resolve => setTimeout((resolve), 5));
    await (new Promise(/* executor */ function (resolve) { setTimeout(/* delay */ resolve, 1000 / 60); }));
    await new Promise((/* param */ resolve) => { requestAnimationFrame(() => ((resolve))()); });
    await sleep(fetch(url));
    await sleep(1, fetch(url));
    await setTimeout(() => fetch(url), 10);
    await new Promise(resolve => setTimeout((resolve), fetch(url)));
  }
  while (await fetch('/next')) {}
  do {} while (await fetch('/more'));
  for (let n = await fetch('/once'); await fetch('/test'); n++) {}
  for (const id of await fetch('/once')) {}
  for (let n = await fetch('/init'); n < 3; n++) {}
}"#;
        for path in ["jobs.js", "jobs.ts", "jobs.tsx"] {
            let hits = scan_text(path, source);
            assert_eq!(hits.iter().map(|f| f.line).collect::<Vec<_>>(), [6, 7, 8, 9, 11, 12, 13], "{path}: {hits:?}");
        }
    }

    #[test]
    fn js_perf_recognizes_timer_executors_without_hiding_side_effects() {
        let source = r#"async function run(urls) {
  for (const url of urls) {
    await new Promise(function (resolve) { setTimeout(resolve, 5); });
    await new Promise(resolve => setTimeout(resolve, 1000 / 60));
    await (new Promise(resolve => setTimeout(resolve, 5)));
    await new Promise(resolve => setTimeout(resolve, fetch(url)));
    await new Promise(resolve => { setTimeout(resolve, 5); fetch(url); });
    await (new Promise(resolve => setTimeout(resolve, 5))).then(() => fetch(url));
    await new Promise(ok => setTimeout(/* callback */ (() => ((ok))()), (10 + step) * 2));
    await new Promise(function (ok) { requestAnimationFrame(function () { return (ok)(); }); });
    await new Promise(ok => setTimeout(() => ok(fetch(url)), 10));
    await new Promise(ok => setTimeout(() => { fetch(url); ok(); }, 10));
    await new Promise(ok => setTimeout(() => ok(), fetch(url)));
    await new Promise(ok => setTimeout(() => ok(123), 5));
    await new Promise(ok => setTimeout(ok, 5, 123));
    await new Promise((ok, reject, init = fetch(url)) => setTimeout(ok, 5));
    await new Promise(ok => setTimeout(() => ok(/* no payload */), 5));
    await new Promise(ok => setTimeout(function (_unused) { return ok(); }, 5));
    await new Promise(function (ok, ...unused) { setTimeout(() => ok(), 5); });
    await new Promise(ok => setTimeout(ok, (state.n += 1)));
    await new Promise(ok => setTimeout(ok, delete state.n));
    await new Promise(ok => setTimeout(function (ok) { return ok(); }, 5));
    await new Promise(ok => setTimeout(function ok() { return ok(); }, 5));
    await new Promise(ok => setTimeout((unused = fetch(url)) => ok(), 5));
  }
  for (const { id = await fetch('/fill') } of urls) {}
  for (const item of await fetch('/snapshot')) {}
}"#;
        for path in ["jobs.js", "jobs.ts", "jobs.tsx"] {
            let hits = scan_text(path, source);
            assert_eq!(hits.iter().map(|f| f.line).collect::<Vec<_>>(), [6, 7, 8, 11, 12, 13, 14, 15, 16, 20, 21, 22, 23, 24, 26], "{path}: {hits:?}");
        }
    }

    #[test]
    fn js_perf_keeps_implicit_timer_payloads_visible() {
        let source = r#"async function pace(items) {
  for (const item of items) {
    await new Promise(ok => setTimeout(() => ok``, 5));
    await new Promise(ok => setTimeout(ok, ...[5, 123]));
    await new Promise(ok => setTimeout(() => ok(...[]), 5));
    await sleep`5`;
    await new Promise(ok => setTimeout(() => ok(), 5));
  }
}"#;
        for path in ["timer.js", "timer.ts", "timer.tsx"] {
            let hits = scan_text(path, source);
            assert_eq!(hits.iter().map(|hit| hit.line).collect::<Vec<_>>(), [3, 4, 5, 6], "{path}: {hits:?}");
        }
    }

    #[test]
    fn js_perf_distinguishes_escaped_bindings_from_raw_spelling() {
        let source = r#"async function pace(rows) {
  for (const row of rows) {
    await new Promise(ok => setTimeout(function (o\u006b) { return ok(); }, 5));
    await new Promise(ok => setTimeout(function o\u{6b}() { return ok(); }, 5));
    await new Promise(o\u006b => setTimeout(() => ok(), 5));
    await new Promise(ok => setTimeout(o\u{6b}, 5));
    await new Promise(function (ok, o\u006b) { setTimeout(() => ok(), 5); });
  }
}"#;
        for path in ["timer.js", "timer.ts", "timer.tsx"] {
            let hits = scan_text(path, source);
            assert_eq!(hits.iter().map(|hit| hit.line).collect::<Vec<_>>(), [3, 4, 7], "{path}: {hits:?}");
        }
    }

    #[test]
    fn js_perf_normalizes_grouped_callees_without_ignoring_chained_work() {
        let source = r#"async function pace(rows) {
  for (const row of rows) {
    await /* pacing */ (s\u0065tTimeout)(() => {}, 1000 / 60);
    await (setTimeout)(() => {}, 3);
    await (sle\u0065p)(5);
    await (requestAnimation\u0046rame)(() => {});
    await (sleep)(fetch(row));
    await (sleep)(5).then(() => fetch(row));
    await (sleep(5)).then(() => fetch(row));
    await (fetch)(row);
    consume(await (sleep(5)));
  }
}"#;
        for path in ["timer.js", "timer.ts", "timer.tsx"] {
            let hits = scan_text(path, source);
            assert_eq!(hits.iter().map(|hit| hit.line).collect::<Vec<_>>(), [7, 8, 9, 10], "{path}: {hits:?}");
        }
    }

    #[test]
    fn js_perf_rejects_executor_local_scheduler_names() {
        let source = r#"async function pace(rows) {
  for (const row of rows) {
    await new Promise(setTimeout => setTimeout(setTimeout, 5));
    await new Promise(requestAnimationFrame => requestAnimationFrame(() => requestAnimationFrame()));
    await new Promise((ok, set\u0054imeout) => setTimeout(ok, 5));
    await new Promise(function requestAnimationFrame(ok) { requestAnimationFrame(() => ok()); });
    await new Promise(ok => setTimeout(ok, 5));
    await new Promise(ok => requestAnimationFrame(() => ok()));
    await new Promise(ok => set\u0054imeout(ok, 5));
    await new Promise(ok => requestAnimation\u0046rame(() => ok()));
    await new Pro\u006dise(ok => setTimeout(ok, 5));
    await set\u0054imeout(() => {}, 5);
    await sle\u0065p(5);
    await new Promise(setTimeout => set\u0054imeout(setTimeout, 5));
    await new Promise(ok => requestAnimation\u0046rame(ok));
  }
}"#;
        for path in ["timer.js", "timer.ts", "timer.tsx"] {
            let hits = scan_text(path, source);
            assert_eq!(hits.iter().map(|hit| hit.line).collect::<Vec<_>>(), [3, 4, 5, 6, 14, 15], "{path}: {hits:?}");
        }
    }

    #[test]
    fn js_perf_ignores_inert_timer_formals_and_type_assertions() {
        let source = r#"async function pace(rows) {
  for (const row of rows) {
    await requestAnimationFrame((...unused) => {});
    await setTimeout((unused = fetch(row)) => {}, 5);
  }
}"#;
        for path in ["timer.js", "timer.ts", "timer.tsx"] {
            assert_eq!(scan_text(path, source).iter().map(|hit| hit.line).collect::<Vec<_>>(), [4]);
        }
        let typed = r#"async function pace(rows, delay: number) {
  for (const row of rows) {
    await setTimeout((...unused: string[]): void => {}, (delay as number) * 2);
    await new Promise(ok => setTimeout(ok, delay satisfies number));
    await setTimeout(() => {}, (fetch(row) as unknown as number) * 2);
    await sleep((delay!) + 1);
  }
}"#;
        for path in ["timer.ts", "timer.tsx"] {
            assert_eq!(scan_text(path, typed).iter().map(|hit| hit.line).collect::<Vec<_>>(), [5]);
        }
        let wrapped = r#"async function pace(rows) {
  for (const row of rows) {
    await new Promise<void>(ok => requestAnimationFrame(() => (ok() as void)));
    await new Promise<void>(ok => requestAnimationFrame(() => (ok() satisfies void)));
    await new Promise<void>(ok => requestAnimationFrame(() => (ok(fetch(row)) as void)));
  }
}"#;
        for path in ["timer.ts", "timer.tsx"] {
            assert_eq!(scan_text(path, wrapped).iter().map(|hit| hit.line).collect::<Vec<_>>(), [5]);
        }
        let angle = wrapped.replace("(ok() as void)", "<void>ok()").replace("(ok(fetch(row)) as void)", "<void>ok(fetch(row))");
        assert_eq!(scan_text("timer.ts", &angle).iter().map(|hit| hit.line).collect::<Vec<_>>(), [5]);
    }

    #[test]
    fn js_perf_distinguishes_browser_frame_timestamp_from_empty_resolution() {
        let source = r#"async function pace(rows) {
  for (const row of rows) {
    await new Promise(ok => requestAnimationFrame((/* callback */ ok)));
    await new Promise(ok => requestAnimationFrame(timestamp => ok(timestamp)));
    await new Promise(ok => requestAnimationFrame(() => ok()));
    await new Promise(ok => setTimeout(ok, 5));
  }
}"#;
        for path in ["timer.js", "timer.ts", "timer.tsx"] {
            let hits = scan_text(path, source);
            assert_eq!(hits.iter().map(|hit| hit.line).collect::<Vec<_>>(), [3, 4], "{path}: {hits:?}");
        }
    }

    #[test]
    fn js_perf_respects_syntax_and_deferred_scopes() {
        let source = r#"async function run(urls) {
  for (const url of urls) { if (url) await fetch(url); }
  for (const url of urls) {
    if (url === "async function") await fetch(url);
    await sleep(5).then(() => fetch(url));
    const obj = { async handleEvent() { await fetch(url); } };
    const handler = async () =>
      { await fetch(url); };
    await new Promise(resolve => setTimeout(resolve, 5));
    await (async () => { await fetch(url); })();
    await db.query(url);
    urls.forEach(id => db.query(id));
    await new Promise(resolve => { setTimeout(resolve, 5); });
    await new Promise(resolve => { fetch(url); setTimeout(resolve, 5); });
    urls.forEach(/* per row */ (id => db.query(id)));
    urls.map(/* per row */ id => db.query(id));
    button.addEventListener("click", () => db.query(url));
    (urls.forEach)(/* per row */ ((item) => db.query(item)));
    (db.query)(url);
    (button.addEventListener)("click", () => (db.query)(url));
  }
}"#;
        for path in ["src/io.js", "src/io.ts", "src/io.tsx"] {
            let hits = scan_text(path, source);
            assert_eq!(hits.iter().map(|f| f.line).collect::<Vec<_>>(), [2, 4, 5, 10, 11, 12, 14, 15, 16, 18, 19]);
            let queries: Vec<_> = hits.iter().filter(|f| f.rule_id == "PERF-DB-001").map(|f| f.line).collect();
            assert_eq!(queries, [11, 12, 15, 16, 18, 19]);
        }
    }

    #[test]
    fn js_perf_detects_queries_in_type_wrapped_callbacks() {
        let source = r#"type Work = (row: string) => void;
async function run(batches: string[][], button: EventTarget) {
  for (const batch of batches) {
    (batch.forEach)(/* per row */ (((row) => db.query(row)) as Work));
    (batch.forEach)((((row) => (db.query)(row)) satisfies Work)!);
    await (((async () => await fetch(batch[0])) as () => Promise<Response>))();
    (button.addEventListener)('click', ((() => (db.query)(batch)) as EventListener));
    batch.forEach(((<T,>(x: T) => db.query(x))<string>));
    (((<T,>(x: T) => db.query(x))<string>))(batch[0]);
    (((async <T,>(x: T) => { await fetch(x); })<string>))(batch[0]);
    button.addEventListener('click', (((<T,>(x: T) => db.query(x))<Event>)));
  }
}"#;
        for path in ["src/io.ts", "src/io.tsx"] {
            let hits = scan_text(path, source);
            assert_eq!(hits.iter().map(|hit| (hit.line, hit.rule_id)).collect::<Vec<_>>(),
                [(4, "PERF-DB-001"), (5, "PERF-DB-001"), (6, "PERF-ASYNC-002"),
                 (8, "PERF-DB-001"), (9, "PERF-DB-001"), (10, "PERF-ASYNC-002")]);
        }
    }

    #[test]
    fn js_perf_catches_real_n_plus_one_while_ignoring_timers_and_nested_handlers() {
        let waterfalls = "async function loadAll(ids, prisma, api) {\n  for (const id of ids) {\n    const res = await fetch(`/api/${id}`);\n    if (!res.ok) return null;\n    const names = [1].map(x => { return x; });\n    await prisma.order.aggregate({ where: { id } });\n    await runLifecycle(id);\n    await api.prev(id);\n    await backfill(id);\n  }\n}\n";
        let hits = scan_text("src/api.ts", waterfalls);
        let hit_lines: Vec<usize> = hits.iter().map(|h| h.line).collect();
        assert_eq!(hit_lines, vec![3, 6, 7, 8, 9], "guarded fetch, aggregate, lifecycle, prev, and backfill must all fire PERF-ASYNC-002: {hits:?}");

        let benign = "for (const el of items) {\n  const onEnter = async () => {\n    await fetch('/hover');\n  };\n  el.addEventListener('mouseenter', onEnter);\n}\nasync function anim(steps) {\n  for (const s of steps) {\n    await sleep(50);\n    await requestAnimationFrame(() => {});\n  }\n}\n";
        assert!(scan_text("docs/ui.js", benign).is_empty());
        let queue = "const io = {wait: url => fetch(url)};\nfor (;;) {\n const url = urls.shift();\n if (!url) break;\n await fetch(url);\n await io.wait(url);\n}";
        let queue_hits = scan_text("src/queue.js", queue);
        assert_eq!(queue_hits.iter().map(|hit| hit.line).collect::<Vec<_>>(), [5, 6]);
        let mixed = "for (const item of queue.length ? queue : fallback) {\n await sleep(1); await fetch(item);\n await fetch(item, { signal: delay(1) });\n await process(item, async () => { await delay(2); });\n}";
        let hits = scan_text("src/jobs.js", mixed);
        assert_eq!(hits.iter().map(|hit| hit.line).collect::<Vec<_>>(), [2, 3, 4]);
        assert!(hits.iter().all(|hit| hit.rule_id == "PERF-ASYNC-002"));
    }
}
