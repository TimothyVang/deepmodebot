//! Workers on a real work board. Only the agent is simulated.

mod board_repo;

use std::cell::RefCell;
use std::fs;
use std::path::Path;

use board_repo::{job, Repo};
use dmb_state::board::plan::{Job, State};
use dmb_state::board::Board;
use dmb_state::work::{step, Failure, Step, MAX_RETURNS};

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
fn a_job_that_comes_back_from_the_merge_queue_is_progress_and_no_failed_try() {
    let repo = Repo::new("work-sent-back");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("door", &["door"])).unwrap();
    let agent = |job: &Job, _: &str| { if !Path::new(&job.worktree).join(&job.id).exists() { commit_in(&repo, job); } Ok(()) };
    assert_eq!(step(&mut board, "w", &agent, 2).unwrap(), Step::Built("door".into()));
    for round in 1..=5 {
        board.send_back("door", &format!("conflict {round}")).unwrap();
        assert_eq!(step(&mut board, "w", &agent, 2).unwrap(), Step::Built("door".into()), "round {round}");
    }
    let door = find(&board, "door");
    assert_eq!((door.state, door.failed, door.returned), (State::Built, 0, 5));
}

#[test]
fn only_a_worker_without_a_result_counts_towards_the_tries_even_after_returns() {
    let repo = Repo::new("work-returned-then-failing");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("door", &["door"])).unwrap();
    let good = |job: &Job, _: &str| { commit_in(&repo, job); Ok(()) };
    assert_eq!(step(&mut board, "w", &good, 2).unwrap(), Step::Built("door".into()));
    for _ in 0..3 { board.send_back("door", "conflict").unwrap(); step(&mut board, "w", &|_, _| Ok(()), 2).unwrap(); }
    board.send_back("door", "review").unwrap();
    let bad = |_: &Job, _: &str| Err(Failure::NotDone("no result".into()));
    assert!(matches!(step(&mut board, "w", &bad, 2).unwrap(), Step::GaveBack(..)));
    let done = step(&mut board, "w", &bad, 2).unwrap();
    assert!(matches!(&done, Step::SetAside(id, why) if id == "door" && why.contains("failed 2 times") && why.contains("no result")), "{done:?}");
}

#[test]
fn a_job_that_came_back_25_times_is_set_aside_and_gets_a_new_start_when_brought_back() {
    let repo = Repo::new("work-back-and-forth");
    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("door", &["door"])).unwrap();
    let agent = |job: &Job, _: &str| { if !Path::new(&job.worktree).join(&job.id).exists() { commit_in(&repo, job); } Ok(()) };
    assert_eq!(step(&mut board, "w", &agent, 2).unwrap(), Step::Built("door".into()));
    for round in 1..MAX_RETURNS {
        board.send_back("door", "conflict").unwrap();
        assert_eq!(step(&mut board, "w", &agent, 2).unwrap(), Step::Built("door".into()), "round {round}");
    }
    board.send_back("door", "one more conflict").unwrap();
    let done = step(&mut board, "w", &agent, 2).unwrap();
    assert!(matches!(&done, Step::SetAside(id, why) if id == "door" && why.contains("came back 25 times") && why.contains("one more conflict")), "{done:?}");
    assert_eq!(find(&board, "door").state, State::Parked);
    board.unpark("door").unwrap();
    assert_eq!(find(&board, "door").returned, 0);
}

#[test]
fn boards_written_before_the_returned_count_still_load() {
    let mut value = serde_json::to_value(job("old", &["old"])).unwrap();
    value.as_object_mut().unwrap().remove("returned");
    let old: Job = serde_json::from_value(value).unwrap();
    assert_eq!(old.returned, 0);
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
