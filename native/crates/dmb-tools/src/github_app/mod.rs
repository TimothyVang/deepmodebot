pub mod bot;
pub mod ghapp;
pub mod install;
pub mod local_updates;
pub mod review_context;
pub mod workspace_cleanup;

use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

use dmb_core::paths::{atomic_write_text, home_dir};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

pub const SHIPPED_BRAND_JSON: &str = include_str!("../../data/brand.json");

fn brand_name_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[a-z0-9][a-z0-9-]{0,22}$").expect("valid regex"))
}

fn brand_id_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[a-z0-9][a-z0-9-]{0,32}$").expect("valid regex"))
}

fn repo_slug_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$").expect("valid regex"))
}

pub fn is_valid_repo_slug(repo: &str) -> bool {
    if !repo_slug_re().is_match(repo) || repo.contains("..") {
        return false;
    }
    let Some((owner, name)) = repo.split_once('/') else {
        return false;
    };
    owner != "." && name != "."
}

pub fn validate_repo_slug(repo: &str) -> Result<&str, String> {
    if is_valid_repo_slug(repo) {
        Ok(repo)
    } else {
        Err(format!(
            "invalid repository slug {repo:?}: expected owner/repo without '..'"
        ))
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Brand {
    pub name: String,
    pub description: String,
    pub homepage: String,
    pub mention: String,
    #[serde(rename = "branchPrefix")]
    pub branch_prefix: String,
    #[serde(rename = "repoConfigFile")]
    pub repo_config_file: String,
    #[serde(rename = "configDirName")]
    pub config_dir_name: String,
    #[serde(rename = "autostartId")]
    pub autostart_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub repo: Option<String>,
}

pub fn derive_brand(name: &str, overrides: Option<&Value>) -> Result<Brand, String> {
    if !brand_name_re().is_match(name) {
        return Err(format!(
            "brand name {name:?}: use 1-23 lowercase letters, digits or hyphens"
        ));
    }
    let mut brand = Brand {
        name: name.to_string(),
        description: format!(
            "{name} bots: review, fix, verify and merge in the PR and issue threads."
        ),
        homepage: "https://github.com/TimothyVang/deepmodebot".to_string(),
        mention: if name == "deepmodebot" {
            "@deepmodebot".to_string()
        } else {
            format!("@{name}")
        },
        branch_prefix: name.to_string(),
        repo_config_file: format!(".{name}.json"),
        config_dir_name: name.to_string(),
        autostart_id: format!("{name}-bot"),
        repo: None,
    };

    if let Some(obj) = overrides.and_then(Value::as_object) {
        let get_str = |k: &str| {
            obj.get(k)
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(String::from)
        };
        if let Some(v) = get_str("description") {
            brand.description = v;
        }
        if let Some(v) = get_str("homepage") {
            brand.homepage = v;
        }
        if let Some(v) = get_str("mention") {
            brand.mention = v;
        }
        if let Some(v) = get_str("branchPrefix") {
            brand.branch_prefix = v;
        }
        if let Some(v) = get_str("repoConfigFile") {
            brand.repo_config_file = v;
        }
        if let Some(v) = get_str("configDirName") {
            brand.config_dir_name = v;
        }
        if let Some(v) = get_str("autostartId") {
            brand.autostart_id = v;
        }
        if let Some(v) = get_str("repo") {
            validate_repo_slug(&v)?;
            brand.repo = Some(v);
        }
    }
    if !brand_id_re().is_match(&brand.config_dir_name) {
        return Err(format!(
            "invalid configDirName {:?}: must match ^[a-z0-9][a-z0-9-]{{0,32}}$",
            brand.config_dir_name
        ));
    }
    if !brand_id_re().is_match(&brand.autostart_id) {
        return Err(format!(
            "invalid autostartId {:?}: must match ^[a-z0-9][a-z0-9-]{{0,32}}$",
            brand.autostart_id
        ));
    }
    Ok(brand)
}

pub fn load_brand_from_path(path: Option<&Path>) -> Result<Brand, String> {
    let data: Value = match path {
        Some(p) if p.is_file() => {
            let raw = fs::read_to_string(p)
                .map_err(|e| format!("failed reading brand file {}: {e}", p.display()))?;
            serde_json::from_str(&raw)
                .map_err(|e| format!("invalid brand JSON {}: {e}", p.display()))?
        }
        _ => serde_json::from_str(SHIPPED_BRAND_JSON)
            .map_err(|e| format!("invalid shipped brand.json: {e}"))?,
    };
    let name = data
        .get("name")
        .and_then(Value::as_str)
        .unwrap_or("deepmodebot");
    derive_brand(name, Some(&data))
}

pub fn load_brand() -> Brand {
    if let Ok(path) = std::env::var("DEEPMODEBOT_BRAND_FILE") {
        if !path.trim().is_empty() {
            if let Ok(b) = load_brand_from_path(Some(Path::new(path.trim()))) {
                return b;
            }
        }
    }
    load_brand_from_path(None).expect("embedded brand.json is valid")
}

pub fn write_local_brand(dir: &Path, name: &str, homepage: Option<&str>) -> Result<Brand, String> {
    let mut obj = serde_json::Map::new();
    obj.insert("name".to_string(), json!(name));
    if let Some(hp) = homepage.filter(|s| !s.is_empty()) {
        obj.insert("homepage".to_string(), json!(hp));
    }
    let val = Value::Object(obj);
    let brand = derive_brand(name, Some(&val))?;
    let target = dir.join("brand.local.json");
    atomic_write_text(&target, &format!("{}\n", dmb_core::json::to_pretty(&val)))
        .map_err(|e| format!("failed writing {}: {e}", target.display()))?;
    Ok(brand)
}

pub fn config_dir(brand: &Brand) -> PathBuf {
    if let Ok(custom) = std::env::var("DEEPMODEBOT_CONFIG_DIR") {
        if !custom.trim().is_empty() {
            return PathBuf::from(custom.trim());
        }
    }
    home_dir().join(".config").join(&brand.config_dir_name)
}

pub fn cache_dir(brand: &Brand) -> PathBuf {
    home_dir()
        .join(".cache")
        .join(&brand.config_dir_name)
        .join("bot")
}

pub fn print_help() {
    println!(
        "dmb github-app — GitHub App bot, identity, setup, local updates, review context, and workspace cleanup\n\
Usage:\n\
  dmb github-app brand [--name NAME] [--mention M] [--json]\n\
  dmb github-app setup [--name NAME] [--org ORG] [--port P] [--timeout S] [--no-browser] [--force]\n\
  dmb github-app token --repo OWNER/REPO\n\
  dmb github-app whoami\n\
  dmb github-app install [--check] [--yes] [--no-autostart] [--brand NAME] [--homepage URL] [--author A] [--reviewer R]\n\
  dmb github-app once [--repo OWNER/REPO] [--item pr:N|issue:N] [--backlog] [--dry-run]\n\
  dmb github-app watch [--interval 120]\n\
  dmb github-app update --target DIR [--prefix SUBDIR] [--source DIR] [--dry-run] [--json]\n\
  dmb github-app cleanup [--repo OWNER/REPO] [--apply] [--json]\n\
  dmb github-app status [--json]\n\
  dmb github-app preflight [--json]   Check configured reviewer/verifier models locally without dispatch\n\
  dmb github-app install-autostart | uninstall-autostart\n\
  dmb github-app webhook [--addr 127.0.0.1:8787] [--secret-env DMB_WEBHOOK_SECRET]\n\
  dmb github-app review-context --repo DIR --base OID --head OID [--max-files N] [--max-file-bytes N] [--max-total-bytes N]"
    );
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let Some(sub) = args.first().map(String::as_str) else {
        print_help();
        return ExitCode::SUCCESS;
    };
    let rest = &args[1..];
    match sub {
        "-h" | "--help" | "help" => {
            print_help();
            ExitCode::SUCCESS
        }
        "brand" => {
            let mut name_override: Option<String> = None;
            let mut mention_override: Option<String> = None;
            let mut i = 0;
            while i < rest.len() {
                match rest[i].as_str() {
                    "--name" if i + 1 < rest.len() => {
                        name_override = Some(rest[i + 1].clone());
                        i += 2;
                    }
                    "--mention" if i + 1 < rest.len() => {
                        mention_override = Some(rest[i + 1].clone());
                        i += 2;
                    }
                    _ => i += 1,
                }
            }
            let brand = if let Some(ref n) = name_override {
                let ov = mention_override.as_ref().map(|m| json!({"mention": m}));
                match derive_brand(n, ov.as_ref()) {
                    Ok(b) => b,
                    Err(e) => {
                        eprintln!("github-app brand: {e}");
                        return ExitCode::FAILURE;
                    }
                }
            } else {
                load_brand()
            };
            println!("{}", dmb_core::json::to_pretty(&brand));
            ExitCode::SUCCESS
        }
        "setup" | "token" | "whoami" => ghapp::run_cli(args),
        "install" => install::run_cli(rest),
        "review-context" => review_context::run_cli(rest),
        "webhook" => dmb_net::run_cli(args),
        "once" | "watch" | "update" | "cleanup" | "status" | "preflight" | "install-autostart"
        | "uninstall-autostart" => bot::run_cli(args),
        _ => {
            eprintln!("github-app: unknown subcommand {sub:?}");
            print_help();
            ExitCode::from(2)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_brand_derivation_and_overrides() {
        let shipped = load_brand_from_path(None).unwrap();
        assert_eq!(shipped.name, "deepmodebot");
        assert_eq!(shipped.mention, "@deepmodebot");
        assert_eq!(shipped.repo.as_deref(), Some("TimothyVang/deepmodebot"));

        let acme = derive_brand("acme-review", None).unwrap();
        assert_eq!(acme.mention, "@acme-review");
        assert_eq!(acme.repo_config_file, ".acme-review.json");
        assert_eq!(acme.autostart_id, "acme-review-bot");

        for name in ["deepmodebot", "acme-review"] {
            for mention in ["@custom-bot", "/custom-review"] {
                let ov = json!({"mention": mention});
                let b = derive_brand(name, Some(&ov)).unwrap();
                assert_eq!(b.mention, mention);
            }
        }
        assert!(derive_brand("INVALID_NAME", None).is_err());
        assert!(derive_brand(&"a".repeat(24), None).is_err());
    }
}
