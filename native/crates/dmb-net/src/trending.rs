use std::collections::HashSet;
use std::sync::Arc;
use std::time::Duration;

use serde::{Deserialize, Serialize};
use tokio::sync::Semaphore;
use tokio::task::JoinSet;
use url::form_urlencoded;

use crate::flags::parse_flags;
use crate::{null_to_default, read_bounded_body, split_csv, truncate_chars, VERSION};

pub const DEFAULT_TOPICS: &str = "deep-learning,reinforcement-learning,rust";
pub const DEFAULT_API_BASE: &str = "https://api.github.com";
const MAX_CONCURRENT_REQUESTS: usize = 4;
const MAX_BODY_BYTES: usize = 4 << 20;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct RepoItem {
    pub full_name: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub id: Option<u64>,
    #[serde(default)]
    pub stargazers_count: i64,
    #[serde(default, deserialize_with = "null_to_default")]
    pub language: String,
    #[serde(default, deserialize_with = "null_to_default")]
    pub description: String,
    #[serde(default, deserialize_with = "null_to_default")]
    pub html_url: String,
    #[serde(default, deserialize_with = "null_to_default", skip_serializing_if = "String::is_empty")]
    pub created_at: String,
    #[serde(default, deserialize_with = "null_to_default", skip_serializing_if = "String::is_empty")]
    pub pushed_at: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub topic: String,
}

#[derive(Debug, Deserialize)]
struct GhSearchResp {
    #[serde(default)]
    items: Vec<RepoItem>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct TrendingOutput {
    pub engine: String,
    pub count: usize,
    pub errors: Vec<String>,
    pub repos: Vec<RepoItem>,
}

pub fn clean_org_name(org: &str) -> String {
    let s = org.trim();
    let s = s.strip_prefix("https://github.com/orgs/").unwrap_or(s);
    let s = s.strip_prefix("https://github.com/").unwrap_or(s);
    let s = s.strip_prefix("orgs/").unwrap_or(s);
    s.split('/').next().unwrap_or("").trim().to_string()
}

/// Reads one GitHub API resource. `path` starts after the API base, e.g. `/repos/owner/name`.
pub async fn fetch_github_json(
    client: &reqwest::Client,
    base_url: &str,
    path: &str,
    github_token: Option<&str>,
) -> Result<serde_json::Value, String> {
    let validated = crate::validate_egress_url(base_url)?;
    let mut req = client
        .get(format!("{}{path}", base_url.trim_end_matches('/')))
        .header("Accept", "application/vnd.github+json")
        .header("User-Agent", format!("deepmodebot-dmb-net/{VERSION}"));
    if let Some(tok) = crate::github_token_for_url(&validated, github_token) {
        req = req.header("Authorization", format!("Bearer {tok}"));
    }
    let resp = req
        .send()
        .await
        .map_err(|e| format!("request failed: {e}"))?;
    let status = resp.status();
    if status != reqwest::StatusCode::OK {
        return Err(format!("github status {}", status.as_u16()));
    }
    let body = read_bounded_body(resp, MAX_BODY_BYTES).await?;
    serde_json::from_slice(&body).map_err(|e| format!("decode error: {e}"))
}

pub async fn fetch_topic_repos(
    client: &reqwest::Client,
    base_url: &str,
    topic: &str,
    limit: usize,
) -> Result<Vec<RepoItem>, String> {
    let token = std::env::var("GITHUB_TOKEN").ok().filter(|t| !t.is_empty());
    fetch_topic_repos_with_token(client, base_url, topic, limit, token.as_deref()).await
}

pub async fn fetch_topic_repos_with_token(
    client: &reqwest::Client,
    base_url: &str,
    topic: &str,
    limit: usize,
    github_token: Option<&str>,
) -> Result<Vec<RepoItem>, String> {
    let validated = crate::validate_egress_url(base_url)?;
    let query = format!("topic:{topic} stars:>100");
    let encoded_q: String = form_urlencoded::byte_serialize(query.as_bytes()).collect();
    let req_url = format!(
        "{}/search/repositories?q={}&sort=stars&order=desc&per_page={}",
        base_url.trim_end_matches('/'),
        encoded_q,
        limit
    );

    let mut req = client
        .get(&req_url)
        .header("Accept", "application/vnd.github+json")
        .header("User-Agent", format!("deepmodebot-dmb-net/{VERSION}"));
    if let Some(tok) = crate::github_token_for_url(&validated, github_token) {
        req = req.header("Authorization", format!("Bearer {tok}"));
    }

    let resp = req
        .send()
        .await
        .map_err(|e| format!("request failed for topic {topic}: {e}"))?;
    let status = resp.status();
    if status != reqwest::StatusCode::OK {
        return Err(format!("github status {} for topic {}", status.as_u16(), topic));
    }

    let body = read_bounded_body(resp, MAX_BODY_BYTES).await?;
    let mut parsed: GhSearchResp =
        serde_json::from_slice(&body).map_err(|e| format!("decode error for topic {topic}: {e}"))?;
    for item in &mut parsed.items {
        item.topic = topic.to_string();
    }
    Ok(parsed.items)
}

pub async fn fetch_org_repos(
    client: &reqwest::Client,
    base_url: &str,
    org: &str,
    limit: usize,
) -> Result<Vec<RepoItem>, String> {
    let token = std::env::var("GITHUB_TOKEN").ok().filter(|t| !t.is_empty());
    fetch_org_repos_with_token(client, base_url, org, limit, token.as_deref()).await
}

pub async fn fetch_org_repos_with_token(
    client: &reqwest::Client,
    base_url: &str,
    org: &str,
    limit: usize,
    github_token: Option<&str>,
) -> Result<Vec<RepoItem>, String> {
    let validated = crate::validate_egress_url(base_url)?;
    let clean_org = clean_org_name(org);
    if clean_org.is_empty() {
        return Err("empty org name".to_string());
    }
    let query = format!("org:{clean_org} stars:>10 archived:false");
    let encoded_q: String = form_urlencoded::byte_serialize(query.as_bytes()).collect();
    let req_url = format!(
        "{}/search/repositories?q={}&sort=stars&order=desc&per_page={}",
        base_url.trim_end_matches('/'),
        encoded_q,
        limit
    );

    let mut req = client
        .get(&req_url)
        .header("Accept", "application/vnd.github+json")
        .header("User-Agent", format!("deepmodebot-dmb-net/{VERSION}"));
    if let Some(tok) = crate::github_token_for_url(&validated, github_token) {
        req = req.header("Authorization", format!("Bearer {tok}"));
    }

    let resp = req
        .send()
        .await
        .map_err(|e| format!("request failed for org {clean_org}: {e}"))?;
    let status = resp.status();
    if status != reqwest::StatusCode::OK {
        return Err(format!("github status {} for org {}", status.as_u16(), clean_org));
    }

    let body = read_bounded_body(resp, MAX_BODY_BYTES).await?;
    let mut parsed: GhSearchResp = serde_json::from_slice(&body)
        .map_err(|e| format!("decode error for org {clean_org}: {e}"))?;
    let tag = format!("org:{clean_org}");
    for item in &mut parsed.items {
        item.topic = tag.clone();
    }
    Ok(parsed.items)
}

pub async fn fetch_trending(
    client: &reqwest::Client,
    api_base: &str,
    topics: &[String],
    orgs: &[String],
    limit: usize,
    github_token: Option<String>,
) -> TrendingOutput {
    let validated = match crate::validate_egress_url(api_base) {
        Ok(u) => u,
        Err(err) => {
            return TrendingOutput {
                engine: "rust-tokio".to_string(),
                count: 0,
                errors: vec![err],
                repos: Vec::new(),
            };
        }
    };
    let safe_token = crate::github_token_for_url(&validated, github_token.as_deref())
        .map(str::to_string);
    let sem = Arc::new(Semaphore::new(MAX_CONCURRENT_REQUESTS));
    let mut tasks: JoinSet<Result<Vec<RepoItem>, String>> = JoinSet::new();

    for topic in topics {
        let client = client.clone();
        let api_base = api_base.to_string();
        let topic = topic.clone();
        let sem = Arc::clone(&sem);
        let token = safe_token.clone();
        tasks.spawn(async move {
            let _permit = sem
                .acquire_owned()
                .await
                .map_err(|e| format!("semaphore error: {e}"))?;
            fetch_topic_repos_with_token(&client, &api_base, &topic, limit, token.as_deref()).await
        });
    }

    for org in orgs {
        let client = client.clone();
        let api_base = api_base.to_string();
        let org = org.clone();
        let sem = Arc::clone(&sem);
        let token = safe_token.clone();
        tasks.spawn(async move {
            let _permit = sem
                .acquire_owned()
                .await
                .map_err(|e| format!("semaphore error: {e}"))?;
            fetch_org_repos_with_token(&client, &api_base, &org, limit, token.as_deref()).await
        });
    }

    let mut all = Vec::new();
    let mut errors = Vec::new();
    let mut seen = HashSet::new();

    let collect_all = async {
        while let Some(res) = tasks.join_next().await {
            match res {
                Ok(Ok(items)) => {
                    for item in items {
                        if seen.insert(item.full_name.clone()) {
                            all.push(item);
                        }
                    }
                }
                Ok(Err(err)) => errors.push(err),
                Err(join_err) => errors.push(format!("task panicked: {join_err}")),
            }
        }
    };

    if tokio::time::timeout(Duration::from_secs(20), collect_all)
        .await
        .is_err()
    {
        tasks.abort_all();
        errors.push("trending request timed out after 20s".to_string());
    }

    all.sort_by(|a, b| {
        b.stargazers_count
            .cmp(&a.stargazers_count)
            .then_with(|| a.full_name.cmp(&b.full_name))
    });
    errors.sort();

    TrendingOutput {
        engine: "rust-tokio".to_string(),
        count: all.len(),
        errors,
        repos: all,
    }
}

pub fn format_trending_text(out: &TrendingOutput, topic_count: usize) -> String {
    let mut buf = format!(
        "dmb-net trending: {} repo(s) across {} topic(s)\n",
        out.count, topic_count
    );
    for r in &out.repos {
        buf.push_str(&format!(
            "  {:>6}* | {:<12} | {} — {}\n",
            r.stargazers_count,
            r.language,
            r.full_name,
            truncate_chars(&r.description, 68)
        ));
    }
    buf
}

pub async fn execute_trending(args: &[String]) -> Result<String, String> {
    let parsed = parse_flags(
        args,
        &["topics", "orgs", "limit", "api-base"],
        &["json"],
    )?;
    if parsed.help_requested {
        return Ok(
            "Usage: dmb-net trending [--topics deep-learning,reinforcement-learning,rust] [--orgs cloudflare,vercel] [--limit 5] [--json] [--api-base https://api.github.com]\n"
                .to_string(),
        );
    }

    let topics_raw = parsed.get_str("topics", DEFAULT_TOPICS);
    let orgs_raw = parsed.get_str("orgs", "");
    let limit = parsed.get_usize("limit", 5)?;
    if limit == 0 {
        return Err("limit must be >= 1".to_string());
    }
    let as_json = parsed.get_bool("json", false);
    let api_base = parsed.get_str("api-base", DEFAULT_API_BASE);

    let orgs = split_csv(orgs_raw);
    let mut topics = split_csv(topics_raw);
    if !orgs.is_empty() && topics_raw == DEFAULT_TOPICS && !parsed.is_explicit("topics") {
        topics.clear();
    }

    let validated = crate::validate_egress_url(api_base)?;
    let client = crate::build_http_client(Duration::from_secs(15))?;
    let token = if crate::is_github_api_url(&validated) {
        std::env::var("GITHUB_TOKEN").ok().filter(|t| !t.is_empty())
    } else {
        None
    };

    let out = fetch_trending(&client, api_base, &topics, &orgs, limit, token).await;
    if as_json {
        let mut s = serde_json::to_string_pretty(&out)
            .map_err(|e| format!("failed to encode JSON: {e}"))?;
        s.push('\n');
        Ok(s)
    } else {
        Ok(format_trending_text(&out, topics.len()))
    }
}

pub async fn run_trending(args: &[String]) -> Result<(), String> {
    let output = execute_trending(args).await?;
    print!("{output}");
    Ok(())
}
