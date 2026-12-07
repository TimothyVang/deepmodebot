use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs;
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;
use std::time::Duration;

use chrono::NaiveDate;
use dmb_core::crypto::sha256_hex;
use dmb_core::paths::{atomic_write_text, inside, real_path};
use regex::Regex;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use url::Url;

pub const USER_AGENT: &str = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36";
pub const EXIT_OK: u8 = 0;
pub const EXIT_ERR: u8 = 1;
pub const EXIT_BLOCKED: u8 = 3;

const CANVAS_HOSTS: &[&str] = &[
    "tldraw.com",
    "excalidraw.com",
    "figma.com",
    "miro.com",
    "whimsical.com",
];
const SLIDE_HOSTS: &[&str] = &[
    "speakerdeck.com",
    "slides.com",
    "slideshare.net",
    "docs.google.com",
];
const PAPER_HOSTS: &[&str] = &[
    "arxiv.org",
    "openreview.net",
    "aclanthology.org",
    "semanticscholar.org",
    "huggingface.co",
];
const PODCAST_HOSTS: &[&str] = &[
    "podcasts.apple.com",
    "open.spotify.com",
    "overcast.fm",
    "transistor.fm",
    "simplecast.com",
    "buzzsprout.com",
];
const SOCIAL_HOSTS: &[&str] = &[
    "x.com",
    "twitter.com",
    "linkedin.com",
    "bsky.app",
    "threads.net",
    "discord.gg",
    "discord.com",
];
const IGNORE_HOSTS: &[&str] = &[
    "youtube.com",
    "www.youtube.com",
    "youtu.be",
    "m.youtube.com",
    "i.ytimg.com",
    "yt3.ggpht.com",
];

struct ScrapePatterns {
    video_id: Regex,
    url_re: Regex,
    chapter_line: Regex,
    meta_tag: Regex,
    title_tag: Regex,
    non_slug: Regex,
    digits: Regex,
    iso_date: Regex,
    month_date: Regex,
    xml_entry: Regex,
    xml_tag: Regex,
}

fn spats() -> &'static ScrapePatterns {
    static P: OnceLock<ScrapePatterns> = OnceLock::new();
    P.get_or_init(|| ScrapePatterns {
        video_id: Regex::new(r"^[A-Za-z0-9_-]{11}$").expect("valid regex"),
        url_re: Regex::new(r#"https?://[^\s<>()"'\]\\]+"#).expect("valid regex"),
        chapter_line: Regex::new(
            r"(?m)^\s*(?:[-*•]\s*)?((?:\d{1,2}:)?\d{1,2}:\d{2})\s*(?:[-–—:|]\s*|\s+)(.+?)\s*$",
        )
        .expect("valid regex"),
        meta_tag: Regex::new(
            r#"(?i)<meta\b[^>]*(?:name|property)=["']([^"']+)["'][^>]*content=["']([^"']*)["']|<meta\b[^>]*content=["']([^"']*)["'][^>]*(?:name|property)=["']([^"']+)["']"#,
        )
        .expect("valid regex"),
        title_tag: Regex::new(r"(?is)<title[^>]*>(.*?)</title>").expect("valid regex"),
        non_slug: Regex::new(r"[^a-z0-9]+").expect("valid regex"),
        digits: Regex::new(r"\d+").expect("valid regex"),
        iso_date: Regex::new(r"(\d{4}-\d{2}-\d{2})").expect("valid regex"),
        month_date: Regex::new(r"(?i)(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)[a-z]*\s+(\d{1,2}),?\s+(\d{4})").expect("valid regex"),
        xml_entry: Regex::new(r"(?s)<entry>(.*?)</entry>").expect("valid regex"),
        xml_tag: Regex::new(r"(?s)<(?:[a-z0-9_]+:)?([a-zA-Z0-9_]+)(?:\s[^>]*)?>(.*?)</(?:[a-z0-9_]+:)?[a-zA-Z0-9_]+>").expect("valid regex"),
    })
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct BlockedPayload {
    pub state: String,
    pub observed_utc: String,
    pub source_url: Option<String>,
    pub http_status: Option<u16>,
    pub reason: String,
    pub evidence: String,
    pub action: String,
}

#[derive(Debug, Clone)]
pub enum ScrapeError {
    Blocked(BlockedPayload),
    Other(String),
}

impl std::fmt::Display for ScrapeError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::Blocked(p) => write!(f, "{} ({})", p.reason, p.evidence),
            Self::Other(s) => write!(f, "{s}"),
        }
    }
}

pub fn redact_secrets(text: &str) -> String {
    let mut out = text.to_string();
    for key in ["YOUTUBE_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"] {
        if let Ok(val) = std::env::var(key) {
            if val.len() >= 6 {
                out = out.replace(&val, "<REDACTED>");
            }
        }
    }
    out
}

pub fn parse_video_id(value: &str) -> Result<String, String> {
    let s = value.trim();
    if spats().video_id.is_match(s) {
        return Ok(s.to_string());
    }
    let parsed = Url::parse(s).map_err(|_| format!("Could not extract YouTube video ID from: {value}"))?;
    let host = parsed.host_str().unwrap_or("").to_ascii_lowercase();
    if host == "youtu.be" || host == "www.youtu.be" {
        if let Some(cand) = parsed.path().trim_start_matches('/').split('/').next() {
            if spats().video_id.is_match(cand) {
                return Ok(cand.to_string());
            }
        }
    }
    if host.contains("youtube.com") {
        for (k, v) in parsed.query_pairs() {
            if k == "v" && spats().video_id.is_match(&v) {
                return Ok(v.into_owned());
            }
        }
        let parts: Vec<&str> = parsed.path().split('/').filter(|p| !p.is_empty()).collect();
        if parts.len() >= 2
            && matches!(parts[0], "shorts" | "live" | "embed" | "v")
            && spats().video_id.is_match(parts[1])
        {
            return Ok(parts[1].to_string());
        }
    }
    Err(format!("Could not extract YouTube video ID from: {value}"))
}

pub fn unwrap_youtube_redirect(raw: &str) -> String {
    let cleaned = raw
        .trim()
        .trim_end_matches(&['.', ',', ';', ':', '!', '?', ')', '"', '\''][..]);
    if let Ok(parsed) = Url::parse(cleaned) {
        let host = parsed.host_str().unwrap_or("").to_ascii_lowercase();
        if host.ends_with("youtube.com") && parsed.path() == "/redirect" {
            for (k, v) in parsed.query_pairs() {
                if k == "q" && !v.is_empty() {
                    return v
                        .trim_end_matches(&['.', ',', ';', ':', '!', '?', ')', '"', '\''][..])
                        .to_string();
                }
            }
        }
    }
    cleaned.to_string()
}

fn host_matches(host: &str, list: &[&str]) -> bool {
    list.iter()
        .any(|h| host == *h || host.ends_with(&format!(".{h}")))
}

pub fn classify_url(url: &str) -> Option<&'static str> {
    let parsed = Url::parse(url).ok()?;
    let host = parsed.host_str()?.to_ascii_lowercase();
    let path = parsed.path().to_ascii_lowercase();
    if host.is_empty() || host_matches(&host, IGNORE_HOSTS) {
        return None;
    }
    if matches!(
        host.as_str(),
        "github.com" | "www.github.com" | "gist.github.com" | "gitlab.com"
    ) {
        return Some("github");
    }
    if host_matches(&host, CANVAS_HOSTS) {
        return Some("canvas");
    }
    if host_matches(&host, SLIDE_HOSTS)
        || path.ends_with(".pdf")
        || path.ends_with(".pptx")
        || path.ends_with(".key")
    {
        if host == "docs.google.com" && !path.contains("/presentation/") {
            return Some("docs_or_web");
        }
        return Some("slides");
    }
    if host_matches(&host, PAPER_HOSTS) {
        return Some("paper");
    }
    if host_matches(&host, PODCAST_HOSTS) {
        return Some("podcast");
    }
    if host_matches(&host, SOCIAL_HOSTS) {
        return Some("social");
    }
    Some("docs_or_web")
}

pub fn extract_companion_links(
    texts: &[&str],
    extra_urls: &[String],
) -> BTreeMap<String, Vec<String>> {
    let mut buckets: BTreeMap<String, Vec<String>> = BTreeMap::new();
    let mut seen: HashSet<String> = HashSet::new();
    let mut candidates: Vec<String> = extra_urls.to_vec();
    for blob in texts {
        for m in spats().url_re.find_iter(blob) {
            candidates.push(m.as_str().to_string());
        }
    }
    for raw in candidates {
        let u = unwrap_youtube_redirect(&raw);
        if !seen.insert(u.clone()) {
            continue;
        }
        if let Some(bucket) = classify_url(&u) {
            buckets.entry(bucket.to_string()).or_default().push(u);
        }
    }
    buckets
}

pub fn parse_timestamp_seconds(ts: &str) -> Option<u64> {
    let parts: Vec<&str> = ts.trim().split(':').collect();
    if parts.len() != 2 && parts.len() != 3 {
        return None;
    }
    let nums: Vec<u64> = parts.iter().map(|p| p.parse::<u64>().ok()).collect::<Option<_>>()?;
    if nums.len() == 2 {
        Some(nums[0] * 60 + nums[1])
    } else {
        Some(nums[0] * 3600 + nums[1] * 60 + nums[2])
    }
}

pub fn format_mmss(secs: u64) -> String {
    let h = secs / 3600;
    let m = (secs % 3600) / 60;
    let s = secs % 60;
    if h > 0 {
        format!("{h}:{m:02}:{s:02}")
    } else {
        format!("{m}:{s:02}")
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct Chapter {
    pub time: String,
    pub start_seconds: Option<u64>,
    pub title: String,
}

pub fn parse_chapters_from_description(description: &str) -> Vec<Chapter> {
    let mut chapters = Vec::new();
    let mut seen = HashSet::new();
    for caps in spats().chapter_line.captures_iter(description) {
        let ts = caps[1].to_string();
        let title = caps[2].trim().to_string();
        if seen.insert((ts.clone(), title.clone())) {
            chapters.push(Chapter {
                start_seconds: parse_timestamp_seconds(&ts),
                time: ts,
                title,
            });
        }
    }
    chapters
}

pub fn static_thumbnail_urls(video_id: &str) -> BTreeMap<String, String> {
    let base = format!("https://i.ytimg.com/vi/{video_id}");
    let mut m = BTreeMap::new();
    m.insert("maxres".into(), format!("{base}/maxresdefault.jpg"));
    m.insert("sd".into(), format!("{base}/sddefault.jpg"));
    m.insert("hq".into(), format!("{base}/hqdefault.jpg"));
    m.insert("keyframe_1".into(), format!("{base}/hq1.jpg"));
    m.insert("keyframe_2".into(), format!("{base}/hq2.jpg"));
    m.insert("keyframe_3".into(), format!("{base}/hq3.jpg"));
    m
}

pub fn extract_json_var(html: &str, var_name: &str) -> Option<Value> {
    let pat = Regex::new(&format!(
        r#"(?:var |window\["){}(?:"\])?\s*=\s*"#,
        regex::escape(var_name)
    ))
    .ok()?;
    let m = pat.find(html)?;
    let rest = &html[m.end()..];
    let mut de = serde_json::Deserializer::from_str(rest);
    de.disable_recursion_limit();
    let mut stream = de.into_iter::<Value>();
    let val = stream.next()?.ok()?;
    if val.is_object() {
        Some(val)
    } else {
        None
    }
}

pub fn yt_text(node: &Value) -> Option<String> {
    if node.is_null() {
        return None;
    }
    if let Some(s) = node.as_str() {
        return Some(s.to_string());
    }
    if let Some(s) = node.get("simpleText").and_then(Value::as_str) {
        return Some(s.to_string());
    }
    if let Some(runs) = node.get("runs").and_then(Value::as_array) {
        let joined: String = runs
            .iter()
            .filter_map(|r| r.get("text").and_then(Value::as_str))
            .collect();
        if !joined.is_empty() {
            return Some(joined);
        }
    }
    None
}

pub fn walk_key<'a>(obj: &'a Value, key: &str, out: &mut Vec<&'a Value>) {
    match obj {
        Value::Object(map) => {
            for (k, v) in map {
                if k == key {
                    out.push(v);
                }
                walk_key(v, key, out);
            }
        }
        Value::Array(arr) => {
            for v in arr {
                walk_key(v, key, out);
            }
        }
        _ => {}
    }
}

pub fn parse_watch_html(vid: &str, html: &str) -> Result<Value, ScrapeError> {
    if !html.contains("ytInitialData")
        && (html.contains("LOGIN_REQUIRED") || html.contains("Sign in to confirm"))
    {
        return Err(ScrapeError::Blocked(BlockedPayload {
            state: "blocked".into(),
            observed_utc: dmb_core::time::now_iso8601(),
            source_url: Some(format!("https://www.youtube.com/watch?v={vid}&hl=en")),
            http_status: Some(200),
            reason: "bot_or_login_wall".into(),
            evidence: "bot_or_login_wall (stopped immediately without retry)".into(),
            action: "Stopped immediately without retry. Record blocked.json and wait for user clearance.".into(),
        }));
    }

    let initial = extract_json_var(html, "ytInitialData");
    let player = extract_json_var(html, "ytInitialPlayerResponse");

    // Fallback HTML <meta> tags if ytInitialData is absent
    let mut meta_map: HashMap<String, String> = HashMap::new();
    for caps in spats().meta_tag.captures_iter(html) {
        let (k, v) = if caps.get(1).is_some() {
            (&caps[1], &caps[2])
        } else {
            (&caps[4], &caps[3])
        };
        meta_map.insert(k.to_ascii_lowercase(), crate::pr_thread::unescape_html(v));
    }

    if initial.is_none() && player.is_none() && meta_map.is_empty() {
        return Err(ScrapeError::Other("no ytInitialData or HTML meta found".into()));
    }

    let mut title: Option<String> = None;
    let mut date_text: Option<String> = None;
    let mut views_text: Option<String> = None;
    let mut likes: Option<Value> = None;
    let mut description: Option<String> = None;
    let mut channel_name: Option<String> = None;
    let mut length_seconds: Option<u64> = None;
    let mut chapters: Vec<Chapter> = Vec::new();
    let mut has_captions = false;

    if let Some(ref d) = initial {
        let cs = d
            .pointer("/contents/twoColumnWatchNextResults/results/results/contents")
            .and_then(Value::as_array);
        if let Some(arr) = cs {
            if let Some(prim) = arr
                .iter()
                .find_map(|c| c.get("videoPrimaryInfoRenderer"))
            {
                title = yt_text(prim.get("title").unwrap_or(&Value::Null));
                date_text = yt_text(prim.get("dateText").unwrap_or(&Value::Null));
                views_text = prim
                    .pointer("/viewCount/videoViewCountRenderer/viewCount")
                    .and_then(yt_text);
                let mut like_hits = Vec::new();
                walk_key(prim, "likeCountIfLikedNumber", &mut like_hits);
                likes = like_hits.first().cloned().cloned();
            }
            if let Some(sec) = arr
                .iter()
                .find_map(|c| c.get("videoSecondaryInfoRenderer"))
            {
                description = sec
                    .pointer("/attributedDescription/content")
                    .and_then(Value::as_str)
                    .map(String::from);
                channel_name = sec
                    .pointer("/owner/videoOwnerRenderer/title")
                    .and_then(yt_text);
            }
        }
        let mut markers = Vec::new();
        walk_key(d, "macroMarkersListItemRenderer", &mut markers);
        let mut seen = HashSet::new();
        for mm in markers {
            let t = mm.get("timeDescription").and_then(yt_text).unwrap_or_default();
            let ti = mm.get("title").and_then(yt_text).unwrap_or_default();
            if !t.is_empty() && seen.insert((t.clone(), ti.clone())) {
                chapters.push(Chapter {
                    start_seconds: parse_timestamp_seconds(&t),
                    time: t,
                    title: ti,
                });
            }
        }
    }

    if let Some(ref pr) = player {
        if title.is_none() {
            title = pr
                .pointer("/videoDetails/title")
                .and_then(Value::as_str)
                .map(String::from);
        }
        if channel_name.is_none() {
            channel_name = pr
                .pointer("/videoDetails/author")
                .and_then(Value::as_str)
                .map(String::from);
        }
        if description.is_none() {
            description = pr
                .pointer("/videoDetails/shortDescription")
                .and_then(Value::as_str)
                .map(String::from);
        }
        length_seconds = pr
            .pointer("/videoDetails/lengthSeconds")
            .and_then(Value::as_str)
            .and_then(|s| s.parse::<u64>().ok());
        has_captions = pr
            .pointer("/captions/playerCaptionsTracklistRenderer/captionTracks")
            .and_then(Value::as_array)
            .is_some_and(|a| !a.is_empty());
    }

    if title.is_none() {
        title = meta_map
            .get("og:title")
            .or_else(|| meta_map.get("title"))
            .cloned()
            .or_else(|| {
                spats()
                    .title_tag
                    .captures(html)
                    .map(|c| crate::pr_thread::unescape_html(c[1].trim()))
            });
    }
    if description.is_none() {
        description = meta_map
            .get("og:description")
            .or_else(|| meta_map.get("description"))
            .cloned();
    }
    if chapters.is_empty() {
        if let Some(ref desc) = description {
            chapters = parse_chapters_from_description(desc);
        }
    }
    let desc_ref = description.as_deref().unwrap_or("");
    let companion_links = extract_companion_links(&[desc_ref], &[]);

    Ok(json!({
        "id": vid,
        "url": format!("https://www.youtube.com/watch?v={vid}"),
        "state": "ok",
        "source_tier": "tier2_watch_html",
        "title": title,
        "channel_name": channel_name,
        "date": date_text,
        "date_text": date_text,
        "views_text": views_text,
        "likes": likes,
        "length_seconds": length_seconds,
        "description": description,
        "chapters": chapters,
        "has_captions": has_captions,
        "companion_links": companion_links,
        "thumbnails": static_thumbnail_urls(vid),
        "observed_utc": dmb_core::time::now_iso8601(),
    }))
}

pub fn parse_channel_tab_html(html: &str, tab: &str, source_url: &str) -> Result<Value, String> {
    let data = extract_json_var(html, "ytInitialData")
        .ok_or_else(|| "no ytInitialData in channel tab HTML".to_string())?;
    let channel_id = data
        .pointer("/metadata/channelMetadataRenderer/externalId")
        .and_then(Value::as_str)
        .unwrap_or("");
    let channel_title = data
        .pointer("/metadata/channelMetadataRenderer/title")
        .and_then(Value::as_str)
        .unwrap_or("");

    let tabs = data
        .pointer("/contents/twoColumnBrowseResultsRenderer/tabs")
        .and_then(Value::as_array)
        .cloned()
        .unwrap_or_default();
    let expected_suffix = format!("/{}", tab.to_ascii_lowercase());
    let mut tab_verified = false;
    let mut selected_tab: Option<&Value> = None;

    for t in &tabs {
        if let Some(tr) = t.get("tabRenderer") {
            let selected = tr.get("selected").and_then(Value::as_bool).unwrap_or(false);
            let url = tr
                .pointer("/endpoint/commandMetadata/webCommandMetadata/url")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_ascii_lowercase();
            let title_low = tr
                .get("title")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_ascii_lowercase();
            if selected {
                selected_tab = Some(tr);
                if url.ends_with(&expected_suffix) || title_low == tab.to_ascii_lowercase() {
                    tab_verified = true;
                }
            }
        }
    }

    let mut extracted = Vec::new();
    if let Some(tr) = selected_tab {
        let mut lockups = Vec::new();
        walk_key(tr, "lockupViewModel", &mut lockups);
        for lv in lockups {
            let Some(cid) = lv.get("contentId").and_then(Value::as_str) else {
                continue;
            };
            if !spats().video_id.is_match(cid) {
                continue;
            }
            let title = lv
                .pointer("/metadata/lockupMetadataViewModel/title/content")
                .and_then(Value::as_str)
                .unwrap_or("");
            let mut badges = Vec::new();
            walk_key(lv, "thumbnailBadgeViewModel", &mut badges);
            let dur = badges
                .iter()
                .find_map(|b| b.get("text").and_then(Value::as_str))
                .unwrap_or("");
            extracted.push(json!({
                "id": cid,
                "title": title,
                "duration_text": dur,
                "url": format!("https://www.youtube.com/watch?v={cid}"),
            }));
        }
        let mut vids = Vec::new();
        walk_key(tr, "videoRenderer", &mut vids);
        let seen_ids: HashSet<String> = extracted
            .iter()
            .filter_map(|v| v.get("id").and_then(Value::as_str).map(String::from))
            .collect();
        for vr in vids {
            let Some(vid) = vr.get("videoId").and_then(Value::as_str) else {
                continue;
            };
            if seen_ids.contains(vid) || !spats().video_id.is_match(vid) {
                continue;
            }
            let title = vr.get("title").and_then(yt_text).unwrap_or_default();
            let dur = vr.get("lengthText").and_then(yt_text).unwrap_or_default();
            extracted.push(json!({
                "id": vid,
                "title": title,
                "duration_text": dur,
                "url": format!("https://www.youtube.com/watch?v={vid}"),
            }));
        }
    }

    let (items, unverified_fallback_count) = if tab_verified {
        (extracted, 0usize)
    } else {
        (Vec::new(), extracted.len())
    };

    Ok(json!({
        "channel_id": channel_id,
        "channel_title": channel_title,
        "tab": tab,
        "source_url": source_url,
        "tab_verified": tab_verified,
        "items": items,
        "unverified_fallback_count": unverified_fallback_count,
        "observed_utc": dmb_core::time::now_iso8601(),
    }))
}

pub fn parse_atom_feed(xml: &str) -> Value {
    let mut entries = Vec::new();
    for caps in spats().xml_entry.captures_iter(xml) {
        let block = &caps[1];
        let mut fields: HashMap<String, String> = HashMap::new();
        for tcaps in spats().xml_tag.captures_iter(block) {
            fields
                .entry(tcaps[1].to_string())
                .or_insert_with(|| crate::pr_thread::unescape_html(tcaps[2].trim()));
        }
        if let Some(vid) = fields.get("videoId") {
            entries.push(json!({
                "id": vid,
                "title": fields.get("title"),
                "published": fields.get("published"),
                "updated": fields.get("updated"),
                "description": fields.get("description"),
                "url": format!("https://www.youtube.com/watch?v={vid}"),
            }));
        }
    }
    json!({
        "state": "ok",
        "source_tier": "tier0_atom_feed",
        "count": entries.len(),
        "items": entries,
        "observed_utc": dmb_core::time::now_iso8601(),
    })
}

pub fn slugify(text: &str) -> String {
    let lower = text.to_ascii_lowercase();
    let slug = spats().non_slug.replace_all(&lower, "-");
    let trimmed = slug.trim_matches('-');
    let cut: String = trimmed.chars().take(60).collect();
    if cut.is_empty() {
        "video".to_string()
    } else {
        cut
    }
}

pub fn parse_iso_date(rec: &Value) -> String {
    for key in ["published", "published_at", "date", "date_text"] {
        let Some(raw) = rec.get(key).and_then(Value::as_str) else {
            continue;
        };
        if let Some(caps) = spats().iso_date.captures(raw) {
            return caps[1].to_string();
        }
        if let Some(caps) = spats().month_date.captures(raw) {
            let mon = match caps[1].to_ascii_lowercase().as_str() {
                "jan" => 1,
                "feb" => 2,
                "mar" => 3,
                "apr" => 4,
                "may" => 5,
                "jun" => 6,
                "jul" => 7,
                "aug" => 8,
                "sep" => 9,
                "oct" => 10,
                "nov" => 11,
                "dec" => 12,
                _ => 0,
            };
            if let (Ok(day), Ok(year)) = (caps[2].parse::<u32>(), caps[3].parse::<i32>()) {
                if let Some(d) = NaiveDate::from_ymd_opt(year, mon, day) {
                    return d.format("%Y-%m-%d").to_string();
                }
            }
        }
    }
    String::new()
}

pub fn parse_views_int(rec: &Value) -> String {
    if let Some(n) = rec.get("views").and_then(Value::as_u64) {
        return n.to_string();
    }
    if let Some(s) = rec.get("views_text").and_then(Value::as_str) {
        let joined: String = spats()
            .digits
            .find_iter(s)
            .map(|m| m.as_str())
            .collect();
        if !joined.is_empty() {
            return joined;
        }
    }
    String::new()
}

fn csv_escape(field: &str) -> String {
    if field.contains(',') || field.contains('"') || field.contains('\n') || field.contains('\r') {
        format!("\"{}\"", field.replace('"', "\"\""))
    } else {
        field.to_string()
    }
}
pub fn validate_video_id(vid: &str) -> Result<&str, String> {
    if spats().video_id.is_match(vid) {
        Ok(vid)
    } else {
        Err(format!(
            "invalid video_id {vid:?}: expected 11-char [A-Za-z0-9_-] YouTube ID"
        ))
    }
}

pub fn render_items(
    items_path: &Path,
    out_dir: &Path,
    transcripts_dir: Option<&Path>,
    diagrams_dir: Option<&Path>,
) -> Result<Value, String> {
    let raw = fs::read_to_string(items_path)
        .map_err(|e| format!("failed reading {}: {e}", items_path.display()))?;
    let mut raw_records: Vec<Value> = Vec::new();
    let trimmed = raw.trim();
    if trimmed.starts_with('{') {
        if let Ok(v) = serde_json::from_str::<Value>(trimmed) {
            if let Some(arr) = v.get("items").and_then(Value::as_array) {
                raw_records.extend(arr.iter().cloned());
            } else {
                raw_records.push(v);
            }
        } else {
            for line in raw.lines() {
                let l = line.trim();
                if l.is_empty() {
                    continue;
                }
                if let Ok(v) = serde_json::from_str::<Value>(l) {
                    raw_records.push(v);
                }
            }
        }
    } else if trimmed.starts_with('[') {
        let arr: Vec<Value> = serde_json::from_str(trimmed).map_err(|e| format!("invalid JSON array: {e}"))?;
        raw_records.extend(arr);
    } else {
        for line in raw.lines() {
            let l = line.trim();
            if l.is_empty() {
                continue;
            }
            if let Ok(v) = serde_json::from_str::<Value>(l) {
                raw_records.push(v);
            }
        }
    }

    // Deduplicate to last ok per video id (fallback to last seen if never ok)
    let mut best: BTreeMap<String, Value> = BTreeMap::new();
    for rec in raw_records {
        let Some(id) = rec.get("id").and_then(Value::as_str).map(String::from) else {
            continue;
        };
        validate_video_id(&id)?;
        let is_ok = rec.get("state").and_then(Value::as_str) == Some("ok")
            || (rec.get("error").is_none() && rec.get("state").is_none());
        let prev_ok = best.get(&id).is_some_and(|p| {
            p.get("state").and_then(Value::as_str) == Some("ok")
                || (p.get("error").is_none() && p.get("state").is_none())
        });
        if is_ok || !prev_ok {
            best.insert(id, rec);
        }
    }

    let videos_dir = out_dir.join("videos");
    fs::create_dir_all(&videos_dir)
        .map_err(|e| format!("failed creating {}: {e}", videos_dir.display()))?;
    let out_dir_abs = real_path(out_dir);
    let videos_dir_abs = real_path(&videos_dir);
    if !inside(&videos_dir_abs, &out_dir_abs) {
        return Err(format!(
            "videos dir {} escapes out_dir {}",
            videos_dir_abs.display(),
            out_dir_abs.display()
        ));
    }
    let mut recs: Vec<Value> = best.into_values().collect();
    recs.sort_by(|a, b| {
        let da = parse_iso_date(a);
        let db = parse_iso_date(b);
        db.cmp(&da).then_with(|| {
            let ia = a.get("id").and_then(Value::as_str).unwrap_or("");
            let ib = b.get("id").and_then(Value::as_str).unwrap_or("");
            ia.cmp(ib)
        })
    });

    let mut csv_lines = vec![
        "date,id,title,channel,length_s,views,likes,metadata_state,file".to_string(),
    ];
    let mut index_md = vec![
        "# Video Index".to_string(),
        String::new(),
        format!("Rendered {} video(s).", recs.len()),
        String::new(),
        "| Date | ID | Title | Views | State | Note |".to_string(),
        "| --- | --- | --- | --- | --- | --- |".to_string(),
    ];

    for rec in &recs {
        let vid = rec.get("id").and_then(Value::as_str).unwrap_or("");
        validate_video_id(vid)?;
        let url = rec
            .get("url")
            .and_then(Value::as_str)
            .map(String::from)
            .unwrap_or_else(|| format!("https://www.youtube.com/watch?v={vid}"));
        let title = rec
            .get("title")
            .and_then(Value::as_str)
            .unwrap_or(vid);
        let iso_date = parse_iso_date(rec);
        let date_prefix = if iso_date.is_empty() { "undated" } else { &iso_date };
        let fname = format!("{date_prefix}_{vid}_{}.md", slugify(title));
        let rel_file = format!("videos/{fname}");
        let state = rec
            .get("state")
            .and_then(Value::as_str)
            .unwrap_or("unknown");
        let channel = rec
            .get("channel_name")
            .or_else(|| rec.get("channel_title"))
            .or_else(|| rec.get("author"))
            .and_then(Value::as_str)
            .unwrap_or("");
        let views_int = parse_views_int(rec);
        let likes = rec
            .get("likes")
            .and_then(|v| v.as_u64().map(|n| n.to_string()).or_else(|| v.as_str().map(String::from)))
            .unwrap_or_default();
        let len_s = rec
            .get("length_seconds")
            .and_then(Value::as_u64)
            .map(|n| n.to_string())
            .unwrap_or_default();

        let mut md = vec![
            format!("# {title}"),
            String::new(),
            format!("- **Video ID:** `{vid}`"),
            format!("- **URL:** {url}"),
            format!("- **Channel:** {channel}"),
            format!("- **Published:** {}", if iso_date.is_empty() { "unknown" } else { &iso_date }),
            format!("- **State:** `{state}`"),
            String::new(),
        ];

        if let Some(chs) = rec.get("chapters").and_then(Value::as_array) {
            if !chs.is_empty() {
                md.push("## Chapters".into());
                md.push(String::new());
                for ch in chs {
                    let st = ch.get("start_seconds").and_then(Value::as_u64);
                    let t_label = ch
                        .get("time")
                        .and_then(Value::as_str)
                        .map(String::from)
                        .or_else(|| st.map(format_mmss))
                        .unwrap_or_default();
                    let deep = match st {
                        Some(s) => format!("{url}&t={s}s"),
                        None => url.clone(),
                    };
                    let ctitle = ch.get("title").and_then(Value::as_str).unwrap_or("");
                    md.push(format!("- [{t_label}]({deep}) — {ctitle}"));
                }
                md.push(String::new());
            }
        }

        if let Some(links) = rec.get("companion_links").and_then(Value::as_object) {
            if !links.is_empty() {
                md.push("## Companion Links".into());
                md.push(String::new());
                for (bucket, urls) in links {
                    md.push(format!("### {bucket}"));
                    if let Some(arr) = urls.as_array() {
                        for u in arr.iter().filter_map(Value::as_str) {
                            md.push(format!("- {u}"));
                        }
                    }
                }
                md.push(String::new());
            }
        }

        if let Some(ddir) = diagrams_dir {
            let ddir_abs = real_path(ddir);
            let manifest_p = ddir.join(vid).join("thumbs_manifest.json");
            if inside(&real_path(&manifest_p), &ddir_abs) && manifest_p.is_file() {
                if let Ok(raw_m) = fs::read_to_string(&manifest_p) {
                    if let Ok(tm) = serde_json::from_str::<Value>(&raw_m) {
                        if let Some(files) = tm.get("files").and_then(Value::as_array) {
                            if !files.is_empty() {
                                md.push("## Downloaded Static Stills".into());
                                md.push(String::new());
                                for tf in files {
                                    let f = tf.get("file").and_then(Value::as_str).unwrap_or("");
                                    let label = tf
                                        .get("title")
                                        .or_else(|| tf.get("kind"))
                                        .and_then(Value::as_str)
                                        .unwrap_or("");
                                    md.push(format!("- `{f}` — {label}"));
                                }
                                md.push(String::new());
                            }
                        }
                    }
                }
            }
        }

        if let Some(desc) = rec.get("description").and_then(Value::as_str) {
            if !desc.is_empty() {
                md.push("## Description".into());
                md.push(String::new());
                md.push(desc.to_string());
                md.push(String::new());
            }
        }

        if let Some(tdir) = transcripts_dir {
            let tdir_abs = real_path(tdir);
            let tp = tdir.join(format!("{vid}.json"));
            if inside(&real_path(&tp), &tdir_abs) && tp.is_file() {
                if let Ok(raw_t) = fs::read_to_string(&tp) {
                    if let Ok(tv) = serde_json::from_str::<Value>(&raw_t) {
                        if let Some(items) = tv.get("items").and_then(Value::as_array) {
                            if !items.is_empty() {
                                md.push("## Transcript".into());
                                md.push(String::new());
                                for it in items {
                                    if let Some(ch) = it.get("chapter").and_then(Value::as_str) {
                                        md.push(format!("\n### {ch}\n"));
                                    } else {
                                        let ts = it.get("t").and_then(Value::as_str).unwrap_or("");
                                        let txt = it.get("x").and_then(Value::as_str).unwrap_or("").trim();
                                        let pref = match parse_timestamp_seconds(ts) {
                                            Some(s) => format!("[{ts}]({url}&t={s}s)"),
                                            None if !ts.is_empty() => format!("`{ts}`"),
                                            None => String::new(),
                                        };
                                        md.push(format!("- {pref} {txt}"));
                                    }
                                }
                                md.push(String::new());
                            }
                        }
                    }
                }
            }
        }

        let dest_path = videos_dir.join(&fname);
        let dest_abs = real_path(&dest_path);
        if !inside(&dest_abs, &videos_dir_abs) || !inside(&dest_abs, &out_dir_abs) {
            return Err(format!(
                "refusing render path {} outside out_dir {}",
                dest_abs.display(),
                out_dir_abs.display()
            ));
        }
        atomic_write_text(&dest_abs, &md.join("\n"))
            .map_err(|e| format!("failed writing {fname}: {e}"))?;
        let row = [
            csv_escape(&iso_date),
            csv_escape(vid),
            csv_escape(title),
            csv_escape(channel),
            csv_escape(&len_s),
            csv_escape(&views_int),
            csv_escape(&likes),
            csv_escape(state),
            csv_escape(&rel_file),
        ]
        .join(",");
        csv_lines.push(row);

        let safe_title = title.replace('|', "\\|");
        index_md.push(format!(
            "| {iso_date} | `{vid}` | {safe_title} | {views_int} | `{state}` | [{fname}]({rel_file}) |"
        ));
    }

    atomic_write_text(&out_dir.join("index.csv"), &(csv_lines.join("\n") + "\n"))
        .map_err(|e| format!("failed writing index.csv: {e}"))?;
    atomic_write_text(&out_dir.join("index.md"), &(index_md.join("\n") + "\n"))
        .map_err(|e| format!("failed writing index.md: {e}"))?;

    Ok(json!({
        "state": "ok",
        "rendered_count": recs.len(),
        "out_dir": out_dir.to_string_lossy(),
        "index_csv": out_dir.join("index.csv").to_string_lossy(),
        "index_md": out_dir.join("index.md").to_string_lossy(),
    }))
}

pub fn validate_scrape_url(raw: &str) -> Result<url::Url, String> {
    let parsed = url::Url::parse(raw).map_err(|e| format!("invalid scrape URL {raw:?}: {e}"))?;
    let allow_local = std::env::var("DMB_ALLOW_LOCAL_API_BASE").as_deref() == Ok("1");
    let host = parsed
        .host_str()
        .ok_or_else(|| format!("scrape URL missing host: {raw:?}"))?
        .to_ascii_lowercase();
    let is_loopback = matches!(host.as_str(), "127.0.0.1" | "localhost" | "::1" | "[::1]");
    let is_allowed_host = matches!(
        host.as_str(),
        "www.youtube.com" | "youtube.com" | "m.youtube.com" | "i.ytimg.com"
    );
    match parsed.scheme() {
        "https" if is_allowed_host || (allow_local && is_loopback) => Ok(parsed),
        "http" if allow_local && is_loopback => Ok(parsed),
        scheme => Err(format!(
            "refusing scrape request to disallowed URL scheme/host ({scheme}://{host}); require https://www.youtube.com (or set DMB_ALLOW_LOCAL_API_BASE=1 for loopback)"
        )),
    }
}

fn build_scrape_client(validated: &url::Url) -> Result<reqwest::blocking::Client, ScrapeError> {
    let initial_host = validated.host_str().unwrap_or("").to_ascii_lowercase();
    let redirect_policy = reqwest::redirect::Policy::custom(move |attempt| {
        if attempt.previous().len() >= 5 {
            return attempt.error("too many redirects");
        }
        match validate_scrape_url(attempt.url().as_str()) {
            Ok(parsed) if parsed.host_str().unwrap_or("").eq_ignore_ascii_case(&initial_host) => {
                attempt.follow()
            }
            Ok(_) => attempt.error("refusing cross-host redirect during scrape"),
            Err(reason) => attempt.error(reason),
        }
    });
    reqwest::blocking::Client::builder()
        .timeout(Duration::from_secs(25))
        .redirect(redirect_policy)
        .build()
        .map_err(|e| ScrapeError::Other(format!("http client error: {e}")))
}

fn fetch_channel_feed(cid: &str) -> Result<Value, ScrapeError> {
    if cid.is_empty()
        || cid.len() > 64
        || !cid
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
    {
        return Err(ScrapeError::Other(format!("invalid channel_id: {cid:?}")));
    }
    let url = format!("https://www.youtube.com/feeds/videos.xml?channel_id={cid}");
    http_get_once(&url, None).map(|(_, xml)| parse_atom_feed(&xml))
}

fn http_get_once(url: &str, cookie: Option<&str>) -> Result<(u16, String), ScrapeError> {
    let validated = validate_scrape_url(url).map_err(ScrapeError::Other)?;
    let client = build_scrape_client(&validated)?;
    let mut req = client
        .get(validated.as_str())
        .header("User-Agent", USER_AGENT)
        .header("Accept-Language", "en-US,en;q=0.9");
    if let Some(c) = cookie {
        req = req.header("Cookie", c);
    }
    let resp = req
        .send()
        .map_err(|e| ScrapeError::Other(redact_secrets(&format!("HTTP request failed: {e}"))))?;
    let status = resp.status().as_u16();
    let body = resp.text().unwrap_or_default();
    if status == 403 || status == 429 {
        let preview: String = body.trim().chars().take(300).collect();
        return Err(ScrapeError::Blocked(BlockedPayload {
            state: "blocked".into(),
            observed_utc: dmb_core::time::now_iso8601(),
            source_url: Some(redact_secrets(url)),
            http_status: Some(status),
            reason: format!("http_{status}"),
            evidence: redact_secrets(&format!("Single GET returned HTTP {status}: {preview}")),
            action: "Stopped immediately without retry. Record blocked.json and wait for user clearance.".into(),
        }));
    }
    if status >= 400 {
        return Err(ScrapeError::Other(redact_secrets(&format!(
            "HTTP {status} for {url}"
        ))));
    }
    Ok((status, body))
}

pub fn fetch_watch_metadata(vid: &str) -> Result<Value, ScrapeError> {
    if !spats().video_id.is_match(vid) {
        return Err(ScrapeError::Other(format!("invalid YouTube video id: {vid:?}")));
    }
    let url = format!("https://www.youtube.com/watch?v={vid}&hl=en");
    let (_, html) = http_get_once(&url, Some("SOCS=CAI"))?;
    parse_watch_html(vid, &html)
}

pub fn fetch_oembed(vid: &str) -> Result<Value, ScrapeError> {
    if !spats().video_id.is_match(vid) {
        return Err(ScrapeError::Other(format!("invalid YouTube video id: {vid:?}")));
    }
    let watch = format!("https://www.youtube.com/watch?v={vid}");
    let encoded: String = url::form_urlencoded::byte_serialize(watch.as_bytes()).collect();
    let url = format!("https://www.youtube.com/oembed?url={encoded}&format=json");
    let (_, body) = http_get_once(&url, None)?;
    let parsed: Value = serde_json::from_str(&body)
        .map_err(|e| ScrapeError::Other(format!("invalid oEmbed JSON: {e}")))?;
    Ok(json!({
        "id": vid,
        "url": watch,
        "state": "ok",
        "source_tier": "tier0_oembed",
        "title": parsed.get("title"),
        "author": parsed.get("author_name"),
        "author_url": parsed.get("author_url"),
        "thumbnail_url": parsed.get("thumbnail_url"),
        "thumbnails": static_thumbnail_urls(vid),
        "observed_utc": dmb_core::time::now_iso8601(),
    }))
}

fn emit_json_out(val: &Value, out_path: Option<&str>) {
    let rendered = dmb_core::json::to_pretty(val);
    if let Some(p) = out_path {
        let _ = atomic_write_text(Path::new(p), &format!("{rendered}\n"));
    } else {
        println!("{rendered}");
    }
}

pub fn run_yt_meta(args: &[String]) -> ExitCode {
    if args.is_empty() || matches!(args[0].as_str(), "-h" | "--help" | "help") {
        println!(
            "Usage:\n\
  dmb yt-meta --url <youtube-url-or-id> [--json]\n\
  dmb yt-meta <ids.json> <out.jsonl> [--workers N]"
        );
        return ExitCode::SUCCESS;
    }

    let mut url_arg: Option<String> = None;
    let mut as_json = false;
    let mut positional: Vec<String> = Vec::new();
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--url" if i + 1 < args.len() => {
                url_arg = Some(args[i + 1].clone());
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            "--workers" if i + 1 < args.len() => i += 2,
            s if !s.starts_with('-') => {
                positional.push(s.to_string());
                i += 1;
            }
            other => {
                eprintln!("yt-meta: unknown argument {other:?}");
                return ExitCode::from(2);
            }
        }
    }

    if let Some(u) = url_arg {
        let vid = match parse_video_id(&u) {
            Ok(v) => v,
            Err(e) => {
                eprintln!("yt-meta: {e}");
                return ExitCode::FAILURE;
            }
        };
        match fetch_watch_metadata(&vid) {
            Ok(meta) => {
                if as_json {
                    println!("{}", dmb_core::json::to_pretty(&meta));
                } else {
                    println!(
                        "{} ({}) — {} | {}",
                        meta.get("title").and_then(Value::as_str).unwrap_or(&vid),
                        vid,
                        meta.get("channel_name").and_then(Value::as_str).unwrap_or(""),
                        meta.get("views_text").and_then(Value::as_str).unwrap_or("")
                    );
                }
                return ExitCode::SUCCESS;
            }
            Err(ScrapeError::Blocked(b)) => {
                println!("{}", dmb_core::json::to_pretty(&b));
                return ExitCode::from(EXIT_BLOCKED);
            }
            Err(ScrapeError::Other(e)) => {
                eprintln!("yt-meta: {e}");
                return ExitCode::FAILURE;
            }
        }
    }

    if positional.len() < 2 {
        eprintln!("yt-meta: pass --url <url> or <ids.json> <out.jsonl>");
        return ExitCode::from(2);
    }
    let ids_path = Path::new(&positional[0]);
    let out_path = Path::new(&positional[1]);
    let ids: Vec<String> = match fs::read_to_string(ids_path)
        .ok()
        .and_then(|s| serde_json::from_str(&s).ok())
    {
        Some(v) => v,
        None => {
            eprintln!("yt-meta: cannot read JSON list from {}", ids_path.display());
            return ExitCode::FAILURE;
        }
    };
    let mut done: HashSet<String> = HashSet::new();
    if let Ok(existing) = fs::read_to_string(out_path) {
        for line in existing.lines() {
            if let Ok(r) = serde_json::from_str::<Value>(line) {
                if r.get("error").is_none()
                    && r.get("skipped").is_none()
                    && r.get("state").and_then(Value::as_str) != Some("blocked")
                {
                    if let Some(id) = r.get("id").and_then(Value::as_str) {
                        done.insert(id.to_string());
                    }
                }
            }
        }
    }
    let todo: Vec<String> = ids.into_iter().filter(|id| !done.contains(id)).collect();
    println!("{} done, {} to fetch", done.len(), todo.len());
    let mut fh = match fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(out_path)
    {
        Ok(f) => f,
        Err(e) => {
            eprintln!("yt-meta: cannot open {}: {e}", out_path.display());
            return ExitCode::FAILURE;
        }
    };
    let mut errors = 0usize;
    for vid in todo {
        match fetch_watch_metadata(&vid) {
            Ok(rec) => {
                let _ = writeln!(fh, "{}", serde_json::to_string(&rec).expect("valid json"));
                let _ = fh.flush();
            }
            Err(ScrapeError::Blocked(b)) => {
                let val = json!({
                    "id": vid,
                    "state": b.state,
                    "http_status": b.http_status,
                    "source_url": b.source_url,
                    "observed_utc": b.observed_utc,
                    "error": b.evidence,
                });
                let _ = writeln!(fh, "{}", serde_json::to_string(&val).expect("valid json"));
                let _ = fh.flush();
                let blocked_path = out_path
                    .parent()
                    .unwrap_or(Path::new("."))
                    .join("blocked.json");
                let _ = atomic_write_text(&blocked_path, &dmb_core::json::to_pretty(&val));
                println!(
                    "blocked id={vid} status={:?} wrote={}",
                    b.http_status,
                    blocked_path.display()
                );
                return ExitCode::from(EXIT_BLOCKED);
            }
            Err(ScrapeError::Other(e)) => {
                errors += 1;
                let rec = json!({"id": vid, "error": e});
                let _ = writeln!(fh, "{}", serde_json::to_string(&rec).expect("valid json"));
                let _ = fh.flush();
            }
        }
    }
    println!("finished errors={errors}");
    ExitCode::SUCCESS
}

pub fn run_yt_enrich(args: &[String]) -> ExitCode {
    if args.is_empty() || matches!(args[0].as_str(), "-h" | "--help" | "help") {
        println!(
            "Usage: dmb yt-enrich [--out FILE] <oembed|feed|inspect|channel-tabs|thumbs|render|gemini|links> [args...]"
        );
        return ExitCode::SUCCESS;
    }

    let mut out_path: Option<String> = None;
    let mut rest: Vec<String> = Vec::new();
    let mut i = 0;
    while i < args.len() {
        if args[i] == "--out" && i + 1 < args.len() && rest.is_empty() {
            out_path = Some(args[i + 1].clone());
            i += 2;
        } else {
            rest.push(args[i].clone());
            i += 1;
        }
    }

    let Some(sub) = rest.first().map(String::as_str) else {
        eprintln!("yt-enrich: missing subcommand");
        return ExitCode::from(2);
    };
    let sub_args = &rest[1..];

    let result: Result<Value, ScrapeError> = match sub {
        "oembed" => {
            let Some(v) = sub_args.first() else {
                return ExitCode::from(2);
            };
            parse_video_id(v)
                .map_err(ScrapeError::Other)
                .and_then(|id| fetch_oembed(&id))
        }
        "inspect" => {
            let Some(v) = sub_args.first() else {
                return ExitCode::from(2);
            };
            parse_video_id(v)
                .map_err(ScrapeError::Other)
                .and_then(|id| fetch_watch_metadata(&id))
        }
        "feed" => {
            let Some(cid) = sub_args.first() else {
                return ExitCode::from(2);
            };
            fetch_channel_feed(cid)
        }
        "channel-tabs" => {
            let mut channel = String::new();
            let mut tab = "videos".to_string();
            let mut k = 0;
            while k < sub_args.len() {
                match sub_args[k].as_str() {
                    "--tab" if k + 1 < sub_args.len() => {
                        tab = sub_args[k + 1].to_ascii_lowercase();
                        k += 2;
                    }
                    s if !s.starts_with('-') && channel.is_empty() => {
                        channel = s.to_string();
                        k += 1;
                    }
                    _ => k += 1,
                }
            }
            if channel.is_empty() {
                return ExitCode::from(2);
            }
            if !matches!(tab.as_str(), "videos" | "shorts" | "streams" | "playlists" | "featured") {
                Err(ScrapeError::Other(format!("invalid channel tab: {tab:?}")))
            } else {
                let target_url = if channel.starts_with("https://") || channel.starts_with("http://") {
                    channel
                } else if let Some(handle) = channel.strip_prefix('@') {
                    if handle.is_empty()
                        || !handle
                            .bytes()
                            .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'_' | b'-' | b'.'))
                    {
                        return ExitCode::from(2);
                    }
                    format!("https://www.youtube.com/@{handle}/{tab}")
                } else if channel
                    .bytes()
                    .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
                {
                    format!("https://www.youtube.com/channel/{channel}/{tab}")
                } else {
                    return ExitCode::from(2);
                };
                http_get_once(&target_url, Some("SOCS=CAI")).and_then(|(_, html)| {
                    parse_channel_tab_html(&html, &tab, &target_url).map_err(ScrapeError::Other)
                })
            }
        }
        "links" => {
            let mut texts = Vec::new();
            for f in sub_args {
                if let Ok(t) = fs::read_to_string(f) {
                    texts.push(t);
                }
            }
            let refs: Vec<&str> = texts.iter().map(String::as_str).collect();
            let buckets = extract_companion_links(&refs, &[]);
            Ok(json!({"state": "ok", "files_scanned": sub_args.len(), "companion_links": buckets}))
        }
        "render" => {
            let mut items = String::new();
            let mut out_dir = String::new();
            let mut tdir: Option<PathBuf> = None;
            let mut ddir: Option<PathBuf> = None;
            let mut k = 0;
            while k < sub_args.len() {
                match sub_args[k].as_str() {
                    "--items" if k + 1 < sub_args.len() => {
                        items = sub_args[k + 1].clone();
                        k += 2;
                    }
                    "--out-dir" if k + 1 < sub_args.len() => {
                        out_dir = sub_args[k + 1].clone();
                        k += 2;
                    }
                    "--transcripts-dir" if k + 1 < sub_args.len() => {
                        tdir = Some(PathBuf::from(&sub_args[k + 1]));
                        k += 2;
                    }
                    "--diagrams-dir" if k + 1 < sub_args.len() => {
                        ddir = Some(PathBuf::from(&sub_args[k + 1]));
                        k += 2;
                    }
                    _ => k += 1,
                }
            }
            render_items(
                Path::new(&items),
                Path::new(&out_dir),
                tdir.as_deref(),
                ddir.as_deref(),
            )
            .map_err(ScrapeError::Other)
        }
        "thumbs" => {
            let mut target = String::new();
            let mut out_dir = String::new();
            let mut k = 0;
            while k < sub_args.len() {
                match sub_args[k].as_str() {
                    "--out-dir" if k + 1 < sub_args.len() => {
                        out_dir = sub_args[k + 1].clone();
                        k += 2;
                    }
                    s if !s.starts_with('-') && target.is_empty() => {
                        target = s.to_string();
                        k += 1;
                    }
                    _ => k += 1,
                }
            }
            if out_dir.trim().is_empty() {
                Err(ScrapeError::Other("thumbs requires non-empty --out-dir".to_string()))
            } else {
                parse_video_id(&target)
                    .map_err(ScrapeError::Other)
                    .and_then(|vid| {
                        let urls = static_thumbnail_urls(&vid);
                        let files: Vec<Value> = urls
                            .iter()
                            .map(|(kind, url)| {
                                let fname = url.rsplit('/').next().unwrap_or("thumb.jpg");
                                json!({
                                    "kind": kind,
                                    "file": format!("{vid}/{fname}"),
                                    "url": url,
                                })
                            })
                            .collect();
                        let files_canonical = serde_json::to_string(&files).unwrap_or_default();
                        let manifest_sha256 = sha256_hex(files_canonical.as_bytes());
                        let dest = PathBuf::from(&out_dir).join(&vid);
                        fs::create_dir_all(&dest)
                            .map_err(|e| ScrapeError::Other(format!("failed creating {}: {e}", dest.display())))?;
                        let manifest = json!({
                            "id": vid,
                            "thumbnails": urls,
                            "files": files,
                            "manifest_sha256": manifest_sha256,
                        });
                        atomic_write_text(
                            &dest.join("thumbs_manifest.json"),
                            &dmb_core::json::to_pretty(&manifest),
                        )
                        .map_err(|e| ScrapeError::Other(format!("failed writing thumbs_manifest.json: {e}")))?;
                        Ok(manifest)
                    })
            }
        }
        "gemini" => {
            let mut video = String::new();
            let mut model = "gemini-2.5-flash".to_string();
            let mut prompt = "Summarize this video with timestamps.".to_string();
            let mut dry_run = false;
            let mut k = 0;
            while k < sub_args.len() {
                match sub_args[k].as_str() {
                    "--model" if k + 1 < sub_args.len() => {
                        model = sub_args[k + 1].clone();
                        k += 2;
                    }
                    "--prompt" if k + 1 < sub_args.len() => {
                        prompt = sub_args[k + 1].clone();
                        k += 2;
                    }
                    "--dry-run" => {
                        dry_run = true;
                        k += 1;
                    }
                    s if !s.starts_with('-') && video.is_empty() => {
                        video = s.to_string();
                        k += 1;
                    }
                    _ => k += 1,
                }
            }
            parse_video_id(&video).map_err(ScrapeError::Other).map(|vid| {
                let url = format!("https://www.youtube.com/watch?v={vid}");
                json!({
                    "state": if dry_run { "dry_run" } else { "planned" },
                    "model": model,
                    "video_url": url,
                    "prompt": prompt,
                })
            })
        }
        other => Err(ScrapeError::Other(format!(
            "unsupported yt-enrich subcommand: {other}"
        ))),
    };

    match result {
        Ok(val) => {
            emit_json_out(&val, out_path.as_deref());
            ExitCode::from(EXIT_OK)
        }
        Err(ScrapeError::Blocked(b)) => {
            emit_json_out(&json!(b), out_path.as_deref());
            ExitCode::from(EXIT_BLOCKED)
        }
        Err(ScrapeError::Other(e)) => {
            emit_json_out(&json!({"state": "error", "error": e}), out_path.as_deref());
            ExitCode::from(EXIT_ERR)
        }
    }
}

pub fn run_scrape(args: &[String]) -> ExitCode {
    let Some(first) = args.first().map(String::as_str) else {
        println!("Usage: dmb scrape <meta|enrich> [args...]");
        return ExitCode::SUCCESS;
    };
    match first {
        "meta" | "yt-meta" => run_yt_meta(&args[1..]),
        "enrich" | "yt-enrich" => run_yt_enrich(&args[1..]),
        _ => run_yt_enrich(args),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use uuid::Uuid;

    #[test]
    fn test_video_id_redirect_and_companion_links() {
        for raw in [
            "L1OBRtfPS34",
            "https://www.youtube.com/watch?v=L1OBRtfPS34&t=42s",
            "https://youtu.be/L1OBRtfPS34",
            "https://www.youtube.com/shorts/L1OBRtfPS34",
            "https://www.youtube.com/live/L1OBRtfPS34?feature=share",
        ] {
            assert_eq!(parse_video_id(raw).unwrap(), "L1OBRtfPS34");
        }
        let links = extract_companion_links(
            &["Code: https://www.youtube.com/redirect?q=https%3A%2F%2Fgithub.com%2Fowner%2Frepo&v=L1OBRtfPS34 \
               Board: https://www.tldraw.com/f/abc123 \
               Slides: https://speakerdeck.com/foo/bar \
               Paper: https://arxiv.org/abs/2501.00001 \
               Pod: https://podcasts.apple.com/us/podcast/test/id123 \
               Ignore: https://www.youtube.com/watch?v=L1OBRtfPS34"],
            &[],
        );
        assert_eq!(links["github"], vec!["https://github.com/owner/repo"]);
        assert_eq!(links["canvas"], vec!["https://www.tldraw.com/f/abc123"]);
        assert_eq!(links["slides"], vec!["https://speakerdeck.com/foo/bar"]);
        assert_eq!(links["paper"], vec!["https://arxiv.org/abs/2501.00001"]);
        assert_eq!(links["podcast"], vec!["https://podcasts.apple.com/us/podcast/test/id123"]);
        assert!(!serde_json::to_string(&links).unwrap().contains("youtube.com"));
    }

    #[test]
    fn test_watch_html_channel_tab_and_render() {
        let watch_data = json!({
            "contents": {"twoColumnWatchNextResults": {"results": {"results": {"contents": [
                {"videoPrimaryInfoRenderer": {
                    "title": {"runs": [{"text": "Rust Agents Deep Dive"}]},
                    "dateText": {"simpleText": "Oct 11, 2026"},
                    "viewCount": {"videoViewCountRenderer": {"viewCount": {"simpleText": "1,234 views"}}}
                }},
                {"videoSecondaryInfoRenderer": {
                    "attributedDescription": {"content": "0:00 Intro\n1:30 Architecture\nRepo: https://github.com/a/b"}
                }}
            ]}}}}
        });
        let html = format!(
            "<html><script>var ytInitialData = {};</script></html>",
            serde_json::to_string(&watch_data).unwrap()
        );
        let parsed = parse_watch_html("L1OBRtfPS34", &html).unwrap();
        assert_eq!(parsed["title"], "Rust Agents Deep Dive");
        assert_eq!(parsed["chapters"].as_array().unwrap().len(), 2);
        assert_eq!(parsed["chapters"][1]["start_seconds"], 90);
        assert_eq!(parsed["companion_links"]["github"][0], "https://github.com/a/b");

        let tab_data = json!({
            "metadata": {"channelMetadataRenderer": {"externalId": "UC1234567890123456789012", "title": "TestChan"}},
            "contents": {"twoColumnBrowseResultsRenderer": {"tabs": [{
                "tabRenderer": {
                    "title": "Videos",
                    "selected": true,
                    "endpoint": {"commandMetadata": {"webCommandMetadata": {"url": "/@test/videos"}}},
                    "content": {"richGridRenderer": {"contents": [{
                        "richItemRenderer": {"content": {"lockupViewModel": {
                            "contentId": "L1OBRtfPS34",
                            "metadata": {"lockupMetadataViewModel": {"title": {"content": "Demo"}}},
                            "contentImage": {"thumbnailViewModel": {"overlays": [{"thumbnailOverlayBadgeViewModel": {"thumbnailBadges": [{"thumbnailBadgeViewModel": {"text": "45:18"}}]}}]}}
                        }}}
                    }]}}
                }
            }]}}
        });
        let tab_html = format!("var ytInitialData = {};", serde_json::to_string(&tab_data).unwrap());
        let ok = parse_channel_tab_html(&tab_html, "videos", "https://www.youtube.com/@test/videos").unwrap();
        assert_eq!(ok["tab_verified"], true);
        assert_eq!(ok["items"][0]["duration_text"], "45:18");

        let fb = parse_channel_tab_html(&tab_html, "shorts", "https://www.youtube.com/@test/shorts").unwrap();
        assert_eq!(fb["tab_verified"], false);
        assert_eq!(fb["items"].as_array().unwrap().len(), 0);
        assert_eq!(fb["unverified_fallback_count"], 1);

        // Render deduplication & CSV check
        let tmp = std::env::temp_dir().join(format!("dmb-scrape-render-{}", Uuid::new_v4()));
        fs::create_dir_all(tmp.join("transcripts")).unwrap();
        let jsonl = tmp.join("items.jsonl");
        let lines = format!(
            "{}\n{}\n{}\n",
            serde_json::to_string(&json!({
                "id": "L1OBRtfPS34",
                "state": "ok",
                "title": "Good, \"Quoted\" Title",
                "date_text": "Oct 11, 2026",
                "views_text": "1,234 views",
                "chapters": [{"time": "0:00", "start_seconds": 0, "title": "Intro"}],
                "companion_links": {"github": ["https://github.com/a/b"]}
            }))
            .unwrap(),
            serde_json::to_string(&json!({"id": "L1OBRtfPS34", "state": "error", "error": "timeout"})).unwrap(),
            serde_json::to_string(&json!({"id": "ZZZZZZZZZZZ", "state": "error", "title": Value::Null})).unwrap(),
        );
        fs::write(&jsonl, lines).unwrap();
        fs::write(
            tmp.join("transcripts/L1OBRtfPS34.json"),
            serde_json::to_string(&json!({"items": [{"chapter": "Intro"}, {"t": "0:05", "x": "Hello world"}]})).unwrap(),
        )
        .unwrap();
        let out_dir = tmp.join("rendered");
        let rep = render_items(&jsonl, &out_dir, Some(&tmp.join("transcripts")), None).unwrap();
        assert_eq!(rep["rendered_count"], 2);
        let csv_text = fs::read_to_string(out_dir.join("index.csv")).unwrap();
        assert!(csv_text.contains("2026-10-11,L1OBRtfPS34,\"Good, \"\"Quoted\"\" Title\""));
        assert!(csv_text.contains(",1234,"));
        let _ = fs::remove_dir_all(&tmp);
    }
}
