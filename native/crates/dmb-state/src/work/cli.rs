use std::fs::{self, File, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::{ExitCode, Stdio};
use std::thread;
use std::time::{Duration, Instant};

use dmb_core::git::git_status_porcelain;
use dmb_core::paths::ensure_scratch_dir;
use dmb_core::process::{kill_process_tree, shell};
use dmb_core::time::now_unix_secs;
use dmb_core::windows_job::JobGuard;

use super::{has_work, step, Failure, Step};
use crate::board::plan::{Job, State};
use crate::board::Board;

const LOOK_EVERY: Duration = Duration::from_secs(10);
const BEAT_EVERY: Duration = Duration::from_secs(60);
/// An agent that fails sooner did not get to work.
const TOO_SHORT_TO_WORK: Duration = Duration::from_secs(5 * 60);
const FIRST_PAUSE: Duration = Duration::from_secs(30);
const LONGEST_PAUSE: Duration = Duration::from_secs(15 * 60);

const USAGE: &str = "Usage: dmb work --agent COMMAND [OPTIONS]

Keeps workers busy with the jobs of the work board until every job has landed or is set aside. Each
worker takes the best free job, starts the agent in the job's own worktree, and hands the committed
result to the merge queue (dmb land --watch). A job that comes back is done again. Asks no one.

  --agent COMMAND  Starts one AI worker. It gets the job on its standard input, for example
                   \"omp -p --no-title --auto-approve\", \"claude -p\" or \"codex exec -\"
  --workers N      How many work at once (default: 3)
  --tries N        How often a job may fail or come back before it is set aside (default: 8). An agent
                   that cannot work, as at a usage limit, is tried again later and does not count
  --minutes N      How long one try may take (default: 90)
  --root DIR       Any folder of the repository (default: .)

Each try is logged in .scratch/work/.";

struct Options {
    root: PathBuf,
    agent: String,
    workers: usize,
    tries: u32,
    minutes: u64,
}

fn parse(args: &[String]) -> Result<Options, String> {
    let mut options = Options { root: PathBuf::from("."), agent: String::new(), workers: 3, tries: 8, minutes: 90 };
    let mut args = args.iter();
    while let Some(flag) = args.next() {
        let mut value = || args.next().filter(|value| !value.starts_with("--")).ok_or(format!("{flag} needs a value"));
        let number = |text: &String| text.parse::<u32>().ok().filter(|number| (1..=1_000).contains(number)).ok_or(format!("{flag} needs a number from 1 to 1000"));
        match flag.as_str() {
            "--root" => options.root = PathBuf::from(value()?),
            "--agent" => options.agent.clone_from(value()?),
            "--workers" => options.workers = number(value()?)? as usize,
            "--tries" => options.tries = number(value()?)?,
            "--minutes" => options.minutes = number(value()?)?.into(),
            _ => return Err(format!("unexpected argument {flag}")),
        }
    }
    if options.agent.trim().is_empty() { return Err("say how to start a worker with --agent".into()); }
    Ok(options)
}

/// The last thing a worker said, which is its reason when it gave up.
fn last_line(log: &Path) -> String {
    let text = String::from_utf8_lossy(&fs::read(log).unwrap_or_default()).into_owned();
    text.lines().rev().map(str::trim).find(|line| !line.is_empty()).map_or_else(|| "it said nothing".into(), |line| line.chars().take(500).collect())
}

/// Runs the agent on one job and tells the board every minute that it is alive.
fn run_agent(options: &Options, logs: &Path, owner: &str, job: &Job, brief: &str) -> Result<(), Failure> {
    let text = |error: std::io::Error| Failure::NoAgent(format!("cannot run the agent: {error}"));
    let log = logs.join(format!("{}-{}.log", job.id, now_unix_secs()));
    let out = File::create(&log).map_err(text)?;
    let mut board = Board::open(&options.root).map_err(Failure::NoAgent)?;
    let started = Instant::now();
    let tree = JobGuard::new_kill_on_close().map_err(text)?;
    let mut agent = shell(&options.agent).current_dir(&job.worktree).stdin(Stdio::piped()).stdout(out.try_clone().map_err(text)?).stderr(out).spawn().map_err(text)?;
    tree.assign_pid(agent.id()).map_err(text)?;
    if let Some(mut stdin) = agent.stdin.take() {
        // An agent that ends at once closes its input. Its exit status says more than this error.
        let _ = stdin.write_all(brief.as_bytes());
    }
    let end = started + Duration::from_secs(options.minutes * 60);
    let mut beat = Instant::now();
    let status = loop {
        if let Some(status) = agent.try_wait().map_err(text)? { break status; }
        let problem = if Instant::now() > end { Some(format!("it took longer than {} minutes", options.minutes)) }
            else if beat.elapsed() > BEAT_EVERY { beat = Instant::now(); board.beat(&job.id, owner, now_unix_secs()).err() }
            else { None };
        if let Some(problem) = problem {
            kill_process_tree(agent.id());
            let _ = agent.wait();
            return Err(Failure::NotDone(problem));
        }
        thread::sleep(Duration::from_millis(250));
    };
    if !status.success() {
        let why = format!("the agent failed ({status}): {}", last_line(&log));
        return Err(if started.elapsed() < TOO_SHORT_TO_WORK { Failure::NoAgent(why) } else { Failure::NotDone(why) });
    }
    let clean = git_status_porcelain(Path::new(&job.worktree)).is_empty();
    if clean && has_work(&board, job) { return Ok(()); }
    let what = if clean { "ended without a commit" } else { "left uncommitted changes, which are still in the worktree" };
    Err(Failure::NotDone(format!("the agent {what}. Its last words: {}", last_line(&log))))
}

fn tell(owner: &str, step: &Step) {
    match step {
        Step::Built(id) => println!("{id}: finished by {owner}, waits to land"),
        Step::GaveBack(id, why) => println!("{id}: not done by {owner}, will be tried again: {why}"),
        Step::SetAside(id, why) => println!("{id}: set aside, {why}"),
        Step::NoAgent(id, why) => println!("{id}: {owner} pauses, {why}"),
        Step::Idle | Step::Finished => {}
    }
}

/// One worker. It ends when nothing is left to take. Trouble only makes it pause, longer each time.
fn worker(options: &Options, logs: &Path, number: usize) -> Result<(), String> {
    let owner = format!("worker-{number}");
    let mut board = Board::open(&options.root)?;
    let mut pause = FIRST_PAUSE;
    loop {
        let done = step(&mut board, &owner, &|job, brief| run_agent(options, logs, &owner, job, brief), options.tries);
        match &done { Ok(step) => tell(&owner, step), Err(error) => println!("{owner} pauses, {error}") }
        match done {
            Ok(Step::Finished) => return Ok(()),
            Ok(Step::Idle) => thread::sleep(LOOK_EVERY),
            Ok(Step::NoAgent(..)) | Err(_) => {
                thread::sleep(pause);
                pause = LONGEST_PAUSE.min(pause * 2);
            }
            Ok(_) => pause = FIRST_PAUSE,
        }
    }
}

fn work(options: &Options) -> Result<ExitCode, String> {
    let board = Board::open(&options.root)?;
    let scratch = ensure_scratch_dir(board.root()).map_err(|error| error.to_string())?;
    let only = OpenOptions::new().create(true).truncate(false).write(true).open(scratch.join("work.lock")).map_err(|error| error.to_string())?;
    only.try_lock().map_err(|_| "workers already run for this repository")?;
    let logs = scratch.join("work");
    fs::create_dir_all(&logs).map_err(|error| error.to_string())?;
    thread::scope(|scope| {
        let workers: Vec<_> = (1..=options.workers).map(|number| {
            let logs = &logs;
            scope.spawn(move || worker(options, logs, number))
        }).collect();
        workers.into_iter().try_for_each(|worker| worker.join().unwrap_or_else(|_| Err("a worker crashed".into())))
    })?;
    let open: Vec<Job> = board.jobs()?.into_iter().filter(|job| job.state != State::Landed).collect();
    if open.is_empty() { println!("Every job has landed."); return Ok(ExitCode::SUCCESS); }
    println!("Not landed:");
    for job in open {
        println!("  {}: {}", job.id, if job.state == State::Parked { job.note } else { format!("waits for {}", job.needs.join(", ")) });
    }
    Ok(ExitCode::FAILURE)
}

pub fn run_cli(args: &[String]) -> ExitCode {
    if args.iter().any(|arg| matches!(arg.as_str(), "--help" | "-h")) {
        println!("{USAGE}");
        return ExitCode::SUCCESS;
    }
    match parse(args) {
        Ok(options) => work(&options).unwrap_or_else(|error| { eprintln!("work: {error}"); ExitCode::from(2) }),
        Err(error) => { eprintln!("work: {error}\n{USAGE}"); ExitCode::from(2) }
    }
}
