//! Red Team 1,000-lesson store and live `omp-rpc` bridge for `dmb-state`.

use dmb_core::paths::deepmodebot_home;
use dmb_core::process::which;
use omp_rpc::{Client, ClientOptions, GetStateCommand, HostTool, HostToolOutput, LaunchOptions};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::BTreeMap;
use std::env;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct Lesson {
    pub id: String,
    pub domain: String,
    pub tactic: String,
    pub title: String,
    pub technique: String,
    pub command_hint: String,
    pub verification: String,
    pub tags: Vec<String>,
}

pub fn resolve_lessons_path() -> PathBuf {
    if let Ok(p) = env::var("DMB_LESSONS_PATH") {
        let trimmed = p.trim();
        if !trimmed.is_empty() {
            return PathBuf::from(trimmed);
        }
    }
    deepmodebot_home().join("lessons").join("red_team_lessons.jsonl")
}

pub fn load_lessons(path: &Path) -> Result<Vec<Lesson>, String> {
    let raw = fs::read_to_string(path)
        .map_err(|e| format!("failed to read lessons from {}: {e}. Put the file there, or set DMB_LESSONS_PATH.", path.display()))?;
    let mut out = Vec::new();
    for (idx, line) in raw.lines().enumerate() {
        let trimmed = line.trim();
        if trimmed.is_empty() {
            continue;
        }
        let lesson: Lesson = serde_json::from_str(trimmed)
            .map_err(|e| format!("invalid lesson JSON at line {}: {e}", idx + 1))?;
        out.push(lesson);
    }
    Ok(out)
}

pub fn search_lessons(
    lessons: &[Lesson],
    query: &str,
    domain: Option<&str>,
    limit: usize,
) -> Vec<Lesson> {
    let terms: Vec<String> = query
        .split_whitespace()
        .map(|s| s.to_lowercase())
        .filter(|s| !s.is_empty())
        .collect();
    let mut hits = Vec::new();
    for lesson in lessons {
        if hits.len() >= limit {
            break;
        }
        if let Some(d) = domain {
            if !d.is_empty() && !lesson.domain.eq_ignore_ascii_case(d) {
                continue;
            }
        }
        if !terms.is_empty() {
            let haystack = format!(
                "{} {} {} {} {} {} {}",
                lesson.id,
                lesson.domain,
                lesson.tactic,
                lesson.title,
                lesson.technique,
                lesson.command_hint,
                lesson.tags.join(" ")
            )
            .to_lowercase();
            if !terms.iter().all(|t| haystack.contains(t.as_str())) {
                continue;
            }
        }
        hits.push(lesson.clone());
    }
    hits
}

pub fn lesson_stats(lessons: &[Lesson]) -> Value {
    let mut domains: BTreeMap<String, usize> = BTreeMap::new();
    for l in lessons {
        *domains.entry(l.domain.clone()).or_insert(0) += 1;
    }
    json!({
        "total": lessons.len(),
        "domains": domains,
    })
}

pub fn red_omp_host_tools(lessons_path: PathBuf) -> Vec<HostTool> {
    let schema = json!({
        "type": "object",
        "properties": {
            "query": {"type": "string"},
            "domain": {"type": "string"},
            "limit": {"type": "integer"}
        },
        "required": ["query"]
    })
    .as_object()
    .cloned()
    .unwrap_or_default();
    vec![HostTool::new(
        "red_team_lessons_search",
        "Search the 1,000 Red Team & CTF lessons by keyword and optional domain.",
        schema,
        move |args, _ctx| {
            let query = args.get("query").and_then(Value::as_str).unwrap_or("");
            let domain = args.get("domain").and_then(Value::as_str);
            let limit = args
                .get("limit")
                .and_then(Value::as_u64)
                .unwrap_or(10) as usize;
            let lessons = load_lessons(&lessons_path)
                .map_err(|e| -> omp_rpc::HostToolError { e.into() })?;
            let hits = search_lessons(&lessons, query, domain, limit);
            let payload = json!({"count": hits.len(), "lessons": hits});
            Ok(HostToolOutput::Text(
                serde_json::to_string_pretty(&payload).unwrap_or_else(|_| "{}".into()),
            ))
        },
    )]
}

/// Spawn `omp --mode rpc` with the Red Team lesson host tool, run `get_state`, and close cleanly.
pub fn probe_live_omp_rpc(executable: Option<PathBuf>) -> Result<Value, String> {
    let exe = executable
        .or_else(|| which("omp"))
        .ok_or_else(|| "omp executable not found in PATH".to_string())?;
    let launch = LaunchOptions {
        executable: Some(exe),
        no_session: true,
        no_skills: true,
        no_rules: true,
        no_ui: true,
        ..LaunchOptions::default()
    };
    let options = ClientOptions {
        tools: red_omp_host_tools(resolve_lessons_path()),
        ..ClientOptions::default()
    };
    let (client, _events) =
        Client::spawn(launch.process(), options).map_err(|e| format!("rpc spawn failed: {e}"))?;
    let state = client
        .call(&GetStateCommand {})
        .map_err(|e| format!("get_state failed: {e}"))?;
    let state_json = serde_json::to_value(&state).map_err(|e| e.to_string())?;
    client
        .close()
        .map_err(|e| format!("rpc close failed: {e}"))?;
    Ok(state_json)
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let sub = args.first().map(String::as_str).unwrap_or("stats");
    let path = resolve_lessons_path();
    match sub {
        "stats" => match load_lessons(&path) {
            Ok(lessons) => {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&lesson_stats(&lessons)).unwrap_or_default()
                );
                ExitCode::SUCCESS
            }
            Err(e) => {
                eprintln!("{e}");
                ExitCode::from(1)
            }
        },
        "search" => {
            let query = args.get(1).map(String::as_str).unwrap_or("");
            let domain = args
                .windows(2)
                .find(|w| w[0] == "--domain")
                .map(|w| w[1].as_str());
            match load_lessons(&path) {
                Ok(lessons) => {
                    let hits = search_lessons(&lessons, query, domain, 10);
                    println!(
                        "{}",
                        serde_json::to_string_pretty(&json!({"count": hits.len(), "lessons": hits}))
                            .unwrap_or_default()
                    );
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("{e}");
                    ExitCode::from(1)
                }
            }
        }
        "rpc-probe" => match probe_live_omp_rpc(None) {
            Ok(state) => {
                println!(
                    "{}",
                    serde_json::to_string_pretty(&state).unwrap_or_default()
                );
                ExitCode::SUCCESS
            }
            Err(e) => {
                eprintln!("{e}");
                ExitCode::from(1)
            }
        },
        _ => {
            eprintln!("Usage: dmb lessons <stats|search <query> [--domain D]|rpc-probe>");
            ExitCode::from(2)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn lesson(id: &str, domain: &str, title: &str, tag: &str) -> Lesson {
        Lesson {
            id: id.into(),
            domain: domain.into(),
            tactic: "Discovery".into(),
            title: title.into(),
            technique: String::new(),
            command_hint: String::new(),
            verification: String::new(),
            tags: vec![tag.into()],
        }
    }

    #[test]
    fn search_needs_every_word_and_respects_domain_and_limit() {
        let lessons = [
            lesson("1", "web", "SSRF in webhooks", "cloud"),
            lesson("2", "Web", "Blind ssrf", "timing"),
            lesson("3", "cloud", "SSRF to metadata", "web"),
        ];
        let ids = |query: &str, domain: Option<&str>, limit: usize| -> Vec<String> {
            search_lessons(&lessons, query, domain, limit).into_iter().map(|l| l.id).collect()
        };
        assert_eq!(ids("ssrf", None, 10), ["1", "2", "3"]);
        assert_eq!(ids("ssrf", Some("web"), 10), ["1", "2"]);
        assert_eq!(ids("SSRF Timing", None, 10), ["2"]);
        assert_eq!(ids("ssrf", None, 1), ["1"]);
        assert!(ids("ssrf", None, 0).is_empty());
        assert_eq!(lesson_stats(&lessons)["total"], 3);
    }

    #[test]
    fn loading_skips_blank_lines_and_names_the_bad_one() {
        let path = std::env::temp_dir().join(format!("dmb-lessons-{}.jsonl", std::process::id()));
        let good = serde_json::to_string(&lesson("1", "web", "SSRF", "cloud")).unwrap();
        fs::write(&path, format!("{good}\n\n{good}\n")).unwrap();
        let loaded = load_lessons(&path);
        fs::write(&path, format!("{good}\n\n{{}}\n")).unwrap();
        let broken = load_lessons(&path);
        fs::remove_file(&path).unwrap();
        let missing = load_lessons(&path);
        assert_eq!(loaded.unwrap().len(), 2);
        assert!(broken.unwrap_err().contains("line 3"));
        assert!(missing.unwrap_err().contains("DMB_LESSONS_PATH"));
    }
}
