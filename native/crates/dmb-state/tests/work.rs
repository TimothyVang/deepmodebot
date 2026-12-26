//! Workers on a real work board. Only the agent is simulated.

mod board_repo;

use std::cell::RefCell;
use std::fs;
use std::path::Path;

use board_repo::{job, Repo};
use dmb_state::board::plan::{Job, State};
use dmb_state::board::Board;
use dmb_state::work::{step, Failure, Step};

fn find(board: &Board, id: &str) -> Job { board.jobs().unwrap().into_iter().find(|job| job.id == id).unwrap() }

fn commit_in(repo: &Repo, job: &Job) {
    fs::write(Path::new(&job.worktree).join(&job.id), "work").unwrap();
    repo.commit(Path::new(&job.worktree));
}

#[test]
fn a_worker_is_told_everything_and_hands_over_what_it_committed() {
    let repo = Repo::new("work-done");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(Job { title: "Add a door".into(), details: "It opens to the north.".into(), ..job("door", &["door.txt"]) }).unwrap();
    let told = RefCell::new(String::new());
    let done = step(&mut board, "w", &|job, brief| { *told.borrow_mut() = brief.into(); commit_in(&repo, job); Ok(()) }, 3).unwrap();
    assert_eq!(done, Step::Built("door".into()));
    let worktree = find(&board, "door").worktree;
    for part in ["Add a door", "It opens to the north.", "door.txt", &worktree] { assert!(told.borrow().contains(part), "{part}: {}", told.borrow()); }
    assert!(!told.borrow().contains("earlier try"));

    board.send_back("door", "the handle is missing").unwrap();
    step(&mut board, "w", &|_, brief| { *told.borrow_mut() = brief.into(); Ok(()) }, 3).unwrap();
    assert!(told.borrow().contains("the handle is missing"));
    assert_eq!(find(&board, "door").state, State::Built, "answering a comment needs no new commit");
}

#[test]
fn a_job_that_keeps_failing_is_set_aside_and_holds_up_nobody_else() {
    let repo = Repo::new("work-fails");
    let mut board = Board::open(&repo.0).unwrap();
    for (id, needs) in [("bad", ""), ("after-bad", "bad"), ("later", "after-bad"), ("good", "")] {
        board.add(Job { needs: needs.split_terminator(',').map(String::from).collect(), ..job(id, &[id]) }).unwrap();
    }
    let agent = |job: &Job, _: &str| {
        if job.id == "bad" { return Err(Failure::NotDone("the wall is too hard".into())); }
        commit_in(&repo, job);
        Ok(())
    };
    let mut seen = Vec::new();
    for _ in 0..5 { seen.push(step(&mut board, "w", &agent, 3).unwrap()); }
    let bad = find(&board, "bad");
    assert_eq!(bad.state, State::Parked, "{seen:?}");
    assert!(bad.note.contains("failed 3 times") && bad.note.contains("too hard"), "{}", bad.note);
    assert_eq!(find(&board, "good").state, State::Built, "{seen:?}");
    assert_eq!(seen[4], Step::Idle, "good still has to land");
    board.landed("good").unwrap();
    assert_eq!(step(&mut board, "w", &agent, 3).unwrap(), Step::Finished, "the rest waits for the job that is set aside");
    board.unpark("bad").unwrap();
    assert!(matches!(step(&mut board, "w", &agent, 3).unwrap(), Step::GaveBack(..)), "a job that is brought back gets all its tries again");
}

#[test]
fn a_job_that_landing_keeps_sending_back_is_set_aside_after_its_tries() {
    let repo = Repo::new("work-sent-back");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("door", &["door"])).unwrap();
    let agent = |job: &Job, _: &str| { if !Path::new(&job.worktree).join(&job.id).exists() { commit_in(&repo, job); } Ok(()) };
    assert_eq!(step(&mut board, "w", &agent, 2).unwrap(), Step::Built("door".into()));
    board.send_back("door", "conflict").unwrap();
    assert_eq!(step(&mut board, "w", &agent, 2).unwrap(), Step::Built("door".into()));
    board.send_back("door", "conflict again").unwrap();
    let done = step(&mut board, "w", &agent, 2).unwrap();
    assert!(matches!(&done, Step::SetAside(id, why) if id == "door" && why.contains("failed 2 times") && why.contains("conflict again")), "{done:?}");
    assert_eq!(find(&board, "door").state, State::Parked);
}

#[test]
fn an_agent_that_cannot_work_never_costs_a_job_a_try() {
    let repo = Repo::new("work-limit");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &["a"])).unwrap();
    for _ in 0..5 {
        let done = step(&mut board, "w", &|_, _| Err(Failure::NoAgent("usage limit".into())), 2).unwrap();
        assert_eq!(done, Step::NoAgent("a".into(), "usage limit".into()));
    }
    let left = find(&board, "a");
    assert_eq!((left.state, left.failed, left.note.as_str()), (State::Ready, 0, ""));
}

#[test]
fn work_that_was_taken_over_is_left_to_its_new_owner() {
    let repo = Repo::new("work-taken");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &["a"])).unwrap();
    let done = step(&mut board, "w", &|job, _| {
        let mut other = Board::open(&repo.0).unwrap();
        other.release(&job.id, "w").unwrap();
        assert_eq!(other.claim("someone", 1, 600).unwrap().unwrap().id, "a");
        Err(Failure::NotDone("late".into()))
    }, 1).unwrap();
    assert_eq!(done, Step::GaveBack("a".into(), "late".into()));
    let left = find(&board, "a");
    assert_eq!((left.state, left.owner.as_str()), (State::Working, "someone"));
}
