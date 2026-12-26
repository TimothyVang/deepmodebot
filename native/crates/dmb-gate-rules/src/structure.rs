//! Folder structure and ontology gate, after the Interpretable Context Methodology (arXiv:2603.16021).
//!
//! The entry file (`AGENTS.md`) is the map: every top-level folder has one row and one job. Numbered
//! stages carry contracts. Notes and names use the project's own closed vocabulary.

mod markdown;
mod ontology;
mod stages;

use crate::slop::{parse_xml_attr, read_target_source, Finding};
use dmb_gate_base::util::{gate_args, normalize_rel, strip_xml_comments, walk_files, SKIP_DIRS};
use dmb_core::process::new_command;
use markdown::has_placeholder;
pub(crate) use ontology::Glossary;
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

const USAGE: &str = "dmb gate structure [scan|init|index FOLDER] [--root DIR] [--staged] [--json]";
const POLICY: &str = ".deepmodebot/policy.xml";
const LEDGER: &str = ".deepmodebot/rules/ledger.json";
const POLICY_LINE: &str = "<structure required=\"true\" entry=\"AGENTS.md\" glossary=\"GLOSSARY.md\"/>";
const MAP_HEADING: &str = "## Where things live";
const MAP_HEADER: &str = "| Folder | Its one job |\n|---|---|\n";
const MAX_READ_BYTES: u64 = 4 * 1024 * 1024;
const POINTER_FILES: &[&str] = &["CLAUDE.md", "GEMINI.md"];
const VAGUE_FOLDERS: &[&str] = &["misc", "miscellaneous", "other", "random", "stuff", "various"];
const UNGOVERNED: &[&str] = &["_archive", "_templates", "raw"];

fn finding(rule: &'static str, file: &str, line: usize, message: String, fix: &'static str) -> Finding {
    Finding { severity: "P1", rule, file: file.to_owned(), line, message, fix }
}

fn leaf(path: &str) -> &str {
    path.rsplit('/').next().unwrap_or(path)
}

fn parent(path: &str) -> &str {
    path.rsplit_once('/').map_or("", |(folder, _)| folder)
}

fn is_within(path: &str, folder: &str) -> bool {
    folder.is_empty() || path.strip_prefix(folder).is_some_and(|rest| rest.starts_with('/'))
}

fn is_skipped(path: &str) -> bool {
    path.split('/').any(|part| part.starts_with('.') || UNGOVERNED.contains(&part) || SKIP_DIRS.contains(&part))
}

struct Tree {
    root: PathBuf,
    staged: bool,
    files: BTreeSet<String>,
    folders: BTreeSet<String>,
}

impl Tree {
    /// Files git tracks or would add. A folder git ignores or does not know is walked instead.
    fn load(root: &Path, staged: bool) -> Self {
        let scope: &[&str] = if staged { &["--cached"] } else { &["--cached", "--others", "--deleted", "--exclude-standard"] };
        let output = new_command("git").arg("-C").arg(root).args(["ls-files", "-t", "-z"]).args(scope).output();
        let listed = output.ok().filter(|out| out.status.success()).map(|out| out.stdout).unwrap_or_default();
        let listed = String::from_utf8_lossy(&listed);
        let tagged = || listed.split_terminator('\0').filter_map(|entry| entry.split_once(' '));
        let mut files: BTreeSet<String> = tagged().map(|(_, path)| path.to_owned()).collect();
        for (_, deleted) in tagged().filter(|(tag, _)| *tag == "R") {
            files.remove(deleted);
        }
        if files.is_empty() && !staged {
            files = walk_files(root, None, SKIP_DIRS).iter().map(|path| normalize_rel(root, path)).collect();
        }
        let mut folders = BTreeSet::new();
        for file in &files {
            let mut folder = parent(file);
            while !folder.is_empty() && folders.insert(folder.to_owned()) {
                folder = parent(folder);
            }
        }
        Self { root: root.to_owned(), staged, files, folders }
    }

    fn read(&self, path: &str) -> Option<String> {
        let staged = self.staged && self.files.contains(path);
        read_target_source(&self.root, path, staged, MAX_READ_BYTES)
    }

    fn size(&self, path: &str) -> usize {
        fs::metadata(self.root.join(path)).ok().filter(fs::Metadata::is_file).map_or(0, |meta| meta.len() as usize)
    }

    /// Exact case, also on systems that ignore it. An ignored file, such as run output, counts from disk.
    fn exists(&self, path: &str) -> bool {
        let known = |set: &BTreeSet<String>| set.contains(path);
        let differs = |set: &BTreeSet<String>| set.iter().any(|other| other.eq_ignore_ascii_case(path));
        known(&self.files)
            || known(&self.folders)
            || self.root.join(path).exists() && !differs(&self.files) && !differs(&self.folders)
    }

    fn top_folders(&self) -> impl Iterator<Item = &String> {
        self.folders.iter().filter(|folder| !folder.contains('/') && !is_skipped(folder))
    }
}

struct Policy {
    required: bool,
    entry: String,
    entry_lines: usize,
    glossary: String,
    step_tokens: usize,
}

impl Policy {
    fn load(root: &Path) -> Self {
        let xml = strip_xml_comments(&fs::read_to_string(root.join(POLICY)).unwrap_or_default());
        let tag = xml.lines().map(str::trim).find(|line| line.starts_with("<structure ")).unwrap_or("");
        let text = |key: &str, default: &str| parse_xml_attr(tag, key).unwrap_or_else(|| default.to_owned());
        let number = |key: &str, default: usize| parse_xml_attr(tag, key).and_then(|v| v.parse().ok()).unwrap_or(default);
        Self {
            required: text("required", "false") == "true",
            entry: text("entry", "AGENTS.md"),
            entry_lines: number("entry-lines", 60),
            glossary: text("glossary", ""),
            step_tokens: number("step-tokens", 8000),
        }
    }
}

/// Lines the project wrote. The block `dmb gate agents` generates does not count.
fn own_lines(text: &str) -> usize {
    let mut generated = false;
    let mut count = 0;
    for line in text.lines() {
        if line.starts_with("<!-- deepmodebot:begin") {
            generated = true;
        } else if line.starts_with("<!-- deepmodebot:end") {
            generated = false;
        } else if !generated {
            count += 1;
        }
    }
    count
}

fn check_entry(tree: &Tree, policy: &Policy, out: &mut Vec<Finding>) {
    let entry = policy.entry.as_str();
    let Some(text) = tree.read(entry) else {
        out.push(finding(
            "entry-missing",
            entry,
            1,
            format!("There is no `{entry}`, so an agent cannot tell where anything lives."),
            "Run `dmb gate structure init`, then write one job per folder.",
        ));
        return;
    };
    let lines = own_lines(&text);
    if lines > policy.entry_lines {
        out.push(finding(
            "entry-too-long",
            entry,
            1,
            format!("The entry file has {lines} lines of its own, over the limit of {}.", policy.entry_lines),
            "Keep it a map. Move content into the folder it describes and link to it.",
        ));
    }
    for pointer in POINTER_FILES.iter().filter(|name| tree.files.contains(**name)) {
        if !tree.read(pointer).is_some_and(|text| text.contains(entry)) {
            out.push(finding(
                "entry-pointer-missing",
                pointer,
                1,
                format!("`{pointer}` does not point at `{entry}`, so agents read two different maps."),
                "Replace its content with a one-line pointer such as `@AGENTS.md`.",
            ));
        }
    }
    check_folder_map(tree, entry, &text, out);
}

fn check_folder_map(tree: &Tree, entry: &str, text: &str, out: &mut Vec<Finding>) {
    let rows = ontology::folder_rows(text);
    let listed: BTreeSet<&str> = rows.iter().map(|(_, path, _)| path.as_str()).collect();
    for folder in tree.top_folders() {
        if VAGUE_FOLDERS.contains(&folder.to_ascii_lowercase().as_str()) {
            out.push(finding(
                "folder-name-vague",
                folder,
                1,
                format!("`{folder}/` does not name one job."),
                "Move its files to the folders that own them, or name the folder for what it holds.",
            ));
        } else if !listed.contains(folder.as_str()) {
            out.push(finding(
                "folder-unlisted",
                folder,
                1,
                format!("`{folder}/` has no row in the folder map in `{entry}`."),
                "Put the files in an existing folder, or add a row that gives the new folder its one job.",
            ));
        }
    }
    let mut jobs: BTreeMap<String, &str> = BTreeMap::new();
    for (line, path, job) in &rows {
        if !tree.exists(path) {
            out.push(finding(
                "folder-map-stale",
                entry,
                *line,
                format!("The folder map lists `{path}/`, which does not exist."),
                "Remove the row, or correct the path.",
            ));
        }
        if job.is_empty() || has_placeholder(job) {
            out.push(finding(
                "folder-job-missing",
                entry,
                *line,
                format!("`{path}/` has no job in the folder map."),
                "Say in one line what the folder holds or does.",
            ));
        } else if let Some(other) = jobs.insert(job.to_lowercase(), path) {
            out.push(finding(
                "folder-job-duplicate",
                entry,
                *line,
                format!("`{other}/` and `{path}/` have the same job."),
                "Merge the folders, or say how their jobs differ.",
            ));
        }
    }
}

fn check_workspaces(tree: &Tree, policy: &Policy, out: &mut Vec<Finding>) {
    let sequences = stages::sequences(tree);
    let schemas = ontology::schema_folders(tree);
    for sequence in &sequences {
        stages::check(tree, sequence, policy.step_tokens, out);
    }
    for base in &schemas {
        ontology::check_schema(tree, base, &schemas, out);
    }
    let roots: BTreeSet<&str> = sequences
        .iter()
        .flat_map(|sequence| [sequence.workspace.as_str(), sequence.folder.as_str()])
        .chain(schemas.iter().map(String::as_str))
        .filter(|folder| !folder.is_empty())
        .collect();
    let governed = |file: &str| file == policy.entry || roots.iter().any(|folder| is_within(file, folder));
    for file in tree.files.iter().filter(|file| file.ends_with(".md") && !is_skipped(file)) {
        if governed(file) {
            stages::check_links(tree, file, out);
        }
        if leaf(file) == "_index.md" {
            ontology::check_index(tree, file, out);
        }
    }
}

fn check(root: &Path, policy: &Policy, staged: bool, changed: Option<&[String]>) -> Vec<Finding> {
    let tree = Tree::load(root, staged);
    let mut out = Vec::new();
    check_entry(&tree, policy, &mut out);
    check_workspaces(&tree, policy, &mut out);
    if !policy.glossary.is_empty() {
        let glossary = Glossary::load(&tree, &policy.glossary, &mut out);
        match changed {
            Some(files) => glossary.check_paths(files.iter().filter(|file| tree.files.contains(*file)), &mut out),
            None => glossary.check_paths(tree.files.iter(), &mut out),
        }
    }
    out
}

/// The part `dmb gate slop` runs. Projects that do not require structure get no findings.
pub(crate) fn check_required(root: &Path, staged: bool, changed: &[String]) -> Vec<Finding> {
    let policy = Policy::load(root);
    if !policy.required { Vec::new() } else { check(root, &policy, staged, Some(changed)) }
}

pub fn is_required(root: &Path) -> bool {
    Policy::load(root).required
}

pub(crate) fn required_glossary(root: &Path) -> Option<Glossary> {
    let policy = Policy::load(root);
    let path = root.join(&policy.glossary);
    (policy.required && !policy.glossary.is_empty() && path.is_file())
        .then(|| Glossary::load(&Tree { root: root.to_owned(), staged: false, files: BTreeSet::new(), folders: BTreeSet::new() }, &policy.glossary, &mut Vec::new()))
}

/// What `dmb init` runs: fills in the map for a project whose policy already requires structure.
pub fn seed_required(root: &Path) -> Result<Vec<String>, String> {
    let owner_approved = root.join(LEDGER).is_file();
    if owner_approved || !Policy::load(root).required { Ok(Vec::new()) } else { init(root) }
}

/// Writes inside the project only. The path can come from a policy file somebody else wrote, so links
/// are followed before it is compared with the root.
fn write_inside(root: &Path, path: &str, text: &str) -> Result<(), String> {
    let failed = |error: std::io::Error| format!("cannot write {path}: {error}");
    let root = fs::canonicalize(root).map_err(failed)?;
    let target = root.join(path);
    let folder = fs::canonicalize(target.parent().unwrap_or(&root)).map_err(failed)?;
    let is_link = fs::symlink_metadata(&target).is_ok_and(|meta| meta.file_type().is_symlink());
    if is_link || !folder.starts_with(&root) {
        return Err(format!("refusing to write {path}: it is a link or lies outside the project"));
    }
    fs::write(&target, text).map_err(failed)
}

/// Writes what is missing: the policy line, the glossary header, and a map row per unlisted folder.
/// Jobs stay `{placeholders}`, which the gate rejects until someone says what each folder is for.
pub fn init(root: &Path) -> Result<Vec<String>, String> {
    if root.join(LEDGER).is_file() {
        return Err("this project's rule files need owner approval; draft the change in .scratch/ and run `dmb rules propose`".into());
    }
    let mut actions = Vec::new();
    let mut write = |file: &str, text: String| -> Result<(), String> {
        write_inside(root, file, &text)?;
        actions.push(format!("updated {file}"));
        Ok(())
    };
    let xml = fs::read_to_string(root.join(POLICY)).unwrap_or_default();
    if !xml.contains("<structure ") {
        if let Some(at) = xml.find("  </enforcement>") {
            write(POLICY, format!("{}    {POLICY_LINE}\n{}", &xml[..at], &xml[at..]))?;
        }
    }
    let policy = Policy::load(root);
    if !policy.glossary.is_empty() && !root.join(&policy.glossary).exists() {
        let name = fs::canonicalize(root).ok().and_then(|path| Some(path.file_name()?.to_string_lossy().into_owned()));
        write(&policy.glossary, format!("# {} glossary\n\nThe project's own words, one per concept.\n\n## Terms\n", name.unwrap_or_default()))?;
    }
    let text = fs::read_to_string(root.join(&policy.entry)).unwrap_or_default();
    let updated = with_folder_rows(&Tree::load(root, false), &text);
    if updated != text {
        write(&policy.entry, updated)?;
    }
    Ok(actions)
}

fn with_folder_rows(tree: &Tree, text: &str) -> String {
    let rows = ontology::folder_rows(text);
    let missing: String = tree
        .top_folders()
        .filter(|folder| !rows.iter().any(|(_, path, _)| path == *folder))
        .map(|folder| format!("| `{folder}/` | {{one job}} |\n"))
        .collect();
    if missing.is_empty() {
        return text.to_owned();
    }
    let Some((last, _, _)) = rows.last() else {
        let gap = if text.is_empty() { "" } else { "\n" };
        return format!("{}{gap}{MAP_HEADING}\n\n{MAP_HEADER}{missing}", if text.is_empty() || text.ends_with('\n') { text.to_owned() } else { format!("{text}\n") });
    };
    let mut out = String::with_capacity(text.len() + missing.len());
    for (index, line) in text.split_inclusive('\n').enumerate() {
        out.push_str(line);
        if index + 1 == *last {
            if !line.ends_with('\n') {
                out.push('\n');
            }
            out.push_str(&missing);
        }
    }
    out
}

fn write_index(root: &Path, folder: &str) -> Result<(), String> {
    let folder = markdown::join("", &folder.replace('\\', "/")).ok_or("the folder is outside the project")?;
    if !root.join(&folder).is_dir() || folder.is_empty() {
        return Err(format!("no such folder: {folder}"));
    }
    write_inside(root, &format!("{folder}/_index.md"), &ontology::render_index(&Tree::load(root, false), &folder))
}

fn report(findings: &[Finding], required: bool, as_json: bool) -> ExitCode {
    if as_json {
        let items: Vec<_> = findings
            .iter()
            .map(|f| serde_json::json!({"severity": f.severity, "rule": f.rule, "file": f.file, "line": f.line, "message": f.message, "fix": f.fix}))
            .collect();
        println!("{}", serde_json::json!({"ok": findings.is_empty(), "required": required, "findings": items}));
    } else {
        let verdict = if findings.is_empty() { "OK" } else { "BLOCKED" };
        println!("dmb-gate structure [{verdict}]: required={required} findings:{}", findings.len());
        for f in findings {
            println!("  {}:{} [{}:{}] {} -> {}", f.file, f.line, f.severity, f.rule, f.message, f.fix);
        }
    }
    ExitCode::from(u8::from(!findings.is_empty()))
}

pub fn run(args: &[String]) -> ExitCode {
    if let Some(code) = gate_args("structure", args, USAGE, &["--staged", "--json"], &["--root"], 2, false, true) {
        return code;
    }
    let mut root = PathBuf::from(".");
    let mut words = Vec::new();
    let mut rest = args.iter().map(String::as_str);
    while let Some(arg) = rest.next() {
        match arg {
            "--root" => root = rest.next().unwrap_or(".").into(),
            _ if arg.starts_with("--root=") => root = arg["--root=".len()..].into(),
            _ if !arg.starts_with('-') => words.push(arg),
            _ => {}
        }
    }
    let done = match words[..] {
        [] | ["scan"] => {
            let policy = Policy::load(&root);
            let findings = check(&root, &policy, args.iter().any(|arg| arg == "--staged"), None);
            return report(&findings, policy.required, args.iter().any(|arg| arg == "--json"));
        }
        ["init"] => init(&root).map(|actions| println!("{}", if actions.is_empty() { "nothing to add".into() } else { actions.join("\n") })),
        ["index", folder] => write_index(&root, folder),
        _ => {
            eprintln!("Usage: {USAGE}");
            return ExitCode::from(2);
        }
    };
    match done {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("dmb-gate structure: {error}");
            ExitCode::from(1)
        }
    }
}

#[cfg(test)]
#[path = "../tests/support/structure.rs"]
mod tests;
