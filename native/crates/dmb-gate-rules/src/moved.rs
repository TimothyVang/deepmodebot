//! Recognises code that a change only moved. A diff shows moved code as deleted in one place and new
//! in another, so the diff checks ask here before they report either.

use dmb_gate_base::changes::{Changes, Edit};
use crate::reward::{diff_file_hunks, is_real_assert_line};
use crate::slop::{is_test_file, live_test_lines, read_target_source, rust_cfg_test_ranges, statement_length, Finding};
use dmb_gate_base::util::parallel_map;
use std::collections::{HashMap, HashSet};

/// Removed lines, then added lines with their numbers.
pub type Hunk = (Vec<String>, Vec<(usize, String)>);

pub struct FileChange {
    pub added: Vec<(usize, String)>,
    /// Without the removed assertions that the same change added to other live test code.
    pub hunks: Vec<Hunk>,
}

pub fn file_changes(changes: &Changes, files: &[String]) -> Vec<FileChange> {
    let mut all = parallel_map(files, |rel| {
        let (added, hunks) = diff_file_hunks(changes, rel);
        FileChange { added, hunks }
    });
    credit_moved_assertions(changes, files, &mut all);
    all
}

/// The file extension, where all kinds of JavaScript count as one.
fn language(rel: &str) -> &str {
    match rel.rsplit_once('.').map_or("", |(_, extension)| extension) {
        "ts" | "tsx" | "js" | "jsx" | "mjs" | "cjs" => "js",
        other => other,
    }
}

fn is_rust(rel: &str) -> bool {
    rel.to_ascii_lowercase().ends_with(".rs")
}

/// The whole statement the lines start with, so that two different assertions never look the same.
/// `None` for one too long to compare whole.
fn statement<'a>(rel: &str, lines: impl Iterator<Item = &'a str>) -> Option<String> {
    const LONGEST: usize = 200;
    let lines: Vec<&str> = lines.take(LONGEST).map(str::trim).collect();
    let ext = rel.rsplit_once('.').map_or("", |(_, ext)| ext).to_ascii_lowercase();
    let length = statement_length(&lines, &ext);
    (length < LONGEST).then(|| lines[..length].join("\n"))
}

fn removed_assertions(rel: &str, removed: &[String]) -> Vec<(usize, String)> {
    let rust = is_rust(rel);
    (0..removed.len()).filter(|&at| is_real_assert_line(&removed[at], rust))
        .filter_map(|at| Some((at, statement(rel, removed[at..].iter().map(String::as_str))?))).collect()
}

/// Assertions in the added lines that a test run reaches.
fn live_assertions(changes: &Changes, rel: &str, hunks: &[Hunk]) -> Vec<String> {
    let rust = is_rust(rel);
    if !hunks.iter().any(|(_, added)| added.iter().any(|(_, line)| is_real_assert_line(line, rust))) {
        return Vec::new();
    }
    let Some(text) = read_target_source(changes.root, rel, changes.staged, 16 * 1024 * 1024) else { return Vec::new() };
    let live = live_test_lines(rel, &text);
    hunks.iter().flat_map(|(_, added)| {
        (0..added.len()).filter(|&at| is_real_assert_line(&added[at].1, rust) && live.contains(&added[at].0))
            .filter_map(|at| statement(rel, added[at..].iter().map(|(_, line)| line.as_str()))).collect::<Vec<_>>()
    }).collect()
}

fn take<K: std::hash::Hash + Eq>(counts: &mut HashMap<K, usize>, key: &K) -> bool {
    match counts.get_mut(key).filter(|count| **count > 0) {
        Some(count) => { *count -= 1; true }
        None => false,
    }
}

/// Each arriving assertion explains one deleted assertion of another file. A file's own deletions
/// use up its arrivals first, so rewriting a test cannot excuse deleting its twin.
fn credit_moved_assertions(changes: &Changes, files: &[String], all: &mut [FileChange]) {
    let deleted_whole = |rel: &str, (removed, added): &Hunk| {
        let rust = is_rust(rel);
        !added.iter().any(|(_, line)| is_real_assert_line(line, rust)) && removed.iter().any(|line| is_real_assert_line(line, rust))
    };
    if !files.iter().zip(all.iter()).any(|(rel, change)| change.hunks.iter().any(|hunk| deleted_whole(rel, hunk))) {
        return;
    }
    let mut arrived: HashMap<String, usize> = HashMap::new();
    for (rel, change) in files.iter().zip(all.iter()) {
        let mut here: HashMap<String, usize> = HashMap::new();
        for assertion in live_assertions(changes, rel, &change.hunks) {
            *here.entry(assertion).or_default() += 1;
        }
        for (_, assertion) in change.hunks.iter().flat_map(|(removed, _)| removed_assertions(rel, removed)) {
            take(&mut here, &assertion);
        }
        for (assertion, count) in here {
            *arrived.entry(assertion).or_default() += count;
        }
    }
    for (rel, change) in files.iter().zip(all) {
        for hunk in change.hunks.iter_mut().filter(|hunk| deleted_whole(rel, hunk)) {
            let moved: HashSet<usize> = removed_assertions(rel, &hunk.0).into_iter()
                .filter(|(_, assertion)| take(&mut arrived, assertion)).map(|(at, _)| at).collect();
            let mut at = 0;
            hunk.0.retain(|_| { at += 1; !moved.contains(&(at - 1)) });
        }
    }
}

/// Which of the wanted lines the change took out of product code more often than it put them back in
/// the same file, by language. The rules that ask leave tests alone, so a line out of a test explains
/// nothing, and neither does the same text out of another kind of file.
fn removed_from_product<'a>(changes: &'a Changes, wanted: &HashSet<&str>) -> HashMap<&'a str, HashMap<&'a str, usize>> {
    let mut removed: HashMap<&str, HashMap<&str, usize>> = HashMap::new();
    for (rel, edits) in changes.edits().into_iter().filter(|(rel, _)| !is_test_file(rel)) {
        if !edits.iter().any(|edit| matches!(edit, Edit::Removed(_, line) if wanted.contains(line))) { continue; }
        let tests = if !is_rust(rel) { Vec::new() } else {
            changes.before(rel).map_or_else(|| vec![(0, usize::MAX)], |text| rust_cfg_test_ranges(&text))
        };
        let mut net: HashMap<&str, isize> = HashMap::new();
        for edit in edits {
            match edit {
                Edit::Removed(number, line) if !tests.iter().any(|&(start, end)| (start..=end).contains(&number)) => *net.entry(line).or_default() += 1,
                Edit::Added(line) => *net.entry(line).or_default() -= 1,
                Edit::Removed(..) => {}
            }
        }
        for (line, count) in net.into_iter().filter(|(_, count)| *count > 0) {
            *removed.entry(language(rel)).or_default().entry(line).or_default() += count.unsigned_abs();
        }
    }
    removed
}

/// Drops findings about how a line is written when the change took the same line out of another
/// file. Secrets and every other rule stay.
pub fn drop_moved_lines(changes: &Changes, files: &[String], all: &[FileChange], findings: &mut Vec<Finding>) {
    let movable = |finding: &Finding| matches!(finding.rule, "suppression-comment" | "rust-prod-unwrap" | "ts-unsafe-cast" | "go-ignored-err");
    if !findings.iter().any(movable) {
        return;
    }
    let added: HashMap<(&str, usize), &str> = files.iter().zip(all)
        .flat_map(|(rel, change)| change.added.iter().map(move |(number, line)| ((rel.as_str(), *number), line.trim()))).collect();
    let wanted: HashSet<&str> = findings.iter().filter(|finding| movable(finding))
        .filter_map(|finding| added.get(&(finding.file.as_str(), finding.line)).copied()).collect();
    let mut removed = removed_from_product(changes, &wanted);
    let mut moved: HashSet<(String, usize)> = HashSet::new();
    findings.retain(|finding| {
        if !movable(finding) {
            return true;
        }
        let place = (finding.file.clone(), finding.line);
        if moved.contains(&place) {
            return false;
        }
        let gone = added.get(&(finding.file.as_str(), finding.line)).is_some_and(|line| {
            removed.get_mut(language(&finding.file)).is_some_and(|lines| take(lines, line))
        });
        if gone {
            moved.insert(place);
        }
        !gone
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use dmb_gate_base::testing::TestRepo;
    use dmb_core::git::git;
    use std::fs;

    const TESTS: &str = "#[test]\nfn adds() {\n    assert_eq!(add(1, 2), 3);\n    assert!(add(0, 0) == 0);\n    assert_eq!(\n        add(4, 4),\n        8,\n    );\n}\n";

    fn repo(name: &str, files: &[(&str, &str)]) -> TestRepo {
        let repo = TestRepo::new(name);
        assert_eq!(git(&repo.0, &["init", "-q", "-b", "main"]).code, 0);
        write(&repo, files);
        assert_eq!(git(&repo.0, &["add", "-A"]).code, 0);
        assert_eq!(git(&repo.0, &["-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "base"]).code, 0);
        repo
    }

    fn write(repo: &TestRepo, files: &[(&str, &str)]) {
        for (rel, text) in files {
            fs::create_dir_all(repo.0.join(rel).parent().unwrap()).unwrap();
            fs::write(repo.0.join(rel), text).unwrap();
        }
    }

    fn deleted_assertions(repo: &TestRepo, files: &[&str]) -> usize {
        let files: Vec<String> = files.iter().map(|rel| rel.to_string()).collect();
        let changes = Changes::new(&repo.0, false, Some("HEAD"));
        let all = file_changes(&changes, &files);
        files.iter().zip(&all).flat_map(|(rel, change)| {
            change.hunks.iter().filter(|(_, added)| added.is_empty()).flat_map(|(removed, _)| removed_assertions(rel, removed)).collect::<Vec<_>>()
        }).count()
    }

    #[test]
    fn a_test_moved_to_live_test_code_is_not_a_deleted_test() {
        let repo = repo("moved-test", &[("tests/old.rs", TESTS), ("src/lib.rs", "pub fn x() {}\n")]);
        write(&repo, &[("tests/old.rs", ""), ("tests/new.rs", TESTS)]);
        assert_eq!(deleted_assertions(&repo, &["tests/old.rs", "tests/new.rs"]), 0);

        let nested = format!("pub fn x() {{}}\n#[cfg(test)]\nmod tests {{\n{TESTS}}}\n");
        fs::remove_file(repo.0.join("tests/new.rs")).unwrap();
        write(&repo, &[("src/lib.rs", &nested)]);
        assert_eq!(deleted_assertions(&repo, &["tests/old.rs", "src/lib.rs"]), 0);
    }

    #[test]
    fn a_deleted_test_stays_deleted_when_its_assertions_are_not_live_elsewhere() {
        let twins = [("tests/a.rs", TESTS), ("tests/b.rs", TESTS)];
        let repo = repo("moved-deleted", &twins);
        write(&repo, &[("tests/a.rs", "")]);
        assert_eq!(deleted_assertions(&repo, &["tests/a.rs"]), 3, "nothing arrived");

        write(&repo, &[("src/plain.rs", TESTS.trim_start_matches("#[test]\n"))]);
        assert_eq!(deleted_assertions(&repo, &["tests/a.rs", "src/plain.rs"]), 3, "arrived where no test runs it");
        write(&repo, &[("src/plain.rs", ""), ("tests/c.rs", &TESTS.replace('8', "9"))]);
        assert_eq!(deleted_assertions(&repo, &["tests/a.rs", "tests/c.rs"]), 1, "one assertion changed on the way");

        write(&repo, &[("tests/b.rs", ""), ("tests/c.rs", TESTS)]);
        assert_eq!(deleted_assertions(&repo, &["tests/a.rs", "tests/b.rs", "tests/c.rs"]), 3, "one copy explains one deletion");

        let reindented = TESTS.replace("    assert", "        assert");
        write(&repo, &[("tests/b.rs", &reindented), ("tests/c.rs", "")]);
        assert_eq!(deleted_assertions(&repo, &["tests/a.rs", "tests/b.rs"]), 3, "a rewritten twin explains nothing");
    }

    #[test]
    fn assertions_that_no_test_run_reaches_explain_nothing() {
        let python = "def test_add():\n    assert add(1, 2) == 3\n    assert add(0, 0) == 0\n";
        let repo = repo("moved-dead", &[("tests/old.rs", TESTS), ("tests/test_old.py", python)]);
        write(&repo, &[("tests/old.rs", ""), ("tests/test_old.py", "")]);
        let ran = [
            ("tests/new.rs", TESTS.to_string(), 0),
            ("tests/new.rs", format!("#[ignore]\n{TESTS}"), 3),
            ("tests/new.rs", TESTS.replace("#[test]\n", "#[test]\n#[cfg_attr(windows, ignore = \"slow\")]\n"), 3),
            ("tests/new.rs", format!("#[test]\n#[ignore]\nfn other() {{ run(); }}\n{TESTS}"), 0),
            ("tests/new.rs", format!("#[cfg(any())]\n{TESTS}"), 3),
            ("tests/new.rs", format!("#[cfg(any())]\nmod off {{\n{TESTS}}}\n"), 3),
            ("tests/new.rs", format!("#![cfg(feature = \"slow\")]\n{TESTS}"), 3),
            ("tests/new.rs", format!("#[cfg(not(windows))]\nmod on {{\n{TESTS}}}\n"), 0),
            ("tests/new.rs", format!("/*\n{TESTS}*/\n"), 3),
            ("tests/new.rs", format!("const T: &str = r#\"\n{TESTS}\"#;\n"), 3),
            ("tests/new.rs", TESTS.replace("#[test]\n", ""), 3),
            ("tests/new.rs", format!("{}#[test]\nfn calls() {{ adds(); }}\n", TESTS.replace("#[test]\n", "")), 0),
            ("tests/new.rs", format!("{}#[test]\n#[ignore]\nfn calls() {{ adds(); }}\n", TESTS.replace("#[test]\n", "")), 3),
            ("tests/new.rs", format!("{}#[test]\nfn calls() {{ fixture.adds(); other::adds(); }}\n", TESTS.replace("#[test]\n", "")), 3),
            ("tests/new.rs", format!("{}#[test]\nfn calls() {{ let adds = || (); adds(); }}\n", TESTS.replace("#[test]\n", "")), 3),
            ("tests/new.rs", format!("{0}mod other {{\n{0}}}\n#[test]\nfn calls() {{ adds(); }}\n", TESTS.replace("#[test]\n", "")), 3),
            ("tests/new.rs", format!("{}#[test]\nfn calls() {{ with(|adds| adds()); }}\n", TESTS.replace("#[test]\n", "")), 3),
            ("tests/new.rs", format!("{}#[test]\nfn calls() {{ let run = || adds(); }}\n", TESTS.replace("#[test]\n", "")), 3),
            ("tests/new.rs", format!("{}#[test]\nfn calls() {{ let run = || adds(); run(); }}\n", TESTS.replace("#[test]\n", "")), 0),
            ("tests/new.rs", format!("#[test]\nfn calls() {{\n{}}}\n", TESTS.replace("#[test]\n", "")), 3),
            ("tests/new.rs", format!("#[test]\nfn calls() {{\n{}adds();\n}}\n", TESTS.replace("#[test]\n", "")), 0),
            ("tests/test_new.py", python.replace("def test_add():\n", "def test_add():\n    def inner():\n").replace("    assert", "        assert"), 2),
            ("tests/test_new.py", python.replace("def test_add():\n", "def test_add():\n    def inner():\n        pass\n"), 0),
            ("tests/test_new.py", python.to_string(), 0),
            ("tests/test_new.py", python.replace("test_add", "helper"), 2),
            ("tests/test_new.py", format!("@pytest.mark.skip\n{python}"), 2),
            ("tests/test_new.py", format!("'''\n{python}'''\n"), 2),
        ];
        for (rel, text, deleted) in ran {
            write(&repo, &[(rel, &text)]);
            let old = if rel.ends_with(".py") { "tests/test_old.py" } else { "tests/old.rs" };
            assert_eq!(deleted_assertions(&repo, &[old, rel]), deleted, "{text}");
        }
    }

    #[test]
    fn a_statement_reaches_its_closing_bracket_in_every_language() {
        for (rel, whole) in [
            ("a.py", "assert (\nactual ==\nexpected\n)"),
            ("a.py", "assert a == \\\nb"),
            ("a.ts", "expect(\na,\n)\n.toBe(3);"),
            ("a.rs", "assert!(text.contains(\"(\") && c != '(');"),
            ("a.rs", "assert_eq!(\na,\n8,\n);"),
            ("a.rs", "assert_eq!(\nr#\"a\")\"#,\n8,\n);"),
            ("a.rs", "assert_eq!(a, [\n1,\n2,\n]);"),
        ] {
            assert_eq!(statement(rel, format!("{whole}\nnext();\n").lines()).as_deref(), Some(whole));
        }
        assert_eq!(statement("a.rs", "assert!(a\nnext();".lines()).as_deref(), Some("assert!(a\nnext();"), "an unclosed bracket takes the rest");
        let long = format!("assert_eq!(a, [\n{}]);", "1,\n".repeat(300));
        assert_eq!(statement("a.rs", long.lines()), None, "a statement cut short is never compared");
    }

    #[test]
    fn only_lines_the_change_took_out_elsewhere_are_moved() {
        let line = "    value.unwrap()";
        let repo = repo("moved-lines", &[("src/a.rs", &format!("fn a() {{\n{line}\n}}\n"))]);
        fs::remove_file(repo.0.join("src/a.rs")).unwrap();
        write(&repo, &[("src/b.rs", &format!("fn a() {{\n{line}\n}}\nfn b() {{\n{line}\n}}\n"))]);
        let files = vec!["src/b.rs".to_string()];
        let changes = Changes::new(&repo.0, false, Some("HEAD"));
        let all = file_changes(&changes, &files);
        let finding = |rule, line| Finding { severity: "P1", rule, file: "src/b.rs".into(), line, message: String::new(), fix: "" };
        let mut findings = vec![finding("rust-prod-unwrap", 2), finding("rust-prod-unwrap", 5), finding("secret-aws-key", 2)];
        drop_moved_lines(&changes, &files, &all, &mut findings);
        assert_eq!(findings.iter().map(|f| (f.rule, f.line)).collect::<Vec<_>>(), [("rust-prod-unwrap", 5), ("secret-aws-key", 2)]);
    }

    #[test]
    fn a_line_taken_out_of_a_test_or_a_text_does_not_excuse_product_code() {
        let line = "    value.unwrap()";
        let inline = format!("fn a() {{}}\n#[cfg(test)]\nmod tests {{\n{line}\n}}\n");
        for (rel, before) in [("tests/a.rs", format!("fn a() {{\n{line}\n}}\n")), ("src/a.rs", inline), ("README.md", format!("{line}\n"))] {
            let repo = repo("moved-from-test", &[(rel, &before)]);
            write(&repo, &[(rel, "fn a() {}\n"), ("src/b.rs", &format!("fn b() {{\n{line}\n}}\n"))]);
            let files = vec!["src/b.rs".to_string()];
            let changes = Changes::new(&repo.0, false, Some("HEAD"));
            let all = file_changes(&changes, &files);
            let mut findings = vec![Finding { severity: "P1", rule: "rust-prod-unwrap", file: "src/b.rs".into(), line: 2, message: String::new(), fix: "" }];
            drop_moved_lines(&changes, &files, &all, &mut findings);
            assert_eq!(findings.len(), 1, "{rel}");
        }
    }
}
