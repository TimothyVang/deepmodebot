use axum::extract::Query;
use axum::http::StatusCode;
use axum::routing::get;
use axum::{Json, Router};
use dmb_net::fetch_papers::execute_fetch_papers;
use dmb_net::research_engine::{execute_research, resolve_source_list, ResearchOutput};
use dmb_net::research_parsers::{
    parse_biorxiv, parse_cisa_kev, parse_clinicaltrials, parse_crates, parse_crossref,
    parse_datacite, parse_deps_dev, parse_eric, parse_europepmc, parse_federalregister,
    parse_github_advisories, parse_github_issues, parse_github_repos, parse_hal, parse_hf_hub,
    parse_hf_papers, parse_hn, parse_ietf, parse_npm, parse_nvd, parse_openalex,
    parse_openalex_institution_id, parse_openreview, parse_osv, parse_pubmed_esearch,
    parse_pubmed_esummary, parse_pypi, parse_ror, parse_semanticscholar, parse_stackexchange,
    parse_wikidata, parse_wikipedia, parse_worldbank, parse_zenodo,
};
use dmb_net::research_sources::{
    all_adapter_names, execute_sources, filter_sources, load_catalog, SourceFilter, SourcesOutput,
};
use serde_json::{json, Value};
use std::collections::{HashMap, HashSet};
use tokio::net::TcpListener;

#[test]
fn test_research_sources_catalog_integrity_and_filters() {
    let cat = load_catalog();
    assert!(
        cat.sources.len() >= 150,
        "expected >=150 curated sources, got {}",
        cat.sources.len()
    );
    let mut ids = HashSet::new();
    for s in &cat.sources {
        assert!(ids.insert(s.id.as_str()), "duplicate source id: {}", s.id);
        assert!(
            s.url.starts_with("https://"),
            "source {} URL must be https: {}",
            s.id,
            s.url
        );
        assert_eq!(
            s.access == "native-rust",
            s.adapter.is_some(),
            "native-rust access must match adapter presence on {}",
            s.id
        );
    }

    let adapters = all_adapter_names();
    assert_eq!(adapters.len(), 34, "expected 34 live Rust adapters");
    for (preset_name, list) in &cat.presets {
        assert!(!list.is_empty(), "preset {preset_name} must not be empty");
        for a in list {
            assert!(
                adapters.contains(&a.as_str()),
                "preset {preset_name} references unknown adapter {a}"
            );
        }
    }

    let uni = filter_sources(&SourceFilter {
        domain: "",
        query: "",
        university_only: true,
        live_only: false,
        peer_reviewed_only: false,
        limit: 0,
    });
    assert!(uni.matched >= 30, "expected >=30 university-capable sources");

    let json_out = execute_sources(&[
        "--domain".to_string(),
        "biomed-clinical".to_string(),
        "--live-only".to_string(),
        "--json".to_string(),
    ])
    .expect("execute_sources biomed");
    let decoded: SourcesOutput = serde_json::from_str(&json_out).expect("decode SourcesOutput");
    assert_eq!(decoded.matched, 4);

    assert!(resolve_source_list("university", "", true).is_ok());
    assert!(resolve_source_list("", "openalex,pubmed", false).is_ok());
    assert!(resolve_source_list("", "not-a-real-source", false).is_err());
}

#[test]
fn test_academic_and_university_parsers() {
    let oa = json!({
        "results": [{
            "id": "https://openalex.org/W1",
            "doi": "https://doi.org/10.1234/test.1",
            "title": "Ontology Agent Evaluation",
            "publication_year": 2025,
            "publication_date": "2025-05-01",
            "cited_by_count": 42,
            "is_retracted": true,
            "type": "article",
            "open_access": {"oa_url": "https://example.edu/paper.pdf"},
            "primary_location": {"source": {"display_name": "VLDB", "type": "conference", "is_core": true}},
            "authorships": [{"author": {"display_name": "Ada Lovelace"}, "institutions": [{"display_name": "MIT"}]}]
        }]
    });
    let oa_hits = parse_openalex(&oa);
    assert_eq!(oa_hits.len(), 1);
    assert_eq!(oa_hits[0].doi, "10.1234/test.1");
    assert_eq!(oa_hits[0].institutions, vec!["MIT"]);
    assert_eq!(oa_hits[0].citations, Some(42));
    assert!(oa_hits[0].retracted);
    assert_eq!(oa_hits[0].evidence_hint, "unverified");

    let inst = json!({"results": [{"id": "https://openalex.org/I63966007", "display_name": "MIT", "ror": "https://ror.org/042nb2s44"}]});
    let (id, name, ror) = parse_openalex_institution_id(&inst).expect("inst parsed");
    assert_eq!(id, "https://openalex.org/I63966007");
    assert_eq!(name, "MIT");
    assert_eq!(ror, "https://ror.org/042nb2s44");

    let ror_hits = parse_ror(
        &json!({"items": [{"id": "https://ror.org/00f54p054", "names": [{"types": ["ror_display"], "value": "Stanford University"}], "locations": [{"geonames_details": {"country_name": "United States"}}], "links": [{"type": "website", "value": "https://www.stanford.edu"}]}]}),
        5,
    );
    assert_eq!(ror_hits[0].title, "Stanford University");

    let cr_hits = parse_crossref(&json!({"message": {"items": [{"DOI": "10.1000/xyz", "title": ["Peer Paper"], "type": "journal-article", "container-title": ["Nature"], "publisher": "Springer", "is-referenced-by-count": 99, "published-print": {"date-parts": [[2025]]}, "author": [{"given": "A.", "family": "Turing"}]}]}}));
    assert_eq!(cr_hits[0].peer_reviewed, Some(true));
    assert_eq!(cr_hits[0].citations, Some(99));

    let s2_hits = parse_semanticscholar(&json!({"data": [{"paperId": "abc", "title": "S2 Study", "year": 2024, "venue": "ICML", "citationCount": 12, "url": "https://s2/abc", "externalIds": {"DOI": "10.1/s2"}, "openAccessPdf": {"url": "https://s2/abc.pdf"}, "authors": [{"name": "G. Hopper"}]}]}));
    assert_eq!(s2_hits[0].venue, "ICML");
    assert_eq!(s2_hits[0].peer_reviewed, Some(true));

    let or_hits = parse_openreview(&json!({"notes": [{"id": "f1", "forum": "f1", "content": {"title": {"value": "OR Paper"}, "venue": {"value": "ICLR 2026 Oral"}, "pdf": {"value": "/pdf/f1.pdf"}, "TLDR": {"value": "Code at https://github.com/org/repo"}}}]}));
    assert_eq!(or_hits[0].peer_reviewed, Some(true));
    assert_eq!(or_hits[0].code_urls, vec!["https://github.com/org/repo"]);

    let eric_hits = parse_eric(&json!({"response": {"docs": [{"id": "EJ1", "title": "Ed Study", "peerreviewed": "T", "publicationdateyear": 2024, "author": ["J. Dewey"]}]}}));
    assert_eq!(eric_hits[0].peer_reviewed, Some(true));

    let hal_hits = parse_hal(&json!({"response": {"docs": [{"docid": "123", "title_s": ["INRIA Paper"], "authFullName_s": ["C. Shannon"], "producedDateY_i": 2023, "uri_s": "https://hal.science/hal-00123", "doiId_s": "10.1/hal", "docType_s": "ART"}]}}));
    assert_eq!(hal_hits[0].peer_reviewed, Some(true));
}

#[test]
fn test_biomed_data_security_code_and_web_parsers() {
    let epmc = parse_europepmc(&json!({"resultList": {"result": [{"id": "1", "source": "MED", "pmid": "390001", "doi": "10.1/med", "title": "RCT Study", "authorString": "Smith J, Doe A.", "journalTitle": "Lancet", "pubYear": "2025", "citedByCount": 15, "pubType": "journal article"}]}}));
    assert_eq!(epmc[0].pmid, "390001");
    assert_eq!(epmc[0].peer_reviewed, Some(true));

    let pmids = parse_pubmed_esearch(&json!({"esearchresult": {"idlist": ["390001"]}}));
    assert_eq!(pmids, vec!["390001"]);
    let pm = parse_pubmed_esummary(
        &json!({"result": {"390001": {"title": "PubMed Study", "pubdate": "2025 Jan", "fulljournalname": "NEJM", "authors": [{"name": "Smith J"}], "articleids": [{"idtype": "doi", "value": "10.1/pm"}]}}}),
        &pmids,
    );
    assert_eq!(pm[0].id, "pmid:390001");

    let ct = parse_clinicaltrials(&json!({"studies": [{"protocolSection": {"identificationModule": {"nctId": "NCT01", "briefTitle": "AI BP Trial", "organization": {"fullName": "UCSF"}}, "statusModule": {"overallStatus": "TERMINATED", "startDateStruct": {"date": "2024-01-01"}}, "designModule": {"studyType": "INTERVENTIONAL", "enrollmentInfo": {"count": 7}}}}]}));
    assert!(ct[0].extra.contains("TERMINATED"));
    assert!(ct[0].extra.contains("enrollment=7"));

    let bio = parse_biorxiv(&json!({"collection": [{"doi": "10.1101/1", "title": "Agent Genomics", "abstract": "LLM benchmark", "category": "bioinformatics", "date": "2026-12-01", "authors": "A; B", "author_corresponding_institution": "Broad Institute"}]}), "agent genomics", 5);
    assert_eq!(bio[0].institutions, vec!["Broad Institute"]);

    assert_eq!(parse_zenodo(&json!({"hits": {"hits": [{"doi": "10.5281/zenodo.1", "links": {"self_html": "https://zenodo.org/records/1"}, "metadata": {"title": "Dataset", "publication_date": "2026-01-01", "resource_type": {"title": "Dataset"}, "description": "<p>desc</p>", "creators": [{"name": "A", "affiliation": "CERN"}]}}]}}))[0].institutions, vec!["CERN"]);
    assert_eq!(parse_datacite(&json!({"data": [{"attributes": {"doi": "10.5/dc", "titles": [{"title": "DC Data"}], "publisher": "Dryad", "publicationYear": 2025, "types": {"resourceTypeGeneral": "Dataset"}, "citationCount": 3}}]}))[0].citations, Some(3));
    assert_eq!(parse_hf_papers(&json!([{"paper": {"id": "2612.00001", "title": "Agent Paper", "publishedAt": "2026-12-01T00:00:00Z", "upvotes": 50}, "summary": "agent summary"}]), "agent", 5).len(), 1);
    assert_eq!(parse_hf_hub(&json!([{"id": "org/model", "downloads": 100, "likes": 5, "pipeline_tag": "text-generation"}]), "hf-models")[0].id, "org/model");
    assert_eq!(parse_ietf(&json!({"objects": [{"name": "rfc9110", "rfc": "9110", "title": "HTTP Semantics", "time": "2022-06-01T00:00:00Z", "abstract": "HTTP"}]}) )[0].id, "rfc:9110");
    assert_eq!(parse_nvd(&json!({"vulnerabilities": [{"cve": {"id": "CVE-2026-0001", "published": "2026-01-01", "vulnStatus": "Analyzed", "descriptions": [{"lang": "en", "value": "Buffer overflow"}]}}]}))[0].id, "cve:CVE-2026-0001");
    assert_eq!(parse_osv(&json!({"vulns": [{"id": "GHSA-1", "summary": "XSS", "published": "2026-01-01"}]}), 5)[0].id, "GHSA-1");
    assert_eq!(parse_cisa_kev(&json!({"vulnerabilities": [{"cveID": "CVE-2025-9999", "vendorProject": "Acme", "product": "Proxy", "vulnerabilityName": "RCE", "shortDescription": "Remote exec", "dateAdded": "2025-11-01", "knownRansomwareCampaignUse": "Known"}]}), "acme proxy", 5).len(), 1);
    assert_eq!(parse_github_advisories(&json!([{"ghsa_id": "GHSA-aaaa", "cve_id": "CVE-2026-1", "severity": "high", "summary": "SHACL bypass", "description": "bypass", "published_at": "2026-01-01", "html_url": "https://github.com/advisories/GHSA-aaaa"}]), "shacl", 5).len(), 1);
    assert_eq!(parse_github_repos(&json!({"items": [{"full_name": "org/shacl", "html_url": "https://github.com/org/shacl", "stargazers_count": 500, "pushed_at": "2026-12-01", "license": {"spdx_id": "MIT"}, "description": "validator"}]}) )[0].citations, Some(500));
    assert_eq!(parse_github_issues(&json!({"items": [{"number": 42, "title": "Crash on Windows", "html_url": "https://github.com/org/repo/issues/42", "state": "open", "comments": 8, "created_at": "2026-11-01", "body": "repro"}]}) )[0].title, "Crash on Windows");
    assert_eq!(parse_npm(&json!({"objects": [{"package": {"name": "shacl", "version": "1.0.0", "description": "v", "date": "2026-01-01", "links": {"npm": "https://npmjs.com/shacl"}}}]}))[0].id, "npm:shacl@1.0.0");
    assert_eq!(parse_crates(&json!({"crates": [{"name": "oxigraph", "newest_version": "0.5.0", "downloads": 999, "description": "rdf"}]}) )[0].id, "crates:oxigraph@0.5.0");
    assert_eq!(parse_pypi(&json!({"info": {"name": "rdflib", "version": "7.1.0", "summary": "RDF", "license": "BSD"}, "vulnerabilities": []}))[0].id, "pypi:rdflib@7.1.0");
    assert_eq!(parse_deps_dev(&json!({"packageKey": {"system": "NPM", "name": "lodash"}, "versions": [{"versionKey": {"version": "4.17.21"}, "isDefault": true}]}))[0].id, "deps:NPM:lodash@4.17.21");
    assert_eq!(parse_federalregister(&json!({"results": [{"document_number": "2026-1", "title": "AI Rule", "type": "Rule", "publication_date": "2026-06-01", "html_url": "https://federalregister.gov/d/2026-1"}]}) )[0].id, "fr:2026-1");
    assert_eq!(parse_worldbank(&json!({"documents": {"D1": {"id": "1", "display_title": "AI Economy", "docdt": "2025-01-01", "docty": "Report", "url": "https://wb/1"}}}) )[0].id, "wb:1");
    assert_eq!(parse_hn(&json!({"hits": [{"objectID": "123", "title": "Postmortem", "url": "https://blog/p", "author": "alice", "points": 200, "num_comments": 50, "created_at": "2026-10-01"}]}) )[0].citations, Some(200));
    assert_eq!(parse_stackexchange(&json!({"items": [{"question_id": 7, "title": "SHACL &amp; RDF", "link": "https://stackoverflow.com/q/7", "score": 10, "answer_count": 2}]}) )[0].id, "so:7");
    assert_eq!(parse_wikipedia(&json!({"query": {"search": [{"title": "Ontology", "snippet": "<b>Ontology</b> is"}]}}))[0].id, "wiki:Ontology");
    assert_eq!(parse_wikidata(&json!({"search": [{"id": "Q324254", "label": "Ontology", "description": "formal naming"}]}))[0].id, "wikidata:Q324254");
}

#[tokio::test]
async fn test_multi_source_university_research_dedup_and_error_isolation() {
    std::env::set_var("DMB_ALLOW_LOCAL_API_BASE", "1");

    let app = Router::new()
        .route(
            "/institutions",
            get(|| async {
                Json(json!({
                    "results": [{
                        "id": "https://openalex.org/I63966007",
                        "display_name": "Massachusetts Institute of Technology",
                        "ror": "https://ror.org/042nb2s44"
                    }]
                }))
            }),
        )
        .route(
            "/works",
            get(|Query(params): Query<HashMap<String, String>>| async move {
                // Distinguish OpenAlex (/works?search=...) vs Crossref (/works?query=...)
                if params.contains_key("search") {
                    let filter = params.get("filter").cloned().unwrap_or_default();
                    assert!(
                        filter.contains("I63966007"),
                        "expected OpenAlex institution lineage filter, got {filter:?}"
                    );
                    Json(json!({
                        "results": [{
                            "id": "https://openalex.org/W99",
                            "doi": "https://doi.org/10.9999/shared",
                            "title": "MIT Agent Systems Study",
                            "publication_year": 2026,
                            "publication_date": "2026-03-01",
                            "cited_by_count": 77,
                            "is_retracted": false,
                            "primary_location": {"source": {"display_name": "OSDI", "type": "conference", "is_core": true}},
                            "authorships": [{"author": {"display_name": "B. Liskov"}, "institutions": [{"display_name": "Massachusetts Institute of Technology"}]}]
                        }]
                    }))
                } else {
                    Json(json!({
                        "message": {
                            "items": [
                                {
                                    "DOI": "10.9999/shared",
                                    "title": ["MIT Agent Systems Study"],
                                    "type": "proceedings-article",
                                    "container-title": ["OSDI"],
                                    "published-print": {"date-parts": [[2026]]}
                                },
                                {
                                    "DOI": "10.9999/second",
                                    "title": ["Second Verified Study"],
                                    "type": "journal-article",
                                    "container-title": ["JACM"],
                                    "published-print": {"date-parts": [[2025]]}
                                }
                            ]
                        }
                    }))
                }
            }),
        )
        .route(
            "/graph/v1/paper/search",
            get(|| async { (StatusCode::TOO_MANY_REQUESTS, Json(json!({"error": "rate limited"}))) }),
        );

    let listener = TcpListener::bind("127.0.0.1:0").await.expect("bind");
    let addr = listener.local_addr().expect("addr");
    let server = tokio::spawn(async move {
        let _ = axum::serve(listener, app).await;
    });

    let base = format!("http://{addr}");
    let args: Vec<String> = vec![
        "--query",
        "agent systems",
        "--university",
        "MIT",
        "--sources",
        "openalex,crossref,semanticscholar",
        "--peer-reviewed",
        "--since",
        "2025",
        "--limit",
        "5",
        "--api-base",
        &base,
        "--json",
    ]
    .into_iter()
    .map(String::from)
    .collect();

    let raw = execute_research(&args).await.expect("execute_research");
    let out: ResearchOutput = serde_json::from_str(&raw).expect("decode ResearchOutput");

    assert_eq!(out.resolved_universities.len(), 1);
    assert_eq!(out.resolved_universities[0].name, "Massachusetts Institute of Technology");
    assert_eq!(out.sources_succeeded, vec!["openalex", "crossref"]);
    assert_eq!(out.source_errors.len(), 1);
    assert_eq!(out.source_errors[0].source, "semanticscholar");
    // Shared DOI 10.9999/shared deduped to the richer OpenAlex record (has institutions + citations)
    assert_eq!(out.total_hits, 2);
    assert_eq!(out.peer_reviewed_hits, 2);
    assert_eq!(out.hits[0].source, "openalex");
    assert_eq!(out.hits[0].institutions, vec!["Massachusetts Institute of Technology"]);

    // Verify fetch-papers delegates cleanly when --university is passed
    let fp_raw = execute_fetch_papers(&args).await.expect("fetch-papers delegate");
    let fp_out: Value = serde_json::from_str(&fp_raw).expect("decode fetch-papers JSON");
    assert_eq!(fp_out["total_hits"].as_u64(), Some(2));

    server.abort();
}
