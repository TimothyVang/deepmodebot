use crate::util::{normalize_rel, SKIP_DIRS};
use regex::Regex;
use serde::Serialize;
use serde_json::{json, Value};
use std::collections::{BTreeMap, BTreeSet};
use std::fs::{self, File};
use std::io::Read;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;
use zip::ZipArchive;

const EXCEL_ERRORS: &[&str] = &["#REF!", "#DIV/0!", "#VALUE!", "#NAME?", "#N/A", "#NUM!", "#NULL!"];
const SUPPORTED_EXTS: &[&str] = &["xlsx", "pptx", "docx", "pdf"];

#[derive(Clone, Debug, Serialize, PartialEq, Eq)]
pub struct DocFinding {
    pub file: String,
    pub severity: &'static str,
    pub rule: &'static str,
    pub message: String,
}

#[derive(Clone, Debug, Serialize)]
pub struct DocSummary {
    pub file: String,
    pub kind: &'static str,
    pub stats: Value,
}

#[derive(Clone, Debug, Serialize)]
pub struct DocReport {
    pub ok: bool,
    pub files_checked: usize,
    pub errors: usize,
    pub warnings: usize,
    pub documents: Vec<DocSummary>,
    pub findings: Vec<DocFinding>,
}

// --- Lightweight strict-enough XML DOM parser for OOXML ---

#[derive(Clone, Debug)]
struct XmlNode {
    local_name: String,
    attrs: BTreeMap<String, String>,
    children: Vec<XmlNode>,
    text: String,
}

impl XmlNode {
    fn attr(&self, name: &str) -> Option<&str> {
        self.attrs.get(name).map(String::as_str)
    }

    fn iter_by_local<'a>(&'a self, name: &str, out: &mut Vec<&'a XmlNode>) {
        if self.local_name == name {
            out.push(self);
        }
        for child in &self.children {
            child.iter_by_local(name, out);
        }
    }

    fn find_child(&self, local: &str) -> Option<&XmlNode> {
        self.children.iter().find(|c| c.local_name == local)
    }

    fn collect_text_of(&self, local: &str) -> String {
        let mut nodes = Vec::new();
        self.iter_by_local(local, &mut nodes);
        let mut s = String::new();
        for n in nodes {
            s.push_str(&n.text);
        }
        s
    }
}

fn decode_xml_entities(input: &str) -> String {
    if !input.contains('&') {
        return input.to_string();
    }
    let mut out = String::with_capacity(input.len());
    let bytes = input.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'&' {
            if let Some(rel_semi) = input[i..].find(';') {
                let ent = &input[i + 1..i + rel_semi];
                let decoded = match ent {
                    "amp" => Some("&".to_string()),
                    "lt" => Some("<".to_string()),
                    "gt" => Some(">".to_string()),
                    "quot" => Some("\"".to_string()),
                    "apos" => Some("'".to_string()),
                    s if s.starts_with("#x") || s.starts_with("#X") => {
                        u32::from_str_radix(&s[2..], 16)
                            .ok()
                            .and_then(char::from_u32)
                            .map(|c| c.to_string())
                    }
                    s if s.starts_with('#') => s[1..]
                        .parse::<u32>()
                        .ok()
                        .and_then(char::from_u32)
                        .map(|c| c.to_string()),
                    _ => None,
                };
                if let Some(d) = decoded {
                    out.push_str(&d);
                    i += rel_semi + 1;
                    continue;
                }
            }
        }
        let ch = input[i..].chars().next().expect("checked invariant");
        out.push(ch);
        i += ch.len_utf8();
    }
    out
}

fn parse_xml_attrs(raw: &str) -> Result<BTreeMap<String, String>, String> {
    let mut attrs = BTreeMap::new();
    let bytes = raw.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        while i < bytes.len() && bytes[i].is_ascii_whitespace() {
            i += 1;
        }
        if i >= bytes.len() || bytes[i] == b'/' {
            break;
        }
        let ks = i;
        while i < bytes.len()
            && !bytes[i].is_ascii_whitespace()
            && bytes[i] != b'='
            && bytes[i] != b'/'
        {
            i += 1;
        }
        let key = raw[ks..i].to_string();
        if key.is_empty() {
            return Err("malformed XML attribute name".to_string());
        }
        while i < bytes.len() && bytes[i].is_ascii_whitespace() {
            i += 1;
        }
        if i >= bytes.len() || bytes[i] != b'=' {
            return Err(format!("expected '=' after attribute {key}"));
        }
        i += 1;
        while i < bytes.len() && bytes[i].is_ascii_whitespace() {
            i += 1;
        }
        if i >= bytes.len() || (bytes[i] != b'"' && bytes[i] != b'\'') {
            return Err(format!("expected quoted attribute value for {key}"));
        }
        let q = bytes[i];
        i += 1;
        let vs = i;
        while i < bytes.len() && bytes[i] != q {
            i += 1;
        }
        if i >= bytes.len() {
            return Err(format!("unterminated attribute value for {key}"));
        }
        let val = decode_xml_entities(&raw[vs..i]);
        i += 1;
        let local_key = key.rsplit(':').next().unwrap_or(&key).to_string();
        attrs.insert(local_key, val);
    }
    Ok(attrs)
}

fn parse_xml(input: &str) -> Result<XmlNode, String> {
    let s = input.strip_prefix('\u{feff}').unwrap_or(input);
    let bytes = s.as_bytes();
    let mut i = 0usize;
    let mut stack: Vec<(String, XmlNode)> = Vec::new();
    let mut root: Option<XmlNode> = None;

    while i < bytes.len() {
        if bytes[i] == b'<' {
            if s[i..].starts_with("<!--") {
                let end = s[i + 4..]
                    .find("-->")
                    .ok_or_else(|| "unterminated XML comment".to_string())?;
                i = i + 4 + end + 3;
                continue;
            }
            if s[i..].starts_with("<![CDATA[") {
                let end = s[i + 9..]
                    .find("]]>")
                    .ok_or_else(|| "unterminated CDATA section".to_string())?;
                let cdata = &s[i + 9..i + 9 + end];
                if let Some((_, top)) = stack.last_mut() {
                    top.text.push_str(cdata);
                }
                i = i + 9 + end + 3;
                continue;
            }
            if s[i..].starts_with("<?") {
                let end = s[i + 2..]
                    .find("?>")
                    .ok_or_else(|| "unterminated XML processing instruction".to_string())?;
                i = i + 2 + end + 2;
                continue;
            }
            if s[i..].starts_with("<!") {
                let end = s[i + 2..]
                    .find('>')
                    .ok_or_else(|| "unterminated XML declaration".to_string())?;
                i = i + 2 + end + 1;
                continue;
            }
            // Find closing '>' outside quotes
            let mut j = i + 1;
            let mut q: Option<u8> = None;
            while j < bytes.len() {
                let b = bytes[j];
                if let Some(qc) = q {
                    if b == qc {
                        q = None;
                    }
                } else if b == b'"' || b == b'\'' {
                    q = Some(b);
                } else if b == b'>' {
                    break;
                }
                j += 1;
            }
            if j >= bytes.len() {
                return Err("unterminated XML tag".to_string());
            }
            let raw_tag = s[i + 1..j].trim();
            i = j + 1;
            if let Some(close_name) = raw_tag.strip_prefix('/') {
                let close_full = close_name.trim();
                let Some((open_full, node)) = stack.pop() else {
                    return Err(format!("unexpected closing tag </{close_full}>"));
                };
                if open_full != close_full {
                    return Err(format!(
                        "mismatched closing tag </{close_full}> for <{open_full}>"
                    ));
                }
                if let Some((_, parent)) = stack.last_mut() {
                    parent.children.push(node);
                } else {
                    root = Some(node);
                }
            } else {
                let self_closing = raw_tag.ends_with('/');
                let body = raw_tag.strip_suffix('/').unwrap_or(raw_tag).trim_end();
                let name_end = body
                    .find(|c: char| c.is_ascii_whitespace())
                    .unwrap_or(body.len());
                let full_name = body[..name_end].to_string();
                if full_name.is_empty() {
                    return Err("empty XML tag name".to_string());
                }
                let local_name = full_name
                    .rsplit(':')
                    .next()
                    .unwrap_or(&full_name)
                    .to_string();
                let attrs = parse_xml_attrs(&body[name_end..])?;
                let node = XmlNode {
                    local_name,
                    attrs,
                    children: Vec::new(),
                    text: String::new(),
                };
                if self_closing {
                    if let Some((_, parent)) = stack.last_mut() {
                        parent.children.push(node);
                    } else {
                        root = Some(node);
                    }
                } else {
                    stack.push((full_name, node));
                }
            }
        } else {
            let next_lt = s[i..].find('<').map(|p| i + p).unwrap_or(bytes.len());
            if let Some((_, top)) = stack.last_mut() {
                top.text.push_str(&decode_xml_entities(&s[i..next_lt]));
            }
            i = next_lt;
        }
    }
    if !stack.is_empty() {
        return Err(format!("unclosed XML tag <{}>", stack.last().expect("checked invariant").0));
    }
    root.ok_or_else(|| "empty XML document".to_string())
}

fn read_zip_text(zf: &mut ZipArchive<File>, name: &str) -> Result<String, String> {
    let mut entry = zf
        .by_name(name)
        .map_err(|e| format!("missing zip entry {name}: {e}"))?;
    let mut buf = String::new();
    entry
        .read_to_string(&mut buf)
        .map_err(|e| format!("failed to read {name}: {e}"))?;
    Ok(buf)
}

fn posix_normpath(path: &str) -> String {
    let mut parts: Vec<&str> = Vec::new();
    for seg in path.split('/') {
        match seg {
            "" | "." => {}
            ".." => {
                parts.pop();
            }
            other => parts.push(other),
        }
    }
    parts.join("/")
}

fn posix_dirname(path: &str) -> &str {
    match path.rsplit_once('/') {
        Some((dir, _)) => dir,
        None => "",
    }
}

fn check_ooxml_rels(zf: &mut ZipArchive<File>, rel_file: &str, findings: &mut Vec<DocFinding>) {
    let names: BTreeSet<String> = (0..zf.len())
        .filter_map(|i| zf.by_index(i).ok().map(|e| e.name().to_string()))
        .collect();
    let rels_items: Vec<String> = names
        .iter()
        .filter(|n| n.ends_with(".rels"))
        .cloned()
        .collect();
    for item in rels_items {
        let Ok(xml_text) = read_zip_text(zf, &item) else {
            continue;
        };
        let root = match parse_xml(&xml_text) {
            Ok(n) => n,
            Err(err) => {
                findings.push(DocFinding {
                    file: rel_file.to_string(),
                    severity: "error",
                    rule: "ooxml-xml-parse",
                    message: format!("{item}: {err}"),
                });
                continue;
            }
        };
        let base_dir = posix_dirname(posix_dirname(&item));
        let mut rel_nodes = Vec::new();
        root.iter_by_local("Relationship", &mut rel_nodes);
        for rel_node in rel_nodes {
            if rel_node
                .attr("TargetMode")
                .is_some_and(|m| m.eq_ignore_ascii_case("external"))
            {
                continue;
            }
            let target = rel_node.attr("Target").unwrap_or("");
            if target.is_empty() || target.starts_with('#') {
                continue;
            }
            let resolved = if let Some(stripped) = target.strip_prefix('/') {
                posix_normpath(stripped)
            } else if base_dir.is_empty() {
                posix_normpath(target)
            } else {
                posix_normpath(&format!("{base_dir}/{target}"))
            };
            if !names.contains(&resolved) {
                findings.push(DocFinding {
                    file: rel_file.to_string(),
                    severity: "error",
                    rule: "ooxml-broken-rel",
                    message: format!("{item} references missing archive member '{resolved}'"),
                });
            }
        }
    }
}

fn summary_label_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"(?i)^\s*(?:total|subtotal|grand\s+total|net\s+income|ebitda|gross\s+profit)\b")
            .expect("valid regex")
    })
}

fn number_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^-?\d+(?:\.\d+)?$").expect("valid regex"))
}

fn audit_xlsx(path: &Path, rel_file: &str) -> Result<(DocSummary, Vec<DocFinding>), String> {
    let file = File::open(path).map_err(|e| e.to_string())?;
    let mut zf = ZipArchive::new(file).map_err(|e| e.to_string())?;
    let mut findings = Vec::new();
    check_ooxml_rels(&mut zf, rel_file, &mut findings);

    let names: Vec<String> = (0..zf.len())
        .filter_map(|i| zf.by_index(i).ok().map(|e| e.name().to_string()))
        .collect();

    let mut shared: Vec<String> = Vec::new();
    if names.iter().any(|n| n == "xl/sharedStrings.xml") {
        let sxml = read_zip_text(&mut zf, "xl/sharedStrings.xml")?;
        let sroot = parse_xml(&sxml)?;
        let mut sis = Vec::new();
        sroot.iter_by_local("si", &mut sis);
        for si in sis {
            shared.push(si.collect_text_of("t"));
        }
    }

    let mut sheet_files: Vec<String> = names
        .into_iter()
        .filter(|n| n.starts_with("xl/worksheets/sheet") && n.ends_with(".xml"))
        .collect();
    sheet_files.sort();
    let sheets = sheet_files.len();
    let mut formulas = 0usize;
    let mut error_cells = 0usize;

    if sheet_files.is_empty() {
        findings.push(DocFinding {
            file: rel_file.to_string(),
            severity: "error",
            rule: "xlsx-empty",
            message: "Workbook has no worksheets".to_string(),
        });
    }

    for sf in &sheet_files {
        let wxml = read_zip_text(&mut zf, sf)?;
        let wroot = parse_xml(&wxml)?;
        let mut rows = Vec::new();
        wroot.iter_by_local("row", &mut rows);
        for row in rows {
            let cells: Vec<&XmlNode> = row.children.iter().filter(|c| c.local_name == "c").collect();
            let mut first_text = String::new();
            for (idx, c) in cells.iter().enumerate() {
                let cell_ref = c.attr("r").unwrap_or("?");
                let ctype = c.attr("t").unwrap_or("");
                let f_el = c.find_child("f");
                let v_el = c.find_child("v");
                let is_el = c.find_child("is");
                let val = v_el.map(|v| v.text.trim()).unwrap_or("");
                let text_val = if ctype == "s" {
                    val.parse::<usize>()
                        .ok()
                        .and_then(|i| shared.get(i))
                        .cloned()
                        .unwrap_or_else(|| val.to_string())
                } else if ctype == "inlineStr" {
                    is_el.map(|n| n.collect_text_of("t")).unwrap_or_default()
                } else {
                    val.to_string()
                };
                if idx == 0 {
                    first_text = text_val.clone();
                }
                if let Some(f) = f_el {
                    formulas += 1;
                    let ftxt = f.text.trim();
                    if EXCEL_ERRORS.iter().any(|err| ftxt.contains(err)) {
                        error_cells += 1;
                        findings.push(DocFinding {
                            file: rel_file.to_string(),
                            severity: "error",
                            rule: "xlsx-formula-error",
                            message: format!("{sf}:{cell_ref} formula contains error literal ({ftxt})"),
                        });
                    }
                }
                if ctype == "e" || EXCEL_ERRORS.contains(&text_val.as_str()) {
                    error_cells += 1;
                    findings.push(DocFinding {
                        file: rel_file.to_string(),
                        severity: "error",
                        rule: "xlsx-cell-error",
                        message: format!("{sf}:{cell_ref} evaluates to error '{text_val}'"),
                    });
                }
                if idx > 0
                    && summary_label_re().is_match(&first_text)
                    && f_el.is_none()
                    && !val.is_empty()
                    && number_re().is_match(val)
                {
                    findings.push(DocFinding {
                        file: rel_file.to_string(),
                        severity: "warning",
                        rule: "xlsx-hardcoded-total",
                        message: format!(
                            "{sf}:{cell_ref} on summary row '{first_text}' has hardcoded number {val} instead of a formula"
                        ),
                    });
                }
            }
        }
    }

    Ok((
        DocSummary {
            file: rel_file.to_string(),
            kind: "xlsx",
            stats: json!({"sheets": sheets, "formulas": formulas, "error_cells": error_cells}),
        },
        findings,
    ))
}

fn audit_pptx(path: &Path, rel_file: &str) -> Result<(DocSummary, Vec<DocFinding>), String> {
    static SLIDE_RE: OnceLock<Regex> = OnceLock::new();
    let slide_re = SLIDE_RE.get_or_init(|| Regex::new(r"^ppt/slides/slide\d+\.xml$").expect("valid regex"));

    let file = File::open(path).map_err(|e| e.to_string())?;
    let mut zf = ZipArchive::new(file).map_err(|e| e.to_string())?;
    let mut findings = Vec::new();
    check_ooxml_rels(&mut zf, rel_file, &mut findings);

    let mut slides: Vec<String> = (0..zf.len())
        .filter_map(|i| zf.by_index(i).ok().map(|e| e.name().to_string()))
        .filter(|n| slide_re.is_match(n))
        .collect();
    slides.sort();
    if slides.is_empty() {
        findings.push(DocFinding {
            file: rel_file.to_string(),
            severity: "error",
            rule: "pptx-no-slides",
            message: "Presentation contains 0 slides".to_string(),
        });
    }
    for sl in &slides {
        let sxml = read_zip_text(&mut zf, sl)?;
        let sroot = parse_xml(&sxml)?;
        let mut shapes = Vec::new();
        sroot.iter_by_local("sp", &mut shapes);
        let mut total_words = 0usize;
        for sp in shapes {
            let joined = sp
                .collect_text_of("t")
                .split_whitespace()
                .collect::<Vec<_>>()
                .join(" ");
            total_words += joined.split_whitespace().count();
            if joined.contains("{{") && joined.contains("}}") {
                let preview: String = joined.chars().take(60).collect();
                findings.push(DocFinding {
                    file: rel_file.to_string(),
                    severity: "error",
                    rule: "pptx-unfilled-placeholder",
                    message: format!("{sl} still contains template token in '{preview}'"),
                });
            }
        }
        if total_words == 0 {
            findings.push(DocFinding {
                file: rel_file.to_string(),
                severity: "warning",
                rule: "pptx-blank-slide",
                message: format!("{sl} has zero text words"),
            });
        } else if total_words > 140 {
            findings.push(DocFinding {
                file: rel_file.to_string(),
                severity: "warning",
                rule: "pptx-dense-slide",
                message: format!("{sl} has {total_words} words (>140 risk text overflow)"),
            });
        }
    }
    Ok((
        DocSummary {
            file: rel_file.to_string(),
            kind: "pptx",
            stats: json!({"slides": slides.len()}),
        },
        findings,
    ))
}

fn audit_docx(path: &Path, rel_file: &str) -> Result<(DocSummary, Vec<DocFinding>), String> {
    let file = File::open(path).map_err(|e| e.to_string())?;
    let mut zf = ZipArchive::new(file).map_err(|e| e.to_string())?;
    let mut findings = Vec::new();
    check_ooxml_rels(&mut zf, rel_file, &mut findings);

    let has_doc = (0..zf.len()).any(|i| zf.by_index(i).ok().is_some_and(|e| e.name() == "word/document.xml"));
    let mut paragraphs = 0usize;
    if !has_doc {
        findings.push(DocFinding {
            file: rel_file.to_string(),
            severity: "error",
            rule: "docx-missing-body",
            message: "Missing word/document.xml".to_string(),
        });
    } else {
        let dxml = read_zip_text(&mut zf, "word/document.xml")?;
        let droot = parse_xml(&dxml)?;
        let mut p_nodes = Vec::new();
        droot.iter_by_local("p", &mut p_nodes);
        paragraphs = p_nodes.len();
        let mut t_nodes = Vec::new();
        droot.iter_by_local("t", &mut t_nodes);
        let body_txt = t_nodes
            .iter()
            .map(|t| t.text.as_str())
            .collect::<Vec<_>>()
            .join(" ");
        if body_txt.contains("{{") && body_txt.contains("}}") {
            findings.push(DocFinding {
                file: rel_file.to_string(),
                severity: "error",
                rule: "docx-unfilled-placeholder",
                message: "Document contains unfilled {{...}} placeholder tokens".to_string(),
            });
        }
        if body_txt.trim().is_empty() {
            findings.push(DocFinding {
                file: rel_file.to_string(),
                severity: "warning",
                rule: "docx-empty-text",
                message: "Document contains zero visible text characters".to_string(),
            });
        }
    }
    Ok((
        DocSummary {
            file: rel_file.to_string(),
            kind: "docx",
            stats: json!({"paragraphs": paragraphs}),
        },
        findings,
    ))
}

fn audit_pdf(path: &Path, rel_file: &str) -> Result<(DocSummary, Vec<DocFinding>), String> {
    let data = fs::read(path).map_err(|e| e.to_string())?;
    let mut findings = Vec::new();
    if !data.starts_with(b"%PDF-") {
        findings.push(DocFinding {
            file: rel_file.to_string(),
            severity: "error",
            rule: "pdf-header",
            message: "File does not start with %PDF- header".to_string(),
        });
    }
    let tail_start = data.len().saturating_sub(2048);
    if !data[tail_start..].windows(5).any(|w| w == b"%%EOF") {
        findings.push(DocFinding {
            file: rel_file.to_string(),
            severity: "error",
            rule: "pdf-eof",
            message: "PDF is truncated or missing trailing %%EOF marker".to_string(),
        });
    }
    // Count /Type /Page (not /Pages)
    let latin1: String = data.iter().map(|&b| b as char).collect();
    static TYPE_PAGE_RE: OnceLock<Regex> = OnceLock::new();
    let page_re = TYPE_PAGE_RE.get_or_init(|| Regex::new(r"/Type\s*/Page([^A-Za-z0-9_]|$)").expect("valid regex"));
    let pages = page_re.find_iter(&latin1).count();
    let has_count = data.windows(6).any(|w| w == b"/Count");
    if pages == 0 && !has_count {
        findings.push(DocFinding {
            file: rel_file.to_string(),
            severity: "error",
            rule: "pdf-no-pages",
            message: "No PDF Page objects detected".to_string(),
        });
    }
    Ok((
        DocSummary {
            file: rel_file.to_string(),
            kind: "pdf",
            stats: json!({"approx_pages": pages, "bytes": data.len()}),
        },
        findings,
    ))
}

pub fn audit_path(target: &Path) -> Result<DocReport, String> {
    if !target.exists() {
        return Err(format!("target does not exist: {}", target.display()));
    }
    let resolved = dmb_core::paths::real_path(target);
    let (files, base) = if resolved.is_file() {
        (
            vec![resolved.clone()],
            resolved.parent().unwrap_or(&resolved).to_path_buf(),
        )
    } else {
        (
            crate::util::walk_files(&resolved, Some(SUPPORTED_EXTS), SKIP_DIRS),
            resolved.clone(),
        )
    };

    let mut all_findings = Vec::new();
    let mut checked = Vec::new();
    for f in &files {
        let rel = if resolved.is_file() {
            f.file_name()
                .and_then(|s| s.to_str())
                .unwrap_or("doc")
                .to_string()
        } else {
            normalize_rel(&base, f)
        };
        let ext = f
            .extension()
            .and_then(|e| e.to_str())
            .map(|s| s.to_ascii_lowercase())
            .unwrap_or_default();
        let res = match ext.as_str() {
            "xlsx" => audit_xlsx(f, &rel),
            "pptx" => audit_pptx(f, &rel),
            "docx" => audit_docx(f, &rel),
            "pdf" => audit_pdf(f, &rel),
            _ => {
                return Err(format!(
                    "unsupported document extension '.{ext}' (expected .xlsx, .pptx, .docx, .pdf)"
                ));
            }
        };
        match res {
            Ok((sum, fnds)) => {
                checked.push(sum);
                all_findings.extend(fnds);
            }
            Err(err) => {
                all_findings.push(DocFinding {
                    file: rel,
                    severity: "error",
                    rule: "corrupt-container",
                    message: err,
                });
            }
        }
    }
    let errors = all_findings.iter().filter(|f| f.severity == "error").count();
    let warnings = all_findings.iter().filter(|f| f.severity == "warning").count();
    Ok(DocReport {
        ok: errors == 0,
        files_checked: checked.len(),
        errors,
        warnings,
        documents: checked,
        findings: all_findings,
    })
}

pub fn run(args: &[String]) -> ExitCode {
    let mut target: Option<PathBuf> = None;
    let mut strict = false;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                target = Some(PathBuf::from(&args[i + 1]));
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
                target = Some(PathBuf::from(other));
                i += 1;
            }
            _ => i += 1,
        }
    }
    let target = target.unwrap_or_else(|| PathBuf::from("."));
    let rep = match audit_path(&target) {
        Ok(r) => r,
        Err(e) => {
            eprintln!("error: {e}");
            return ExitCode::from(2);
        }
    };
    let failed = !rep.ok || (strict && rep.warnings > 0);
    if as_json {
        println!("{}", serde_json::to_string_pretty(&rep).expect("valid json"));
    } else {
        let status = if failed { "FAIL" } else { "OK" };
        println!(
            "dmb-gate docs [{}]: {} file(s), {} error(s), {} warning(s)",
            status, rep.files_checked, rep.errors, rep.warnings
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
    use std::io::Write;
    use zip::write::SimpleFileOptions;
    use zip::ZipWriter;

    fn make_zip(path: &Path, entries: &[(&str, &str)]) {
        let f = File::create(path).unwrap();
        let mut zw = ZipWriter::new(f);
        let opts = SimpleFileOptions::default();
        for (name, body) in entries {
            zw.start_file(*name, opts).unwrap();
            zw.write_all(body.as_bytes()).unwrap();
        }
        zw.finish().unwrap();
    }

    #[test]
    fn audits_xlsx_pptx_docx_and_pdf_deterministically() {
        let repo = crate::tests::TestRepo::new("docs");

        let xlsx = repo.0.join("model.xlsx");
        make_zip(
            &xlsx,
            &[(
                "xl/worksheets/sheet1.xml",
                r#"<?xml version="1.0"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1">
      <c r="A1" t="inlineStr"><is><t>Total Revenue</t></is></c>
      <c r="B1"><v>500</v></c>
      <c r="C1" t="e"><f>SUM(#REF!)</f><v>#REF!</v></c>
    </row>
  </sheetData>
</worksheet>"#,
            )],
        );

        let pptx = repo.0.join("deck.pptx");
        make_zip(
            &pptx,
            &[(
                "ppt/slides/slide1.xml",
                r#"<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Hello {{CLIENT}}</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>"#,
            )],
        );

        let docx = repo.0.join("report.docx");
        make_zip(
            &docx,
            &[(
                "word/document.xml",
                r#"<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Summary {{TODO}}</w:t></w:r></w:p></w:body></w:document>"#,
            )],
        );

        let bad_pdf = repo.0.join("broken.pdf");
        fs::write(&bad_pdf, b"not a pdf").unwrap();

        let good_pdf = repo.0.join("good.pdf");
        fs::write(&good_pdf, b"%PDF-1.7\n1 0 obj << /Type /Page >> endobj\n%%EOF\n").unwrap();

        let rep = audit_path(&repo.0).unwrap();
        assert!(!rep.ok);
        assert_eq!(rep.files_checked, 5);
        let rules: Vec<&str> = rep.findings.iter().map(|f| f.rule).collect();
        for expected in [
            "xlsx-formula-error",
            "xlsx-cell-error",
            "xlsx-hardcoded-total",
            "pptx-unfilled-placeholder",
            "docx-unfilled-placeholder",
            "pdf-header",
            "pdf-eof",
            "pdf-no-pages",
        ] {
            assert!(rules.contains(&expected), "missing {expected} in {rules:?}");
        }
        let good = audit_path(&good_pdf).unwrap();
        assert!(good.ok, "expected good pdf ok: {:?}", good.findings);
    }
}
