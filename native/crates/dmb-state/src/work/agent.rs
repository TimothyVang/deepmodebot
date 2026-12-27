//! The AI workers that `dmb work` can start, and what they use.

use std::collections::HashMap;
use std::fs;
use std::io::{BufRead, BufReader, Seek, SeekFrom};
use std::path::{Path, PathBuf};

use serde::Deserialize;

/// How a worker is started.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Worker {
    Command(String),
    /// omp with this model and nothing a job does not need.
    Model(String),
}

/// What a model is started for.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Role { Build, Review }

/// Every step sends the whole conversation again, so what a worker starts with is paid for at each one.
const LEAN: &str = "--offline --no-title --auto-approve --wait-async --no-skills --no-rules --no-lsp --no-extensions --no-tools --tools";
const PROMPT: &str = "You are a careful software engineer who works alone in a Git worktree. Every step sends the whole conversation again: do several things in one step, read only the lines you need and keep the output of commands short.";
const REVIEW: &str = "You review one change before it is merged without any person looking at it. Look for what is really wrong: wrong results, lost data, security holes, races, broken callers, weakened tests, and parts of the job that are missing. Check a suspicion in the code before you report it, several places in one step. Leave out style, taste and what might matter one day. Write one line per finding: path:line, what goes wrong, and when. Write nothing about what is right. End with a line that says only VERDICT: PASS or, if there is a finding, VERDICT: CHANGES";
/// Makes omp sum up its conversation early.
const SETTINGS: &str = "compaction:\n  enabled: true\n  thresholdTokens: 60000\n";
const SETTINGS_FILE: &str = "omp.yml";

/// A path that the shell takes as it is.
fn quoted(path: &Path) -> String {
    if cfg!(windows) { format!("\"{}\"", path.display()) } else { format!("'{}'", path.display().to_string().replace('\'', r"'\''")) }
}

impl Role {
    fn tools(self) -> &'static str { match self { Self::Build => "read,bash,edit,write,grep", Self::Review => "read,grep" } }
    fn prompt(self) -> &'static str { match self { Self::Build => PROMPT, Self::Review => REVIEW } }
}

impl Worker {
    /// From the option that names it, `--model` or `--agent`.
    pub fn given(flag: &str, value: &str) -> Result<Self, String> {
        if flag == "--model" { return Self::model(value); }
        if value.trim().is_empty() { Err("--agent needs a command".into()) } else { Ok(Self::Command(value.into())) }
    }

    pub fn model(name: &str) -> Result<Self, String> {
        let plain = |c: char| c.is_ascii_alphanumeric() || "/:._-@".contains(c);
        if !name.starts_with('-') && name.contains('/') && name.chars().all(plain) { Ok(Self::Model(name.into())) } else { Err(format!("{name} is not a PROVIDER/MODEL")) }
    }

    pub fn name(&self) -> &str { match self { Self::Command(name) | Self::Model(name) => name } }

    /// The command line. `sessions` is where omp writes down what this try uses.
    pub fn command(&self, role: Role, logs: &Path, sessions: &Path) -> std::io::Result<String> {
        let model = match self { Self::Command(command) => return Ok(command.clone()), Self::Model(model) => model };
        fs::create_dir_all(sessions)?;
        let settings = logs.join(SETTINGS_FILE);
        fs::write(&settings, SETTINGS)?;
        Ok(format!("omp -p {LEAN} {} --model {model} --config {} --session-dir {} --system-prompt \"{}\"", role.tools(), quoted(&settings), quoted(sessions), role.prompt()))
    }
}

/// The place of the worker for a job that failed this often. The first one is meant to be the
/// cheapest. Those in `resting` could not work just now and are passed over, unless all rest.
pub fn choose(count: usize, failed: u32, resting: &[usize]) -> usize {
    let able: Vec<usize> = (0..count).filter(|at| !resting.contains(at)).collect();
    able.get((failed as usize).min(able.len().saturating_sub(1))).copied().unwrap_or(0)
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Use {
    pub tokens: u64,
    pub steps: u64,
}

#[derive(Deserialize)]
struct Entry { message: Message }

#[derive(Deserialize)]
struct Message { usage: Usage }

#[derive(Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
struct Usage { input: u64, output: u64, cache_read: u64, cache_write: u64 }

#[derive(Default)]
struct Transcript {
    offset: u64,
    spent: Use,
}

impl Transcript {
    fn update(&mut self, path: &Path, size: u64, line: &mut Vec<u8>) -> std::io::Result<Use> {
        if size < self.offset { *self = Self::default(); }
        if size == self.offset { return Ok(self.spent); }
        let mut file = fs::File::open(path)?;
        file.seek(SeekFrom::Start(self.offset))?;
        let mut reader = BufReader::new(file);
        loop {
            line.clear();
            let bytes = reader.read_until(b'\n', line)?;
            if bytes == 0 { return Ok(self.spent); }
            let mut total = self.spent;
            if let Ok(entry) = serde_json::from_slice::<Entry>(line) {
                let u = entry.message.usage;
                total.steps += 1;
                total.tokens += u.input + u.output + u.cache_read + u.cache_write;
            }
            // A writer can be halfway through a record. Only advance past a newline.
            if !line.ends_with(b"\n") { return Ok(total); }
            self.spent = total;
            self.offset += bytes as u64;
        }
    }
}

/// One try has its own directory of append-only omp sessions.
#[derive(Default)]
pub struct Meter {
    files: HashMap<PathBuf, Transcript>,
    line: Vec<u8>,
}

impl Meter {
    pub fn read(&mut self, sessions: &Path) -> Use {
        let mut sum = Use::default();
        for entry in fs::read_dir(sessions).into_iter().flatten().flatten() {
            let Ok(meta) = entry.metadata() else { continue };
            let path = entry.path();
            let spent = if meta.is_dir() {
                self.read(&path)
            } else if path.extension().is_some_and(|kind| kind == "jsonl") {
                let mut file = self.files.remove(&path).unwrap_or_default();
                let total = file.update(&path, meta.len(), &mut self.line).unwrap_or(file.spent);
                self.files.insert(path, file);
                total
            } else { continue };
            sum.steps += spent.steps;
            sum.tokens += spent.tokens;
        }
        sum
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_partial_record_is_counted_once_even_across_multiple_budget_checks() {
        use std::io::Write;
        let root = std::env::temp_dir().join(format!("dmb-meter-{}", dmb_core::crypto::random_hex(6)));
        fs::create_dir_all(root.join("nested")).unwrap();
        let path = root.join("nested/a.jsonl");
        let record = r#"{"message":{"usage":{"input":2,"output":3,"cacheRead":5,"cacheWrite":7}}}"#;
        fs::write(&path, format!("{{}}\n{record}\n{}", &record[..20])).unwrap();
        let mut meter = Meter::default();
        assert_eq!(meter.read(&root), Use { steps: 1, tokens: 17 });
        let append = |part: &str| fs::OpenOptions::new().append(true).open(&path).unwrap().write_all(part.as_bytes()).unwrap();
        append(&record[20..]);
        assert_eq!(meter.read(&root), Use { steps: 2, tokens: 34 });
        append("\n");
        fs::write(root.join("b.jsonl"), format!("{record}\n")).unwrap();
        assert_eq!(meter.read(&root), Use { steps: 3, tokens: 51 });
        assert_eq!(meter.read(&root), Use { steps: 3, tokens: 51 });
        fs::write(&path, "").unwrap();
        assert_eq!(meter.read(&root), Use { steps: 1, tokens: 17 });
        fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn a_dearer_worker_comes_only_after_a_failure_or_when_the_cheap_one_cannot_work() {
        for (failed, resting, chosen) in [(0, vec![], 0), (1, vec![], 1), (9, vec![], 2), (0, vec![0], 1), (1, vec![0], 2), (9, vec![2], 1), (4, vec![0, 1, 2], 0)] {
            assert_eq!(choose(3, failed, &resting), chosen, "{failed} {resting:?}");
        }
    }

    #[test]
    fn the_shell_takes_a_path_as_it_is() {
        let name = if cfg!(windows) { "a & b (c)" } else { "it's $(echo no) `echo no` $HOME" };
        let output = dmb_core::process::shell(&format!("echo {}", quoted(Path::new(name)))).output().unwrap();
        assert_eq!(String::from_utf8_lossy(&output.stdout).trim().trim_matches('"'), name);
    }

    #[test]
    fn a_model_name_cannot_smuggle_in_a_command() {
        for name in ["", "sonnet", "a/b & del", "a/b\"", "-a/b", "a/$(b)"] { assert!(Worker::model(name).is_err(), "{name}"); }
        assert!(Worker::model("openrouter/vendor/model-1.5@route:high").is_ok());
    }
}
