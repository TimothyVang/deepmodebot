//! The little Markdown the structure gate reads: headings, tables, links, code spans, frontmatter.

use regex::Regex;
use std::sync::LazyLock;

static LINK: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"\]\((<[^>]+>|[^)\s]+)[^)]*\)").expect("valid regex"));
static IMPORT: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"^@([^~/\s][^\s:]*\.md)$").expect("valid regex"));
static PLACEHOLDER: LazyLock<Regex> = LazyLock::new(|| Regex::new(r"\{[A-Za-z][^{}]*\}").expect("valid regex"));

pub(super) type Line<'a> = (usize, &'a str);

/// One-based lines outside fenced code blocks.
pub(super) fn prose_lines(text: &str) -> Vec<Line<'_>> {
    let mut fence: Option<&str> = None;
    let mut lines = Vec::new();
    for (index, line) in text.lines().enumerate() {
        let mark = line.trim_start().get(..3).filter(|mark| matches!(*mark, "```" | "~~~"));
        match (fence, mark) {
            (Some(open), Some(mark)) if open == mark => fence = None,
            (Some(_), _) => {}
            (None, Some(mark)) => fence = Some(mark),
            (None, None) => lines.push((index + 1, line)),
        }
    }
    lines
}

pub(super) fn heading(line: &str) -> Option<(usize, &str)> {
    let level = line.bytes().take_while(|byte| *byte == b'#').count();
    let title = line.get(level..)?.strip_prefix(' ')?;
    (1..=6).contains(&level).then(|| (level, title.trim().trim_end_matches('#').trim_end()))
}

/// The lines under a heading, up to the next heading of the same or a higher level.
pub(super) fn section<'a>(lines: &[Line<'a>], name: &str) -> Option<Vec<Line<'a>>> {
    let (start, level) = lines.iter().enumerate().find_map(|(index, (_, line))| {
        let (level, title) = heading(line)?;
        title.eq_ignore_ascii_case(name).then_some((index, level))
    })?;
    let ends = |line: &str| heading(line).is_some_and(|(other, _)| other <= level);
    Some(lines[start + 1..].iter().take_while(|(_, line)| !ends(line)).copied().collect())
}

fn cells(line: &str) -> Vec<&str> {
    line.trim().trim_matches('|').split('|').map(str::trim).collect()
}

/// Rows of every table whose first header cell satisfies `is_header`.
pub(super) fn table_rows<'a>(lines: &[Line<'a>], is_header: impl Fn(&str) -> bool) -> Vec<(usize, Vec<&'a str>)> {
    let mut rows = Vec::new();
    let mut in_table = false;
    let mut wanted = false;
    for (number, line) in lines {
        if !line.trim_start().starts_with('|') {
            in_table = false;
            continue;
        }
        let row = cells(line);
        if !in_table {
            in_table = true;
            wanted = is_header(row[0]);
        } else if wanted && !row[0].trim_matches([':', '-', ' ']).is_empty() {
            rows.push((*number, row));
        }
    }
    rows
}

pub(super) fn code_spans(line: &str) -> impl Iterator<Item = &str> {
    let closed = line.matches('`').count() / 2;
    line.split('`').skip(1).step_by(2).take(closed).filter(|span| !span.contains(char::is_whitespace))
}

fn without_code(line: &str) -> String {
    line.split('`').step_by(2).collect::<Vec<_>>().join("``")
}

pub(super) fn has_placeholder(line: &str) -> bool {
    PLACEHOLDER.is_match(&without_code(line))
}

/// Relative link targets on a line. Web links, anchors and `{placeholders}` are left out.
pub(super) fn relative_links(line: &str) -> Vec<String> {
    let text = without_code(line);
    let links = LINK.captures_iter(&text).map(|found| found[1].trim_matches(['<', '>']).to_owned());
    let import = IMPORT.captures(line.trim()).map(|found| found[1].to_owned());
    links.chain(import).filter(|target| is_relative(target)).collect()
}

fn is_relative(target: &str) -> bool {
    let scheme = target.split_once(':').is_some_and(|(scheme, _)| scheme.bytes().all(|b| b.is_ascii_alphanumeric()));
    !scheme && !target.starts_with(['#', '/']) && !target.contains('{')
}

pub(super) fn front_matter(text: &str) -> &str {
    let text = text.trim_start_matches('\u{feff}');
    text.strip_prefix("---")
        .and_then(|rest| rest.find("\n---").map(|end| &rest[..end]))
        .unwrap_or("")
}

pub(super) fn field<'a>(text: &'a str, name: &str) -> Option<&'a str> {
    let value = front_matter(text)
        .lines()
        .find_map(|line| line.strip_prefix(name)?.strip_prefix(':'))?
        .trim();
    let value = match value.chars().next()? {
        quote @ ('"' | '\'') => value[1..].split(quote).next()?,
        _ => value.split(" #").next()?.trim_end(),
    };
    (!value.is_empty()).then_some(value)
}

/// `.md` paths a note names in its `consumes:` and `produces:` lines.
pub(super) fn typed_links(text: &str) -> Vec<&str> {
    front_matter(text)
        .lines()
        .filter(|line| line.starts_with("consumes:") || line.starts_with("produces:"))
        .flat_map(|line| line.split(['[', ']', ',', '"', '\'', ' ']))
        .filter(|target| target.ends_with(".md") && is_relative(target))
        .collect()
}

/// Joins a relative path onto a folder. `None` when it leaves the root.
pub(super) fn join(folder: &str, target: &str) -> Option<String> {
    let target = target.split('#').next()?.replace("%20", " ");
    let mut parts: Vec<&str> = folder.split('/').filter(|part| !part.is_empty()).collect();
    for part in target.split('/') {
        match part {
            "" | "." => {}
            ".." => {
                parts.pop()?;
            }
            _ => parts.push(part),
        }
    }
    Some(parts.join("/"))
}
