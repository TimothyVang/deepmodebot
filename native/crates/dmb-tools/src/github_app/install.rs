use std::collections::BTreeMap;
use std::path::Path;
use std::process::ExitCode;

use dmb_core::paths::atomic_write_text;
use dmb_core::process::{run_cmd, which};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

use super::{config_dir, derive_brand, ghapp, load_brand, Brand};

pub const API_KEY_VARS: &[&str] = &[
    "ANTHROPIC_API_KEY",
    "ANTHROPIC_AUTH_TOKEN",
    "OPENAI_API_KEY",
    "CODEX_API_KEY",
    "GEMINI_API_KEY",
    "GOOGLE_API_KEY",
    "CLAUDE_CODE_USE_BEDROCK",
    "CLAUDE_CODE_USE_VERTEX",
    "CLAUDE_CODE_USE_FOUNDRY",
];

pub const ACP_HARNESSES: &[(&str, &str)] = &[
    ("omp", "omp"),
    ("claude", "claude"),
    ("codex", "codex"),
    ("gemini", "gemini"),
    ("agy", "agy"),
    ("cursor", "cursor"),
    ("copilot", "copilot"),
    ("opencode", "opencode"),
];

pub fn subscription_env() -> BTreeMap<String, String> {
    std::env::vars()
        .filter(|(k, _)| !API_KEY_VARS.contains(&k.to_ascii_uppercase().as_str()))
        .collect()
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ToolCheck {
    pub name: String,
    pub ok: bool,
    pub detail: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct InstallCheckReport {
    pub brand: String,
    pub tools: Vec<ToolCheck>,
    pub agents: Vec<String>,
    pub app_configured: bool,
    pub bot_config_exists: bool,
    pub ready: bool,
}

pub fn check_tools() -> Vec<ToolCheck> {
    let mut checks = Vec::new();
    for (tool, hint) in [
        ("git", "https://git-scm.com/downloads"),
        ("gh", "https://cli.github.com"),
        ("openssl", "ships with Git for Windows; brew/apt install openssl"),
        ("npm", "https://nodejs.org"),
    ] {
        let found = if tool == "openssl" {
            ghapp::find_openssl()
        } else {
            which(tool)
        };
        checks.push(ToolCheck {
            name: tool.to_string(),
            ok: found.is_some(),
            detail: found
                .map(|p| p.to_string_lossy().into_owned())
                .unwrap_or_else(|| format!("missing ({hint})")),
        });
    }
    if which("gh").is_some() {
        let res = run_cmd("gh", &["api", "user", "-q", ".login"]);
        let login = res.stdout.trim().to_string();
        checks.push(ToolCheck {
            name: "gh-auth".to_string(),
            ok: res.code == 0 && !login.is_empty(),
            detail: if !login.is_empty() {
                format!("gh logged in as {login}")
            } else {
                "gh is not logged in: run `gh auth login`".to_string()
            },
        });
    }
    let acpx = which("acpx");
    checks.push(ToolCheck {
        name: "acpx".to_string(),
        ok: acpx.is_some(),
        detail: acpx
            .map(|p| p.to_string_lossy().into_owned())
            .unwrap_or_else(|| "missing (npm install -g acpx@0.22)".to_string()),
    });
    checks
}

pub fn detect_agents() -> Vec<String> {
    let mut found = Vec::new();
    for (name, bin) in ACP_HARNESSES {
        if which(bin).is_some() {
            found.push((*name).to_string());
        }
    }
    found
}

pub fn build_bot_config_json(
    brand: &Brand,
    author: &str,
    reviewer: &str,
    author_model: Option<&str>,
    reviewer_model: Option<&str>,
) -> Value {
    let mk_role = |agent: &str, model: Option<&str>| -> Value {
        let mut obj = serde_json::Map::new();
        obj.insert("agent".to_string(), json!(agent));
        if let Some(m) = model.filter(|s| !s.is_empty()) {
            obj.insert("model".to_string(), json!(m));
        }
        Value::Object(obj)
    };
    json!({
        "author": mk_role(author, author_model),
        "reviewer": mk_role(reviewer, reviewer_model),
        "verifiers": [
            mk_role(author, author_model),
            mk_role(reviewer, reviewer_model),
            mk_role(author, author_model),
        ],
        "autonomousMerge": true,
        "maxRounds": 3,
        "interval": 120,
        "mention": brand.mention,
    })
}

pub fn write_bot_config(
    path: &Path,
    brand: &Brand,
    author: &str,
    reviewer: &str,
    author_model: Option<&str>,
    reviewer_model: Option<&str>,
) -> Result<bool, String> {
    if path.is_file() {
        return Ok(false);
    }
    let cfg = build_bot_config_json(brand, author, reviewer, author_model, reviewer_model);
    atomic_write_text(path, &format!("{}\n", dmb_core::json::to_pretty(&cfg)))
        .map_err(|e| format!("failed writing {}: {e}", path.display()))?;
    Ok(true)
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let mut check_only = false;
    let mut as_json = false;
    let mut brand_override: Option<String> = None;
    let mut homepage: Option<String> = None;
    let mut author: Option<String> = None;
    let mut reviewer: Option<String> = None;
    let mut author_model: Option<String> = None;
    let mut reviewer_model: Option<String> = None;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "-h" | "--help" => {
                println!("Usage: dmb github-app install [--check] [--yes] [--no-autostart] [--brand NAME] [--homepage URL] [--author A] [--reviewer R] [--author-model M] [--reviewer-model M] [--json]");
                return ExitCode::SUCCESS;
            }
            "--check" => {
                check_only = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            "--yes" | "--no-autostart" => i += 1,
            "--brand" if i + 1 < args.len() => {
                brand_override = Some(args[i + 1].clone());
                i += 2;
            }
            "--homepage" if i + 1 < args.len() => {
                homepage = Some(args[i + 1].clone());
                i += 2;
            }
            "--author" if i + 1 < args.len() => {
                author = Some(args[i + 1].clone());
                i += 2;
            }
            "--reviewer" if i + 1 < args.len() => {
                reviewer = Some(args[i + 1].clone());
                i += 2;
            }
            "--author-model" if i + 1 < args.len() => {
                author_model = Some(args[i + 1].clone());
                i += 2;
            }
            "--reviewer-model" if i + 1 < args.len() => {
                reviewer_model = Some(args[i + 1].clone());
                i += 2;
            }
            other => {
                eprintln!("github-app install: unknown argument {other:?}");
                return ExitCode::from(2);
            }
        }
    }

    let brand = if let Some(ref name) = brand_override {
        let ov = homepage.as_ref().map(|h| json!({"homepage": h}));
        match derive_brand(name, ov.as_ref()) {
            Ok(b) => b,
            Err(e) => {
                eprintln!("github-app install: {e}");
                return ExitCode::FAILURE;
            }
        }
    } else {
        load_brand()
    };

    let tools = check_tools();
    let agents = detect_agents();
    let app_configured = ghapp::config_path(&brand).is_file();
    let bot_cfg_path = config_dir(&brand).join("bot.json");
    let bot_config_exists = bot_cfg_path.is_file();
    let core_ok = tools
        .iter()
        .filter(|t| matches!(t.name.as_str(), "git" | "gh" | "openssl"))
        .all(|t| t.ok);
    let ready = core_ok && !agents.is_empty() && app_configured;

    let report = InstallCheckReport {
        brand: brand.name.clone(),
        tools: tools.clone(),
        agents: agents.clone(),
        app_configured,
        bot_config_exists,
        ready,
    };

    if check_only {
        if as_json {
            println!("{}", dmb_core::json::to_pretty(&report));
        } else {
            println!("{} bots: checking the setup, changing nothing", brand.name);
            for t in &tools {
                println!("  [{}] {}: {}", if t.ok { "ok" } else { "missing" }, t.name, t.detail);
            }
            println!("  agents: {}", if agents.is_empty() { "(none)".into() } else { agents.join(", ") });
            println!(
                "  [{}] GitHub App config ({})",
                if app_configured { "ok" } else { "missing" },
                ghapp::config_path(&brand).display()
            );
        }
        return if ready { ExitCode::SUCCESS } else { ExitCode::FAILURE };
    }

    let chosen_author = author
        .or_else(|| agents.first().cloned())
        .unwrap_or_else(|| "omp".to_string());
    let chosen_reviewer = reviewer.unwrap_or_else(|| chosen_author.clone());
    match write_bot_config(
        &bot_cfg_path,
        &brand,
        &chosen_author,
        &chosen_reviewer,
        author_model.as_deref(),
        reviewer_model.as_deref(),
    ) {
        Ok(created) => {
            if as_json {
                println!(
                    "{}",
                    dmb_core::json::to_pretty(&json!({
                        "report": report,
                        "bot_config": bot_cfg_path.to_string_lossy(),
                        "created": created,
                    }))
                );
            } else if created {
                println!(
                    "  [ok] wrote {} (author {chosen_author}, reviewer {chosen_reviewer})",
                    bot_cfg_path.display()
                );
            } else {
                println!("  [ok] keeping {}", bot_cfg_path.display());
            }
            ExitCode::SUCCESS
        }
        Err(e) => {
            eprintln!("github-app install: {e}");
            ExitCode::FAILURE
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_subscription_env_and_bot_config_generation() {
        let env = subscription_env();
        for k in API_KEY_VARS {
            assert!(!env.keys().any(|ek| ek.eq_ignore_ascii_case(k)));
        }
        let brand = derive_brand("acme-review", None).unwrap();
        let cfg = build_bot_config_json(&brand, "omp", "claude", Some("m1"), None);
        assert_eq!(cfg["mention"], "@acme-review");
        assert_eq!(cfg["author"]["agent"], "omp");
        assert_eq!(cfg["author"]["model"], "m1");
        assert_eq!(cfg["reviewer"]["agent"], "claude");
        assert_eq!(cfg["verifiers"].as_array().unwrap().len(), 3);
    }
}
