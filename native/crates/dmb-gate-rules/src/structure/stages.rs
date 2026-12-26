//! Numbered stages: each has a contract that names its inputs, outputs and check, and a failed check
//! stops the run there.

use super::markdown::{code_spans, has_placeholder, join, prose_lines, relative_links, section, typed_links, Line};
use super::{finding, leaf, parent, Tree};
use crate::slop::Finding;
use std::collections::{BTreeMap, BTreeSet};

const CONTRACT: &str = "CONTEXT.md";
const SECTIONS: &[&str] = &["Inputs", "Process", "Outputs", "Check"];
const PLACEHOLDER_FILES: &[&str] = &["check.md", ".gitkeep", ".keep"];

pub(super) struct Sequence {
    pub folder: String,
    pub workspace: String,
    stages: Vec<(u32, String)>,
}

/// `01_research` is stage 1. Three or more digits are dates or migrations, not stages.
fn stage_number(name: &str) -> Option<u32> {
    let (digits, rest) = name.split_once('_')?;
    (digits.len() == 2 && !rest.is_empty()).then(|| digits.parse().ok())?
}

/// Numbered folders count as stages when they sit in `stages/` or one of them already has a contract.
pub(super) fn sequences(tree: &Tree) -> Vec<Sequence> {
    let mut found: BTreeMap<&str, Vec<(u32, String)>> = BTreeMap::new();
    for folder in tree.folders.iter().filter(|folder| !super::is_skipped(folder)) {
        if let Some(number) = stage_number(leaf(folder)) {
            found.entry(parent(folder)).or_default().push((number, folder.clone()));
        }
    }
    let has_contract = |stage: &str| tree.files.contains(&format!("{stage}/{CONTRACT}"));
    found
        .into_iter()
        .filter(|(folder, stages)| leaf(folder) == "stages" || stages.iter().any(|(_, stage)| has_contract(stage)))
        .map(|(folder, mut stages)| {
            stages.sort();
            Sequence { folder: folder.to_owned(), workspace: workspace_of(tree, folder), stages }
        })
        .collect()
}

fn workspace_of(tree: &Tree, folder: &str) -> String {
    let mut current = folder;
    loop {
        if tree.files.contains(&in_folder(current, CONTRACT)) {
            return current.to_owned();
        }
        if current.is_empty() {
            return if leaf(folder) == "stages" { parent(folder) } else { folder }.to_owned();
        }
        current = parent(current);
    }
}

fn in_folder(folder: &str, name: &str) -> String {
    if folder.is_empty() { name.to_owned() } else { format!("{folder}/{name}") }
}

pub(super) fn check(tree: &Tree, sequence: &Sequence, step_tokens: usize, out: &mut Vec<Finding>) {
    for pair in sequence.stages.windows(2).filter(|pair| pair[0].0 == pair[1].0) {
        out.push(finding(
            "stage-number-duplicate",
            &pair[1].1,
            1,
            format!("`{}` and `{}` have the same number, so their order is unclear.", leaf(&pair[0].1), leaf(&pair[1].1)),
            "Renumber one of them. The number is the order the steps run in.",
        ));
    }
    for (_, stage) in &sequence.stages {
        let contract = format!("{stage}/{CONTRACT}");
        match tree.read(&contract) {
            Some(text) => check_contract(tree, sequence, stage, &text, step_tokens, out),
            None => out.push(finding(
                "stage-contract-missing",
                stage,
                1,
                format!("Stage `{stage}` has no `{CONTRACT}`."),
                "Copy assets/structure/stage-CONTEXT.md into the stage and fill in its inputs, process, outputs and check.",
            )),
        }
    }
    check_verdicts(tree, sequence, out);
}

fn check_contract(tree: &Tree, sequence: &Sequence, stage: &str, text: &str, step_tokens: usize, out: &mut Vec<Finding>) {
    let file = format!("{stage}/{CONTRACT}");
    let lines = prose_lines(text);
    let filled = |name: &&&str| section(&lines, name).is_some_and(|body| body.iter().any(|(_, line)| !line.trim().is_empty()));
    let missing: Vec<&str> = SECTIONS.iter().filter(|name| !filled(name)).copied().collect();
    if !missing.is_empty() {
        out.push(finding(
            "contract-section-missing",
            &file,
            1,
            format!("The contract has no filled `## {}` section.", missing.join("`, `## ")),
            "Every stage states what it reads, what it does, what it writes and how that is checked.",
        ));
    }
    if let Some((line, _)) = lines.iter().find(|(_, line)| has_placeholder(line)) {
        out.push(finding(
            "contract-placeholder",
            &file,
            *line,
            "The contract still holds a template `{placeholder}`.".into(),
            "Replace it with the real text, or delete the line.",
        ));
    }
    if let Some((line, _)) = section(&lines, "Check").and_then(vague_check) {
        out.push(finding(
            "contract-check-vague",
            &file,
            line,
            "The check does not say who or what checks, or for what.".into(),
            "Name one concrete act, such as a person reading the draft aloud or a command that must exit 0.",
        ));
    }
    check_inputs(tree, sequence, stage, &section(&lines, "Inputs").unwrap_or_default(), text.len(), step_tokens, out);
}

fn vague_check(body: Vec<Line<'_>>) -> Option<Line<'_>> {
    let words: usize = body.iter().map(|(_, line)| line.split_whitespace().count()).sum();
    let names_command = body.iter().any(|(_, line)| line.contains('`'));
    let first = body.into_iter().find(|(_, line)| !line.trim().is_empty())?;
    (words < 4 && !names_command).then_some(first)
}

fn looks_like_path(span: &str) -> bool {
    !span.contains(['{', '}', '<', '>', '*', '?', '|', ':']) && (span.contains('/') || span.contains('.'))
}

fn check_inputs(
    tree: &Tree,
    sequence: &Sequence,
    stage: &str,
    inputs: &[Line<'_>],
    contract_bytes: usize,
    step_tokens: usize,
    out: &mut Vec<Finding>,
) {
    let file = format!("{stage}/{CONTRACT}");
    let mut bytes = contract_bytes + tree.size(&in_folder(&sequence.workspace, "AGENTS.md"));
    let mut counted = BTreeSet::new();
    for (line, text) in inputs.iter().filter(|(_, text)| text.trim_start().starts_with(['-', '*'])) {
        let every_run = text.to_ascii_lowercase().contains("reference");
        for span in code_spans(text).filter(|span| looks_like_path(span)) {
            let places: Vec<String> = [stage, &sequence.workspace].iter().filter_map(|base| join(base, span)).collect();
            if let Some(found) = places.iter().find(|place| tree.exists(place)) {
                if counted.insert(found.clone()) {
                    bytes += tree.size(found);
                }
            } else if every_run || !places.iter().any(|place| may_appear_later(tree, place)) {
                out.push(finding(
                    "contract-input-missing",
                    &file,
                    *line,
                    format!("Input `{span}` does not exist."),
                    "Point at the real path. This run's inputs may be missing only while their stage has not run.",
                ));
            }
        }
    }
    if bytes / 4 > step_tokens {
        out.push(finding(
            "step-context-too-large",
            &file,
            1,
            format!("This step loads about {} tokens, over the {step_tokens} limit.", bytes / 4),
            "Split the stage, or list only the inputs it needs.",
        ));
    }
}

fn may_appear_later(tree: &Tree, place: &str) -> bool {
    let folder = parent(place);
    !folder.is_empty() && (tree.exists(folder) || leaf(folder) == "output" && tree.exists(parent(folder)))
}

fn check_verdicts(tree: &Tree, sequence: &Sequence, out: &mut Vec<Finding>) {
    let mut failed: Option<(String, String)> = None;
    for (_, stage) in &sequence.stages {
        if let Some((verdict, why)) = &failed {
            if has_product(tree, stage) {
                out.push(finding(
                    "check-bypassed",
                    &format!("{stage}/output"),
                    1,
                    format!("`{verdict}` failed ({why}), but the later stage `{}` has output.", leaf(stage)),
                    "Fix the failed stage and check it again. Clear later output that was built on the failed result.",
                ));
            }
        }
        let file = format!("{stage}/output/check.md");
        let Some(text) = tree.read(&file) else { continue };
        let first = text.lines().next().unwrap_or("").trim();
        match first.strip_prefix("fail:").map(str::trim) {
            Some(why) if !why.is_empty() => {
                failed.get_or_insert((file, why.to_owned()));
            }
            _ if first == "pass" => {}
            _ => out.push(finding(
                "check-verdict-invalid",
                &file,
                1,
                format!("The first line is `{first}`, not a verdict."),
                "Write `pass`, or `fail: <why>`, on the first line.",
            )),
        }
    }
}

fn has_product(tree: &Tree, stage: &str) -> bool {
    std::fs::read_dir(tree.root.join(stage).join("output")).is_ok_and(|entries| {
        entries.flatten().any(|entry| !PLACEHOLDER_FILES.iter().any(|name| entry.file_name() == *name))
    })
}

pub(super) fn check_links(tree: &Tree, file: &str, out: &mut Vec<Finding>) {
    let Some(text) = tree.read(file) else { return };
    let mut report = |line: usize, target: &str| {
        let resolved = join(parent(file), target);
        let exists = resolved.is_none_or(|path| path.is_empty() || tree.exists(&path));
        if !exists {
            out.push(finding(
                "link-broken",
                file,
                line,
                format!("Link `{target}` does not resolve."),
                "Point it at the file's current path, or remove it.",
            ));
        }
    };
    for target in typed_links(&text) {
        report(1, target);
    }
    for (line, content) in prose_lines(&text) {
        for target in relative_links(content) {
            report(line, &target);
        }
    }
}
