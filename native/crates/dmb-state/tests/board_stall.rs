mod board_repo;

use std::fs;
use std::path::Path;

use board_repo::{job, Repo};
use dmb_core::time::now_unix_secs;
use dmb_state::board::Board;

#[test]
fn a_silent_worker_loses_its_job_and_the_next_one_continues_in_the_same_worktree() {
    let repo = Repo::new("stall");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &["a.rs"])).unwrap();
    let start = now_unix_secs();
    let first = board.claim("one", start, 600).unwrap().unwrap();
    fs::write(Path::new(&first.worktree).join("a.rs"), "half done").unwrap();

    assert_eq!(board.claim("two", start + 500, 600).unwrap(), None);
    let taken = board.claim("two", start + 5_000, 600).unwrap().unwrap();
    assert_eq!((taken.id.as_str(), &taken.worktree), ("a", &first.worktree));
    assert_eq!(fs::read_to_string(Path::new(&taken.worktree).join("a.rs")).unwrap(), "half done");

    let refused = board.beat("a", "one", start + 5_001).unwrap_err();
    assert!(refused.contains("belongs to two"), "{refused}");
    assert!(board.built("a", "one").is_err());
}

#[test]
fn a_beat_or_a_changed_file_keeps_the_job() {
    let repo = Repo::new("beat");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &[])).unwrap();
    let now = now_unix_secs();
    let claimed = board.claim("one", now - 5_000, 600).unwrap().unwrap();
    board.beat("a", "one", now - 100).unwrap();
    assert_eq!(board.claim("two", now, 600).unwrap(), None, "a recent beat counts as progress");

    fs::write(Path::new(&claimed.worktree).join("new.rs"), "x").unwrap();
    assert_eq!(board.claim("two", now + 550, 600).unwrap(), None, "a recent file change counts as progress");
    assert_eq!(board.claim("two", now + 5_000, 600).unwrap().unwrap().id, "a");
}

#[test]
fn a_worker_that_restarts_gets_its_own_job_back() {
    let repo = Repo::new("restart");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &["a.rs"])).unwrap();
    board.add(job("b", &["b.rs"])).unwrap();
    let first = board.claim("one", 1_000, 600).unwrap().unwrap();
    assert_eq!(board.claim("one", 1_001, 600).unwrap().unwrap().id, first.id);
}
