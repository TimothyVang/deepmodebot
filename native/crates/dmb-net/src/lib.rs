pub mod fetch_papers;
pub mod flags;
pub mod pr_overlap;
pub mod trending;
pub mod webhook;

use std::process::ExitCode;

use serde::{Deserialize, Deserializer};

pub const VERSION: &str = dmb_core::VERSION;

pub fn print_help() {
    println!(
        "dmb-net {VERSION} — concurrent async Rust network/API engine for deepmodebot\n\
Usage:\n\
  dmb-net trending [--topics rust,go,deep-learning] [--orgs cloudflare,vercel] [--limit 10] [--json] [--api-base URL]\n\
  dmb-net pr-overlap [--repo owner/name] [--json] [--api-base URL]\n\
  dmb-net fetch-papers [--ids 2106.06981,2301.05062] [--query \"reinforcement learning\"] [--limit 10] [--json] [--api-base URL]\n\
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

#[cfg(test)]
mod tests {
    use super::*;
    use std::collections::HashMap;
    use std::sync::atomic::{AtomicUsize, Ordering};
    use std::sync::Arc;
    use std::time::Duration;

    use axum::extract::{Path, Query, State};
    use axum::http::{HeaderMap, StatusCode};
    use axum::routing::get;
    use axum::{Json, Router};
    use serde_json::{json, Value};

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

        // 6. Fail-closed when secret env var is unset
        let err = webhook::run_webhook(&str_args(&[
            "--secret-env",
            "DMB_NET_DEFINITELY_UNSET_SECRET_99999",
        ]))
        .await
        .expect_err("must fail closed without secret");
        assert!(err.contains("fail-closed"));

        handle.abort();
    }

    // -------------------------------------------------------------------------
    // Ported from Go TestFetchTopicReposMockServer & TestFetchOrgReposMockServer
    // + end-to-end concurrent trending test
    // -------------------------------------------------------------------------

    #[tokio::test]
    async fn test_fetch_topic_repos_mock_server() {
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
        assert_eq!(state.seen_auth.load(Ordering::SeqCst), 3);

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
}
