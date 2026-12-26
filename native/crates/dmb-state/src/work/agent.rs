//! The AI workers that `dmb work` can start, and what they use.

use std::fs;
use std::path::Path;

use serde_json::Value;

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
const LEAN: &str = "--no-title --auto-approve --wait-async --no-skills --no-rules --no-lsp --no-extensions --no-tools --tools";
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

/// What the sessions in this folder have used so far. Text that was sent again counts each time.
pub fn used(sessions: &Path) -> Use {
    let mut sum = Use::default();
    for entry in fs::read_dir(sessions).into_iter().flatten().flatten() {
        let path = entry.path();
        if path.is_dir() {
            let inner = used(&path);
            sum = Use { tokens: sum.tokens + inner.tokens, steps: sum.steps + inner.steps };
        } else if path.extension().is_some_and(|kind| kind == "jsonl") {
            let text = fs::read(&path).unwrap_or_default();
            for line in text.split(|byte| *byte == b'\n') {
                let Some(spent) = serde_json::from_slice::<Value>(line).ok().and_then(|line| line.pointer("/message/usage").cloned()) else { continue };
                sum.steps += 1;
                sum.tokens += ["input", "cacheRead", "cacheWrite", "output"].iter().filter_map(|kind| spent[kind].as_u64()).sum::<u64>();
            }
        }
    }
    sum
}

#[cfg(test)]
mod tests {
    use super::*;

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
