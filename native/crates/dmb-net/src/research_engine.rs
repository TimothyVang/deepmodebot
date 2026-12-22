use std::collections::HashMap;
use std::sync::Arc;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use tokio::sync::Semaphore;
use tokio::task::JoinSet;
use url::form_urlencoded;

use crate::fetch_papers::{fetch_papers, DEFAULT_ARXIV_API};
use crate::flags::parse_flags;
use crate::research_parsers::{
    hits_from_arxiv_papers, parse_biorxiv, parse_cisa_kev, parse_clinicaltrials, parse_crates,
    parse_crossref, parse_datacite, parse_deps_dev, parse_eric, parse_europepmc,
    parse_federalregister, parse_github_advisories, parse_github_issues, parse_github_repos,
    parse_hal, parse_hf_hub, parse_hf_papers, parse_hn, parse_ietf, parse_npm, parse_nvd,
    parse_openalex, parse_openalex_institution_id, parse_openreview, parse_osv,
    parse_pubmed_esearch, parse_pubmed_esummary, parse_pypi, parse_ror, parse_semanticscholar,
    parse_stackexchange, parse_wikidata, parse_wikipedia, parse_worldbank, parse_zenodo,
    ResearchHit,
};
use crate::research_sources::{all_adapter_names, preset_adapters};
use crate::{research_cache, research_guard, research_router};
use crate::{github_token_for_url, read_bounded_body, split_csv, validate_egress_url, VERSION};

const MAX_CONCURRENT_SOURCES: usize = 6;
const MAX_BODY_BYTES: usize = 8 << 20;
const SOURCE_TIMEOUT_SECS: u64 = 18;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ResolvedUniversity {
    pub query: String,
    pub openalex_id: String,
    pub name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub ror: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct SourceError {
    pub source: String,
    pub error: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ResearchOutput {
    pub engine: String,
    pub query: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub preset: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub university: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub resolved_universities: Vec<ResolvedUniversity>,
    pub sources_requested: Vec<String>,
    pub sources_succeeded: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub source_errors: Vec<SourceError>,
    pub total_hits: usize,
    pub peer_reviewed_hits: usize,
    pub retracted_hits: usize,
    pub hits: Vec<ResearchHit>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub route_reason: String,
    #[serde(default, skip_serializing_if = "is_false")]
    pub cache_enabled: bool,
    #[serde(default, skip_serializing_if = "is_zero")]
    pub cache_hits: usize,
    #[serde(default, skip_serializing_if = "is_zero")]
    pub cache_misses: usize,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub cached_sources: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub cache_path: String,
    #[serde(default, skip_serializing_if = "is_false")]
    pub guard_enabled: bool,
    #[serde(default, skip_serializing_if = "is_zero")]
    pub guard_scanned: usize,
    #[serde(default, skip_serializing_if = "is_zero")]
    pub guard_quarantined: usize,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub quarantined_hits: Vec<research_guard::QuarantinedHit>,
    #[serde(default, skip_serializing_if = "is_zero_u128")]
    pub elapsed_ms: u128,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub warnings: Vec<String>,
}
fn is_false(value: &bool) -> bool { !*value }
fn is_zero(value: &usize) -> bool { *value == 0 }
fn is_zero_u128(value: &u128) -> bool { *value == 0 }

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ResearchRequest {
    pub query: String,
    pub preset: String,
    pub sources: Vec<String>,
    pub university: String,
    pub peer_reviewed: bool,
    pub since: Option<u32>,
    pub limit: usize,
    pub api_base: Option<String>,
    #[serde(default)]
    pub auto_route: bool,
    #[serde(default)]
    pub no_cache: bool,
    #[serde(default = "default_cache_ttl")]
    pub cache_ttl_secs: u64,
    #[serde(default)]
    pub cache_dir: Option<String>,
    #[serde(default)]
    pub no_guard: bool,
}
fn default_cache_ttl() -> u64 { 86_400 }

#[derive(Clone)]
struct FetchCtx {
    client: reqwest::Client,
    query: String,
    limit: usize,
    peer_reviewed: bool,
    since: Option<u32>,
    institution_ids: Vec<String>,
    university_query: String,
    api_base: Option<String>,
    gh_token: Option<String>,
}

impl std::fmt::Debug for FetchCtx {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("FetchCtx").field("query", &self.query).field("limit", &self.limit)
            .field("peer_reviewed", &self.peer_reviewed).field("since", &self.since)
            .field("institution_ids", &self.institution_ids).field("university_query", &self.university_query)
            .field("api_base", &self.api_base).field("gh_token", &self.gh_token.as_ref().map(|_| "<redacted>")).finish()
    }
}

fn user_agent() -> String {
    format!("deepmodebot/{VERSION} (https://github.com/TimothyVang/deepmodebot)")
}

fn enc(s: &str) -> String {
    form_urlencoded::byte_serialize(s.as_bytes()).collect()
}

fn is_valid_pubmed_id(id: &str) -> bool {
    !id.is_empty() && id.bytes().all(|b| b.is_ascii_digit())
}

fn encode_path_segment(seg: &str) -> Result<String, String> {
    const HEX: &[u8; 16] = b"0123456789ABCDEF";
    if seg.is_empty() || seg == "." || seg == ".." {
        return Err(format!("invalid URL path segment: {seg:?}"));
    }
    let mut out = String::with_capacity(seg.len());
    for b in seg.bytes() {
        if b.is_ascii_alphanumeric() || matches!(b, b'-' | b'.' | b'_' | b'~') {
            out.push(b as char);
        } else {
            out.push('%');
            out.push(HEX[(b >> 4) as usize] as char);
            out.push(HEX[(b & 0x0f) as usize] as char);
        }
    }
    Ok(out)
}

fn endpoint(ctx: &FetchCtx, default_base: &str, path_and_query: &str) -> String {
    let base = ctx
        .api_base
        .as_deref()
        .unwrap_or(default_base)
        .trim_end_matches('/');
    format!("{base}{path_and_query}")
}

async fn request_json(ctx: &FetchCtx, url: &str, payload: Option<&Value>) -> Result<Value, String> {
    let parsed = validate_egress_url(url)?;
    for attempt in 0..=2 {
        let mut req = if let Some(value) = payload { ctx.client.post(parsed.as_str()).json(value) } else { ctx.client.get(parsed.as_str()) };
        req = req.header("User-Agent", user_agent()).header("Accept", "application/json");
        if payload.is_none() {
            if let Some(tok) = github_token_for_url(&parsed, ctx.gh_token.as_deref()) {
                req = req.header("Authorization", format!("Bearer {tok}"));
            }
        }
        let resp = req.send().await.map_err(|e| format!("request failed: {e}"))?;
        let status = resp.status();
        if matches!(status.as_u16(), 429 | 502 | 503 | 504) && attempt < 2 {
            let delay = resp.headers().get(reqwest::header::RETRY_AFTER).and_then(|v| v.to_str().ok())
                .and_then(|v| v.trim().parse::<u64>().ok()).map(|s| Duration::from_secs(s.min(3)))
                .unwrap_or_else(|| Duration::from_millis(if attempt == 0 { 300 } else { 900 }));
            drop(resp);
            tokio::time::sleep(delay).await;
            continue;
        }
        let body = read_bounded_body(resp, MAX_BODY_BYTES).await?;
        if !status.is_success() {
            let preview = crate::truncate_chars(&String::from_utf8_lossy(&body), 180);
            return Err(format!("HTTP {status}: {}", preview.trim()));
        }
        return serde_json::from_slice(&body).map_err(|e| format!("invalid JSON: {e}"));
    }
    unreachable!()
}
async fn get_json(ctx: &FetchCtx, url: &str) -> Result<Value, String> { request_json(ctx, url, None).await }
async fn post_json(ctx: &FetchCtx, url: &str, payload: &Value) -> Result<Value, String> { request_json(ctx, url, Some(payload)).await }

fn utc_date_offset(days_back: i64) -> String {
    let secs = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0);
    let z = (secs / 86_400) - days_back + 719_468;
    let era = z.div_euclid(146_097);
    let doe = (z - era * 146_097) as u64;
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let y = (yoe as i64) + era * 400;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = doy - (153 * mp + 2) / 5 + 1;
    let m = if mp < 10 { mp + 3 } else { mp - 9 };
    let year = if m <= 2 { y + 1 } else { y };
    format!("{year:04}-{m:02}-{d:02}")
}

fn split_ecosystem_pkg(query: &str, default_eco: &str) -> (String, String) {
    let first = query.split_whitespace().next().unwrap_or("").trim();
    if let Some((eco, pkg)) = first.split_once(':') {
        if !eco.is_empty() && !pkg.is_empty() {
            return (eco.to_string(), pkg.to_string());
        }
    }
    (default_eco.to_string(), first.to_string())
}

async fn resolve_universities(ctx: &FetchCtx, names: &[String]) -> Vec<ResolvedUniversity> {
    let mut resolved = Vec::new();
    for name in names.iter().take(5) {
        let url = endpoint(
            ctx,
            "https://api.openalex.org",
            &format!("/institutions?search={}&per-page=1", enc(name)),
        );
        if let Ok(val) = get_json(ctx, &url).await {
            if let Some((id, display, ror)) = parse_openalex_institution_id(&val) {
                resolved.push(ResolvedUniversity {
                    query: name.clone(),
                    openalex_id: id,
                    name: display,
                    ror,
                });
            }
        }
    }
    resolved
}

async fn fetch_openalex(ctx: &FetchCtx) -> Result<Vec<ResearchHit>, String> {
    let mut filters = Vec::new();
    if !ctx.institution_ids.is_empty() {
        filters.push(format!(
            "authorships.institutions.lineage:{}",
            ctx.institution_ids.join("|")
        ));
    }
    if ctx.peer_reviewed {
        filters.push("primary_location.source.type:journal|conference".to_string());
        filters.push("is_retracted:false".to_string());
    }
    if let Some(yr) = ctx.since {
        filters.push(format!("from_publication_date:{yr}-01-01"));
    }
    let filter_qs = if filters.is_empty() {
        String::new()
    } else {
        format!("&filter={}", enc(&filters.join(",")))
    };
    let path = format!(
        "/works?search={}&per-page={}{filter_qs}",
        enc(&ctx.query),
        ctx.limit
    );
    let url = endpoint(ctx, "https://api.openalex.org", &path);
    Ok(parse_openalex(&get_json(ctx, &url).await?))
}

async fn fetch_pubmed(ctx: &FetchCtx) -> Result<Vec<ResearchHit>, String> {
    let search_url = endpoint(
        ctx,
        "https://eutils.ncbi.nlm.nih.gov",
        &format!(
            "/entrez/eutils/esearch.fcgi?db=pubmed&term={}&retmax={}&retmode=json",
            enc(&ctx.query),
            ctx.limit
        ),
    );
    let ids: Vec<String> = parse_pubmed_esearch(&get_json(ctx, &search_url).await?)
        .into_iter()
        .filter(|id| is_valid_pubmed_id(id))
        .collect();
    if ids.is_empty() {
        return Ok(Vec::new());
    }
    let sum_url = endpoint(
        ctx,
        "https://eutils.ncbi.nlm.nih.gov",
        &format!(
            "/entrez/eutils/esummary.fcgi?db=pubmed&id={}&retmode=json",
            ids.join(",")
        ),
    );
    Ok(parse_pubmed_esummary(&get_json(ctx, &sum_url).await?, &ids))
}

async fn dispatch_academic(source: &str, ctx: &FetchCtx) -> Option<Result<Vec<ResearchHit>, String>> {
    match source {
        "openalex" => Some(fetch_openalex(ctx).await),
        "ror" => {
            let term = if ctx.university_query.is_empty() {
                ctx.query.as_str()
            } else {
                ctx.university_query.as_str()
            };
            let url = endpoint(
                ctx,
                "https://api.ror.org",
                &format!("/v2/organizations?query={}", enc(term)),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_ror(&v, ctx.limit)))
        }
        "crossref" => {
            let since = ctx
                .since
                .map(|y| format!("&filter=from-pub-date:{y}"))
                .unwrap_or_default();
            let url = endpoint(
                ctx,
                "https://api.crossref.org",
                &format!("/works?query={}&rows={}{since}", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_crossref(&v)))
        }
        "semanticscholar" => {
            let fields = "title,year,citationCount,venue,url,externalIds,openAccessPdf,authors";
            let url = endpoint(
                ctx,
                "https://api.semanticscholar.org",
                &format!(
                    "/graph/v1/paper/search?query={}&limit={}&fields={fields}",
                    enc(&ctx.query),
                    ctx.limit
                ),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_semanticscholar(&v)))
        }
        "arxiv" => {
            let base = ctx.api_base.as_deref().unwrap_or(DEFAULT_ARXIV_API);
            Some(
                fetch_papers(&ctx.client, base, "", &ctx.query, ctx.limit)
                    .await
                    .map(hits_from_arxiv_papers),
            )
        }
        "openreview" => {
            let url = endpoint(
                ctx,
                "https://api2.openreview.net",
                &format!("/notes/search?term={}&limit={}", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_openreview(&v)))
        }
        "eric" => {
            let url = endpoint(
                ctx,
                "https://api.ies.ed.gov",
                &format!("/eric/?search={}&rows={}&format=json", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_eric(&v)))
        }
        "hal" => {
            let fl = "docid,title_s,authFullName_s,producedDateY_i,uri_s,doiId_s,docType_s";
            let url = endpoint(
                ctx,
                "https://api.archives-ouvertes.fr",
                &format!("/search/?q={}&rows={}&wt=json&fl={fl}", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_hal(&v)))
        }
        _ => None,
    }
}

async fn dispatch_biomed_data(
    source: &str,
    ctx: &FetchCtx,
) -> Option<Result<Vec<ResearchHit>, String>> {
    match source {
        "europepmc" => {
            let url = endpoint(
                ctx,
                "https://www.ebi.ac.uk",
                &format!(
                    "/europepmc/webservices/rest/search?query={}&format=json&pageSize={}",
                    enc(&ctx.query),
                    ctx.limit
                ),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_europepmc(&v)))
        }
        "pubmed" => Some(fetch_pubmed(ctx).await),
        "clinicaltrials" => {
            let url = endpoint(
                ctx,
                "https://clinicaltrials.gov",
                &format!("/api/v2/studies?query.term={}&pageSize={}", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_clinicaltrials(&v)))
        }
        "biorxiv" => {
            let from = utc_date_offset(30);
            let to = utc_date_offset(0);
            let url = endpoint(
                ctx,
                "https://api.biorxiv.org",
                &format!("/details/biorxiv/{from}/{to}/0/json"),
            );
            Some(
                get_json(ctx, &url)
                    .await
                    .map(|v| parse_biorxiv(&v, &ctx.query, ctx.limit)),
            )
        }
        "zenodo" => {
            let url = endpoint(
                ctx,
                "https://zenodo.org",
                &format!("/api/records?q={}&size={}", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_zenodo(&v)))
        }
        "datacite" => {
            let url = endpoint(
                ctx,
                "https://api.datacite.org",
                &format!("/dois?query={}&page[size]={}", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_datacite(&v)))
        }
        "hf-papers" => {
            let url = endpoint(ctx, "https://huggingface.co", "/api/daily_papers?limit=50");
            Some(
                get_json(ctx, &url)
                    .await
                    .map(|v| parse_hf_papers(&v, &ctx.query, ctx.limit)),
            )
        }
        "hf-models" => {
            let url = endpoint(
                ctx,
                "https://huggingface.co",
                &format!("/api/models?search={}&limit={}", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_hf_hub(&v, "hf-models")))
        }
        "hf-datasets" => {
            let url = endpoint(
                ctx,
                "https://huggingface.co",
                &format!("/api/datasets?search={}&limit={}", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_hf_hub(&v, "hf-datasets")))
        }
        _ => None,
    }
}

async fn dispatch_sec_code(source: &str, ctx: &FetchCtx) -> Option<Result<Vec<ResearchHit>, String>> {
    match source {
        "ietf" => {
            let url = endpoint(
                ctx,
                "https://datatracker.ietf.org",
                &format!(
                    "/api/v1/doc/document/?type=rfc&title__icontains={}&limit={}&format=json",
                    enc(&ctx.query),
                    ctx.limit
                ),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_ietf(&v)))
        }
        "nvd" => {
            let url = endpoint(
                ctx,
                "https://services.nvd.nist.gov",
                &format!(
                    "/rest/json/cves/2.0?keywordSearch={}&resultsPerPage={}",
                    enc(&ctx.query),
                    ctx.limit
                ),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_nvd(&v)))
        }
        "osv" => {
            let (eco, pkg) = split_ecosystem_pkg(&ctx.query, "");
            let body = if eco.is_empty() {
                json!({ "package": { "name": pkg } })
            } else {
                json!({ "package": { "name": pkg, "ecosystem": eco } })
            };
            let url = endpoint(ctx, "https://api.osv.dev", "/v1/query");
            Some(post_json(ctx, &url, &body).await.map(|v| parse_osv(&v, ctx.limit)))
        }
        "cisa-kev" => {
            let url = endpoint(
                ctx,
                "https://www.cisa.gov",
                "/sites/default/files/feeds/known_exploited_vulnerabilities.json",
            );
            Some(
                get_json(ctx, &url)
                    .await
                    .map(|v| parse_cisa_kev(&v, &ctx.query, ctx.limit)),
            )
        }
        "github-advisories" => {
            let url = endpoint(ctx, "https://api.github.com", "/advisories?per_page=30");
            Some(
                get_json(ctx, &url)
                    .await
                    .map(|v| parse_github_advisories(&v, &ctx.query, ctx.limit)),
            )
        }
        "github-repos" => {
            let url = endpoint(
                ctx,
                "https://api.github.com",
                &format!(
                    "/search/repositories?q={}&sort=stars&order=desc&per_page={}",
                    enc(&ctx.query),
                    ctx.limit
                ),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_github_repos(&v)))
        }
        "github-issues" => {
            let q = format!("{} is:issue is:open", ctx.query);
            let url = endpoint(
                ctx,
                "https://api.github.com",
                &format!(
                    "/search/issues?q={}&sort=comments&order=desc&per_page={}",
                    enc(&q),
                    ctx.limit
                ),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_github_issues(&v)))
        }
        "npm" => {
            let url = endpoint(
                ctx,
                "https://registry.npmjs.org",
                &format!("/-/v1/search?text={}&size={}", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_npm(&v)))
        }
        "crates" => {
            let url = endpoint(
                ctx,
                "https://crates.io",
                &format!("/api/v1/crates?q={}&per_page={}", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_crates(&v)))
        }
        "pypi" => {
            let (_, pkg) = split_ecosystem_pkg(&ctx.query, "pypi");
            let encoded_pkg = match encode_path_segment(&pkg) {
                Ok(s) => s,
                Err(e) => return Some(Err(e)),
            };
            let url = endpoint(ctx, "https://pypi.org", &format!("/pypi/{encoded_pkg}/json"));
            Some(get_json(ctx, &url).await.map(|v| parse_pypi(&v)))
        }
        "deps-dev" => {
            let (sys, pkg) = split_ecosystem_pkg(&ctx.query, "npm");
            let encoded_sys = match encode_path_segment(&sys) {
                Ok(s) => s,
                Err(e) => return Some(Err(e)),
            };
            let encoded_pkg = match encode_path_segment(&pkg) {
                Ok(s) => s,
                Err(e) => return Some(Err(e)),
            };
            let url = endpoint(
                ctx,
                "https://api.deps.dev",
                &format!("/v3/systems/{encoded_sys}/packages/{encoded_pkg}"),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_deps_dev(&v)))
        }
        _ => None,
    }
}

async fn dispatch_gov_web(source: &str, ctx: &FetchCtx) -> Option<Result<Vec<ResearchHit>, String>> {
    match source {
        "federalregister" => {
            let url = endpoint(
                ctx,
                "https://www.federalregister.gov",
                &format!(
                    "/api/v1/documents.json?conditions[term]={}&per_page={}",
                    enc(&ctx.query),
                    ctx.limit
                ),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_federalregister(&v)))
        }
        "worldbank" => {
            let url = endpoint(
                ctx,
                "https://search.worldbank.org",
                &format!("/api/v2/wds?format=json&qterm={}&rows={}", enc(&ctx.query), ctx.limit),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_worldbank(&v)))
        }
        "hn" => {
            let url = endpoint(
                ctx,
                "https://hn.algolia.com",
                &format!(
                    "/api/v1/search?query={}&hitsPerPage={}",
                    enc(&ctx.query),
                    ctx.limit
                ),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_hn(&v)))
        }
        "stackexchange" => {
            let url = endpoint(
                ctx,
                "https://api.stackexchange.com",
                &format!(
                    "/2.3/search/advanced?order=desc&sort=relevance&q={}&site=stackoverflow&pagesize={}",
                    enc(&ctx.query),
                    ctx.limit
                ),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_stackexchange(&v)))
        }
        "wikipedia" => {
            let url = endpoint(
                ctx,
                "https://en.wikipedia.org",
                &format!(
                    "/w/api.php?action=query&list=search&srsearch={}&srlimit={}&format=json",
                    enc(&ctx.query),
                    ctx.limit
                ),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_wikipedia(&v)))
        }
        "wikidata" => {
            let url = endpoint(
                ctx,
                "https://www.wikidata.org",
                &format!(
                    "/w/api.php?action=wbsearchentities&search={}&language=en&limit={}&format=json",
                    enc(&ctx.query),
                    ctx.limit
                ),
            );
            Some(get_json(ctx, &url).await.map(|v| parse_wikidata(&v)))
        }
        _ => None,
    }
}

async fn fetch_single_source(source: &str, ctx: &FetchCtx) -> Result<Vec<ResearchHit>, String> {
    if let Some(res) = dispatch_academic(source, ctx).await {
        return res;
    }
    if let Some(res) = dispatch_biomed_data(source, ctx).await {
        return res;
    }
    if let Some(res) = dispatch_sec_code(source, ctx).await {
        return res;
    }
    if let Some(res) = dispatch_gov_web(source, ctx).await {
        return res;
    }
    Err(format!(
        "unknown source `{source}`; run `dmb net sources --live-only` to list valid adapters"
    ))
}

fn hit_richness(hit: &ResearchHit) -> usize {
    let mut score = 0;
    if !hit.doi.is_empty() {
        score += 3;
    }
    if !hit.institutions.is_empty() {
        score += 3;
    }
    if hit.citations.is_some() {
        score += 2;
    }
    if hit.peer_reviewed == Some(true) {
        score += 2;
    }
    if !hit.pdf_url.is_empty() {
        score += 1;
    }
    score + hit.authors.len().min(3)
}

fn hit_dedup_key(hit: &ResearchHit) -> String {
    if !hit.doi.is_empty() {
        return format!("doi:{}", hit.doi.to_ascii_lowercase());
    }
    let norm: String = hit
        .title
        .chars()
        .filter(|c| c.is_alphanumeric())
        .collect::<String>()
        .to_ascii_lowercase();
    format!("title:{norm}")
}

fn merge_duplicate_hit(existing: &mut ResearchHit, incoming: ResearchHit) {
    let (mut preferred, other) = if hit_richness(&incoming) > hit_richness(existing) {
        (incoming, std::mem::take(existing))
    } else {
        (std::mem::take(existing), incoming)
    };
    preferred.retracted |= other.retracted;
    for url in other.code_urls {
        if !preferred.code_urls.contains(&url) {
            preferred.code_urls.push(url);
        }
    }
    for institution in other.institutions {
        if !preferred.institutions.contains(&institution) {
            preferred.institutions.push(institution);
        }
    }
    *existing = preferred;
}

fn dedup_and_filter(
    hits: Vec<ResearchHit>,
    peer_reviewed_only: bool,
    since: Option<u32>,
) -> Vec<ResearchHit> {
    let mut by_key: HashMap<String, ResearchHit> = HashMap::new();
    let mut order: Vec<String> = Vec::new();
    for hit in hits {
        if peer_reviewed_only && hit.peer_reviewed != Some(true) {
            continue;
        }
        if let Some(min_year) = since {
            if hit.year.is_some_and(|y| y < min_year) {
                continue;
            }
        }
        let key = hit_dedup_key(&hit);
        if let Some(existing) = by_key.get_mut(&key) {
            merge_duplicate_hit(existing, hit);
        } else {
            order.push(key.clone());
            by_key.insert(key, hit);
        }
    }
    order.into_iter().filter_map(|k| by_key.remove(&k)).collect()
}

pub fn resolve_source_list(preset: &str, sources_csv: &str, has_university: bool) -> Result<Vec<String>, String> {
    if !sources_csv.trim().is_empty() {
        let valid = all_adapter_names();
        let chosen: Vec<String> = split_csv(sources_csv)
            .into_iter()
            .map(|s| s.to_ascii_lowercase())
            .collect();
        for s in &chosen {
            if !valid.contains(&s.as_str()) {
                return Err(format!(
                    "unknown adapter `{s}` (valid live adapters: {})",
                    valid.join(", ")
                ));
            }
        }
        return Ok(chosen);
    }
    let effective = if !preset.trim().is_empty() {
        preset.trim()
    } else if has_university {
        "university"
    } else {
        "academic"
    };
    preset_adapters(effective)
        .map(|s| s.to_vec())
        .ok_or_else(|| format!("unknown preset `{effective}` (run `dmb net sources --json` to list presets)"))
}

fn source_cache_key(ctx: &FetchCtx, src: &str) -> String {
    let key_source = format!(
        "{}:{}:{}",
        ctx.api_base.as_deref().unwrap_or(""),
        ctx.university_query.trim().to_ascii_lowercase(),
        src
    );
    research_cache::build_cache_key(
        &key_source,
        &ctx.query,
        ctx.limit,
        ctx.peer_reviewed,
        ctx.since,
        &ctx.institution_ids,
    )
}

async fn resolve_universities_cached(
    ctx: &FetchCtx,
    university: &str,
    cache_path: Option<&std::path::Path>,
    warnings: &mut Vec<String>,
) -> Vec<ResolvedUniversity> {
    let mut resolved = Vec::new();
    for name in split_csv(university).into_iter().take(5) {
        let cache_name = format!("{}:{}", ctx.api_base.as_deref().unwrap_or(""), name);
        let cached = cache_path.and_then(|path| match research_cache::get_institution(path, &cache_name) {
            Ok(v) => v,
            Err(e) => {
                warnings.push(format!("institution cache read: {e}"));
                None
            }
        });
        if let Some(value) = cached {
            resolved.push(value);
            continue;
        }
        for value in resolve_universities(ctx, std::slice::from_ref(&name)).await {
            if let Some(path) = cache_path {
                if let Err(e) = research_cache::put_institution(path, &cache_name, &value) {
                    warnings.push(format!("institution cache write: {e}"));
                }
            }
            resolved.push(value);
        }
    }
    resolved
}

fn partition_cached_sources(
    sources: &[String],
    ctx: &FetchCtx,
    cache_path: Option<&std::path::Path>,
    warnings: &mut Vec<String>,
) -> (Vec<(usize, String, Vec<ResearchHit>)>, Vec<(usize, String)>, Vec<String>, usize) {
    let mut cached_batches = Vec::new();
    let mut live_sources = Vec::new();
    let mut cached_names = Vec::new();
    let mut misses = 0;
    for (idx, src) in sources.iter().enumerate() {
        let Some(path) = cache_path else {
            live_sources.push((idx, src.clone()));
            continue;
        };
        let key = source_cache_key(ctx, src);
        match research_cache::get::<Vec<ResearchHit>>(path, &key) {
            Ok(Some(hits)) => {
                cached_names.push(src.clone());
                cached_batches.push((idx, src.clone(), hits));
            }
            Ok(None) => {
                misses += 1;
                live_sources.push((idx, src.clone()));
            }
            Err(e) => {
                warnings.push(format!("cache read [{src}]: {e}"));
                misses += 1;
                live_sources.push((idx, src.clone()));
            }
        }
    }
    (cached_batches, live_sources, cached_names, misses)
}

async fn fetch_live_sources(
    live_sources: Vec<(usize, String)>,
    ctx: &FetchCtx,
) -> (Vec<(usize, String, Vec<ResearchHit>)>, Vec<SourceError>) {
    let sem = Arc::new(Semaphore::new(MAX_CONCURRENT_SOURCES));
    let mut tasks: JoinSet<(usize, String, Result<Vec<ResearchHit>, String>)> = JoinSet::new();
    for (idx, src_name) in live_sources {
        let task_ctx = ctx.clone();
        let sem = Arc::clone(&sem);
        tasks.spawn(async move {
            let _permit = sem.acquire_owned().await;
            let res = tokio::time::timeout(
                Duration::from_secs(SOURCE_TIMEOUT_SECS),
                fetch_single_source(&src_name, &task_ctx),
            )
            .await
            .unwrap_or_else(|_| Err(format!("timed out after {SOURCE_TIMEOUT_SECS}s")));
            (idx, src_name, res)
        });
    }
    let mut fresh = Vec::new();
    let mut errors = Vec::new();
    while let Some(joined) = tasks.join_next().await {
        match joined {
            Ok((idx, src, Ok(hits))) => fresh.push((idx, src, hits)),
            Ok((_, src, Err(error))) => errors.push(SourceError { source: src, error }),
            Err(e) => errors.push(SourceError { source: "runtime".into(), error: e.to_string() }),
        }
    }
    (fresh, errors)
}

fn persist_fresh_batches(
    fresh: Vec<(usize, String, Vec<ResearchHit>)>,
    ctx: &FetchCtx,
    cache_path: Option<&std::path::Path>,
    ttl_secs: u64,
    warnings: &mut Vec<String>,
    batches: &mut Vec<(usize, String, Vec<ResearchHit>)>,
) {
    for (idx, src, hits) in fresh {
        if let Some(path) = cache_path {
            let key = source_cache_key(ctx, &src);
            if let Err(e) = research_cache::put(path, &key, &src, &ctx.query, &hits, ttl_secs) {
                warnings.push(format!("cache write [{src}]: {e}"));
            }
        }
        batches.push((idx, src, hits));
    }
}

pub async fn run_multi_source_research(req: &ResearchRequest) -> Result<ResearchOutput, String> {
    let started = Instant::now();
    if !req.no_cache && req.cache_ttl_secs == 0 {
        return Err("--cache-ttl must be greater than zero".into());
    }
    if let Some(base) = &req.api_base {
        validate_egress_url(base)?;
    }
    let cache_path = (!req.no_cache).then(|| research_cache::default_cache_path(req.cache_dir.as_deref()));
    let mut warnings = Vec::new();
    let route = req.auto_route.then(|| research_router::route_query(&req.query));
    let sources = route.as_ref().map(|r| &r.sources).unwrap_or(&req.sources);
    let client = crate::build_http_client(Duration::from_secs(SOURCE_TIMEOUT_SECS))?;
    let gh_token = std::env::var("GITHUB_TOKEN")
        .or_else(|_| std::env::var("GH_TOKEN"))
        .ok()
        .filter(|t| !t.trim().is_empty());

    let mut ctx = FetchCtx {
        client,
        query: req.query.clone(),
        limit: req.limit.clamp(1, 25),
        peer_reviewed: req.peer_reviewed,
        since: req.since,
        institution_ids: Vec::new(),
        university_query: req.university.clone(),
        api_base: req.api_base.clone(),
        gh_token,
    };

    let resolved_universities =
        resolve_universities_cached(&ctx, &req.university, cache_path.as_deref(), &mut warnings).await;
    ctx.institution_ids = resolved_universities.iter().map(|u| u.openalex_id.clone()).collect();

    let (mut batches, live_sources, cached_sources, cache_misses) =
        partition_cached_sources(sources, &ctx, cache_path.as_deref(), &mut warnings);
    let (fresh, source_errors) = fetch_live_sources(live_sources, &ctx).await;
    persist_fresh_batches(fresh, &ctx, cache_path.as_deref(), req.cache_ttl_secs, &mut warnings, &mut batches);
    batches.sort_by_key(|(idx, _, _)| *idx);

    let mut sources_succeeded = Vec::new();
    let mut raw_hits = Vec::new();
    for (_, src, hits) in batches {
        sources_succeeded.push(src);
        raw_hits.extend(hits);
    }

    let guard_scanned = if req.no_guard { 0 } else { raw_hits.len() };
    let (raw_hits, quarantined_hits) = if req.no_guard {
        (raw_hits, Vec::new())
    } else {
        research_guard::filter_hits(raw_hits)
    };
    let hits = dedup_and_filter(raw_hits, req.peer_reviewed, req.since);
    let peer_reviewed_hits = hits.iter().filter(|h| h.peer_reviewed == Some(true)).count();
    let retracted_hits = hits.iter().filter(|h| h.retracted).count();

    Ok(ResearchOutput {
        engine: "rust-tokio-multi-source".to_string(),
        query: req.query.clone(),
        preset: req.preset.clone(),
        university: req.university.clone(),
        resolved_universities,
        sources_requested: sources.clone(),
        sources_succeeded,
        source_errors,
        total_hits: hits.len(),
        peer_reviewed_hits,
        retracted_hits,
        hits,
        route_reason: route.map(|r| r.reason).unwrap_or_default(),
        cache_enabled: cache_path.is_some(),
        cache_hits: cached_sources.len(),
        cache_misses,
        cached_sources,
        cache_path: cache_path.map(|p| p.display().to_string()).unwrap_or_default(),
        guard_enabled: !req.no_guard,
        guard_scanned,
        guard_quarantined: quarantined_hits.len(),
        quarantined_hits,
        elapsed_ms: started.elapsed().as_millis(),
        warnings,
    })
}

pub fn format_research_text(out: &ResearchOutput) -> String {
    let mut buf = format!(
        "dmb-net research: {} hit(s) ({} peer-reviewed, {} retracted) from {}/{} sources\n",
        out.total_hits,
        out.peer_reviewed_hits,
        out.retracted_hits,
        out.sources_succeeded.len(),
        out.sources_requested.len()
    );
    if !out.resolved_universities.is_empty() {
        let names: Vec<&str> = out
            .resolved_universities
            .iter()
            .map(|u| u.name.as_str())
            .collect();
        buf.push_str(&format!("  Universities: {}\n", names.join(", ")));
    }
    for h in &out.hits {
        let yr = h.year.map(|y| y.to_string()).unwrap_or_else(|| "n.d.".to_string());
        let cites = h.citations.map(|c| format!(" | cites:{c}")).unwrap_or_default();
        let inst = if h.institutions.is_empty() {
            String::new()
        } else {
            format!(" [{}]", h.institutions.iter().take(2).cloned().collect::<Vec<_>>().join(", "))
        };
        let warn = if h.retracted { " [RETRACTED]" } else { "" };
        buf.push_str(&format!(
            "  [{} | {} | {}{}{}] {}{} — {}\n",
            h.source, yr, h.evidence_hint, cites, warn, h.title, inst, h.url
        ));
    }
    append_research_diagnostics(out, &mut buf);
    buf
}

fn append_research_diagnostics(out: &ResearchOutput, buf: &mut String) {
    if !out.route_reason.is_empty() {
        buf.push_str(&format!("  Route: {}\n", out.route_reason));
    }
    if out.cache_hits > 0 {
        buf.push_str(&format!("  Cache hits: {} ({})\n", out.cache_hits, out.cached_sources.join(", ")));
    }
    if out.guard_quarantined > 0 {
        buf.push_str(&format!("  Guard quarantined: {} hit(s)\n", out.guard_quarantined));
        for q in &out.quarantined_hits {
            buf.push_str(&format!("    ! quarantined [{} {}]: {}\n", q.source, q.id, q.rules.join(", ")));
        }
    }
    for w in &out.warnings {
        buf.push_str(&format!("  ! warning: {w}\n"));
    }
    for e in &out.source_errors {
        buf.push_str(&format!("  ! source error [{}]: {}\n", e.source, e.error));
    }
}

fn parse_research_request(parsed: &crate::flags::ParsedFlags) -> Result<ResearchRequest, String> {
    let query = parsed.get_str("query", "").trim().to_string();
    let university = parsed.get_str("university", "").trim().to_string();
    if query.is_empty() && university.is_empty() {
        return Err("provide --query (and/or --university)".to_string());
    }
    let preset = parsed.get_str("preset", "").to_string();
    let sources_csv = parsed.get_str("sources", "");
    let auto_route = parsed.get_bool("auto-route", false) && sources_csv.is_empty() && preset.is_empty();
    let sources = if auto_route {
        Vec::new()
    } else {
        resolve_source_list(&preset, sources_csv, !university.is_empty())?
    };
    let no_cache = parsed.get_bool("no-cache", false);
    let cache_ttl_secs = parsed
        .get_str("cache-ttl", "86400")
        .parse::<u64>()
        .map_err(|_| "invalid --cache-ttl".to_string())?;
    if !no_cache && cache_ttl_secs == 0 {
        return Err("--cache-ttl must be greater than zero".into());
    }
    let since_str = parsed.get_str("since", "").trim();
    let since = if since_str.is_empty() {
        None
    } else {
        Some(
            since_str
                .parse::<u32>()
                .map_err(|_| format!("invalid --since year: {since_str:?}"))?,
        )
    };
    let api_base = parsed.get_str("api-base", "");
    Ok(ResearchRequest {
        query: if query.is_empty() { university.clone() } else { query },
        preset,
        sources,
        university,
        peer_reviewed: parsed.get_bool("peer-reviewed", false),
        since,
        limit: parsed.get_usize("limit", 5)?,
        auto_route,
        no_cache,
        cache_ttl_secs,
        cache_dir: parsed
            .is_explicit("cache-dir")
            .then(|| parsed.get_str("cache-dir", "").to_string()),
        no_guard: parsed.get_bool("no-guard", false),
        api_base: (!api_base.is_empty()).then(|| api_base.to_string()),
    })
}

pub async fn execute_research(args: &[String]) -> Result<String, String> {
    let parsed = parse_flags(
        args,
        &["query", "preset", "sources", "university", "since", "limit", "api-base", "cache-ttl", "cache-dir"],
        &["json", "peer-reviewed", "auto-route", "no-cache", "no-guard"],
    )?;
    if parsed.help_requested {
        return Ok(
            "Usage: dmb-net research --query \"terms\" [--preset PRESET] [--sources LIST] [--university NAME] [--peer-reviewed] [--since YEAR] [--limit N] [--auto-route] [--no-cache] [--cache-ttl SECONDS] [--cache-dir PATH] [--no-guard] [--json] [--api-base URL]\n"
                .to_string(),
        );
    }
    let req = parse_research_request(&parsed)?;
    let out = run_multi_source_research(&req).await?;
    if parsed.get_bool("json", false) {
        let mut s = serde_json::to_string_pretty(&out)
            .map_err(|e| format!("failed to encode JSON: {e}"))?;
        s.push('\n');
        Ok(s)
    } else {
        Ok(format_research_text(&out))
    }
}

pub async fn run_research(args: &[String]) -> Result<(), String> {
    let output = execute_research(args).await?;
    print!("{output}");
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn dedup_merges_retractions_and_metadata() {
        let first = ResearchHit { doi: "10.1/example".into(), title: "study".into(), retracted: true, code_urls: vec!["a".into()], ..Default::default() };
        let second = ResearchHit { doi: "10.1/example".into(), title: "study".into(), institutions: vec!["university".into()], citations: Some(10), code_urls: vec!["b".into()], ..Default::default() };
        let result = dedup_and_filter(vec![first, second], false, None);
        assert_eq!(result.len(), 1);
        assert!(result[0].retracted);
        assert_eq!(result[0].code_urls, vec!["b", "a"]);
        assert_eq!(result[0].institutions, vec!["university"]);
    }

    #[test]
    fn debug_redacts_token() {
        let ctx = FetchCtx { client: reqwest::Client::new(), query: String::new(), limit: 1, peer_reviewed: false, since: None, institution_ids: vec![], university_query: String::new(), api_base: None, gh_token: Some("secret-token".into()) };
        let debug = format!("{ctx:?}");
        assert!(debug.contains("<redacted>"));
        assert!(!debug.contains("secret-token"));
    }

    #[test]
    fn test_is_valid_pubmed_id_requires_ascii_digits() {
        assert!(is_valid_pubmed_id("390001"));
        assert!(is_valid_pubmed_id("0"));
        assert!(!is_valid_pubmed_id(""));
        assert!(!is_valid_pubmed_id("390001&retmode=xml"));
        assert!(!is_valid_pubmed_id("390001#frag"));
        assert!(!is_valid_pubmed_id("abc"));
        assert!(!is_valid_pubmed_id("٣٩٠٠٠١"));
    }

    #[test]
    fn test_encode_path_segment_rejects_dot_segments_and_percent_encodes() {
        assert!(encode_path_segment("").is_err());
        assert!(encode_path_segment(".").is_err());
        assert!(encode_path_segment("..").is_err());
        assert_eq!(encode_path_segment("requests").unwrap(), "requests");
        assert_eq!(
            encode_path_segment("zope.interface").unwrap(),
            "zope.interface"
        );
        assert_eq!(
            encode_path_segment("@types/node").unwrap(),
            "%40types%2Fnode"
        );
        assert_eq!(
            encode_path_segment("foo bar?a=1#b").unwrap(),
            "foo%20bar%3Fa%3D1%23b"
        );
        assert_eq!(encode_path_segment("../secret").unwrap(), "..%2Fsecret");
    }
}
