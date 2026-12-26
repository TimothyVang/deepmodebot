mod board_repo;

use std::collections::BTreeSet;
use std::fs;
use std::path::Path;
use std::sync::Barrier;
use std::thread;

use board_repo::{job, Repo};
use dmb_core::crypto::random_hex;
use dmb_core::git::git;
use dmb_state::board::plan::{shared_files, Job};
use dmb_state::board::Board;

#[test]
fn workers_claiming_at_once_get_different_jobs_that_do_not_clash() {
    let repo = Repo::new("claims");
    let mut board = Board::open(&repo.0).unwrap();
    for n in 0..4 {
        board.add(job(&format!("free{n}"), &[&format!("src/free{n}.rs")])).unwrap();
        board.add(job(&format!("same{n}"), &["src/shared.rs"])).unwrap();
    }
    let gate = Barrier::new(8);
    let claimed: Vec<Job> = thread::scope(|scope| {
        let workers: Vec<_> = (0..8).map(|n| {
            let (gate, root) = (&gate, &repo.0);
            scope.spawn(move || {
                let mut board = Board::open(root).unwrap();
                gate.wait();
                board.claim(&format!("worker{n}"), 1_000, 600).unwrap()
            })
        }).collect();
        workers.into_iter().filter_map(|worker| worker.join().unwrap()).collect()
    });
    let ids: BTreeSet<&str> = claimed.iter().map(|job| job.id.as_str()).collect();
    assert_eq!((claimed.len(), ids.len()), (5, 5), "four free jobs and one of the four that clash: {ids:?}");
    for (index, a) in claimed.iter().enumerate() {
        for b in &claimed[index + 1..] {
            assert!(shared_files(a, b).is_empty(), "{} and {} clash", a.id, b.id);
            assert_ne!(a.worktree, b.worktree);
        }
        assert!(Path::new(&a.worktree).join("seed.txt").is_file());
    }
}

#[test]
fn files_git_saw_change_hold_back_a_job_that_never_declared_them() {
    let repo = Repo::new("observed");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &["src/a.rs"])).unwrap();
    let first = board.claim("one", 1_000, 600).unwrap().unwrap();
    fs::write(Path::new(&first.worktree).join("seed.txt"), "changed").unwrap();
    board.add(job("b", &["seed.txt"])).unwrap();
    assert_eq!(board.claim("two", 1_000, 600).unwrap(), None);

    assert!(board.built("a", "one").unwrap_err().contains("uncommitted"));
    repo.commit(Path::new(&first.worktree));
    board.built("a", "one").unwrap();
    assert_eq!(board.claim("two", 1_000, 600).unwrap(), None, "a finished job keeps its files until it lands");
    board.landed("a").unwrap();
    assert_eq!(board.claim("two", 1_000, 600).unwrap().unwrap().id, "b");
}

#[test]
fn committed_uncommitted_and_oddly_named_files_are_all_seen() {
    let repo = Repo::new("names");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &[])).unwrap();
    let worktree = board.claim("one", 1_000, 600).unwrap().unwrap().worktree;
    let worktree = Path::new(&worktree);
    fs::write(worktree.join("committed.rs"), "x").unwrap();
    repo.commit(worktree);
    fs::write(worktree.join("seed.txt"), "changed").unwrap();
    fs::write(worktree.join("caf\u{e9} menu.rs"), "x").unwrap();
    board.refresh().unwrap();
    assert_eq!(board.jobs().unwrap()[0].touched, ["caf\u{e9} menu.rs", "committed.rs", "seed.txt"]);
}

#[test]
fn jobs_start_from_trunk_when_the_main_checkout_is_on_another_branch() {
    let repo = Repo::new("trunk");
    assert_eq!(git(&repo.0, &["checkout", "-qb", "someone-elses-work"]).code, 0);
    fs::write(repo.0.join("unfinished.rs"), "x").unwrap();
    repo.commit(&repo.0);
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &[])).unwrap();
    let worktree = board.claim("one", 1_000, 600).unwrap().unwrap().worktree;
    assert!(!Path::new(&worktree).join("unfinished.rs").exists());
    board.refresh().unwrap();
    assert!(board.jobs().unwrap()[0].touched.is_empty());
}

#[test]
fn jobs_start_from_the_newer_of_local_and_remote_trunk() {
    let remote = Repo::new("remote");
    let clone = Repo(std::env::temp_dir().join(format!("dmb-board-clone-{}", random_hex(6))));
    assert_eq!(git(&remote.0, &["clone", "-q", ".", &clone.0.to_string_lossy()]).code, 0);
    let mut board = Board::open(&clone.0).unwrap();
    for id in ["behind", "ahead"] { board.add(job(id, &[id])).unwrap(); }

    fs::write(remote.0.join("landed.rs"), "x").unwrap();
    remote.commit(&remote.0);
    assert_eq!(git(&clone.0, &["fetch", "-q"]).code, 0);
    let first = board.claim("one", 1_000, 600).unwrap().unwrap().worktree;
    assert!(Path::new(&first).join("landed.rs").is_file(), "the remote trunk is newer");

    assert_eq!(git(&clone.0, &["merge", "-q", "--ff-only", "origin/main"]).code, 0);
    fs::write(clone.0.join("local.rs"), "x").unwrap();
    clone.commit(&clone.0);
    let second = board.claim("two", 1_000, 600).unwrap().unwrap().worktree;
    assert!(Path::new(&second).join("local.rs").is_file(), "the local trunk is newer");
}

#[test]
fn a_worktree_that_was_already_started_for_the_job_is_kept() {
    let repo = Repo::new("started");
    let started = repo.0.join(".worktrees").join("a");
    assert_eq!(git(&repo.0, &["worktree", "add", "-q", "-b", "job/a", &started.to_string_lossy()]).code, 0);
    fs::write(started.join("begun.rs"), "x").unwrap();
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &[])).unwrap();
    let worktree = board.claim("one", 1_000, 600).unwrap().unwrap().worktree;
    assert!(Path::new(&worktree).join("begun.rs").is_file());
}

#[test]
fn every_worktree_of_the_repository_sees_the_same_board() {
    let repo = Repo::new("shared");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &[])).unwrap();
    let claimed = board.claim("one", 1_000, 600).unwrap().unwrap();
    let from_worktree = Board::open(Path::new(&claimed.worktree)).unwrap();
    assert_eq!(from_worktree.jobs().unwrap(), board.jobs().unwrap());
}

#[test]
fn work_sent_back_is_taken_first_and_keeps_its_worktree_and_reason() {
    let repo = Repo::new("back");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &[])).unwrap();
    let first = board.claim("one", 1_000, 600).unwrap().unwrap();
    board.built("a", "one").unwrap();
    board.add(Job { minutes: 500, ..job("big", &[]) }).unwrap();
    board.send_back("a", "the menu test fails").unwrap();
    let again = board.claim("two", 1_000, 600).unwrap().unwrap();
    assert_eq!((again.id.as_str(), again.note.as_str(), &again.worktree), ("a", "the menu test fails", &first.worktree));
}
