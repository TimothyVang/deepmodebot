use super::*;

fn run_init_research(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut slug = String::new();
    let mut question = String::new();
    let mut sources = String::new();
    let mut scope = String::new();
    let mut force = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--scope-entities" if i + 1 < args.len() => {
                scope = args[i + 1].clone();
                i += 2;
            }
            "--slug" if i + 1 < args.len() => {
                slug = args[i + 1].clone();
                i += 2;
            }
            "--question" if i + 1 < args.len() => {
                question = args[i + 1].clone();
                i += 2;
            }
            "--sources" if i + 1 < args.len() => {
                sources = args[i + 1].clone();
                i += 2;
            }
            "--force" => {
                force = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            other => {
                eprintln!("dmb-gate gap init-research error: unknown argument `{other}`");
                return ExitCode::from(2);
            }
        }
    }
    let src_list: Vec<String> = sources
        .split(',')
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .collect();
    match init_research_ledger_scoped(&root, &slug, &question, &src_list, &normalize_csv(&scope), force) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_else(|_| "{}".into()));
            } else {
                println!(
                    "initialized: {}",
                    res.get("ledger_path").and_then(Value::as_str).unwrap_or("")
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("dmb-gate gap init-research error: {e}");
            ExitCode::from(1)
        }
    }
}

fn run_record_claim(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "record-claim",
        args,
        &[
            "--dir",
            "--root",
            "--slug",
            "--id",
            "--claim",
            "--evidence-tier",
            "--primary-receipt",
            "--disconfirmation-probe",
            "--disconfirmation-result",
            "--caveat",
            "--question-id",
            "--curation",
            "--tags",
            "--counterfactual",
            "--specific-to-source",
        ],
        &["--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let specific = match a.values.get("--specific-to-source") {
        Some(raw) => match parse_bool_flag(raw) {
            Some(v) => Some(v),
            None => {
                eprintln!("dmb-gate gap record-claim error: --specific-to-source expects true|false");
                return ExitCode::from(2);
            }
        },
        None => None,
    };
    let annotations = ClaimAnnotations {
        question_id: a.get("--question-id").to_string(),
        curation_status: a.get("--curation").to_string(),
        tags: normalize_csv(a.get("--tags")),
        counterfactual_check: a.get("--counterfactual").to_string(),
        specific_to_reference: specific,
    };
    let (dir, root) = (a.dir(), a.root());
    let target = LedgerTarget { dir: dir.as_deref(), root: root.as_deref(), slug: a.slug() };
    let input = ClaimInput {
        id: a.get("--id"),
        claim: a.get("--claim"),
        evidence_tier: a.get("--evidence-tier"),
        primary_receipt: a.get("--primary-receipt"),
        disconfirmation_probe: a.get("--disconfirmation-probe"),
        disconfirmation_result: a.get("--disconfirmation-result"),
        caveat: a.get("--caveat"),
    };
    let res = record_research_claim_annotated(target, &input, &annotations);
    emit_research_result("record-claim", res, a.switches.contains("--json"), |v| {
        let mut out = format!(
            "recorded claim {} ({} total)",
            input.id,
            v.get("total_claims").and_then(Value::as_u64).unwrap_or(0)
        );
        if let Some(s) = v.get("support").and_then(|s| s.get("score")).and_then(Value::as_f64) {
            out.push_str(&format!("\n  local lexical support: {s:.4}"));
        }
        if let Some(w) = v.get("duplicate_warning").and_then(Value::as_str) {
            eprintln!("  warning: {w}");
        }
        out
    })
}

fn run_record_gap(args: &[String]) -> ExitCode {
    let mut dir: Option<PathBuf> = None;
    let mut root: Option<PathBuf> = None;
    let mut slug: Option<String> = None;
    let mut id = String::new();
    let mut capability = String::new();
    let mut source_ref = String::new();
    let mut repo_state = String::new();
    let mut repo_evidence = String::new();
    let mut priority = String::new();
    let mut leverage = String::new();
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--dir" if i + 1 < args.len() => {
                dir = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "--root" if i + 1 < args.len() => {
                root = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "--slug" if i + 1 < args.len() => {
                slug = Some(args[i + 1].clone());
                i += 2;
            }
            "--id" if i + 1 < args.len() => {
                id = args[i + 1].clone();
                i += 2;
            }
            "--capability" if i + 1 < args.len() => {
                capability = args[i + 1].clone();
                i += 2;
            }
            "--source-ref" if i + 1 < args.len() => {
                source_ref = args[i + 1].clone();
                i += 2;
            }
            "--repo-state" if i + 1 < args.len() => {
                repo_state = args[i + 1].clone();
                i += 2;
            }
            "--repo-evidence" if i + 1 < args.len() => {
                repo_evidence = args[i + 1].clone();
                i += 2;
            }
            "--priority" if i + 1 < args.len() => {
                priority = args[i + 1].clone();
                i += 2;
            }
            "--leverage" if i + 1 < args.len() => {
                leverage = args[i + 1].clone();
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            other => {
                eprintln!("dmb-gate gap record-gap error: unknown argument `{other}`");
                return ExitCode::from(2);
            }
        }
    }
    match record_research_gap(
        dir.as_deref(),
        root.as_deref(),
        slug.as_deref(),
        &id,
        &capability,
        &source_ref,
        &repo_state,
        &repo_evidence,
        &priority,
        &leverage,
    ) {
        Ok(res) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&res).unwrap_or_else(|_| "{}".into()));
            } else {
                println!(
                    "recorded gap {} ({} total)",
                    id,
                    res.get("total_gaps").and_then(Value::as_u64).unwrap_or(0)
                );
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("dmb-gate gap record-gap error: {e}");
            ExitCode::from(1)
        }
    }
}

fn format_verify_research_text(res: &Value) -> String {
    let mut out = format!(
        "research-verify [{}]: claims={}, gaps={}",
        res.get("status").and_then(Value::as_str).unwrap_or("NEEDS_WORK"),
        res.get("claims_count").and_then(Value::as_u64).unwrap_or(0),
        res.get("gaps_count").and_then(Value::as_u64).unwrap_or(0),
    );
    for v in res.get("violations").and_then(Value::as_array).into_iter().flatten().filter_map(Value::as_str) {
        out.push_str(&format!("\n  VIOLATION: {v}"));
    }
    for w in res.get("warnings").and_then(Value::as_array).into_iter().flatten().filter_map(Value::as_str) {
        out.push_str(&format!("\n  WARNING: {w}"));
    }
    if let Some(rp) = res.get("rendered_path").and_then(Value::as_str) {
        out.push_str(&format!("\n  rendered: {rp}"));
    }
    out
}

fn run_verify_research(args: &[String]) -> ExitCode {
    let mut render_out: Option<PathBuf> = None;
    let mut filtered = Vec::with_capacity(args.len());
    let mut i = 0;
    while i < args.len() {
        if args[i] == "--render" {
            if i + 1 < args.len() && !args[i + 1].starts_with('-') {
                render_out = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            } else {
                render_out = Some(PathBuf::new());
                i += 1;
            }
        } else {
            filtered.push(args[i].clone());
            i += 1;
        }
    }
    let a = match SubArgs::parse(
        "verify-research",
        &filtered,
        &["--dir", "--root", "--slug", "--min-support"],
        &["--strict", "--require-gap-matrix", "--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let min_support = match a.values.get("--min-support") {
        Some(raw) => match raw.parse::<f64>() {
            Ok(v) if (0.0..=1.0).contains(&v) => Some(v),
            _ => {
                eprintln!("dmb-gate gap verify-research error: --min-support expects a number in 0..=1");
                return ExitCode::from(2);
            }
        },
        None => None,
    };
    let (dir, root) = (a.dir(), a.root());
    let res = verify_research_ledger_with_support(
        dir.as_deref(),
        root.as_deref(),
        a.slug(),
        a.switches.contains("--strict"),
        a.switches.contains("--require-gap-matrix"),
        render_out.as_deref(),
        min_support,
    );
    let ok = res.as_ref().is_ok_and(|v| v.get("ok").and_then(Value::as_bool) == Some(true));
    let code = emit_research_result("verify-research", res, a.switches.contains("--json"), format_verify_research_text);
    if code == ExitCode::SUCCESS && !ok { ExitCode::from(1) } else { code }
}

fn parse_bool_flag(raw: &str) -> Option<bool> {
    match raw.trim().to_ascii_lowercase().as_str() {
        "true" | "yes" | "1" => Some(true),
        "false" | "no" | "0" => Some(false),
        _ => None,
    }
}

struct SubArgs {
    pub(crate) values: BTreeMap<&'static str, String>,
    switches: BTreeSet<&'static str>,
}

impl SubArgs {
    pub(crate) fn parse(sub: &str, args: &[String], valued: &[&'static str], switches: &[&'static str]) -> Result<Self, ExitCode> {
        let mut out = SubArgs { values: BTreeMap::new(), switches: BTreeSet::new() };
        let mut i = 0;
        while i < args.len() {
            let a = args[i].as_str();
            if let Some(flag) = valued.iter().find(|f| **f == a).filter(|_| i + 1 < args.len()) {
                out.values.insert(flag, args[i + 1].clone());
                i += 2;
            } else if let Some(flag) = switches.iter().find(|f| **f == a) {
                out.switches.insert(flag);
                i += 1;
            } else {
                eprintln!("dmb-gate gap {sub} error: unknown argument `{a}`");
                return Err(ExitCode::from(2));
            }
        }
        Ok(out)
    }

    pub(crate) fn get(&self, flag: &str) -> &str {
        self.values.get(flag).map_or("", String::as_str)
    }

    pub(crate) fn dir(&self) -> Option<PathBuf> {
        self.values.get("--dir").map(PathBuf::from)
    }

    pub(crate) fn root(&self) -> Option<PathBuf> {
        self.values.get("--root").map(PathBuf::from)
    }

    pub(crate) fn slug(&self) -> Option<&str> {
        self.values.get("--slug").map(String::as_str)
    }
}

fn emit_research_result(sub: &str, res: Result<Value, String>, as_json: bool, summary: impl FnOnce(&Value) -> String) -> ExitCode {
    match res {
        Ok(v) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&v).unwrap_or_else(|_| "{}".into()));
            } else {
                println!("{}", summary(&v));
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("dmb-gate gap {sub} error: {e}");
            ExitCode::from(1)
        }
    }
}

fn run_add_question(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "add-question",
        args,
        &["--dir", "--root", "--slug", "--id", "--question", "--priority", "--discovered-by"],
        &["--force", "--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let (dir, root) = (a.dir(), a.root());
    let target = LedgerTarget { dir: dir.as_deref(), root: root.as_deref(), slug: a.slug() };
    let res = add_research_question(
        target,
        a.get("--id"),
        a.get("--question"),
        a.get("--priority"),
        a.get("--discovered-by"),
        a.switches.contains("--force"),
    );
    emit_research_result("add-question", res, a.switches.contains("--json"), |v| {
        format!(
            "recorded question {} ({} total)",
            v["recorded_question"]["id"].as_str().unwrap_or(""),
            v["total_questions"].as_u64().unwrap_or(0)
        )
    })
}

fn run_update_question(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "update-question",
        args,
        &["--dir", "--root", "--slug", "--id", "--status", "--priority", "--error"],
        &["--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let (dir, root) = (a.dir(), a.root());
    let target = LedgerTarget { dir: dir.as_deref(), root: root.as_deref(), slug: a.slug() };
    let res = update_research_question(
        target,
        a.get("--id"),
        a.get("--status"),
        a.get("--priority"),
        a.values.get("--error").map(String::as_str),
    );
    emit_research_result("update-question", res, a.switches.contains("--json"), |v| {
        let q = &v["updated_question"];
        format!(
            "updated question {} -> {} ({})",
            q["id"].as_str().unwrap_or(""),
            q["status"].as_str().unwrap_or(""),
            q["priority"].as_str().unwrap_or("")
        )
    })
}

fn run_curate_claim(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "curate-claim",
        args,
        &["--dir", "--root", "--slug", "--id", "--status", "--tags"],
        &["--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let (dir, root) = (a.dir(), a.root());
    let tags = a.values.get("--tags").map(|t| normalize_csv(t));
    let res = curate_research_claim(
        dir.as_deref(),
        root.as_deref(),
        a.slug(),
        a.get("--id"),
        a.get("--status"),
        tags.as_deref(),
    );
    emit_research_result("curate-claim", res, a.switches.contains("--json"), |v| {
        let c = &v["curated_claim"];
        format!(
            "curated claim {} -> {}",
            c["id"].as_str().unwrap_or(""),
            c["curation_status"].as_str().unwrap_or("")
        )
    })
}

fn run_record_contradiction(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "record-contradiction",
        args,
        &[
            "--dir",
            "--root",
            "--slug",
            "--id",
            "--claim-a",
            "--claim-b",
            "--summary",
            "--status",
            "--resolution",
            "--resolution-question",
        ],
        &["--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let (dir, root) = (a.dir(), a.root());
    let target = LedgerTarget { dir: dir.as_deref(), root: root.as_deref(), slug: a.slug() };
    let input = ContradictionInput {
        id: a.get("--id"),
        claim_a: a.get("--claim-a"),
        claim_b: a.get("--claim-b"),
        summary: a.get("--summary"),
        status: a.get("--status"),
        resolution: a.get("--resolution"),
        resolution_question: a.get("--resolution-question"),
    };
    let res = record_research_contradiction(target, &input);
    emit_research_result("record-contradiction", res, a.switches.contains("--json"), |v| {
        let x = &v["recorded_contradiction"];
        format!(
            "recorded contradiction {} [{}] ({} total)",
            x["id"].as_str().unwrap_or(""),
            x["status"].as_str().unwrap_or(""),
            v["total_contradictions"].as_u64().unwrap_or(0)
        )
    })
}

fn run_check_citations(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse(
        "check-citations",
        args,
        &["--dir", "--root", "--slug", "--file"],
        &["--repair", "--strict", "--json"],
    ) {
        Ok(a) => a,
        Err(code) => return code,
    };
    if a.get("--file").is_empty() {
        eprintln!("dmb-gate gap check-citations error: --file <report.md> is required");
        return ExitCode::from(2);
    }
    let (dir, root) = (a.dir(), a.root());
    let res = check_research_citations(
        dir.as_deref(),
        root.as_deref(),
        a.slug(),
        Path::new(a.get("--file")),
        a.switches.contains("--repair"),
    );
    let ok = res.as_ref().is_ok_and(|v| v["ok"].as_bool() == Some(true));
    let code = emit_research_result("check-citations", res, a.switches.contains("--json"), |v| {
        format!(
            "check-citations [{}]: canonical={}, inline={}, invalid_inline={}, unmatched_refs={}, uncited={}",
            if v["ok"].as_bool() == Some(true) { "OK" } else { "CITATION_DRIFT" },
            v["canonical_count"],
            v["inline_refs"].as_array().map_or(0, Vec::len),
            v["invalid_inline"],
            v["unmatched_refs"],
            v["uncited_canonical"].as_array().map_or(0, Vec::len)
        )
    });
    if code == ExitCode::SUCCESS && a.switches.contains("--strict") && !ok {
        return ExitCode::from(1);
    }
    code
}

fn run_research_status(args: &[String]) -> ExitCode {
    let a = match SubArgs::parse("status", args, &["--dir", "--root", "--slug"], &["--json"]) {
        Ok(a) => a,
        Err(code) => return code,
    };
    let (dir, root) = (a.dir(), a.root());
    let res = research_status(dir.as_deref(), root.as_deref(), a.slug());
    emit_research_result("status", res, a.switches.contains("--json"), |v| {
        let mut out = format!(
            "research-status [{}]: questions {}/{} resolved, claims={}, open contradictions={}",
            if v["ready"].as_bool() == Some(true) { "READY" } else { "NOT_READY" },
            v["questions"]["resolved"],
            v["questions"]["total"],
            v["claims"]["total"],
            v["contradictions"]["open"]
        );
        for b in v["blockers"].as_array().into_iter().flatten().filter_map(Value::as_str) {
            out.push_str(&format!("\n  BLOCKER: {b}"));
        }
        out
    })
}

pub(crate) const GAP_USAGE: &str = "usage: dmb-gate gap <subcommand> [options]
  scan                 [--root DIR] [--advisory] [--json]
  init-research        --root DIR --slug SLUG --question Q [--sources a,b] [--scope-entities a,b] [--force] [--json]
  add-question         (--dir D | --root R --slug S) --question Q [--id QN] [--priority high|medium|low] [--discovered-by WHO] [--force] [--json]
  update-question      (--dir D | --root R --slug S) --id QN [--status pending|in_progress|resolved|failed|discarded] [--priority P] [--error TEXT] [--json]
  record-claim         (--dir D | --root R --slug S) --id C --claim TEXT --evidence-tier T --primary-receipt R --disconfirmation-probe P --disconfirmation-result survived|qualified|refuted [--caveat B] [--question-id QN] [--curation raw|curated|discarded] [--tags a,b] [--counterfactual TEXT] [--specific-to-source true|false] [--json]
  curate-claim         (--dir D | --root R --slug S) --id C [--status raw|curated|discarded] [--tags a,b] [--json]
  record-contradiction (--dir D | --root R --slug S) --claim-a C --claim-b C --summary TEXT [--id XN] [--status open|resolved] [--resolution TEXT] [--resolution-question QN] [--json]
  record-gap           (--dir D | --root R --slug S) --id G --capability TEXT --source-ref R --repo-state S --repo-evidence R --priority P0|P1|P2 --leverage TEXT [--json]
  status               (--dir D | --root R --slug S) [--json]
  check-citations      (--dir D | --root R --slug S) --file REPORT.md [--repair] [--strict] [--json]
  verify-research      (--dir D | --root R --slug S) [--strict] [--require-gap-matrix] [--min-support 0..1] [--render [OUT.md]] [--json]";

pub(crate) fn run_scan(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut advisory = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "scan" | "--fail-on-p1" => i += 1,
            "--advisory" => {
                advisory = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            other => {
                eprintln!("dmb-gate gap scan error: unknown argument `{other}`");
                return ExitCode::from(2);
            }
        }
    }

    let root = real_path(&root);
    let (files_checked, findings) = scan_repo_gaps(&root);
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
            files_checked,
            p0,
            p1,
            p2,
            items.join(",")
        );
    } else {
        println!(
            "dmb-gate gap [{}]: {} file(s) — P0:{} P1:{} P2:{}",
            if ok { "OK" } else { "GAPS_FOUND" },
            files_checked,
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

    if advisory || ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

pub(crate) fn dispatch_research_subcmd(name: &str, rest: &[String]) -> Option<ExitCode> {
    let is_known = matches!(
        name,
        "init-research"
            | "record-claim"
            | "record-gap"
            | "verify-research"
            | "add-question"
            | "update-question"
            | "curate-claim"
            | "record-contradiction"
            | "check-citations"
            | "status"
    );
    if is_known && rest.iter().any(|a| a == "--help" || a == "-h") {
        println!("Usage: dmb research {name} [options]\n\n{GAP_USAGE}");
        return Some(ExitCode::SUCCESS);
    }
    match name {
        "init-research" => Some(run_init_research(rest)),
        "record-claim" => Some(run_record_claim(rest)),
        "record-gap" => Some(run_record_gap(rest)),
        "verify-research" => Some(run_verify_research(rest)),
        "add-question" => Some(run_add_question(rest)),
        "update-question" => Some(run_update_question(rest)),
        "curate-claim" => Some(run_curate_claim(rest)),
        "record-contradiction" => Some(run_record_contradiction(rest)),
        "check-citations" => Some(run_check_citations(rest)),
        "status" => Some(run_research_status(rest)),
        _ => None,
    }
}
