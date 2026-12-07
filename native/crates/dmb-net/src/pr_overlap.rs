use std::collections::{BTreeMap, BTreeSet};
use std::sync::Arc;
use std::time::Duration;

use serde::{Deserialize, Serialize};
use tokio::sync::Semaphore;
use tokio::task::JoinSet;

use crate::flags::parse_flags;
use crate::{null_to_default, read_bounded_body, VERSION};

const MAX_CONCURRENT_REQUESTS: usize = 4;
const MAX_BODY_BYTES: usize = 4 << 20;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct PrFiles {
    pub number: u64,
    #[serde(default, deserialize_with = "null_to_default")]
    pub title: String,
    #[serde(default, deserialize_with = "null_to_default")]
    pub author: String,
    #[serde(default)]
    pub files: Vec<String>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Overlap {
    pub pr_a: u64,
    pub pr_b: u64,
    pub files: Vec<String>,
    pub severity: String,
}

#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct SeverityMatrix {
    pub high: usize,
    pub medium: usize,
    pub low: usize,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct PrOverlapOutput {
    pub engine: String,
    pub open_prs: usize,
    pub overlaps: Vec<Overlap>,
    pub severity_matrix: SeverityMatrix,
}

pub fn classify_severity(shared_files: &[String]) -> &'static str {
    let has_critical = shared_files.iter().any(|f| {
        let lower = f.to_ascii_lowercase();
        let base = lower.rsplit('/').next().unwrap_or(&lower);
        matches!(
            base,
            "cargo.toml"
                | "cargo.lock"
                | "package.json"
                | "package-lock.json"
                | "bun.lock"
                | "go.mod"
                | "go.sum"
                | "pyproject.toml"
        )
    });
    if shared_files.len() >= 5 || (has_critical && shared_files.len() >= 2) {
        "high"
    } else if shared_files.len() >= 2 || has_critical {
        "medium"
    } else {
        "low"
    }
}

pub fn compute_overlaps(prs: &[PrFiles]) -> Vec<Overlap> {
    let mut overlaps = Vec::new();
    for i in 0..prs.len() {
        let set_a: BTreeSet<&str> = prs[i].files.iter().map(String::as_str).collect();
        for j in (i + 1)..prs.len() {
            let mut shared_set = BTreeSet::new();
            for f in &prs[j].files {
                if set_a.contains(f.as_str()) {
                    shared_set.insert(f.clone());
                }
            }
            if !shared_set.is_empty() {
                let shared: Vec<String> = shared_set.into_iter().collect();
                let severity = classify_severity(&shared).to_string();
                let (pr_a, pr_b) = if prs[i].number <= prs[j].number {
                    (prs[i].number, prs[j].number)
                } else {
                    (prs[j].number, prs[i].number)
                };
                overlaps.push(Overlap {
                    pr_a,
                    pr_b,
                    files: shared,
                    severity,
                });
            }
        }
    }
    overlaps.sort_by(|a, b| a.pr_a.cmp(&b.pr_a).then_with(|| a.pr_b.cmp(&b.pr_b)));
    overlaps
}

pub fn build_severity_matrix(overlaps: &[Overlap]) -> SeverityMatrix {
    let mut matrix = SeverityMatrix::default();
    for ov in overlaps {
        match ov.severity.as_str() {
            "high" => matrix.high += 1,
            "medium" => matrix.medium += 1,
            _ => matrix.low += 1,
        }
    }
    matrix
}

#[derive(Debug, Deserialize)]
struct GhAuthor {
    #[serde(default, deserialize_with = "null_to_default")]
    login: String,
}

#[derive(Debug, Deserialize)]
struct GhFileEntry {
    #[serde(default, deserialize_with = "null_to_default")]
    path: String,
}

#[derive(Debug, Deserialize)]
struct GhPrRaw {
    number: u64,
    #[serde(default, deserialize_with = "null_to_default")]
    title: String,
    #[serde(default)]
    author: Option<GhAuthor>,
    #[serde(default)]
    files: Vec<GhFileEntry>,
}
pub fn validate_repo_slug(repo: &str) -> Result<&str, String> {
    let clean = repo.trim().trim_matches('/');
    let Some((owner, name)) = clean.split_once('/') else {
        return Err("provide --repo owner/name (invalid repo slug)".to_string());
    };
    if owner.is_empty()
        || name.is_empty()
        || name.contains('/')
        || owner == "."
        || owner == ".."
        || name == "."
        || name == ".."
        || owner.starts_with('-')
        || name.starts_with('-')
    {
        return Err(format!("invalid repo slug \"{repo}\""));
    }
    let valid_seg = |s: &str| {
        s.bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_' || b == b'.')
    };
    if !valid_seg(owner) || !valid_seg(name) {
        return Err(format!("invalid repo slug \"{repo}\""));
    }
    Ok(clean)
}

pub async fn fetch_prs_via_gh(repo: &str) -> Result<Vec<PrFiles>, String> {
    let mut cmd = tokio::process::Command::new("gh");
    #[cfg(windows)]
    cmd.creation_flags(dmb_core::process::CREATE_NO_WINDOW);
    cmd.kill_on_drop(true);
    cmd.args([
        "pr",
        "list",
        "--state",
        "open",
        "--limit",
        "50",
        "--json",
        "number,title,author,files",
    ]);
    if !repo.is_empty() {
        let clean_repo = validate_repo_slug(repo)?;
        cmd.args(["--repo", clean_repo]);
    }
    let output = tokio::time::timeout(Duration::from_secs(25), cmd.output())
        .await
        .map_err(|_| "gh pr list failed: timed out after 25s".to_string())?
        .map_err(|e| format!("gh pr list failed: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr).trim().to_string();
        return Err(if stderr.is_empty() {
            format!("gh pr list failed: exit status {}", output.status)
        } else {
            format!("gh pr list failed: {stderr}")
        });
    }

    let raw: Vec<GhPrRaw> = serde_json::from_slice(&output.stdout)
        .map_err(|e| format!("failed to parse gh pr list JSON: {e}"))?;

    Ok(raw
        .into_iter()
        .map(|r| PrFiles {
            number: r.number,
            title: r.title,
            author: r.author.map(|a| a.login).unwrap_or_default(),
            files: r.files.into_iter().map(|f| f.path).collect(),
        })
        .collect())
}

#[derive(Debug, Deserialize)]
struct ApiPrRaw {
    number: u64,
    #[serde(default, deserialize_with = "null_to_default")]
    title: String,
    #[serde(default)]
    user: Option<GhAuthor>,
}

#[derive(Debug, Deserialize)]
struct ApiPrFileRaw {
    #[serde(default, deserialize_with = "null_to_default")]
    filename: String,
}

pub async fn fetch_prs_via_api(
    client: &reqwest::Client,
    api_base: &str,
    repo: &str,
    github_token: Option<&str>,
) -> Result<Vec<PrFiles>, String> {
    let validated = crate::validate_egress_url(api_base)?;
    let clean_repo = validate_repo_slug(repo)?;
    let safe_token = crate::github_token_for_url(&validated, github_token);

    let pulls_url = format!(
        "{}/repos/{}/pulls?state=open&per_page=50",
        api_base.trim_end_matches('/'),
        clean_repo
    );
    let mut req = client
        .get(&pulls_url)
        .header("Accept", "application/vnd.github+json")
        .header("User-Agent", format!("deepmodebot-dmb-net/{VERSION}"));
    if let Some(tok) = safe_token {
        req = req.header("Authorization", format!("Bearer {tok}"));
    }
    let resp = req
        .send()
        .await
        .map_err(|e| format!("github pulls request failed: {e}"))?;
    let status = resp.status();
    if status != reqwest::StatusCode::OK {
        return Err(format!("github pulls status {}", status.as_u16()));
    }
    let body = read_bounded_body(resp, MAX_BODY_BYTES).await?;
    let pulls: Vec<ApiPrRaw> =
        serde_json::from_slice(&body).map_err(|e| format!("failed to decode pulls JSON: {e}"))?;

    let sem = Arc::new(Semaphore::new(MAX_CONCURRENT_REQUESTS));
    let mut tasks: JoinSet<Result<(u64, Vec<String>), String>> = JoinSet::new();
    let token_owned = safe_token.map(str::to_string);

    for pr in &pulls {
        let client = client.clone();
        let files_url = format!(
            "{}/repos/{}/pulls/{}/files?per_page=100",
            api_base.trim_end_matches('/'),
            clean_repo,
            pr.number
        );
        let number = pr.number;
        let sem = Arc::clone(&sem);
        let token = token_owned.clone();
        tasks.spawn(async move {
            let _permit = sem
                .acquire_owned()
                .await
                .map_err(|e| format!("semaphore error: {e}"))?;
            let mut req = client
                .get(&files_url)
                .header("Accept", "application/vnd.github+json")
                .header("User-Agent", format!("deepmodebot-dmb-net/{VERSION}"));
            if let Some(tok) = token.as_deref().filter(|t| !t.is_empty()) {
                req = req.header("Authorization", format!("Bearer {tok}"));
            }
            let resp = req
                .send()
                .await
                .map_err(|e| format!("github PR #{number} files request failed: {e}"))?;
            let status = resp.status();
            if status != reqwest::StatusCode::OK {
                return Err(format!(
                    "github PR #{number} files status {}",
                    status.as_u16()
                ));
            }
            let body = read_bounded_body(resp, MAX_BODY_BYTES).await?;
            let files: Vec<ApiPrFileRaw> = serde_json::from_slice(&body)
                .map_err(|e| format!("failed to decode PR #{number} files JSON: {e}"))?;
            Ok((
                number,
                files
                    .into_iter()
                    .map(|f| f.filename)
                    .filter(|s| !s.is_empty())
                    .collect(),
            ))
        });
    }

    let mut files_by_pr: BTreeMap<u64, Vec<String>> = BTreeMap::new();
    let collect_all = async {
        while let Some(res) = tasks.join_next().await {
            match res {
                Ok(Ok((num, files))) => {
                    files_by_pr.insert(num, files);
                }
                Ok(Err(e)) => return Err(e),
                Err(e) => return Err(format!("PR files task failed: {e}")),
            }
        }
        Ok(())
    };
    let collect_result = tokio::time::timeout(Duration::from_secs(30), collect_all).await;
    match collect_result {
        Err(_) => {
            tasks.abort_all();
            return Err("PR files fetch timed out after 30s".to_string());
        }
        Ok(Err(err)) => {
            tasks.abort_all();
            return Err(err);
        }
        Ok(Ok(())) => {}
    }
    Ok(pulls
        .into_iter()
        .map(|p| PrFiles {
            files: files_by_pr.remove(&p.number).unwrap_or_default(),
            number: p.number,
            title: p.title,
            author: p.user.map(|u| u.login).unwrap_or_default(),
        })
        .collect())
}

pub fn format_pr_overlap_text(out: &PrOverlapOutput) -> String {
    let mut buf = format!(
        "dmb-net pr-overlap: {} open PR(s), {} overlap pair(s)\n",
        out.open_prs,
        out.overlaps.len()
    );
    for ov in &out.overlaps {
        buf.push_str(&format!(
            "  PR #{} <-> PR #{} [{}]: {}\n",
            ov.pr_a,
            ov.pr_b,
            ov.severity,
            ov.files.join(", ")
        ));
    }
    buf
}

pub async fn execute_pr_overlap(args: &[String]) -> Result<String, String> {
    let parsed = parse_flags(args, &["repo", "api-base"], &["json"])?;
    if parsed.help_requested {
        return Ok(
            "Usage: dmb-net pr-overlap [--repo owner/name] [--json] [--api-base URL]\n".to_string(),
        );
    }

    let repo = parsed.get_str("repo", "");
    let as_json = parsed.get_bool("json", false);
    let api_base = parsed.get_str("api-base", "");

    let prs = if !api_base.is_empty() {
        let validated = crate::validate_egress_url(api_base)?;
        let client = crate::build_http_client(Duration::from_secs(20))?;
        let token = if crate::is_github_api_url(&validated) {
            std::env::var("GITHUB_TOKEN").ok().filter(|t| !t.is_empty())
        } else {
            None
        };
        fetch_prs_via_api(&client, api_base, repo, token.as_deref()).await?
    } else if dmb_core::process::which("gh").is_some() {
        fetch_prs_via_gh(repo).await?
    } else if !repo.is_empty() {
        let validated = crate::validate_egress_url("https://api.github.com")?;
        let client = crate::build_http_client(Duration::from_secs(20))?;
        let token = if crate::is_github_api_url(&validated) {
            std::env::var("GITHUB_TOKEN").ok().filter(|t| !t.is_empty())
        } else {
            None
        };
        fetch_prs_via_api(&client, "https://api.github.com", repo, token.as_deref()).await?
    } else {
        return Err("gh CLI not found; install gh or pass --repo owner/name".to_string());
    };

    let overlaps = compute_overlaps(&prs);
    let severity_matrix = build_severity_matrix(&overlaps);
    let out = PrOverlapOutput {
        engine: "rust-tokio".to_string(),
        open_prs: prs.len(),
        overlaps,
        severity_matrix,
    };

    if as_json {
        let mut s = serde_json::to_string_pretty(&out)
            .map_err(|e| format!("failed to encode JSON: {e}"))?;
        s.push('\n');
        Ok(s)
    } else {
        Ok(format_pr_overlap_text(&out))
    }
}

pub async fn run_pr_overlap(args: &[String]) -> Result<(), String> {
    let output = execute_pr_overlap(args).await?;
    print!("{output}");
    Ok(())
}
