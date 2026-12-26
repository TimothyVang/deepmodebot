use super::*;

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
