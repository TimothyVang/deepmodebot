//! The merge queue on a real shared repository. Only the pull requests are simulated.

mod board_repo;

use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::fs;
use std::path::{Path, PathBuf};

use board_repo::{job, Repo};
use dmb_core::crypto::random_hex;
use dmb_core::git::git;
use dmb_state::board::plan::{Job, State};
use dmb_state::board::Board;
use dmb_state::landing::{Decision, Host, Pull, Queue, Report, Verdict};

fn run(dir: &Path, args: &[&str]) -> String {
    let result = git(dir, &[&["-c", "user.name=t", "-c", "user.email=t@example.com"], args].concat());
    assert_eq!(result.code, 0, "git {args:?}: {}", result.stderr);
    result.stdout.trim().to_string()
}

/// Merges in a clone of its own, as GitHub does: one squashed commit per pull request.
struct Hosting {
    clone: Repo,
    verdicts: RefCell<HashMap<String, Verdict>>,
    /// A file that someone else pushes to the trunk just before the next merge.
    meanwhile: RefCell<Option<&'static str>>,
    merge_commits: Cell<bool>,
    merges: Cell<usize>,
    undo_fails: Cell<bool>,
    /// The trunk that the last pull request was opened against.
    target: RefCell<String>,
    comments: RefCell<Vec<String>>,
}

impl Hosting {
    fn push(&self, message: &str) -> String {
        run(&self.clone.0, &["commit", "-qm", message]);
        run(&self.clone.0, &["push", "-q", "origin", "HEAD:main"]);
        run(&self.clone.0, &["rev-parse", "HEAD"])
    }

    fn latest(&self) {
        run(&self.clone.0, &["fetch", "-q", "origin"]);
        run(&self.clone.0, &["checkout", "-q", "--detach", "origin/main"]);
    }
}

impl Host for Hosting {
    fn pull(&self, job: &Job, branch: &str, head: &str, trunk: &str) -> Result<Pull, String> {
        *self.target.borrow_mut() = trunk.into();
        run(Path::new(&job.worktree), &["push", "-q", "origin", &format!("{head}:refs/heads/{branch}")]);
        let verdict = self.verdicts.borrow().get(&job.id).cloned().unwrap_or(Verdict::Ready);
        Ok(Pull { number: 1, head: head.into(), verdict })
    }

    fn merge(&self, pull: &Pull, trunk: &str) -> Result<String, String> {
        assert_eq!(trunk, "main");
        self.latest();
        if let Some(file) = self.meanwhile.take() {
            fs::write(self.clone.0.join(file), "someone else").unwrap();
            run(&self.clone.0, &["add", "-A"]);
            self.push("someone else's change");
        }
        run(&self.clone.0, &["merge", "-q", if self.merge_commits.get() { "--no-ff" } else { "--squash" }, "--no-commit", &pull.head]);
        self.merges.set(self.merges.get() + 1);
        Ok(self.push("landed"))
    }

    fn comment(&self, _: &Pull, text: &str) -> Result<(), String> {
        self.comments.borrow_mut().push(text.into());
        Ok(())
    }

    fn undo(&self, branch: &str, _title: &str, _why: &str, trunk: &str) -> Result<(), String> {
        if self.undo_fails.get() { return Err("the host is gone".into()); }
        let main = self.clone.0.with_extension("main");
        run(&PathBuf::from(fs::read_to_string(main).unwrap()), &["push", "-q", "origin", &format!("{branch}:{trunk}")]);
        Ok(())
    }
}

struct World {
    origin: PathBuf,
    main: Repo,
    host: Hosting,
    board: Board,
    checks: Cell<usize>,
    /// What the reviewer says about a job. It accepts every other one.
    findings: HashMap<String, Result<String, String>>,
}

impl World {
    fn new(name: &str) -> Self {
        let main = Repo::new(name);
        fs::write(main.0.join(".gitattributes"), "* -text\n").unwrap();
        fs::write(main.0.join("lines.txt"), "1\n2\n3\n").unwrap();
        main.commit(&main.0);
        let origin = std::env::temp_dir().join(format!("dmb-origin-{}.git", random_hex(6)));
        run(&main.0, &["clone", "-q", "--bare", ".", &origin.to_string_lossy()]);
        run(&main.0, &["remote", "add", "origin", &origin.to_string_lossy()]);
        run(&main.0, &["fetch", "-q", "origin"]);
        let clone = Repo(std::env::temp_dir().join(format!("dmb-hosting-{}", random_hex(6))));
        run(&main.0, &["clone", "-q", &origin.to_string_lossy(), &clone.0.to_string_lossy()]);
        fs::write(clone.0.with_extension("main"), main.0.to_string_lossy().as_bytes()).unwrap();
        let board = Board::open(&main.0).unwrap();
        let host = Hosting { clone, verdicts: RefCell::default(), meanwhile: RefCell::default(), merge_commits: Cell::new(false), merges: Cell::new(0), undo_fails: Cell::new(false), target: RefCell::default(), comments: RefCell::default() };
        Self { origin, main, host, board, checks: Cell::new(0), findings: HashMap::new() }
    }

    /// A job whose work is one file with this text, committed and marked as built.
    fn built(&mut self, id: &str, file: &str, text: &str) {
        self.board.add(job(id, &[id])).unwrap();
        let claimed = self.board.claim(id, 1_000, 600).unwrap().unwrap();
        assert_eq!(claimed.id, id);
        self.finish(id, file, text);
    }

    fn finish(&mut self, id: &str, file: &str, text: &str) {
        let worktree = PathBuf::from(self.job(id).worktree);
        fs::write(worktree.join(file), text).unwrap();
        self.main.commit(&worktree);
        self.board.built(id, id).unwrap();
    }

    fn job(&self, id: &str) -> Job { self.board.jobs().unwrap().into_iter().find(|job| job.id == id).unwrap() }

    /// The project's checks: they fail on a file named `bad…`, and when both `x` and `y` are there.
    fn pass(&mut self) -> Report { self.try_pass().unwrap() }

    fn try_pass(&mut self) -> Result<Report, String> {
        let checks = &self.checks;
        let check = |dir: &Path| {
            checks.set(checks.get() + 1);
            let names: Vec<String> = fs::read_dir(dir).unwrap().map(|entry| entry.unwrap().file_name().to_string_lossy().into_owned()).collect();
            let has = |name: &str| names.iter().any(|found| found == name);
            if names.iter().any(|name| name.starts_with("bad")) { return Err("a bad file".into()); }
            if has("x") && has("y") { Err("x and y do not work together".into()) } else { Ok(()) }
        };
        let findings = &self.findings;
        let review = |job: &Job, _: &str, _: &str| match findings.get(&job.id) {
            Some(Err(nobody)) => Err(nobody.clone()),
            Some(Ok(found)) => Ok(Decision { result: Err(found.clone()), news: Some(format!("{}: {found}", job.id)) }),
            None => Ok(Decision { result: Ok(()), news: None }),
        };
        Queue::open(&mut self.board, &self.host, &check)?.reviewed_by(Some(&review)).pass()
    }

    fn trunk_files(&self) -> Vec<String> {
        run(&self.main.0, &["fetch", "-q", "origin"]);
        run(&self.main.0, &["ls-tree", "--name-only", "origin/main"]).lines().filter(|name| !name.starts_with('.') && *name != "seed.txt" && *name != "lines.txt").map(str::to_owned).collect()
    }
}

impl Drop for World {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.origin);
        let _ = fs::remove_file(self.host.clone.0.with_extension("main"));
    }
}

fn ids(pairs: &[(String, String)]) -> Vec<&str> { pairs.iter().map(|(id, _)| id.as_str()).collect() }

#[test]
fn an_idle_queue_does_not_need_the_remote_but_a_built_job_does() {
    let mut world = World::new("idle");
    world.board.add(job("a", &["a"])).unwrap();
    world.board.claim("a", 1_000, 600).unwrap().unwrap();
    run(&world.main.0, &["remote", "set-url", "origin", "missing.git"]);
    assert_eq!(world.pass(), Report::default());
    world.finish("a", "a", "work");
    assert!(world.try_pass().is_err());
    assert_eq!(world.job("a").state, State::Built);
}

#[test]
fn good_jobs_land_together_after_one_check() {
    let mut world = World::new("together");
    for id in ["a", "b", "c"] { world.built(id, id, "work"); }
    let report = world.pass();
    assert_eq!(report.landed, ["a", "b", "c"], "{report:?}");
    assert_eq!(world.checks.get(), 1);
    assert_eq!(world.trunk_files(), ["a", "b", "c"]);
    assert_eq!(world.job("a").state, State::Landed);
    assert!(!world.main.0.join(".worktrees/a").exists(), "a landed worktree is cleared away");
    assert_eq!(world.pass(), Report::default());
}

#[test]
fn only_what_the_reviewer_accepts_lands() {
    let mut world = World::new("reviewed");
    for id in ["a", "b", "c"] { world.built(id, id, "work"); }
    world.findings = HashMap::from([("b".into(), Ok("b:1 is wrong".into())), ("c".into(), Err("no model can review now".into()))]);
    let report = world.pass();
    assert_eq!(report.landed, ["a"], "{report:?}");
    assert_eq!(report.sent_back, [("b".into(), "b:1 is wrong".into())]);
    assert_eq!(report.waiting, [("c".into(), "no model can review now".into())]);
    assert_eq!(world.host.comments.borrow().as_slice(), ["b: b:1 is wrong"]);
    assert_eq!(world.job("c").state, State::Built);
}

#[test]
fn a_bad_job_goes_back_and_the_others_land() {
    let mut world = World::new("bad");
    for id in ["a", "b", "c", "d"] { world.built(id, if id == "c" { "bad-c" } else { id }, "work"); }
    let report = world.pass();
    assert_eq!(report.landed, ["a", "b", "d"], "{report:?}");
    assert_eq!(ids(&report.sent_back), ["c"]);
    assert_eq!(world.trunk_files(), ["a", "b", "d"]);
    let back = world.job("c");
    assert_eq!((back.state, back.fix), (State::Ready, true));
    assert!(back.note.contains("a bad file"), "{}", back.note);
    assert!(world.checks.get() <= 6, "{} checks", world.checks.get());

    let again = world.board.claim("c", 2_000, 600).unwrap().unwrap();
    assert_eq!(again.id, "c", "the worker gets it back first");
    fs::remove_file(Path::new(&again.worktree).join("bad-c")).unwrap();
    world.finish("c", "c", "fixed");
    assert_eq!(world.pass().landed, ["c"]);
    assert_eq!(world.trunk_files(), ["a", "b", "c", "d"]);
}

#[test]
fn jobs_that_only_fail_together_do_not_land_together() {
    let mut world = World::new("pair");
    for id in ["x", "y"] { world.built(id, id, "work"); }
    let report = world.pass();
    assert_eq!((report.landed.as_slice(), ids(&report.sent_back)), (["x".to_string()].as_slice(), vec!["y"]), "{report:?}");
    assert!(world.job("y").note.contains("do not work together"));
    assert_eq!(world.trunk_files(), ["x"]);
}

#[test]
fn a_job_on_the_same_lines_goes_back_with_the_file() {
    let mut world = World::new("lines");
    world.built("a", "lines.txt", "1\none\n3\n");
    world.built("b", "lines.txt", "1\nother\n3\n");
    world.built("c", "c", "work");
    let report = world.pass();
    assert_eq!(report.landed, ["a", "c"], "{report:?}");
    assert!(world.job("b").note.contains("lines.txt"), "{}", world.job("b").note);
}

#[test]
fn nobody_is_blamed_for_a_broken_trunk() {
    let mut world = World::new("trunk");
    for id in ["a", "b"] { world.built(id, id, "work"); }
    world.host.latest();
    fs::write(world.host.clone.0.join("bad-trunk"), "x").unwrap();
    run(&world.host.clone.0, &["add", "-A"]);
    world.host.push("breaks the trunk");
    let report = world.pass();
    assert!(report.trunk_broken.is_some() && report.landed.is_empty() && report.sent_back.is_empty(), "{report:?}");
    assert_eq!(world.job("a").state, State::Built);
    let repair = world.board.claim("anyone", 2_000, 600).unwrap().unwrap();
    assert!(repair.id.starts_with("repair-") && repair.note.contains("a bad file"));
    world.pass();
    assert_eq!(world.board.jobs().unwrap().len(), 3, "one broken trunk is one repair");
}

#[test]
fn a_merge_that_breaks_the_trunk_is_undone_without_touching_other_work() {
    for merge_commits in [false, true] {
        let mut world = World::new("undo");
        world.host.merge_commits.set(merge_commits);
        world.built("x", "x", "work");
        world.built("a", "a", "work");
        *world.host.meanwhile.borrow_mut() = Some("y");
        let report = world.pass();
        assert_eq!(report.undone, ["a", "x"], "{report:?}");
        assert!(report.landed.is_empty());
        assert_eq!(world.trunk_files(), ["y"], "the other person's change stays");
        assert!(world.job("x").note.contains("do not work together"));
        assert_eq!(world.job("x").state, State::Ready);
    }
}

#[test]
fn a_merge_the_board_never_heard_of_counts_as_landed_unless_it_was_undone() {
    let mut world = World::new("merged");
    for id in ["a", "b"] { world.built(id, id, "work"); }
    let undone = run(Path::new(&world.job("b").worktree), &["rev-parse", "HEAD"]);
    world.board.undone("b", &undone, "it broke the trunk").unwrap();
    world.board.claim("b", 2_000, 600).unwrap();
    world.board.built("b", "b").unwrap();
    world.host.verdicts.borrow_mut().extend(["a", "b"].map(|id| (id.to_string(), Verdict::Merged)));
    let report = world.pass();
    assert_eq!((report.landed.as_slice(), ids(&report.sent_back)), (["a".to_string()].as_slice(), vec!["b"]), "{report:?}");
    assert_eq!(world.host.merges.get(), 0);
}

#[test]
fn a_job_the_host_cannot_merge_gets_the_trunk_merged_in_or_goes_back_with_the_files() {
    let mut world = World::new("behind");
    world.built("clean", "clean", "work");
    world.built("clash", "lines.txt", "1\nmine\n3\n");
    world.host.latest();
    fs::write(world.host.clone.0.join("lines.txt"), "1\ntheirs\n3\n").unwrap();
    run(&world.host.clone.0, &["add", "-A"]);
    world.host.push("someone else's change");
    world.host.verdicts.borrow_mut().extend(["clean", "clash"].map(|id| (id.to_string(), Verdict::Conflicts)));
    let report = world.pass();
    assert_eq!((ids(&report.waiting), ids(&report.sent_back)), (vec!["clean"], vec!["clash"]), "{report:?}");
    assert!(world.job("clash").note.contains("in lines.txt"), "{}", world.job("clash").note);
    let worktree = |id: &str| PathBuf::from(world.job(id).worktree);
    assert_eq!(fs::read_to_string(worktree("clean").join("lines.txt")).unwrap(), "1\ntheirs\n3\n");
    assert_eq!(fs::read_to_string(worktree("clash").join("lines.txt")).unwrap(), "1\nmine\n3\n", "the failed merge is taken back");
    world.host.verdicts.borrow_mut().clear();
    assert_eq!(world.pass().landed, ["clean"]);
}

#[test]
fn a_harmless_change_by_someone_else_is_checked_and_kept() {
    let mut world = World::new("meanwhile");
    world.built("a", "a", "work");
    *world.host.meanwhile.borrow_mut() = Some("z");
    let report = world.pass();
    assert_eq!(report.landed, ["a"], "{report:?}");
    assert_eq!(world.checks.get(), 2, "the new combination is checked");
    assert_eq!(world.trunk_files(), ["a", "z"]);
}

#[test]
fn a_single_current_job_also_has_to_pass_the_checks_of_the_queue() {
    let mut world = World::new("single");
    world.built("a", "bad", "work");
    let report = world.pass();
    assert_eq!((ids(&report.sent_back), report.trunk_broken), (vec!["a"], None), "the host alone said yes");
    assert_eq!(world.host.merges.get(), 0);
}

#[test]
fn what_the_host_already_tested_is_not_tested_again() {
    let mut world = World::new("rest");
    let full = Cell::new(0);
    let quick = Cell::new(0);
    let pass = |world: &mut World, verdict: Result<(), String>| {
        let check = |_: &Path| { full.set(full.get() + 1); Ok(()) };
        let rest = |_: &Path| { quick.set(quick.get() + 1); verdict.clone() };
        let report = Queue::open(&mut world.board, &world.host, &check).unwrap().trusting_the_host(Some(&rest)).pass().unwrap();
        (report.landed, full.replace(0), quick.replace(0))
    };
    world.built("alone", "alone", "work");
    assert_eq!(pass(&mut world, Ok(())), (vec!["alone".to_string()], 0, 1));

    world.built("unsure", "unsure", "work");
    assert_eq!(pass(&mut world, Err("no".into())), (vec!["unsure".to_string()], 1, 1), "a failure is looked into with the full check");

    world.built("a", "a", "work");
    world.built("b", "b", "work");
    assert_eq!(pass(&mut world, Ok(())), (vec!["a".to_string(), "b".to_string()], 1, 0), "nobody tested the two together yet");

    world.built("late", "late", "work");
    world.host.latest();
    fs::write(world.host.clone.0.join("z"), "someone else").unwrap();
    run(&world.host.clone.0, &["add", "-A"]);
    world.host.push("someone else's change");
    assert_eq!(pass(&mut world, Ok(())), (vec!["late".to_string()], 1, 0), "the pull request was tested on an older trunk");
    assert_eq!(world.trunk_files().len(), 6);
}

#[test]
fn a_new_default_branch_becomes_the_trunk() {
    let mut world = World::new("renamed");
    world.built("a", "a", "work");
    world.host.verdicts.borrow_mut().insert("a".into(), Verdict::Pending("checks still run".into()));
    world.pass();
    assert_eq!(*world.host.target.borrow(), "main");
    run(&world.origin, &["branch", "next", "main"]);
    run(&world.origin, &["symbolic-ref", "HEAD", "refs/heads/next"]);
    world.pass();
    assert_eq!(*world.host.target.borrow(), "next");
}

#[test]
fn an_undo_that_stops_halfway_never_counts_as_landed() {
    let mut world = World::new("halfway");
    world.built("x", "x", "work");
    *world.host.meanwhile.borrow_mut() = Some("y");
    world.host.undo_fails.set(true);
    assert_eq!(world.try_pass().unwrap_err(), "the host is gone");
    assert_eq!(world.job("x").state, State::Ready);
    world.board.claim("x", 2_000, 600).unwrap();
    world.board.built("x", "x").unwrap();
    world.host.verdicts.borrow_mut().insert("x".into(), Verdict::Merged);
    let report = world.pass();
    assert_eq!((report.landed.len(), ids(&report.sent_back)), (0, vec!["x"]), "{report:?}");
}

#[test]
fn waiting_and_refused_pull_requests_hold_back_nobody_else() {
    let mut world = World::new("verdicts");
    for id in ["a", "b", "c"] { world.built(id, id, "work"); }
    world.host.verdicts.borrow_mut().extend([
        ("a".to_string(), Verdict::Pending("checks still run".into())), ("b".to_string(), Verdict::Rejected("a review comment".into())),
    ]);
    let report = world.pass();
    assert_eq!((report.landed.as_slice(), ids(&report.waiting), ids(&report.sent_back)), (["c".to_string()].as_slice(), vec!["a"], vec!["b"]), "{report:?}");
    assert_eq!(world.job("a").state, State::Built);
    assert_eq!(world.job("b").note, "a review comment");
    assert_eq!(world.host.merges.get(), 1);
}

impl World {
    /// A job built on top of the work of another job that has not landed yet.
    fn built_on(&mut self, id: &str, parent: &str, file: &str, text: &str) {
        self.board.add(job(id, &[id])).unwrap();
        self.board.claim(id, 1_000, 600).unwrap().unwrap();
        run(Path::new(&self.job(id).worktree), &["merge", "-q", &format!("job/{parent}")]);
        self.finish(id, file, text);
    }

    fn only(&self, ids: &[&str], verdict: Verdict) {
        self.host.verdicts.borrow_mut().extend(ids.iter().map(|id| (id.to_string(), verdict.clone())));
    }

    /// A job `a` that changed the same line twice, and a job `b` on top of it that changes it a third time.
    fn stacked(name: &str) -> Self {
        let mut world = World::new(name);
        world.built("a", "lines.txt", "1\none\n3\n");
        let a = PathBuf::from(world.job("a").worktree);
        fs::write(a.join("lines.txt"), "1\ntwo\n3\n").unwrap();
        world.main.commit(&a);
        world.built_on("b", "a", "lines.txt", "1\nthree\n3\n");
        world.only(&["b"], Verdict::Pending("checks run".into()));
        assert_eq!(world.pass().landed, ["a"]);
        world
    }

    fn head(&self, id: &str) -> String { run(Path::new(&self.job(id).worktree), &["rev-parse", "HEAD"]) }

    fn has_trunk(&self, id: &str) -> bool {
        run(&self.main.0, &["fetch", "-q", "origin"]);
        git(Path::new(&self.job(id).worktree), &["merge-base", "--is-ancestor", "origin/main", "HEAD"]).code == 0
    }
}

#[test]
fn a_job_built_on_a_landed_job_merges_the_trunk_without_false_conflicts() {
    let mut world = World::stacked("stacked");
    world.only(&["b"], Verdict::Conflicts);
    let report = world.pass();
    assert_eq!((ids(&report.waiting), ids(&report.sent_back)), (vec!["b"], Vec::<&str>::new()), "{report:?}");
    let worktree = PathBuf::from(world.job("b").worktree);
    assert_eq!(fs::read_to_string(worktree.join("lines.txt")).unwrap(), "1\nthree\n3\n", "its own work is kept");
    assert!(world.has_trunk("b"));
    world.host.verdicts.borrow_mut().clear();
    assert_eq!(world.pass().landed, ["b"]);
}

#[test]
fn a_real_conflict_on_top_of_a_landed_job_goes_back_with_the_file_and_leaves_the_worktree_alone() {
    let mut world = World::stacked("stacked-clash");
    world.host.latest();
    fs::write(world.host.clone.0.join("lines.txt"), "1\ntheirs\n3\n").unwrap();
    run(&world.host.clone.0, &["add", "-A"]);
    world.host.push("someone else's change");
    let before = world.head("b");
    world.only(&["b"], Verdict::Conflicts);
    let report = world.pass();
    assert_eq!((ids(&report.waiting), ids(&report.sent_back)), (Vec::<&str>::new(), vec!["b"]), "{report:?}");
    assert!(world.job("b").note.contains("in lines.txt"), "{}", world.job("b").note);
    let worktree = PathBuf::from(world.job("b").worktree);
    assert_eq!(world.head("b"), before);
    assert_eq!(fs::read_to_string(worktree.join("lines.txt")).unwrap(), "1\nthree\n3\n");
    assert_eq!(run(&worktree, &["status", "--porcelain"]), "");
}

#[test]
fn a_chain_of_two_landed_jobs_is_merged_around() {
    let mut world = World::new("chain");
    world.built("a", "lines.txt", "1\none\n3\n");
    let a = PathBuf::from(world.job("a").worktree);
    fs::write(a.join("lines.txt"), "1\ntwo\n3\n").unwrap();
    world.main.commit(&a);
    world.built_on("b", "a", "b", "work");
    world.built_on("c", "b", "lines.txt", "1\nthree\n3\n");
    world.only(&["b", "c"], Verdict::Pending("checks run".into()));
    assert_eq!(world.pass().landed, ["a"]);
    world.host.verdicts.borrow_mut().remove("b");
    assert_eq!(world.pass().landed, ["b"]);
    world.only(&["c"], Verdict::Conflicts);
    let report = world.pass();
    assert_eq!((ids(&report.waiting), ids(&report.sent_back)), (vec!["c"], Vec::<&str>::new()), "{report:?}");
    assert!(world.has_trunk("c"));
    let worktree = PathBuf::from(world.job("c").worktree);
    assert_eq!(fs::read_to_string(worktree.join("lines.txt")).unwrap(), "1\nthree\n3\n");
    assert!(worktree.join("b").is_file());
}

#[test]
fn a_board_from_before_the_landed_heads_were_kept_still_loads() {
    let mut world = World::new("old-board");
    world.built("a", "a", "work");
    let mut value = serde_json::to_value(world.job("a")).unwrap();
    let fields = value.as_object_mut().unwrap();
    fields.remove("head");
    fields.remove("trunk_commit");
    let old: Job = serde_json::from_value(value).unwrap();
    assert_eq!((old.head.as_str(), old.trunk_commit.as_str()), ("", ""));
}
