//! Result-driven guard. Session sidecars contain categories and digests, never prompts,
//! commands, account names, tool output, or model-authored assertions of success.
use dmb_core::{
    crypto::{hmac_sha256_hex, random_hex, sha256_hex},
    paths::atomic_write_bytes,
};
use dmb_state::spec_rubric::{evaluate_board, resolve_slug};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::{collections::BTreeMap, fs, io, path::Path};

#[derive(Default, Serialize, Deserialize)]
struct Investigation {
    objective: String,
    #[serde(skip)]
    key: Vec<u8>,
    reported_accounts: Vec<String>,
    ambiguous_account: bool,
    user_visible: bool,
    expected_account: Option<String>,
    confirmed_account: bool,
    capabilities: bool,
    contradiction: bool,
    integration: bool,
    outcome_required: bool,
    blocked: bool,
    revision: u32,
    attempts: BTreeMap<String, Attempt>,
    questions: BTreeMap<String, u32>,
    results: Vec<String>,
}

#[derive(Default, Serialize, Deserialize)]
struct Attempt {
    stalls: u8,
    observation: String,
    hypothesis: Option<Hypothesis>,
    alternative: bool,
    challenger: Option<String>,
    target: Option<String>,
}

#[derive(Serialize, Deserialize)]
enum Hypothesis {
    WrongAccount,
    AuthenticationRequired,
    InterfaceCannotSeeTarget,
    ExecutionFailure,
    UnchangedReadback,
}

pub(crate) enum Event<'a> {
    Prompt(&'a str),
    Before(&'a str, &'a Value),
    After(&'a str, &'a Value, &'a Value),
    Stop,
}

pub(crate) struct Denial {
    pub reason: String,
    pub pause: bool,
}

impl Denial {
    pub fn stop_response(self) -> Value {
        if self.pause {
            json!({"continue":false,"stopReason":self.reason})
        } else {
            json!({"decision":"block","reason":self.reason})
        }
    }
}

fn deny(reason: impl Into<String>) -> Option<Denial> {
    Some(Denial {
        reason: reason.into(),
        pause: false,
    })
}

fn digest(s: &str) -> String {
    sha256_hex(s.as_bytes())[..24].to_owned()
}

fn contains_any(s: &str, words: &[&str]) -> bool {
    words.iter().any(|w| s.contains(w))
}

fn fingerprint(key: &[u8], text: &str) -> String {
    hmac_sha256_hex(key, text.as_bytes())[..24].to_owned()
}

fn observed_account(output: &str, key: &[u8]) -> Option<String> {
    if output.starts_with('{') {
        let fields: Value = serde_json::from_str(output).ok()?;
        return account(fields["account"].as_str()?, key);
    }
    let identity = output
        .split_once("signed in as ")
        .map_or(output, |(_, rest)| {
            rest.split_whitespace().next().unwrap_or_default()
        });
    if identity.contains(char::is_whitespace) || identity.contains(['[', ']', '<', '>', ':']) {
        return None;
    }
    account(identity, key)
}

fn account(text: &str, key: &[u8]) -> Option<String> {
    text.split(|c: char| !c.is_ascii_alphanumeric() && !".+-_@".contains(c))
        .find(|s| {
            s.contains('@')
                && s.split_once('@')
                    .is_some_and(|(a, b)| !a.is_empty() && b.contains('.'))
        })
        .map(|s| fingerprint(key, s.trim_end_matches('.')))
}

fn question(text: &str) -> String {
    if contains_any(
        text,
        &[
            "sign in",
            "signed in",
            "log in",
            "login",
            "logged in",
            "authenticate",
        ],
    ) {
        return "authentication".into();
    }
    if contains_any(
        text,
        &[
            "which account",
            "what account",
            "which mailbox",
            "email address",
        ],
    ) {
        return "identity".into();
    }
    if contains_any(
        text,
        &[
            "which tab",
            "open the tab",
            "open the browser",
            "what browser",
            "which browser",
        ],
    ) {
        return "visibility".into();
    }
    digest(&text.split_whitespace().collect::<Vec<_>>().join(" "))
}

struct Strategy {
    key: String,
    discovery: bool,
    browser: bool,
    target: Option<String>,
}

fn strategy(tool: &str, args: &Value, secret: &[u8]) -> Strategy {
    let name = tool.to_ascii_lowercase();
    let command = ["command", "CommandLine", "code", "cmd"]
        .iter()
        .find_map(|k| args[k].as_str())
        .unwrap_or_default();
    let lower = command.to_ascii_lowercase();
    let browser = name.contains("browser")
        || contains_any(
            &lower,
            &["browser.", "browser ", "playwright ", "chrome-devtools"],
        );
    let discovery = contains_any(
        &name,
        &[
            "list_tabs",
            "list_pages",
            "targets",
            "capabilities",
            "list_tools",
            "list_resources",
        ],
    ) || contains_any(
        &lower,
        &[
            "browser.targets",
            "browser.tabs",
            "list-tabs",
            "list_tabs",
            "list-pages",
            "list-targets",
            "list tools",
        ],
    );
    let path = ["path", "file_path", "AbsolutePath", "target", "url"]
        .iter()
        .find_map(|k| args[k].as_str());
    let target = path
        .or_else(|| {
            command
                .split_whitespace()
                .skip(1)
                .find(|s| !s.starts_with('-'))
        })
        .map(|s| fingerprint(secret, s.trim_matches(['\'', '"']).trim_start_matches("./")));
    let key = if browser && discovery {
        let app = args["app"].as_str().unwrap_or(&lower);
        let channel = if contains_any(app, &["tern", "auto"]) {
            "tern"
        } else if app.contains("cdp") {
            "cdp"
        } else {
            "relay"
        };
        format!("browser:{channel}")
    } else if matches!(
        name.as_str(),
        "ask" | "askuserquestion" | "request_user_input" | "ask_user"
    ) {
        format!("ask:{}", question(&args.to_string().to_ascii_lowercase()))
    } else {
        let mut words = command.split_whitespace();
        let executable = words.next().unwrap_or_default();
        let identity = if matches!(name.as_str(), "read" | "read_file" | "view_file")
            || matches!(executable, "cat" | "type" | "Get-Content")
        {
            format!(
                "read:{}",
                path.or_else(|| words.next())
                    .unwrap_or_default()
                    .trim_matches(['\'', '"'])
                    .trim_start_matches("./")
            )
        } else if !command.is_empty() {
            command.split_whitespace().collect::<Vec<_>>().join(" ")
        } else {
            format!(
                "{name}:{}",
                path.map(str::to_owned).unwrap_or_else(|| args.to_string())
            )
        };
        fingerprint(secret, &identity)
    };
    Strategy {
        key,
        browser,
        discovery,
        target,
    }
}

fn failed(event: &Value) -> bool {
    event["hook_event_name"] == "PostToolUseFailure"
        || [
            event,
            &event["tool_response"],
            &event["details"],
            &event["toolResult"],
        ]
        .iter()
        .any(|v| {
            v["isError"] == true
                || v["is_error"] == true
                || v["success"] == false
                || (!v["error"].is_null() && v["error"] != false && v["error"] != "")
                || ["exitCode", "exit_code"]
                    .iter()
                    .any(|k| v[k].as_i64().is_some_and(|n| n != 0))
        })
}

fn observation(event: &Value) -> String {
    let value = ["tool_response", "content", "output", "toolResult"]
        .iter()
        .find_map(|k| event.get(k));
    let Some(v) = value else { return String::new() };
    if let Some(parts) = v
        .as_array()
        .filter(|a| a.first().is_some_and(|p| p["type"] == "text"))
    {
        return parts
            .iter()
            .filter_map(|p| p["text"].as_str())
            .collect::<String>()
            .trim()
            .to_ascii_lowercase();
    }
    v.as_str()
        .map_or_else(|| v.to_string(), |s| s.trim().to_owned())
        .to_ascii_lowercase()
}

impl Investigation {
    fn prompt(&mut self, prompt: &str) {
        let text = prompt.trim().to_ascii_lowercase();
        if text == "/deep cancel investigation" {
            *self = Self::default();
            return;
        }
        if self.objective.is_empty() && !text.is_empty() {
            self.objective = fingerprint(&self.key, &text);
        }
        self.user_visible |= contains_any(
            &text,
            &[
                "i see ",
                "i can see",
                "it's open",
                "it is open",
                "signed in",
                "logged in",
            ],
        );
        self.report_accounts(&text);
        if contains_any(
            &text,
            &[
                "mailbox",
                "inbox",
                "signed-in tab",
                "signed in tab",
                "browser session",
            ],
        ) {
            self.integration = true;
        }
        if self.integration
            && contains_any(
                &text,
                &[
                    "draft ",
                    "forward ",
                    "retrieve ",
                    "extract ",
                    "deliver ",
                    "create ",
                    "send ",
                ],
            )
        {
            self.outcome_required = true;
        }
    }

    fn report_accounts(&mut self, text: &str) {
        for label in ["account ", "mailbox ", "inbox for ", "signed in as "] {
            for (offset, _) in text.match_indices(label) {
                let rest = &text[offset + label.len()..];
                let Some(id) = rest
                    .split_whitespace()
                    .next()
                    .and_then(|v| account(v, &self.key))
                else {
                    continue;
                };
                if !self.reported_accounts.contains(&id) {
                    self.reported_accounts.push(id.clone());
                }
                if self.expected_account.as_ref() != Some(&id) {
                    self.ambiguous_account = self.expected_account.is_some();
                    self.confirmed_account = false;
                    self.expected_account = Some(id);
                }
                if text[..offset].split_whitespace().next_back() == Some("use") {
                    self.ambiguous_account = false;
                }
            }
        }
    }

    fn before(&mut self, s: Strategy) -> Option<Denial> {
        if s.key.starts_with("ask:") {
            if self.questions.get(&s.key) == Some(&self.revision) {
                return deny("Already asked without changed evidence. Reuse the user's observation or pause; do not repeat the question.");
            }
            if self.integration
                && self.outcome_required
                && !self.explored()
                && matches!(
                    s.key.as_str(),
                    "ask:identity" | "ask:visibility" | "ask:authentication"
                )
            {
                return deny("Before escalating, inspect available capabilities and another authorized interface. Never request credentials or bypass consent.");
            }
            self.questions.insert(s.key, self.revision);
            return None;
        }
        let a = self.attempts.get(&s.key)?;
        if a.stalls >= 2 {
            if !(a.alternative && a.challenger.is_some()) {
                return deny(format!("Stalled strategy {}. {}Test the premise on a distinct authorized interface and have an independent agent return REFUTED: <contrary observation> for this strategy. Do not repeat the same request.", s.key, self.conflict()));
            }
            self.attempts.get_mut(&s.key)?.challenger = None;
        }
        None
    }

    fn conflict(&self) -> &'static str {
        if self.ambiguous_account {
            "Conflicting account reports. Preserve both; wait for an explicit 'use account <address>' instruction before treating either as the intended identity. "
        } else if self.contradiction {
            "Tool visibility conflicts with the reported view or account. Preserve the user's observation; do not infer absence. "
        } else {
            ""
        }
    }

    fn explored(&self) -> bool {
        self.capabilities && self.attempts.values().any(|a| a.alternative)
    }

    fn challenge(&mut self, args: &Value, event: &Value, sid: &str) {
        let actor = [
            "/tool_response/agentId",
            "/details/agentId",
            "/details/results/0/id",
            "/tool_response/agent_id",
        ]
        .iter()
        .find_map(|p| event.pointer(p).and_then(Value::as_str));
        let Some(id) = actor.filter(|id| !id.is_empty() && *id != sid) else {
            return;
        };
        let answer = observation(event);
        let request = args.to_string();
        for (key, a) in &mut self.attempts {
            if a.stalls >= 2
                && request.contains(key)
                && answer
                    .split_once("refuted:")
                    .is_some_and(|(_, reason)| reason.trim().len() >= 16)
            {
                a.challenger = Some(digest(id));
            }
        }
    }

    fn replay(&mut self, event: &Value) -> bool {
        if let Some(id) = [
            "/toolCallId",
            "/tool_use_id",
            "/toolCall/id",
            "/tool_call_id",
        ]
        .iter()
        .find_map(|p| event.pointer(p).and_then(Value::as_str))
        {
            let token = digest(id);
            if self.results.contains(&token) {
                return true;
            }
            if self.results.len() == 64 {
                self.results.remove(0);
            }
            self.results.push(token);
        }
        false
    }

    fn result(&mut self, tool: &str, input: &Value, event: &Value, sid: &str) {
        if self.replay(event) {
            return;
        }
        let error = failed(event);
        if matches!(tool, "Agent" | "task" | "invoke_subagent" | "spawn_agent") {
            if !error {
                self.challenge(input, event, sid);
            }
            return;
        }
        let s = strategy(tool, input, &self.key);
        if s.key.starts_with("ask:") {
            return;
        }
        let related = s.target.is_some() && self.attempts.values().any(|a| a.target == s.target);
        if !error && !s.browser && !s.discovery && !related && !self.attempts.contains_key(&s.key) {
            return;
        }
        let output = observation(event);
        if !error && output.is_empty() {
            return;
        }
        let failure = self.classify(&s, &output, error);
        if s.browser {
            self.integration = true;
            self.contradiction |= self.user_visible && failure.is_some();
        }
        if failure.is_none() {
            self.alternative(&s);
        }
        self.record(s, &output, failure);
    }

    fn classify(&mut self, s: &Strategy, output: &str, error: bool) -> Option<Hypothesis> {
        if error {
            return Some(Hypothesis::ExecutionFailure);
        }
        if s.discovery && matches!(output, "[]" | "null" | "{}" | "no targets" | "no tabs") {
            return Some(Hypothesis::InterfaceCannotSeeTarget);
        }
        if !s.browser {
            return None;
        }
        if contains_any(
            output,
            &[
                "login required",
                "sign in to",
                "not signed in",
                "logged out",
            ],
        ) {
            self.confirmed_account = false;
            return Some(Hypothesis::AuthenticationRequired);
        }
        if let Some((expected, seen)) = self
            .expected_account
            .as_ref()
            .zip(observed_account(output, &self.key))
        {
            self.confirmed_account = *expected == seen;
            self.contradiction = !self.confirmed_account;
            if self.contradiction {
                return Some(Hypothesis::WrongAccount);
            }
        }
        None
    }

    fn alternative(&mut self, s: &Strategy) {
        self.capabilities |= s.discovery;
        for (key, other) in &mut self.attempts {
            let interface = s.browser && s.discovery && key.starts_with("browser:");
            let same_target = !s.browser && s.target.is_some() && other.target == s.target;
            if key != &s.key && (interface || same_target) {
                other.alternative = true;
            }
        }
    }

    fn record(&mut self, s: Strategy, output: &str, failure: Option<Hypothesis>) {
        let fingerprint = fingerprint(&self.key, output);
        let a = self.attempts.entry(s.key).or_default();
        a.target = s.target;
        let repeated = s.discovery
            && a.observation == fingerprint
            && matches!(a.hypothesis, None | Some(Hypothesis::UnchangedReadback));
        if failure.is_some() || repeated {
            a.hypothesis = failure.or(Some(Hypothesis::UnchangedReadback));
            a.stalls = a.stalls.saturating_add(1);
            if a.stalls >= 2 {
                a.challenger = None;
                a.alternative = false;
            }
            self.outcome_required |= s.browser || (self.integration && a.stalls >= 2);
        } else if a.observation != fingerprint || a.hypothesis.is_some() {
            a.stalls = 0;
            a.hypothesis = None;
            a.challenger = None;
            self.revision += 1;
            self.blocked = false;
        }
        a.observation = fingerprint;
    }

    fn stop(&mut self, cwd: &Path, sid: &str) -> Option<Denial> {
        if !self.outcome_required {
            if self.attempts.values().all(|a| a.stalls == 0) {
                *self = Self::default();
            }
            return None;
        }
        let root = &crate::common::resolve_project_roots(cwd)[0];
        let spec = format!("I{}", &self.objective[..self.objective.len().min(12)]);
        let board = resolve_slug(root, None, Some(sid))
            .and_then(|slug| evaluate_board(root, &slug, false).ok());
        let identity_ok =
            !self.ambiguous_account && (self.expected_account.is_none() || self.confirmed_account);
        if identity_ok
            && board.is_some_and(|b| {
                b["session_id"] == sid
                    && b["passed"] == true
                    && b["paused"] == false
                    && b["specs"].as_array().is_some_and(|rows| {
                        rows.iter()
                            .any(|r| r["id"] == spec && r["proof_kind"] == "test")
                    })
            })
        {
            *self = Self::default();
            return None;
        }
        let pause = self.blocked || !self.integration || self.explored();
        let reason = if self.blocked {
            String::new()
        } else {
            format!("{}{}No verified outcome. Bind test: spec {spec} to session {sid} and run dmb prove against the requested result, not just access or file existence. Resume on changed evidence; never claim success or repeat the blocker.",
                self.conflict(), if pause { "BLOCKED. " } else { "Inspect capabilities and an authorized alternative before escalating. " })
        };
        self.blocked = true;
        Some(Denial { reason, pause })
    }
}

pub(crate) fn dispatch(
    mark: Option<&Path>,
    cwd: &Path,
    sid: &str,
    mode: &str,
    data: &Value,
) -> Option<Denial> {
    let tool = data
        .get("tool_name")
        .or_else(|| data.get("toolName"))
        .and_then(Value::as_str)
        .unwrap_or_default();
    let input = data.get("tool_input").unwrap_or(&data["input"]);
    let event = match mode {
        "activate" | "before-agent-start" | "before_agent_start" => {
            Event::Prompt(data["prompt"].as_str()?)
        }
        "tool-call" | "tool_call" | "if-active" | "enforce" => Event::Before(tool, input),
        "post" | "tool-result" | "tool_result" => Event::After(tool, input, data),
        "stop" | "session-stop" | "session_stop" => Event::Stop,
        _ => return None,
    };
    guard(mark, cwd, sid, event)
}

pub(crate) fn guard(
    mark: Option<&Path>,
    cwd: &Path,
    sid: &str,
    event: Event<'_>,
) -> Option<Denial> {
    let parent = mark?.parent()?.join("investigations");
    if sid.is_empty() || sid == "omp-default" {
        return None;
    }
    let root = &crate::common::resolve_project_roots(cwd)[0];
    let key = digest(&format!("{}\0{sid}", root.display()));
    let path = parent.join(format!("investigation-{key}.json"));
    if !matches!(event, Event::Prompt(_)) && matches!(path.try_exists(), Ok(false)) {
        return None;
    }
    transaction(&path, cwd, sid, event).unwrap_or_else(|_| deny("Investigation state unavailable; preserve existing evidence and recover the session before continuing."))
}

fn investigation_key(path: &Path, existing: bool) -> io::Result<Vec<u8>> {
    use std::io::Write;
    if existing {
        let bytes = fs::read(path)?;
        if bytes.len() != 64 {
            return Err(io::ErrorKind::InvalidData.into());
        }
        return Ok(bytes);
    }
    // The session lock also serializes recovery from an interrupted first write.
    if path.try_exists()? {
        fs::remove_file(path)?;
    }
    let mut options = fs::File::options();
    options.create_new(true).write(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.mode(0o600);
    }
    let bytes = random_hex(32).into_bytes();
    options.open(path)?.write_all(&bytes)?;
    Ok(bytes)
}

fn transaction(path: &Path, cwd: &Path, sid: &str, event: Event<'_>) -> io::Result<Option<Denial>> {
    fs::create_dir_all(path.parent().ok_or(io::ErrorKind::InvalidInput)?)?;
    let lock = fs::File::options()
        .create(true)
        .truncate(false)
        .write(true)
        .open(path.with_extension("lock"))?;
    lock.lock()?;
    let mut state: Investigation = match fs::read(path) {
        Ok(bytes) => serde_json::from_slice(&bytes)?,
        Err(e) if e.kind() == io::ErrorKind::NotFound => Investigation::default(),
        Err(e) => return Err(e),
    };
    let keys = path
        .parent()
        .and_then(Path::parent)
        .ok_or(io::ErrorKind::InvalidInput)?
        .join("investigation-keys");
    fs::create_dir_all(&keys)?;
    let key_path = keys
        .join(path.file_stem().ok_or(io::ErrorKind::InvalidInput)?)
        .with_extension("key");
    state.key = investigation_key(&key_path, !state.objective.is_empty())?;
    let verdict = match event {
        Event::Prompt(prompt) => {
            state.prompt(prompt);
            None
        }
        Event::Before(tool, input) => {
            let s = strategy(tool, input, &state.key);
            if !s.key.starts_with("ask:") && !state.attempts.contains_key(&s.key) {
                return Ok(None);
            }
            state.before(s)
        }
        Event::After(tool, input, result) => {
            state.result(tool, input, result, sid);
            None
        }
        Event::Stop => state.stop(cwd, sid),
    };
    if state.objective.is_empty() {
        if path.try_exists()? {
            fs::remove_file(path)?;
        }
        fs::remove_file(key_path)?;
    } else {
        atomic_write_bytes(path, &serde_json::to_vec(&state)?)?;
    }
    Ok(verdict)
}
