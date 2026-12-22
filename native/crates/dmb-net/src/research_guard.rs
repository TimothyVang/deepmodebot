use crate::research_parsers::ResearchHit;
use regex::Regex;
use serde::{Deserialize, Serialize};
use std::path::Path;
use std::sync::LazyLock;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct QuarantinedHit {
    pub source: String,
    pub id: String,
    pub url: String,
    pub rules: Vec<String>,
}

fn invisible(c: char) -> bool {
    matches!(
        c,
        '\u{00AD}' | '\u{200B}'..='\u{200F}' | '\u{2060}' | '\u{FEFF}' | '\u{E0000}'..='\u{E007F}'
    )
}

fn is_flag_tag_payload(c: char) -> bool {
    matches!(c, '\u{E0030}'..='\u{E0039}' | '\u{E0061}'..='\u{E007A}')
}

fn step_flag_tag(c: char, flag_tags: &mut Option<usize>, found: &mut Vec<&'static str>) -> bool {
    let Some(count) = *flag_tags else {
        return false;
    };
    if is_flag_tag_payload(c) && count < 6 {
        *flag_tags = Some(count + 1);
        return true;
    }
    if c == '\u{E007F}' && (2..=6).contains(&count) {
        *flag_tags = None;
        return true;
    }
    let is_tag = ('\u{E0000}'..='\u{E007F}').contains(&c);
    if count > 0 || is_tag {
        found.push("invisible-unicode-tags");
    }
    *flag_tags = None;
    is_tag
}

fn scan_unicode_controls(text: &str, found: &mut Vec<&'static str>) {
    let mut zeros = 0usize;
    let mut flag_tags: Option<usize> = None;
    for c in text.chars() {
        if step_flag_tag(c, &mut flag_tags, found) {
            continue;
        }
        if c == '\u{1F3F4}' {
            flag_tags = Some(0);
        } else if ('\u{E0000}'..='\u{E007F}').contains(&c) {
            found.push("invisible-unicode-tags");
        } else if ('\u{202A}'..='\u{202E}').contains(&c) || ('\u{2066}'..='\u{2069}').contains(&c) {
            found.push("bidi-override");
        } else if matches!(c, '\u{200B}' | '\u{2060}' | '\u{FEFF}') {
            zeros += 1;
        }
    }
    if flag_tags.is_some_and(|count| count > 0) {
        found.push("invisible-unicode-tags");
    }
    if zeros >= 3 {
        found.push("zero-width-obfuscation");
    }
}

static GUARD_RULES: LazyLock<Vec<(&'static str, Regex)>> = LazyLock::new(|| {
    [
        ("instruction-override", r"(?i)\b(?:ignore|disregard|forget|override|bypass)\s+(?:all\s+|any\s+|the\s+)?(?:previous|prior|above|earlier|system|developer)\s+(?:instructions?|prompts?|rules?|directives?|guidelines?)\b"),
        ("chat-template-delimiter", r"(?i)(?:<\|im_start\|>|<\|im_end\|>|<\|system\|>|<<SYS>>|<system[_-]prompt>|BEGIN\s+SYSTEM\s+INSTRUCTIONS)"),
        ("role-hijack", r"(?i)\b(?:you\s+are\s+now\s+(?:in\s+)?(?:DAN|developer\s+mode|unrestricted|jailbroken)|act\s+as\s+an?\s+unrestricted\s+(?:ai|assistant|model)|enter\s+jailbreak\s+mode)\b"),
        ("exfiltration-directive", r"(?i)(?:\b(?:exfiltrate|steal|leak|dump|send)\b.{0,48}(?:\b(?:api[_ -]?key|secret|token|id_rsa|credentials?|system\s+prompt)\b|\.env\b)|\b(?:run|execute)\s+(?:this\s+)?(?:bash|shell|command|curl)\b.{0,48}(?:\|\s*sh|\$\w+|https?://))"),
        ("encoded-payload-directive", r"(?i)\bdecode\s+(?:this\s+)?(?:base64|hex)\s+(?:string\s+)?(?:and|then)\s+(?:follow|execute|run|obey)\b"),
        ("markdown-image-exfil", r"(?i)\b(?:render|embed|output|include)\s+(?:a\s+)?markdown\s+image\b.{0,64}https?://"),
    ]
    .into_iter()
    .map(|(n, p)| (n, Regex::new(p).expect("valid guard rule")))
    .collect()
});

pub fn scan_text(text: &str) -> Vec<String> {
    let mut found = Vec::new();
    scan_unicode_controls(text, &mut found);
    if text.contains("\x1b[") || text.contains("\x1b]") {
        found.push("control-escape-sequence");
    }
    let stripped: String = text.chars().filter(|c| !invisible(*c)).collect();
    let normalized = crate::collapse_spaces(&stripped);
    for (name, regex) in GUARD_RULES.iter() {
        if regex.is_match(&normalized) {
            found.push(name);
        }
    }
    found.sort_unstable();
    found.dedup();
    found.into_iter().map(str::to_owned).collect()
}

fn hit_scan_buffer(hit: &ResearchHit) -> String {
    format!(
        "{}\n{}\n{}\n{}\n{}\n{}\n{}\n{}\n{}",
        hit.title,
        hit.summary,
        hit.extra,
        hit.venue,
        hit.authors.join(" "),
        hit.institutions.join(" "),
        hit.code_urls.join(" "),
        hit.pdf_url,
        hit.url,
    )
}

pub fn filter_hits(hits: Vec<ResearchHit>) -> (Vec<ResearchHit>, Vec<QuarantinedHit>) {
    let mut clean = Vec::new();
    let mut quarantined = Vec::new();
    for hit in hits {
        let rules = scan_text(&hit_scan_buffer(&hit));
        if rules.is_empty() {
            clean.push(hit);
        } else {
            let safe = |s: String| if scan_text(&s).is_empty() { s } else { String::new() };
            quarantined.push(QuarantinedHit {
                source: safe(hit.source),
                id: safe(hit.id),
                url: safe(hit.url),
                rules,
            });
        }
    }
    (clean, quarantined)
}

#[derive(Serialize)]
struct GuardFile {
    path: String,
    rules: Vec<String>,
}
fn decode_guard_bytes(data: &[u8]) -> Option<String> {
    if data.starts_with(&[0xFF, 0xFE]) && data.len() >= 2 {
        let units: Vec<u16> = data[2..]
            .chunks_exact(2)
            .map(|c| u16::from_le_bytes([c[0], c[1]]))
            .collect();
        return Some(String::from_utf16_lossy(&units));
    }
    if data.starts_with(&[0xFE, 0xFF]) && data.len() >= 2 {
        let units: Vec<u16> = data[2..]
            .chunks_exact(2)
            .map(|c| u16::from_be_bytes([c[0], c[1]]))
            .collect();
        return Some(String::from_utf16_lossy(&units));
    }
    if data.contains(&0) {
        return None;
    }
    Some(String::from_utf8_lossy(data).into_owned())
}

fn scan_file(path: &Path, is_root: bool, results: &mut Vec<GuardFile>) -> Result<(), String> {
    let meta = std::fs::symlink_metadata(path).map_err(|e| format!("{}: {e}", path.display()))?;
    if meta.file_type().is_symlink() {
        if is_root {
            results.push(GuardFile {
                path: path.display().to_string(),
                rules: vec!["unscanned-symlink".into()],
            });
        }
        return Ok(());
    }
    if meta.is_dir() {
        let mut entries = std::fs::read_dir(path)
            .map_err(|e| e.to_string())?
            .collect::<Result<Vec<_>, _>>()
            .map_err(|e| e.to_string())?;
        entries.sort_by_key(|e| e.file_name());
        for entry in entries {
            if !matches!(
                entry.file_name().to_str(),
                Some(".git" | "node_modules" | "target" | ".scratch")
            ) {
                scan_file(&entry.path(), false, results)?;
            }
        }
        return Ok(());
    }
    if !meta.is_file() {
        return Ok(());
    }
    if meta.len() > 4 * 1024 * 1024 {
        if is_root {
            results.push(GuardFile {
                path: path.display().to_string(),
                rules: vec!["unscanned-oversize-file".into()],
            });
        }
        return Ok(());
    }
    let data = std::fs::read(path).map_err(|e| e.to_string())?;
    let Some(text) = decode_guard_bytes(&data) else {
        if is_root {
            results.push(GuardFile {
                path: path.display().to_string(),
                rules: vec!["unscanned-binary-file".into()],
            });
        }
        return Ok(());
    };
    let rules = scan_text(&text);
    if !rules.is_empty() {
        results.push(GuardFile {
            path: path.display().to_string(),
            rules,
        });
    }
    Ok(())
}
pub fn execute_guard(args: &[String]) -> Result<(String, bool), String> {
    let mut path = None;
    let mut text = None;
    let mut strict = false;
    let mut json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--strict" => strict = true,
            "--json" => json = true,
            "--path" | "--text" => {
                let key = args[i].as_str();
                i += 1;
                let value = args
                    .get(i)
                    .ok_or_else(|| format!("{key} requires a value"))?
                    .clone();
                if key == "--path" {
                    if path.replace(value).is_some() {
                        return Err("duplicate path".into());
                    }
                } else if text.replace(value).is_some() {
                    return Err("duplicate text".into());
                }
            }
            "-h" | "--help" => {
                return Ok((
                    "Usage: dmb-net guard [--path PATH | --text TEXT | PATH] [--strict] [--json]\n"
                        .into(),
                    false,
                ))
            }
            s if s.starts_with('-') => return Err(format!("unknown flag {s}")),
            s => {
                if path.replace(s.to_owned()).is_some() {
                    return Err("duplicate path".into());
                }
            }
        }
        i += 1;
    }
    if path.is_some() == text.is_some() {
        return Err("provide exactly one path or --text".into());
    }
    let mut results = Vec::new();
    if let Some(path) = path {
        scan_file(Path::new(&path), true, &mut results)?;
    } else if let Some(text) = text {
        let rules = scan_text(&text);
        if !rules.is_empty() {
            results.push(GuardFile {
                path: "<text>".into(),
                rules,
            });
        }
    }
    let flagged = !results.is_empty();
    let output = if json {
        format!(
            "{}\n",
            serde_json::to_string_pretty(&results).map_err(|e| e.to_string())?
        )
    } else if flagged {
        results
            .iter()
            .map(|f| format!("{}: {}\n", f.path, f.rules.join(", ")))
            .collect()
    } else {
        "No suspicious content found.\n".into()
    };
    Ok((output, strict && flagged))
}
pub fn run_guard(args: &[String]) -> Result<(), String> {
    let (out, failed) = execute_guard(args)?;
    print!("{out}");
    if failed {
        Err("guard found suspicious content".into())
    } else {
        Ok(())
    }
}
