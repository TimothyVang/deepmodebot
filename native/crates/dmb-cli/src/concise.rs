use dmb_core::process::run_cmd;
use serde_json::Value;
use std::collections::VecDeque;
use std::io::{self, BufRead};
use std::process::ExitCode;
use std::time::{Duration, Instant};

fn summarize(input: impl BufRead) -> io::Result<String> {
    let mut selected = Vec::new();
    let mut tail = VecDeque::new();
    let mut count = 0;
    for line in input.lines() {
        let line = line?;
        let line = line.trim();
        if line.is_empty() {
            continue;
        }
        count += 1;
        let text: String = line.chars().take(300).collect();
        let lower = text.to_ascii_lowercase();
        let important = [
            "error",
            "fail",
            "panic",
            "blocked",
            "exception",
            "assertion",
            "warning:",
        ]
        .iter()
        .any(|term| lower.contains(term));
        if important && selected.len() < 12 && !selected.contains(&text) {
            selected.push(text);
        } else if tail.back() != Some(&text) {
            if tail.len() == 6 {
                tail.pop_front();
            }
            tail.push_back(text);
        }
    }
    let omitted = count - selected.len() - tail.len();
    if omitted > 0 {
        selected.push(format!("... {omitted} lines omitted ..."));
    }
    selected.extend(tail);
    Ok(selected.join("\n"))
}

pub fn compact(args: &[String]) -> ExitCode {
    if !args.is_empty() {
        eprintln!("Usage: dmb compact < log.txt (summary only; preserve the original command exit status)");
        return if args == ["--help"] {
            ExitCode::SUCCESS
        } else {
            ExitCode::from(2)
        };
    }
    match summarize(io::stdin().lock()) {
        Ok(text) => {
            println!("{text}");
            ExitCode::SUCCESS
        }
        Err(err) => {
            eprintln!("Cannot read log: {err}");
            ExitCode::FAILURE
        }
    }
}

#[derive(Debug, PartialEq)]
enum Checks {
    Waiting,
    Finished(String),
    Blocked(String),
}

fn check_state(item: &Value, head: &str) -> Checks {
    if item["headRefOid"].as_str() != Some(head) {
        return Checks::Blocked("PR head changed or unavailable. Review the new head.".into());
    }
    if item["state"] != "OPEN" {
        return Checks::Blocked(format!("PR is no longer open ({})", item["state"]));
    }
    let Some(checks) = item["statusCheckRollup"].as_array() else {
        return Checks::Waiting;
    };
    let mut pending = checks.is_empty();
    let mut failures = Vec::new();
    for check in checks {
        let status = check["conclusion"]
            .as_str()
            .filter(|s| !s.is_empty())
            .or_else(|| check["state"].as_str())
            .unwrap_or("PENDING");
        match status {
            "SUCCESS" | "NEUTRAL" | "SKIPPED" => {}
            "PENDING" | "EXPECTED" => pending = true,
            _ => {
                let name = check["name"]
                    .as_str()
                    .or_else(|| check["context"].as_str())
                    .unwrap_or("check");
                let link = check["detailsUrl"]
                    .as_str()
                    .or_else(|| check["targetUrl"].as_str())
                    .unwrap_or("");
                failures.push(format!("{name} {status} {link}"));
            }
        }
    }
    if !failures.is_empty() {
        return Checks::Blocked(failures.join("\n"));
    }
    if pending {
        return Checks::Waiting;
    }
    Checks::Finished(format!(
        "{} reported checks finished without failures. Confirm required contexts before merge.",
        checks.len()
    ))
}

fn valid_repo(repo: &str) -> bool {
    let Some((owner, name)) = repo.split_once('/') else {
        return false;
    };
    [owner, name].iter().all(|s| {
        !s.is_empty()
            && !s.starts_with('-')
            && s.bytes()
                .all(|b| b.is_ascii_alphanumeric() || b"._-".contains(&b))
    })
}

fn wait_for_checks(number: &str, repo: &str, head: &str) -> Result<String, String> {
    let started = Instant::now();
    let mut errors = 0;
    let mut delay = 5;
    while started.elapsed() < Duration::from_secs(3600) {
        let result = run_cmd(
            "gh",
            &[
                "pr",
                "view",
                number,
                "-R",
                repo,
                "--json",
                "headRefOid,state,statusCheckRollup",
            ],
        );
        if result.code != 0 {
            errors += 1;
            if errors >= 3 {
                return Err(format!(
                    "gh pr view failed after three attempts: {}",
                    result.stderr.trim()
                ));
            }
        } else {
            errors = 0;
            let item: Value = serde_json::from_str(&result.stdout).map_err(|e| e.to_string())?;
            match check_state(&item, head) {
                Checks::Finished(msg) => return Ok(msg),
                Checks::Blocked(msg) => return Err(msg),
                Checks::Waiting => {}
            }
            if started.elapsed().as_secs() >= 90
                && item["statusCheckRollup"]
                    .as_array()
                    .is_none_or(Vec::is_empty)
            {
                return Err(
                    "No checks reported within 90s. Verify the repository's required checks."
                        .into(),
                );
            }
        }
        std::thread::sleep(Duration::from_secs(delay));
        delay = (delay * 2).min(45);
    }
    Err("Checks still pending after one hour. Resume watching the same head.".into())
}

pub fn watch_pr(args: &[String]) -> ExitCode {
    let usage = "Usage: dmb watch-pr <number> -R owner/repo --head <40-character SHA>";
    let [number, flag, repo, pin, head] = args else {
        eprintln!("{usage}");
        return if args == ["--help"] {
            ExitCode::SUCCESS
        } else {
            ExitCode::from(2)
        };
    };
    if flag != "-R"
        || pin != "--head"
        || !valid_repo(repo)
        || number.parse::<u64>().unwrap_or(0) == 0
        || head.len() != 40
        || !head.bytes().all(|b| b.is_ascii_hexdigit())
    {
        eprintln!("{usage}");
        return ExitCode::from(2);
    }
    match wait_for_checks(number, repo, &head.to_ascii_lowercase()) {
        Ok(msg) => {
            println!("{repo}#{number} {head}: {msg}");
            ExitCode::SUCCESS
        }
        Err(msg) => {
            eprintln!("{repo}#{number} {head}: {msg}");
            ExitCode::FAILURE
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn log_summary_keeps_failure_and_tail() {
        let input = format!(
            "error: failure at line 19\n{}finished\n",
            "working\n".repeat(1000)
        );
        let output = summarize(input.as_bytes()).unwrap();
        assert!(output.contains("line 19") && output.ends_with("finished"));
        assert!(output.len() < 120);
    }

    #[test]
    fn watch_never_treats_changed_missing_or_failed_checks_as_passes() {
        let mut item = json!({"headRefOid":"abc","state":"OPEN","statusCheckRollup":[]});
        assert_eq!(check_state(&item, "abc"), Checks::Waiting);
        item["statusCheckRollup"] =
            json!([{"state":"SUCCESS"},{"status":"QUEUED","conclusion":""}]);
        assert_eq!(check_state(&item, "abc"), Checks::Waiting);
        item["statusCheckRollup"][1]["conclusion"] = json!("SUCCESS");
        assert!(matches!(check_state(&item, "abc"), Checks::Finished(_)));
        assert!(matches!(check_state(&item, "new"), Checks::Blocked(_)));
        item["statusCheckRollup"][1]["conclusion"] = json!("FAILURE");
        assert!(matches!(check_state(&item, "abc"), Checks::Blocked(_)));
        assert!(!valid_repo("-x/y") && !valid_repo("a/b/c"));
    }
}
