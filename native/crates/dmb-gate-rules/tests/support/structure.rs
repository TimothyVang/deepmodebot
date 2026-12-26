use super::*;
use dmb_gate_base::testing::TestRepo;

const CONTRACT: &str = "# 01 - job\n\n## Inputs\n- Reference (every run): `../../_shared/voice.md`\n\n## Process\n1. Draft it.\n\n## Outputs\n- `draft.md` -> `output/`\n\n## Check\nA person reads the draft aloud.\n";

fn repo(name: &str, files: &[(&str, &str)]) -> TestRepo {
    let repo = TestRepo::new(name);
    for (path, text) in files {
        put(&repo, path, text);
    }
    repo
}

fn put(repo: &TestRepo, path: &str, text: &str) {
    let file = repo.0.join(path);
    fs::create_dir_all(file.parent().unwrap()).unwrap();
    fs::write(file, text).unwrap();
}

fn policy() -> Policy {
    Policy { required: true, entry: "AGENTS.md".into(), entry_lines: 60, glossary: String::new(), step_tokens: 8000 }
}

fn rules(repo: &TestRepo, policy: &Policy) -> Vec<(&'static str, String)> {
    check(&repo.0, policy, false, None).into_iter().map(|f| (f.rule, f.file)).collect()
}

fn hits(repo: &TestRepo) -> Vec<(&'static str, String)> {
    rules(repo, &policy())
}

fn at(rule: &'static str, file: &str) -> (&'static str, String) {
    (rule, file.to_owned())
}

#[test]
fn folder_map_and_tree_must_agree_in_both_directions() {
    let map = "# App\n\n| Folder | Its one job |\n|---|---|\n| `src/` | the program |\n| `docs/` | the manual |\n";
    let repo = repo("map", &[("AGENTS.md", map), ("src/a.rs", ""), ("docs/a.md", ""), (".github/x.yml", "")]);
    assert_eq!(hits(&repo), []);

    put(&repo, "scripts/run.sh", "");
    put(&repo, "misc/a.txt", "");
    assert_eq!(hits(&repo), [at("folder-name-vague", "misc"), at("folder-unlisted", "scripts")]);

    put(&repo, "AGENTS.md", "| Folder | Job |\n|---|---|\n| `src/` | code |\n| `docs/` | {one job} |\n| `scripts/` | Code |\n| `gone/` | nothing |\n| `misc/` | odds |\n");
    let found: Vec<_> = hits(&repo).into_iter().map(|(rule, _)| rule).collect();
    assert_eq!(found, ["folder-name-vague", "folder-job-missing", "folder-job-duplicate", "folder-map-stale"]);
}

#[test]
fn git_decides_which_folders_exist() {
    let map = "| Folder | Job |\n|---|---|\n| `src/` | code |\n";
    let repo = repo("git", &[("AGENTS.md", map), ("src/a.rs", ""), ("old/a.rs", ""), (".gitignore", "/cache/\n"), ("cache/x", "")]);
    let git = |args: &[&str]| assert!(new_command("git").arg("-C").arg(&repo.0).args(args).output().unwrap().status.success());
    git(&["init", "-q"]);
    git(&["add", "."]);
    assert_eq!(hits(&repo), [at("folder-unlisted", "old")]);
    fs::remove_dir_all(repo.0.join("old")).unwrap();
    put(&repo, "new folder/b.rs", "");
    assert_eq!(hits(&repo), [at("folder-unlisted", "new folder")]);
    let staged: Vec<_> = check(&repo.0, &policy(), true, None).into_iter().map(|f| f.file).collect();
    assert_eq!(staged, ["old"]);
}

#[test]
fn entry_file_stays_a_short_map_that_other_agents_point_at() {
    let repo = repo("entry", &[("CLAUDE.md", "Use tabs.")]);
    assert_eq!(hits(&repo), [at("entry-missing", "AGENTS.md")]);

    let generated = format!("<!-- deepmodebot:begin -->\n{}<!-- deepmodebot:end -->\n", "rule\n".repeat(200));
    put(&repo, "AGENTS.md", &generated);
    assert_eq!(hits(&repo), [at("entry-pointer-missing", "CLAUDE.md")]);

    put(&repo, "CLAUDE.md", "@AGENTS.md\n");
    put(&repo, "AGENTS.md", &format!("{generated}{}", "rule\n".repeat(61)));
    assert_eq!(hits(&repo), [at("entry-too-long", "AGENTS.md")]);
}

fn pipeline(name: &str) -> TestRepo {
    let map = "| Folder | Job |\n|---|---|\n| `stages/` | the steps |\n| `_shared/` | the rules |\n";
    let second = CONTRACT.replace("- Reference", "- Working (this run): `../01_plan/output/draft.md`\n- Reference");
    repo(name, &[
        ("AGENTS.md", map),
        ("_shared/voice.md", "Plain."),
        ("stages/01_plan/CONTEXT.md", CONTRACT),
        ("stages/02_write/CONTEXT.md", &second),
    ])
}

#[test]
fn every_stage_needs_a_filled_contract_with_real_inputs() {
    let repo = pipeline("contracts");
    assert_eq!(hits(&repo), []);

    put(&repo, "stages/02_edit/notes.md", "");
    assert_eq!(hits(&repo), [at("stage-number-duplicate", "stages/02_write"), at("stage-contract-missing", "stages/02_edit")]);
    fs::remove_dir_all(repo.0.join("stages/02_edit")).unwrap();

    let contract = "stages/01_plan/CONTEXT.md";
    for (text, rule) in [
        (CONTRACT.replace("## Check\nA person reads the draft aloud.\n", ""), "contract-section-missing"),
        (CONTRACT.replace("A person reads the draft aloud.", "Review it."), "contract-check-vague"),
        (CONTRACT.replace("Draft it.", "{Transform the input.}"), "contract-placeholder"),
        (CONTRACT.replace("voice.md", "tone.md"), "contract-input-missing"),
        (CONTRACT.replace("voice.md", "Voice.md"), "contract-input-missing"),
        (CONTRACT.replace("Draft it.", "Follow [the guide](guide.md)."), "link-broken"),
    ] {
        put(&repo, contract, &text);
        assert_eq!(hits(&repo), [at(rule, contract)], "{text}");
    }
    put(&repo, contract, &CONTRACT.replace("Draft it.", "Save `{slug}.md`.\n```\n[x](missing.md) {y}\n```"));
    assert_eq!(hits(&repo), []);
}

#[test]
fn a_working_input_may_be_missing_only_when_its_stage_exists() {
    let repo = pipeline("working");
    let second = "stages/02_write/CONTEXT.md";
    let text = fs::read_to_string(repo.0.join(second)).unwrap();
    put(&repo, second, &text.replace("01_plan", "01_research"));
    assert_eq!(hits(&repo), [at("contract-input-missing", second)]);
}

#[test]
fn a_step_loads_only_what_fits() {
    let repo = pipeline("budget");
    put(&repo, "_shared/voice.md", &"word ".repeat(7000));
    let over = [at("step-context-too-large", "stages/01_plan/CONTEXT.md"), at("step-context-too-large", "stages/02_write/CONTEXT.md")];
    assert_eq!(hits(&repo), over);
    assert_eq!(rules(&repo, &Policy { step_tokens: 10_000, ..policy() }), []);
}

#[test]
fn a_failed_check_stops_the_stages_after_it() {
    let repo = pipeline("verdict");
    put(&repo, "stages/01_plan/output/check.md", "fail: no sources\n");
    put(&repo, "stages/02_write/output/.gitkeep", "");
    assert_eq!(hits(&repo), []);
    put(&repo, "stages/02_write/output/draft.md", "text");
    assert_eq!(hits(&repo), [at("check-bypassed", "stages/02_write/output")]);
    put(&repo, "stages/01_plan/output/check.md", "pass\n");
    assert_eq!(hits(&repo), []);
    put(&repo, "stages/01_plan/output/check.md", "looks fine\n");
    assert_eq!(hits(&repo), [at("check-verdict-invalid", "stages/01_plan/output/check.md")]);
}

#[test]
fn numbered_folders_without_contracts_are_left_alone() {
    let map = "| Folder | Job |\n|---|---|\n| `db/` | data |\n| `docs/` | manual |\n";
    let repo = repo("numbers", &[("AGENTS.md", map), ("db/20240101_init/up.sql", ""), ("docs/01_intro/a.md", "[x](gone.md)")]);
    assert_eq!(hits(&repo), []);
}

#[test]
fn notes_use_the_schemas_types_in_the_schemas_folders() {
    let schema = "| `type:` | Lives at |\n|---|---|\n| team | `teams/<slug>/{Team Name}.md` |\n| pattern | `patterns/<slug>.md` |\n";
    let map = "| Folder | Job |\n|---|---|\n| `map/` | who does what |\n";
    let repo = repo("schema", &[
        ("AGENTS.md", map),
        ("map/_meta/schema.md", schema),
        ("map/teams/ops/Ops Team.md", "---\ntype: team   # card\n---\n# Ops\n"),
        ("map/patterns/CONTEXT.md", "# Patterns\n"),
        ("map/readme-notes/free.md", "no type here"),
    ]);
    assert_eq!(hits(&repo), []);

    put(&repo, "map/patterns/a.md", "# No type\n");
    put(&repo, "map/patterns/b.md", "---\ntype: team\n---\n");
    put(&repo, "map/patterns/c.md", "---\ntype: gripe\nconsumes: [\"../gone.md\"]\n---\n");
    assert_eq!(hits(&repo), [
        at("note-untyped", "map/patterns/a.md"),
        at("note-misplaced", "map/patterns/b.md"),
        at("note-type-unknown", "map/patterns/c.md"),
        at("link-broken", "map/patterns/c.md"),
    ]);
    put(&repo, "map/_meta/schema.md", "# Schema\n");
    assert_eq!(hits(&repo)[0], at("schema-has-no-types", "map/_meta/schema.md"));
}

#[test]
fn a_generated_index_must_match_its_notes() {
    let map = "| Folder | Job |\n|---|---|\n| `records/` | clients |\n";
    let repo = repo("index", &[
        ("AGENTS.md", map),
        ("records/acme/CONTEXT.md", "---\nstatus: active\n---\n# Acme\n"),
        ("records/beta corp.md", "---\ntitle: \"Beta\"\ndescription: A lead.\n---\n"),
    ]);
    write_index(&repo.0, "records").unwrap();
    let index = fs::read_to_string(repo.0.join("records/_index.md")).unwrap();
    assert!(index.ends_with("# Records\n\n- [Acme](acme/CONTEXT.md) (active)\n- [Beta](beta%20corp.md) - A lead.\n"), "{index}");
    assert_eq!(hits(&repo), []);
    put(&repo, "records/_index.md", &index.replacen("dmb gate structure index", "_tools/index.py", 1));
    assert_eq!(hits(&repo), []);
    put(&repo, "records/gamma.md", "# Gamma\n");
    assert_eq!(hits(&repo), [at("index-stale", "records/_index.md")]);
    assert!(write_index(&repo.0, "../elsewhere").is_err());
}

#[test]
fn names_use_the_glossarys_word_for_a_concept() {
    let glossary = "## Terms\n\n**Spec board**: The list of specs.\nNot: scoreboard, TaskList\n\n**Gate**: A check that can block.\nNot: check\n\n**Check**: One stage's stop.\n";
    let map = "| Folder | Job |\n|---|---|\n| `src/` | code |\n";
    let repo = repo("words", &[("AGENTS.md", map), ("GLOSSARY.md", glossary), ("src/spec_board.rs", ""), ("src/check.rs", "")]);
    let policy = Policy { glossary: "GLOSSARY.md".into(), ..policy() };
    assert_eq!(rules(&repo, &policy), []);
    put(&repo, "src/task_list/view.rs", "");
    put(&repo, "src/Scoreboard.tsx", "");
    assert_eq!(rules(&repo, &policy), [at("rejected-synonym", "src/Scoreboard.tsx"), at("rejected-synonym", "src/task_list")]);

    let words = Glossary::load(&Tree::load(&repo.0, false), "GLOSSARY.md", &mut Vec::new());
    let added: Vec<_> = ["pub(crate) struct Scoreboard {", "export class SpecBoard {", "let Scoreboard = 1;", "enum ScoreboardRow {"]
        .iter()
        .enumerate()
        .map(|(i, line)| (i + 1, line.to_string()))
        .collect();
    let mut out = Vec::new();
    words.check_types("src/a.rs", &added, &mut out);
    assert_eq!(out.iter().map(|f| (f.rule, f.line)).collect::<Vec<_>>(), [("rejected-synonym", 1)]);

    put(&repo, "GLOSSARY.md", &format!("{glossary}\n**gate**: Again.\n"));
    assert_eq!(rules(&repo, &policy)[0], at("glossary-term-duplicate", "GLOSSARY.md"));
}

#[test]
fn a_policy_cannot_make_init_write_outside_the_project() {
    let outer = repo("outside", &[("app/src/a.rs", ""), ("AGENTS.md", "mine\n")]);
    let app = outer.0.join("app");
    let absolute = outer.0.join("words.md").to_string_lossy().replace('\\', "/");
    for attribute in ["entry=\"../AGENTS.md\"".to_owned(), "glossary=\"../words.md\"".into(), format!("glossary=\"{absolute}\"")] {
        put(&outer, "app/.deepmodebot/policy.xml", &format!("<structure required=\"true\" {attribute}/>\n"));
        let error = seed_required(&app).unwrap_err();
        assert!(error.contains("outside the project"), "{attribute}: {error}");
        assert_eq!(fs::read_to_string(outer.0.join("AGENTS.md")).unwrap(), "mine\n");
        assert!(!outer.0.join("words.md").exists());
    }
}

#[cfg(unix)]
#[test]
fn links_cannot_carry_a_write_outside_the_project() {
    use std::os::unix::fs::symlink;
    let outer = repo("links", &[("app/src/a.rs", ""), ("elsewhere/note.md", "# Note\n"), ("target.md", "mine\n")]);
    let app = outer.0.join("app");
    symlink(outer.0.join("elsewhere"), app.join("notes")).unwrap();
    assert!(write_index(&app, "notes").unwrap_err().contains("outside the project"));
    assert!(!outer.0.join("elsewhere/_index.md").exists());

    symlink(outer.0.join("target.md"), app.join("AGENTS.md")).unwrap();
    assert!(init(&app).unwrap_err().contains("link"));
    assert_eq!(fs::read_to_string(outer.0.join("target.md")).unwrap(), "mine\n");
}

#[test]
fn init_adds_the_map_once_and_leaves_the_jobs_to_a_person() {
    let repo = repo("init", &[
        (POLICY, "<deepmode-policy>\n  <enforcement>\n  </enforcement>\n</deepmode-policy>\n"),
        ("AGENTS.md", "Existing rules.\n"),
        ("src/a.rs", ""),
    ]);
    assert!(check_required(&repo.0, false, &[]).is_empty());
    assert_eq!(init(&repo.0).unwrap().len(), 3);
    let found = |repo: &TestRepo| check_required(&repo.0, false, &[]).into_iter().map(|f| f.rule).collect::<Vec<_>>();
    assert_eq!(found(&repo), ["folder-job-missing"]);
    let entry = fs::read_to_string(repo.0.join("AGENTS.md")).unwrap();
    assert!(entry.starts_with("Existing rules.\n\n## Where things live\n"), "{entry}");

    put(&repo, "AGENTS.md", &entry.replace("{one job}", "the program"));
    assert!(found(&repo).is_empty());
    assert!(init(&repo.0).unwrap().is_empty());
    put(&repo, "web/a.ts", "");
    init(&repo.0).unwrap();
    let entry = fs::read_to_string(repo.0.join("AGENTS.md")).unwrap();
    assert!(entry.ends_with("| `src/` | the program |\n| `web/` | {one job} |\n"), "{entry}");

    put(&repo, ".deepmodebot/rules/ledger.json", "{}");
    assert!(init(&repo.0).is_err());
}
