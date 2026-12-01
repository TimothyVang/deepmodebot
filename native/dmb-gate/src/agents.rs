use crate::util::json_escape;
use std::fs;
use std::path::PathBuf;
use std::process::ExitCode;

fn check(root: &std::path::Path) -> Vec<String> {
    let agents_path = root.join("AGENTS.md");
    let claude_path = root.join("CLAUDE.md");
    let mut issues: Vec<String> = Vec::new();

    match fs::read_to_string(&agents_path) {
        Ok(txt) => {
            let lines = txt.lines().count();
            if lines > 200 {
                issues.push(format!("AGENTS.md has {} lines (> 200 budget)", lines));
            }
            if !txt.contains("<!-- deepmodebot:begin") || !txt.contains("<!-- deepmodebot:end -->") {
                issues.push("AGENTS.md missing managed deepmodebot block markers".to_string());
            }
        }
        Err(_) => issues.push("AGENTS.md is missing".to_string()),
    }

    match fs::read_to_string(&claude_path) {
        Ok(txt) => {
            if !txt.lines().any(|l| l.trim() == "@AGENTS.md") {
                issues.push("CLAUDE.md does not import @AGENTS.md".to_string());
            }
        }
        Err(_) => issues.push("CLAUDE.md is missing".to_string()),
    }

    match fs::read_to_string(root.join(".omp/RULES.md")) {
        Ok(txt) => {
            let lines = txt.lines().count();
            if lines > 120 {
                issues.push(format!(".omp/RULES.md has {lines} lines (> 120 budget)"));
            }
            if !txt.contains("<!-- deepmodebot:begin") || !txt.contains("<!-- deepmodebot:end -->") {
                issues.push(".omp/RULES.md missing managed deepmodebot block markers".into());
            }
        }
        Err(_) => issues.push(".omp/RULES.md is missing".into()),
    }
    issues
}

pub fn run(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut as_json = false;
    let mut args = args.iter();
    while let Some(arg) = args.next() {
        match arg.as_str() {
            "check" => {}
            "--root" => {
                if let Some(path) = args.next() {
                    root = PathBuf::from(path);
                }
            }
            "--json" => as_json = true,
            path if !path.starts_with("--") => root = PathBuf::from(path),
            _ => {}
        }
    }
    let issues = check(&root);

    let ok = issues.is_empty();
    if as_json {
        let items: Vec<String> = issues.iter().map(|s| json_escape(s)).collect();
        println!(
            "{{\"engine\":\"rust\",\"ok\":{},\"issues\":[{}]}}",
            ok,
            items.join(",")
        );
    } else if ok {
        println!("dmb-gate agents [OK]: AGENTS.md, CLAUDE.md and .omp/RULES.md in sync");
    } else {
        println!("dmb-gate agents [FAIL]:");
        for iss in &issues {
            println!("  - {}", iss);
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
    fn checks_omp_rules_presence_markers_and_budget() {
        let root = crate::tests::TestRepo::new("agents");
        let markers = "<!-- deepmodebot:begin (managed) -->\n<!-- deepmodebot:end -->\n";
        fs::write(root.0.join("AGENTS.md"), markers).unwrap();
        fs::write(root.0.join("CLAUDE.md"), "@AGENTS.md\n").unwrap();
        assert_eq!(check(&root.0), [".omp/RULES.md is missing"]);
        fs::create_dir(root.0.join(".omp")).unwrap();
        let rules = root.0.join(".omp/RULES.md");
        fs::write(&rules, "unmanaged\n".repeat(121)).unwrap();
        let issues = check(&root.0);
        assert!(issues.iter().any(|s| s.contains("120 budget")));
        assert!(issues.iter().any(|s| s.contains("missing managed")));
        fs::write(&rules, markers).unwrap();
        assert!(check(&root.0).is_empty());
    }
}
