//! The work board: one list of jobs shared by every worktree and terminal of a repository.

pub mod plan;

use std::collections::{BTreeSet, HashMap};
use std::fs::{self, OpenOptions};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::UNIX_EPOCH;

use dmb_core::db::open_sqlite;
use dmb_core::git::{git, git_cat_file_exists, git_diff_names, git_head_sha, git_status_porcelain, git_stdout};
use dmb_core::paths::ensure_scratch_dir;
use dmb_core::time::now_unix_secs;
use dmb_core::walk::parallel_map;
use rusqlite::{params, Connection, TransactionBehavior};
use serde_json::json;

use crate::warm::warm;
use plan::{count_passed_over, held_back, next_job, plan, Job, State};

pub const STALL_AFTER_SECS: i64 = 20 * 60;

pub struct Board {
    root: PathBuf,
    conn: Connection,
}

fn text(error: impl std::fmt::Display) -> String { error.to_string() }

/// The main checkout, so that every worktree of the repository opens the same board.
fn main_checkout(start: &Path) -> Result<PathBuf, String> {
    let common = git_stdout(start, &["rev-parse", "--path-format=absolute", "--git-common-dir"])
        .ok_or_else(|| format!("{} is not in a Git repository", start.display()))?;
    let common = PathBuf::from(common.trim());
    match common.parent() {
        Some(root) if common.file_name().is_some_and(|name| name == ".git") => Ok(root.to_path_buf()),
        _ => Err("the board needs a repository with a main checkout".into()),
    }
}

fn valid_id(id: &str) -> bool {
    id.len() <= 48 && id.starts_with(|c: char| c.is_ascii_alphanumeric()) && !id.ends_with(['.', '-'])
        && !id.contains("..") && id.chars().all(|c| c.is_ascii_alphanumeric() || "._-".contains(c))
}

fn find<'a>(jobs: &'a mut [Job], id: &str) -> Result<&'a mut Job, String> {
    jobs.iter_mut().find(|job| job.id == id).ok_or_else(|| format!("no job {id} on the board"))
}

fn held_by<'a>(jobs: &'a mut [Job], id: &str, owner: &str) -> Result<&'a mut Job, String> {
    let job = find(jobs, id)?;
    if job.state != State::Working { return Err(format!("job {id} is not being worked on")); }
    if job.owner != owner { return Err(format!("job {id} now belongs to {}; stop working on it", job.owner)); }
    Ok(job)
}

/// The default branch as the remote has it.
pub(crate) struct Trunk {
    pub name: String,
    pub commit: String,
}

/// The remote's default branch after a fetch.
pub(crate) fn fetched_trunk(root: &Path) -> Result<Trunk, String> {
    let fetched = git(root, &["fetch", "-q", "--prune", "origin"]);
    if fetched.code != 0 { return Err(format!("cannot fetch origin: {}", fetched.stderr.trim())); }
    // A fetch keeps the old answer when the default branch changes. A remote without one leaves it as it is.
    git(root, &["remote", "set-head", "origin", "--auto"]);
    let head = git_stdout(root, &["symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"])
        .and_then(|name| name.trim().strip_prefix("origin/").map(str::to_owned));
    let names = head.into_iter().chain(["main".to_string(), "master".to_string()]);
    names.filter_map(|name| {
        let commit = git_stdout(root, &["rev-parse", "-q", "--verify", &format!("refs/remotes/origin/{name}")])?.trim().to_string();
        Some(Trunk { name, commit })
    }).next().ok_or_else(|| "origin has no default branch".into())
}

/// The newest commit of the default branch. The main checkout may be on any other branch.
fn trunk(root: &Path) -> Option<String> {
    let listed = git_stdout(root, &["for-each-ref", "--format=%(refname) %(objectname) %(symref)", "refs/heads", "refs/remotes/origin"])?;
    let refs: HashMap<&str, (&str, &str)> = listed.lines().filter_map(|line| {
        let mut parts = line.trim_end().splitn(3, ' ');
        Some((parts.next()?, (parts.next()?, parts.next().unwrap_or(""))))
    }).collect();
    let commit = |name: String| refs.get(name.as_str()).map(|(commit, _)| (*commit).to_string());
    let default = refs.get("refs/remotes/origin/HEAD").and_then(|(_, target)| target.strip_prefix("refs/remotes/origin/"))
        .or_else(|| ["main", "master"].into_iter().find(|name| commit(format!("refs/heads/{name}")).is_some()));
    let Some(default) = default else { return git_head_sha(root) };
    match (commit(format!("refs/heads/{default}")), commit(format!("refs/remotes/origin/{default}"))) {
        (Some(local), Some(remote)) => {
            let local_is_newer = local == remote || git(root, &["merge-base", "--is-ancestor", &remote, &local]).code == 0;
            Some(if local_is_newer { local } else { remote })
        }
        (local, remote) => local.or(remote).or_else(|| git_head_sha(root)),
    }
}

/// The commit a worktree is on and its uncommitted files, from one Git call.
fn head_and_uncommitted(worktree: &Path) -> Option<(String, Vec<String>)> {
    let status = git_stdout(worktree, &["--no-optional-locks", "status", "--porcelain=v2", "--branch", "-z", "-uall", "--no-renames"])?;
    let mut head = None;
    let mut files = Vec::new();
    for entry in status.split('\0') {
        let path = match entry.as_bytes().first() {
            Some(b'#') => {
                if let Some(oid) = entry.strip_prefix("# branch.oid ") { head = Some(oid.to_string()); }
                None
            }
            Some(b'1') => entry.splitn(9, ' ').nth(8),
            Some(b'u') => entry.splitn(11, ' ').nth(10),
            Some(b'?') => entry.get(2..),
            _ => None,
        };
        files.extend(path.map(String::from));
    }
    Some((head?, files))
}

/// The files a worktree changed since it left trunk, and when it last changed one.
fn observed(trunk: &str, worktree: &Path) -> Option<(Vec<String>, i64)> {
    let (head, uncommitted) = head_and_uncommitted(worktree)?;
    let left = if head == trunk { head.clone() } else {
        git_stdout(worktree, &["merge-base", trunk, &head])?.trim().to_string()
    };
    let mut changed_at = uncommitted.iter()
        .filter_map(|file| fs::symlink_metadata(worktree.join(file)).ok()?.modified().ok())
        .filter_map(|time| i64::try_from(time.duration_since(UNIX_EPOCH).ok()?.as_secs()).ok())
        .max().unwrap_or(0);
    let mut files: BTreeSet<String> = uncommitted.into_iter().collect();
    if head != left {
        let committed = git_stdout(worktree, &["log", "-1", "--format=%ct"])?;
        changed_at = changed_at.max(committed.trim().parse().unwrap_or(0));
        files.extend(git_diff_names(worktree, Some(&left), false));
    }
    Some((files.into_iter().collect(), changed_at))
}

impl Board {
    pub fn open(start: &Path) -> Result<Self, String> {
        let root = main_checkout(start)?;
        let conn = open_sqlite(&ensure_scratch_dir(&root).map_err(text)?.join("board.db")).map_err(text)?;
        conn.execute_batch("CREATE TABLE IF NOT EXISTS jobs (id TEXT PRIMARY KEY, body TEXT NOT NULL)").map_err(text)?;
        Ok(Self { root, conn })
    }

    /// Applies one change to the whole board while no other process can read or write it.
    fn change<T>(&mut self, apply: impl FnOnce(&mut Vec<Job>) -> Result<T, String>) -> Result<T, String> {
        let tx = self.conn.transaction_with_behavior(TransactionBehavior::Immediate).map_err(text)?;
        let before = read_jobs(&tx)?;
        let mut jobs = before.clone();
        let result = apply(&mut jobs)?;
        plan(&jobs)?;
        for gone in before.iter().filter(|old| !jobs.iter().any(|job| job.id == old.id)) {
            tx.execute("DELETE FROM jobs WHERE id = ?1", [&gone.id]).map_err(text)?;
        }
        for job in jobs.iter().filter(|job| !before.contains(job)) {
            let body = serde_json::to_string(job).map_err(text)?;
            tx.execute("INSERT OR REPLACE INTO jobs (id, body) VALUES (?1, ?2)", params![job.id, body]).map_err(text)?;
        }
        tx.commit().map_err(text)?;
        Ok(result)
    }

    /// The main checkout.
    pub fn root(&self) -> &Path { &self.root }

    pub fn jobs(&self) -> Result<Vec<Job>, String> { read_jobs(&self.conn) }

    pub fn add(&mut self, job: Job) -> Result<(), String> {
        if !valid_id(&job.id) {
            return Err(format!("job id {:?} must be 1 to 48 letters, digits, dots, dashes or underscores", job.id));
        }
        self.change(|jobs| {
            if jobs.iter().any(|other| other.id.eq_ignore_ascii_case(&job.id)) {
                return Err(format!("job {} is already on the board", job.id));
            }
            jobs.push(job);
            Ok(())
        })
    }

    /// Reads from Git what each job in progress has really changed.
    pub fn refresh(&mut self) -> Result<(), String> {
        let started: Vec<Job> = self.jobs()?.into_iter()
            .filter(|job| matches!(job.state, State::Working | State::Built) && !job.worktree.is_empty()).collect();
        if started.is_empty() { return Ok(()); }
        let trunk = trunk(&self.root).ok_or("the repository has no commit yet")?;
        let seen: HashMap<String, (Vec<String>, i64)> = started.iter()
            .zip(parallel_map(&started, |job| observed(&trunk, Path::new(&job.worktree))))
            .filter_map(|(job, observed)| Some((job.id.clone(), observed?))).collect();
        self.change(|jobs| {
            for job in jobs {
                let Some((files, changed_at)) = seen.get(&job.id) else { continue };
                job.touched.clone_from(files);
                job.progress = job.progress.max(*changed_at);
            }
            Ok(())
        })
    }

    /// Gives a free worker the best job it can start now, in a worktree of its own. A worker that
    /// already holds a job gets the same one back, so it can pick up after a restart.
    pub fn claim(&mut self, owner: &str, now: i64, stall_after: i64) -> Result<Option<Job>, String> {
        if owner.trim().is_empty() { return Err("a claim needs --owner".into()); }
        self.refresh()?;
        let claimed = self.change(|jobs| {
            let held = jobs.iter().find(|job| job.state == State::Working && job.owner == owner).map(|job| job.id.clone());
            let Some(id) = held.map_or_else(|| next_job(jobs, now, stall_after), |id| Ok(Some(id)))? else { return Ok(None) };
            let job = find(jobs, &id)?;
            let newly_started = job.state == State::Ready;
            job.state = State::Working;
            job.owner = owner.into();
            job.progress = now;
            job.passed_over = 0;
            let job = job.clone();
            if newly_started { count_passed_over(jobs, &id); }
            Ok(Some(job))
        })?;
        let Some(mut job) = claimed else { return Ok(None) };
        if job.worktree.is_empty() || !Path::new(&job.worktree).is_dir() {
            match self.create_worktree(&job.id) {
                Ok(path) => job.worktree = path,
                Err(error) => {
                    self.change(|jobs| {
                        let job = held_by(jobs, &job.id, owner)?;
                        (job.state, job.owner) = (State::Ready, String::new());
                        Ok(())
                    })?;
                    return Err(error);
                }
            }
            self.change(|jobs| {
                held_by(jobs, &job.id, owner)?.worktree.clone_from(&job.worktree);
                Ok(())
            })?;
        }
        Ok(Some(job))
    }

    fn create_worktree(&self, id: &str) -> Result<String, String> {
        // Adding two worktrees at once collides on .git/config.
        let lock = OpenOptions::new().create(true).truncate(false).write(true)
            .open(ensure_scratch_dir(&self.root).map_err(text)?.join("board.lock")).map_err(text)?;
        lock.lock().map_err(text)?;
        let mut path = self.root.join(".worktrees").join(id).to_string_lossy().into_owned();
        if cfg!(windows) { path = path.replace('\\', "/"); }
        let branch = format!("job/{id}");
        let on_branch = |dir: &Path| dir.is_dir() && git_stdout(dir, &["symbolic-ref", "-q", "HEAD"]).is_some_and(|head| head.trim() == format!("refs/heads/{branch}"));
        if on_branch(Path::new(&path)) { return Ok(path); }
        let result = if git_cat_file_exists(&self.root, &format!("refs/heads/{branch}")) {
            git(&self.root, &["worktree", "add", &path, &branch])
        } else {
            let start = trunk(&self.root).ok_or("the repository has no commit yet")?;
            git(&self.root, &["worktree", "add", "-b", &branch, &path, &start])
        };
        if result.code != 0 { return Err(format!("cannot create the worktree for {id}: {}", result.stderr.trim())); }
        drop(lock);
        if let Err(error) = warm(Path::new(&path)) {
            eprintln!("board: the first build of {id} starts from nothing: {error}");
        }
        Ok(path)
    }

    /// Tells the board that a worker is alive while nothing changes in its files, as in a long test.
    pub fn beat(&mut self, id: &str, owner: &str, now: i64) -> Result<(), String> {
        self.change(|jobs| { held_by(jobs, id, owner)?.progress = now; Ok(()) })
    }

    /// Marks a job as finished. Its work must be committed, because only commits can land.
    pub fn built(&mut self, id: &str, owner: &str) -> Result<(), String> {
        let mut jobs = self.jobs()?;
        let worktree = held_by(&mut jobs, id, owner)?.worktree.clone();
        if !worktree.is_empty() && !git_status_porcelain(Path::new(&worktree)).is_empty() {
            return Err(format!("job {id} has uncommitted changes in {worktree}"));
        }
        self.refresh()?;
        self.change(|jobs| {
            let job = held_by(jobs, id, owner)?;
            (job.state, job.fix) = (State::Built, false);
            Ok(())
        })
    }

    /// Frees a job that its worker did not get to.
    pub fn release(&mut self, id: &str, owner: &str) -> Result<(), String> {
        self.change(|jobs| {
            let job = held_by(jobs, id, owner)?;
            (job.state, job.owner) = (State::Ready, String::new());
            Ok(())
        })
    }

    /// Takes back a job that its worker could not finish. The next one starts where it stopped, unless
    /// this was the last of `tries` attempts: then the job is set aside in the same step, so no other
    /// worker can claim it in between. Returns the reason it was set aside with, if it was.
    pub fn give_back(&mut self, id: &str, owner: &str, why: &str, tries: u32) -> Result<Option<String>, String> {
        let mut parked = None;
        self.change(|jobs| {
            let job = held_by(jobs, id, owner)?;
            job.failed += 1;
            job.owner = String::new();
            if job.failed < tries {
                (job.state, job.note) = (State::Ready, why.into());
            } else {
                let note = format!("failed {} times, last because: {why}", job.failed);
                (job.state, job.note) = (State::Parked, note.clone());
                parked = Some(note);
            }
            Ok(())
        })?;
        Ok(parked)
    }

    /// The newest commit of the default branch.
    pub fn trunk(&self) -> Option<String> { trunk(&self.root) }

    pub fn send_back(&mut self, id: &str, why: &str) -> Result<(), String> {
        self.change(|jobs| {
            let job = find(jobs, id)?;
            if job.state != State::Built { return Err(format!("job {id} is not finished, so it cannot be sent back")); }
            (job.state, job.fix, job.owner, job.note) = (State::Ready, true, String::new(), why.into());
            job.returned += 1;
            Ok(())
        })
    }

    /// Sends a job back whose merge of `head` was taken off the trunk again.
    pub fn undone(&mut self, id: &str, head: &str, why: &str) -> Result<(), String> {
        self.change(|jobs| { find(jobs, id)?.undone = head.into(); Ok(()) })?;
        self.send_back(id, why)
    }

    pub fn landed(&mut self, id: &str) -> Result<(), String> { self.landed_as(id, "", "") }

    /// Like `landed`, and remembers the head the job had and the commit it became on the trunk.
    pub fn landed_as(&mut self, id: &str, head: &str, trunk_commit: &str) -> Result<(), String> {
        self.change(|jobs| {
            let job = find(jobs, id)?;
            if job.state != State::Built { return Err(format!("job {id} is not finished, so it cannot have landed")); }
            job.state = State::Landed;
            (job.head, job.trunk_commit) = (head.into(), trunk_commit.into());
            Ok(())
        })
    }

    pub fn park(&mut self, id: &str, why: &str) -> Result<(), String> {
        self.change(|jobs| {
            let job = find(jobs, id)?;
            (job.state, job.owner, job.note) = (State::Parked, String::new(), why.into());
            Ok(())
        })
    }

    pub fn unpark(&mut self, id: &str) -> Result<(), String> {
        self.change(|jobs| {
            let job = find(jobs, id)?;
            if job.state != State::Parked { return Err(format!("job {id} is not parked")); }
            (job.state, job.failed, job.returned) = (State::Ready, 0, 0);
            Ok(())
        })
    }
}

fn read_jobs(conn: &Connection) -> Result<Vec<Job>, String> {
    let mut rows = conn.prepare("SELECT body FROM jobs ORDER BY id").map_err(text)?;
    let bodies = rows.query_map([], |row| row.get::<_, String>(0)).map_err(text)?;
    bodies.map(|body| serde_json::from_str(&body.map_err(text)?).map_err(|e| format!("unreadable job on the board: {e}"))).collect()
}

fn minutes_since(progress: i64, now: i64) -> i64 { (now - progress).max(0) / 60 }

fn status(job: &Job, jobs: &[Job], now: i64) -> (u8, String) {
    match job.state {
        State::Working if job.stalled(now, STALL_AFTER_SECS) =>
            (0, format!("STALLED, {} silent for {} min", job.owner, minutes_since(job.progress, now))),
        State::Working => (1, format!("{} at work, last change {} min ago", job.owner, minutes_since(job.progress, now))),
        State::Built => (2, "finished, waiting to land".into()),
        State::Ready => match held_back(job, jobs) {
            None if job.fix => (3, format!("free to take, sent back: {}", job.note)),
            None => (3, "free to take".into()),
            Some(why) => (4, format!("waits: {why}")),
        },
        State::Parked => (5, format!("set aside: {}", job.note)),
        State::Landed => (6, "landed".into()),
    }
}

fn render(jobs: &[Job], now: i64) -> Result<String, String> {
    let plan = plan(jobs)?;
    let mut rows: Vec<(u8, String)> = jobs.iter().map(|job| {
        let (rank, status) = status(job, jobs, now);
        (rank, format!("{:<20} {:<40} {status}", job.id, job.title))
    }).collect();
    rows.sort();
    let mut out: String = rows.into_iter().map(|(_, row)| row + "\n").collect();
    if let Some((id, count)) = plan.most_connected.filter(|(_, count)| *count > 1) {
        out += &format!("\nHolds up the most: {id} clashes with {count} jobs. Split it or land the others first.\n");
    }
    if plan.longest_chain.len() > 1 {
        out += &format!("Longest chain: {} ({} min)\n", plan.longest_chain.join(" > "), plan.longest_chain_minutes);
    }
    Ok(out)
}

const USAGE: &str = "Usage: dmb board <command> [--root DIR] [--json]
  show                                     every job, what it waits for and what holds up the most
  add ID --title TEXT [--details TEXT] [--files A,B] [--needs X,Y] [--minutes N]
  claim --owner NAME                       take the best free job, in a worktree of its own
  beat ID --owner NAME                     still working, such as during a long test
  built ID --owner NAME                    finished and committed
  back ID --why TEXT                       a check failed; the job goes to the front
  landed ID                                merged
  park ID --why TEXT | unpark ID           set a job aside, or bring it back";

#[derive(Default)]
struct Args {
    words: Vec<String>,
    flags: HashMap<String, String>,
    json: bool,
}

impl Args {
    fn parse(args: &[String], known: &[&str]) -> Result<Self, String> {
        let mut parsed = Self::default();
        let mut rest = args.iter();
        while let Some(arg) = rest.next() {
            match arg.strip_prefix("--") {
                None => parsed.words.push(arg.clone()),
                Some("json") => parsed.json = true,
                Some(flag) if flag == "root" || known.contains(&flag) => {
                    let value = rest.next().filter(|v| !v.starts_with("--")).ok_or_else(|| format!("--{flag} needs a value"))?;
                    parsed.flags.insert(flag.into(), value.clone());
                }
                Some(flag) => return Err(format!("unknown option --{flag}")),
            }
        }
        Ok(parsed)
    }

    fn flag(&self, name: &str) -> Result<&str, String> {
        self.flags.get(name).map(String::as_str).ok_or_else(|| format!("--{name} is required"))
    }

    fn list(&self, name: &str) -> Vec<String> {
        self.flags.get(name).map_or_else(Vec::new, |v| {
            v.split(',').map(|s| s.trim().replace('\\', "/")).filter(|s| !s.is_empty()).collect()
        })
    }

    fn id(&self) -> Result<&str, String> {
        match self.words.as_slice() {
            [id] => Ok(id),
            _ => Err("name exactly one job".into()),
        }
    }
}

fn new_job(args: &Args) -> Result<Job, String> {
    let minutes = args.flags.get("minutes").map_or(Ok(30), |m| m.parse().map_err(|_| "--minutes must be a whole number"))?;
    Ok(Job {
        id: args.id()?.into(), title: args.flag("title")?.into(), details: args.flags.get("details").cloned().unwrap_or_default(), files: args.list("files"),
        needs: args.list("needs"), minutes, ..Job::default()
    })
}

fn print_claim(board: &Board, claimed: Option<Job>, as_json: bool) -> Result<ExitCode, String> {
    let Some(job) = claimed else {
        let jobs = board.jobs()?;
        if as_json { println!("null"); } else { print!("Nothing is free to take now.\n\n{}", render(&jobs, now_unix_secs())?); }
        return Ok(ExitCode::from(3));
    };
    if as_json {
        println!("{}", serde_json::to_string_pretty(&job).map_err(text)?);
    } else {
        println!("{}: {}\nWork only in {}", job.id, job.title, job.worktree);
        if !job.details.is_empty() { println!("{}", job.details); }
        if !job.note.is_empty() { println!("Sent back: {}", job.note); }
    }
    Ok(ExitCode::SUCCESS)
}

fn show(board: &mut Board, as_json: bool) -> Result<(), String> {
    board.refresh()?;
    let jobs = board.jobs()?;
    if as_json {
        println!("{}", serde_json::to_string_pretty(&json!({"jobs": jobs, "plan": plan(&jobs)?})).map_err(text)?);
    } else if jobs.is_empty() {
        println!("The board is empty. Add a job with: dmb board add ID --title TEXT --files A,B");
    } else {
        print!("{}", render(&jobs, now_unix_secs())?);
    }
    Ok(())
}

fn known_flags(command: &str) -> Option<&'static [&'static str]> {
    Some(match command {
        "show" | "landed" | "unpark" => &[],
        "add" => &["title", "details", "files", "needs", "minutes"],
        "claim" | "beat" | "built" => &["owner"],
        "back" | "park" => &["why"],
        _ => return None,
    })
}

fn execute(command: &str, args: &Args) -> Result<ExitCode, String> {
    let start = args.flags.get("root").map_or_else(|| PathBuf::from("."), PathBuf::from);
    let mut board = Board::open(&start)?;
    match command {
        "show" => show(&mut board, args.json)?,
        "claim" => {
            let claimed = board.claim(args.flag("owner")?, now_unix_secs(), STALL_AFTER_SECS)?;
            return print_claim(&board, claimed, args.json);
        }
        "add" => board.add(new_job(args)?)?,
        "beat" => board.beat(args.id()?, args.flag("owner")?, now_unix_secs())?,
        "built" => board.built(args.id()?, args.flag("owner")?)?,
        "back" => board.send_back(args.id()?, args.flag("why")?)?,
        "park" => board.park(args.id()?, args.flag("why")?)?,
        "unpark" => board.unpark(args.id()?)?,
        _ => board.landed(args.id()?)?,
    }
    Ok(ExitCode::SUCCESS)
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let command = args.first().map_or("show", String::as_str);
    if matches!(command, "--help" | "-h" | "help") {
        println!("{USAGE}");
        return ExitCode::SUCCESS;
    }
    let Some(known) = known_flags(command) else {
        eprintln!("board: unknown command {command}\n{USAGE}");
        return ExitCode::from(2);
    };
    let parsed = match Args::parse(args.get(1..).unwrap_or_default(), known) {
        Ok(parsed) => parsed,
        Err(error) => {
            eprintln!("board: {error}\n{USAGE}");
            return ExitCode::from(2);
        }
    };
    execute(command, &parsed).unwrap_or_else(|error| {
        eprintln!("board: {error}");
        ExitCode::from(1)
    })
}
