use std::cell::Cell;
use std::fs::{self, File, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::{ExitCode, ExitStatus, Stdio};
use std::slice::Iter;
use std::thread;
use std::time::{Duration, Instant};

use dmb_core::git::git_status_porcelain;
use dmb_core::leased::LeasedChild;
use dmb_core::paths::ensure_scratch_dir;
use dmb_core::process::shell;
use dmb_core::time::now_unix_secs;

use super::agent::{choose, Meter, Role, Worker};
use super::{has_work, step, Failure, Step};
use crate::board::plan::{Job, State};
use crate::board::Board;

const LOOK_EVERY: Duration = Duration::from_secs(10);
const COUNT_EVERY: Duration = Duration::from_secs(5);
const BEAT_EVERY: Duration = Duration::from_secs(60);
/// An agent that fails sooner did not get to work. `DMB_WORK_TOO_SHORT_SECS` changes it for tests.
fn too_short_to_work() -> Duration {
    Duration::from_secs(std::env::var("DMB_WORK_TOO_SHORT_SECS").ok().and_then(|secs| secs.parse().ok()).unwrap_or(5 * 60))
}
const FIRST_PAUSE: Duration = Duration::from_secs(30);
const LONGEST_PAUSE: Duration = Duration::from_secs(15 * 60);

const USAGE: &str = "Usage: dmb work (--model PROVIDER/MODEL | --agent COMMAND)... [OPTIONS]

Keeps workers busy with the jobs of the work board until every job has landed or is set aside. Each
worker takes the best free job, starts the agent in the job's own worktree, and hands the committed
result to the merge queue (dmb land --watch). A job that comes back is done again. Asks no one.

  --model MODEL    Works with omp and this model, for example anthropic/claude-sonnet-5-5. Starts it
                   without skills and other extras, which makes every step several times smaller
  --agent COMMAND  Starts any other AI worker. It gets the job on its standard input, for example
                   \"claude -p\" or \"codex exec -\"
                   Give several, cheapest first: the next one takes over when a job failed, or when
                   the one before it cannot work, as at a usage limit
  --tokens N       Most tokens one try with --model may use, in thousands (default: 3000)
  --workers N      How many work at once (default: 3)
  --tries N        How often a worker may end without a result before the job is set aside (default: 8).
                   A job that comes back from the merge queue (review comments, conflict, failed check)
                   is progress and does not count; after 25 times back it is set aside as well. An agent
                   that cannot work, as at a usage limit, also does not count: the next one goes on
                   from what is in the worktree
  --minutes N      How long one try may take (default: 90)
  --root DIR       Any folder of the repository (default: .)

Each try is logged in .scratch/work/. A try with --model also says how many tokens it used.";

struct Options {
    root: PathBuf,
    agents: Vec<Worker>,
    tokens: u64,
    workers: usize,
    tries: u32,
    minutes: u64,
}

fn value<'a>(flag: &str, args: &mut Iter<'a, String>) -> Result<&'a str, String> {
    args.next().map(String::as_str).filter(|value| !value.starts_with("--")).ok_or(format!("{flag} needs a value"))
}

fn number(flag: &str, args: &mut Iter<'_, String>, most: u32) -> Result<u32, String> {
    value(flag, args)?.parse().ok().filter(|number| (1..=most).contains(number)).ok_or(format!("{flag} needs a number from 1 to {most}"))
}

fn parse(args: &[String]) -> Result<Options, String> {
    let mut options = Options { root: PathBuf::from("."), agents: Vec::new(), tokens: 3_000_000, workers: 3, tries: 8, minutes: 90 };
    let mut args = args.iter();
    while let Some(flag) = args.next() {
        match flag.as_str() {
            "--root" => options.root = PathBuf::from(value(flag, &mut args)?),
            "--agent" | "--model" => options.agents.push(Worker::given(flag, value(flag, &mut args)?)?),
            "--tokens" => options.tokens = u64::from(number(flag, &mut args, 1_000_000)?) * 1_000,
            "--workers" => options.workers = number(flag, &mut args, 1_000)? as usize,
            "--tries" => options.tries = number(flag, &mut args, 1_000)?,
            "--minutes" => options.minutes = number(flag, &mut args, 1_000)?.into(),
            _ => return Err(format!("unexpected argument {flag}")),
        }
    }
    if options.agents.is_empty() { return Err("say who works with --model or --agent".into()); }
    Ok(options)
}

/// The last thing a worker said, which is its reason when it gave up.
/// Whether the end of the log says that a usage limit stopped the agent.
fn limit_reached(log: &Path) -> bool {
    let bytes = fs::read(log).unwrap_or_default();
    let text = String::from_utf8_lossy(&bytes[bytes.len().saturating_sub(2_000)..]).to_lowercase();
    ["usage_limit_reached", "usage limit", "rate limit", "quota", "at capacity"].iter().any(|word| text.contains(word))
}

fn last_line(log: &Path) -> String {
    let text = String::from_utf8_lossy(&fs::read(log).unwrap_or_default()).into_owned();
    text.lines().rev().map(str::trim).find(|line| !line.is_empty()).map_or_else(|| "it said nothing".into(), |line| line.chars().take(500).collect())
}

/// Waits for the agent within its limits, and tells the board every minute that it is alive.
fn watch(options: &Options, agent: &mut LeasedChild, board: &mut Board, job: &Job, owner: &str, sessions: &Path, meter: &mut Meter) -> Result<ExitStatus, Failure> {
    let end = Instant::now() + Duration::from_secs(options.minutes * 60);
    let (mut beat, mut count) = (Instant::now(), Instant::now());
    loop {
        if let Some(status) = agent.try_wait().map_err(|error| Failure::NoAgent(format!("cannot watch the agent: {error}")))? { return Ok(status); }
        if Instant::now() > end { return Err(Failure::NotDone(format!("it took longer than {} minutes", options.minutes))); }
        if count.elapsed() > COUNT_EVERY {
            count = Instant::now();
            let tokens = meter.read(sessions).tokens;
            if tokens > options.tokens { return Err(Failure::NotDone(format!("it used {} thousand tokens, and {} are allowed", tokens / 1_000, options.tokens / 1_000))); }
        }
        if beat.elapsed() > BEAT_EVERY {
            beat = Instant::now();
            board.beat(&job.id, owner, now_unix_secs()).map_err(Failure::NotDone)?;
        }
        thread::sleep(Duration::from_millis(250));
    }
}

/// Runs the agent on one job.
fn run_agent(options: &Options, worker: &Worker, logs: &Path, lock: &File, owner: &str, job: &Job, brief: &str) -> Result<(), Failure> {
    let text = |error: std::io::Error| Failure::NoAgent(format!("cannot run the agent: {error}"));
    let log = logs.join(format!("{}-{}.log", job.id, now_unix_secs()));
    let sessions = log.with_extension("sessions");
    let command = worker.command(Role::Build, logs, &sessions).map_err(text)?;
    let out = File::create(&log).map_err(text)?;
    let mut board = Board::open(&options.root).map_err(Failure::NoAgent)?;
    let started = Instant::now();
    let errors = out.try_clone().map_err(text)?;
    let mut agent = LeasedChild::spawn(lock, shell(&command), |cmd| {
        cmd.current_dir(&job.worktree).stdin(Stdio::piped()).stdout(out).stderr(errors);
    }).map_err(text)?;
    if let Some(mut stdin) = agent.take_stdin() {
        // An agent that ends at once closes its input. Its exit status says more than this error.
        let _ = stdin.write_all(brief.as_bytes());
    }
    let mut meter = Meter::default();
    let status = watch(options, &mut agent, &mut board, job, owner, &sessions, &mut meter)?;
    drop(agent);
    let used = meter.read(&sessions);
    if used.steps > 0 { println!("{}: {} used {} thousand tokens in {} steps", job.id, worker.name(), used.tokens / 1_000, used.steps); }
    if !status.success() {
        let why = format!("the agent failed ({status}): {}", last_line(&log));
        return Err(if started.elapsed() < too_short_to_work() || limit_reached(&log) { Failure::NoAgent(why) } else { Failure::NotDone(why) });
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
fn worker(options: &Options, logs: &Path, lock: &File, number: usize) -> Result<(), String> {
    let owner = format!("worker-{number}");
    let mut board = Board::open(&options.root)?;
    let mut pause = FIRST_PAUSE;
    let mut rested: Vec<(usize, Instant)> = Vec::new();
    let chosen = Cell::new(0);
    loop {
        rested.retain(|(_, since)| since.elapsed() < LONGEST_PAUSE);
        let resting: Vec<usize> = rested.iter().map(|(at, _)| *at).collect();
        let agent = |job: &Job, brief: &str| {
            chosen.set(choose(options.agents.len(), job.failed, &resting));
            run_agent(options, &options.agents[chosen.get()], logs, lock, &owner, job, brief)
        };
        let done = step(&mut board, &owner, &agent, options.tries);
        match &done { Ok(step) => tell(&owner, step), Err(error) => println!("{owner} pauses, {error}") }
        match done {
            Ok(Step::Finished) => return Ok(()),
            Ok(Step::Idle) => thread::sleep(LOOK_EVERY),
            Ok(Step::NoAgent(..)) if resting.len() + 1 < options.agents.len() => rested.push((chosen.get(), Instant::now())),
            Ok(Step::NoAgent(..)) | Err(_) => {
                rested.clear();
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
        let lock = &only;
        let workers: Vec<_> = (1..=options.workers).map(|number| {
            let logs = &logs;
            scope.spawn(move || worker(options, logs, lock, number))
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

#[cfg(test)]
mod tests {
    use super::limit_reached;

    fn says(text: &str) -> bool {
        let log = std::env::temp_dir().join(format!("dmb-limit-{}.log", dmb_core::crypto::random_hex(6)));
        std::fs::write(&log, text).unwrap();
        let found = limit_reached(&log);
        let _ = std::fs::remove_file(&log);
        found
    }

    #[test]
    fn a_usage_limit_at_the_end_of_the_log_is_found_in_any_letter_case() {
        for word in ["usage_limit_reached", "Usage Limit reached", "RATE LIMIT", "Quota exceeded", "model is at capacity"] {
            assert!(says(&format!("{}\n{word}\n", "x".repeat(5_000))), "{word}");
        }
        assert!(!says("the tests failed\n"));
        assert!(!says(&format!("usage limit\n{}", "x".repeat(2_001))), "only the end counts");
        assert!(!says(""));
    }
}
