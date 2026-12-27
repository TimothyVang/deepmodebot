use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode, Stdio};
use std::thread::{available_parallelism, sleep};
use std::time::Duration;

use dmb_core::load::{directory, take, Kind, Machine};
use dmb_core::process::shell;

use super::github::{GitHub, Reviewer};
use super::review::ModelReview;
use super::{Queue, Report};
use crate::board::plan::settled;
use crate::board::plan::Job;
use crate::board::Board;
use crate::work::agent::Worker;

const LOOK_EVERY: Duration = Duration::from_secs(30);

const USAGE: &str = "Usage: dmb land [OPTIONS]

Opens a pull request for every finished job of the work board, tests the ready ones together, merges
those that pass, and sends the others back to the board with the reason. Undoes a merge that breaks
the trunk. Asks no one.

  --watch                 Keep going until every job has landed or is set aside
  --check COMMAND         What must pass before a merge (default: dmb gate ci run --cached)
  --rest COMMAND          What to run instead of --check for a job that is alone and holds the newest
                          trunk. The checks of its pull request already ran on the same files, so
                          name only what they leave out. Without it everything is checked again
  --reviewer LOGIN[=ASK]  Wait for this account's review of the exact commit. ASK is a comment that
                          asks it to look again after a push. May be given more than once.
  --review-model MODEL    Let this model, PROVIDER/MODEL, review each change through omp, and send the
                          job back with what it finds. Needs no outside account. Given more than
                          once, the next model takes over when one cannot answer
  --no-review             Merge on passing checks alone. One of these three must be given
  --root DIR              Any folder of the repository (default: .)
  --json                  Print each pass as one line of JSON";

struct Options {
    root: PathBuf,
    watch: bool,
    json: bool,
    check: Option<String>,
    rest: Option<String>,
    reviewers: Vec<Reviewer>,
    review_models: Vec<Worker>,
    no_review: bool,
}

fn reviewer(given: &str) -> Result<Reviewer, String> {
    let (login, ask) = given.split_once('=').map_or((given, None), |(login, ask)| (login, Some(ask.to_string())));
    if login.is_empty() { Err("--reviewer needs a login".into()) } else { Ok(Reviewer { login: login.into(), ask }) }
}

impl Options {
    fn set(&mut self, flag: &str, args: &mut std::slice::Iter<'_, String>) -> Result<(), String> {
        let mut value = || args.next().filter(|value| !value.starts_with("--")).ok_or_else(|| format!("{flag} needs a value"));
        match flag {
            "--root" => self.root = PathBuf::from(value()?),
            "--check" => self.check = Some(value()?.clone()),
            "--rest" => self.rest = Some(value()?.clone()),
            "--review-model" => self.review_models.push(Worker::model(value()?)?),
            "--reviewer" => self.reviewers.push(reviewer(value()?)?),
            _ => return Err(format!("unexpected argument {flag}")),
        }
        Ok(())
    }
}

fn parse(args: &[String]) -> Result<Options, String> {
    let mut options = Options { root: PathBuf::from("."), watch: false, json: false, check: None, rest: None, reviewers: Vec::new(), review_models: Vec::new(), no_review: false };
    let mut args = args.iter();
    while let Some(flag) = args.next() {
        match flag.as_str() {
            "--watch" => options.watch = true,
            "--json" => options.json = true,
            "--no-review" => options.no_review = true,
            _ => options.set(flag, &mut args)?,
        }
    }
    if (options.reviewers.is_empty() && options.review_models.is_empty()) != options.no_review { return Err("say who reviews with --reviewer or --review-model, or that nobody does with --no-review".into()); }
    Ok(options)
}

fn check_command(custom: Option<&str>, dir: &Path) -> Result<Command, String> {
    let Some(custom) = custom else {
        if !dir.join(".deepmodebot/ci.yml").is_file() { return Err("the project has no .deepmodebot/ci.yml, so name its checks with --check".into()); }
        let mut command = Command::new(std::env::current_exe().map_err(|error| error.to_string())?);
        command.args(["gate", "ci", "run", "--cached", "--root", "."]);
        return Ok(command);
    };
    Ok(shell(custom))
}

fn run_check(custom: Option<&str>, dir: &Path) -> Result<(), String> {
    let mut command = check_command(custom, dir)?;
    let cores = available_parallelism().map_or(1, |cores| (cores.get() / 4).max(1));
    let held = take(&directory(), &Machine::this(), Kind::Landing, cores, "merge queue", |_| {}).map_err(|error| error.to_string())?;
    held.give_to(&mut command).map_err(|error| error.to_string())?;
    let output = command.current_dir(dir).stdin(Stdio::null()).output().map_err(|error| format!("cannot start the checks: {error}"))?;
    if output.status.success() { return Ok(()); }
    Err(format!("{}{}", String::from_utf8_lossy(&output.stdout), String::from_utf8_lossy(&output.stderr)))
}

fn first_line(text: &str) -> &str { text.lines().next().unwrap_or("") }

fn tell(report: &Report, as_json: bool) -> Result<(), String> {
    if as_json {
        println!("{}", serde_json::to_string(report).map_err(|error| error.to_string())?);
        return Ok(());
    }
    for id in &report.landed { println!("{id}: landed"); }
    for id in &report.undone { println!("{id}: undone, because it broke the trunk"); }
    for (id, why) in &report.sent_back { println!("{id}: sent back, {}", first_line(why)); }
    for (id, what) in &report.waiting { println!("{id}: waits, {}", first_line(what)); }
    if let Some(broken) = &report.trunk_broken { println!("The trunk fails its own checks. Its repair is now a job on the board.\n{broken}"); }
    Ok(())
}

fn land(options: &Options) -> Result<ExitCode, String> {
    let mut board = Board::open(&options.root)?;
    // Later this would look like a trunk that fails its own checks.
    check_command(options.check.as_deref(), board.root())?;
    let host = GitHub::open(board.root(), options.reviewers.clone())?;
    let check = |dir: &Path| run_check(options.check.as_deref(), dir);
    let rest = |dir: &Path| run_check(options.rest.as_deref(), dir);
    let models = ModelReview::new(board.root(), options.review_models.clone());
    let review = |job: &Job, head: &str, trunk: &str| models.review(job, head, trunk);
    let mut queue = Queue::open(&mut board, &host, &check)?.trusting_the_host(options.rest.is_some().then_some(&rest))
        .reviewed_by((!options.review_models.is_empty()).then_some(&review));
    let mut last = None;
    loop {
        let report = queue.pass()?;
        if last.as_ref() != Some(&report) { tell(&report, options.json)?; }
        if !options.watch { return Ok(if report.trunk_broken.is_some() { ExitCode::FAILURE } else { ExitCode::SUCCESS }); }
        if settled(&queue.jobs()?) { return Ok(ExitCode::SUCCESS); }
        last = Some(report);
        sleep(LOOK_EVERY);
    }
}

pub fn run_cli(args: &[String]) -> ExitCode {
    if args.iter().any(|arg| matches!(arg.as_str(), "--help" | "-h")) {
        println!("{USAGE}");
        return ExitCode::SUCCESS;
    }
    let options = match parse(args) {
        Ok(options) => options,
        Err(error) => { eprintln!("land: {error}\n{USAGE}"); return ExitCode::from(2); }
    };
    land(&options).unwrap_or_else(|error| { eprintln!("land: {error}"); ExitCode::FAILURE })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn given(args: &[&str]) -> Result<Options, String> { parse(&args.iter().map(|arg| arg.to_string()).collect::<Vec<_>>()) }

    #[test]
    fn a_project_that_names_no_checks_is_told_at_once() {
        let root = std::env::temp_dir().join(format!("dmb-land-{}", dmb_core::crypto::random_hex(6)));
        std::fs::create_dir_all(&root).unwrap();
        assert!(dmb_core::git::git(&root, &["init", "-q"]).code == 0);
        let mut options = given(&["--no-review"]).unwrap_or_else(|error| panic!("{error}"));
        options.root = root.clone();
        assert!(land(&options).unwrap_err().contains("--check"));
        std::fs::remove_dir_all(&root).unwrap();
    }

    #[test]
    fn merging_without_a_review_has_to_be_said() {
        assert!(given(&["--watch"]).is_err());
        assert!(given(&["--no-review", "--reviewer", "someone"]).is_err());
        assert!(given(&["--no-review", "--review-model", "a/b"]).is_err());
        assert!(given(&["--review-model", "b"]).is_err());
        assert!(given(&["--review-model", "a/b", "--reviewer", "someone"]).is_ok_and(|options| options.review_models.len() == 1));
        assert!(given(&["--no-review"]).is_ok_and(|options| options.reviewers.is_empty()));
        let options = given(&["--reviewer", "bot=@bot review", "--reviewer", "other"]).unwrap_or_else(|error| panic!("{error}"));
        let asks: Vec<_> = options.reviewers.iter().map(|reviewer| (reviewer.login.as_str(), reviewer.ask.as_deref())).collect();
        assert_eq!(asks, [("bot", Some("@bot review")), ("other", None)]);
    }
}
