//! The merge queue: tests finished jobs of the board together, merges the good ones, sends the rest
//! back with the reason, and undoes a merge that broke the trunk. No step waits for a person.

mod cli;
mod github;
mod review;

use std::cell::OnceCell;
use std::fs::{File, OpenOptions, TryLockError};
use std::path::{Path, PathBuf};

use dmb_core::git::{git, git_stdout};
use dmb_core::paths::ensure_scratch_dir;

use crate::board::plan::{Job, State};
use crate::board::{fetched_trunk, Board, Trunk};
use crate::warm::warm;
pub use cli::run_cli;
pub use review::Decision;

/// A pull request as the host reports it for exactly this commit.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Pull {
    pub number: u64,
    pub head: String,
    pub verdict: Verdict,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Verdict {
    Ready,
    /// Checks or reviews are still running.
    Pending(String),
    /// The worker has to change something first.
    Rejected(String),
    /// Cannot be merged into the trunk as it is.
    Conflicts,
    /// Merged already, as when the queue stopped before it could tell the board.
    Merged,
}

/// Where pull requests live. GitHub in use, a local repository in the tests.
pub trait Host {
    /// The open pull request of `branch` at `head`, opened if there is none.
    fn pull(&self, job: &Job, branch: &str, head: &str, trunk: &str) -> Result<Pull, String>;
    /// Merges exactly this commit and returns the commit that put it on the trunk.
    fn merge(&self, pull: &Pull, trunk: &str) -> Result<String, String>;
    /// Leaves a comment for whoever reads the pull request later.
    fn comment(&self, pull: &Pull, text: &str) -> Result<(), String>;
    /// Merges `branch`, which undoes a merge, without waiting for checks.
    fn undo(&self, branch: &str, title: &str, why: &str, trunk: &str) -> Result<(), String>;
}

/// Runs the project's checks in a folder. The error says what failed.
pub type Check<'a> = &'a dyn Fn(&Path) -> Result<(), String>;

/// Reviews the head of a job against the trunk. An error means that nobody can review it now.
pub type Review<'a> = &'a dyn Fn(&Job, &str, &str) -> Result<Decision, String>;

#[derive(Debug, Default, PartialEq, Eq, serde::Serialize)]
pub struct Report {
    pub landed: Vec<String>,
    pub sent_back: Vec<(String, String)>,
    pub waiting: Vec<(String, String)>,
    pub undone: Vec<String>,
    /// Set when the trunk fails its own checks, so that no job is to blame.
    pub trunk_broken: Option<String>,
}

#[derive(Clone)]
struct Candidate {
    job: Job,
    branch: String,
    pull: Pull,
}

struct QueueLock(File);

impl QueueLock {
    fn acquire(root: &Path) -> Result<Self, String> {
        let path = ensure_scratch_dir(root).map_err(|e| e.to_string())?.join("landing.lock");
        let file = OpenOptions::new().create(true).truncate(false).write(true).open(&path).map_err(|e| e.to_string())?;
        match file.try_lock() {
            Ok(()) => Ok(Self(file)),
            Err(TryLockError::WouldBlock) => Err("another merge queue already runs for this repository".into()),
            Err(TryLockError::Error(error)) => Err(format!("cannot lock {}: {error}", path.display())),
        }
    }
}

impl Drop for QueueLock {
    fn drop(&mut self) {
        // A concurrent fork can keep the open file description alive until exec.
        let _ = self.0.unlock();
    }
}

pub struct Queue<'a> {
    root: PathBuf,
    board: &'a mut Board,
    host: &'a dyn Host,
    check: Check<'a>,
    /// What is left to check when the host has already tested exactly the result of a merge.
    rest: Option<Check<'a>>,
    review: Option<Review<'a>>,
    _only: QueueLock,
}

fn stdout(root: &Path, args: &[&str]) -> Result<String, String> {
    let result = git(root, args);
    if result.code == 0 { Ok(result.stdout.trim().to_string()) } else { Err(format!("git {}: {}", args.join(" "), result.stderr.trim())) }
}

fn tree(root: &Path, commit: &str) -> Result<String, String> { stdout(root, &["rev-parse", &format!("{commit}^{{tree}}")]) }

/// The parent of the squash commit when `head` merged into that parent gives exactly the tree of the squash commit.
fn squashed_from(dir: &Path, squash: &str, head: &str) -> Option<String> {
    let parents = stdout(dir, &["rev-list", "--parents", "-n1", squash]).ok()?;
    let ids: Vec<&str> = parents.split(' ').collect();
    let [_, parent] = ids[..] else { return None };
    let merged = git(dir, &["merge-tree", "--write-tree", parent, head]);
    let same = merged.code == 0 && merged.stdout.lines().next() == Some(tree(dir, squash).ok()?.as_str());
    same.then(|| parent.to_string())
}

/// Merges a commit into the checked out branch of `dir`. A conflict is taken back and the error names its files.
fn merge_in(dir: &Path, commit: &str, strategy: &[&str]) -> Result<(), String> {
    let merged = git(dir, &[&["-c", "user.name=dmb", "-c", "user.email=dmb@localhost", "merge", "--no-edit", "-q"], strategy, &[commit]].concat());
    if merged.code == 0 { return Ok(()); }
    let files = git_stdout(dir, &["diff", "--name-only", "--diff-filter=U"]).unwrap_or_default().trim().replace('\n', ", ");
    git(dir, &["merge", "--abort"]);
    Err(files)
}

/// Merges the parent of each squash commit and then the squash commit itself, which adds nothing, and then the trunk.
/// A conflict puts the branch back where it was and names its files.
fn merge_around(dir: &Path, around: &[(String, String)], trunk: &str) -> Result<Result<(), String>, String> {
    let before = stdout(dir, &["rev-parse", "HEAD"])?;
    let mut steps = around.iter().flat_map(|(squash, parent)| [(parent.as_str(), false), (squash.as_str(), true)]).chain([(trunk, false)]);
    let failed = steps.find_map(|(commit, ours)| merge_in(dir, commit, if ours { &["-s", "ours"] } else { &[] }).err());
    let Some(files) = failed else { return Ok(Ok(())) };
    stdout(dir, &["reset", "--hard", "-q", &before])?;
    Ok(Err(files))
}

/// The last part of a check's output, enough to act on without flooding the board.
fn shortened(output: &str) -> String {
    const LONGEST: usize = 4000;
    let output = output.trim();
    let start = output.char_indices().rev().nth(LONGEST).map_or(0, |(at, _)| at);
    output[start..].to_string()
}

/// One tested state of the trunk plus some jobs, in a worktree of its own.
struct Trial<'q> {
    dir: PathBuf,
    base: String,
    check: Check<'q>,
    trunk_result: OnceCell<Result<(), String>>,
}

impl Trial<'_> {
    fn reset(&self, commit: &str) -> Result<(), String> {
        let _ = git(&self.dir, &["merge", "--abort"]);
        stdout(&self.dir, &["reset", "--hard", "-q", commit])?;
        stdout(&self.dir, &["clean", "-fdq"]).map(|_| ())
    }

    /// Puts the jobs on top of the base in order. The error names the job that does not fit.
    fn combine<'c>(&self, jobs: &'c [Candidate]) -> Result<Result<(), (&'c Candidate, String)>, String> {
        self.reset(&self.base)?;
        for one in jobs {
            let result = git(&self.dir, &["-c", "user.name=dmb", "-c", "user.email=dmb@localhost", "merge", "--no-ff", "--no-edit", "-q", &one.pull.head]);
            if result.code != 0 {
                let files = stdout(&self.dir, &["diff", "--name-only", "--diff-filter=U"])?;
                if files.is_empty() { return Err(format!("cannot combine {}: {}", one.job.id, result.stderr.trim())); }
                return Ok(Err((one, files.replace('\n', ", "))));
            }
        }
        Ok(Ok(()))
    }

    fn trunk_passes(&self) -> Result<Result<(), String>, String> {
        if let Some(known) = self.trunk_result.get() { return Ok(known.clone()); }
        self.reset(&self.base)?;
        Ok(self.trunk_result.get_or_init(|| (self.check)(&self.dir)).clone())
    }
}

/// What a batch came to: jobs that pass together, and jobs to send back with the reason.
#[derive(Default)]
struct Outcome {
    good: Vec<Candidate>,
    bad: Vec<(Candidate, String)>,
    trunk_broken: Option<String>,
}

/// Finds the jobs that pass together. A failing batch is halved until the job to blame is alone, so
/// one bad job among n costs about log n more checks and never holds back the others.
fn sort_out(trial: &Trial<'_>, accepted: &[Candidate], jobs: Vec<Candidate>, outcome: &mut Outcome) -> Result<(), String> {
    if jobs.is_empty() || outcome.trunk_broken.is_some() { return Ok(()); }
    let all = [accepted, &jobs].concat();
    if let Err((clash, files)) = trial.combine(&all)? {
        let id = clash.job.id.clone();
        let (out, rest): (Vec<_>, Vec<_>) = jobs.into_iter().partition(|one| one.job.id == id);
        let others = if accepted.is_empty() && rest.is_empty() { "the trunk" } else { "the trunk or a job that lands before it" };
        outcome.bad.extend(out.into_iter().map(|one| (one, format!("changes the same lines as {others}: {files}"))));
        return sort_out(trial, accepted, rest, outcome);
    }
    let Err(failure) = (trial.check)(&trial.dir) else {
        outcome.good = all;
        return Ok(());
    };
    if let [alone] = jobs.as_slice() {
        if accepted.is_empty() {
            if let Err(broken) = trial.trunk_passes()? {
                outcome.trunk_broken = Some(shortened(&broken));
                return Ok(());
            }
        }
        // Once more before blaming the job, because a check can fail by chance.
        trial.combine(&all)?.map_err(|(_, files)| format!("the same jobs no longer combine: {files}"))?;
        if (trial.check)(&trial.dir).is_ok() { outcome.good = all; } else {
            outcome.good = accepted.to_vec();
            outcome.bad.push((alone.clone(), format!("the checks fail with it on top of the trunk and the jobs that land before it:\n{}", shortened(&failure))));
        }
        return Ok(());
    }
    let mut first = jobs;
    let second = first.split_off(first.len() / 2);
    sort_out(trial, accepted, first, outcome)?;
    let accepted = outcome.good.clone();
    sort_out(trial, &accepted, second, outcome)
}

impl<'a> Queue<'a> {
    pub fn open(board: &'a mut Board, host: &'a dyn Host, check: Check<'a>) -> Result<Self, String> {
        let root = board.root().to_path_buf();
        let only = QueueLock::acquire(&root)?;
        Ok(Self { root, board, host, check, rest: None, review: None, _only: only })
    }

    /// Runs only `rest` for a job that is alone and holds the newest trunk, because the checks of its
    /// pull request ran on the same files that the merge gives.
    pub fn trusting_the_host(self, rest: Option<Check<'a>>) -> Self { Self { rest, ..self } }

    /// Merges only what `review` accepts, after everything else has passed.
    pub fn reviewed_by(self, review: Option<Review<'a>>) -> Self { Self { review, ..self } }

    pub fn jobs(&self) -> Result<Vec<Job>, String> { self.board.jobs() }

    /// Takes every finished job as far as it can go now.
    pub fn pass(&mut self) -> Result<Report, String> {
        let mut report = Report::default();
        let mut built = self.board.jobs()?.into_iter().filter(|job| job.state == State::Built).peekable();
        if built.peek().is_none() { return Ok(report); }
        let trunk = fetched_trunk(&self.root)?;
        let mut ready = Vec::new();
        for job in built {
            if let Some(one) = self.candidate(job, &trunk, &mut report)? { ready.push(one); }
        }
        ready.sort_by(|a, b| b.job.passed_over.cmp(&a.job.passed_over).then_with(|| a.job.id.cmp(&b.job.id)));
        if !ready.is_empty() {
            let (good, tested) = self.good_together(&trunk, ready, &mut report)?;
            if !good.is_empty() { self.land(&trunk, good, &tested, &mut report)?; }
        }
        Ok(report)
    }

    fn candidate(&mut self, job: Job, trunk: &Trunk, report: &mut Report) -> Result<Option<Candidate>, String> {
        let branch = format!("job/{}", job.id);
        let head = stdout(&self.root, &["rev-parse", "--verify", &format!("refs/heads/{branch}")])?;
        let pull = match self.host.pull(&job, &branch, &head, &trunk.name) {
            Ok(pull) => self.reviewed(&job, pull, trunk),
            Err(error) => {
                report.waiting.push((job.id, error));
                return Ok(None);
            }
        };
        match pull.verdict {
            Verdict::Ready => return Ok(Some(Candidate { job, branch, pull })),
            Verdict::Pending(what) => report.waiting.push((job.id, what)),
            Verdict::Rejected(why) => self.send_back(&job.id, &why, report)?,
            Verdict::Conflicts => self.merge_trunk_in(&job, trunk, report)?,
            Verdict::Merged => self.catch_up(Candidate { job, branch, pull }, trunk, report)?,
        }
        Ok(None)
    }

    /// Lets the review decide about a pull request that is ready in every other way.
    fn reviewed(&self, job: &Job, pull: Pull, trunk: &Trunk) -> Pull {
        let Some(review) = self.review.filter(|_| pull.verdict == Verdict::Ready) else { return pull };
        let verdict = match review(job, &pull.head, &trunk.commit) {
            Err(what) => Verdict::Pending(what),
            Ok(decision) => {
                if let Some(Err(error)) = decision.news.map(|news| self.host.comment(&pull, &news)) { eprintln!("land: {}: {error}", job.id); }
                decision.result.map_or_else(Verdict::Rejected, |()| Verdict::Ready)
            }
        };
        Pull { verdict, ..pull }
    }

    /// Merges the trunk into the job. Git follows moved files where the host does not, so many conflicts
    /// need no worker. A real one goes back with its files.
    fn merge_trunk_in(&mut self, job: &Job, trunk: &Trunk, report: &mut Report) -> Result<(), String> {
        let dir = Path::new(&job.worktree);
        if git_stdout(dir, &["status", "--porcelain"]).is_none_or(|changes| !changes.trim().is_empty()) {
            return self.send_back(&job.id, &format!("conflicts with {}, and its worktree has uncommitted changes", trunk.name), report);
        }
        let merge = |commit: &str, strategy: &[&str]| merge_in(dir, commit, strategy);
        let Err(files) = merge(&trunk.commit, &[]) else {
            report.waiting.push((job.id.clone(), format!("{} was merged into it, so its checks start again", trunk.name)));
            return Ok(());
        };
        // The squash commits of landed jobs hide that the branch has their work already: merge around them.
        let around = self.squashed_in(dir, trunk)?;
        if !around.is_empty() {
            match merge_around(dir, &around, &trunk.commit)? {
                Ok(()) => {
                    report.waiting.push((job.id.clone(), format!("{} was merged into it, so its checks start again", trunk.name)));
                    return Ok(());
                }
                Err(found) if !found.is_empty() => return self.sent_back_for(job, trunk, &found, report),
                Err(_) => {}
            }
        }
        self.sent_back_for(job, trunk, &files, report)
    }

    fn sent_back_for(&mut self, job: &Job, trunk: &Trunk, files: &str, report: &mut Report) -> Result<(), String> {
        self.send_back(&job.id, &format!("conflicts with {} in {files}; merge {} into the branch and resolve it", trunk.name, trunk.name), report)
    }

    /// The squash commits on the trunk, oldest first with their parents, of landed jobs whose commits the
    /// branch in `dir` contains: a squash commit that holds exactly what its job's head adds to its parent.
    fn squashed_in(&self, dir: &Path, trunk: &Trunk) -> Result<Vec<(String, String)>, String> {
        let is_ancestor = |old: &str, new: &str| git(dir, &["merge-base", "--is-ancestor", old, new]).code == 0;
        let mut found = Vec::new();
        for job in self.board.jobs()?.iter().filter(|job| job.state == State::Landed && !job.head.is_empty() && !job.trunk_commit.is_empty()) {
            let (head, squash) = (job.head.as_str(), job.trunk_commit.as_str());
            if !is_ancestor(head, "HEAD") || is_ancestor(squash, "HEAD") || !is_ancestor(squash, &trunk.commit) { continue; }
            let Some(parent) = squashed_from(dir, squash, head) else { continue };
            let Ok(age) = stdout(dir, &["rev-list", "--count", squash]).and_then(|count| count.parse::<usize>().map_err(|error| error.to_string())) else { continue };
            found.push((age, squash.to_string(), parent));
        }
        found.sort();
        Ok(found.into_iter().map(|(_, squash, parent)| (squash, parent)).collect())
    }

    /// The recent trunk commit that is the squash of `head`, or nothing when none can be found.
    fn became(&self, head: &str, trunk: &Trunk) -> String {
        let listed = stdout(&self.root, &["rev-list", "--parents", "--first-parent", "-n", "200", &trunk.commit]).unwrap_or_default();
        for line in listed.lines() {
            let ids: Vec<&str> = line.split(' ').collect();
            if ids.len() == 2 && squashed_from(&self.root, ids[0], head).is_some() { return ids[0].to_string(); }
        }
        String::new()
    }

    /// Tells the board about a merge it never heard of.
    fn catch_up(&mut self, one: Candidate, trunk: &Trunk, report: &mut Report) -> Result<(), String> {
        if one.job.undone == one.pull.head {
            return self.send_back(&one.job.id, "this commit was merged and undone before; commit a fix first", report);
        }
        // The commit is found again by its content, for the stacked jobs that come later.
        let commit = self.became(&one.pull.head, trunk);
        self.board.landed_as(&one.job.id, &one.pull.head, &commit)?;
        self.clear_away(&one);
        report.landed.push(one.job.id);
        Ok(())
    }

    fn send_back(&mut self, id: &str, why: &str, report: &mut Report) -> Result<(), String> {
        self.board.send_back(id, why)?;
        report.sent_back.push((id.into(), why.into()));
        Ok(())
    }

    /// The tree of a job that needs no full check, if the rest of the checks passes too.
    fn tested_by_host(&self, trial: &Trial<'_>, ready: &[Candidate]) -> Result<Option<String>, String> {
        let (Some(rest), [alone]) = (self.rest, ready) else { return Ok(None) };
        let head = &alone.pull.head;
        if git(&self.root, &["merge-base", "--is-ancestor", &trial.base, head]).code != 0 { return Ok(None); }
        trial.reset(head)?;
        if rest(&trial.dir).is_ok() { tree(&self.root, head).map(Some) } else { Ok(None) }
    }

    /// The jobs that pass together, and the tree that passed.
    fn good_together(&mut self, trunk: &Trunk, ready: Vec<Candidate>, report: &mut Report) -> Result<(Vec<Candidate>, String), String> {
        let trial = self.trial(&trunk.commit)?;
        if let Some(tested) = self.tested_by_host(&trial, &ready)? { return Ok((ready, tested)); }
        let mut outcome = Outcome::default();
        sort_out(&trial, &[], ready, &mut outcome)?;
        for (one, why) in outcome.bad { self.send_back(&one.job.id, &why, report)?; }
        if let Some(broken) = outcome.trunk_broken {
            self.ask_for_repair(trunk, &broken)?;
            report.trunk_broken = Some(broken);
            return Ok((Vec::new(), String::new()));
        }
        trial.combine(&outcome.good)?.map_err(|(one, files)| format!("{} no longer combines: {files}", one.job.id))?;
        let tested = tree(&trial.dir, "HEAD")?;
        Ok((outcome.good, tested))
    }

    fn ask_for_repair(&mut self, trunk: &Trunk, broken: &str) -> Result<(), String> {
        let id = format!("repair-{}", &trunk.commit[..8]);
        if self.board.jobs()?.iter().any(|job| job.id == id) { return Ok(()); }
        self.board.add(Job { id, title: format!("Make the checks pass on {} again", trunk.name), note: broken.into(), fix: true, minutes: 10, ..Job::default() })
    }

    fn trial(&self, base: &str) -> Result<Trial<'a>, String> {
        let dir = self.root.join(".worktrees").join("landing");
        if !dir.is_dir() {
            stdout(&self.root, &["worktree", "add", "-q", "--detach", &dir.to_string_lossy(), base])?;
            if let Err(error) = warm(&dir) { eprintln!("land: the first check starts from nothing: {error}"); }
        }
        Ok(Trial { dir, base: base.into(), check: self.check, trunk_result: OnceCell::new() })
    }

    fn land(&mut self, before: &Trunk, good: Vec<Candidate>, tested: &str, report: &mut Report) -> Result<(), String> {
        let now = fetched_trunk(&self.root)?;
        if (&now.commit, &now.name) != (&before.commit, &before.name) {
            report.waiting.extend(good.into_iter().map(|one| (one.job.id, "the trunk moved while its batch was checked".into())));
            return Ok(());
        }
        let mut merged = Vec::new();
        for one in good {
            match self.host.merge(&one.pull, &before.name) {
                Ok(commit) => merged.push((one, commit)),
                Err(error) => report.waiting.push((one.job.id, error)),
            }
        }
        if merged.is_empty() { return Ok(()); }
        let after = fetched_trunk(&self.root)?;
        // Another tree than the tested one means that someone else merged too, or that a merge was refused.
        if tree(&self.root, &after.commit)? != tested {
            let trial = self.trial(&after.commit)?;
            if let Err(failure) = trial.trunk_passes()? { return self.undo(&after, merged, &failure, report); }
        }
        for (one, commit) in merged {
            self.board.landed_as(&one.job.id, &one.pull.head, &commit)?;
            self.clear_away(&one);
            report.landed.push(one.job.id);
        }
        Ok(())
    }

    /// Takes the merges of this pass off the trunk again, and nobody else's, and sends those jobs back.
    fn undo(&mut self, after: &Trunk, merged: Vec<(Candidate, String)>, failure: &str, report: &mut Report) -> Result<(), String> {
        let trial = self.trial(&after.commit)?;
        trial.reset(&after.commit)?;
        for (_, commit) in merged.iter().rev() {
            let parents = stdout(&trial.dir, &["rev-list", "--parents", "-n1", commit])?.split(' ').count() - 1;
            let mut args = vec!["-c", "user.name=dmb", "-c", "user.email=dmb@localhost", "revert", "--no-edit"];
            if parents > 1 { args.extend(["-m", "1"]); }
            args.push(commit);
            stdout(&trial.dir, &args)?;
        }
        let branch = format!("undo/{}", &after.commit[..12]);
        stdout(&trial.dir, &["branch", "-f", &branch, "HEAD"])?;
        let names: Vec<&str> = merged.iter().map(|(one, _)| one.job.id.as_str()).collect();
        let why = format!("the checks fail on the trunk after merging it:\n{}", shortened(failure));
        // Written down first: a queue that stops halfway must not take these merges for landed jobs.
        for (one, _) in &merged {
            self.board.undone(&one.job.id, &one.pull.head, &why)?;
            report.sent_back.push((one.job.id.clone(), why.clone()));
        }
        self.host.undo(&branch, &format!("Undo {}", names.join(", ")), &why, &after.name)?;
        report.undone.extend(merged.into_iter().map(|(one, _)| one.job.id));
        Ok(())
    }

    /// Removes the worktree and branch of a landed job unless they hold something that did not land.
    fn clear_away(&self, one: &Candidate) {
        let clean = git_stdout(Path::new(&one.job.worktree), &["status", "--porcelain"]).is_some_and(|text| text.trim().is_empty());
        if clean { git(&self.root, &["-c", "core.longpaths=true", "worktree", "remove", &one.job.worktree]); }
        let same = stdout(&self.root, &["rev-parse", &one.branch]).is_ok_and(|head| head == one.pull.head);
        if clean && same { git(&self.root, &["branch", "-D", "-q", &one.branch]); }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_duplicate_handle_does_not_keep_a_finished_queue_in_charge() {
        let root = std::env::temp_dir().join(format!("dmb-queue-{}", dmb_core::crypto::random_hex(6)));
        let first = QueueLock::acquire(&root).unwrap();
        let inherited = first.0.try_clone().unwrap();
        assert_eq!(QueueLock::acquire(&root).err().as_deref(), Some("another merge queue already runs for this repository"));
        drop(first);
        let next = QueueLock::acquire(&root).unwrap();
        drop(inherited);
        assert!(QueueLock::acquire(&root).is_err());
        drop(next);
        std::fs::remove_dir_all(root).unwrap();
    }
}
