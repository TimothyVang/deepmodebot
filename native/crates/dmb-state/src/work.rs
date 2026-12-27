//! Lets AI workers do the jobs of the work board. Each worker takes a job, does it in the job's own
//! worktree and hands it to the merge queue. What fails goes back, and is set aside after a few tries.

pub(crate) mod agent;
pub mod cli;

use std::path::Path;

use dmb_core::git::git_stdout;
use dmb_core::time::now_unix_secs;

use crate::board::plan::{settled, Job, State};
use crate::board::{Board, STALL_AFTER_SECS};

pub use cli::run_cli;

/// How often the merge queue may send a job back before it is set aside.
pub const MAX_RETURNS: u32 = 25;

#[derive(Clone, Debug)]
pub enum Failure {
    /// The agent worked and did not finish.
    NotDone(String),
    /// The agent itself did not work, for example because a usage limit was reached. That says
    /// nothing about the job.
    NoAgent(String),
}

/// Does one job in its worktree.
pub type Agent<'a> = &'a dyn Fn(&Job, &str) -> Result<(), Failure>;

#[derive(Debug, PartialEq, Eq)]
pub enum Step {
    Built(String),
    GaveBack(String, String),
    SetAside(String, String),
    NoAgent(String, String),
    /// Nothing is free now, but other jobs still run or wait to land.
    Idle,
    /// Nothing is left that a worker could ever take.
    Finished,
}

/// What a worker is told. It has to be enough for someone who knows nothing else.
pub fn brief(job: &Job) -> String {
    let mut text = format!("You are one of several workers. Do this one job completely and on your own. Nobody can answer questions.\n\nJob {}: {}\n", job.id, job.title);
    if !job.details.is_empty() { text += &format!("\n{}\n", job.details); }
    if !job.files.is_empty() { text += &format!("\nFiles it is expected to change: {}\n", job.files.join(", ")); }
    if !job.note.is_empty() { text += &format!("\nAn earlier try did not land. The reason:\n{}\n", job.note); }
    text + &format!("
Rules:
- Work only in {worktree}, on the branch that is checked out there. Read its AGENTS.md or CLAUDE.md first, if there is one, and follow it.
- Look at the work that is already committed on this branch before you start. If files in it are changed but not committed, an earlier worker left them: go on from there.
- Prove the result with the project's own tests for what you changed. Start builds and test suites with: dmb load run --who {id} -- COMMAND
- Never weaken a test, a threshold or a check to make it pass.
- Commit everything on this branch. Do not push, open a pull request or merge. The merge queue does that.
- If the reason above is a conflict, fetch and merge the named branch, and keep what both sides wanted.
- If the reason above is review comments, fix each one in the code, or answer it on the pull request with the reason why it is wrong. Then resolve its thread.
- If the job cannot be done, commit nothing and give the reason in your last line.
", worktree = job.worktree, id = job.id)
}

/// Whether the branch holds work that the trunk does not have.
fn has_work(board: &Board, job: &Job) -> bool {
    let Some(trunk) = board.trunk() else { return false };
    git_stdout(Path::new(&job.worktree), &["rev-list", "--count", &format!("{trunk}..HEAD")]).is_some_and(|count| count.trim() != "0")
}

/// Takes one job and brings it to an end. `tries` is how often a worker may end without a result before the job is set aside. A job that comes back from the merge queue is no failed try.
pub fn step(board: &mut Board, owner: &str, agent: Agent<'_>, tries: u32) -> Result<Step, String> {
    let Some(job) = board.claim(owner, now_unix_secs(), STALL_AFTER_SECS)? else {
        return Ok(if settled(&board.jobs()?) { Step::Finished } else { Step::Idle });
    };
    // A job that keeps coming back from the merge queue is progress, but not for ever.
    if job.returned >= MAX_RETURNS {
        let note = format!("came back {} times, last because: {}", job.returned, job.note);
        board.park(&job.id, &note)?;
        return Ok(Step::SetAside(job.id, note));
    }
    let done = agent(&job, &brief(&job)).and_then(|()| {
        if !has_work(board, &job) { return Err(Failure::NotDone("the worker ended without a commit".into())); }
        board.built(&job.id, owner).map_err(Failure::NotDone)
    });
    let (why, counts) = match done {
        Ok(()) => return Ok(Step::Built(job.id)),
        Err(Failure::NotDone(why)) => (why, true),
        Err(Failure::NoAgent(why)) => (why, false),
    };
    // Someone else may have taken the job over or set it aside in the meantime.
    if !board.jobs()?.iter().any(|now| now.id == job.id && now.state == State::Working && now.owner == owner) {
        return Ok(Step::GaveBack(job.id, why));
    }
    if !counts {
        board.release(&job.id, owner)?;
        return Ok(Step::NoAgent(job.id, why));
    }
    Ok(match board.give_back(&job.id, owner, &why, tries)? {
        Some(parked) => Step::SetAside(job.id, parked),
        None => Step::GaveBack(job.id, why),
    })
}
