//! The queue's own review of a job by an AI model, so that no merge waits for an outside account.

use std::cell::Cell;
use std::fs::{self, File};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::thread;
use std::time::{Duration, Instant};

use dmb_core::crypto::sha256_hex;
use dmb_core::leased::LeasedChild;
use dmb_core::paths::{atomic_write_bytes, ensure_scratch_dir};
use dmb_core::process::shell;
use serde::{Deserialize, Serialize};

use super::stdout;
use crate::board::plan::Job;
use crate::work::agent::{Meter, Role, Worker};

const LONGEST: Duration = Duration::from_secs(20 * 60);
/// A usage limit does not end within seconds, and every try may cost tokens.
const REST: Duration = Duration::from_secs(15 * 60);
/// A longer change goes to a file, which the reviewer reads in pieces.
const LONGEST_INLINE: usize = 200_000;

/// The last review of a job.
#[derive(Default, Serialize, Deserialize)]
struct Last {
    /// Of the change itself, so that merging the trunk into a job asks for no new review.
    change: String,
    passed: bool,
    findings: String,
}

/// A decision about a job, and what to tell its pull request if the decision is new.
pub struct Decision {
    pub result: Result<(), String>,
    pub news: Option<String>,
}

pub struct ModelReview {
    root: PathBuf,
    models: Vec<Worker>,
    tried: Cell<Option<Instant>>,
}

/// The model that answered, and what it decided.
type Answer = (String, Result<(), String>);

/// What the reviewer decided: `None` when it gave no verdict.
fn verdict(answer: &str) -> Option<Result<(), String>> {
    let (findings, last) = answer.trim().rsplit_once('\n').unwrap_or(("", answer.trim()));
    match last.trim().trim_matches(['*', '`']) {
        "VERDICT: PASS" => Some(Ok(())),
        "VERDICT: CHANGES" if !findings.trim().is_empty() => Some(Err(findings.trim().into())),
        _ => None,
    }
}

fn sent_back(findings: &str) -> String {
    format!("the review asks for changes. Fix each finding. If one is wrong, say why in a commit message, with git commit --allow-empty if nothing else changes: the next review reads it.\n\n{findings}")
}

impl ModelReview {
    pub fn new(root: &Path, models: Vec<Worker>) -> Self { Self { root: root.into(), models, tried: Cell::new(None) } }

    /// Reviews what the job changes on the trunk. The same change is never reviewed twice. An error means
    /// that nobody could review it now.
    pub fn review(&self, job: &Job, head: &str, trunk: &str) -> Result<Decision, String> {
        self.review_with(job, head, trunk, &|folder, task| self.ask(job, folder, task))
    }

    fn review_with(&self, job: &Job, head: &str, trunk: &str, ask: &dyn Fn(&Path, &str) -> Result<Answer, String>) -> Result<Decision, String> {
        let text = |error: std::io::Error| format!("cannot review it: {error}");
        let range = format!("{trunk}...{head}");
        let diff = stdout(&self.root, &["diff", "--no-ext-diff", &range, "--", ".", ":(exclude).deepmodebot/sim/shards"])?;
        let messages = stdout(&self.root, &["log", "--reverse", "--no-merges", "--format=%B", &format!("{trunk}..{head}")])?;
        let folder = ensure_scratch_dir(&self.root).map_err(text)?.join("reviews");
        fs::create_dir_all(&folder).map_err(text)?;
        let record = folder.join(format!("{}.json", job.id));
        let last: Last = fs::read(&record).ok().and_then(|bytes| serde_json::from_slice(&bytes).ok()).unwrap_or_default();
        let change = sha256_hex(format!("{messages}\0{diff}").as_bytes());
        if last.change == change {
            return Ok(Decision { result: if last.passed { Ok(()) } else { Err(sent_back(&last.findings)) }, news: None });
        }
        if self.tried.get().is_some_and(|at| at.elapsed() < REST) { return Err("no model can review now, the next try comes later".into()); }

        let mut task = format!("Job {}: {}\n{}\n\nIts commit messages:\n{messages}\n", job.id, job.title, job.details);
        if !last.findings.is_empty() {
            task += &format!("\nAn earlier review asked for the changes below. Check that each one is fixed or that a commit message shows why it is wrong. Add a new finding only if it is serious.\n{}\n", last.findings);
        }
        if diff.len() > LONGEST_INLINE {
            let file = folder.join(format!("{}.diff", job.id));
            fs::write(&file, &diff).map_err(text)?;
            task += &format!("\nThe change is long. Read all of it in {}\n", file.display());
        } else {
            task += &format!("\nThe change:\n{diff}\n");
        }
        let (model, result) = ask(&folder, &task)?;
        let findings = result.as_ref().err().cloned().unwrap_or_default();
        let bytes = serde_json::to_vec(&Last { change, passed: result.is_ok(), findings: findings.clone() }).map_err(|error| error.to_string())?;
        atomic_write_bytes(&record, &bytes).map_err(|error| format!("cannot keep the review: {error}"))?;
        let news = format!("Review of {head} by {model}: {}", if result.is_ok() { "nothing to change." } else { findings.as_str() });
        Ok(Decision { result: result.map_err(|findings| sent_back(&findings)), news: Some(news) })
    }

    /// The answer of the first model that gives a verdict.
    fn ask(&self, job: &Job, folder: &Path, task: &str) -> Result<Answer, String> {
        for model in &self.models {
            match self.answer_of(model, job, folder, task) {
                Ok(answer) => match verdict(&answer) {
                    Some(result) => {
                        self.tried.set(None);
                        return Ok((model.name().into(), result));
                    }
                    None => eprintln!("land: {} gave no verdict on {}", model.name(), job.id),
                },
                Err(error) => eprintln!("land: {} cannot review {}: {error}", model.name(), job.id),
            }
        }
        self.tried.set(Some(Instant::now()));
        Err("no model can review now, the next try comes later".into())
    }

    fn answer_of(&self, model: &Worker, job: &Job, folder: &Path, task: &str) -> Result<String, String> {
        let text = |error: std::io::Error| error.to_string();
        let sessions = folder.join(format!("{}.sessions", job.id));
        let _ = fs::remove_dir_all(&sessions);
        let command = model.command(Role::Review, folder, &sessions).map_err(text)?;
        let (answer, errors) = (folder.join(format!("{}.txt", job.id)), folder.join(format!("{}.log", job.id)));
        let (out, err) = (File::create(&answer).map_err(text)?, File::create(&errors).map_err(text)?);
        let lock = File::create(folder.join("reviewer.lock")).map_err(text)?;
        let place = Path::new(&job.worktree);
        let mut agent = LeasedChild::spawn(&lock, shell(&command), |cmd| {
            cmd.current_dir(if place.is_dir() { place } else { &self.root }).stdin(Stdio::piped()).stdout(out).stderr(err);
        }).map_err(text)?;
        if let Some(mut stdin) = agent.take_stdin() {
            // A reviewer that ends at once closes its input. Its exit status says more than this error.
            let _ = stdin.write_all(task.as_bytes());
        }
        let started = Instant::now();
        let status = loop {
            if let Some(status) = agent.try_wait().map_err(text)? { break status; }
            if started.elapsed() > LONGEST { return Err("it took too long".into()); }
            thread::sleep(Duration::from_millis(250));
        };
        drop(agent);
        let spent = Meter::default().read(&sessions);
        eprintln!("land: {} read {} with {} thousand tokens in {} steps", model.name(), job.id, spent.tokens / 1_000, spent.steps);
        let answer = String::from_utf8_lossy(&fs::read(&answer).map_err(text)?).into_owned();
        if status.success() { return Ok(answer); }
        let log = String::from_utf8_lossy(&fs::read(&errors).map_err(text)?).into_owned();
        let last = |text: &str| text.lines().rev().find(|line| !line.trim().is_empty()).unwrap_or("").to_string();
        Err(format!("{status} {}", if log.trim().is_empty() { last(&answer) } else { last(&log) }))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_change_is_reviewed_once_and_the_next_review_knows_the_last_findings() {
        let root = std::env::temp_dir().join(format!("dmb-review-{}", dmb_core::crypto::random_hex(6)));
        fs::create_dir_all(&root).unwrap();
        let run = |args: &[&str]| stdout(&root, &[&["-c", "user.name=t", "-c", "user.email=t@example.com"], args].concat()).unwrap();
        let commit = |file: &str, message: &str| {
            fs::write(root.join(file), message).unwrap();
            run(&["add", file]);
            run(&["commit", "-qm", message]);
            run(&["rev-parse", "HEAD"])
        };
        run(&["init", "-q", "-b", "main"]);
        let trunk = commit("start", "start");
        run(&["checkout", "-q", "-b", "job/one"]);
        let head = commit("work", "the work");

        let review = ModelReview::new(&root, Vec::new());
        let job = Job { id: "one".into(), title: "One".into(), ..Job::default() };
        let asked = std::cell::RefCell::new(Vec::new());
        let look = |head: &str, trunk: &str, result: Result<(), String>| {
            review.review_with(&job, head, trunk, &|_, task| { asked.borrow_mut().push(task.to_string()); Ok(("a/b".into(), result.clone())) }).unwrap()
        };
        let first = look(&head, &trunk, Err("work:1 is wrong".into()));
        assert!(first.result.unwrap_err().contains("work:1 is wrong") && first.news.unwrap().contains("a/b: work:1 is wrong"));
        assert!(asked.borrow()[0].contains("+the work") && !asked.borrow()[0].contains("earlier review"));
        let same = look(&head, &trunk, Ok(()));
        assert!(same.result.is_err() && same.news.is_none(), "the same change cannot pass by asking again");

        run(&["commit", "-q", "--allow-empty", "-m", "It is right, because of this."]);
        let explained = run(&["rev-parse", "HEAD"]);
        assert!(look(&explained, &trunk, Ok(())).result.is_ok());
        assert!(asked.borrow()[1].contains("work:1 is wrong") && asked.borrow()[1].contains("because of this"));

        run(&["checkout", "-q", "main"]);
        let trunk = commit("other", "other");
        run(&["checkout", "-q", "job/one"]);
        run(&["merge", "-q", "--no-edit", "main"]);
        assert!(look(&run(&["rev-parse", "HEAD"]), &trunk, Err("again".into())).result.is_ok());
        assert_eq!(asked.borrow().len(), 2, "merging the trunk in asks for no new review");
        fs::remove_dir_all(&root).unwrap();
    }

    #[test]
    fn only_a_clear_last_line_is_a_verdict() {
        assert_eq!(verdict("Looks fine.\n\n**VERDICT: PASS**\n"), Some(Ok(())));
        assert_eq!(verdict("VERDICT: PASS"), Some(Ok(())));
        assert_eq!(verdict("- a.rs:3 divides by zero\nVERDICT: CHANGES"), Some(Err("- a.rs:3 divides by zero".into())));
        for unclear in ["", "usage limit reached", "VERDICT: CHANGES", "VERDICT: PASS\nor maybe not", "I would say VERDICT: PASS"] {
            assert_eq!(verdict(unclear), None, "{unclear}");
        }
    }
}
