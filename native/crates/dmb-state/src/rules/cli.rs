use super::*;

fn confirm_owner(question: &str) -> Result<bool, String> {
    if !io::stdin().is_terminal() {
        return Err("this asks the owner to confirm with y/N, so run it in your own terminal".to_string());
    }
    print!("{question} [y/N] ");
    let _ = io::stdout().flush();
    let mut line = String::new();
    if io::stdin().read_line(&mut line).is_err() {
        return Ok(false);
    }
    let ans = line.trim().to_ascii_lowercase();
    Ok(ans == "y" || ans == "yes")
}

fn print_changes(changes: &[Value]) {
    for c in changes {
        let item = c["item"].as_str().unwrap_or("");
        let where_s = if let Some(rest) = item.strip_prefix(MEMORY_PREFIX) {
            format!("memory convention {rest}")
        } else {
            item.to_string()
        };
        let kind = c["kind"].as_str().unwrap_or("");
        let extra = if kind == "proposal" {
            format!(
                "  by {}: {}",
                c["by"].as_str().unwrap_or("agent"),
                c["reason"].as_str().unwrap_or("")
            )
        } else {
            String::new()
        };
        println!(
            "[{}] {}  {}  +{} -{}{}",
            c["id"].as_str().unwrap_or(""),
            clean_text(&where_s),
            kind,
            c["added"].as_u64().unwrap_or(0),
            c["removed"].as_u64().unwrap_or(0),
            extra
        );
        if let Some(diff) = c["diff"].as_array() {
            for line in diff.iter().take(DIFF_LINES_SHOWN) {
                if let Some(s) = line.as_str() {
                    println!("    {s}");
                }
            }
            if diff.len() > DIFF_LINES_SHOWN {
                println!("    ... {} more lines", diff.len() - DIFF_LINES_SHOWN);
            }
        }
    }
}

fn scope_flag(root: &Path) -> &'static str {
    if is_user_root(root) {
        " --user"
    } else {
        ""
    }
}

fn warn_untrusted(root: &Path, ledger: &Value) {
    let w = trust_warning(root, ledger);
    if !w.is_empty() {
        println!(
            "WARNING: {LEDGER_REL} cannot be trusted: {}. Restore it with `git checkout HEAD -- {STORE_REL}`.",
            w.trim_end_matches('.')
        );
    }
}

fn arg_val(args: &[String], name: &str) -> Option<String> {
    let prefix = format!("{name}=");
    let mut i = 0;
    while i < args.len() {
        if args[i] == name {
            return args.get(i + 1).cloned();
        }
        if let Some(v) = args[i].strip_prefix(&prefix) {
            return Some(v.to_string());
        }
        i += 1;
    }
    None
}

fn arg_has(args: &[String], name: &str) -> bool {
    args.iter().any(|a| a == name)
}

fn positional_ids(args: &[String]) -> Vec<String> {
    let mut out = Vec::new();
    let mut i = 0;
    while i < args.len() {
        let a = args[i].as_str();
        if a == "--root" {
            i += 2;
            continue;
        }
        if a.starts_with("--") {
            i += 1;
            continue;
        }
        out.push(a.to_string());
        i += 1;
    }
    out
}

fn run_ledger_cli_inner(args: &[String]) -> Result<i32, String> {
    let Some(cmd) = args.first().map(String::as_str) else {
        return Err("usage: rules <status|review|log|propose|check|guard|init|approve|reject|watch> ...".to_string());
    };
    let rest = &args[1..];
    if cmd == "watch" {
        return run_watch_cli_inner(rest);
    }
    if cmd == "guard" {
        let mut buf = String::new();
        let _ = io::stdin().read_to_string(&mut buf);
        let req: Value = serde_json::from_str(&buf).unwrap_or_else(|_| json!({}));
        let cwd_s = req
            .get("cwd")
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
            .map(String::from)
            .unwrap_or_else(|| {
                env::current_dir()
                    .map(|p| p.to_string_lossy().into_owned())
                    .unwrap_or_else(|_| ".".to_string())
            });
        let paths: Vec<String> = req
            .get("paths")
            .and_then(Value::as_array)
            .map(|a| a.iter().filter_map(Value::as_str).map(String::from).collect())
            .unwrap_or_default();
        let command = req.get("command").and_then(Value::as_str).unwrap_or("");
        let reason = guard_check(Path::new(&cwd_s), &paths, command)?;
        if let Some(ref r) = reason {
            notify_blocked(r, &cwd_s);
        }
        println!(
            "{}",
            json!({
                "block": reason.is_some(),
                "reason": reason.unwrap_or_default(),
            })
        );
        return Ok(0);
    }

    let is_user = arg_has(rest, "--user");
    let root_arg = arg_val(rest, "--root").unwrap_or_else(|| ".".to_string());
    let root = if is_user {
        user_home()
    } else {
        project_root(Path::new(&root_arg))
    };
    let as_json = arg_has(rest, "--json");

    match cmd {
        "status" => {
            let res = status(&root)?;
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).expect("valid json"));
                return Ok(0);
            }
            let flag = scope_flag(&root);
            if !res["enabled"].as_bool().unwrap_or(false) {
                let rfs = res["rule_files"].as_array().cloned().unwrap_or_default();
                println!(
                    "Rule approval is off in {}. Rule files agents load here ({}):",
                    root.display(),
                    rfs.len()
                );
                for it in rfs {
                    if let Some(s) = it.as_str() {
                        println!("  {}", clean_text(s));
                    }
                }
                println!("The owner turns approval on with `deepmodebot rules init{flag}`.");
                return Ok(0);
            }
            let prob = res["problem"].as_str().unwrap_or("");
            if !prob.is_empty() {
                println!(
                    "WARNING: {LEDGER_REL} cannot be trusted: {}. Restore it with `git checkout HEAD -- {STORE_REL}`.",
                    clean_text(prob).trim_end_matches('.')
                );
                if res["items"].as_array().is_none_or(|a| a.is_empty()) {
                    return Ok(1);
                }
            }
            let items = res["items"].as_array().cloned().unwrap_or_default();
            let approved_cnt = items
                .iter()
                .filter(|r| r["state"].as_str() == Some("approved"))
                .count();
            let pending = res["pending"].as_u64().unwrap_or(0);
            println!(
                "Rule ledger for {}: {approved_cnt} approved, {pending} pending",
                root.display()
            );
            for row in &items {
                let st = row["state"].as_str().unwrap_or("");
                let note = if st == "changed" {
                    format!("  {} unapproved change(s)", row["pending"].as_u64().unwrap_or(0))
                } else {
                    String::new()
                };
                let at = row["approved_at"].as_str().unwrap_or("");
                let when = if st == "approved" && !at.is_empty() {
                    format!("  approved {at}")
                } else {
                    String::new()
                };
                println!(
                    "  {:<9} {}{}{}",
                    st.to_ascii_uppercase(),
                    clean_text(row["item"].as_str().unwrap_or("")),
                    note,
                    when
                );
            }
            if let Some(props) = res["proposals"].as_array() {
                for p in props {
                    println!(
                        "  PROPOSAL  {}  [{}] by {}: {}",
                        clean_text(p["item"].as_str().unwrap_or("")),
                        p["id"].as_str().unwrap_or(""),
                        p["by"].as_str().unwrap_or(""),
                        p["reason"].as_str().unwrap_or("")
                    );
                }
            }
            if pending > 0 {
                println!(
                    "Review with `deepmodebot rules review{flag}`; decide with `deepmodebot rules approve{flag} <id>` or `reject{flag} <id>`."
                );
            }
            Ok(0)
        }
        "review" => {
            let ledger = require_ledger(&root)?;
            let changes = pending_changes(&root, &Source::new(&root, SourceMode::Work), &ledger, true, true)?;
            if as_json {
                println!("{}", serde_json::to_string_pretty(&changes).expect("valid json"));
                return Ok(0);
            }
            warn_untrusted(&root, &ledger);
            if changes.is_empty() {
                println!("No pending rule changes.");
            } else {
                print_changes(&changes);
                let flag = scope_flag(&root);
                println!(
                    "{} pending. Owner: `deepmodebot rules approve{flag} <id> ...` or `deepmodebot rules reject{flag} <id> ...` (`--all` for everything).",
                    changes.len()
                );
            }
            Ok(0)
        }
        "log" => {
            let ledger = require_ledger(&root)?;
            let history = ledger["history"].as_array().cloned().unwrap_or_default();
            if as_json {
                println!("{}", serde_json::to_string_pretty(&history).expect("valid json"));
                return Ok(0);
            }
            warn_untrusted(&root, &ledger);
            for e in &history {
                let act = e["action"].as_str().unwrap_or("?");
                let at = e["at"].as_str().unwrap_or("");
                if matches!(act, "init" | "reset") {
                    let cnt = e["items"].as_array().map(|a| a.len()).unwrap_or(0);
                    println!("{at}  {act:<7} baseline of {cnt} rule(s)");
                } else {
                    let by = if e["kind"].as_str() == Some("proposal") {
                        format!(" (proposed by {})", e["by"].as_str().unwrap_or("agent"))
                    } else {
                        String::new()
                    };
                    println!(
                        "{}",
                        clean_text(&format!(
                            "{at}  {act:<7} {} [{}] {} +{} -{} {}{by}",
                            e["item"].as_str().unwrap_or(""),
                            e["change"].as_str().unwrap_or(""),
                            e["kind"].as_str().unwrap_or(""),
                            e["added"].as_u64().unwrap_or(0),
                            e["removed"].as_u64().unwrap_or(0),
                            e["summary"].as_str().unwrap_or("")
                        ))
                    );
                }
            }
            Ok(0)
        }
        "propose" => {
            let item = arg_val(rest, "--item").ok_or("propose requires --item")?;
            let file = arg_val(rest, "--file").ok_or("propose requires --file")?;
            let reason = arg_val(rest, "--reason").ok_or("propose requires --reason")?;
            let by = arg_val(rest, "--by").unwrap_or_else(|| "agent".to_string());
            let bytes = fs::read(&file).map_err(|e| format!("read {file}: {e}"))?;
            let prop = propose(&root, &item, &bytes, &reason, &by)?;
            let flag = scope_flag(&root);
            println!(
                "Proposed [{}] for {}. The rule file is unchanged until the owner runs `deepmodebot rules review{flag}` and `deepmodebot rules approve{flag} {}`.",
                prop["id"].as_str().unwrap_or(""),
                prop["item"].as_str().unwrap_or(""),
                prop["id"].as_str().unwrap_or(""),
            );
            Ok(0)
        }
        "check" => {
            let staged = arg_has(rest, "--staged");
            let base = arg_val(rest, "--base");
            let res = check(&root, staged, base.as_deref());
            let ok = res["ok"].as_bool().unwrap_or(false);
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).expect("valid json"));
            } else if res["enabled"].as_bool().unwrap_or(false) {
                let findings = res["findings"].as_array().cloned().unwrap_or_default();
                println!(
                    "rule-gate [{}]: {} finding(s)",
                    if ok { "OK" } else { "BLOCKED" },
                    findings.len()
                );
                for f in findings {
                    println!(
                        "  {} [{}:{}] {} -> {}",
                        f["file"].as_str().unwrap_or(""),
                        f["severity"].as_str().unwrap_or(""),
                        f["rule"].as_str().unwrap_or(""),
                        f["message"].as_str().unwrap_or(""),
                        f["fix"].as_str().unwrap_or(""),
                    );
                }
            } else {
                println!("rule-gate [OFF]: no owner rule ledger in this repo");
            }
            Ok(if ok { 0 } else { 1 })
        }
        "init" => {
            let accept_current = arg_has(rest, "--accept-current");
            let src = Source::new(&root, SourceMode::Work);
            let empty = BTreeMap::new();
            let items: Vec<String> = load_state(&root, &src, &empty, true)?
                .0
                .into_iter()
                .filter_map(|(k, v)| v.map(|_| k))
                .collect();
            let question = if is_user_root(&root) && !accept_current {
                println!(
                    "Turning on approval for the user-level agent rules in {}. Nothing is approved yet: these {} files will each wait for your review (`deepmodebot rules review --user`):",
                    root.display(),
                    items.len()
                );
                "Turn it on and review them next?"
            } else {
                println!(
                    "Turning on rule approval in {}. These {} rules become the approved baseline:",
                    root.display(),
                    items.len()
                );
                "Approve all of them exactly as they are now?"
            };
            for it in &items {
                println!("  {}", clean_text(it));
            }
            if !confirm_owner(question)? {
                println!("Nothing changed. Fix or remove unwanted rules first, then run init again.");
                return Ok(1);
            }
            init_ledger(&root, accept_current || !is_user_root(&root))?;
            if is_user_root(&root) {
                println!(
                    "User rule approval is on. Agents can no longer change these files; review the pending ones with `deepmodebot rules review --user`."
                );
            } else {
                println!(
                    "Rule approval is on. Commit {STORE_REL}/ so every clone and CI run enforces it."
                );
            }
            Ok(0)
        }
        "approve" | "reject" => {
            let is_approve = cmd == "approve";
            let select_all = arg_has(rest, "--all");
            let ids = positional_ids(rest);
            let ledger = require_ledger(&root)?;
            let changes = pending_changes(&root, &Source::new(&root, SourceMode::Work), &ledger, true, true)?;
            if select_all && changes.is_empty() {
                println!("No pending rule changes.");
                return Ok(0);
            }
            let chosen = select_changes(&changes, &ids, select_all)?;
            warn_untrusted(&root, &ledger);
            print_changes(&chosen);
            let verb = if is_approve { "Approve" } else { "Reject" };
            if !confirm_owner(&format!("{verb} these {} change(s)?", chosen.len()))? {
                println!("Nothing changed.");
                return Ok(1);
            }
            let chosen_ids: Vec<String> = chosen
                .iter()
                .filter_map(|c| c.get("id").and_then(Value::as_str).map(String::from))
                .collect();
            let done = decide(&root, &chosen_ids, is_approve, false)?;
            let record = if is_user_root(&root) {
                format!("Recorded in {}.", root.join(STORE_REL).display())
            } else {
                format!("Commit {STORE_REL}/ with the rule files to record it.")
            };
            if is_approve {
                println!("Approved {} change(s). {record}", done.len());
            } else {
                println!(
                    "Rejected {} change(s); the rules are back to their approved text. {record}",
                    done.len()
                );
            }
            Ok(0)
        }
        other => Err(format!("unknown rules subcommand: {other}")),
    }
}

fn run_watch_cli_inner(args: &[String]) -> Result<i32, String> {
    // Allow either `rules-watch check ...`, `rules-watch blocked ...`, or direct flags defaulting to `check`.
    let (cmd, rest) = match args.first().map(String::as_str) {
        Some("check") => ("check", &args[1..]),
        Some("blocked") => ("blocked", &args[1..]),
        Some(other) if !other.starts_with('-') => {
            return Err(format!("unknown watch subcommand: {other}"));
        }
        _ => ("check", args),
    };
    if cmd == "blocked" {
        let reason = arg_val(rest, "--reason").ok_or("blocked requires --reason")?;
        let cwd = arg_val(rest, "--cwd").unwrap_or_default();
        notify_blocked(&reason, &cwd);
        return Ok(0);
    }
    let cwd_opt = arg_val(rest, "--cwd").map(PathBuf::from);
    let notify_raw = arg_val(rest, "--notify").unwrap_or_default();
    let fmt = arg_val(rest, "--format").unwrap_or_else(|| "text".to_string());
    if !matches!(fmt.as_str(), "text" | "json" | "claude" | "omp" | "agy") {
        return Err(format!("unknown format: {fmt}"));
    }
    let channels: HashSet<String> = notify_raw
        .split(',')
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(String::from)
        .collect();
    for ch in &channels {
        if !matches!(ch.as_str(), "toast" | "orca") {
            return Err(format!("unknown channel(s): {ch}"));
        }
    }
    let notice = watch_check(cwd_opt.as_deref(), &channels);
    let out = watch_render(&notice, &fmt);
    if !out.is_empty() {
        println!("{out}");
    }
    Ok(0)
}

pub fn run_ledger_cli(args: &[String]) -> ExitCode {
    match run_ledger_cli_inner(args) {
        Ok(c) => ExitCode::from(c as u8),
        Err(msg) => {
            eprintln!("rules: {msg}");
            ExitCode::from(1)
        }
    }
}

pub fn run_watch_cli(args: &[String]) -> ExitCode {
    match run_watch_cli_inner(args) {
        Ok(c) => ExitCode::from(c as u8),
        Err(msg) => {
            eprintln!("rules-watch: {msg}");
            ExitCode::from(1)
        }
    }
}
