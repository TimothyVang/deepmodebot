use crate::util::{json_escape, parallel_map};
use std::collections::HashSet;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

const MAX_SKILL_BYTES: usize = 24_000;

fn is_placeholder_ref(tok: &str) -> bool {
    tok.contains('<')
        || tok.contains('>')
        || tok.contains('*')
        || tok.contains('{')
        || tok.contains('}')
        || tok.contains('[')
        || tok.contains(']')
        || tok.contains("...")
}

fn push_clean_ref(out: &mut Vec<String>, raw: &str) {
    let mut tok = raw
        .trim_matches(|c: char| matches!(c, '"' | '\'' | '(' | ')' | ',' | ';' | ':'))
        .trim_end_matches('.');
    if let Some(stripped) = tok.strip_prefix("./") {
        tok = stripped;
    }
    if let Some(idx) = tok.find(">/") {
        tok = &tok[idx + 2..];
    }
    if tok.is_empty() || is_placeholder_ref(tok) {
        return;
    }
    if tok.starts_with("references/")
        || tok.starts_with("scripts/")
        || tok.starts_with("assets/")
        || tok.starts_with("skill://")
    {
        out.push(tok.to_string());
    }
}

fn extract_backtick_refs(text: &str) -> Vec<String> {
    let mut out = Vec::new();
    let bytes = text.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'`' {
            let start = i + 1;
            let mut end = start;
            while end < bytes.len() && bytes[end] != b'`' && bytes[end] != b'\n' {
                end += 1;
            }
            if end < bytes.len() && bytes[end] == b'`' && end > start {
                let span = &text[start..end];
                if !span.contains(' ') {
                    push_clean_ref(&mut out, span);
                } else {
                    for part in span.split_whitespace() {
                        push_clean_ref(&mut out, part);
                    }
                }
            }
            i = end + 1;
        } else {
            i += 1;
        }
    }
    out
}

fn collect_reference_md_files(dir: &Path, out: &mut Vec<PathBuf>) {
    let Ok(rd) = fs::read_dir(dir) else {
        return;
    };
    let mut entries: Vec<PathBuf> = rd.flatten().map(|e| e.path()).collect();
    entries.sort();
    for p in entries {
        if p.is_dir() {
            collect_reference_md_files(&p, out);
        } else if p.extension().and_then(|e| e.to_str()) == Some("md") {
            out.push(p);
        }
    }
}

fn is_checked_ref_ext(tok: &str) -> bool {
    tok.ends_with(".md")
        || tok.ends_with(".py")
        || tok.ends_with(".sh")
        || tok.ends_with(".json")
        || tok.ends_with(".mjs")
        || tok.ends_with(".ts")
        || tok.ends_with(".js")
}

fn sibling_target_exists(skill_dir: &Path, target_skill: &str, sub_path: &str) -> bool {
    let Some(parent) = skill_dir.parent() else {
        return false;
    };
    if parent.join(target_skill).join(sub_path).exists() {
        return true;
    }
    parent
        .parent()
        .and_then(|p| p.parent())
        .is_some_and(|plugin_root| plugin_root.join("skills").join(target_skill).join(sub_path).exists())
}

fn check_skill_uri_ref(
    skill_dir: &Path,
    name: &str,
    source_label: &str,
    tok: &str,
    target: &str,
    siblings: &HashSet<String>,
    problems: &mut Vec<String>,
) {
    let mut parts = target.splitn(2, '/');
    let target_skill = parts.next().unwrap_or("");
    let sub = parts.next();
    if target_skill.is_empty() || is_placeholder_ref(target_skill) {
        return;
    }
    if !siblings.contains(target_skill) {
        if !siblings.is_empty() {
            problems.push(format!("{name} ({source_label}): unknown sibling skill `{tok}`"));
        }
        return;
    }
    if let Some(sub_path) = sub {
        if !sibling_target_exists(skill_dir, target_skill, sub_path) {
            problems.push(format!("{name} ({source_label}): missing sibling target `{tok}`"));
        }
    }
}

fn check_refs_in_markdown(
    skill_dir: &Path,
    name: &str,
    source_label: &str,
    text: &str,
    siblings: &HashSet<String>,
    problems: &mut Vec<String>,
) {
    let mut seen: HashSet<String> = HashSet::new();
    for tok in extract_backtick_refs(text) {
        if !seen.insert(tok.clone()) {
            continue;
        }
        if let Some(target) = tok.strip_prefix("skill://") {
            check_skill_uri_ref(skill_dir, name, source_label, &tok, target, siblings, problems);
        } else if is_checked_ref_ext(&tok) && !skill_dir.join(&tok).exists() {
            problems.push(format!(
                "{} ({}): missing referenced file `{}`",
                name, source_label, tok
            ));
        }
    }
}

pub fn check_one_skill(skill_dir: &Path, siblings: &HashSet<String>) -> Vec<String> {
    let mut problems = Vec::new();
    let name = skill_dir
        .file_name()
        .map(|n| n.to_string_lossy().into_owned())
        .unwrap_or_else(|| skill_dir.display().to_string());
    let skill_md = skill_dir.join("SKILL.md");
    let Ok(text) = fs::read_to_string(&skill_md) else {
        problems.push(format!("{}: missing SKILL.md", name));
        return problems;
    };
    if text.len() > MAX_SKILL_BYTES {
        problems.push(format!(
            "{}: SKILL.md is {} bytes (> {} max)",
            name,
            text.len(),
            MAX_SKILL_BYTES
        ));
    }
    if !text.starts_with("---\n") && !text.starts_with("---\r\n") {
        problems.push(format!("{}: SKILL.md missing YAML frontmatter", name));
    } else {
        let rest = text
            .strip_prefix("---\r\n")
            .or_else(|| text.strip_prefix("---\n"))
            .unwrap_or("");
        if let Some(end) = rest.find("\n---") {
            let fm = &rest[..end];
            if !fm.lines().any(|l| l.starts_with("name:")) {
                problems.push(format!("{}: frontmatter missing `name:`", name));
            }
            if !fm.lines().any(|l| l.starts_with("description:")) {
                problems.push(format!("{}: frontmatter missing `description:`", name));
            }
        } else {
            problems.push(format!("{}: unclosed YAML frontmatter", name));
        }
    }
    check_refs_in_markdown(skill_dir, &name, "SKILL.md", &text, siblings, &mut problems);
    let refs_dir = skill_dir.join("references");
    if refs_dir.is_dir() {
        let mut ref_files = Vec::new();
        collect_reference_md_files(&refs_dir, &mut ref_files);
        for rf in ref_files {
            if let Ok(ref_text) = fs::read_to_string(&rf) {
                let rel = rf
                    .strip_prefix(skill_dir)
                    .map(|p| p.to_string_lossy().replace('\\', "/"))
                    .unwrap_or_else(|_| rf.display().to_string());
                check_refs_in_markdown(skill_dir, &name, &rel, &ref_text, siblings, &mut problems);
            }
        }
    }
    problems
}

pub fn run(args: &[String]) -> ExitCode {
    run_with_default_parent(args, Path::new("plugins/deepmodebot/skills"))
}

fn collect_skill_dirs(args: &[String], default_parent: &Path) -> Result<(bool, Vec<PathBuf>), &'static str> {
    let mut as_json = false;
    let mut dirs = Vec::new();
    let mut root = None;
    let mut args = args.iter().map(String::as_str);
    while let Some(arg) = args.next() {
        match arg {
            "--json" => as_json = true,
            "--root" => root = Some(args.next().filter(|v| !v.starts_with('-')).ok_or("--root needs a directory")?),
            flag if flag.starts_with('-') => return Err("unknown skill-check option"),
            dir => dirs.push(PathBuf::from(dir)),
        }
    }
    let base = Path::new(root.unwrap_or("."));
    if dirs.is_empty() {
        let default_real = dmb_core::paths::real_path(&base.join(default_parent));
        if let Ok(rd) = fs::read_dir(&default_real) {
            dirs.extend(
                rd.flatten()
                    .map(|e| e.path())
                    .filter(|p| p.is_dir())
                    .map(|p| dmb_core::paths::real_path(&p)),
            );
        }
        dirs.sort();
    } else {
        dirs = dirs.into_iter().map(|p| dmb_core::paths::real_path(&base.join(p))).collect();
    }
    Ok((as_json, dirs))
}

fn collect_sibling_names(dirs: &[PathBuf]) -> HashSet<String> {
    let mut siblings = HashSet::new();
    for parent in dirs.iter().filter_map(|d| d.parent()) {
        if let Ok(rd) = fs::read_dir(parent) {
            siblings.extend(
                rd.flatten()
                    .filter(|e| e.path().is_dir())
                    .map(|e| e.file_name().to_string_lossy().into_owned()),
            );
        }
    }
    siblings
}

fn run_with_default_parent(args: &[String], default_parent: &Path) -> ExitCode {
    let (as_json, dirs) = match collect_skill_dirs(args, default_parent) {
        Ok(selection) => selection,
        Err(msg) => { eprintln!("skill-check: {msg}"); return ExitCode::from(2); }
    };
    if dirs.is_empty() {
        let msg = "no skill directories found";
        if as_json {
            println!(
                "{{\"engine\":\"rust-parallel\",\"skills\":0,\"ok\":false,\"problems\":[{}]}}",
                json_escape(msg)
            );
        } else {
            println!("dmb-gate skill-check [FAIL]: {msg}");
        }
        return ExitCode::from(1);
    }

    let siblings = collect_sibling_names(&dirs);
    let problems: Vec<String> = parallel_map(&dirs, |d| check_one_skill(d, &siblings))
        .into_iter()
        .flatten()
        .collect();
    let ok = problems.is_empty();

    if as_json {
        let items: Vec<String> = problems.iter().map(|p| json_escape(p)).collect();
        println!(
            "{{\"engine\":\"rust-parallel\",\"skills\":{},\"ok\":{},\"problems\":[{}]}}",
            dirs.len(),
            ok,
            items.join(",")
        );
    } else if ok {
        println!("dmb-gate skill-check [OK]: {} skill(s) validated", dirs.len());
    } else {
        println!("dmb-gate skill-check [FAIL]: {} problem(s)", problems.len());
        for p in &problems {
            println!("  - {}", p);
        }
    }
    ExitCode::from(u8::from(!ok))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn detects_missing_scripts_and_assets_even_without_scripts_dir() {
        let base = std::env::temp_dir().join(format!("dmb-skill-check-{}", std::process::id()));
        let skill_dir = base.join("demo-skill");
        let _ = fs::remove_dir_all(&base);
        fs::create_dir_all(skill_dir.join("references")).expect("mkdir refs");
        fs::write(
            skill_dir.join("SKILL.md"),
            "---\nname: demo-skill\ndescription: test\n---\nRun `scripts/missing.py` and `python -B \"<this skill>/assets/gap-audit/gap_audit.py\"`.\n",
        )
        .expect("write SKILL.md");
        fs::write(
            skill_dir.join("references/guide.md"),
            "Legacy guard `scripts/antigravity-guard.mjs`.\n",
        )
        .expect("write guide.md");

        let siblings = HashSet::from(["demo-skill".to_string()]);
        let problems = check_one_skill(&skill_dir, &siblings);
        assert!(
            problems.iter().any(|p| p.contains("scripts/missing.py")),
            "expected missing scripts/missing.py, got: {problems:?}"
        );
        assert!(
            problems
                .iter()
                .any(|p| p.contains("assets/gap-audit/gap_audit.py")),
            "expected missing assets/gap-audit/gap_audit.py, got: {problems:?}"
        );
        assert!(
            problems
                .iter()
                .any(|p| p.contains("scripts/antigravity-guard.mjs")),
            "expected missing scripts/antigravity-guard.mjs in references/guide.md, got: {problems:?}"
        );

        let _ = fs::remove_dir_all(&base);
    }

    #[test]
    fn reports_unknown_skill_uri_when_siblings_non_empty_and_ignores_placeholders() {
        let base = std::env::temp_dir().join(format!("dmb-skill-uri-{}", std::process::id()));
        let skill_dir = base.join("demo-skill");
        let sibling_dir = base.join("other-skill");
        let _ = fs::remove_dir_all(&base);
        fs::create_dir_all(&skill_dir).expect("mkdir skill");
        fs::create_dir_all(&sibling_dir).expect("mkdir sibling");
        fs::write(
            skill_dir.join("SKILL.md"),
            concat!(
                "---\nname: demo-skill\ndescription: test\n---\n",
                "Valid `skill://other-skill`, placeholder `skill://<name>` and `skill://<skill>/foo.md`, ",
                "bare `skill://`, and broken `skill://missing-skill` plus `skill://ghost/references/x.md`.\n",
            ),
        )
        .expect("write SKILL.md");

        let siblings = HashSet::from(["demo-skill".to_string(), "other-skill".to_string()]);
        let problems = check_one_skill(&skill_dir, &siblings);
        assert!(
            problems.iter().any(|p| p.contains("skill://missing-skill")),
            "expected unknown skill://missing-skill error, got: {problems:?}"
        );
        assert!(
            problems.iter().any(|p| p.contains("skill://ghost/references/x.md")),
            "expected unknown skill://ghost/references/x.md error, got: {problems:?}"
        );
        assert!(
            !problems.iter().any(|p| p.contains("other-skill") || p.contains("<name>") || p.contains("<skill>")),
            "valid sibling and placeholders must not be flagged: {problems:?}"
        );

        // When siblings is empty, unknown skill URIs are not flagged.
        let empty_problems = check_one_skill(&skill_dir, &HashSet::new());
        assert!(
            empty_problems.is_empty(),
            "empty siblings must not flag skill:// links: {empty_problems:?}"
        );

        let _ = fs::remove_dir_all(&base);
    }

    #[test]
    fn frontend_motion_100_root_scans_nested_skills_and_reports_broken_references() {
        let project = crate::testing::TestRepo::new("skill-check-root");
        let skill = project.0.join("plugins/deepmodebot/skills/sample");
        fs::create_dir_all(&skill).unwrap();
        let args = ["--root".into(), project.0.to_string_lossy().into_owned()];
        let header = "---\nname: sample\ndescription: Verify root discovery.\n---\n";
        fs::write(skill.join("SKILL.md"), header).unwrap();
        assert_eq!(run(&args), ExitCode::SUCCESS);
        fs::write(skill.join("SKILL.md"), format!("{header}Use `scripts/absent.py`.\n")).unwrap();
        assert_eq!(run(&args), ExitCode::from(1));
        assert_eq!(run(&["--root".into()]), ExitCode::from(2));
    }

    #[test]
    fn fails_when_no_skill_dirs_found_and_resolves_siblings_via_real_path() {
        let missing = std::env::temp_dir().join(format!(
            "dmb-skill-empty-{}",
            std::process::id()
        ));
        let _ = fs::remove_dir_all(&missing);
        assert_eq!(
            run_with_default_parent(&[], &missing),
            ExitCode::from(1),
            "empty skill directory list must exit non-zero"
        );
    }
}
