use std::collections::HashSet;

use serde::{Deserialize, Serialize};
use serde_json::Value;

use crate::fetch_papers::{extract_github_urls, Paper};
use crate::{collapse_spaces, truncate_chars};

fn is_false(b: &bool) -> bool {
    !*b
}

#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct ResearchHit {
    pub source: String,
    pub id: String,
    pub title: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub authors: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub institutions: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub venue: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub year: Option<u32>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub published: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub url: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub pdf_url: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub doi: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub pmid: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub citations: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub peer_reviewed: Option<bool>,
    #[serde(default, skip_serializing_if = "is_false")]
    pub retracted: bool,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub evidence_hint: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub summary: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub code_urls: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub extra: String,
}

fn clean_str(val: Option<&Value>) -> String {
    val.and_then(Value::as_str)
        .map(collapse_spaces)
        .unwrap_or_default()
}

fn first_arr_str(val: Option<&Value>) -> String {
    val.and_then(Value::as_array)
        .and_then(|a| a.first())
        .and_then(Value::as_str)
        .map(collapse_spaces)
        .unwrap_or_default()
}

pub fn normalize_doi(raw: &str) -> String {
    let s = raw.trim();
    for prefix in ["https://doi.org/", "http://doi.org/", "doi:", "DOI:"] {
        if let Some(rest) = s.strip_prefix(prefix) {
            return rest.trim().to_string();
        }
    }
    s.to_string()
}

pub fn year_from_str(s: &str) -> Option<u32> {
    let prefix: String = s.trim().chars().take(4).collect();
    if prefix.len() == 4 && prefix.bytes().all(|b| b.is_ascii_digit()) {
        prefix.parse::<u32>().ok()
    } else {
        None
    }
}

pub fn strip_html_tags(input: &str) -> String {
    let mut out = String::with_capacity(input.len());
    let mut in_tag = false;
    for ch in input.chars() {
        match ch {
            '<' => in_tag = true,
            '>' => {
                in_tag = false;
                out.push(' ');
            }
            _ if !in_tag => out.push(ch),
            _ => {}
        }
    }
    collapse_spaces(&out)
}

fn dedup_limited(items: Vec<String>, max: usize) -> Vec<String> {
    let mut seen = HashSet::new();
    let mut out = Vec::new();
    for item in items {
        let trimmed = collapse_spaces(&item);
        if !trimmed.is_empty() && seen.insert(trimmed.to_ascii_lowercase()) {
            out.push(trimmed);
            if out.len() >= max {
                break;
            }
        }
    }
    out
}

pub fn matches_terms(haystack: &str, query: &str) -> bool {
    let lc = haystack.to_ascii_lowercase();
    let terms: Vec<String> = query
        .split_whitespace()
        .map(|t| t.trim_matches(|c: char| !c.is_alphanumeric()).to_ascii_lowercase())
        .filter(|t| t.len() >= 2)
        .collect();
    if terms.is_empty() {
        return true;
    }
    let matched = terms.iter().filter(|t| lc.contains(t.as_str())).count();
    matched == terms.len() || (terms.len() >= 5 && matched * 4 >= terms.len() * 3)
}

pub fn parse_openalex_institution_id(v: &Value) -> Option<(String, String, String)> {
    let first = v.get("results")?.as_array()?.first()?;
    let id = clean_str(first.get("id"));
    let name = clean_str(first.get("display_name"));
    let ror = clean_str(first.get("ror"));
    if id.is_empty() {
        None
    } else {
        Some((id, name, ror))
    }
}

fn openalex_authors_and_insts(work: &Value) -> (Vec<String>, Vec<String>) {
    let mut authors = Vec::new();
    let mut insts = Vec::new();
    let Some(list) = work.get("authorships").and_then(Value::as_array) else {
        return (authors, insts);
    };
    for a in list.iter().take(12) {
        let name = clean_str(a.pointer("/author/display_name"));
        if !name.is_empty() {
            authors.push(name);
        }
        if let Some(arr) = a.get("institutions").and_then(Value::as_array) {
            for inst in arr.iter().take(4) {
                let iname = clean_str(inst.get("display_name"));
                if !iname.is_empty() {
                    insts.push(iname);
                }
            }
        }
    }
    (dedup_limited(authors, 8), dedup_limited(insts, 6))
}

pub fn parse_openalex(v: &Value) -> Vec<ResearchHit> {
    let Some(results) = v.get("results").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for w in results {
        let title = clean_str(w.get("title"));
        if title.is_empty() {
            continue;
        }
        let doi = normalize_doi(&clean_str(w.get("doi")));
        let oa_id = clean_str(w.get("id"));
        let venue = clean_str(w.pointer("/primary_location/source/display_name"));
        let src_type = clean_str(w.pointer("/primary_location/source/type"));
        let is_preprint_repo = src_type == "repository"
            || venue.to_ascii_lowercase().contains("arxiv")
            || doi.to_ascii_lowercase().starts_with("10.48550/arxiv.");
        let is_core = w
            .pointer("/primary_location/source/is_core")
            .and_then(Value::as_bool)
            .unwrap_or(false);
        let peer_reviewed = Some(
            !is_preprint_repo
                && (is_core || matches!(src_type.as_str(), "journal" | "conference" | "book series")),
        );
        let retracted = w
            .get("is_retracted")
            .and_then(Value::as_bool)
            .unwrap_or(false);
        let (authors, institutions) = openalex_authors_and_insts(w);
        let published = clean_str(w.get("publication_date"));
        let year = w
            .get("publication_year")
            .and_then(Value::as_u64)
            .map(|y| y as u32)
            .or_else(|| year_from_str(&published));
        let pdf_url = clean_str(w.pointer("/open_access/oa_url"));
        let url = if !doi.is_empty() {
            format!("https://doi.org/{doi}")
        } else {
            oa_id.clone()
        };
        let evidence_hint = if retracted {
            "unverified"
        } else if peer_reviewed == Some(true) {
            "peer-reviewed"
        } else {
            "preprint"
        };
        out.push(ResearchHit {
            source: "openalex".to_string(),
            id: oa_id,
            title,
            authors,
            institutions,
            venue,
            year,
            published,
            url,
            pdf_url,
            doi,
            citations: w.get("cited_by_count").and_then(Value::as_u64),
            peer_reviewed,
            retracted,
            evidence_hint: evidence_hint.to_string(),
            extra: clean_str(w.get("type")),
            ..Default::default()
        });
    }
    out
}

pub fn parse_ror(v: &Value, limit: usize) -> Vec<ResearchHit> {
    let Some(items) = v.get("items").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for item in items.iter().take(limit) {
        let id = clean_str(item.get("id"));
        let title = item
            .get("names")
            .and_then(Value::as_array)
            .and_then(|names| {
                names
                    .iter()
                    .find(|n| {
                        n.get("types")
                            .and_then(Value::as_array)
                            .map(|ts| ts.iter().any(|t| t.as_str() == Some("ror_display")))
                            .unwrap_or(false)
                    })
                    .or_else(|| names.first())
            })
            .and_then(|n| n.get("value"))
            .and_then(Value::as_str)
            .map(collapse_spaces)
            .unwrap_or_default();
        if title.is_empty() {
            continue;
        }
        let website = item
            .get("links")
            .and_then(Value::as_array)
            .and_then(|l| l.iter().find(|x| x.get("type").and_then(Value::as_str) == Some("website")))
            .and_then(|x| x.get("value"))
            .and_then(Value::as_str)
            .map(str::to_string)
            .unwrap_or_else(|| id.clone());
        let country = clean_str(item.pointer("/locations/0/geonames_details/country_name"));
        out.push(ResearchHit {
            source: "ror".to_string(),
            id: id.clone(),
            title: title.clone(),
            institutions: vec![title],
            url: website,
            evidence_hint: "docs-only".to_string(),
            extra: format!("ror={id} country={country}"),
            ..Default::default()
        });
    }
    out
}

pub fn parse_crossref(v: &Value) -> Vec<ResearchHit> {
    let Some(items) = v.pointer("/message/items").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for w in items {
        let title = first_arr_str(w.get("title"));
        if title.is_empty() {
            continue;
        }
        let doi = normalize_doi(&clean_str(w.get("DOI")));
        let venue = first_arr_str(w.get("container-title"));
        let publisher = clean_str(w.get("publisher"));
        let year = w
            .pointer("/published-print/date-parts/0/0")
            .or_else(|| w.pointer("/published-online/date-parts/0/0"))
            .or_else(|| w.pointer("/created/date-parts/0/0"))
            .and_then(Value::as_u64)
            .map(|y| y as u32);
        let authors = w
            .get("author")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .take(8)
                    .map(|a| {
                        format!(
                            "{} {}",
                            clean_str(a.get("given")),
                            clean_str(a.get("family"))
                        )
                        .trim()
                        .to_string()
                    })
                    .filter(|s| !s.is_empty())
                    .collect()
            })
            .unwrap_or_default();
        let kind = clean_str(w.get("type"));
        let is_peer = matches!(
            kind.as_str(),
            "journal-article" | "proceedings-article" | "book-chapter" | "monograph"
        );
        let url = clean_str(w.get("URL"));
        out.push(ResearchHit {
            source: "crossref".to_string(),
            id: format!("doi:{doi}"),
            title,
            authors,
            venue: if venue.is_empty() { publisher.clone() } else { venue },
            year,
            url: if url.is_empty() && !doi.is_empty() {
                format!("https://doi.org/{doi}")
            } else {
                url
            },
            doi,
            citations: w.get("is-referenced-by-count").and_then(Value::as_u64),
            peer_reviewed: Some(is_peer),
            evidence_hint: if is_peer { "peer-reviewed" } else { "preprint" }.to_string(),
            extra: format!("type={kind} publisher={publisher}"),
            ..Default::default()
        });
    }
    out
}

pub fn parse_semanticscholar(v: &Value) -> Vec<ResearchHit> {
    let Some(items) = v.get("data").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for p in items {
        let title = clean_str(p.get("title"));
        if title.is_empty() {
            continue;
        }
        let doi = normalize_doi(&clean_str(p.pointer("/externalIds/DOI")));
        let pmid = clean_str(p.pointer("/externalIds/PubMed"));
        let venue = clean_str(p.get("venue"));
        let authors = p
            .get("authors")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .take(8)
                    .filter_map(|a| a.get("name").and_then(Value::as_str).map(collapse_spaces))
                    .collect()
            })
            .unwrap_or_default();
        let has_venue = !venue.is_empty() && !venue.eq_ignore_ascii_case("arxiv");
        out.push(ResearchHit {
            source: "semanticscholar".to_string(),
            id: clean_str(p.get("paperId")),
            title,
            authors,
            venue,
            year: p.get("year").and_then(Value::as_u64).map(|y| y as u32),
            url: clean_str(p.get("url")),
            pdf_url: clean_str(p.pointer("/openAccessPdf/url")),
            doi,
            pmid,
            citations: p.get("citationCount").and_then(Value::as_u64),
            peer_reviewed: Some(has_venue),
            evidence_hint: if has_venue { "peer-reviewed" } else { "preprint" }.to_string(),
            ..Default::default()
        });
    }
    out
}

pub fn hits_from_arxiv_papers(papers: Vec<Paper>) -> Vec<ResearchHit> {
    papers
        .into_iter()
        .map(|p| {
            let url = format!("https://arxiv.org/abs/{}", p.id);
            ResearchHit {
                source: "arxiv".to_string(),
                id: format!("arxiv:{}", p.id),
                title: p.title,
                authors: p.authors,
                venue: p.categories.join(", "),
                year: year_from_str(&p.date),
                published: p.date,
                url,
                pdf_url: p.pdf_url,
                peer_reviewed: Some(false),
                evidence_hint: "preprint".to_string(),
                summary: p.summary,
                code_urls: p.code_urls,
                ..Default::default()
            }
        })
        .collect()
}

pub fn parse_europepmc(v: &Value) -> Vec<ResearchHit> {
    let Some(items) = v.pointer("/resultList/result").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for r in items {
        let title = clean_str(r.get("title"));
        if title.is_empty() {
            continue;
        }
        let pmid = clean_str(r.get("pmid"));
        let pmcid = clean_str(r.get("pmcid"));
        let doi = normalize_doi(&clean_str(r.get("doi")));
        let pub_type = clean_str(r.get("pubType"));
        let is_preprint = pub_type.to_ascii_lowercase().contains("preprint")
            || clean_str(r.get("source")) == "PPR";
        let url = if !pmid.is_empty() {
            format!("https://europepmc.org/article/MED/{pmid}")
        } else if !doi.is_empty() {
            format!("https://doi.org/{doi}")
        } else {
            format!("https://europepmc.org/article/PPR/{}", clean_str(r.get("id")))
        };
        let authors = clean_str(r.get("authorString"))
            .split(',')
            .take(8)
            .map(|s| s.trim().trim_end_matches('.').to_string())
            .filter(|s| !s.is_empty())
            .collect();
        out.push(ResearchHit {
            source: "europepmc".to_string(),
            id: if !pmid.is_empty() {
                format!("pmid:{pmid}")
            } else {
                clean_str(r.get("id"))
            },
            title,
            authors,
            venue: clean_str(r.get("journalTitle")),
            year: year_from_str(&clean_str(r.get("pubYear"))),
            published: clean_str(r.get("pubYear")),
            url,
            doi,
            pmid,
            citations: r.get("citedByCount").and_then(Value::as_u64),
            peer_reviewed: Some(!is_preprint),
            evidence_hint: if is_preprint { "preprint" } else { "peer-reviewed" }.to_string(),
            extra: format!("pmcid={pmcid} type={pub_type}"),
            ..Default::default()
        });
    }
    out
}

pub fn parse_pubmed_esearch(v: &Value) -> Vec<String> {
    v.pointer("/esearchresult/idlist")
        .and_then(Value::as_array)
        .map(|arr| {
            arr.iter()
                .filter_map(Value::as_str)
                .map(str::to_string)
                .collect()
        })
        .unwrap_or_default()
}

pub fn parse_pubmed_esummary(v: &Value, ids: &[String]) -> Vec<ResearchHit> {
    let Some(res) = v.get("result").and_then(Value::as_object) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for id in ids {
        let Some(rec) = res.get(id) else {
            continue;
        };
        let title = clean_str(rec.get("title"));
        if title.is_empty() {
            continue;
        }
        let pubdate = clean_str(rec.get("pubdate"));
        let authors = rec
            .get("authors")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .take(8)
                    .filter_map(|a| a.get("name").and_then(Value::as_str).map(collapse_spaces))
                    .collect()
            })
            .unwrap_or_default();
        let doi = rec
            .get("articleids")
            .and_then(Value::as_array)
            .and_then(|arr| {
                arr.iter()
                    .find(|x| x.get("idtype").and_then(Value::as_str) == Some("doi"))
                    .and_then(|x| x.get("value"))
                    .and_then(Value::as_str)
            })
            .map(normalize_doi)
            .unwrap_or_default();
        out.push(ResearchHit {
            source: "pubmed".to_string(),
            id: format!("pmid:{id}"),
            title,
            authors,
            venue: clean_str(rec.get("fulljournalname")),
            year: year_from_str(&pubdate),
            published: pubdate,
            url: format!("https://pubmed.ncbi.nlm.nih.gov/{id}/"),
            doi,
            pmid: id.clone(),
            peer_reviewed: Some(true),
            evidence_hint: "peer-reviewed".to_string(),
            ..Default::default()
        });
    }
    out
}

pub fn parse_openreview(v: &Value) -> Vec<ResearchHit> {
    let Some(notes) = v.get("notes").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for n in notes {
        let title = clean_str(n.pointer("/content/title/value"))
            .if_empty_then(|| clean_str(n.pointer("/content/title")));
        if title.is_empty() {
            continue;
        }
        let forum = clean_str(n.get("forum")).if_empty_then(|| clean_str(n.get("id")));
        let venue = clean_str(n.pointer("/content/venue/value"))
            .if_empty_then(|| clean_str(n.pointer("/content/venue")));
        let abstract_txt = clean_str(n.pointer("/content/TLDR/value"))
            .if_empty_then(|| clean_str(n.pointer("/content/abstract/value")));
        let pdf_rel = clean_str(n.pointer("/content/pdf/value"));
        let pdf_url = if pdf_rel.starts_with('/') {
            format!("https://openreview.net{pdf_rel}")
        } else {
            pdf_rel
        };
        let code_urls = extract_github_urls(&[&abstract_txt]);
        let rejected_or_sub = venue.to_ascii_lowercase().contains("submitted")
            || venue.to_ascii_lowercase().contains("withdrawn")
            || venue.to_ascii_lowercase().contains("rejected")
            || venue.is_empty();
        out.push(ResearchHit {
            source: "openreview".to_string(),
            id: format!("openreview:{forum}"),
            title,
            venue,
            url: format!("https://openreview.net/forum?id={forum}"),
            pdf_url,
            peer_reviewed: Some(!rejected_or_sub),
            evidence_hint: if rejected_or_sub {
                "preprint"
            } else {
                "peer-reviewed"
            }
            .to_string(),
            summary: truncate_chars(&abstract_txt, 360),
            code_urls,
            ..Default::default()
        });
    }
    out
}

pub fn parse_eric(v: &Value) -> Vec<ResearchHit> {
    let Some(docs) = v.pointer("/response/docs").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for d in docs {
        let title = clean_str(d.get("title"));
        if title.is_empty() {
            continue;
        }
        let id = clean_str(d.get("id"));
        let peer = clean_str(d.get("peerreviewed")).eq_ignore_ascii_case("T");
        let authors = d
            .get("author")
            .and_then(Value::as_array)
            .map(|a| {
                a.iter()
                    .take(8)
                    .filter_map(Value::as_str)
                    .map(collapse_spaces)
                    .collect()
            })
            .unwrap_or_default();
        let url = clean_str(d.get("url")).if_empty_then(|| format!("https://eric.ed.gov/?id={id}"));
        out.push(ResearchHit {
            source: "eric".to_string(),
            id,
            title,
            authors,
            venue: clean_str(d.get("source")),
            year: d
                .get("publicationdateyear")
                .and_then(Value::as_u64)
                .map(|y| y as u32),
            url,
            peer_reviewed: Some(peer),
            evidence_hint: if peer { "peer-reviewed" } else { "docs-only" }.to_string(),
            summary: truncate_chars(&clean_str(d.get("description")), 360),
            ..Default::default()
        });
    }
    out
}

pub fn parse_clinicaltrials(v: &Value) -> Vec<ResearchHit> {
    let Some(studies) = v.get("studies").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for st in studies {
        let Some(ps) = st.get("protocolSection") else {
            continue;
        };
        let nct = clean_str(ps.pointer("/identificationModule/nctId"));
        let title = clean_str(ps.pointer("/identificationModule/briefTitle"))
            .if_empty_then(|| clean_str(ps.pointer("/identificationModule/officialTitle")));
        if nct.is_empty() || title.is_empty() {
            continue;
        }
        let org = clean_str(ps.pointer("/identificationModule/organization/fullName"));
        let status = clean_str(ps.pointer("/statusModule/overallStatus"));
        let start = clean_str(ps.pointer("/statusModule/startDateStruct/date"));
        let enrollment = ps
            .pointer("/designModule/enrollmentInfo/count")
            .and_then(Value::as_u64);
        let study_type = clean_str(ps.pointer("/designModule/studyType"));
        let extra = match enrollment {
            Some(n) => format!("status={status} type={study_type} enrollment={n}"),
            None => format!("status={status} type={study_type}"),
        };
        out.push(ResearchHit {
            source: "clinicaltrials".to_string(),
            id: format!("nct:{nct}"),
            title,
            institutions: if org.is_empty() { vec![] } else { vec![org] },
            year: year_from_str(&start),
            published: start,
            url: format!("https://clinicaltrials.gov/study/{nct}"),
            peer_reviewed: Some(false),
            evidence_hint: "measured".to_string(),
            extra,
            ..Default::default()
        });
    }
    out
}

pub fn parse_biorxiv(v: &Value, query: &str, limit: usize) -> Vec<ResearchHit> {
    let Some(items) = v.get("collection").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for item in items {
        let title = clean_str(item.get("title"));
        let abs = clean_str(item.get("abstract"));
        let cat = clean_str(item.get("category"));
        let hay = format!("{title} {abs} {cat}");
        if title.is_empty() || !matches_terms(&hay, query) {
            continue;
        }
        let doi = normalize_doi(&clean_str(item.get("doi")));
        let date = clean_str(item.get("date"));
        let inst = clean_str(item.get("author_corresponding_institution"));
        let authors = clean_str(item.get("authors"))
            .split(';')
            .take(8)
            .map(|s| s.trim().to_string())
            .filter(|s| !s.is_empty())
            .collect();
        out.push(ResearchHit {
            source: "biorxiv".to_string(),
            id: format!("doi:{doi}"),
            title,
            authors,
            institutions: if inst.is_empty() { vec![] } else { vec![inst] },
            venue: format!("bioRxiv ({cat})"),
            year: year_from_str(&date),
            published: date,
            url: format!("https://doi.org/{doi}"),
            doi,
            peer_reviewed: Some(false),
            evidence_hint: "preprint".to_string(),
            summary: truncate_chars(&abs, 360),
            ..Default::default()
        });
        if out.len() >= limit {
            break;
        }
    }
    out
}

pub fn parse_zenodo(v: &Value) -> Vec<ResearchHit> {
    let Some(hits) = v.pointer("/hits/hits").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for h in hits {
        let title = clean_str(h.pointer("/metadata/title"));
        if title.is_empty() {
            continue;
        }
        let doi = normalize_doi(&clean_str(h.get("doi")));
        let pub_date = clean_str(h.pointer("/metadata/publication_date"));
        let kind = clean_str(h.pointer("/metadata/resource_type/title"));
        let (authors, insts) = zenodo_creators(h);
        let desc = strip_html_tags(&clean_str(h.pointer("/metadata/description")));
        let url = clean_str(h.pointer("/links/self_html"))
            .if_empty_then(|| format!("https://doi.org/{doi}"));
        out.push(ResearchHit {
            source: "zenodo".to_string(),
            id: format!("doi:{doi}"),
            title,
            authors,
            institutions: insts,
            venue: format!("Zenodo ({kind})"),
            year: year_from_str(&pub_date),
            published: pub_date,
            url,
            doi,
            peer_reviewed: Some(false),
            evidence_hint: "preprint".to_string(),
            summary: truncate_chars(&desc, 360),
            code_urls: extract_github_urls(&[&desc]),
            ..Default::default()
        });
    }
    out
}

fn zenodo_creators(h: &Value) -> (Vec<String>, Vec<String>) {
    let mut authors = Vec::new();
    let mut insts = Vec::new();
    if let Some(arr) = h.pointer("/metadata/creators").and_then(Value::as_array) {
        for c in arr.iter().take(8) {
            let n = clean_str(c.get("name"));
            if !n.is_empty() {
                authors.push(n);
            }
            let a = clean_str(c.get("affiliation"));
            if !a.is_empty() {
                insts.push(a);
            }
        }
    }
    (authors, dedup_limited(insts, 5))
}

pub fn parse_hal(v: &Value) -> Vec<ResearchHit> {
    let Some(docs) = v.pointer("/response/docs").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for d in docs {
        let title = first_arr_str(d.get("title_s"));
        if title.is_empty() {
            continue;
        }
        let doi = normalize_doi(&clean_str(d.get("doiId_s")));
        let doc_type = clean_str(d.get("docType_s"));
        let is_peer = matches!(doc_type.as_str(), "ART" | "COMM" | "COUV" | "THESE" | "HDR");
        let authors = d
            .get("authFullName_s")
            .and_then(Value::as_array)
            .map(|a| {
                a.iter()
                    .take(8)
                    .filter_map(Value::as_str)
                    .map(collapse_spaces)
                    .collect()
            })
            .unwrap_or_default();
        out.push(ResearchHit {
            source: "hal".to_string(),
            id: format!("hal:{}", clean_str(d.get("docid"))),
            title,
            authors,
            venue: format!("HAL ({doc_type})"),
            year: d
                .get("producedDateY_i")
                .and_then(Value::as_u64)
                .map(|y| y as u32),
            url: clean_str(d.get("uri_s")),
            doi,
            peer_reviewed: Some(is_peer),
            evidence_hint: if is_peer { "peer-reviewed" } else { "preprint" }.to_string(),
            ..Default::default()
        });
    }
    out
}

pub fn parse_datacite(v: &Value) -> Vec<ResearchHit> {
    let Some(items) = v.get("data").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for item in items {
        let Some(attrs) = item.get("attributes") else {
            continue;
        };
        let title = clean_str(attrs.pointer("/titles/0/title"));
        if title.is_empty() {
            continue;
        }
        let doi = normalize_doi(&clean_str(attrs.get("doi")));
        let kind = clean_str(attrs.pointer("/types/resourceTypeGeneral"));
        let url = clean_str(attrs.get("url")).if_empty_then(|| format!("https://doi.org/{doi}"));
        out.push(ResearchHit {
            source: "datacite".to_string(),
            id: format!("doi:{doi}"),
            title,
            venue: clean_str(attrs.get("publisher")),
            year: attrs
                .get("publicationYear")
                .and_then(Value::as_u64)
                .map(|y| y as u32),
            url,
            doi,
            citations: attrs.get("citationCount").and_then(Value::as_u64),
            peer_reviewed: Some(false),
            evidence_hint: "preprint".to_string(),
            extra: kind,
            ..Default::default()
        });
    }
    out
}

pub fn parse_hf_papers(v: &Value, query: &str, limit: usize) -> Vec<ResearchHit> {
    let Some(arr) = v.as_array() else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for item in arr {
        let paper = item.get("paper").unwrap_or(item);
        let title = clean_str(paper.get("title")).if_empty_then(|| clean_str(item.get("title")));
        let summary = clean_str(item.get("summary")).if_empty_then(|| clean_str(paper.get("summary")));
        if title.is_empty() || !matches_terms(&format!("{title} {summary}"), query) {
            continue;
        }
        let id = clean_str(paper.get("id"));
        let pub_at = clean_str(paper.get("publishedAt"));
        let upvotes = paper.get("upvotes").and_then(Value::as_u64).unwrap_or(0);
        out.push(ResearchHit {
            source: "hf-papers".to_string(),
            id: format!("arxiv:{id}"),
            title,
            year: year_from_str(&pub_at),
            published: pub_at.chars().take(10).collect(),
            url: format!("https://huggingface.co/papers/{id}"),
            pdf_url: format!("https://arxiv.org/pdf/{id}.pdf"),
            peer_reviewed: Some(false),
            evidence_hint: "preprint".to_string(),
            summary: truncate_chars(&summary, 360),
            code_urls: extract_github_urls(&[&summary]),
            extra: format!("upvotes={upvotes}"),
            ..Default::default()
        });
        if out.len() >= limit {
            break;
        }
    }
    out
}

pub fn parse_hf_hub(v: &Value, source: &str) -> Vec<ResearchHit> {
    let Some(arr) = v.as_array() else {
        return Vec::new();
    };
    let base = if source == "hf-datasets" {
        "https://huggingface.co/datasets/"
    } else {
        "https://huggingface.co/"
    };
    let mut out = Vec::new();
    for item in arr {
        let id = clean_str(item.get("id"));
        if id.is_empty() {
            continue;
        }
        let downloads = item.get("downloads").and_then(Value::as_u64).unwrap_or(0);
        let likes = item.get("likes").and_then(Value::as_u64).unwrap_or(0);
        let pipe = clean_str(item.get("pipeline_tag"));
        out.push(ResearchHit {
            source: source.to_string(),
            id: id.clone(),
            title: id.clone(),
            url: format!("{base}{id}"),
            evidence_hint: "docs-only".to_string(),
            extra: format!("downloads={downloads} likes={likes} tag={pipe}"),
            ..Default::default()
        });
    }
    out
}

pub fn parse_ietf(v: &Value) -> Vec<ResearchHit> {
    let Some(objs) = v.get("objects").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for o in objs {
        let name = clean_str(o.get("name"));
        let title = clean_str(o.get("title"));
        if name.is_empty() || title.is_empty() {
            continue;
        }
        let rfc_num = clean_str(o.get("rfc"));
        let time = clean_str(o.get("time"));
        let id = if rfc_num.is_empty() {
            name.clone()
        } else {
            format!("rfc:{rfc_num}")
        };
        let url = if rfc_num.is_empty() {
            format!("https://datatracker.ietf.org/doc/{name}/")
        } else {
            format!("https://www.rfc-editor.org/rfc/rfc{rfc_num}")
        };
        out.push(ResearchHit {
            source: "ietf".to_string(),
            id,
            title,
            venue: "IETF RFC".to_string(),
            year: year_from_str(&time),
            published: time.chars().take(10).collect(),
            url,
            peer_reviewed: Some(true),
            evidence_hint: "spec-rfc".to_string(),
            summary: truncate_chars(&clean_str(o.get("abstract")), 360),
            ..Default::default()
        });
    }
    out
}

pub fn parse_nvd(v: &Value) -> Vec<ResearchHit> {
    let Some(vulns) = v.get("vulnerabilities").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for item in vulns {
        let Some(cve) = item.get("cve") else {
            continue;
        };
        let id = clean_str(cve.get("id"));
        if id.is_empty() {
            continue;
        }
        let desc = cve
            .get("descriptions")
            .and_then(Value::as_array)
            .and_then(|arr| {
                arr.iter()
                    .find(|d| d.get("lang").and_then(Value::as_str) == Some("en"))
                    .or_else(|| arr.first())
            })
            .and_then(|d| d.get("value"))
            .and_then(Value::as_str)
            .map(collapse_spaces)
            .unwrap_or_default();
        let pub_date = clean_str(cve.get("published"));
        out.push(ResearchHit {
            source: "nvd".to_string(),
            id: format!("cve:{id}"),
            title: format!("{id}: {}", truncate_chars(&desc, 120)),
            venue: "NIST NVD".to_string(),
            year: year_from_str(&pub_date),
            published: pub_date.chars().take(10).collect(),
            url: format!("https://nvd.nist.gov/vuln/detail/{id}"),
            peer_reviewed: Some(true),
            evidence_hint: "spec-rfc".to_string(),
            summary: truncate_chars(&desc, 360),
            extra: clean_str(cve.get("vulnStatus")),
            ..Default::default()
        });
    }
    out
}

pub fn parse_osv(v: &Value, limit: usize) -> Vec<ResearchHit> {
    let Some(vulns) = v.get("vulns").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for w in vulns.iter().take(limit) {
        let id = clean_str(w.get("id"));
        if id.is_empty() {
            continue;
        }
        let summary = clean_str(w.get("summary")).if_empty_then(|| clean_str(w.get("details")));
        let published = clean_str(w.get("published"));
        out.push(ResearchHit {
            source: "osv".to_string(),
            id: id.clone(),
            title: format!("{id}: {}", truncate_chars(&summary, 120)),
            venue: "OSV.dev".to_string(),
            year: year_from_str(&published),
            published: published.chars().take(10).collect(),
            url: format!("https://osv.dev/vulnerability/{id}"),
            peer_reviewed: Some(true),
            evidence_hint: "spec-rfc".to_string(),
            summary: truncate_chars(&summary, 360),
            ..Default::default()
        });
    }
    out
}

pub fn parse_cisa_kev(v: &Value, query: &str, limit: usize) -> Vec<ResearchHit> {
    let Some(vulns) = v.get("vulnerabilities").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for item in vulns {
        let cve = clean_str(item.get("cveID"));
        let vendor = clean_str(item.get("vendorProject"));
        let product = clean_str(item.get("product"));
        let name = clean_str(item.get("vulnerabilityName"));
        let desc = clean_str(item.get("shortDescription"));
        let hay = format!("{cve} {vendor} {product} {name} {desc}");
        if cve.is_empty() || !matches_terms(&hay, query) {
            continue;
        }
        let added = clean_str(item.get("dateAdded"));
        out.push(ResearchHit {
            source: "cisa-kev".to_string(),
            id: format!("cve:{cve}"),
            title: format!("{cve} ({vendor} {product}): {name}"),
            venue: "CISA KEV".to_string(),
            year: year_from_str(&added),
            published: added,
            url: format!("https://nvd.nist.gov/vuln/detail/{cve}"),
            peer_reviewed: Some(true),
            evidence_hint: "measured".to_string(),
            summary: truncate_chars(&desc, 360),
            extra: format!("known_ransomware={}", clean_str(item.get("knownRansomwareCampaignUse"))),
            ..Default::default()
        });
        if out.len() >= limit {
            break;
        }
    }
    out
}

pub fn parse_github_advisories(v: &Value, query: &str, limit: usize) -> Vec<ResearchHit> {
    let Some(arr) = v.as_array() else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for a in arr {
        let ghsa = clean_str(a.get("ghsa_id"));
        let cve = clean_str(a.get("cve_id"));
        let summary = clean_str(a.get("summary"));
        let desc = clean_str(a.get("description"));
        if ghsa.is_empty() || !matches_terms(&format!("{ghsa} {cve} {summary} {desc}"), query) {
            continue;
        }
        let pub_at = clean_str(a.get("published_at"));
        let sev = clean_str(a.get("severity"));
        out.push(ResearchHit {
            source: "github-advisories".to_string(),
            id: format!("ghsa:{ghsa}"),
            title: format!("{ghsa} [{sev}]: {summary}"),
            venue: "GitHub Security Advisories".to_string(),
            year: year_from_str(&pub_at),
            published: pub_at.chars().take(10).collect(),
            url: clean_str(a.get("html_url")),
            peer_reviewed: Some(true),
            evidence_hint: "spec-rfc".to_string(),
            summary: truncate_chars(&desc, 360),
            extra: format!("cve={cve} severity={sev}"),
            ..Default::default()
        });
        if out.len() >= limit {
            break;
        }
    }
    out
}

pub fn parse_github_repos(v: &Value) -> Vec<ResearchHit> {
    let Some(items) = v.get("items").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for r in items {
        let full = clean_str(r.get("full_name"));
        if full.is_empty() {
            continue;
        }
        let url = clean_str(r.get("html_url"));
        let stars = r.get("stargazers_count").and_then(Value::as_u64).unwrap_or(0);
        let lic = clean_str(r.pointer("/license/spdx_id"));
        let pushed = clean_str(r.get("pushed_at"));
        out.push(ResearchHit {
            source: "github-repos".to_string(),
            id: full.clone(),
            title: full,
            year: year_from_str(&pushed),
            published: pushed.chars().take(10).collect(),
            url: url.clone(),
            citations: Some(stars),
            peer_reviewed: Some(false),
            evidence_hint: "docs-only".to_string(),
            summary: truncate_chars(&clean_str(r.get("description")), 360),
            code_urls: vec![url],
            extra: format!("stars={stars} license={lic}"),
            ..Default::default()
        });
    }
    out
}

pub fn parse_github_issues(v: &Value) -> Vec<ResearchHit> {
    let Some(items) = v.get("items").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for it in items {
        let title = clean_str(it.get("title"));
        let url = clean_str(it.get("html_url"));
        if title.is_empty() || url.is_empty() {
            continue;
        }
        let state = clean_str(it.get("state"));
        let comments = it.get("comments").and_then(Value::as_u64).unwrap_or(0);
        let created = clean_str(it.get("created_at"));
        out.push(ResearchHit {
            source: "github-issues".to_string(),
            id: clean_str(it.get("number")).if_empty_then(|| url.clone()),
            title,
            year: year_from_str(&created),
            published: created.chars().take(10).collect(),
            url,
            peer_reviewed: Some(false),
            evidence_hint: "docs-only".to_string(),
            summary: truncate_chars(&clean_str(it.get("body")), 300),
            extra: format!("state={state} comments={comments}"),
            ..Default::default()
        });
    }
    out
}

pub fn parse_npm(v: &Value) -> Vec<ResearchHit> {
    let Some(objs) = v.get("objects").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for o in objs {
        let Some(pkg) = o.get("package") else {
            continue;
        };
        let name = clean_str(pkg.get("name"));
        if name.is_empty() {
            continue;
        }
        let ver = clean_str(pkg.get("version"));
        let date = clean_str(pkg.get("date"));
        let repo = clean_str(pkg.pointer("/links/repository"));
        let code_urls = extract_github_urls(&[&repo]);
        out.push(ResearchHit {
            source: "npm".to_string(),
            id: format!("npm:{name}@{ver}"),
            title: format!("{name}@{ver}"),
            year: year_from_str(&date),
            published: date.chars().take(10).collect(),
            url: clean_str(pkg.pointer("/links/npm")),
            peer_reviewed: Some(false),
            evidence_hint: "docs-only".to_string(),
            summary: truncate_chars(&clean_str(pkg.get("description")), 320),
            code_urls,
            ..Default::default()
        });
    }
    out
}

pub fn parse_crates(v: &Value) -> Vec<ResearchHit> {
    let Some(arr) = v.get("crates").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for c in arr {
        let name = clean_str(c.get("name"));
        if name.is_empty() {
            continue;
        }
        let ver = clean_str(c.get("newest_version"));
        let dl = c.get("downloads").and_then(Value::as_u64).unwrap_or(0);
        let repo = clean_str(c.get("repository"));
        out.push(ResearchHit {
            source: "crates".to_string(),
            id: format!("crates:{name}@{ver}"),
            title: format!("{name}@{ver}"),
            url: format!("https://crates.io/crates/{name}"),
            citations: Some(dl),
            peer_reviewed: Some(false),
            evidence_hint: "docs-only".to_string(),
            summary: truncate_chars(&clean_str(c.get("description")), 320),
            code_urls: extract_github_urls(&[&repo]),
            extra: format!("downloads={dl}"),
            ..Default::default()
        });
    }
    out
}

pub fn parse_pypi(v: &Value) -> Vec<ResearchHit> {
    let Some(info) = v.get("info") else {
        return Vec::new();
    };
    let name = clean_str(info.get("name"));
    if name.is_empty() {
        return Vec::new();
    }
    let ver = clean_str(info.get("version"));
    let vulns = v
        .get("vulnerabilities")
        .and_then(Value::as_array)
        .map(Vec::len)
        .unwrap_or(0);
    let url = clean_str(info.get("package_url"))
        .if_empty_then(|| format!("https://pypi.org/project/{name}/"));
    let home = clean_str(info.get("home_page"));
    vec![ResearchHit {
        source: "pypi".to_string(),
        id: format!("pypi:{name}@{ver}"),
        title: format!("{name}@{ver}"),
        url,
        peer_reviewed: Some(false),
        evidence_hint: "docs-only".to_string(),
        summary: truncate_chars(&clean_str(info.get("summary")), 320),
        code_urls: extract_github_urls(&[&home]),
        extra: format!("license={} vulns={vulns}", clean_str(info.get("license"))),
        ..Default::default()
    }]
}

pub fn parse_deps_dev(v: &Value) -> Vec<ResearchHit> {
    let sys = clean_str(v.pointer("/packageKey/system"));
    let name = clean_str(v.pointer("/packageKey/name"));
    if name.is_empty() {
        return Vec::new();
    }
    let versions = v.get("versions").and_then(Value::as_array);
    let latest = versions
        .and_then(|arr| {
            arr.iter()
                .find(|x| x.get("isDefault").and_then(Value::as_bool) == Some(true))
                .or_else(|| arr.last())
        })
        .and_then(|x| x.pointer("/versionKey/version"))
        .and_then(Value::as_str)
        .unwrap_or("");
    let total_vers = versions.map(Vec::len).unwrap_or(0);
    vec![ResearchHit {
        source: "deps-dev".to_string(),
        id: format!("deps:{sys}:{name}@{latest}"),
        title: format!("{sys}/{name}@{latest}"),
        url: format!("https://deps.dev/{}/{name}", sys.to_ascii_lowercase()),
        peer_reviewed: Some(false),
        evidence_hint: "measured".to_string(),
        extra: format!("versions={total_vers}"),
        ..Default::default()
    }]
}

pub fn parse_federalregister(v: &Value) -> Vec<ResearchHit> {
    let Some(arr) = v.get("results").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for d in arr {
        let title = clean_str(d.get("title"));
        if title.is_empty() {
            continue;
        }
        let num = clean_str(d.get("document_number"));
        let date = clean_str(d.get("publication_date"));
        out.push(ResearchHit {
            source: "federalregister".to_string(),
            id: format!("fr:{num}"),
            title,
            venue: format!("US Federal Register ({})", clean_str(d.get("type"))),
            year: year_from_str(&date),
            published: date,
            url: clean_str(d.get("html_url")),
            peer_reviewed: Some(false),
            evidence_hint: "spec-rfc".to_string(),
            summary: truncate_chars(&clean_str(d.get("abstract")), 360),
            ..Default::default()
        });
    }
    out
}

pub fn parse_worldbank(v: &Value) -> Vec<ResearchHit> {
    let Some(docs) = v.get("documents").and_then(Value::as_object) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for (k, d) in docs {
        if k == "facets" {
            continue;
        }
        let title = clean_str(d.get("display_title"));
        if title.is_empty() {
            continue;
        }
        let date = clean_str(d.get("docdt"));
        let doi = normalize_doi(&clean_str(d.get("doi")));
        out.push(ResearchHit {
            source: "worldbank".to_string(),
            id: format!("wb:{}", clean_str(d.get("id"))),
            title,
            venue: format!("World Bank ({})", clean_str(d.get("docty"))),
            year: year_from_str(&date),
            published: date.chars().take(10).collect(),
            url: clean_str(d.get("url")),
            pdf_url: clean_str(d.get("pdfurl")),
            doi,
            peer_reviewed: Some(false),
            evidence_hint: "measured".to_string(),
            ..Default::default()
        });
    }
    out
}

pub fn parse_hn(v: &Value) -> Vec<ResearchHit> {
    let Some(hits) = v.get("hits").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for h in hits {
        let title = clean_str(h.get("title"));
        if title.is_empty() {
            continue;
        }
        let oid = clean_str(h.get("objectID"));
        let target = clean_str(h.get("url"));
        let hn_url = format!("https://news.ycombinator.com/item?id={oid}");
        let created = clean_str(h.get("created_at"));
        let pts = h.get("points").and_then(Value::as_u64).unwrap_or(0);
        let comments = h.get("num_comments").and_then(Value::as_u64).unwrap_or(0);
        out.push(ResearchHit {
            source: "hn".to_string(),
            id: format!("hn:{oid}"),
            title,
            authors: vec![clean_str(h.get("author"))],
            year: year_from_str(&created),
            published: created.chars().take(10).collect(),
            url: if target.is_empty() { hn_url.clone() } else { target },
            citations: Some(pts),
            peer_reviewed: Some(false),
            evidence_hint: "docs-only".to_string(),
            extra: format!("points={pts} comments={comments} hn={hn_url}"),
            ..Default::default()
        });
    }
    out
}

pub fn parse_stackexchange(v: &Value) -> Vec<ResearchHit> {
    let Some(items) = v.get("items").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for it in items {
        let title = strip_html_tags(&clean_str(it.get("title")));
        if title.is_empty() {
            continue;
        }
        let qid = it.get("question_id").and_then(Value::as_u64).unwrap_or(0);
        let score = it.get("score").and_then(Value::as_i64).unwrap_or(0);
        let answers = it.get("answer_count").and_then(Value::as_u64).unwrap_or(0);
        out.push(ResearchHit {
            source: "stackexchange".to_string(),
            id: format!("so:{qid}"),
            title,
            url: clean_str(it.get("link")),
            peer_reviewed: Some(false),
            evidence_hint: "docs-only".to_string(),
            extra: format!("score={score} answers={answers}"),
            ..Default::default()
        });
    }
    out
}

pub fn parse_wikipedia(v: &Value) -> Vec<ResearchHit> {
    let Some(items) = v.pointer("/query/search").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for it in items {
        let title = clean_str(it.get("title"));
        if title.is_empty() {
            continue;
        }
        let slug = title.replace(' ', "_");
        let snippet = strip_html_tags(&clean_str(it.get("snippet")));
        out.push(ResearchHit {
            source: "wikipedia".to_string(),
            id: format!("wiki:{slug}"),
            title,
            url: format!("https://en.wikipedia.org/wiki/{slug}"),
            peer_reviewed: Some(false),
            evidence_hint: "docs-only".to_string(),
            summary: truncate_chars(&snippet, 300),
            ..Default::default()
        });
    }
    out
}

pub fn parse_wikidata(v: &Value) -> Vec<ResearchHit> {
    let Some(items) = v.get("search").and_then(Value::as_array) else {
        return Vec::new();
    };
    let mut out = Vec::new();
    for it in items {
        let qid = clean_str(it.get("id"));
        let label = clean_str(it.get("label"));
        if qid.is_empty() || label.is_empty() {
            continue;
        }
        out.push(ResearchHit {
            source: "wikidata".to_string(),
            id: format!("wikidata:{qid}"),
            title: format!("{label} ({qid})"),
            url: format!("https://www.wikidata.org/wiki/{qid}"),
            peer_reviewed: Some(false),
            evidence_hint: "docs-only".to_string(),
            summary: clean_str(it.get("description")),
            ..Default::default()
        });
    }
    out
}

trait StrFallback {
    fn if_empty_then<F: FnOnce() -> String>(self, f: F) -> String;
}

impl StrFallback for String {
    fn if_empty_then<F: FnOnce() -> String>(self, f: F) -> String {
        if self.is_empty() { f() } else { self }
    }
}
