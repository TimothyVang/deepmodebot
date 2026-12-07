use std::collections::HashSet;
use std::sync::{Arc, OnceLock};
use std::time::Duration;

use regex::Regex;
use serde::{Deserialize, Serialize};
use tokio::sync::Semaphore;
use tokio::task::JoinSet;

use crate::flags::parse_flags;
use crate::{collapse_spaces, read_bounded_body, split_csv, truncate_chars, VERSION};

pub const DEFAULT_ARXIV_API: &str = "https://export.arxiv.org/api/query";
const MAX_CONCURRENT_REQUESTS: usize = 4;
const MAX_BODY_BYTES: usize = 8 << 20;
const ID_BATCH_SIZE: usize = 10;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Paper {
    pub id: String,
    pub date: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub published: String,
    pub title: String,
    pub authors: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub categories: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub pdf_url: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub code_urls: Vec<String>,
    pub summary: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct FetchPapersOutput {
    pub engine: String,
    pub count: usize,
    pub papers: Vec<Paper>,
}

pub fn extract_github_urls(texts: &[&str]) -> Vec<String> {
    static GITHUB_URL_RE: OnceLock<Regex> = OnceLock::new();
    let re = GITHUB_URL_RE.get_or_init(|| {
        Regex::new(r#"https://github\.com/[^\s\x00-\x1f)\]>'"]+"#).expect("valid github url regex")
    });

    let mut seen = HashSet::new();
    let mut urls = Vec::new();
    const PREFIX: &str = "https://github.com/";

    for &txt in texts {
        for m in re.find_iter(txt) {
            let raw = m.as_str().trim_end_matches(['.', ',', ';', ':']);
            let raw = raw.strip_suffix(".git").unwrap_or(raw);
            if let Some(rest) = raw.strip_prefix(PREFIX) {
                let mut parts = rest.split('/');
                if let (Some(owner), Some(repo)) = (parts.next(), parts.next()) {
                    if !owner.is_empty() && !repo.is_empty() {
                        let canon = format!("{PREFIX}{owner}/{repo}");
                        if seen.insert(canon.clone()) {
                            urls.push(canon);
                        }
                    }
                }
            }
        }
    }
    urls
}

#[derive(Debug)]
enum XmlToken {
    StartTag {
        local_name: String,
        attrs: Vec<(String, String)>,
        self_closing: bool,
    },
    EndTag {
        local_name: String,
    },
    Text(String),
}

fn local_name(name: &str) -> String {
    name.rsplit(':').next().unwrap_or(name).to_string()
}

fn decode_xml_entities(input: &str) -> String {
    let mut out = String::with_capacity(input.len());
    let mut rem = input;
    while let Some(amp) = rem.find('&') {
        out.push_str(&rem[..amp]);
        let after = &rem[amp + 1..];
        if let Some(semi) = after.find(';') {
            let entity = &after[..semi];
            let decoded = match entity {
                "amp" => Some('&'),
                "lt" => Some('<'),
                "gt" => Some('>'),
                "quot" => Some('"'),
                "apos" => Some('\''),
                _ if entity.starts_with("#x") || entity.starts_with("#X") => {
                    u32::from_str_radix(&entity[2..], 16)
                        .ok()
                        .and_then(char::from_u32)
                }
                _ if entity.starts_with('#') => entity[1..]
                    .parse::<u32>()
                    .ok()
                    .and_then(char::from_u32),
                _ => None,
            };
            if let Some(ch) = decoded {
                out.push(ch);
            } else {
                out.push('&');
                out.push_str(entity);
                out.push(';');
            }
            rem = &after[semi + 1..];
        } else {
            out.push('&');
            rem = after;
        }
    }
    out.push_str(rem);
    out
}

fn parse_attributes(raw: &str) -> Result<Vec<(String, String)>, String> {
    let mut attrs = Vec::new();
    let bytes = raw.as_bytes();
    let mut i = 0;

    while i < bytes.len() {
        let iter_start = i;
        while i < bytes.len() && bytes[i].is_ascii_whitespace() {
            i += 1;
        }
        if i >= bytes.len() {
            break;
        }
        if bytes[i] == b'/' {
            return Err("unexpected '/' in XML attribute list".to_string());
        }
        let name_start = i;
        while i < bytes.len()
            && !bytes[i].is_ascii_whitespace()
            && bytes[i] != b'='
            && bytes[i] != b'/'
        {
            i += 1;
        }
        if i < bytes.len() && bytes[i] == b'/' {
            return Err("unexpected '/' in XML attribute list".to_string());
        }
        let attr_name = local_name(&raw[name_start..i]);
        while i < bytes.len() && bytes[i].is_ascii_whitespace() {
            i += 1;
        }
        if i >= bytes.len() || bytes[i] != b'=' {
            if !attr_name.is_empty() {
                attrs.push((attr_name, String::new()));
            }
            if i == iter_start {
                return Err("malformed XML attribute list".to_string());
            }
            continue;
        }
        i += 1; // skip '='
        while i < bytes.len() && bytes[i].is_ascii_whitespace() {
            i += 1;
        }
        if i >= bytes.len() {
            return Err(format!("unterminated attribute value for {attr_name}"));
        }
        let quote = bytes[i];
        if quote == b'"' || quote == b'\'' {
            i += 1;
            let val_start = i;
            while i < bytes.len() && bytes[i] != quote {
                i += 1;
            }
            if i >= bytes.len() {
                return Err(format!("unclosed quote in attribute {attr_name}"));
            }
            let val = decode_xml_entities(&raw[val_start..i]);
            i += 1;
            attrs.push((attr_name, val));
        } else {
            let val_start = i;
            while i < bytes.len() && !bytes[i].is_ascii_whitespace() {
                i += 1;
            }
            attrs.push((attr_name, decode_xml_entities(&raw[val_start..i])));
        }
    }

    Ok(attrs)
}

fn find_tag_end(s: &str) -> Option<usize> {
    let mut in_quote: Option<u8> = None;
    for (idx, b) in s.bytes().enumerate() {
        match in_quote {
            Some(q) if b == q => in_quote = None,
            Some(_) => {}
            None if b == b'"' || b == b'\'' => in_quote = Some(b),
            None if b == b'>' => return Some(idx),
            None => {}
        }
    }
    None
}

fn tokenize_xml(input: &str) -> Result<Vec<XmlToken>, String> {
    let mut tokens = Vec::new();
    let mut rem = input.trim_start_matches('\u{feff}');

    while !rem.is_empty() {
        if let Some(lt) = rem.find('<') {
            if lt > 0 {
                let text = decode_xml_entities(&rem[..lt]);
                tokens.push(XmlToken::Text(text));
            }
            rem = &rem[lt..];

            if rem.starts_with("<!--") {
                let end = rem
                    .find("-->")
                    .ok_or_else(|| "unclosed XML comment".to_string())?;
                rem = &rem[end + 3..];
            } else if rem.starts_with("<![CDATA[") {
                let end = rem
                    .find("]]>")
                    .ok_or_else(|| "unclosed CDATA section".to_string())?;
                tokens.push(XmlToken::Text(rem[9..end].to_string()));
                rem = &rem[end + 3..];
            } else if rem.starts_with("<?") {
                let end = rem
                    .find("?>")
                    .ok_or_else(|| "unclosed XML processing instruction".to_string())?;
                rem = &rem[end + 2..];
            } else if rem.starts_with("<!") {
                let end = find_tag_end(&rem[2..])
                    .ok_or_else(|| "unclosed XML declaration".to_string())?;
                rem = &rem[2 + end + 1..];
            } else if rem.starts_with("</") {
                let end = rem
                    .find('>')
                    .ok_or_else(|| "unclosed XML end tag".to_string())?;
                let tag_raw = rem[2..end].trim();
                tokens.push(XmlToken::EndTag {
                    local_name: local_name(tag_raw),
                });
                rem = &rem[end + 1..];
            } else {
                let end = find_tag_end(&rem[1..])
                    .ok_or_else(|| "unclosed XML start tag".to_string())?;
                let inner = rem[1..1 + end].trim();
                let (inner, self_closing) = if let Some(stripped) = inner.strip_suffix('/') {
                    (stripped.trim_end(), true)
                } else {
                    (inner, false)
                };
                if inner.is_empty() {
                    return Err("empty XML tag".to_string());
                }
                let split_pos = inner
                    .find(|c: char| c.is_ascii_whitespace())
                    .unwrap_or(inner.len());
                let name = local_name(&inner[..split_pos]);
                let attrs = parse_attributes(&inner[split_pos..])?;
                tokens.push(XmlToken::StartTag {
                    local_name: name,
                    attrs,
                    self_closing,
                });
                rem = &rem[1 + end + 1..];
            }
        } else {
            tokens.push(XmlToken::Text(decode_xml_entities(rem)));
            break;
        }
    }

    Ok(tokens)
}

#[derive(Default)]
struct EntryBuilder {
    id: String,
    title: String,
    published: String,
    summary: String,
    comment: String,
    authors: Vec<String>,
    categories: Vec<String>,
    primary_category: String,
    pdf_url: String,
}

impl EntryBuilder {
    fn build(self) -> Paper {
        let mut id = self.id.trim().to_string();
        if let Some(idx) = id.rfind('/') {
            id = id[idx + 1..].to_string();
        }
        if let Some(idx) = id.find('v') {
            if idx > 0 {
                id.truncate(idx);
            }
        }

        let published = self.published.trim().to_string();
        let date: String = published.chars().take(10).collect();

        let authors: Vec<String> = self
            .authors
            .into_iter()
            .map(|a| a.trim().to_string())
            .filter(|a| !a.is_empty())
            .take(3)
            .collect();

        let mut categories = Vec::new();
        let mut seen_cats = HashSet::new();
        for cat in self.categories {
            let trimmed = cat.trim();
            if !trimmed.is_empty() && seen_cats.insert(trimmed.to_string()) && categories.len() < 4
            {
                categories.push(trimmed.to_string());
            }
        }
        if categories.is_empty() && !self.primary_category.trim().is_empty() {
            categories.push(self.primary_category.trim().to_string());
        }

        let pdf_url = if !self.pdf_url.trim().is_empty() {
            self.pdf_url.trim().to_string()
        } else if !id.is_empty() {
            format!("https://arxiv.org/pdf/{id}.pdf")
        } else {
            String::new()
        };

        let code_urls = extract_github_urls(&[&self.summary, &self.comment]);
        Paper {
            id,
            date,
            published,
            title: collapse_spaces(&self.title),
            authors,
            categories,
            pdf_url,
            code_urls,
            summary: truncate_chars(&collapse_spaces(&self.summary), 220),
        }
    }
}

fn attr_value<'a>(attrs: &'a [(String, String)], key: &str) -> Option<&'a str> {
    attrs
        .iter()
        .find(|(k, _)| k.eq_ignore_ascii_case(key))
        .map(|(_, v)| v.as_str())
}

pub fn parse_arxiv_xml(xml_input: &str) -> Result<Vec<Paper>, String> {
    let tokens = tokenize_xml(xml_input)?;
    let mut saw_feed = false;
    let mut in_entry = false;
    let mut in_author = false;
    let mut current_field: Option<String> = None;
    let mut current_text = String::new();
    let mut builder = EntryBuilder::default();
    let mut papers = Vec::new();

    for token in tokens {
        match token {
            XmlToken::StartTag {
                local_name: name,
                attrs,
                self_closing,
            } => {
                if !saw_feed {
                    if name == "feed" {
                        saw_feed = true;
                        continue;
                    } else {
                        return Err(format!("unexpected XML root element <{name}>, expected <feed>"));
                    }
                }
                if !in_entry {
                    if name == "entry" && !self_closing {
                        in_entry = true;
                        in_author = false;
                        current_field = None;
                        current_text.clear();
                        builder = EntryBuilder::default();
                    }
                    continue;
                }

                match name.as_str() {
                    "category" => {
                        if let Some(term) = attr_value(&attrs, "term") {
                            builder.categories.push(term.to_string());
                        }
                    }
                    "primary_category" => {
                        if let Some(term) = attr_value(&attrs, "term") {
                            builder.primary_category = term.to_string();
                        }
                    }
                    "link" => {
                        let is_pdf = attr_value(&attrs, "title")
                            .map(|v| v.eq_ignore_ascii_case("pdf"))
                            .unwrap_or(false)
                            || attr_value(&attrs, "type")
                                .map(|v| v.eq_ignore_ascii_case("application/pdf"))
                                .unwrap_or(false);
                        if is_pdf {
                            if let Some(href) = attr_value(&attrs, "href") {
                                builder.pdf_url = href.to_string();
                            }
                        }
                    }
                    "author" if !self_closing => {
                        in_author = true;
                    }
                    "name" if in_author && !self_closing => {
                        current_field = Some("author_name".to_string());
                        current_text.clear();
                    }
                    "id" | "title" | "published" | "summary" | "comment"
                        if !in_author && !self_closing =>
                    {
                        current_field = Some(name);
                        current_text.clear();
                    }
                    _ => {}
                }
            }
            XmlToken::Text(t) => {
                if in_entry && current_field.is_some() {
                    current_text.push_str(&t);
                }
            }
            XmlToken::EndTag { local_name: name } => {
                if !in_entry {
                    continue;
                }
                match name.as_str() {
                    "entry" => {
                        papers.push(std::mem::take(&mut builder).build());
                        in_entry = false;
                        in_author = false;
                        current_field = None;
                        current_text.clear();
                    }
                    "author" => {
                        in_author = false;
                    }
                    "name" if current_field.as_deref() == Some("author_name") => {
                        builder.authors.push(std::mem::take(&mut current_text));
                        current_field = None;
                    }
                    "id" if current_field.as_deref() == Some("id") => {
                        builder.id = std::mem::take(&mut current_text);
                        current_field = None;
                    }
                    "title" if current_field.as_deref() == Some("title") => {
                        builder.title = std::mem::take(&mut current_text);
                        current_field = None;
                    }
                    "published" if current_field.as_deref() == Some("published") => {
                        builder.published = std::mem::take(&mut current_text);
                        current_field = None;
                    }
                    "summary" if current_field.as_deref() == Some("summary") => {
                        builder.summary = std::mem::take(&mut current_text);
                        current_field = None;
                    }
                    "comment" if current_field.as_deref() == Some("comment") => {
                        builder.comment = std::mem::take(&mut current_text);
                        current_field = None;
                    }
                    _ => {}
                }
            }
        }
    }

    if !saw_feed {
        return Err("invalid arXiv Atom XML: missing <feed> root element".to_string());
    }
    if in_entry {
        return Err("invalid arXiv Atom XML: unclosed <entry> element".to_string());
    }

    Ok(papers)
}

fn build_arxiv_request_url(
    api_base: &str,
    id_list: Option<&str>,
    search_query: Option<&str>,
    limit: usize,
) -> Result<url::Url, String> {
    let mut req_url = crate::validate_egress_url(api_base)?;
    req_url.set_fragment(None);
    {
        let mut pairs = req_url.query_pairs_mut();
        if let Some(ids) = id_list.filter(|s| !s.is_empty()) {
            pairs.append_pair("id_list", ids);
        }
        if let Some(q) = search_query.filter(|s| !s.is_empty()) {
            pairs.append_pair("search_query", q);
        }
        pairs.append_pair("max_results", &limit.to_string());
    }
    Ok(req_url)
}

async fn fetch_arxiv_endpoint(
    client: &reqwest::Client,
    api_base: &str,
    id_list: Option<&str>,
    search_query: Option<&str>,
    limit: usize,
) -> Result<Vec<Paper>, String> {
    let req_url = build_arxiv_request_url(api_base, id_list, search_query, limit)?;

    let resp = client
        .get(req_url.as_str())
        .header("User-Agent", format!("deepmodebot-dmb-net/{VERSION}"))
        .send()
        .await
        .map_err(|e| format!("arxiv request failed: {e}"))?;

    let status = resp.status();
    if status != reqwest::StatusCode::OK {
        return Err(format!("arxiv status {}", status.as_u16()));
    }

    let body = read_bounded_body(resp, MAX_BODY_BYTES).await?;
    let text = String::from_utf8_lossy(&body);
    parse_arxiv_xml(&text)
}

pub async fn fetch_papers(
    client: &reqwest::Client,
    api_base: &str,
    ids_csv: &str,
    query: &str,
    limit: usize,
) -> Result<Vec<Paper>, String> {
    crate::validate_egress_url(api_base)?;
    let ids = split_csv(ids_csv);
    let query_trimmed = query.trim();
    if ids.is_empty() && query_trimmed.is_empty() {
        return Err("provide --ids or --query".to_string());
    }

    // Build concurrent request plan:
    // - ID chunks (batch size 10 so single calls stay 1 request while large ID lists run concurrently)
    // - Optional search_query request (runs concurrently with ID chunks when both are provided)
    let mut specs: Vec<(usize, Option<String>, Option<String>)> = Vec::new();
    let mut order = 0usize;
    if !ids.is_empty() {
        for chunk in ids.chunks(ID_BATCH_SIZE) {
            specs.push((order, Some(chunk.join(",")), None));
            order += 1;
        }
    }
    if !query_trimmed.is_empty() {
        specs.push((order, None, Some(query_trimmed.to_string())));
    }

    if specs.len() == 1 {
        let (_, id_list, search_query) = &specs[0];
        return tokio::time::timeout(
            Duration::from_secs(20),
            fetch_arxiv_endpoint(
                client,
                api_base,
                id_list.as_deref(),
                search_query.as_deref(),
                limit,
            ),
        )
        .await
        .map_err(|_| "arxiv fetch timed out after 20s".to_string())?;
    }

    let sem = Arc::new(Semaphore::new(MAX_CONCURRENT_REQUESTS));
    let mut tasks: JoinSet<Result<(usize, Vec<Paper>), String>> = JoinSet::new();
    for (idx, id_list, search_query) in specs {
        let client = client.clone();
        let api_base = api_base.to_string();
        let sem = Arc::clone(&sem);
        tasks.spawn(async move {
            let _permit = sem
                .acquire_owned()
                .await
                .map_err(|e| format!("semaphore error: {e}"))?;
            let batch = fetch_arxiv_endpoint(
                &client,
                &api_base,
                id_list.as_deref(),
                search_query.as_deref(),
                limit,
            )
            .await?;
            Ok((idx, batch))
        });
    }

    let mut ordered_batches: Vec<(usize, Vec<Paper>)> = Vec::new();
    let collect_all = async {
        while let Some(res) = tasks.join_next().await {
            match res {
                Ok(Ok(batch)) => ordered_batches.push(batch),
                Ok(Err(e)) => return Err(e),
                Err(e) => return Err(format!("arxiv fetch task failed: {e}")),
            }
        }
        Ok(())
    };

    tokio::time::timeout(Duration::from_secs(20), collect_all)
        .await
        .map_err(|_| "arxiv fetch timed out after 20s".to_string())??;

    ordered_batches.sort_by_key(|(idx, _)| *idx);
    let mut seen = HashSet::new();
    let mut papers = Vec::new();
    for (_, batch) in ordered_batches {
        for paper in batch {
            if seen.insert(paper.id.clone()) {
                papers.push(paper);
            }
        }
    }
    Ok(papers)
}

pub fn format_papers_text(papers: &[Paper]) -> String {
    let mut buf = format!("dmb-net fetch-papers: {} paper(s)\n", papers.len());
    for p in papers {
        buf.push_str(&format!(
            "  [{}] ({}) {} — {}\n",
            p.id,
            p.date,
            p.title,
            p.authors.join(", ")
        ));
    }
    buf
}

fn has_multi_source_flag(args: &[String]) -> bool {
    const FLAGS: &[&str] = &["--sources", "--preset", "--university", "--peer-reviewed", "--since"];
    args.iter().any(|a| {
        let key = a.split('=').next().unwrap_or(a);
        FLAGS.contains(&key)
    })
}

pub async fn execute_fetch_papers(args: &[String]) -> Result<String, String> {
    if has_multi_source_flag(args) {
        return crate::research_engine::execute_research(args).await;
    }
    let parsed = parse_flags(args, &["ids", "query", "limit", "api-base"], &["json"])?;
    if parsed.help_requested {
        return Ok(
            "Usage: dmb-net fetch-papers [--ids 2106.06981,2301.05062] [--query \"reinforcement learning\"] [--sources openalex,arxiv,...] [--university \"MIT\"] [--peer-reviewed] [--since 2024] [--limit 10] [--json] [--api-base https://export.arxiv.org/api/query]\n"
                .to_string(),
        );
    }
    let ids = parsed.get_str("ids", "");
    let query = parsed.get_str("query", "");
    let limit = parsed.get_usize("limit", 10)?;
    if limit == 0 {
        return Err("limit must be >= 1".to_string());
    }
    let as_json = parsed.get_bool("json", false);
    let api_base = parsed.get_str("api-base", DEFAULT_ARXIV_API);

    if ids.trim().is_empty() && query.trim().is_empty() {
        return Err("provide --ids or --query".to_string());
    }

    crate::validate_egress_url(api_base)?;
    let client = crate::build_http_client(Duration::from_secs(18))?;

    let papers = fetch_papers(&client, api_base, ids, query, limit).await?;
    if as_json {
        let out = FetchPapersOutput {
            engine: "rust-tokio".to_string(),
            count: papers.len(),
            papers,
        };
        let mut s = serde_json::to_string_pretty(&out)
            .map_err(|e| format!("failed to encode JSON: {e}"))?;
        s.push('\n');
        Ok(s)
    } else {
        Ok(format_papers_text(&papers))
    }
}

pub async fn run_fetch_papers(args: &[String]) -> Result<(), String> {
    let output = execute_fetch_papers(args).await?;
    print!("{output}");
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_build_arxiv_request_url_handles_fragments_and_existing_query() {
        let url = build_arxiv_request_url(
            "https://export.arxiv.org/api/query?sortBy=submittedDate#section",
            Some("2106.06981"),
            None,
            5,
        )
        .expect("valid arxiv url");
        assert_eq!(url.fragment(), None);
        let pairs: Vec<(String, String)> = url.query_pairs().into_owned().collect();
        assert_eq!(
            pairs,
            vec![
                ("sortBy".to_string(), "submittedDate".to_string()),
                ("id_list".to_string(), "2106.06981".to_string()),
                ("max_results".to_string(), "5".to_string()),
            ]
        );
    }
}
