use super::*;

fn print_loop_help() {
    println!(
        "dmb loop — autonomous goal-driven verification & improvement loop\n\
         Subcommands:\n\
         \x20 audit [path] [--json] [--strict] [--init-ratchet] [--reset-ratchet] [--write-goal <goal.md>]\n\
         \x20 manifest <init|add|update|check|<manifest.json>> [flags]\n\
         \x20 status <goal.md> [--sprint N] [--json]\n\
         \x20 check <goal.md> [--sprint N] [--json]\n\
         \x20 run <goal.md> [--harness auto|claude|codex|agy|omp] [--max-iterations N] [--sprint N] [--fresh] [--dry-run]\n\
         \x20     continues the goal's interrupted run, if any; --fresh starts over\n\
         \x20 resume [path]   continue every interrupted run in this project\n\
         \x20 improve [path_or_goal] [--cycles N] [--harness auto|claude|codex|agy|omp] [--ratchet] [--net-negative] [--max-cost USD] [--dry-run]\n\
         \x20 holdout add --root R --name N --cmd CMD [--cwd REL] [--timeout S] [--suite-dir DIR]\n\
         \x20 holdout run --root R [--json]\n\
         \x20 plan [--contract FILE] [--candidate FILE] [--reviews FILE] [--output FILE] [--json]\n\
         Delivery goal fields: delivery_repo, delivery_head, delivery_base, delivery_workflow (all four or none)."
    );
}

fn run_manifest_cli(args: &[String]) -> ExitCode {
    let Some(first) = args.first().map(String::as_str) else {
        eprintln!("loop manifest: expected <init|add|update|check|manifest.json>");
        return ExitCode::from(2);
    };
    match first {
        "init" => {
            let mut path: Option<PathBuf> = None;
            let mut product = String::new();
            let mut slices: Vec<Value> = Vec::new();
            let mut force = false;
            let mut as_json = false;
            let mut i = 1usize;
            while i < args.len() {
                match args[i].as_str() {
                    "--product" => {
                        let Ok(v) = next_val(args, &mut i, "--product") else {
                            return ExitCode::from(2);
                        };
                        product = v.to_string();
                    }
                    "--slice" => {
                        let Ok(v) = next_val(args, &mut i, "--slice") else {
                            return ExitCode::from(2);
                        };
                        let parts: Vec<&str> = v.splitn(3, ':').collect();
                        if parts.len() != 3 {
                            eprintln!("--slice requires id:title:check format");
                            return ExitCode::from(2);
                        }
                        slices.push(json!({
                            "id": parts[0].trim(),
                            "title": parts[1].trim(),
                            "check": parts[2].trim(),
                            "sprint": 1,
                        }));
                    }
                    "--force" => force = true,
                    "--json" => as_json = true,
                    other if !other.starts_with('-') && path.is_none() => {
                        path = Some(PathBuf::from(other));
                    }
                    other => {
                        eprintln!("manifest init: unknown arg {other:?}");
                        return ExitCode::from(2);
                    }
                }
                i += 1;
            }
            let Some(p) = path else {
                eprintln!("manifest init: path required");
                return ExitCode::from(2);
            };
            match init_manifest_file(&p, &product, slices, force) {
                Ok(data) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&data).unwrap_or_default());
                    } else {
                        println!("initialized manifest {}", p.display());
                    }
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("manifest init: {e}");
                    ExitCode::from(1)
                }
            }
        }
        "add" => {
            let mut path: Option<PathBuf> = None;
            let mut id = String::new();
            let mut title = String::new();
            let mut check = String::new();
            let mut sprint: i64 = 1;
            let mut sme_gate = "none".to_string();
            let mut as_json = false;
            let mut i = 1usize;
            while i < args.len() {
                match args[i].as_str() {
                    "--id" => {
                        let Ok(v) = next_val(args, &mut i, "--id") else {
                            return ExitCode::from(2);
                        };
                        id = v.to_string();
                    }
                    "--title" => {
                        let Ok(v) = next_val(args, &mut i, "--title") else {
                            return ExitCode::from(2);
                        };
                        title = v.to_string();
                    }
                    "--check" => {
                        let Ok(v) = next_val(args, &mut i, "--check") else {
                            return ExitCode::from(2);
                        };
                        check = v.to_string();
                    }
                    "--sprint" => {
                        let Ok(v) = next_val(args, &mut i, "--sprint") else {
                            return ExitCode::from(2);
                        };
                        sprint = v.parse().unwrap_or(0);
                    }
                    "--sme-gate" => {
                        let Ok(v) = next_val(args, &mut i, "--sme-gate") else {
                            return ExitCode::from(2);
                        };
                        sme_gate = v.to_string();
                    }
                    "--json" => as_json = true,
                    other if !other.starts_with('-') && path.is_none() => {
                        path = Some(PathBuf::from(other));
                    }
                    other => {
                        eprintln!("manifest add: unknown arg {other:?}");
                        return ExitCode::from(2);
                    }
                }
                i += 1;
            }
            let Some(p) = path else {
                eprintln!("manifest add: path required");
                return ExitCode::from(2);
            };
            let slice = json!({
                "id": id,
                "title": title,
                "check": check,
                "sprint": sprint,
                "sme_gate": sme_gate,
            });
            match add_manifest_slice(&p, slice) {
                Ok(data) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&data).unwrap_or_default());
                    } else {
                        println!("added slice {id} to {}", p.display());
                    }
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("manifest add: {e}");
                    ExitCode::from(1)
                }
            }
        }
        "update" => {
            let mut path: Option<PathBuf> = None;
            let mut id = String::new();
            let mut title: Option<String> = None;
            let mut check: Option<String> = None;
            let mut sprint: Option<i64> = None;
            let mut sme_gate: Option<String> = None;
            let mut as_json = false;
            let mut i = 1usize;
            while i < args.len() {
                match args[i].as_str() {
                    "--id" => {
                        let Ok(v) = next_val(args, &mut i, "--id") else {
                            return ExitCode::from(2);
                        };
                        id = v.to_string();
                    }
                    "--title" => {
                        let Ok(v) = next_val(args, &mut i, "--title") else {
                            return ExitCode::from(2);
                        };
                        title = Some(v.to_string());
                    }
                    "--check" => {
                        let Ok(v) = next_val(args, &mut i, "--check") else {
                            return ExitCode::from(2);
                        };
                        check = Some(v.to_string());
                    }
                    "--sprint" => {
                        let Ok(v) = next_val(args, &mut i, "--sprint") else {
                            return ExitCode::from(2);
                        };
                        sprint = v.parse().ok();
                    }
                    "--sme-gate" => {
                        let Ok(v) = next_val(args, &mut i, "--sme-gate") else {
                            return ExitCode::from(2);
                        };
                        sme_gate = Some(v.to_string());
                    }
                    "--json" => as_json = true,
                    other if !other.starts_with('-') && path.is_none() => {
                        path = Some(PathBuf::from(other));
                    }
                    other => {
                        eprintln!("manifest update: unknown arg {other:?}");
                        return ExitCode::from(2);
                    }
                }
                i += 1;
            }
            let Some(p) = path else {
                eprintln!("manifest update: path required");
                return ExitCode::from(2);
            };
            match update_manifest_slice(
                &p,
                &id,
                title.as_deref(),
                check.as_deref(),
                sprint,
                sme_gate.as_deref(),
            ) {
                Ok(data) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&data).unwrap_or_default());
                    } else {
                        println!("updated slice {id} in {}", p.display());
                    }
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("manifest update: {e}");
                    ExitCode::from(1)
                }
            }
        }
        _ => {
            // `manifest check <path>` OR `manifest <path>`
            let start = if first == "check" { 1 } else { 0 };
            let mut path: Option<String> = None;
            let mut sprint: Option<i64> = None;
            let mut check_minutes = 15.0f64;
            let mut dry_run = false;
            let mut as_json = false;
            let mut i = start;
            while i < args.len() {
                match args[i].as_str() {
                    "--sprint" => {
                        let Ok(v) = next_val(args, &mut i, "--sprint") else {
                            return ExitCode::from(2);
                        };
                        let parsed = v.parse::<i64>().unwrap_or(0);
                        if parsed < 1 {
                            eprintln!("--sprint must be a positive integer");
                            return ExitCode::from(2);
                        }
                        sprint = Some(parsed);
                    }
                    "--check-minutes" => {
                        let Ok(v) = next_val(args, &mut i, "--check-minutes") else {
                            return ExitCode::from(2);
                        };
                        check_minutes = v.parse().unwrap_or(f64::NAN);
                        if !(check_minutes > 0.0 && check_minutes.is_finite()) {
                            eprintln!("--check-minutes must be positive");
                            return ExitCode::from(2);
                        }
                    }
                    "--dry-run" => dry_run = true,
                    "--json" => as_json = true,
                    other if !other.starts_with('-') && path.is_none() => {
                        path = Some(other.to_string());
                    }
                    other => {
                        eprintln!("manifest check: unknown arg {other:?}");
                        return ExitCode::from(2);
                    }
                }
                i += 1;
            }
            let Some(mpath) = path else {
                eprintln!("manifest check: manifest path required");
                return ExitCode::from(2);
            };
            let root = match project_root(Path::new(&mpath)) {
                Ok(r) => r,
                Err(_) => lex_clean(Path::new(&mpath))
                    .parent()
                    .unwrap_or(Path::new("."))
                    .to_path_buf(),
            };
            let (rel, mdata) = match load_manifest(&mpath, &root, "manifest") {
                Ok(v) => v,
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(1);
                }
            };
            if dry_run {
                let scope = build_scope_summary(&rel, &mdata, sprint, None, None);
                if as_json {
                    println!("{}", serde_json::to_string_pretty(&scope).unwrap_or_default());
                } else {
                    println!(
                        "manifest valid: {} ({} slices)",
                        mdata["product"].as_str().unwrap_or(""),
                        mdata["slices"].as_array().map(|a| a.len()).unwrap_or(0)
                    );
                }
                return ExitCode::SUCCESS;
            }
            let (code, text, summary) = evaluate_manifest(&mdata, &root, &[rel], check_minutes, sprint);
            if as_json {
                println!("{}", serde_json::to_string_pretty(&summary).unwrap_or_default());
            } else {
                print!("{text}");
            }
            match code {
                Some(0) => ExitCode::SUCCESS,
                None => ExitCode::from(5),
                Some(c) => ExitCode::from((c.clamp(1, 255)) as u8),
            }
        }
    }
}

fn run_holdout_cli(args: &[String]) -> ExitCode {
    let Some(sub) = args.first().map(String::as_str) else {
        eprintln!("loop holdout: expected add or run");
        return ExitCode::from(2);
    };
    match sub {
        "add" => {
            let mut root = PathBuf::from(".");
            let mut name = String::new();
            let mut cmd = String::new();
            let mut cwd = ".".to_string();
            let mut timeout = 120.0f64;
            let mut suite_dir: Option<PathBuf> = None;
            let mut as_json = false;
            let mut i = 1usize;
            while i < args.len() {
                match args[i].as_str() {
                    "--root" => {
                        let Ok(v) = next_val(args, &mut i, "--root") else {
                            return ExitCode::from(2);
                        };
                        root = PathBuf::from(v);
                    }
                    "--name" => {
                        let Ok(v) = next_val(args, &mut i, "--name") else {
                            return ExitCode::from(2);
                        };
                        name = v.to_string();
                    }
                    "--cmd" => {
                        let Ok(v) = next_val(args, &mut i, "--cmd") else {
                            return ExitCode::from(2);
                        };
                        cmd = v.to_string();
                    }
                    "--cwd" => {
                        let Ok(v) = next_val(args, &mut i, "--cwd") else {
                            return ExitCode::from(2);
                        };
                        cwd = v.to_string();
                    }
                    "--timeout" => {
                        let Ok(v) = next_val(args, &mut i, "--timeout") else {
                            return ExitCode::from(2);
                        };
                        timeout = v.parse().unwrap_or(f64::NAN);
                    }
                    "--suite-dir" => {
                        let Ok(v) = next_val(args, &mut i, "--suite-dir") else {
                            return ExitCode::from(2);
                        };
                        suite_dir = Some(PathBuf::from(v));
                    }
                    "--json" => as_json = true,
                    other => {
                        eprintln!("holdout add: unknown arg {other:?}");
                        return ExitCode::from(2);
                    }
                }
                i += 1;
            }
            match add_holdout_suite(&root, &name, &cmd, &cwd, timeout, suite_dir.as_deref()) {
                Ok(val) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&val).unwrap_or_default());
                    } else {
                        println!(
                            "registered private holdout suite {} ({})",
                            name,
                            val["id"].as_str().unwrap_or("")
                        );
                    }
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("holdout add: {e}");
                    ExitCode::from(1)
                }
            }
        }
        "run" => {
            let mut root = PathBuf::from(".");
            let mut as_json = false;
            let mut i = 1usize;
            while i < args.len() {
                match args[i].as_str() {
                    "--root" => {
                        let Ok(v) = next_val(args, &mut i, "--root") else {
                            return ExitCode::from(2);
                        };
                        root = PathBuf::from(v);
                    }
                    "--json" => as_json = true,
                    other => {
                        eprintln!("holdout run: unknown arg {other:?}");
                        return ExitCode::from(2);
                    }
                }
                i += 1;
            }
            match run_holdouts(&root) {
                Ok(val) => {
                    if as_json {
                        println!("{}", serde_json::to_string_pretty(&val).unwrap_or_default());
                    } else {
                        println!(
                            "holdouts: ok={} passed={} failed={}",
                            val["ok"], val["passed"], val["failed"]
                        );
                    }
                    if val["ok"].as_bool().unwrap_or(false) {
                        ExitCode::SUCCESS
                    } else {
                        ExitCode::from(1)
                    }
                }
                Err(e) => {
                    eprintln!("holdout run: {e}");
                    ExitCode::from(1)
                }
            }
        }
        other => {
            eprintln!("loop holdout: unknown action {other:?}");
            ExitCode::from(2)
        }
    }
}

pub fn run_plan_cli(args: &[String]) -> ExitCode {
    if args.first().map(String::as_str).is_some_and(|s| matches!(s, "-h" | "--help" | "help")) {
        println!(
            "dmb plan — goal contract validation, 3-lens consensus evaluation, and goal compilation\n\
             Usage: plan --contract <contract.json> --candidate <candidate.json> [--reviews <reviews.json>] [--output <goal.md>] [--json]"
        );
        return ExitCode::SUCCESS;
    }
    let mut contract_path: Option<PathBuf> = None;
    let mut candidate_path: Option<PathBuf> = None;
    let mut reviews_path: Option<PathBuf> = None;
    let mut output_path: Option<PathBuf> = None;
    let mut as_json = false;
    let mut i = 0usize;
    while i < args.len() {
        match args[i].as_str() {
            "--contract" => {
                let Ok(v) = next_val(args, &mut i, "--contract") else {
                    return ExitCode::from(2);
                };
                contract_path = Some(PathBuf::from(v));
            }
            "--candidate" => {
                let Ok(v) = next_val(args, &mut i, "--candidate") else {
                    return ExitCode::from(2);
                };
                candidate_path = Some(PathBuf::from(v));
            }
            "--reviews" => {
                let Ok(v) = next_val(args, &mut i, "--reviews") else {
                    return ExitCode::from(2);
                };
                reviews_path = Some(PathBuf::from(v));
            }
            "--output" | "-o" => {
                let Ok(v) = next_val(args, &mut i, "--output") else {
                    return ExitCode::from(2);
                };
                output_path = Some(PathBuf::from(v));
            }
            "--json" => as_json = true,
            other => {
                eprintln!("plan: unknown arg {other:?}");
                return ExitCode::from(2);
            }
        }
        i += 1;
    }
    let Some(cp) = contract_path else {
        eprintln!("plan: --contract is required");
        return ExitCode::from(2);
    };
    let contract: Value = match fs::read_to_string(&cp).and_then(|s| {
        serde_json::from_str(&s).map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))
    }) {
        Ok(v) => v,
        Err(e) => {
            eprintln!("plan: failed to read contract: {e}");
            return ExitCode::from(1);
        }
    };
    if let Err(e) = validate_contract(&contract) {
        eprintln!("plan: invalid contract: {e}");
        return ExitCode::from(1);
    }
    let Some(cand_p) = candidate_path else {
        let out = json!({ "ok": true, "contract_valid": true });
        if as_json {
            println!("{}", serde_json::to_string_pretty(&out).unwrap_or_default());
        } else {
            println!("contract valid");
        }
        return ExitCode::SUCCESS;
    };
    let candidate: Value = match fs::read_to_string(&cand_p).and_then(|s| {
        serde_json::from_str(&s).map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))
    }) {
        Ok(v) => v,
        Err(e) => {
            eprintln!("plan: failed to read candidate: {e}");
            return ExitCode::from(1);
        }
    };
    if let Err(e) = validate_candidate(&candidate, &contract) {
        eprintln!("plan: invalid candidate: {e}");
        return ExitCode::from(1);
    }
    let consensus_val = if let Some(rp) = reviews_path {
        let reviews: Vec<Value> = match fs::read_to_string(&rp).and_then(|s| {
            serde_json::from_str(&s)
                .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))
        }) {
            Ok(v) => v,
            Err(e) => {
                eprintln!("plan: failed to read reviews: {e}");
                return ExitCode::from(1);
            }
        };
        match evaluate_consensus(&reviews) {
            Ok(c) => Some(c),
            Err(e) => {
                eprintln!("plan: consensus error: {e}");
                return ExitCode::from(1);
            }
        }
    } else {
        None
    };

    if let Some(ref c) = consensus_val {
        if c["outcome"].as_str() != Some("approved") {
            let out = json!({
                "ok": false,
                "status": c["outcome"],
                "consensus": c,
            });
            if as_json {
                println!("{}", serde_json::to_string_pretty(&out).unwrap_or_default());
            } else {
                println!("plan outcome: {}", c["outcome"].as_str().unwrap_or(""));
            }
            return ExitCode::from(1);
        }
    }

    let markdown = match compile_goal_markdown(&candidate, &contract, consensus_val.as_ref()) {
        Ok(m) => m,
        Err(e) => {
            eprintln!("plan: compile error: {e}");
            return ExitCode::from(1);
        }
    };
    if let Some(op) = output_path {
        if let Some(parent) = op.parent() {
            let _ = fs::create_dir_all(parent);
        }
        if let Err(e) = fs::write(&op, &markdown) {
            eprintln!("plan: write output failed: {e}");
            return ExitCode::from(1);
        }
    }
    let out = json!({
        "ok": true,
        "status": "approved",
        "consensus": consensus_val,
        "goal_markdown": markdown,
    });
    if as_json {
        println!("{}", serde_json::to_string_pretty(&out).unwrap_or_default());
    } else {
        print!("{markdown}");
    }
    ExitCode::SUCCESS
}

#[derive(Default)]
struct LoopCliOpts {
    pub(crate) target: Option<String>,
    harness_opt: Option<String>,
    max_iterations_opt: Option<usize>,
    cycles_opt: Option<usize>,
    max_cost_opt: Option<String>,
    sprint_opt: Option<i64>,
    dry_run: bool,
    as_json: bool,
    pub(crate) strict: bool,
    pub(crate) ratchet_flag: bool,
    pub(crate) net_negative_flag: bool,
    init_ratchet: bool,
    reset_ratchet: bool,
    pub(crate) fresh: bool,
    write_goal_opt: Option<PathBuf>,
}

fn parse_pos_usize(raw: &str, flag: &str) -> Result<usize, String> {
    raw.parse::<usize>()
        .ok()
        .filter(|&n| n >= 1)
        .ok_or_else(|| format!("{flag} must be a positive integer (>= 1), got {raw:?}"))
}

fn apply_loop_value_flag(
    opts: &mut LoopCliOpts,
    flag: &str,
    args: &[String],
    i: &mut usize,
) -> Result<bool, String> {
    match flag {
        "--harness" => opts.harness_opt = Some(next_val(args, i, flag)?.to_string()),
        "--max-iterations" => opts.max_iterations_opt = Some(parse_pos_usize(next_val(args, i, flag)?, flag)?),
        "--cycles" => opts.cycles_opt = Some(parse_pos_usize(next_val(args, i, flag)?, flag)?),
        "--max-cost" => {
            let v = next_val(args, i, flag)?;
            parse_positive_cost_usd(v, flag)?;
            opts.max_cost_opt = Some(v.to_string());
        }
        "--sprint" => {
            let n = next_val(args, i, flag)?.parse::<i64>().unwrap_or(0);
            if n < 1 {
                return Err("--sprint must be a positive integer".to_string());
            }
            opts.sprint_opt = Some(n);
        }
        "--write-goal" => opts.write_goal_opt = Some(PathBuf::from(next_val(args, i, flag)?)),
        _ => return Ok(false),
    }
    Ok(true)
}

fn parse_loop_cli_opts(action: &str, args: &[String]) -> Result<LoopCliOpts, String> {
    let mut opts = LoopCliOpts::default();
    let mut i = 1usize;
    while i < args.len() {
        let arg = args[i].as_str();
        if !apply_loop_value_flag(&mut opts, arg, args, &mut i)? {
            match arg {
                "--dry-run" => opts.dry_run = true,
                "--fresh" => opts.fresh = true,
                "--json" => opts.as_json = true,
                "--strict" => opts.strict = true,
                "--ratchet" => opts.ratchet_flag = true,
                "--init-ratchet" => opts.init_ratchet = true,
                "--reset-ratchet" => opts.reset_ratchet = true,
                "--net-negative" => {
                    opts.ratchet_flag = true;
                    opts.net_negative_flag = true;
                }
                other if !other.starts_with('-') && opts.target.is_none() => {
                    opts.target = Some(other.to_string());
                }
                other => return Err(format!("loop {action}: unknown arg {other:?}")),
            }
        }
        i += 1;
    }
    if (opts.init_ratchet || opts.reset_ratchet) && action != "audit" {
        return Err(format!("loop {action}: --init-ratchet/--reset-ratchet are only supported on `audit`"));
    }
    if opts.ratchet_flag && action != "improve" {
        return Err(format!("loop {action}: --ratchet/--net-negative are only supported on `improve`"));
    }
    Ok(opts)
}

pub fn run_improve_cli(args: &[String]) -> ExitCode {
    if args.first().map(String::as_str).is_some_and(|s| matches!(s, "-h" | "--help" | "help")) {
        print_loop_help();
        return ExitCode::SUCCESS;
    }
    let mut forwarded = vec!["improve".to_string()];
    forwarded.extend(args.iter().cloned());
    run_loop_cli(&forwarded)
}

fn apply_audit_ratchet_flags(root: &Path, init_ratchet: bool, reset_ratchet: bool) -> Result<(), String> {
    if !init_ratchet && !reset_ratchet {
        return Ok(());
    }
    let cand = crate::improve_ratchet::measure_repo_metrics(root);
    if reset_ratchet {
        crate::improve_ratchet::save_ratchet_floor(root, &cand)
    } else {
        crate::improve_ratchet::tighten_ratchet_floor(root, &cand).map(|_| ())
    }
}

/// Continues each interrupted run in turn; the first failing run decides the exit code.
fn resume_interrupted(path: &Path) -> ExitCode {
    let root = project_root(path).unwrap_or_else(|_| lex_clean(path));
    let runs = loop_state::interrupted(&root);
    if runs.is_empty() {
        println!("no interrupted loops in {}", root.display());
    }
    let codes: Vec<ExitCode> = runs
        .into_iter()
        .map(|(_, state)| {
            println!("dmb loop {}", shlex_join(&state.args));
            run_loop_cli(&state.args)
        })
        .collect();
    codes.into_iter().find(|c| *c != ExitCode::SUCCESS).unwrap_or(ExitCode::SUCCESS)
}

/// `args` with the target made absolute, so the run can be continued from any directory.
fn replayable_args(args: &[String], target: Option<&str>, goal_path: &Path) -> Vec<String> {
    let goal = real_path(goal_path).to_string_lossy().into_owned();
    let mut out: Vec<String> = args.iter().filter(|a| *a != "--fresh").cloned().collect();
    match out.iter().position(|a| Some(a.as_str()) == target) {
        Some(i) => out[i] = goal,
        None => out.insert(1, goal),
    }
    out
}

pub fn run_loop_cli(args: &[String]) -> ExitCode {
    let Some(action) = args.first().map(String::as_str) else {
        print_loop_help();
        return ExitCode::SUCCESS;
    };
    if matches!(action, "-h" | "--help" | "help") {
        print_loop_help();
        return ExitCode::SUCCESS;
    }
    if action == "manifest" {
        return run_manifest_cli(&args[1..]);
    }
    if action == "holdout" {
        return run_holdout_cli(&args[1..]);
    }
    if action == "plan" {
        return run_plan_cli(&args[1..]);
    }
    if action == "resume" {
        return resume_interrupted(Path::new(args.get(1).map_or(".", String::as_str)));
    }

    let LoopCliOpts {
        target,
        harness_opt,
        max_iterations_opt,
        cycles_opt,
        max_cost_opt,
        sprint_opt,
        dry_run,
        as_json,
        strict,
        ratchet_flag,
        net_negative_flag,
        init_ratchet,
        reset_ratchet,
        fresh,
        write_goal_opt,
    } = match parse_loop_cli_opts(action, args) {
        Ok(opts) => opts,
        Err(e) => {
            eprintln!("{e}");
            return ExitCode::from(2);
        }
    };

    if action == "audit" {
        let p = PathBuf::from(target.as_deref().unwrap_or("."));
        let root = match project_root(&p) {
            Ok(r) => r,
            Err(_) => lex_clean(&p),
        };
        if let Err(e) = apply_audit_ratchet_flags(&root, init_ratchet, reset_ratchet) {
            eprintln!("{e}");
            return ExitCode::from(1);
        }
        let report = audit_repo(&root);
        if let Some(dest) = write_goal_opt {
            if let Err(e) = write_goal_scaffold(&report, &dest) {
                eprintln!("{e}");
                return ExitCode::from(1);
            }
        }
        if as_json {
            println!("{}", serde_json::to_string_pretty(&report).unwrap_or_default());
        } else {
            println!(
                "repo audit ({}): ready={}",
                report["root"].as_str().unwrap_or(""),
                report["ready"]
            );
            if let Some(gaps) = report["gaps"].as_array() {
                for g in gaps {
                    println!("  gap: {}", g.as_str().unwrap_or(""));
                }
            }
        }
        if strict && !report["ready"].as_bool().unwrap_or(false) {
            return ExitCode::from(1);
        }
        return ExitCode::SUCCESS;
    }

    let goal_path = if action == "improve" {
        match ensure_improve_goal(
            target.as_deref().map(Path::new),
            cycles_opt.unwrap_or(1),
            max_cost_opt.as_deref(),
            max_iterations_opt,
        ) {
            Ok(p) => p,
            Err(e) => {
                eprintln!("loop improve: {e}");
                return ExitCode::from(1);
            }
        }
    } else {
        let Some(t) = &target else {
            eprintln!("loop {action} requires a <goal.md> path");
            return ExitCode::from(2);
        };
        PathBuf::from(t)
    };

    let parsed = match parse_goal(&goal_path) {
        Ok(p) => p,
        Err(e) => {
            eprintln!("{e}");
            return ExitCode::from(1);
        }
    };
    let root = match project_root(&goal_path) {
        Ok(r) => r,
        Err(e) => {
            eprintln!("{e}");
            return ExitCode::from(1);
        }
    };
    let goal_label = goal_path.display().to_string();
    let explicit_none = parsed
        .fields
        .get("protect")
        .map(|s| s.trim().eq_ignore_ascii_case("none"))
        .unwrap_or(false);
    let protect_configs = parse_bool_field(&parsed.fields, "protect_configs", !explicit_none, &goal_label)
        .unwrap_or(!explicit_none);
    let forbid_slop = parse_bool_field(&parsed.fields, "forbid_slop", true, &goal_label).unwrap_or(true);
    let forbid_reward_hacks =
        parse_bool_field(&parsed.fields, "forbid_reward_hacks", true, &goal_label).unwrap_or(true);
    let manifest_arg = parsed.fields.get("manifest").map(|s| s.trim()).unwrap_or("");
    let (manifest_rel, manifest_data) = if !manifest_arg.is_empty() {
        match load_manifest(manifest_arg, &root, &goal_label) {
            Ok((r, d)) => (r, Some(d)),
            Err(e) => {
                eprintln!("{e}");
                return ExitCode::from(1);
            }
        }
    } else {
        (String::new(), None)
    };
    if sprint_opt.is_some() && manifest_data.is_none() {
        eprintln!("--sprint requires a manifest in the goal frontmatter");
        return ExitCode::from(1);
    }
    let fm_sprint = parsed
        .fields
        .get("active_sprint")
        .and_then(|s| s.parse::<i64>().ok());
    let active_sprint = sprint_opt.or(fm_sprint);
    let sprint_source = if sprint_opt.is_some() {
        Some("cli")
    } else if fm_sprint.is_some() {
        Some("frontmatter")
    } else {
        None
    };
    let protect = match protected_paths(&parsed.fields, &root, &goal_label) {
        Ok(p) => p,
        Err(e) => {
            eprintln!("{e}");
            return ExitCode::from(1);
        }
    };
    let goal_rel = rel_inside_root(&lex_clean(&goal_path), &root)
        .unwrap_or_else(|| norm_slash(&goal_path.to_string_lossy()));
    let slug = Path::new(&goal_rel)
        .file_stem()
        .map(|s| s.to_string_lossy().to_string())
        .unwrap_or_else(|| "goal".to_string());
    let log_dir = root.join(".scratch/loop").join(&slug);
    let trail_path = log_dir.join("trail.tsv");
    let latest_summary_path = log_dir.join("latest-summary.json");
    let trail_rel = format!(".scratch/loop/{slug}/trail.tsv");

    match action {
        "status" => {
            let summary = fs::read_to_string(&latest_summary_path)
                .ok()
                .and_then(|s| serde_json::from_str::<Value>(&s).ok());
            let recorded_sprint = summary.as_ref().and_then(|s| {
                s.get("active_sprint").and_then(Value::as_i64)
                    .or_else(|| s.get("scope").and_then(|sc| sc.get("active_sprint")).and_then(Value::as_i64))
            });
            let scope_sprint = active_sprint.or(recorded_sprint);
            let scope_source = sprint_source.or_else(|| recorded_sprint.map(|_| "latest_summary"));
            let scope = manifest_data
                .as_ref()
                .map(|m| build_scope_summary(&manifest_rel, m, scope_sprint, None, scope_source));
            let improve_cp = load_improve_checkpoint(&log_dir).map(|(st, _)| {
                json!({
                    "cycle": st.cycle,
                    "stage": IMPROVE_STAGES[st.idx.min(2)],
                    "stages_done": st.stages_done,
                    "changed": st.changed,
                })
            });
            let delivery = crate::loop_delivery::DeliveryTarget::from_fields(&parsed.fields)
                .ok()
                .flatten()
                .map(|_| {
                    json!({
                        "repo": parsed.fields.get("delivery_repo").cloned().unwrap_or_default(),
                        "head": parsed.fields.get("delivery_head").cloned().unwrap_or_default(),
                        "base": parsed.fields.get("delivery_base").cloned().unwrap_or_default(),
                        "workflow": parsed.fields.get("delivery_workflow").cloned().unwrap_or_default(),
                    })
                });
            let run_state = RunState::load(&log_dir);
            let guidance = match &run_state {
                Some(st) => st.guidance(&format!("dmb loop status {goal_rel}"), loop_state::is_running(&log_dir)),
                None => build_status_guidance(
                    &goal_rel,
                    &trail_rel,
                    summary.as_ref(),
                    scope.as_ref(),
                    improve_cp.is_some(),
                    delivery.is_some(),
                    active_sprint,
                ),
            };
            let resume_cmd = guidance["resume_command"].as_str().unwrap_or("").to_string();
            let payload = json!({
                "goal": parsed.fields.get("goal").cloned().unwrap_or_default(),
                "goal_file": goal_rel,
                "latest_summary": summary,
                "run_state": run_state,
                "scope": scope,
                "delivery": delivery,
                "improve_checkpoint": improve_cp,
                "guidance": guidance,
                "resume_command": resume_cmd,
                "trail": trail_rel,
            });
            if as_json {
                println!("{}", serde_json::to_string_pretty(&payload).unwrap_or_default());
            } else {
                print_status_text(&payload);
            }
            ExitCode::SUCCESS
        }
        "check" => {
            let mut slop_skip: HashSet<String> = [goal_rel.clone(), ".scratch".to_string()]
                .into_iter()
                .collect();
            for p in &protect {
                slop_skip.insert(p.clone());
            }
            let slop_base = head_slop_counts(&root, &slop_skip);
            let reward_base = HashMap::new();
            let fast_m = parsed
                .fields
                .get("fast_check_minutes")
                .and_then(|s| s.parse::<f64>().ok())
                .unwrap_or(5.0);
            let check_m = parsed
                .fields
                .get("check_minutes")
                .and_then(|s| s.parse::<f64>().ok())
                .unwrap_or(15.0);
            let check_started = Instant::now();
            let res = evaluate_gates(
                &root,
                &parsed.fields,
                &protect,
                manifest_data.as_ref(),
                active_sprint,
                forbid_slop,
                forbid_reward_hacks,
                &slop_base,
                &reward_base,
                &slop_skip,
                fast_m,
                check_m,
                true,
            );
            if as_json {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&json!({
                        "ok": res.exit_code == Some(0),
                        "exit_code": res.exit_code,
                        "stage": res.stage,
                        "verification_seconds": check_started.elapsed().as_secs_f64(),
                        "manifest": res.manifest_summary,
                        "output": res.output,
                    }))
                    .unwrap_or_default()
                );
            } else {
                print!("{}", res.output);
            }
            match res.exit_code {
                Some(0) => ExitCode::SUCCESS,
                None => ExitCode::from(5),
                Some(c) => ExitCode::from((c.clamp(1, 255)) as u8),
            }
        }
        "run" | "improve" => {
            let is_improve = action == "improve"
                || parsed
                    .fields
                    .get("mode")
                    .map(|m| m.trim().eq_ignore_ascii_case("improve"))
                    .unwrap_or(false);
            let improve_cycles = cycles_opt
                .or_else(|| parsed.fields.get("cycles").and_then(|s| s.parse().ok()))
                .unwrap_or(1);
            let raw_harness = harness_opt
                .or_else(|| parsed.fields.get("harness").cloned())
                .unwrap_or_else(|| "claude".to_string());
            let harness = match crate::improve_ratchet::resolve_loop_harness(&raw_harness, dry_run) {
                Ok(h) => h,
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(1);
                }
            };
            let extra_args = parsed.fields.get("harness_args").cloned().unwrap_or_default();
            let fm_max_cost = parsed
                .fields
                .get("max_cost_usd")
                .filter(|s| !s.trim().is_empty())
                .and_then(|s| parse_positive_cost_usd(s, "max_cost_usd").ok());
            let cli_max_cost = match max_cost_opt.as_deref() {
                Some(raw) => match parse_positive_cost_usd(raw, "--max-cost") {
                    Ok(v) => Some(v),
                    Err(e) => {
                        eprintln!("{e}");
                        return ExitCode::from(2);
                    }
                },
                None => None,
            };
            let effective_max_cost = match (cli_max_cost, fm_max_cost) {
                (Some(c), Some(f)) => Some(c.min(f)),
                (Some(c), None) => Some(c),
                (None, Some(f)) => Some(f),
                (None, None) => None,
            };
            let fields_for_cost = |remaining: Option<f64>| -> BTreeMap<String, String> {
                let mut f = parsed.fields.clone();
                if let Some(rem) = remaining {
                    f.insert("max_cost_usd".to_string(), format_cost_usd(rem.max(0.0)));
                }
                f
            };
            let initial_fields = fields_for_cost(effective_max_cost);
            let cmd = match harness_command(&initial_fields, &harness, &extra_args) {
                Ok(c) => c,
                Err(e) => {
                    eprintln!("{e}");
                    return ExitCode::from(1);
                }
            };
            let limit = max_iterations_opt.unwrap_or_else(|| {
                parsed
                    .fields
                    .get("max_iterations")
                    .and_then(|s| s.parse::<usize>().ok())
                    .filter(|&n| n >= 1)
                    .unwrap_or(8)
            });
            let protect_text = if protect.is_empty() {
                "none".to_string()
            } else {
                protect.join(", ")
            };
            let mut own: HashSet<String> = [goal_rel.clone(), ".scratch".to_string()]
                .into_iter()
                .collect();
            let mut slop_skip = own.clone();
            for p in &protect {
                slop_skip.insert(p.clone());
            }

            if dry_run {
                let imp_block = if is_improve {
                    let (_, audit_text) = collect_project_audit(&root, &audit_repo(&root), &slop_skip);
                    build_stage_directive(0, 1, improve_cycles, &audit_text, &[])
                } else {
                    String::new()
                };
                let ptext = build_iteration_prompt(
                    &parsed.fields,
                    &root,
                    &goal_rel,
                    &trail_rel,
                    &protect_text,
                    &parsed.body,
                    "not_run",
                    "not run (dry run)",
                    "",
                    1,
                    limit,
                    0,
                    &imp_block,
                    &[],
                );
                println!("{}", shlex_join(&cmd));
                println!("prompt on stdin:\n{ptext}");
                return ExitCode::SUCCESS;
            }

            let _ = ensure_scratch_gitignore(&root);
            let _ = fs::create_dir_all(&log_dir);
            if !trail_path.exists() {
                let _ = fs::write(
                    &trail_path,
                    "ts\trun\titeration\tharness\tharness_exit\tcheck_exit\tseconds\tstage\n",
                );
            }

            let fast_m = parsed
                .fields
                .get("fast_check_minutes")
                .and_then(|s| s.parse::<f64>().ok())
                .unwrap_or(5.0);
            let check_m = parsed
                .fields
                .get("check_minutes")
                .and_then(|s| s.parse::<f64>().ok())
                .unwrap_or(15.0);
            let iter_m = parsed
                .fields
                .get("iteration_minutes")
                .and_then(|s| s.parse::<f64>().ok())
                .unwrap_or(60.0);
            let stall_after = parsed
                .fields
                .get("stall_after")
                .and_then(|s| s.parse::<usize>().ok())
                .unwrap_or(3);
            let cooldown = parsed
                .fields
                .get("cooldown_seconds")
                .and_then(|s| s.parse::<f64>().ok())
                .unwrap_or(0.0);
            let max_rate_retries = parsed
                .fields
                .get("rate_limit_retries")
                .and_then(|s| s.parse::<usize>().ok())
                .unwrap_or(2);
            let base_backoff = parsed
                .fields
                .get("rate_limit_backoff_seconds")
                .and_then(|s| s.parse::<f64>().ok())
                .unwrap_or(60.0);
            let escalate_after = parsed
                .fields
                .get("escalate_after")
                .and_then(|s| s.parse::<usize>().ok());
            let checkpoint_every = parsed
                .fields
                .get("checkpoint_every")
                .and_then(|s| s.parse::<usize>().ok());

            let guard = protect_digest(&root, &protect);
            let config_guard = if protect_configs {
                guardrail_state(&root, &own)
            } else {
                BTreeMap::new()
            };
            let new_state = RunState {
                identity: RunIdentity {
                    frontmatter_sha256: parsed.frontmatter_sha256.clone(),
                    harness: harness.clone(),
                    active_sprint,
                    is_improve,
                },
                run_id: format!("{}-{}", chrono::Utc::now().format("%Y%m%dT%H%M%S"), std::process::id()),
                args: replayable_args(args, target.as_deref(), &goal_path),
                pid: std::process::id(),
                limit,
                guard_digest: sha256_hex(json!([guard, config_guard]).to_string().as_bytes()),
                ..RunState::default()
            };
            let (_lock, mut state) = match loop_state::begin(&log_dir, new_state, fresh) {
                Ok(begun) => begun,
                Err((e, exit)) => {
                    eprintln!("loop {action}: {e}");
                    return ExitCode::from(exit);
                }
            };
            let slop_base = head_slop_counts(&root, &slop_skip);
            let reward_base = HashMap::new();

            let run_started = Instant::now();
            let clock = FeedbackClock::default();
            let initial = evaluate_gates(
                &root,
                &parsed.fields,
                &protect,
                manifest_data.as_ref(),
                active_sprint,
                forbid_slop,
                forbid_reward_hacks,
                &slop_base,
                &reward_base,
                &slop_skip,
                fast_m,
                check_m,
                true,
            );
            let run_id = state.run_id.clone();
            clock.measure(run_started);
            let initial_seconds = clock.seconds.get();
            let initial_failure = initial.first_stop_reason(&state);
            let mut cur_code = initial.exit_code;
            let mut cur_stage = initial.stage;
            let mut cur_output = initial.output;
            let last_manifest = std::cell::RefCell::new(initial.manifest_summary);

            let spent_usd = std::cell::Cell::new(state.spent_usd);
            let write_summary = |exit_code: i32,
                                 reason: &str,
                                 iters: usize,
                                 stage: &str,
                                 check_exit: Option<i32>,
                                 imp: Option<&ImproveState>| {
                let scope_snapshot = last_manifest.borrow().clone();
                let resume_cmd = summary_resume_command(
                    &goal_rel,
                    exit_code,
                    stage,
                    scope_snapshot.as_ref(),
                    active_sprint,
                    is_improve,
                );
                let mut payload = json!({
                    "run_id": run_id,
                    "goal": parsed.fields.get("goal").cloned().unwrap_or_default(),
                    "goal_file": goal_rel,
                    "harness": harness,
                    "iterations_run": iters,
                    "exit_code": exit_code,
                    "exit_reason": reason,
                    "check_exit": check_exit.map(|c| json!(c)).unwrap_or(json!("timeout")),
                    "stage": stage,
                    "active_sprint": active_sprint,
                    "scope": scope_snapshot,
                    "resume_command": resume_cmd,
                    "elapsed_seconds": run_started.elapsed().as_secs_f64(),
                    "initial_verification_seconds": initial_seconds,
                    "verification_seconds": clock.seconds.get(),
                    "verification_rounds": clock.rounds.get(),
                    "spent_usd": spent_usd.get(),
                    "max_cost_usd": effective_max_cost,
                });
                if let Some(st) = imp {
                    payload.as_object_mut().expect("checked invariant").insert(
                        "improve".to_string(),
                        json!({
                            "cycle": st.cycle,
                            "cycles_target": improve_cycles,
                            "stages_completed": st.stages_done,
                            "initial_findings": st.initial_findings,
                            "changed_files": st.changed,
                        }),
                    );
                }
                let enc = format!("{}\n", serde_json::to_string_pretty(&payload).unwrap_or_default());
                let _ = fs::write(log_dir.join(format!("{run_id}-summary.json")), &enc);
                let _ = atomic_write_text_contained(&latest_summary_path, &enc, &log_dir);
                RunState::clear(&log_dir);
            };

            if let Some((reason, exit)) = initial_failure {
                eprintln!("{cur_output}");
                write_summary(exit.into(), reason, 0, &cur_stage, cur_code, None);
                return ExitCode::from(exit);
            }
            if cur_code == Some(0) && !is_improve {
                report_existing_success(last_manifest.borrow().as_ref(), active_sprint);
                write_summary(0, "already_met", 0, &cur_stage, cur_code, None);
                return ExitCode::SUCCESS;
            }

            let ratchet_cfg = ImproveRatchetConfig::from_inputs(
                &parsed.fields,
                ratchet_flag,
                net_negative_flag,
            );
            let mut improve_state = ImproveState::fresh_cycle1();
            let mut cycle_start_files = if is_improve {
                snapshot_files(&root, &own)
            } else {
                BTreeMap::new()
            };
            if is_improve {
                if let Some((loaded, csf)) = load_improve_checkpoint(&log_dir) {
                    improve_state = loaded;
                    cycle_start_files = csf;
                }
                if ratchet_cfg.enabled && improve_state.ratchet_baseline.is_none() {
                    improve_state.ratchet_baseline =
                        Some(crate::improve_ratchet::CycleBaseline::capture(&root));
                }
                let (init_items, audit_text) = collect_project_audit(&root, &audit_repo(&root), &slop_skip);
                improve_state.audit_text = audit_text;
                if improve_state.stages_done.is_empty() {
                    improve_state.initial_findings = init_items.len();
                    let _ = save_improve_checkpoint(
                        &log_dir,
                        &root,
                        &own,
                        &improve_state,
                        &cycle_start_files,
                        false,
                    );
                }
            }

            let mut last_output_norm = normalize_stall_output(&cur_output);
            let mut last_post_state = workspace_state(&root, &own);
            own.insert(".scratch/loop".to_string());

            let mut retry_delay = Duration::ZERO;
            for iter in state.iteration + 1..=limit {
                thread::sleep(std::mem::take(&mut retry_delay));
                if let Some(cap) = effective_max_cost {
                    let cur_spent = spent_usd.get();
                    if cur_spent >= cap || (cap - cur_spent) <= 1e-9 {
                        eprintln!("iteration {iter}: max cost cap reached (${cur_spent:.4} >= ${cap:.4}); stopping");
                        write_summary(2, "cost_cap", iter.saturating_sub(1), &cur_stage, cur_code, is_improve.then_some(&improve_state));
                        return ExitCode::from(2);
                    }
                }
                if iter > 1 && cooldown > 0.0 {
                    thread::sleep(Duration::from_secs_f64(cooldown));
                }
                let mut rate_retry = 0usize;
                let harness_exit: Option<i32>;
                state.iteration = iter;
                loop {
                    state.save(&log_dir, "harness");
                    let cur_parsed = match parse_goal(&goal_path) {
                        Ok(p) => p,
                        Err(_) => {
                            eprintln!("iteration {iter}: goal frontmatter is missing or corrupted; stopping");
                            write_summary(4, "tampered_frontmatter", iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                            return ExitCode::from(4);
                        }
                    };
                    if cur_parsed.frontmatter_sha256 != parsed.frontmatter_sha256
                        || protect_digest(&root, &protect) != guard
                        || (protect_configs && guardrail_state(&root, &own) != config_guard)
                    {
                        eprintln!("iteration {iter}: goal frontmatter or protected files changed; stopping");
                        write_summary(4, "integrity_violation", iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                        return ExitCode::from(4);
                    }
                    let remaining_cost = effective_max_cost.map(|cap| (cap - spent_usd.get()).max(0.0));
                    let iter_fields = fields_for_cost(remaining_cost);
                    let cmd_now = match harness_command(&iter_fields, &harness, state.harness_args(&parsed.fields)) {
                        Ok(c) => c,
                        Err(e) => {
                            eprintln!("{e}");
                            return ExitCode::from(1);
                        }
                    };
                    let imp_block = if is_improve {
                        build_stage_directive(
                            improve_state.idx,
                            improve_state.cycle,
                            improve_cycles,
                            &improve_state.audit_text,
                            &improve_state.changed,
                        )
                    } else {
                        String::new()
                    };
                    let code_str = cur_code
                        .map(|c| c.to_string())
                        .unwrap_or_else(|| "timeout".to_string());
                    let prompt_text = build_iteration_prompt(
                        &parsed.fields,
                        &root,
                        &goal_rel,
                        &trail_rel,
                        &protect_text,
                        &cur_parsed.body,
                        &cur_stage,
                        &code_str,
                        &cur_output,
                        iter,
                        limit,
                        state.unchanged,
                        &imp_block,
                        &improve_state.changed,
                    );
                    let env_map = merged_env(&[], dmb_core::env::STRIPPED_API_KEYS);
                    let iter_start = Instant::now();
                    let run_res = run_cmd_limited(
                        &cmd_now,
                        (iter_m * 60.0).max(1.0),
                        Some(&root),
                        Some(&env_map),
                        Some(prompt_text.as_bytes()),
                    );
                    let (hexit, hlog) = match run_res {
                        Ok(v) => {
                            let code = if v.timed_out { None } else { v.exit_code };
                            (code, v.combined())
                        }
                        Err(e) => {
                            eprintln!("iteration {iter}: failed to launch harness: {e}");
                            write_summary(5, "harness_failure", iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                            return ExitCode::from(5);
                        }
                    };
                    if let Some(iter_cost) = extract_cost_usd_from_log(&hlog) {
                        spent_usd.set(spent_usd.get() + iter_cost);
                    }
                    state.spent_usd = spent_usd.get();
                    state.save(&log_dir, "checking");
                    let log_file = log_dir.join(format!("{run_id}-iteration-{iter}.log"));
                    let _ = fs::write(&log_file, &hlog);
                    if let Ok(mut tf) = fs::OpenOptions::new().append(true).open(&trail_path) {
                        let _ = writeln!(
                            tf,
                            "{}\t{run_id}\t{iter}\t{harness}\t{}\t-\t{:.0}\tharness",
                            now_iso_utc(),
                            hexit.map(|c| c.to_string()).unwrap_or_else(|| "timeout".to_string()),
                            iter_start.elapsed().as_secs_f64()
                        );
                    }
                    // Post-harness tamper checks
                    if parse_goal(&goal_path)
                        .map(|p| p.frontmatter_sha256 != parsed.frontmatter_sha256)
                        .unwrap_or(true)
                    {
                        eprintln!("iteration {iter}: agent changed goal frontmatter; stopping");
                        write_summary(4, "tampered_frontmatter", iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                        return ExitCode::from(4);
                    }
                    let cur_guard = protect_digest(&root, &protect);
                    if cur_guard != guard {
                        eprintln!(
                            "iteration {iter}: agent changed protected files ({}); stopping",
                            changed_keys(&guard, &cur_guard).join(", ")
                        );
                        write_summary(4, "tampered_protected", iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                        return ExitCode::from(4);
                    }
                    if protect_configs {
                        let cur_cfg = guardrail_state(&root, &own);
                        if cur_cfg != config_guard {
                            eprintln!("iteration {iter}: agent changed guardrail configs; stopping");
                            write_summary(4, "tampered_configs", iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                            return ExitCode::from(4);
                        }
                    }

                    if hexit.is_some_and(|code| code != 0) {
                        let (kind, retry_after) = classify_harness_failure(&hlog);
                        if kind == "rate_limit" && rate_retry < max_rate_retries {
                            let delay = retry_after
                                .unwrap_or(0.0)
                                .max(base_backoff * 2f64.powi(rate_retry as i32))
                                .min(3600.0);
                            thread::sleep(Duration::from_secs_f64(delay));
                            rate_retry += 1;
                            continue;
                        }
                        if kind != "other" {
                            if state.use_fallback(&parsed.fields) || state.wait_for_quota(&log_dir, &parsed.fields) {
                                continue;
                            }
                            let reason = format!("{kind}_exhausted");
                            write_summary(5, &reason, iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                            return ExitCode::from(5);
                        }
                    }
                    harness_exit = hexit;
                    break;
                }

                let post_state = workspace_state(&root, &own);
                let progressed = post_state != last_post_state;
                last_post_state = post_state;

                let check_started = Instant::now();
                let res = evaluate_gates(
                    &root,
                    &parsed.fields,
                    &protect,
                    manifest_data.as_ref(),
                    active_sprint,
                    forbid_slop,
                    forbid_reward_hacks,
                    &slop_base,
                    &reward_base,
                    &slop_skip,
                    fast_m,
                    check_m,
                    true,
                );
                clock.measure(check_started);
                if let Some((reason, exit)) = res.stop_reason() {
                    eprintln!("{}", res.output);
                    write_summary(exit.into(), reason, iter, &res.stage, res.exit_code, is_improve.then_some(&improve_state));
                    return ExitCode::from(exit);
                }
                cur_code = res.exit_code;
                cur_stage = res.stage;
                cur_output = res.output;
                *last_manifest.borrow_mut() = res.manifest_summary;


                if cur_code == Some(0) && is_improve {
                    let ctx = ImproveCycleCtx {
                        root: &root,
                        run_id: &run_id,
                        log_dir: &log_dir,
                        own: &own,
                        slop_skip: &slop_skip,
                        protect: &protect,
                        improve_cycles,
                        ratchet_cfg: &ratchet_cfg,
                    };
                    match advance_improve_stage(&ctx, &mut improve_state, &mut cycle_start_files) {
                        ImproveAdvance::NextStage => {
                            state.unchanged = 0;
                            state.consecutive_failures = 0;
                            continue;
                        }
                        ImproveAdvance::Completed => {
                            println!("3-loop improvement complete");
                            write_summary(0, "improve_complete", iter, &cur_stage, cur_code, Some(&improve_state));
                            return ExitCode::SUCCESS;
                        }
                        ImproveAdvance::RatchetRejected(reason) => {
                            cur_code = Some(1);
                            cur_stage = "ratchet".to_string();
                            cur_output = reason;
                        }
                    }
                }

                if cur_code == Some(0) {
                    let deferred_empty = last_manifest
                        .borrow()
                        .as_ref()
                        .and_then(|m| m.get("deferred_slices"))
                        .and_then(Value::as_array)
                        .map(|a| a.is_empty())
                        .unwrap_or(true);
                    if deferred_empty {
                        println!("goal met");
                    } else {
                        println!("goal met for sprint {:?} (deferred slices remain)", active_sprint);
                    }
                    write_summary(0, "goal_met", iter, &cur_stage, cur_code, None);
                    return ExitCode::SUCCESS;
                }

                retry_delay = match state.after_harness(harness_exit, &parsed.fields) {
                    Ok(delay) => delay,
                    Err(reason) => {
                        write_summary(5, reason, iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                        return ExitCode::from(5);
                    }
                };

                let cur_output_norm = normalize_stall_output(&cur_output);
                if progressed || cur_output_norm != last_output_norm {
                    state.unchanged = 0;
                } else {
                    state.unchanged += 1;
                }
                last_output_norm = cur_output_norm;
                if let Some(cap) = effective_max_cost {
                    let cur_spent = spent_usd.get();
                    if cur_spent >= cap || (cap - cur_spent) <= 1e-9 {
                        eprintln!("iteration {iter}: max cost cap reached (${cur_spent:.4} >= ${cap:.4}); stopping");
                        write_summary(2, "cost_cap", iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                        return ExitCode::from(2);
                    }
                }
                state.consecutive_failures += 1;

                if let Some(ce) = checkpoint_every {
                    if iter % ce == 0 {
                        if state.unchanged >= stall_after {
                            write_summary(3, "stalled", iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                            return ExitCode::from(3);
                        }
                        write_summary(6, "checkpoint", iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                        return ExitCode::from(6);
                    }
                }
                let escalates = !state.escalated
                    && !state.on_fallback
                    && escalate_after.is_some_and(|ea| state.consecutive_failures >= ea && iter < limit);
                if escalates {
                    state.escalated = true;
                    state.unchanged = 0;
                } else if state.unchanged >= stall_after {
                    write_summary(3, "stalled", iter, &cur_stage, cur_code, is_improve.then_some(&improve_state));
                    return ExitCode::from(3);
                }
            }
            write_summary(2, "iteration_cap", limit, &cur_stage, cur_code, is_improve.then_some(&improve_state));
            ExitCode::from(2)
        }
        other => {
            eprintln!("loop: unknown action {other:?}");
            print_loop_help();
            ExitCode::from(2)
        }
    }
}
