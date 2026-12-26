use dmb_gate_base::util::{normalize_rel, SKIP_DIRS};
use regex::Regex;
use serde::Serialize;
use serde_json::Value;
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

const VAGUE_LINK_TEXT: &[&str] = &["click here", "here", "read more", "learn more", "more", "link"];
const AI_BOTS: &[&str] = &[
    "OAI-SearchBot",
    "GPTBot",
    "ClaudeBot",
    "Claude-SearchBot",
    "PerplexityBot",
    "Google-Extended",
];

#[derive(Clone, Debug, Serialize, PartialEq, Eq)]
pub struct SeoFinding {
    pub file: String,
    pub severity: &'static str,
    pub rule: &'static str,
    pub message: String,
}

#[derive(Clone, Debug, Serialize, Default)]
pub struct SiteFilesMeta {
    pub has_robots_txt: bool,
    pub has_sitemap_xml: bool,
    pub has_llms_txt: bool,
}

#[derive(Clone, Debug, Serialize)]
pub struct SeoReport {
    pub ok: bool,
    pub html_files_checked: usize,
    pub errors: usize,
    pub warnings: usize,
    pub site_files: SiteFilesMeta,
    pub findings: Vec<SeoFinding>,
}

#[derive(Default)]
struct HtmlInspector {
    has_lang: bool,
    titles: Vec<String>,
    metas: Vec<BTreeMap<String, String>>,
    canonicals: Vec<String>,
    headings: Vec<(usize, String)>,
    ld_blocks: Vec<String>,
    imgs_missing_alt: usize,
    imgs_missing_dims: usize,
    vague_links: usize,
    label_fors: BTreeSet<String>,
    inputs_needing_label: Vec<(String, bool)>,
}

fn parse_attrs(raw: &str) -> BTreeMap<String, String> {
    let mut map = BTreeMap::new();
    let bytes = raw.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        while i < bytes.len() && (bytes[i].is_ascii_whitespace() || bytes[i] == b'/') {
            i += 1;
        }
        if i >= bytes.len() {
            break;
        }
        let name_start = i;
        while i < bytes.len()
            && !bytes[i].is_ascii_whitespace()
            && bytes[i] != b'='
            && bytes[i] != b'/'
            && bytes[i] != b'>'
        {
            i += 1;
        }
        if i == name_start {
            i += 1;
            continue;
        }
        let name = raw[name_start..i].to_ascii_lowercase();
        while i < bytes.len() && bytes[i].is_ascii_whitespace() {
            i += 1;
        }
        let val = if i < bytes.len() && bytes[i] == b'=' {
            i += 1;
            while i < bytes.len() && bytes[i].is_ascii_whitespace() {
                i += 1;
            }
            if i < bytes.len() && (bytes[i] == b'"' || bytes[i] == b'\'') {
                let q = bytes[i];
                i += 1;
                let vs = i;
                while i < bytes.len() && bytes[i] != q {
                    i += 1;
                }
                let s = raw[vs..i].to_string();
                if i < bytes.len() {
                    i += 1;
                }
                s
            } else if i < bytes.len() && bytes[i] == b'{' {
                // JSX expression attribute like alt={"desc"} or width={400}
                i += 1;
                let vs = i;
                let mut depth = 1usize;
                while i < bytes.len() && depth > 0 {
                    if bytes[i] == b'{' {
                        depth += 1;
                    } else if bytes[i] == b'}' {
                        depth -= 1;
                    }
                    i += 1;
                }
                let end = if depth == 0 {
                    i.saturating_sub(1)
                } else {
                    i
                };
                raw[vs..end.max(vs)]
                    .trim()
                    .trim_matches(|c| c == '"' || c == '\'')
                    .to_string()
            } else {
                let vs = i;
                while i < bytes.len() && !bytes[i].is_ascii_whitespace() && bytes[i] != b'>' {
                    i += 1;
                }
                raw[vs..i].to_string()
            }
        } else {
            String::new()
        };
        map.insert(name, val);
    }
    map
}

fn find_tag_end(text: &str, start: usize) -> Option<usize> {
    let bytes = text.as_bytes();
    let mut i = start;
    let mut quote: Option<u8> = None;
    let mut brace_depth = 0usize;
    while i < bytes.len() {
        let b = bytes[i];
        if let Some(q) = quote {
            if b == b'\\' && i + 1 < bytes.len() {
                i += 2;
                continue;
            }
            if b == q {
                quote = None;
            }
        } else if b == b'"' || b == b'\'' {
            quote = Some(b);
        } else if b == b'{' {
            brace_depth += 1;
        } else if b == b'}' {
            brace_depth = brace_depth.saturating_sub(1);
        } else if b == b'>' && brace_depth == 0 {
            return Some(i);
        }
        i += 1;
    }
    None
}

fn inspect_html(text: &str) -> HtmlInspector {
    let mut ins = HtmlInspector::default();
    let bytes = text.as_bytes();
    let mut i = 0;

    let mut in_title = false;
    let mut cur_title = String::new();
    let mut cur_heading_level: Option<usize> = None;
    let mut cur_heading_text = String::new();
    let mut in_ld_json = false;
    let mut cur_ld = String::new();
    let mut in_a = false;
    let mut cur_a_text = String::new();
    let mut cur_a_aria = String::new();

    while i < bytes.len() {
        if bytes[i] == b'<' {
            // Comment
            if text[i..].starts_with("<!--") {
                if let Some(end) = text[i + 4..].find("-->") {
                    i = i + 4 + end + 3;
                    continue;
                }
                break;
            }
            // Doctype / declaration
            if text[i..].starts_with("<!") || text[i..].starts_with("<?") {
                if let Some(end) = text[i..].find('>') {
                    i = i + end + 1;
                    continue;
                }
                break;
            }
            // Inside <script type="application/ld+json">, only look for </script>
            if in_ld_json {
                let rem = &text[i..];
                if rem.as_bytes().get(..9).is_some_and(|b| b.eq_ignore_ascii_case(b"</script>")) {
                    in_ld_json = false;
                    ins.ld_blocks.push(std::mem::take(&mut cur_ld));
                    i += 9;
                    continue;
                }
                let ch = text[i..].chars().next().expect("checked invariant");
                cur_ld.push(ch);
                i += ch.len_utf8();
                continue;
            }
            let Some(gt) = find_tag_end(text, i + 1) else {
                break;
            };
            let inner = text[i + 1..gt].trim();
            i = gt + 1;
            if inner.is_empty() {
                continue;
            }
            if let Some(end_raw) = inner.strip_prefix('/') {
                let t = end_raw
                    .split_whitespace()
                    .next()
                    .unwrap_or("")
                    .to_ascii_lowercase();
                if t == "title" && in_title {
                    in_title = false;
                    ins.titles.push(std::mem::take(&mut cur_title).trim().to_string());
                } else if matches!(t.as_str(), "h1" | "h2" | "h3" | "h4" | "h5" | "h6") {
                    if let Some(lvl) = cur_heading_level.take() {
                        let norm = cur_heading_text
                            .split_whitespace()
                            .collect::<Vec<_>>()
                            .join(" ");
                        cur_heading_text.clear();
                        ins.headings.push((lvl, norm));
                    }
                } else if t == "a" && in_a {
                    in_a = false;
                    let text_norm = cur_a_text.split_whitespace().collect::<Vec<_>>().join(" ");
                    cur_a_text.clear();
                    let label = if cur_a_aria.is_empty() {
                        text_norm
                    } else {
                        std::mem::take(&mut cur_a_aria)
                    };
                    let cleaned = label
                        .to_ascii_lowercase()
                        .trim_matches(|c: char| matches!(c, ' ' | '.' | '!' | '?' | ':' | ';'))
                        .to_string();
                    if VAGUE_LINK_TEXT.contains(&cleaned.as_str()) {
                        ins.vague_links += 1;
                    }
                }
                continue;
            }
            let self_closing = inner.ends_with('/');
            let tag_end = inner
                .find(|c: char| c.is_ascii_whitespace() || c == '/')
                .unwrap_or(inner.len());
            let tag = inner[..tag_end].to_ascii_lowercase();
            let attrs = parse_attrs(&inner[tag_end..]);
            match tag.as_str() {
                "html" => {
                    if attrs.get("lang").is_some_and(|v| !v.trim().is_empty()) {
                        ins.has_lang = true;
                    }
                }
                "title" if !self_closing => {
                    in_title = true;
                    cur_title.clear();
                }
                "meta" => ins.metas.push(attrs),
                "link" => {
                    if let Some(rel) = attrs.get("rel") {
                        if rel
                            .split_whitespace()
                            .any(|r| r.eq_ignore_ascii_case("canonical"))
                        {
                            ins.canonicals
                                .push(attrs.get("href").map(|s| s.trim().to_string()).unwrap_or_default());
                        }
                    }
                }
                "h1" | "h2" | "h3" | "h4" | "h5" | "h6" if !self_closing => {
                    cur_heading_level = tag[1..].parse::<usize>().ok();
                    cur_heading_text.clear();
                }
                "script" => {
                    if attrs
                        .get("type")
                        .is_some_and(|t| t.trim().eq_ignore_ascii_case("application/ld+json"))
                        && !self_closing
                    {
                        in_ld_json = true;
                        cur_ld.clear();
                    }
                }
                "img" => {
                    if !attrs.contains_key("alt") {
                        ins.imgs_missing_alt += 1;
                    }
                    let has_w = attrs.get("width").is_some_and(|v| !v.trim().is_empty());
                    let has_h = attrs.get("height").is_some_and(|v| !v.trim().is_empty());
                    if !(has_w && has_h) {
                        ins.imgs_missing_dims += 1;
                    }
                }
                "a" if !self_closing => {
                    in_a = true;
                    cur_a_text.clear();
                    cur_a_aria = attrs
                        .get("aria-label")
                        .map(|s| s.trim().to_string())
                        .unwrap_or_default();
                }
                "label" => {
                    let for_val = attrs
                        .get("for")
                        .or_else(|| attrs.get("htmlfor"))
                        .map(|s| s.trim())
                        .unwrap_or("");
                    if !for_val.is_empty() {
                        ins.label_fors.insert(for_val.to_string());
                    }
                }
                "input" | "select" | "textarea" => {
                    let itype = attrs
                        .get("type")
                        .map(|s| s.to_ascii_lowercase())
                        .unwrap_or_else(|| "text".to_string());
                    if !matches!(
                        itype.as_str(),
                        "hidden" | "submit" | "reset" | "button" | "image"
                    ) {
                        let has_inline = attrs.get("aria-label").is_some_and(|v| !v.trim().is_empty())
                            || attrs
                                .get("aria-labelledby")
                                .is_some_and(|v| !v.trim().is_empty());
                        let fid = attrs
                            .get("id")
                            .map(|s| s.trim().to_string())
                            .unwrap_or_default();
                        ins.inputs_needing_label.push((fid, has_inline));
                    }
                }
                _ => {}
            }
        } else {
            let next_lt = text[i..].find('<').map(|p| i + p).unwrap_or(bytes.len());
            let chunk = &text[i..next_lt];
            if in_title {
                cur_title.push_str(chunk);
            }
            if cur_heading_level.is_some() {
                cur_heading_text.push_str(chunk);
            }
            if in_ld_json {
                cur_ld.push_str(chunk);
            }
            if in_a {
                cur_a_text.push_str(chunk);
            }
            i = next_lt;
        }
    }
    ins
}

fn enrich_from_nextjs_metadata(text: &str, ins: &mut HtmlInspector) {
    static META_TITLE: OnceLock<Regex> = OnceLock::new();
    static META_DESC: OnceLock<Regex> = OnceLock::new();
    static META_OG: OnceLock<Regex> = OnceLock::new();
    if !text.contains("export const metadata") {
        return;
    }
    let title_re = META_TITLE.get_or_init(|| Regex::new(r#"\btitle\s*:\s*['"]([^'"]+)['"]"#).expect("valid regex"));
    let desc_re = META_DESC.get_or_init(|| Regex::new(r#"\bdescription\s*:\s*['"]([^'"]+)['"]"#).expect("valid regex"));
    let og_re = META_OG.get_or_init(|| Regex::new(r"\bopenGraph\s*:\s*\{").expect("valid regex"));
    if ins.titles.is_empty() {
        if let Some(cap) = title_re.captures(text) {
            ins.titles.push(cap[1].trim().to_string());
        }
    }
    if !ins
        .metas
        .iter()
        .any(|m| m.get("name").is_some_and(|n| n.eq_ignore_ascii_case("description")))
    {
        if let Some(cap) = desc_re.captures(text) {
            let mut m = BTreeMap::new();
            m.insert("name".to_string(), "description".to_string());
            m.insert("content".to_string(), cap[1].trim().to_string());
            ins.metas.push(m);
        }
    }
    if og_re.is_match(text) {
        for prop in ["og:title", "og:description", "og:image"] {
            let mut m = BTreeMap::new();
            m.insert("property".to_string(), prop.to_string());
            m.insert("content".to_string(), "metadata.openGraph".to_string());
            ins.metas.push(m);
        }
    }
}

pub fn audit_html_text(text: &str, rel: &str) -> Vec<SeoFinding> {
    let mut findings = Vec::new();
    let mut parser = inspect_html(text);
    let ext = Path::new(rel)
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();
    if matches!(ext.as_str(), "jsx" | "tsx" | "astro") {
        enrich_from_nextjs_metadata(text, &mut parser);
    }

    let mut add = |severity: &'static str, rule: &'static str, message: String| {
        findings.push(SeoFinding {
            file: rel.to_string(),
            severity,
            rule,
            message,
        });
    };

    if !parser.has_lang {
        add("error", "html-lang", "<html> is missing a non-empty lang attribute".to_string());
    }
    if parser.titles.is_empty() || parser.titles[0].is_empty() {
        add("error", "title-missing", "Missing or empty <title>".to_string());
    } else {
        let len = parser.titles[0].chars().count();
        if !(15..=70).contains(&len) {
            add(
                "warning",
                "title-length",
                format!("<title> length is {len} chars (aim for 30-60)"),
            );
        }
    }

    let desc: Vec<&str> = parser
        .metas
        .iter()
        .filter(|m| {
            m.get("name")
                .is_some_and(|n| n.eq_ignore_ascii_case("description"))
        })
        .filter_map(|m| m.get("content"))
        .map(|s| s.trim())
        .collect();
    if desc.is_empty() || desc[0].is_empty() {
        add(
            "error",
            "meta-description",
            "Missing or empty <meta name='description'>".to_string(),
        );
    } else {
        let len = desc[0].chars().count();
        if !(50..=170).contains(&len) {
            add(
                "warning",
                "meta-description-length",
                format!("Meta description is {len} chars (aim for 70-160)"),
            );
        }
    }

    let has_viewport = parser.metas.iter().any(|m| {
        m.get("name")
            .is_some_and(|n| n.eq_ignore_ascii_case("viewport"))
    });
    if !has_viewport {
        add("error", "viewport", "Missing <meta name='viewport'>".to_string());
    }

    if parser.canonicals.is_empty() {
        add("warning", "canonical-missing", "Missing <link rel='canonical'>".to_string());
    } else if parser.canonicals.len() > 1
        || (!parser.canonicals[0].starts_with("https://")
            && !parser.canonicals[0].starts_with("http://"))
    {
        add(
            "error",
            "canonical-invalid",
            format!("Invalid or duplicate canonical URL(s): {:?}", parser.canonicals),
        );
    }

    let mut og_props: BTreeMap<String, String> = BTreeMap::new();
    for m in &parser.metas {
        if let Some(prop) = m.get("property") {
            let content = m.get("content").map(|s| s.trim()).unwrap_or("");
            og_props.insert(prop.to_ascii_lowercase(), content.to_string());
        }
    }
    for req_og in ["og:title", "og:description", "og:image"] {
        if og_props.get(req_og).map_or(true, |v| v.is_empty()) {
            add("warning", "opengraph", format!("Missing OpenGraph tag {req_og}"));
        }
    }

    let h1_count = parser.headings.iter().filter(|(lvl, _)| *lvl == 1).count();
    if h1_count == 0 {
        add("error", "h1-missing", "No <h1> heading found".to_string());
    } else if h1_count > 1 {
        add(
            "warning",
            "h1-multiple",
            format!("Found {h1_count} <h1> headings; keep exactly one primary <h1>"),
        );
    }

    let mut prev_lvl = 0usize;
    for (lvl, _) in &parser.headings {
        if prev_lvl > 0 && *lvl > prev_lvl + 1 {
            add(
                "warning",
                "heading-skip",
                format!("Heading hierarchy skips from h{prev_lvl} to h{lvl}"),
            );
            break;
        }
        prev_lvl = *lvl;
    }

    if parser.imgs_missing_alt > 0 {
        add(
            "error",
            "img-alt",
            format!("{} <img> element(s) missing alt attribute", parser.imgs_missing_alt),
        );
    }
    if parser.imgs_missing_dims > 0 {
        add(
            "warning",
            "img-cls-dims",
            format!(
                "{} <img> element(s) missing explicit width/height (CLS risk)",
                parser.imgs_missing_dims
            ),
        );
    }
    if parser.vague_links > 0 {
        add(
            "warning",
            "anchor-text",
            format!(
                "{} link(s) use non-descriptive anchor text (e.g. 'click here')",
                parser.vague_links
            ),
        );
    }

    let unlabeled = parser
        .inputs_needing_label
        .iter()
        .filter(|(fid, has_aria)| !has_aria && (fid.is_empty() || !parser.label_fors.contains(fid)))
        .count();
    if unlabeled > 0 {
        add(
            "warning",
            "agentic-form-labels",
            format!("{unlabeled} form control(s) lack an associated <label for> or aria-label (breaks Agentic Browsing)"),
        );
    }

    for (idx, raw_ld) in parser.ld_blocks.iter().enumerate() {
        let block_num = idx + 1;
        let parsed = match serde_json::from_str::<Value>(raw_ld) {
            Ok(v) => v,
            Err(err) => {
                add(
                    "error",
                    "json-ld-parse",
                    format!("JSON-LD block #{block_num} failed to parse: {err}"),
                );
                continue;
            }
        };
        let items: Vec<&Value> = match &parsed {
            Value::Array(arr) => arr.iter().collect(),
            other => vec![other],
        };
        for item in items {
            let Some(obj) = item.as_object() else {
                add(
                    "error",
                    "json-ld-shape",
                    format!("JSON-LD block #{block_num} item must be an object"),
                );
                continue;
            };
            let ctx = obj
                .get("@context")
                .map(|v| match v {
                    Value::String(s) => s.clone(),
                    other => other.to_string(),
                })
                .unwrap_or_default();
            if !ctx.contains("schema.org") {
                add(
                    "error",
                    "json-ld-context",
                    format!("JSON-LD block #{block_num} missing https://schema.org @context"),
                );
            }
            let has_type = obj.get("@type").is_some_and(|v| !v.is_null() && v.as_str() != Some(""));
            let has_graph = obj.get("@graph").is_some_and(|v| !v.is_null());
            if !has_type && !has_graph {
                add(
                    "error",
                    "json-ld-type",
                    format!("JSON-LD block #{block_num} missing @type or @graph"),
                );
            }
        }
    }

    findings
}

fn audit_site_files(root: &Path, findings: &mut Vec<SeoFinding>) -> SiteFilesMeta {
    static SITEMAP_RE: OnceLock<Regex> = OnceLock::new();
    static SUMMARY_RE: OnceLock<Regex> = OnceLock::new();
    let sitemap_re = SITEMAP_RE.get_or_init(|| Regex::new(r"(?im)^Sitemap:\s*https?://").expect("valid regex"));
    let summary_re = SUMMARY_RE.get_or_init(|| Regex::new(r"(?m)^>\s+\S").expect("valid regex"));

    let mut meta = SiteFilesMeta::default();
    let robots = root.join("robots.txt");
    if robots.is_file() {
        meta.has_robots_txt = true;
        if let Ok(rtxt) = fs::read_to_string(&robots) {
            if !sitemap_re.is_match(&rtxt) {
                findings.push(SeoFinding {
                    file: "robots.txt".to_string(),
                    severity: "warning",
                    rule: "robots-sitemap",
                    message: "robots.txt does not declare a Sitemap: URL".to_string(),
                });
            }
            let low = rtxt.to_ascii_lowercase();
            if !AI_BOTS.iter().any(|b| low.contains(&b.to_ascii_lowercase())) {
                findings.push(SeoFinding {
                    file: "robots.txt".to_string(),
                    severity: "warning",
                    rule: "robots-ai-policy",
                    message: "robots.txt sets no explicit AI search/training crawler rules (e.g. OAI-SearchBot, GPTBot, ClaudeBot)".to_string(),
                });
            }
        }
    }
    if root.join("sitemap.xml").is_file() {
        meta.has_sitemap_xml = true;
    }
    let llms = root.join("llms.txt");
    if llms.is_file() {
        meta.has_llms_txt = true;
        if let Ok(raw) = fs::read_to_string(&llms) {
            let ltxt = raw.trim();
            if !ltxt.starts_with("# ") {
                findings.push(SeoFinding {
                    file: "llms.txt".to_string(),
                    severity: "error",
                    rule: "llms-txt-h1",
                    message: "llms.txt must open with a top-level '# Project Name' heading".to_string(),
                });
            }
            if !summary_re.is_match(ltxt) {
                findings.push(SeoFinding {
                    file: "llms.txt".to_string(),
                    severity: "warning",
                    rule: "llms-txt-summary",
                    message: "llms.txt should include a '> one-line summary' blockquote".to_string(),
                });
            }
            if ltxt.len() > 25_000 {
                findings.push(SeoFinding {
                    file: "llms.txt".to_string(),
                    severity: "warning",
                    rule: "llms-txt-size",
                    message: "llms.txt exceeds 25 KB; keep /llms.txt concise and put full text in /llms-full.txt".to_string(),
                });
            }
        }
    }
    meta
}

pub fn audit_target(target: &Path) -> Result<SeoReport, String> {
    if !target.exists() {
        return Err(format!("target does not exist: {}", target.display()));
    }
    let resolved = dmb_core::paths::real_path(target);
    let mut findings = Vec::new();
    let (doc_files, base, site_meta) = if resolved.is_file() {
        (
            vec![resolved.clone()],
            resolved.parent().unwrap_or(&resolved).to_path_buf(),
            SiteFilesMeta::default(),
        )
    } else {
        let candidates = dmb_gate_base::util::walk_files(&resolved, Some(&["html", "htm", "astro", "tsx", "jsx"]), SKIP_DIRS);
        let mut docs = Vec::new();
        for p in candidates {
            let name = p
                .file_name()
                .and_then(|s| s.to_str())
                .unwrap_or("")
                .to_ascii_lowercase();
            if name.ends_with("fragment.html") || name.ends_with("partial.html") {
                continue;
            }
            let Ok(text) = fs::read_to_string(&p) else {
                continue;
            };
            let head: String = text.chars().take(1536).collect();
            let head_low = head.to_ascii_lowercase();
            let ext = p.extension().and_then(|e| e.to_str()).unwrap_or("").to_ascii_lowercase();
            let is_doc = head_low.contains("<!doctype")
                || head_low.contains("<html")
                || (matches!(ext.as_str(), "tsx" | "jsx") && text.contains("export const metadata") && head_low.contains("<html"));
            if is_doc {
                docs.push(p);
            }
        }
        let sm = audit_site_files(&resolved, &mut findings);
        (docs, resolved.clone(), sm)
    };

    for df in &doc_files {
        let rel = if resolved.is_file() {
            df.file_name()
                .and_then(|s| s.to_str())
                .unwrap_or("index.html")
                .to_string()
        } else {
            normalize_rel(&base, df)
        };
        if let Ok(text) = fs::read_to_string(df) {
            findings.extend(audit_html_text(&text, &rel));
        }
    }

    let errors = findings.iter().filter(|f| f.severity == "error").count();
    let warnings = findings.iter().filter(|f| f.severity == "warning").count();
    Ok(SeoReport {
        ok: errors == 0,
        html_files_checked: doc_files.len(),
        errors,
        warnings,
        site_files: site_meta,
        findings,
    })
}

pub fn run(args: &[String]) -> ExitCode {
    if let Some(code) = dmb_gate_base::util::gate_args("seo", args, "dmb gate seo [PATH] [--root DIR] [--strict] [--json]", &["--strict", "--json"], &["--root"], 1, false, false) { return code; }
    let mut target = PathBuf::from(".");
    let mut strict = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                target = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--strict" => {
                strict = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            other if !other.starts_with('-') => {
                target = PathBuf::from(other);
                i += 1;
            }
            _ => i += 1,
        }
    }
    let mut rep = match audit_target(&target) {
        Ok(r) => r,
        Err(e) => {
            eprintln!("error: {e}");
            return ExitCode::from(2);
        }
    };
    let failed = !rep.ok || (strict && rep.warnings > 0);
    rep.ok = !failed;
    if as_json {
        println!("{}", serde_json::to_string_pretty(&rep).expect("valid json"));
    } else {
        let status = if failed { "FAIL" } else { "OK" };
        println!(
            "dmb-gate seo [{}]: {} HTML file(s), {} error(s), {} warning(s)",
            status, rep.html_files_checked, rep.errors, rep.warnings
        );
        for f in &rep.findings {
            println!(
                "  [{}] {} ({}): {}",
                f.severity.to_ascii_uppercase(),
                f.file,
                f.rule,
                f.message
            );
        }
    }
    if failed {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn validates_clean_and_broken_html_json_ld_robots_and_llms() {
        let repo = dmb_gate_base::testing::TestRepo::new("seo");
        fs::write(
            repo.0.join("index.html"),
            r#"<!doctype html>
<html lang="en">
<head>
  <title>Deepmodebot Rust Gate Engine Documentation</title>
  <meta name="description" content="Deterministic static SEO, Schema.org JSON-LD, and agentic readiness verification for web apps." />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <link rel="canonical" href="https://example.com/" />
  <meta property="og:title" content="Deepmodebot" />
  <meta property="og:description" content="Gate engine" />
  <meta property="og:image" content="https://example.com/og.png" />
  <script type="application/ld+json">{"@context":"https://schema.org","@type":"WebSite","name":"Deepmodebot"}</script>
</head>
<body>
  <h1>Deepmodebot</h1>
  <h2>Overview</h2>
  <img src="hero.png" alt="Hero diagram" width="800" height="450" />
  <a href="/docs">Read documentation</a>
  <label for="q">Search</label><input id="q" type="text" />
</body>
</html>"#,
        )
        .unwrap();
        fs::write(
            repo.0.join("robots.txt"),
            "User-agent: OAI-SearchBot\nAllow: /\nSitemap: https://example.com/sitemap.xml\n",
        )
        .unwrap();
        fs::write(
            repo.0.join("llms.txt"),
            "# Deepmodebot\n\n> Deterministic Rust gate engine.\n",
        )
        .unwrap();

        let clean = audit_target(&repo.0).unwrap();
        assert!(clean.ok, "expected clean SEO: {:?}", clean.findings);
        assert_eq!(clean.warnings, 0);
        assert!(clean.site_files.has_robots_txt);
        assert!(clean.site_files.has_llms_txt);

        fs::write(
            repo.0.join("bad.html"),
            r#"<!doctype html><html><head><script type="application/ld+json">{bad</script></head><body><h3>Skip</h3><img src="x.png" /><a href="/a">click here</a><input type="text" /></body></html>"#,
        )
        .unwrap();
        fs::write(repo.0.join("llms.txt"), "Missing heading").unwrap();
        let bad = audit_target(&repo.0).unwrap();
        assert!(!bad.ok);
        let rules: Vec<&str> = bad.findings.iter().map(|f| f.rule).collect();
        for expected in [
            "html-lang",
            "title-missing",
            "meta-description",
            "viewport",
            "h1-missing",
            "img-alt",
            "anchor-text",
            "agentic-form-labels",
            "json-ld-parse",
            "llms-txt-h1",
        ] {
            assert!(rules.contains(&expected), "missing {expected} in {rules:?}");
        }
    }

    #[test]
    fn json_ld_with_multibyte_utf8_near_lt_does_not_panic() {
        let html = r#"<!doctype html><html lang="en"><head><title>UTF-8 JSON-LD Boundary Test Page</title><meta name="description" content="Verifies UTF-8 char-boundary safety inside JSON-LD script tags." /><meta name="viewport" content="width=device-width, initial-scale=1" /><script type="application/ld+json">{"@context":"https://schema.org","@type":"Thing","name":"<1234567é"}</script></head><body><h1>Title</h1></body></html>"#;
        let ins = inspect_html(html);
        assert_eq!(ins.ld_blocks.len(), 1);
        assert!(ins.ld_blocks[0].contains("<1234567é"));
    }

    #[test]
    fn parse_attrs_handles_unclosed_jsx_brace_and_multibyte_utf8_without_panic() {
        let attrs = parse_attrs("alt={");
        assert_eq!(attrs.get("alt").map(String::as_str), Some(""));
        let attrs_utf8 = parse_attrs("alt={café");
        assert_eq!(attrs_utf8.get("alt").map(String::as_str), Some("café"));
        let attrs_closed = parse_attrs("alt={\"hero\"} width={400}");
        assert_eq!(attrs_closed.get("alt").map(String::as_str), Some("hero"));
        assert_eq!(attrs_closed.get("width").map(String::as_str), Some("400"));
    }
}
