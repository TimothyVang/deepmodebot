pub mod fetch_papers;
pub mod flags;
pub mod pr_overlap;
pub mod research_cache;
pub mod research_engine;
pub mod research_guard;
pub mod research_router;
pub mod research_parsers;
pub mod research_sources;
pub mod trending;
pub mod webhook;

use std::net::{IpAddr, Ipv4Addr, Ipv6Addr, SocketAddr};
use std::process::ExitCode;
use std::sync::Arc;
use std::time::Duration;
use serde::{Deserialize, Deserializer};
use url::Url;

pub const VERSION: &str = dmb_core::VERSION;

pub const ALLOWED_API_HOSTS: &[&str] = &[
    "api.github.com",
    "github.com",
    "export.arxiv.org",
    "arxiv.org",
    "api.openalex.org",
    "api.ror.org",
    "api.crossref.org",
    "api.semanticscholar.org",
    "www.ebi.ac.uk",
    "eutils.ncbi.nlm.nih.gov",
    "api2.openreview.net",
    "api.ies.ed.gov",
    "clinicaltrials.gov",
    "api.biorxiv.org",
    "zenodo.org",
    "api.archives-ouvertes.fr",
    "api.datacite.org",
    "huggingface.co",
    "datatracker.ietf.org",
    "services.nvd.nist.gov",
    "api.osv.dev",
    "www.cisa.gov",
    "registry.npmjs.org",
    "crates.io",
    "pypi.org",
    "api.deps.dev",
    "www.federalregister.gov",
    "search.worldbank.org",
    "hn.algolia.com",
    "api.stackexchange.com",
    "en.wikipedia.org",
    "www.wikidata.org",
];
pub fn print_help() {
    println!(
        "dmb-net {VERSION} — concurrent async Rust network/API engine for deepmodebot\n\
Usage:\n\
  dmb-net research --query \"terms\" [--preset academic|university|biomed|cs-ai|econ-edu|security|standards|packages|practitioner|gov-policy|datasets|all-academic] [--sources s1,s2] [--university \"MIT,Stanford\"] [--peer-reviewed] [--since 2024] [--limit 5] [--json]\n\
  dmb-net sources [--domain DOMAIN] [--query \"terms\"] [--university-only] [--live-only] [--peer-reviewed-only] [--json]\n\
  dmb-net route --query \"terms\" [--json]\n\
  dmb-net guard [--path PATH | --text TEXT] [--strict] [--json]\n\
  dmb-net cache-stats [--cache-dir PATH] [--prune] [--clear] [--json]\n\
  dmb-net trending [--topics rust,go,deep-learning] [--orgs cloudflare,vercel] [--limit 10] [--json] [--api-base URL]\n\
  dmb-net pr-overlap [--repo owner/name] [--json] [--api-base URL]\n\
  dmb-net fetch-papers [--ids 2106.06981,2301.05062] [--query \"reinforcement learning\"] [--sources ...] [--university ...] [--peer-reviewed] [--since 2024] [--limit 10] [--json] [--api-base URL]\n\
  dmb-net webhook [--addr 127.0.0.1:8787] [--secret-env DMB_WEBHOOK_SECRET]"
    );
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let rt = match tokio::runtime::Builder::new_multi_thread()
        .worker_threads(2)
        .enable_all()
        .build()
    {
        Ok(rt) => rt,
        Err(err) => {
            eprintln!("dmb-net: failed to initialize tokio runtime: {err}");
            return ExitCode::FAILURE;
        }
    };
    rt.block_on(run_cli_async(args))
}

pub async fn run_cli_async(args: &[String]) -> ExitCode {
    let Some(sub) = args.first().map(String::as_str) else {
        print_help();
        return ExitCode::SUCCESS;
    };
    let rest = &args[1..];
    let result = match sub {
        "-h" | "--help" | "help" => {
            print_help();
            return ExitCode::SUCCESS;
        }
        "-V" | "--version" => {
            println!("dmb-net {VERSION}");
            return ExitCode::SUCCESS;
        }
        "research" => research_engine::run_research(rest).await,
        "route" => research_router::run_route(rest),
        "guard" => research_guard::run_guard(rest),
        "cache-stats" => research_cache::run_cache_stats(rest),
        "sources" => research_sources::run_sources(rest).await,
        "trending" => trending::run_trending(rest).await,
        "pr-overlap" => pr_overlap::run_pr_overlap(rest).await,
        "fetch-papers" => fetch_papers::run_fetch_papers(rest).await,
        "webhook" => webhook::run_webhook(rest).await,
        _ => {
            eprintln!("dmb-net: unknown subcommand {sub:?}");
            print_help();
            return ExitCode::from(2);
        }
    };

    if let Err(err) = result {
        eprintln!("dmb-net {sub}: {err}");
        return ExitCode::FAILURE;
    }
    ExitCode::SUCCESS
}

pub fn split_csv(s: &str) -> Vec<String> {
    s.split(',')
        .map(str::trim)
        .filter(|part| !part.is_empty())
        .map(str::to_string)
        .collect()
}

pub fn collapse_spaces(s: &str) -> String {
    s.split_whitespace().collect::<Vec<_>>().join(" ")
}

pub fn truncate_chars(s: &str, max_chars: usize) -> String {
    let mut chars = s.chars();
    let prefix: String = chars.by_ref().take(max_chars).collect();
    if chars.next().is_some() {
        format!("{prefix}...")
    } else {
        prefix
    }
}

pub(crate) fn null_to_default<'de, D, T>(deserializer: D) -> Result<T, D::Error>
where
    D: Deserializer<'de>,
    T: Default + Deserialize<'de>,
{
    Ok(Option::<T>::deserialize(deserializer)?.unwrap_or_default())
}

pub(crate) async fn read_bounded_body(
    mut resp: reqwest::Response,
    max_bytes: usize,
) -> Result<Vec<u8>, String> {
    let mut buf = Vec::new();
    while let Some(chunk) = resp
        .chunk()
        .await
        .map_err(|e| format!("failed reading response body: {e}"))?
    {
        let remaining = max_bytes.saturating_sub(buf.len());
        if remaining == 0 {
            break;
        }
        let take = chunk.len().min(remaining);
        buf.extend_from_slice(&chunk[..take]);
        if buf.len() >= max_bytes {
            break;
        }
    }
    Ok(buf)
}

pub fn allow_local_api_base_env() -> bool {
    std::env::var("DMB_ALLOW_LOCAL_API_BASE")
        .ok()
        .map(|v| {
            let t = v.trim();
            t == "1" || t.eq_ignore_ascii_case("true")
        })
        .unwrap_or(false)
}

pub fn is_loopback_host(host: &str) -> bool {
    let h = host
        .trim()
        .trim_matches(|c| c == '[' || c == ']')
        .to_ascii_lowercase();
    if h.is_empty() {
        return false;
    }
    if h == "localhost" {
        return true;
    }
    h.parse::<IpAddr>()
        .map(|ip| ip.is_loopback())
        .unwrap_or(false)
}

fn is_allowed_ipv4(v4: Ipv4Addr, allow_local: bool) -> bool {
    if v4.is_loopback() {
        return allow_local;
    }
    let o = v4.octets();
    let is_cgnat = o[0] == 100 && (o[1] & 0b1100_0000) == 64;
    let is_this_network = o[0] == 0;
    let is_ietf_protocol = o[0] == 192 && o[1] == 0 && o[2] == 0;
    let is_benchmarking = o[0] == 198 && (o[1] == 18 || o[1] == 19);
    let is_reserved = o[0] >= 240;
    !(v4.is_unspecified()
        || v4.is_private()
        || v4.is_link_local()
        || v4.is_broadcast()
        || v4.is_multicast()
        || v4.is_documentation()
        || is_cgnat
        || is_this_network
        || is_ietf_protocol
        || is_benchmarking
        || is_reserved)
}

fn is_allowed_ipv6(v6: Ipv6Addr, allow_local: bool) -> bool {
    if v6.is_loopback() {
        return allow_local;
    }
    if v6.is_unspecified() || v6.is_multicast() {
        return false;
    }
    let s = v6.segments();
    let is_unique_local = (s[0] & 0xfe00) == 0xfc00;
    let is_link_local = (s[0] & 0xffc0) == 0xfe80;
    let is_site_local = (s[0] & 0xffc0) == 0xfec0;
    let is_ipv4_mapped = s[0..5] == [0, 0, 0, 0, 0] && s[5] == 0xffff;
    let is_ipv4_compat = s[0..6] == [0, 0, 0, 0, 0, 0];
    let is_ipv4_translated = s[0..4] == [0, 0, 0, 0] && s[4] == 0xffff && s[5] == 0;
    let is_nat64 = s[0] == 0x0064
        && s[1] == 0xff9b
        && ((s[2] == 0 && s[3] == 0 && s[4] == 0 && s[5] == 0) || s[2] == 1);
    let is_documentation = s[0] == 0x2001 && s[1] == 0x0db8;
    !(is_unique_local
        || is_link_local
        || is_site_local
        || is_ipv4_mapped
        || is_ipv4_compat
        || is_ipv4_translated
        || is_nat64
        || is_documentation)
}

pub fn is_allowed_egress_ip(ip: IpAddr, allow_local: bool) -> bool {
    match ip {
        IpAddr::V4(v4) => is_allowed_ipv4(v4, allow_local),
        IpAddr::V6(v6) => is_allowed_ipv6(v6, allow_local),
    }
}

struct SafeDnsResolver {
    allow_local: bool,
}

impl reqwest::dns::Resolve for SafeDnsResolver {
    fn resolve(&self, name: reqwest::dns::Name) -> reqwest::dns::Resolving {
        let allow_local = self.allow_local;
        let host = name
            .as_str()
            .trim_matches(|c| c == '[' || c == ']')
            .to_string();
        Box::pin(async move {
            let resolved: Vec<SocketAddr> = tokio::net::lookup_host((host.as_str(), 0))
                .await
                .map_err(|e| Box::new(e) as Box<dyn std::error::Error + Send + Sync>)?
                .filter(|addr| is_allowed_egress_ip(addr.ip(), allow_local))
                .collect();
            if resolved.is_empty() {
                let err = std::io::Error::new(
                    std::io::ErrorKind::PermissionDenied,
                    format!("DNS resolution for \"{host}\" yielded no allowed egress IP addresses"),
                );
                return Err(Box::new(err) as Box<dyn std::error::Error + Send + Sync>);
            }
            Ok(Box::new(resolved.into_iter()) as reqwest::dns::Addrs)
        })
    }
}

pub fn validate_egress_url_with_opts(raw_url: &str, allow_local: bool) -> Result<Url, String> {
    let trimmed = raw_url.trim();
    if trimmed.is_empty() {
        return Err("empty egress URL".to_string());
    }
    let parsed = Url::parse(trimmed).map_err(|e| format!("invalid egress URL \"{trimmed}\": {e}"))?;
    if !parsed.username().is_empty() || parsed.password().is_some() {
        return Err("egress URL must not contain embedded credentials".to_string());
    }
    let Some(raw_host) = parsed.host_str() else {
        return Err(format!("egress URL \"{trimmed}\" missing host"));
    };
    let host = raw_host
        .trim_matches(|c| c == '[' || c == ']')
        .to_ascii_lowercase();
    if host.is_empty() {
        return Err(format!("egress URL \"{trimmed}\" has empty host"));
    }

    if allow_local && is_loopback_host(&host) {
        if parsed.scheme() != "http" && parsed.scheme() != "https" {
            return Err(format!(
                "local egress URL must use http:// or https:// (got \"{}\")",
                parsed.scheme()
            ));
        }
        return Ok(parsed);
    }

    if parsed.scheme() != "https" {
        return Err(format!(
            "egress URL must use https:// (got \"{}\")",
            parsed.scheme()
        ));
    }
    if !ALLOWED_API_HOSTS.iter().any(|allowed| *allowed == host) {
        return Err(format!(
            "egress host \"{host}\" is not in the allowlist (set DMB_ALLOW_LOCAL_API_BASE=1 for loopback local tests)"
        ));
    }
    if let Some(port) = parsed.port() {
        if port != 443 {
            return Err(format!("egress URL must use standard HTTPS port 443 (got {port})"));
        }
    }
    Ok(parsed)
}

pub fn validate_egress_url(raw_url: &str) -> Result<Url, String> {
    validate_egress_url_with_opts(raw_url, allow_local_api_base_env())
}

pub fn is_github_api_url(url: &Url) -> bool {
    if url.scheme() != "https" {
        return false;
    }
    let Some(raw_host) = url.host_str() else {
        return false;
    };
    let host = raw_host
        .trim_matches(|c| c == '[' || c == ']')
        .to_ascii_lowercase();
    host == "api.github.com" || host == "github.com"
}

/// Only permits sending a GitHub token to allowlisted HTTPS GitHub API hosts.
pub fn github_token_for_url<'a>(url: &Url, token: Option<&'a str>) -> Option<&'a str> {
    if !is_github_api_url(url) {
        return None;
    }
    token.filter(|t| !t.is_empty())
}

pub fn build_http_client(timeout: Duration) -> Result<reqwest::Client, String> {
    let allow_local = allow_local_api_base_env();
    let redirect_policy = reqwest::redirect::Policy::custom(move |attempt| {
        if attempt.previous().len() >= 5 {
            return attempt.error("too many redirects");
        }
        let next_url = attempt.url().clone();
        if let Err(reason) = validate_egress_url_with_opts(next_url.as_str(), allow_local) {
            return attempt.error(format!("blocked redirect target: {reason}"));
        }
        if let Some(prev) = attempt.previous().last().cloned() {
            let same_scheme = prev.scheme().eq_ignore_ascii_case(next_url.scheme());
            let same_host = prev.host_str().map(|h| h.to_ascii_lowercase())
                == next_url.host_str().map(|h| h.to_ascii_lowercase());
            let same_port = prev.port_or_known_default() == next_url.port_or_known_default();
            if !(same_scheme && same_host && same_port) {
                let msg = format!(
                    "blocked cross-origin redirect from {} to {}",
                    prev.origin().ascii_serialization(),
                    next_url.origin().ascii_serialization()
                );
                return attempt.error(msg);
            }
        }
        attempt.follow()
    });

    reqwest::Client::builder()
        .no_proxy()
        .dns_resolver(Arc::new(SafeDnsResolver { allow_local }))
        .connect_timeout(Duration::from_secs(10))
        .timeout(timeout)
        .min_tls_version(reqwest::tls::Version::TLS_1_2)
        .redirect(redirect_policy)
        .build()
        .map_err(|e| format!("failed to construct HTTP client: {e}"))
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::collections::HashMap;
    use std::sync::atomic::{AtomicUsize, Ordering};
    use std::sync::OnceLock;
    use std::time::Duration;

    use axum::extract::{Path, Query, State};
    use axum::http::{HeaderMap, StatusCode};
    use axum::response::Redirect;
    use axum::routing::get;
    use axum::{Json, Router};
    use serde_json::{json, Value};

    fn env_lock() -> &'static tokio::sync::Mutex<()> {
        static ENV_LOCK: OnceLock<tokio::sync::Mutex<()>> = OnceLock::new();
        ENV_LOCK.get_or_init(|| tokio::sync::Mutex::new(()))
    }

    struct LocalApiBaseGuard {
        _lock: tokio::sync::MutexGuard<'static, ()>,
        prev: Option<String>,
    }

    impl LocalApiBaseGuard {
        async fn enable() -> Self {
            let lock = env_lock().lock().await;
            let prev = std::env::var("DMB_ALLOW_LOCAL_API_BASE").ok();
            std::env::set_var("DMB_ALLOW_LOCAL_API_BASE", "1");
            Self { _lock: lock, prev }
        }

        async fn disable() -> Self {
            let lock = env_lock().lock().await;
            let prev = std::env::var("DMB_ALLOW_LOCAL_API_BASE").ok();
            std::env::remove_var("DMB_ALLOW_LOCAL_API_BASE");
            Self { _lock: lock, prev }
        }
    }

    impl Drop for LocalApiBaseGuard {
        fn drop(&mut self) {
            match &self.prev {
                Some(v) => std::env::set_var("DMB_ALLOW_LOCAL_API_BASE", v),
                None => std::env::remove_var("DMB_ALLOW_LOCAL_API_BASE"),
            }
        }
    }

    async fn spawn_mock_server(app: Router) -> (String, tokio::task::JoinHandle<()>) {
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0")
            .await
            .expect("bind ephemeral port");
        let addr = listener.local_addr().expect("local addr");
        let handle = tokio::spawn(async move {
            let _ = axum::serve(listener, app).await;
        });
        (format!("http://{addr}"), handle)
    }

    fn test_client() -> reqwest::Client {
        reqwest::Client::builder()
            .no_proxy()
            .timeout(Duration::from_secs(10))
            .build()
            .expect("build test client")
    }

    fn str_args(items: &[&str]) -> Vec<String> {
        items.iter().map(|s| (*s).to_string()).collect()
    }

    // -------------------------------------------------------------------------
    // Ported from Go TestComputeOverlaps + severity matrix tests
    // -------------------------------------------------------------------------

    #[test]
    fn test_compute_overlaps_matches_go_oracle() {
        let prs = vec![
            pr_overlap::PrFiles {
                number: 10,
                title: "A".into(),
                author: "alice".into(),
                files: vec!["src/a.rs".into(), "src/b.rs".into()],
            },
            pr_overlap::PrFiles {
                number: 12,
                title: "B".into(),
                author: "bob".into(),
                files: vec!["src/b.rs".into(), "src/c.rs".into()],
            },
            pr_overlap::PrFiles {
                number: 15,
                title: "C".into(),
                author: "carol".into(),
                files: vec!["docs/readme.md".into()],
            },
        ];
        let ov = pr_overlap::compute_overlaps(&prs);
        assert_eq!(ov.len(), 1);
        assert_eq!(ov[0].pr_a, 10);
        assert_eq!(ov[0].pr_b, 12);
        assert_eq!(ov[0].files, vec!["src/b.rs"]);
        assert_eq!(ov[0].severity, "low");

        let matrix = pr_overlap::build_severity_matrix(&ov);
        assert_eq!(matrix.low, 1);
        assert_eq!(matrix.medium, 0);
        assert_eq!(matrix.high, 0);
    }

    #[test]
    fn test_pr_overlap_severity_classification() {
        assert_eq!(pr_overlap::classify_severity(&["src/a.rs".into()]), "low");
        assert_eq!(
            pr_overlap::classify_severity(&["src/a.rs".into(), "src/b.rs".into()]),
            "medium"
        );
        assert_eq!(
            pr_overlap::classify_severity(&["Cargo.toml".into()]),
            "medium"
        );
        assert_eq!(
            pr_overlap::classify_severity(&["Cargo.toml".into(), "src/lib.rs".into()]),
            "high"
        );
        assert_eq!(
            pr_overlap::classify_severity(&[
                "a.rs".into(),
                "b.rs".into(),
                "c.rs".into(),
                "d.rs".into(),
                "e.rs".into(),
            ]),
            "high"
        );
    }

    #[tokio::test]
    async fn test_pr_overlap_mock_server() {
        let _local = LocalApiBaseGuard::enable().await;
        let app = Router::new()
            .route(
                "/repos/acme/demo/pulls",
                get(|headers: HeaderMap| async move {
                    let auth = headers
                        .get("authorization")
                        .and_then(|v| v.to_str().ok())
                        .unwrap_or("");
                    if auth == "Bearer bad-token" {
                        return (StatusCode::UNAUTHORIZED, Json(json!({"message": "bad"})));
                    }
                    (
                        StatusCode::OK,
                        Json(json!([
                            {"number": 20, "title": "Second", "user": {"login": "bob"}},
                            {"number": 10, "title": "First", "user": {"login": "alice"}},
                            {"number": 30, "title": "Docs", "user": null}
                        ])),
                    )
                }),
            )
            .route(
                "/repos/acme/demo/pulls/:num/files",
                get(|Path(num): Path<u64>| async move {
                    let files = match num {
                        10 => json!([
                            {"filename": "Cargo.toml"},
                            {"filename": "src/lib.rs"},
                            {"filename": "src/a.rs"}
                        ]),
                        20 => json!([
                            {"filename": "Cargo.toml"},
                            {"filename": "src/lib.rs"},
                            {"filename": "src/b.rs"}
                        ]),
                        30 => json!([{"filename": "README.md"}]),
                        _ => json!([]),
                    };
                    (StatusCode::OK, Json(files))
                }),
            );

        let (base_url, handle) = spawn_mock_server(app).await;

        let out_json = pr_overlap::execute_pr_overlap(&str_args(&[
            "--repo",
            "acme/demo",
            "--api-base",
            &base_url,
            "--json",
        ]))
        .await
        .expect("execute pr-overlap json");

        let parsed: pr_overlap::PrOverlapOutput =
            serde_json::from_str(&out_json).expect("decode pr-overlap json");
        assert_eq!(parsed.engine, "rust-tokio");
        assert_eq!(parsed.open_prs, 3);
        assert_eq!(parsed.overlaps.len(), 1);
        assert_eq!(parsed.overlaps[0].pr_a, 10);
        assert_eq!(parsed.overlaps[0].pr_b, 20);
        assert_eq!(parsed.overlaps[0].files, vec!["Cargo.toml", "src/lib.rs"]);
        assert_eq!(parsed.overlaps[0].severity, "high");
        assert_eq!(parsed.severity_matrix.high, 1);

        let out_text = pr_overlap::execute_pr_overlap(&str_args(&[
            "--repo",
            "acme/demo",
            "--api-base",
            &base_url,
        ]))
        .await
        .expect("execute pr-overlap text");
        assert!(out_text.contains("3 open PR(s), 1 overlap pair(s)"));
        assert!(out_text.contains("PR #10 <-> PR #20 [high]: Cargo.toml, src/lib.rs"));

        handle.abort();
    }

    // -------------------------------------------------------------------------
    // Ported from Go TestParseArxivXML + mock server fetch-papers tests
    // -------------------------------------------------------------------------

    #[test]
    fn test_parse_arxiv_xml_matches_go_oracle() {
        let sample = r#"<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>http://arxiv.org/abs/2301.05062v2</id>
    <published>2023-01-12T18:00:00Z</published>
    <title>Tracr: Compiled Transformers</title>
    <summary>Compiles RASP programs into weights. Code: https://github.com/google-deepmind/tracr.</summary>
    <category term="cs.LG"/>
    <author><name>David Lindner</name></author>
  </entry>
</feed>"#;
        let papers = fetch_papers::parse_arxiv_xml(sample).expect("parse arxiv xml");
        assert_eq!(papers.len(), 1);
        assert_eq!(papers[0].id, "2301.05062");
        assert_eq!(papers[0].date, "2023-01-12");
        assert_eq!(papers[0].published, "2023-01-12T18:00:00Z");
        assert_eq!(papers[0].title, "Tracr: Compiled Transformers");
        assert_eq!(papers[0].authors, vec!["David Lindner"]);
        assert_eq!(
            papers[0].code_urls,
            vec!["https://github.com/google-deepmind/tracr"]
        );
        assert_eq!(papers[0].categories, vec!["cs.LG"]);
        assert_eq!(papers[0].pdf_url, "https://arxiv.org/pdf/2301.05062.pdf");
    }

    #[test]
    fn test_parse_arxiv_xml_entities_pdf_link_and_comment() {
        let sample = r#"<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xmlns:arxiv="http://arxiv.org/schemas/atom">
  <title>ArXiv Query</title>
  <entry>
    <id>http://arxiv.org/abs/2106.06981v1</id>
    <published>2021-06-13T12:00:00Z</published>
    <title>RASP &amp; Transformers:
      A &lt;Clean&gt; Study</title>
    <summary><![CDATA[Uses https://github.com/tech-srl/RASP.git for experiments.]]></summary>
    <arxiv:comment>Code at (https://github.com/example-org/extra-repo/tree/main).</arxiv:comment>
    <link href="http://arxiv.org/abs/2106.06981v1" rel="alternate" type="text/html"/>
    <link title="pdf" href="http://arxiv.org/pdf/2106.06981v1" rel="related" type="application/pdf"/>
    <category term="cs.CL"/>
    <category term="cs.LG"/>
    <author><name>Gail Weiss</name></author>
    <author><name>Yoav Goldberg</name></author>
    <author><name>Eran Yahav</name></author>
    <author><name>Fourth Author Capped</name></author>
  </entry>
</feed>"#;
        let papers = fetch_papers::parse_arxiv_xml(sample).expect("parse rich arxiv xml");
        assert_eq!(papers.len(), 1);
        assert_eq!(papers[0].id, "2106.06981");
        assert_eq!(papers[0].title, "RASP & Transformers: A <Clean> Study");
        assert_eq!(papers[0].pdf_url, "http://arxiv.org/pdf/2106.06981v1");
        assert_eq!(
            papers[0].authors,
            vec!["Gail Weiss", "Yoav Goldberg", "Eran Yahav"]
        );
        assert_eq!(
            papers[0].code_urls,
            vec![
                "https://github.com/tech-srl/RASP",
                "https://github.com/example-org/extra-repo"
            ]
        );
        assert_eq!(papers[0].categories, vec!["cs.CL", "cs.LG"]);

        assert!(fetch_papers::parse_arxiv_xml("<html>not a feed</html>").is_err());
        assert!(fetch_papers::parse_arxiv_xml("<feed><entry><id>unclosed").is_err());
    }

    #[tokio::test]
    async fn test_fetch_papers_mock_server_concurrent() {
        let _local = LocalApiBaseGuard::enable().await;
        let req_count = Arc::new(AtomicUsize::new(0));
        let counter = Arc::clone(&req_count);
        let app = Router::new().route(
            "/api/query",
            get(
                move |Query(params): Query<HashMap<String, String>>| {
                    let counter = Arc::clone(&counter);
                    async move {
                        counter.fetch_add(1, Ordering::SeqCst);
                        let xml = if params.contains_key("id_list") {
                            r#"<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>http://arxiv.org/abs/2301.05062v2</id>
    <published>2023-01-12T18:00:00Z</published>
    <title>Tracr: Compiled Transformers</title>
    <summary>Code: https://github.com/google-deepmind/tracr.</summary>
    <link title="pdf" href="https://arxiv.org/pdf/2301.05062v2" type="application/pdf"/>
    <category term="cs.LG"/>
    <author><name>David Lindner</name></author>
  </entry>
</feed>"#
                        } else {
                            r#"<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>http://arxiv.org/abs/2301.05062v2</id>
    <published>2023-01-12T18:00:00Z</published>
    <title>Tracr: Compiled Transformers</title>
    <summary>Duplicate across query and id_list</summary>
    <category term="cs.LG"/>
    <author><name>David Lindner</name></author>
  </entry>
  <entry>
    <id>http://arxiv.org/abs/2106.06981v1</id>
    <published>2021-06-13T00:00:00Z</published>
    <title>Thinking Like Transformers</title>
    <summary>RASP language overview</summary>
    <category term="cs.CL"/>
    <author><name>Gail Weiss</name></author>
  </entry>
</feed>"#
                        };
                        (StatusCode::OK, [("content-type", "application/atom+xml")], xml)
                    }
                },
            ),
        );

        let (base_url, handle) = spawn_mock_server(app).await;
        let endpoint = format!("{base_url}/api/query");

        let out_json = fetch_papers::execute_fetch_papers(&str_args(&[
            "--ids",
            "2301.05062",
            "--query",
            "transformers",
            "--limit",
            "5",
            "--api-base",
            &endpoint,
            "--json",
        ]))
        .await
        .expect("execute fetch-papers");

        let parsed: fetch_papers::FetchPapersOutput =
            serde_json::from_str(&out_json).expect("decode fetch-papers json");
        assert_eq!(parsed.engine, "rust-tokio");
        assert_eq!(parsed.count, 2);
        assert_eq!(parsed.papers[0].id, "2301.05062");
        assert_eq!(parsed.papers[0].pdf_url, "https://arxiv.org/pdf/2301.05062v2");
        assert_eq!(parsed.papers[1].id, "2106.06981");
        assert_eq!(req_count.load(Ordering::SeqCst), 2);

        // Missing both --ids and --query fails cleanly
        assert!(fetch_papers::execute_fetch_papers(&[]).await.is_err());

        handle.abort();
    }

    // -------------------------------------------------------------------------
    // Ported from Go TestWebhookHMACVerification + /health, missing sig, 405, 413
    // -------------------------------------------------------------------------

    #[tokio::test]
    async fn test_webhook_hmac_verification_and_endpoints() {
        let secret = "test-webhook-secret";
        let body = br#"{"action":"opened"}"#;
        let valid_sig = format!(
            "sha256={}",
            dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), body)
        );

        let (tx, mut rx) = tokio::sync::mpsc::unbounded_channel::<webhook::WebhookEvent>();
        let cb: webhook::EventCallback = Arc::new(move |ev, _raw| {
            let _ = tx.send(ev);
        });

        let (base_url, handle) = spawn_mock_server(webhook::webhook_router(secret, Some(cb))).await;
        let client = test_client();

        // 0. Health endpoints (/health and /healthz)
        for path in ["/health", "/healthz"] {
            let resp = client
                .get(format!("{base_url}{path}"))
                .send()
                .await
                .expect("health request");
            assert_eq!(resp.status(), reqwest::StatusCode::OK);
            let v: Value = resp.json().await.expect("health json");
            assert_eq!(v["ok"], Value::Bool(true));
            assert_eq!(v["engine"], Value::String("rust-tokio".into()));
        }

        // 1. Missing signature rejected (fail-closed)
        let resp_missing = client
            .post(format!("{base_url}/webhook"))
            .body(body.as_slice())
            .send()
            .await
            .expect("missing sig request");
        assert_eq!(resp_missing.status(), reqwest::StatusCode::UNAUTHORIZED);

        // 2. Invalid signature rejected (fail-closed)
        let resp_bad = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", "sha256=deadbeef")
            .body(body.as_slice())
            .send()
            .await
            .expect("bad sig request");
        assert_eq!(resp_bad.status(), reqwest::StatusCode::UNAUTHORIZED);

        // 3. Wrong method rejected (405)
        let resp_get = client
            .get(format!("{base_url}/webhook"))
            .send()
            .await
            .expect("get webhook request");
        assert_eq!(resp_get.status(), reqwest::StatusCode::METHOD_NOT_ALLOWED);

        // 4. Oversized payload (> 1 MiB) rejected (413)
        let oversized = vec![b'a'; webhook::MAX_WEBHOOK_PAYLOAD + 1];
        let resp_big = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &valid_sig)
            .body(oversized)
            .send()
            .await
            .expect("oversized request");
        assert_eq!(
            resp_big.status(),
            reqwest::StatusCode::PAYLOAD_TOO_LARGE
        );

        // 5. Valid signature accepted & dispatched concurrently
        let resp_ok = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &valid_sig)
            .header("X-GitHub-Event", "pull_request")
            .header("X-GitHub-Delivery", "delivery-123")
            .body(body.as_slice())
            .send()
            .await
            .expect("valid sig request");
        assert_eq!(resp_ok.status(), reqwest::StatusCode::ACCEPTED);
        let ok_json: Value = resp_ok.json().await.expect("accepted json");
        assert_eq!(ok_json["accepted"], Value::Bool(true));

        let received = tokio::time::timeout(Duration::from_secs(3), rx.recv())
            .await
            .expect("event callback timeout")
            .expect("event received");
        assert_eq!(received.event, "pull_request");
        assert_eq!(received.delivery, "delivery-123");
        assert_eq!(received.bytes, body.len());
        assert_eq!(
            received.payload.as_ref().and_then(|p| p.get("action")),
            Some(&Value::String("opened".into()))
        );

        // 6. Fail-closed when secret env var is unset or whitespace-only
        let err = webhook::run_webhook(&str_args(&[
            "--secret-env",
            "DMB_NET_DEFINITELY_UNSET_SECRET_99999",
        ]))
        .await
        .expect_err("must fail closed without secret");
        assert!(err.contains("fail-closed"));

        let ws_env = "DMB_NET_TEST_WHITESPACE_SECRET_99999";
        std::env::set_var(ws_env, "   \t  ");
        let err_ws = webhook::run_webhook(&str_args(&["--secret-env", ws_env]))
            .await
            .expect_err("must fail closed on whitespace-only secret");
        std::env::remove_var(ws_env);
        assert!(err_ws.contains("fail-closed"));
        handle.abort();
    }

    // -------------------------------------------------------------------------
    // Ported from Go TestFetchTopicReposMockServer & TestFetchOrgReposMockServer
    // + end-to-end concurrent trending test
    // -------------------------------------------------------------------------

    #[tokio::test]
    async fn test_fetch_topic_repos_mock_server() {
        let _local = LocalApiBaseGuard::enable().await;
        let app = Router::new().route(
            "/search/repositories",
            get(|| async {
                Json(json!({
                    "items": [{
                        "full_name": "a/b",
                        "stargazers_count": 500,
                        "language": "Rust",
                        "description": "fast"
                    }]
                }))
            }),
        );
        let (base_url, handle) = spawn_mock_server(app).await;
        let client = test_client();

        let items = trending::fetch_topic_repos_with_token(&client, &base_url, "rust", 5, None)
            .await
            .expect("fetch topic repos");
        assert_eq!(items.len(), 1);
        assert_eq!(items[0].full_name, "a/b");
        assert_eq!(items[0].stargazers_count, 500);
        assert_eq!(items[0].topic, "rust");

        handle.abort();
    }

    #[tokio::test]
    async fn test_fetch_org_repos_mock_server() {
        let _local = LocalApiBaseGuard::enable().await;
        let app = Router::new().route(
            "/search/repositories",
            get(|| async {
                Json(json!({
                    "items": [{
                        "full_name": "cloudflare/capnweb",
                        "stargazers_count": 3200,
                        "language": "TypeScript",
                        "description": "RPC"
                    }]
                }))
            }),
        );
        let (base_url, handle) = spawn_mock_server(app).await;
        let client = test_client();

        let items = trending::fetch_org_repos_with_token(
            &client,
            &base_url,
            "https://github.com/orgs/cloudflare/repositories",
            5,
            None,
        )
        .await
        .expect("fetch org repos");
        assert_eq!(items.len(), 1);
        assert_eq!(items[0].full_name, "cloudflare/capnweb");
        assert_eq!(items[0].topic, "org:cloudflare");

        handle.abort();
    }

    #[tokio::test]
    async fn test_trending_concurrent_dedup_sort_and_auth() {
        let _local = LocalApiBaseGuard::enable().await;
        #[derive(Clone)]
        struct MockState {
            seen_auth: Arc<AtomicUsize>,
        }

        let state = MockState {
            seen_auth: Arc::new(AtomicUsize::new(0)),
        };

        let app = Router::new()
            .route(
                "/search/repositories",
                get(
                    |State(st): State<MockState>,
                     headers: HeaderMap,
                     Query(params): Query<HashMap<String, String>>| async move {
                        if headers
                            .get("authorization")
                            .and_then(|v| v.to_str().ok())
                            == Some("Bearer test-gh-tok")
                        {
                            st.seen_auth.fetch_add(1, Ordering::SeqCst);
                        }
                        let q = params.get("q").cloned().unwrap_or_default();
                        if q.contains("topic:broken") {
                            return (StatusCode::FORBIDDEN, Json(json!({"message": "rate limit"})));
                        }
                        if q.contains("topic:rust") {
                            return (
                                StatusCode::OK,
                                Json(json!({
                                    "items": [
                                        {
                                            "full_name": "shared/repo",
                                            "stargazers_count": 900,
                                            "language": null,
                                            "description": null,
                                            "html_url": "https://github.com/shared/repo"
                                        },
                                        {
                                            "full_name": "rust-lang/rust",
                                            "stargazers_count": 95000,
                                            "language": "Rust",
                                            "description": "Empowering everyone"
                                        }
                                    ]
                                })),
                            );
                        }
                        if q.contains("org:cloudflare") {
                            return (
                                StatusCode::OK,
                                Json(json!({
                                    "items": [
                                        {
                                            "full_name": "shared/repo",
                                            "stargazers_count": 900,
                                            "language": "Rust",
                                            "description": "dup"
                                        },
                                        {
                                            "full_name": "cloudflare/pingora",
                                            "stargazers_count": 21000,
                                            "language": "Rust",
                                            "description": "A library for building fast network services"
                                        }
                                    ]
                                })),
                            );
                        }
                        (StatusCode::OK, Json(json!({"items": []})))
                    },
                ),
            )
            .with_state(state.clone());

        let (base_url, handle) = spawn_mock_server(app).await;
        let client = test_client();

        let out = trending::fetch_trending(
            &client,
            &base_url,
            &["rust".into(), "broken".into()],
            &["cloudflare".into()],
            5,
            Some("test-gh-tok".into()),
        )
        .await;

        assert_eq!(out.engine, "rust-tokio");
        assert_eq!(out.count, 3);
        assert_eq!(out.errors, vec!["github status 403 for topic broken"]);
        assert_eq!(out.repos[0].full_name, "rust-lang/rust");
        assert_eq!(out.repos[1].full_name, "cloudflare/pingora");
        assert_eq!(out.repos[2].full_name, "shared/repo");
        assert_eq!(
            state.seen_auth.load(Ordering::SeqCst),
            0,
            "GITHUB_TOKEN must NEVER be sent to non-GitHub hosts (even loopback)"
        );

        // Verify --orgs without explicit --topics suppresses default topics
        let json_out = trending::execute_trending(&str_args(&[
            "--orgs",
            "cloudflare",
            "--limit",
            "5",
            "--api-base",
            &base_url,
            "--json",
        ]))
        .await
        .expect("execute trending orgs-only");
        let parsed: trending::TrendingOutput =
            serde_json::from_str(&json_out).expect("parse trending json");
        assert_eq!(parsed.engine, "rust-tokio");
        assert_eq!(parsed.count, 2);
        assert!(parsed.errors.is_empty());

        handle.abort();
    }

    #[tokio::test]
    async fn test_trending_semaphore_bounds_concurrency() {
        let _local = LocalApiBaseGuard::enable().await;
        let in_flight = Arc::new(AtomicUsize::new(0));
        let peak = Arc::new(AtomicUsize::new(0));
        let in_flight_srv = Arc::clone(&in_flight);
        let peak_srv = Arc::clone(&peak);

        let app = Router::new().route(
            "/search/repositories",
            get(move |Query(params): Query<HashMap<String, String>>| {
                let in_flight = Arc::clone(&in_flight_srv);
                let peak = Arc::clone(&peak_srv);
                async move {
                    let cur = in_flight.fetch_add(1, Ordering::SeqCst) + 1;
                    peak.fetch_max(cur, Ordering::SeqCst);
                    tokio::time::sleep(Duration::from_millis(25)).await;
                    in_flight.fetch_sub(1, Ordering::SeqCst);
                    let q = params.get("q").cloned().unwrap_or_default();
                    Json(json!({
                        "items": [{
                            "full_name": format!("org/{q}"),
                            "stargazers_count": 100
                        }]
                    }))
                }
            }),
        );

        let (base_url, handle) = spawn_mock_server(app).await;
        let client = test_client();
        let topics: Vec<String> = (0..8).map(|i| format!("t{i}")).collect();

        let out = trending::fetch_trending(&client, &base_url, &topics, &[], 1, None).await;
        assert_eq!(out.count, 8);
        assert!(out.errors.is_empty());
        let max_seen = peak.load(Ordering::SeqCst);
        assert!(
            max_seen <= 4,
            "expected semaphore to cap concurrency <= 4, saw {max_seen}"
        );
        assert!(
            max_seen >= 2,
            "expected concurrent execution >= 2, saw {max_seen}"
        );

        handle.abort();
    }

    #[test]
    fn test_webhook_signature_edge_cases() {
        let secret = "edge-secret";
        let body = b"hello world";
        let valid_lower = format!(
            "sha256={}",
            dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), body)
        );
        let valid_upper = format!(
            "sha256={}",
            dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), body).to_ascii_uppercase()
        );
        assert!(webhook::verify_github_signature(secret, &valid_lower, body));
        assert!(webhook::verify_github_signature(secret, &valid_upper, body));
        assert!(!webhook::verify_github_signature("", &valid_lower, body));
        assert!(!webhook::verify_github_signature(secret, "", body));
        assert!(!webhook::verify_github_signature(secret, "sha1=deadbeef", body));
        assert!(!webhook::verify_github_signature(secret, "sha256=not-hex!", body));
        assert!(!webhook::verify_github_signature(secret, "sha256=deadbeef", body));
        assert!(!webhook::verify_github_signature(
            secret,
            &format!("{valid_lower}00"),
            body
        ));
        assert!(!webhook::verify_github_signature(secret, &valid_lower, b"tampered"));
    }

    // -------------------------------------------------------------------------
    // Top-level CLI dispatch tests
    // -------------------------------------------------------------------------

    #[test]
    fn test_run_cli_help_version_and_unknown() {
        assert_eq!(run_cli(&[]), ExitCode::SUCCESS);
        assert_eq!(run_cli(&str_args(&["-h"])), ExitCode::SUCCESS);
        assert_eq!(run_cli(&str_args(&["--help"])), ExitCode::SUCCESS);
        assert_eq!(run_cli(&str_args(&["help"])), ExitCode::SUCCESS);
        assert_eq!(run_cli(&str_args(&["-V"])), ExitCode::SUCCESS);
        assert_eq!(run_cli(&str_args(&["--version"])), ExitCode::SUCCESS);
        assert_eq!(run_cli(&str_args(&["nonexistent-sub"])), ExitCode::from(2));
        assert_eq!(run_cli(&str_args(&["fetch-papers"])), ExitCode::FAILURE);
    }

    #[test]
    fn test_egress_url_validator_ssrf_and_allowlist() {
        for host in ALLOWED_API_HOSTS {
            let u = format!("https://{host}/path");
            assert!(
                validate_egress_url_with_opts(&u, false).is_ok(),
                "expected allowlisted HTTPS host to pass: {u}"
            );
        }

        // Reject plaintext HTTP even for allowlisted hosts
        assert!(validate_egress_url_with_opts("http://api.github.com/repos", false).is_err());
        assert!(validate_egress_url_with_opts("http://export.arxiv.org/api/query", false).is_err());

        // Reject SSRF / cloud IMDS / RFC1918 / arbitrary external / non-443 / embedded creds
        for bad in [
            "https://evil.example/steal",
            "https://example.com/api",
            "http://169.254.169.254/latest/meta-data/",
            "https://169.254.169.254/latest/meta-data/",
            "http://10.0.0.5:8080/internal",
            "http://127.0.0.1:8765/mcp",
            "https://127.0.0.1:8765/mcp",
            "http://localhost:8765/mcp",
            "http://[::1]:8765/mcp",
            "https://user:pass@api.github.com/repos",
            "https://api.github.com:8443/repos",
            "file:///etc/passwd",
        ] {
            assert!(
                validate_egress_url_with_opts(bad, false).is_err(),
                "expected SSRF/untrusted URL to be rejected: {bad}"
            );
        }

        // Even with allow_local=true, non-loopback non-allowlisted hosts stay blocked
        assert!(validate_egress_url_with_opts("http://169.254.169.254/latest", true).is_err());
        assert!(validate_egress_url_with_opts("https://evil.example/", true).is_err());
        assert!(validate_egress_url_with_opts("http://10.0.0.5/", true).is_err());

        // Loopback is allowed ONLY when allow_local=true
        assert!(validate_egress_url_with_opts("http://127.0.0.1:12345", true).is_ok());
        assert!(validate_egress_url_with_opts("http://localhost:12345", true).is_ok());
        assert!(validate_egress_url_with_opts("http://[::1]:12345", true).is_ok());

        // GITHUB_TOKEN is ONLY ever attached for https://api.github.com and https://github.com
        let gh = validate_egress_url_with_opts("https://api.github.com", false).expect("gh url");
        assert_eq!(github_token_for_url(&gh, Some("ghp_123")), Some("ghp_123"));
        let arxiv = validate_egress_url_with_opts("https://export.arxiv.org", false).expect("arxiv");
        assert_eq!(github_token_for_url(&arxiv, Some("ghp_123")), None);
        let local = validate_egress_url_with_opts("http://127.0.0.1:8080", true).expect("local");
        assert_eq!(github_token_for_url(&local, Some("ghp_123")), None);
    }

    #[tokio::test]
    async fn test_ssrf_rejected_without_local_override_and_redirects_blocked() {
        // 1. Without DMB_ALLOW_LOCAL_API_BASE, loopback and external hosts fail closed
        {
            let _no_local = LocalApiBaseGuard::disable().await;
            assert!(trending::execute_trending(&str_args(&[
                "--api-base",
                "http://127.0.0.1:9999",
                "--topics",
                "rust",
            ]))
            .await
            .is_err());
            assert!(pr_overlap::execute_pr_overlap(&str_args(&[
                "--repo",
                "acme/demo",
                "--api-base",
                "http://169.254.169.254",
            ]))
            .await
            .is_err());
            assert!(fetch_papers::execute_fetch_papers(&str_args(&[
                "--ids",
                "2301.05062",
                "--api-base",
                "https://evil.example/api/query",
            ]))
            .await
            .is_err());
        }

        // 2. Cross-host / cross-port redirects are blocked by build_http_client
        let _local = LocalApiBaseGuard::enable().await;
        let target_app = Router::new().route("/secret", get(|| async { "leaked" }));
        let (target_url, target_handle) = spawn_mock_server(target_app).await;
        let target_for_redirect = format!("{target_url}/secret");

        let redir_app = Router::new()
            .route(
                "/to-other-port",
                get(move || {
                    let loc = target_for_redirect.clone();
                    async move { Redirect::temporary(&loc) }
                }),
            )
            .route(
                "/to-evil",
                get(|| async { Redirect::temporary("https://evil.example/steal") }),
            );
        let (redir_url, redir_handle) = spawn_mock_server(redir_app).await;

        let client = build_http_client(Duration::from_secs(5)).expect("build hardened client");
        assert!(
            client
                .get(format!("{redir_url}/to-other-port"))
                .send()
                .await
                .is_err(),
            "cross-port redirect must be blocked"
        );
        assert!(
            client
                .get(format!("{redir_url}/to-evil"))
                .send()
                .await
                .is_err(),
            "cross-host redirect to non-allowlisted domain must be blocked"
        );

        target_handle.abort();
        redir_handle.abort();
    }

    #[test]
    fn test_pr_overlap_repo_slug_and_xml_slash_dos_hardening() {
        assert!(pr_overlap::validate_repo_slug("acme/demo").is_ok());
        assert!(pr_overlap::validate_repo_slug("../../orgs/victim").is_err());
        assert!(pr_overlap::validate_repo_slug("acme/demo/extra").is_err());
        assert!(pr_overlap::validate_repo_slug("-R/evil").is_err());
        assert!(pr_overlap::validate_repo_slug("acme/..").is_err());

        // Regression test for Finding #13.8: stray '/' inside XML tag attributes must not hang
        assert!(fetch_papers::parse_arxiv_xml("<feed / a></feed>").is_err());
        assert!(fetch_papers::parse_arxiv_xml("<feed><link a/b/></feed>").is_err());
    }

    #[tokio::test]
    async fn test_webhook_replay_and_size_limit_enforcement() {
        let secret = "replay-secret";
        let body = br#"{"action":"synchronize"}"#;
        let sig = format!(
            "sha256={}",
            dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), body)
        );

        let (base_url, handle) = spawn_mock_server(webhook::webhook_router(secret, None)).await;
        let client = test_client();

        // First delivery accepted (202)
        let r1 = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &sig)
            .header("X-GitHub-Event", "push")
            .header("X-GitHub-Delivery", "unique-delivery-42")
            .body(body.as_slice())
            .send()
            .await
            .expect("first webhook");
        assert_eq!(r1.status(), reqwest::StatusCode::ACCEPTED);

        // Replayed delivery with same X-GitHub-Delivery rejected (409)
        let r2 = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &sig)
            .header("X-GitHub-Event", "push")
            .header("X-GitHub-Delivery", "unique-delivery-42")
            .body(body.as_slice())
            .send()
            .await
            .expect("replayed webhook");
        assert_eq!(r2.status(), reqwest::StatusCode::CONFLICT);

        // Exact limit accepted (or fails signature if unsigned — verify not 413)
        let exact_body = vec![b'x'; webhook::MAX_WEBHOOK_PAYLOAD];
        let exact_sig = format!(
            "sha256={}",
            dmb_core::crypto::hmac_sha256_hex(secret.as_bytes(), &exact_body)
        );
        let r_exact = client
            .post(format!("{base_url}/webhook"))
            .header("X-Hub-Signature-256", &exact_sig)
            .header("X-GitHub-Delivery", "exact-limit-delivery")
            .body(exact_body)
            .send()
            .await
            .expect("exact limit webhook");
        assert_eq!(r_exact.status(), reqwest::StatusCode::ACCEPTED);

        handle.abort();
    }

    #[test]
    fn test_is_allowed_egress_ip_filters_private_loopback_cgnat_mapped_and_compat() {
        let disallowed_always = [
            "0.0.0.0",
            "0.1.2.3",
            "10.0.0.1",
            "172.16.0.1",
            "192.168.1.1",
            "169.254.169.254",
            "100.64.0.1",
            "100.127.255.254",
            "224.0.0.1",
            "255.255.255.255",
            "::",
            "fc00::1",
            "fd12:3456::1",
            "fe80::1",
            "::ffff:127.0.0.1",
            "::ffff:169.254.169.254",
            "::ffff:93.184.216.34",
            "::127.0.0.1",
            "::10.0.0.1",
            "::93.184.216.34",
        ];
        for raw in disallowed_always {
            let ip: IpAddr = raw.parse().expect("valid ip");
            assert!(
                !is_allowed_egress_ip(ip, false),
                "{raw} must be blocked when allow_local=false"
            );
            assert!(
                !is_allowed_egress_ip(ip, true),
                "{raw} must be blocked even when allow_local=true"
            );
        }

        for loopback in ["127.0.0.1", "127.0.0.2", "::1"] {
            let ip: IpAddr = loopback.parse().expect("valid loopback");
            assert!(
                !is_allowed_egress_ip(ip, false),
                "{loopback} must be blocked when allow_local=false"
            );
            assert!(
                is_allowed_egress_ip(ip, true),
                "{loopback} must be allowed when allow_local=true"
            );
        }

        for public in ["93.184.216.34", "1.1.1.1", "2606:4700:4700::1111"] {
            let ip: IpAddr = public.parse().expect("valid public ip");
            assert!(is_allowed_egress_ip(ip, false), "{public} must be allowed");
            assert!(is_allowed_egress_ip(ip, true), "{public} must be allowed");
        }
    }

    #[tokio::test]
    async fn test_safe_dns_resolver_filters_loopback_unless_allow_local() {
        use reqwest::dns::Resolve;
        let blocked = SafeDnsResolver { allow_local: false }
            .resolve("localhost".parse().expect("valid dns name"))
            .await;
        assert!(
            blocked.is_err(),
            "localhost must be rejected when allow_local=false"
        );

        let allowed = SafeDnsResolver { allow_local: true }
            .resolve("localhost".parse().expect("valid dns name"))
            .await;
        assert!(
            allowed.is_ok(),
            "localhost must be allowed when allow_local=true"
        );
    }

    #[tokio::test]
    async fn test_pr_overlap_preserves_concrete_fetch_error() {
        let _local = LocalApiBaseGuard::enable().await;
        let app = Router::new()
            .route(
                "/repos/acme/demo/pulls",
                get(|| async {
                    Json(json!([{
                        "number": 42,
                        "title": "Test PR",
                        "user": { "login": "alice" }
                    }]))
                }),
            )
            .route(
                "/repos/acme/demo/pulls/42/files",
                get(|| async { (StatusCode::FORBIDDEN, "rate limit exceeded") }),
            );
        let (base_url, handle) = spawn_mock_server(app).await;
        let client = build_http_client(Duration::from_secs(5)).expect("client");
        let err = pr_overlap::fetch_prs_via_api(&client, &base_url, "acme/demo", None)
            .await
            .expect_err("must surface concrete HTTP 403 error");
        assert!(
            err.contains("PR #42 files status 403"),
            "expected concrete error with status 403, got: {err}"
        );
        handle.abort();
    }
}
