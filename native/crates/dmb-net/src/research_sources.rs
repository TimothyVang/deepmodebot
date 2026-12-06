use std::collections::BTreeMap;
use std::sync::OnceLock;

use serde::{Deserialize, Serialize};

use crate::flags::parse_flags;

const SOURCES_JSON: &str =
    include_str!("../../../../plugins/deepmodebot/skills/deepmodebot/assets/research-sources.json");

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct ResearchSource {
    pub id: String,
    pub name: String,
    pub domain: String,
    pub kind: String,
    pub url: String,
    pub access: String,
    #[serde(default)]
    pub adapter: Option<String>,
    pub peer_reviewed: String,
    pub university_filter: bool,
    pub auth_required: bool,
    #[serde(default)]
    pub topics: Vec<String>,
    #[serde(default)]
    pub notes: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct SourceCatalog {
    #[serde(rename = "schemaVersion")]
    pub schema_version: u32,
    pub reviewed: String,
    pub scope: String,
    #[serde(default)]
    pub presets: BTreeMap<String, Vec<String>>,
    pub sources: Vec<ResearchSource>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct SourcesOutput {
    pub engine: String,
    pub reviewed: String,
    pub total_catalog: usize,
    pub live_adapters: usize,
    pub matched: usize,
    pub domains: BTreeMap<String, usize>,
    pub presets: BTreeMap<String, Vec<String>>,
    pub sources: Vec<ResearchSource>,
}

pub fn load_catalog() -> &'static SourceCatalog {
    static CATALOG: OnceLock<SourceCatalog> = OnceLock::new();
    CATALOG.get_or_init(|| {
        serde_json::from_str(SOURCES_JSON).expect("embedded research-sources.json must be valid")
    })
}

pub fn preset_adapters(name: &str) -> Option<&'static [String]> {
    let key = name.trim().to_ascii_lowercase();
    load_catalog().presets.get(&key).map(Vec::as_slice)
}

pub fn all_adapter_names() -> Vec<&'static str> {
    let mut names: Vec<&'static str> = load_catalog()
        .sources
        .iter()
        .filter_map(|s| s.adapter.as_deref())
        .collect();
    names.sort_unstable();
    names.dedup();
    names
}

fn source_matches_query(src: &ResearchSource, terms: &[String]) -> bool {
    if terms.is_empty() {
        return true;
    }
    let haystack = format!(
        "{} {} {} {} {} {}",
        src.id,
        src.name,
        src.domain,
        src.kind,
        src.topics.join(" "),
        src.notes
    )
    .to_ascii_lowercase();
    terms.iter().all(|t| haystack.contains(t.as_str()))
}

pub struct SourceFilter<'a> {
    pub domain: &'a str,
    pub query: &'a str,
    pub university_only: bool,
    pub live_only: bool,
    pub peer_reviewed_only: bool,
    pub limit: usize,
}

pub fn filter_sources(filter: &SourceFilter<'_>) -> SourcesOutput {
    let cat = load_catalog();
    let domain_lc = filter.domain.trim().to_ascii_lowercase();
    let terms: Vec<String> = filter
        .query
        .split_whitespace()
        .map(str::to_ascii_lowercase)
        .collect();

    let mut domains = BTreeMap::new();
    let mut live_adapters = 0usize;
    for s in &cat.sources {
        *domains.entry(s.domain.clone()).or_insert(0) += 1;
        if s.adapter.is_some() {
            live_adapters += 1;
        }
    }

    let mut matched: Vec<ResearchSource> = cat
        .sources
        .iter()
        .filter(|s| domain_lc.is_empty() || s.domain.eq_ignore_ascii_case(&domain_lc))
        .filter(|s| !filter.university_only || s.university_filter)
        .filter(|s| !filter.live_only || s.adapter.is_some())
        .filter(|s| !filter.peer_reviewed_only || s.peer_reviewed == "yes")
        .filter(|s| source_matches_query(s, &terms))
        .cloned()
        .collect();

    let matched_count = matched.len();
    if filter.limit > 0 && matched.len() > filter.limit {
        matched.truncate(filter.limit);
    }

    SourcesOutput {
        engine: "rust-catalog".to_string(),
        reviewed: cat.reviewed.clone(),
        total_catalog: cat.sources.len(),
        live_adapters,
        matched: matched_count,
        domains,
        presets: cat.presets.clone(),
        sources: matched,
    }
}

pub fn format_sources_text(out: &SourcesOutput) -> String {
    let mut buf = format!(
        "dmb-net sources: {}/{} matched ({} live Rust adapters, reviewed {})\n",
        out.matched, out.total_catalog, out.live_adapters, out.reviewed
    );
    for s in &out.sources {
        let mode = s.adapter.as_deref().unwrap_or(s.access.as_str());
        let uni = if s.university_filter { " [uni]" } else { "" };
        buf.push_str(&format!(
            "  [{id}] ({domain} | {mode} | peer:{peer}{uni}) {name} — {url}\n",
            id = s.id,
            domain = s.domain,
            mode = mode,
            peer = s.peer_reviewed,
            uni = uni,
            name = s.name,
            url = s.url
        ));
    }
    buf
}

pub fn execute_sources(args: &[String]) -> Result<String, String> {
    let parsed = parse_flags(
        args,
        &["domain", "query", "limit"],
        &["json", "university-only", "live-only", "peer-reviewed-only"],
    )?;
    if parsed.help_requested {
        return Ok(
            "Usage: dmb-net sources [--domain academic-graph|university-repo|cs-ai|biomed-clinical|econ-social-edu|physical-earth-data|standards-rfc|security-cve|packages-code|gov-legal-patents|research-labs|practitioner-web] [--query \"terms\"] [--university-only] [--live-only] [--peer-reviewed-only] [--limit 0] [--json]\n"
                .to_string(),
        );
    }

    let filter = SourceFilter {
        domain: parsed.get_str("domain", ""),
        query: parsed.get_str("query", ""),
        university_only: parsed.get_bool("university-only", false),
        live_only: parsed.get_bool("live-only", false),
        peer_reviewed_only: parsed.get_bool("peer-reviewed-only", false),
        limit: parsed.get_usize("limit", 0)?,
    };
    let out = filter_sources(&filter);
    if parsed.get_bool("json", false) {
        let mut s = serde_json::to_string_pretty(&out)
            .map_err(|e| format!("failed to encode JSON: {e}"))?;
        s.push('\n');
        Ok(s)
    } else {
        Ok(format_sources_text(&out))
    }
}

pub async fn run_sources(args: &[String]) -> Result<(), String> {
    let output = execute_sources(args)?;
    print!("{output}");
    Ok(())
}
