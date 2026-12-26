//! The project's words and note types: one canonical term per concept (`GLOSSARY.md`), and a closed set
//! of note types with a home for each (`_meta/schema.md`).

use super::markdown::{code_spans, field, prose_lines, table_rows};
use super::{finding, is_skipped, leaf, parent, Tree};
use crate::slop::Finding;
use dmb_gate_base::util::glob_match;
use regex::Regex;
use std::collections::{BTreeMap, BTreeSet};
use std::sync::LazyLock;

const SCHEMA: &str = "_meta/schema.md";
const CATALOG_FILES: &[&str] =
    &["AGENTS.md", "CLAUDE.md", "CONTEXT.md", "GEMINI.md", "README.md", "_index.md", "index.md", "log.md"];

static DECLARED_TYPE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"^\s*(?:(?:pub(?:\([a-z]+\))?|export|default|abstract|public|final)\s+)*(?:struct|enum|trait|class|interface|type)\s+([A-Z]\w*)")
        .expect("valid regex")
});

#[derive(Default)]
pub(crate) struct Glossary {
    terms: BTreeSet<String>,
    rejected: BTreeMap<String, String>,
}

/// `SpecBoard`, `spec_board` and `Spec board` are the same word.
fn word(name: &str) -> String {
    let mut out = String::with_capacity(name.len() + 4);
    let mut after_lower = false;
    for ch in name.trim().chars() {
        if ch.is_uppercase() && after_lower || matches!(ch, '_' | ' ' | '-') && !out.ends_with('-') {
            out.push('-');
        }
        if !matches!(ch, '_' | ' ' | '-') {
            out.extend(ch.to_lowercase());
        }
        after_lower = ch.is_lowercase() || ch.is_ascii_digit();
    }
    out
}

impl Glossary {
    fn parse(text: &str, file: &str, out: &mut Vec<Finding>) -> Self {
        let mut glossary = Self::default();
        let mut current = String::new();
        for (line, content) in prose_lines(text) {
            if let Some((term, _)) = content.strip_prefix("**").and_then(|rest| rest.split_once("**:")) {
                current = term.trim().to_owned();
                if !glossary.terms.insert(word(term)) {
                    out.push(finding(
                        "glossary-term-duplicate",
                        file,
                        line,
                        format!("`{current}` is defined twice."),
                        "Keep one definition per term.",
                    ));
                }
            } else if let Some(names) = content.strip_prefix("Not:").filter(|_| !current.is_empty()) {
                for name in names.trim_end_matches('.').split(',').filter(|name| !name.trim().is_empty()) {
                    glossary.rejected.insert(word(name), current.clone());
                }
            }
        }
        glossary
    }

    pub(super) fn load(tree: &Tree, file: &str, out: &mut Vec<Finding>) -> Self {
        let Some(text) = tree.read(file) else {
            out.push(finding(
                "glossary-missing",
                file,
                1,
                format!("There is no `{file}`, so nothing fixes what the project's words mean."),
                "Run `dmb gate structure init`, then define each project-specific term once.",
            ));
            return Self::default();
        };
        Self::parse(&text, file, out)
    }

    /// The canonical term, when `name` is a rejected synonym and not itself a term.
    fn canonical(&self, name: &str) -> Option<&str> {
        let name = word(name);
        (!self.terms.contains(&name)).then(|| self.rejected.get(&name).map(String::as_str))?
    }

    pub(super) fn check_paths<'a>(&self, files: impl Iterator<Item = &'a String>, out: &mut Vec<Finding>) {
        let mut seen = BTreeSet::new();
        for file in files.filter(|file| !is_skipped(file)) {
            let mut path = file.as_str();
            while !path.is_empty() && seen.insert(path) {
                let name = leaf(path).split('.').next().unwrap_or("");
                if let Some(term) = self.canonical(name) {
                    out.push(finding(
                        "rejected-synonym",
                        path,
                        1,
                        format!("`{name}` is a rejected word for `{term}`."),
                        "Use the glossary's word in the name, or change the glossary first.",
                    ));
                }
                path = parent(path);
            }
        }
    }

    pub(crate) fn check_types(&self, file: &str, added: &[(usize, String)], out: &mut Vec<Finding>) {
        for (line, text) in added {
            let Some(name) = DECLARED_TYPE.captures(text).and_then(|found| found.get(1)) else { continue };
            if let Some(term) = self.canonical(name.as_str()) {
                out.push(finding(
                    "rejected-synonym",
                    file,
                    *line,
                    format!("Type `{}` uses a rejected word for `{term}`.", name.as_str()),
                    "Use the glossary's word in the name, or change the glossary first.",
                ));
            }
        }
    }
}

/// Every note type the schema allows, with the path patterns it may live at.
fn note_types(text: &str) -> BTreeMap<String, Vec<String>> {
    let lines = prose_lines(text);
    let mut types: BTreeMap<String, Vec<String>> = BTreeMap::new();
    let listed = lines.iter().filter_map(|(_, line)| line.strip_prefix("types:")).flat_map(|names| names.split(','));
    for name in listed.map(str::trim).filter(|name| !name.is_empty()) {
        types.entry(name.to_owned()).or_default();
    }
    let is_type = |cell: &str| cell.trim_matches('`').trim_end_matches(':').eq_ignore_ascii_case("type");
    for (_, row) in table_rows(&lines, is_type) {
        let homes = types.entry(row[0].trim_matches('`').to_owned()).or_default();
        homes.extend(row.get(1).into_iter().flat_map(|cell| home_patterns(cell)));
    }
    types
}

/// `teams/<slug>/{Team Name}.md` becomes `teams/*/*.md`.
fn home_patterns(cell: &str) -> impl Iterator<Item = String> + '_ {
    cell.split('`').skip(1).step_by(2).filter(|span| span.contains(['/', '.'])).map(|span| {
        let mut pattern = String::new();
        let mut inside = false;
        for ch in span.chars() {
            match ch {
                '<' | '{' => {
                    inside = true;
                    pattern.push('*');
                }
                '>' | '}' => inside = false,
                _ if !inside => pattern.push(ch),
                _ => {}
            }
        }
        pattern
    })
}

pub(super) fn schema_folders(tree: &Tree) -> Vec<String> {
    let homes = tree.files.iter().filter(|file| !is_skipped(file)).filter_map(|file| file.strip_suffix(SCHEMA));
    homes.filter(|base| base.is_empty() || base.ends_with('/')).map(|base| base.trim_end_matches('/').to_owned()).collect()
}

fn is_note(path: &str) -> bool {
    path.ends_with(".md") && !CATALOG_FILES.contains(&leaf(path)) && !path.split('/').any(|part| part.starts_with('_'))
}

pub(super) fn check_schema(tree: &Tree, base: &str, nested: &[String], out: &mut Vec<Finding>) {
    let schema = if base.is_empty() { SCHEMA.to_owned() } else { format!("{base}/{SCHEMA}") };
    let types = note_types(&tree.read(&schema).unwrap_or_default());
    if types.is_empty() {
        out.push(finding(
            "schema-has-no-types",
            &schema,
            1,
            "The schema names no note types.".into(),
            "Add a `types: a, b` line, or a table with `type` and `Lives at` columns.",
        ));
        return;
    }
    let allowed = types.keys().map(String::as_str).collect::<Vec<_>>().join(", ");
    let elsewhere = |file: &str| nested.iter().any(|other| other.len() > base.len() && super::is_within(file, other));
    for file in tree.files.iter().filter(|file| super::is_within(file, base) && !is_skipped(file) && !elsewhere(file)) {
        let path = file.strip_prefix(base).unwrap_or(file).trim_start_matches('/');
        if !is_note(path) {
            continue;
        }
        let homes: Vec<&str> = types
            .iter()
            .filter(|(_, homes)| homes.iter().any(|home| glob_match(home, path)))
            .map(|(name, _)| name.as_str())
            .collect();
        let text = tree.read(file).unwrap_or_default();
        let declared = field(&text, "type");
        let (rule, message) = match declared {
            None if homes.is_empty() => continue,
            None => ("note-untyped", format!("This note has no `type:`. Its folder holds `{}` notes.", homes.join("` or `"))),
            Some(name) => match types.get(name) {
                None => ("note-type-unknown", format!("`type: {name}` is not in the schema. It allows {allowed}.")),
                Some(own) if own.is_empty() || homes.contains(&name) => continue,
                Some(own) => ("note-misplaced", format!("A `{name}` note lives at `{}`.", own.join("` or `"))),
            },
        };
        out.push(finding(rule, file, 1, message, "Fix the note. If the schema is out of date, change the schema first."));
    }
}

const INDEX_HEADER: &str = "<!-- generated by dmb gate structure index; do not edit -->";

/// One line per note in a folder, built from each note's frontmatter.
pub(super) fn render_index(tree: &Tree, folder: &str) -> String {
    let title = leaf(folder);
    let title = title.get(..1).map(|first| first.to_uppercase() + &title[1..].to_lowercase()).unwrap_or_default();
    let mut out = format!("{INDEX_HEADER}\n# {title}\n\n");
    for file in tree.files.iter().filter(|file| super::is_within(file, folder)) {
        let path = file[folder.len()..].trim_start_matches('/');
        let is_record = path.matches('/').count() == 1 && path.ends_with("/CONTEXT.md");
        if !is_record && (path.contains('/') || !path.ends_with(".md") || CATALOG_FILES.contains(&path)) {
            continue;
        }
        let text = tree.read(file).unwrap_or_default();
        let heading = text.lines().find_map(|line| line.strip_prefix("# ")).map(str::trim);
        let stem = leaf(path).trim_end_matches(".md");
        let title = field(&text, "title").or(heading).unwrap_or(stem);
        out.push_str(&format!("- [{title}]({})", path.replace(' ', "%20")));
        if let Some(description) = field(&text, "description") {
            out.push_str(&format!(" - {description}"));
        }
        if let Some(status) = field(&text, "status") {
            out.push_str(&format!(" ({status})"));
        }
        out.push('\n');
    }
    out
}

/// Compares below the first line, so an index written by ICM's own `index.py` also counts as current.
pub(super) fn check_index(tree: &Tree, file: &str, out: &mut Vec<Finding>) {
    let Some(text) = tree.read(file).filter(|text| text.starts_with("<!-- generated by")) else { return };
    let body = |text: &str| text.lines().skip(1).map(|line| line.trim_end().to_owned()).collect::<Vec<_>>();
    if body(&text) != body(&render_index(tree, parent(file))) {
        out.push(finding(
            "index-stale",
            file,
            1,
            "This generated index does not match the notes beside it.".into(),
            "Run `dmb gate structure index <folder>`. Never edit an index by hand.",
        ));
    }
}

/// Folder rows of the entry file: line, path and job.
pub(super) fn folder_rows(text: &str) -> Vec<(usize, String, String)> {
    let lines = prose_lines(text);
    let rows = table_rows(&lines, |cell| cell.eq_ignore_ascii_case("folder"));
    rows.into_iter()
        .map(|(line, row)| {
            let path = code_spans(row[0]).next().unwrap_or(row[0]);
            (line, path.trim_start_matches("./").trim_end_matches('/').to_owned(), row.get(1).unwrap_or(&"").to_string())
        })
        .collect()
}

