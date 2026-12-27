//! Pull requests on GitHub, through the `gh` command that is already signed in.

use std::path::{Path, PathBuf};
use std::thread::sleep;
use std::time::Duration;

use dmb_core::git::{git, git_stdout};
use dmb_core::process::run_cmd_in;
use serde_json::Value;

use super::{Host, Pull, Verdict};
use crate::board::plan::Job;

const QUERY: &str = "query($owner:String!,$name:String!,$branch:String!){repository(owner:$owner,name:$name){pullRequests(first:1,states:OPEN,headRefName:$branch,orderBy:{field:CREATED_AT,direction:DESC}){nodes{\
number url headRefOid baseRefName mergeable isDraft body labels(first:50){nodes{name}}\
 commits(last:1){nodes{commit{statusCheckRollup{contexts(first:100){pageInfo{hasNextPage} nodes{... on CheckRun{name status conclusion databaseId detailsUrl checkSuite{workflowRun{databaseId}}} ... on StatusContext{context state targetUrl}}}}}}}\
 reviewThreads(first:100){pageInfo{hasNextPage} nodes{id isResolved comments(first:1){nodes{path line body authorAssociation author{login __typename}}}}}\
 comments(last:100){nodes{body author{login}}}\
 reviews(last:100){nodes{state body authorAssociation author{login __typename} commit{oid}}}}}}}";

/// GitHub refuses a description above 65,536 characters.
const LONGEST_TEXT: usize = 20_000;

/// Someone whose review of the exact commit a merge waits for.
#[derive(Clone, Debug)]
pub struct Reviewer {
    pub login: String,
    /// A comment that asks for a new review after a push.
    pub ask: Option<String>,
}

pub struct GitHub {
    root: PathBuf,
    owner: String,
    name: String,
    reviewers: Vec<Reviewer>,
    /// The `gh pr merge` option for a merge that this repository allows and that can be undone.
    method: &'static str,
    /// The repository has workflows, so a pull request without checks has not been checked yet.
    expects_checks: bool,
}

#[derive(Debug, PartialEq)]
enum Finding {
    Decided(Verdict),
    /// Failed checks as `(check run, workflow run, what to tell the worker)`.
    Failed(Vec<(u64, u64, String)>),
    /// Everything passed, but this reviewer has not seen the commit.
    Unreviewed(usize),
}

fn nodes<'a>(value: &'a Value, path: &str) -> &'a [Value] {
    value.pointer(path).and_then(Value::as_array).map_or(&[], Vec::as_slice)
}

fn text<'a>(value: &'a Value, path: &str) -> &'a str { value.pointer(path).and_then(Value::as_str).unwrap_or("") }

fn same_login(a: &str, b: &str) -> bool {
    let plain = |login: &str| login.trim_end_matches("[bot]").to_ascii_lowercase();
    plain(a) == plain(b)
}

fn asked(head: &str) -> String { format!("<!-- dmb-land {head} -->") }

/// Whether what this comment or review says may steer a worker: people of the project, bots and the
/// named reviewers. Anyone can comment on a public pull request.
fn trusted(entry: &Value, reviewers: &[Reviewer]) -> bool {
    matches!(text(entry, "/authorAssociation"), "OWNER" | "MEMBER" | "COLLABORATOR")
        || text(entry, "/author/__typename") == "Bot"
        || reviewers.iter().any(|reviewer| same_login(&reviewer.login, text(entry, "/author/login")))
}

/// What reviewers asked to change in this commit and have not approved since.
fn refusals(pull: &Value, head: &str, reviewers: &[Reviewer]) -> Vec<String> {
    let mut last: std::collections::BTreeMap<&str, &Value> = Default::default();
    for review in nodes(pull, "/reviews/nodes") {
        let decides = matches!(text(review, "/state"), "APPROVED" | "CHANGES_REQUESTED" | "DISMISSED");
        if decides && text(review, "/commit/oid") == head && trusted(review, reviewers) { last.insert(text(review, "/author/login"), review); }
    }
    last.into_iter().filter(|(_, review)| text(review, "/state") == "CHANGES_REQUESTED")
        .map(|(login, review)| format!("{login} asks for changes: {}", text(review, "/body"))).collect()
}

/// Open review comments that count.
fn open_findings(pull: &Value, reviewers: &[Reviewer]) -> Vec<String> {
    nodes(pull, "/reviewThreads/nodes").iter().filter(|thread| thread["isResolved"] == false).filter_map(|thread| {
        let comment = nodes(thread, "/comments/nodes").first()?;
        trusted(comment, reviewers).then(|| format!("Thread {}, {}:{} {}", text(thread, "/id"), text(comment, "/path"), comment["line"], text(comment, "/body")))
    }).collect()
}

/// What a worker has to do about the findings, for one that knows nothing about the pull request.
fn how_to_answer(pull: &Value, findings: &[String]) -> String {
    format!("open review comments on {}; fix or answer each one and resolve it. A comment that is already dealt with still has to be resolved, or the job comes back.
Answer a thread:  gh api graphql -f query='mutation($id:ID!,$body:String!){{addPullRequestReviewThreadReply(input:{{pullRequestReviewThreadId:$id,body:$body}}){{comment{{id}}}}}}' -f id=THREAD -f body='TEXT'
Resolve a thread: gh api graphql -f query='mutation($id:ID!){{resolveReviewThread(input:{{threadId:$id}}){{thread{{isResolved}}}}}}' -f id=THREAD

{}", text(pull, "/url"), findings.join("\n\n"))
}

/// Why the pull request cannot be judged by its checks and reviews yet.
fn obstacle(pull: &Value, head: &str, trunk: &str) -> Option<Verdict> {
    let pending = |what: &str| Some(Verdict::Pending(what.into()));
    if text(pull, "/headRefOid") != head { return pending("GitHub has not seen the newest commit yet"); }
    if pull["isDraft"] == true { return pending("the pull request is a draft"); }
    let held = |label: &Value| matches!(text(label, "/name").to_ascii_lowercase().as_str(), "hold" | "on hold" | "do not merge" | "do-not-merge" | "needs-human");
    if nodes(pull, "/labels/nodes").iter().any(held) { return pending("a label holds the pull request"); }
    let base = text(pull, "/baseRefName");
    if base != trunk { return Some(Verdict::Rejected(format!("its pull request goes into {base} instead of {trunk}; change its base"))); }
    // GitHub starts no checks on a conflicting pull request, so waiting for them would never end.
    match text(pull, "/mergeable") {
        "MERGEABLE" => None,
        "CONFLICTING" => Some(Verdict::Conflicts),
        _ => pending("GitHub is still working out whether it can be merged"),
    }
}

/// Checks that failed and the names of those that still run.
fn check_results(checks: &[Value]) -> (Vec<(u64, u64, String)>, Vec<&str>) {
    let (mut failed, mut running) = (Vec::new(), Vec::new());
    for check in checks {
        let modern = check["name"].is_string();
        let (name, link) = if modern { ("/name", "/detailsUrl") } else { ("/context", "/targetUrl") };
        let result = match text(check, "/status") {
            "COMPLETED" => text(check, "/conclusion"),
            _ if modern => "PENDING",
            _ => text(check, "/state"),
        };
        match result {
            "SUCCESS" | "NEUTRAL" | "SKIPPED" => {}
            "PENDING" | "EXPECTED" | "" => running.push(text(check, name)),
            _ => failed.push((check["databaseId"].as_u64().unwrap_or(0), check.pointer("/checkSuite/workflowRun/databaseId").and_then(Value::as_u64).unwrap_or(0),
                format!("the check {} failed: {}", text(check, name), text(check, link)))),
        }
    }
    (failed, running)
}

/// Whether a comment says that the review of this commit is over. Some reviewers name the commit when
/// they start and keep the state in a hidden line, which then decides.
fn tells_of_review(body: &str, head: &str) -> bool {
    const STATE: &str = "<!-- codex-review-state:v1 ";
    let Some((_, state)) = body.split_once(STATE) else { return body.contains(&head[..10]) };
    let state = state.split_once(" -->").and_then(|(state, _)| serde_json::from_str::<Value>(state).ok()).unwrap_or_default();
    text(&state, "/code_review/commit_sha") == head && text(&state, "/code_review/status") == "completed"
}

fn reviewed(pull: &Value, head: &str, reviewer: &Reviewer) -> bool {
    let theirs = |entry: &&Value| same_login(&reviewer.login, text(entry, "/author/login"));
    nodes(pull, "/reviews/nodes").iter().filter(theirs).any(|review| text(review, "/commit/oid") == head)
        || nodes(pull, "/comments/nodes").iter().filter(theirs).any(|comment| tells_of_review(text(comment, "/body"), head))
}

fn judge(pull: &Value, head: &str, trunk: &str, reviewers: &[Reviewer], expects_checks: bool) -> Finding {
    let pending = |what: &str| Finding::Decided(Verdict::Pending(what.into()));
    if let Some(verdict) = obstacle(pull, head, trunk) { return Finding::Decided(verdict); }
    let mut findings = open_findings(pull, reviewers);
    findings.extend(refusals(pull, head, reviewers));
    if !findings.is_empty() {
        return Finding::Decided(Verdict::Rejected(how_to_answer(pull, &findings)));
    }
    const CHECKS: &str = "/commits/nodes/0/commit/statusCheckRollup/contexts";
    if ["/reviewThreads", CHECKS].iter().any(|list| pull.pointer(&format!("{list}/pageInfo/hasNextPage")).is_some_and(|more| *more == true)) {
        return pending("it has more than 100 checks or review threads, which is more than this queue reads");
    }
    let checks = nodes(pull, "/commits/nodes/0/commit/statusCheckRollup/contexts/nodes");
    if checks.is_empty() && expects_checks { return pending("no check has started yet"); }
    let (failed, running) = check_results(checks);
    if !failed.is_empty() { return Finding::Failed(failed); }
    if !running.is_empty() { return pending(&format!("checks still run: {}", running.join(", "))); }
    let missing = reviewers.iter().position(|reviewer| !reviewed(pull, head, reviewer));
    missing.map_or(Finding::Decided(Verdict::Ready), Finding::Unreviewed)
}

/// GitHub works out again whether the rest of a batch can be merged each time one of it was merged. The
/// batch was combined and checked as a whole, and GitHub refuses a merge that does conflict.
fn ready_to_merge(mut pull: Value) -> Value {
    if text(&pull, "/mergeable") == "UNKNOWN" { pull["mergeable"] = "MERGEABLE".into(); }
    pull
}

fn still_ready(finding: Finding) -> Result<(), String> {
    Err(match finding {
        Finding::Decided(Verdict::Ready) => return Ok(()),
        Finding::Decided(Verdict::Pending(what) | Verdict::Rejected(what)) => format!("not merged, because meanwhile: {what}"),
        Finding::Failed(failed) => format!("not merged, because meanwhile: {}", failed.into_iter().map(|(_, _, what)| what).collect::<Vec<_>>().join("\n")),
        other => format!("not merged, because it is no longer ready: {other:?}"),
    })
}

#[derive(Debug, PartialEq)]
enum Again { Now, Later, Never }

/// When a workflow run, given as `ATTEMPT STATUS`, can start its checks again. GitHub refuses that while
/// another check of the run still goes on.
fn again(state: &str) -> Again {
    const MOST_ATTEMPTS: u64 = 4;
    match state.split_once(' ').and_then(|(attempt, status)| Some((attempt.parse::<u64>().ok()?, status))) {
        Some((attempt, status)) if attempt < MOST_ATTEMPTS => if status == "completed" { Again::Now } else { Again::Later },
        _ => Again::Never,
    }
}

fn merge_method(about: &Value) -> Option<&'static str> {
    [("squashMergeAllowed", "--squash"), ("mergeCommitAllowed", "--merge")].into_iter().find(|(allowed, _)| about[allowed] == true).map(|(_, method)| method)
}

impl GitHub {
    pub fn open(root: &Path, reviewers: Vec<Reviewer>) -> Result<Self, String> {
        let this = Self { root: root.into(), owner: String::new(), name: String::new(), reviewers, method: "", expects_checks: false };
        let about = this.gh(&["repo", "view", "--json", "nameWithOwner,squashMergeAllowed,mergeCommitAllowed"])?;
        let about: Value = serde_json::from_str(&about).map_err(|error| format!("unreadable answer from GitHub: {error}"))?;
        let (owner, name) = text(&about, "/nameWithOwner").split_once('/').ok_or("gh does not know this repository")?;
        let method = merge_method(&about).ok_or("this repository allows neither squash nor merge commits, and a rebased pull request cannot be undone as one")?;
        let expects_checks = git_stdout(root, &["ls-files", "--", ".github/workflows"]).is_some_and(|files| !files.trim().is_empty());
        Ok(Self { owner: owner.into(), name: name.into(), method, expects_checks, ..this })
    }

    fn gh(&self, args: &[&str]) -> Result<String, String> {
        let result = run_cmd_in("gh", args, &self.root);
        if result.code == 0 { Ok(result.stdout.trim().to_string()) } else { Err(format!("gh {}: {}", args[..2.min(args.len())].join(" "), result.stderr.trim())) }
    }

    fn push(&self, commit: &str, branch: &str) -> Result<(), String> {
        let result = git(&self.root, &["push", "-q", "origin", &format!("{commit}:refs/heads/{branch}")]);
        if result.code == 0 { Ok(()) } else { Err(format!("cannot push {branch}: {}", result.stderr.trim())) }
    }

    fn open_pull(&self, branch: &str) -> Result<Option<Value>, String> {
        let answer = self.gh(&["api", "graphql", "-f", &format!("query={QUERY}"), "-F", &format!("owner={}", self.owner),
            "-F", &format!("name={}", self.name), "-f", &format!("branch={branch}")])?;
        let answer: Value = serde_json::from_str(&answer).map_err(|error| format!("unreadable answer from GitHub: {error}"))?;
        Ok(nodes(&answer, "/data/repository/pullRequests/nodes").first().cloned())
    }

    /// Whether a pull request of this branch at this commit was merged into the trunk.
    fn was_merged(&self, branch: &str, head: &str, trunk: &str) -> Result<Option<u64>, String> {
        let answer = self.gh(&["pr", "list", "--head", branch, "--base", trunk, "--state", "merged", "--limit", "20", "--json", "number,headRefOid"])?;
        let merged: Vec<Value> = serde_json::from_str(&answer).map_err(|error| format!("unreadable answer from GitHub: {error}"))?;
        Ok(merged.iter().find(|pull| text(pull, "/headRefOid") == head).and_then(|pull| pull["number"].as_u64()))
    }

    fn create(&self, branch: &str, trunk: &str, title: &str, body: &str) -> Result<(), String> {
        self.gh(&["pr", "create", "--head", branch, "--base", trunk, "--title", title, "--body", body]).map(|_| ())
    }

    /// Whether the check never ran because no machine was free. Such a check is started again.
    fn restarted(&self, check: u64, run: u64) -> bool {
        let api = |path: String, jq: &str| self.gh(&["api", &format!("repos/{}/{}/{path}", self.owner, self.name), "--jq", jq]);
        let no_machine = api(format!("check-runs/{check}/annotations"), ".[].message").is_ok_and(|text| text.contains("not acquired by Runner"));
        if !no_machine { return false; }
        match api(format!("actions/runs/{run}"), "\"\\(.run_attempt) \\(.status)\"").map_or(Again::Never, |state| again(&state)) {
            Again::Now => self.gh(&["run", "rerun", &run.to_string(), "--failed"]).is_ok(),
            Again::Later => true,
            Again::Never => false,
        }
    }

    fn settle(&self, finding: Finding, pull: &Value, number: u64, head: &str) -> Result<Verdict, String> {
        match finding {
            Finding::Decided(verdict) => Ok(verdict),
            Finding::Failed(failed) => {
                let real: Vec<&str> = failed.iter().filter(|(check, run, _)| !self.restarted(*check, *run)).map(|(_, _, what)| what.as_str()).collect();
                Ok(if real.is_empty() { Verdict::Pending("no machine was free for a check, which is started again".into()) } else { Verdict::Rejected(real.join("\n")) })
            }
            Finding::Unreviewed(at) => {
                let reviewer = &self.reviewers[at];
                let mark = asked(head);
                let known = text(pull, "/body").contains(&mark) || nodes(pull, "/comments/nodes").iter().any(|comment| text(comment, "/body").contains(&mark));
                if let Some(ask) = reviewer.ask.as_ref().filter(|_| !known) {
                    self.gh(&["pr", "comment", &number.to_string(), "--body", &format!("{ask}\n\n{mark}")])?;
                }
                Ok(Verdict::Pending(format!("{} has not reviewed this commit yet", reviewer.login)))
            }
        }
    }

    /// Judges a pull request once more. The checks of the queue take many minutes, and a comment, a label
    /// or a push may have come since.
    fn look_again(&self, pull: &Pull, trunk: &str) -> Result<(), String> {
        let number = pull.number.to_string();
        let branch = self.gh(&["pr", "view", &number, "--json", "headRefName", "--jq", ".headRefName"])?;
        let now = self.open_pull(branch.trim())?.ok_or("its pull request is no longer open")?;
        still_ready(judge(&ready_to_merge(now), &pull.head, trunk, &self.reviewers, self.expects_checks))
    }

    fn merge_now(&self, number: u64, head: &str) -> Result<String, String> {
        let number = number.to_string();
        let mut problem = String::new();
        for wait in [0, 2, 5, 10, 20] {
            sleep(Duration::from_secs(wait));
            if let Err(error) = self.gh(&["pr", "merge", &number, self.method, "--match-head-commit", head]) { problem = error; }
            // Read back in any case: a merge can succeed although its answer was lost.
            let state = self.gh(&["pr", "view", &number, "--json", "state,mergeCommit", "--jq", ".state + \" \" + (.mergeCommit.oid // \"\")"])?;
            if let Some(commit) = state.strip_prefix("MERGED ").filter(|commit| !commit.is_empty()) { return Ok(commit.into()); }
        }
        Err(format!("GitHub did not merge it: {problem}"))
    }
}

impl Host for GitHub {
    fn pull(&self, job: &Job, branch: &str, head: &str, trunk: &str) -> Result<Pull, String> {
        let there = git_stdout(&self.root, &["rev-parse", "-q", "--verify", &format!("refs/remotes/origin/{branch}")]).unwrap_or_default();
        if there.trim() != head { self.push(head, branch)?; }
        let Some(pull) = self.open_pull(branch)? else {
            if let Some(number) = self.was_merged(branch, head, trunk)? {
                return Ok(Pull { number, head: head.into(), verdict: Verdict::Merged });
            }
            let commits = git_stdout(&self.root, &["log", "--reverse", "--no-merges", "--format=%B", &format!("refs/remotes/origin/{trunk}..{head}")]).unwrap_or_default();
            let commits: String = commits.trim().chars().take(LONGEST_TEXT).collect();
            let body = format!("{commits}\n\nJob `{}` of the work board.\n\n{}", job.id, asked(head));
            self.create(branch, trunk, &job.title, &body)?;
            return Ok(Pull { number: 0, head: head.into(), verdict: Verdict::Pending("its pull request was opened now".into()) });
        };
        let number = pull["number"].as_u64().ok_or("GitHub sent a pull request without a number")?;
        let finding = judge(&pull, head, trunk, &self.reviewers, self.expects_checks);
        Ok(Pull { number, head: head.into(), verdict: self.settle(finding, &pull, number, head)? })
    }

    fn merge(&self, pull: &Pull, trunk: &str) -> Result<String, String> {
        self.look_again(pull, trunk)?;
        self.merge_now(pull.number, &pull.head)
    }

    fn comment(&self, pull: &Pull, words: &str) -> Result<(), String> {
        let words: String = words.chars().take(LONGEST_TEXT).collect();
        self.gh(&["pr", "comment", &pull.number.to_string(), "--body", &words]).map(|_| ())
    }

    fn undo(&self, branch: &str, title: &str, why: &str, trunk: &str) -> Result<(), String> {
        let head = git_stdout(&self.root, &["rev-parse", "--verify", &format!("refs/heads/{branch}")]).ok_or("the undo branch is missing")?;
        let head = head.trim();
        self.push(head, branch)?;
        if self.open_pull(branch)?.is_none() { self.create(branch, trunk, title, why)?; }
        let pull = self.open_pull(branch)?.ok_or("GitHub did not open the undo pull request")?;
        self.merge_now(pull["number"].as_u64().unwrap_or(0), head).map(|_| ())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    const HEAD: &str = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";

    fn pull() -> Value {
        json!({ "number": 7, "url": "https://example.com/pull/7", "headRefOid": HEAD, "baseRefName": "main", "mergeable": "MERGEABLE", "isDraft": false, "body": "", "labels": { "nodes": [] },
            "commits": { "nodes": [{ "commit": { "statusCheckRollup": { "contexts": { "pageInfo": { "hasNextPage": false }, "nodes": [
                { "name": "test", "status": "COMPLETED", "conclusion": "SUCCESS", "databaseId": 1, "detailsUrl": "u", "checkSuite": { "workflowRun": { "databaseId": 2 } } },
                { "context": "old style", "state": "SUCCESS", "targetUrl": "v" }] } } } }] },
            "reviewThreads": { "pageInfo": { "hasNextPage": false }, "nodes": [] }, "comments": { "nodes": [] },
            "reviews": { "nodes": [{ "author": { "login": "reviewer" }, "commit": { "oid": HEAD } }] } })
    }

    fn changed(path: &str, value: Value) -> Value {
        let mut pull = pull();
        *pull.pointer_mut(path).unwrap() = value;
        pull
    }

    fn seen(pull: &Value) -> Finding {
        judge(pull, HEAD, "main", &[Reviewer { login: "Reviewer[bot]".into(), ask: None }], true)
    }

    fn thread(resolved: bool, association: &str, kind: &str, login: &str) -> Value {
        json!([{ "id": "T1", "isResolved": resolved, "comments": { "nodes": [{ "path": "a.rs", "line": 3, "body": "broken", "authorAssociation": association, "author": { "login": login, "__typename": kind } }] } }])
    }

    #[test]
    fn a_check_without_a_machine_waits_for_the_rest_of_its_run() {
        assert_eq!(again("1 in_progress"), Again::Later);
        assert_eq!(again("1 completed"), Again::Now);
        assert_eq!(again("4 completed"), Again::Never);
        assert_eq!(again(""), Again::Never);
    }

    #[test]
    fn only_a_checked_reviewed_and_mergeable_commit_is_ready() {
        assert_eq!(seen(&pull()), Finding::Decided(Verdict::Ready));
        for (path, value) in [
            ("/headRefOid", json!("b")), ("/isDraft", json!(true)), ("/mergeable", json!("UNKNOWN")),
            ("/labels/nodes", json!([{ "name": "Hold" }])),
            ("/commits/nodes/0/commit/statusCheckRollup", json!(null)),
            ("/commits/nodes/0/commit/statusCheckRollup/contexts/nodes/0/status", json!("IN_PROGRESS")),
            ("/commits/nodes/0/commit/statusCheckRollup/contexts/nodes/1/state", json!("PENDING")),
            ("/commits/nodes/0/commit/statusCheckRollup/contexts/pageInfo/hasNextPage", json!(true)),
            ("/reviewThreads/pageInfo/hasNextPage", json!(true)),
        ] {
            assert!(matches!(seen(&changed(path, value)), Finding::Decided(Verdict::Pending(_))), "{path}");
        }
        assert_eq!(seen(&changed("/mergeable", json!("CONFLICTING"))), Finding::Decided(Verdict::Conflicts));
        assert!(matches!(seen(&changed("/baseRefName", json!("release"))), Finding::Decided(Verdict::Rejected(_))));
        assert_eq!(seen(&changed("/reviews/nodes/0/commit/oid", json!("older"))), Finding::Unreviewed(0));
        let failed = seen(&changed("/commits/nodes/0/commit/statusCheckRollup/contexts/nodes/0/conclusion", json!("CANCELLED")));
        assert_eq!(failed, Finding::Failed(vec![(1, 2, "the check test failed: u".into())]));
    }

    #[test]
    fn a_review_that_has_only_started_is_no_review() {
        let comment = |body: String| {
            let mut pull = changed("/reviews/nodes", json!([]));
            pull["comments"]["nodes"] = json!([{ "body": body, "author": { "login": "reviewer" } }]);
            seen(&pull)
        };
        let state = |commit: &str, status: &str| format!("<!-- codex-review-state:v1 {{\"code_review\":{{\"commit_sha\":\"{commit}\",\"status\":\"{status}\"}}}} -->\nCode Review of `{HEAD}`");
        assert_eq!(comment(state(HEAD, "in_progress")), Finding::Unreviewed(0));
        assert_eq!(comment(state("older", "completed")), Finding::Unreviewed(0));
        assert_eq!(comment(format!("<!-- codex-review-state:v1 unreadable\n{HEAD}")), Finding::Unreviewed(0));
        assert_eq!(comment(state(HEAD, "completed")), Finding::Decided(Verdict::Ready));
        assert_eq!(comment(format!("No problems in {HEAD}.")), Finding::Decided(Verdict::Ready));
    }

    #[test]
    fn what_comes_up_during_the_checks_stops_the_merge() {
        assert_eq!(still_ready(seen(&pull())), Ok(()));
        assert_eq!(still_ready(seen(&ready_to_merge(changed("/mergeable", json!("UNKNOWN"))))), Ok(()));
        assert!(still_ready(seen(&ready_to_merge(changed("/mergeable", json!("CONFLICTING"))))).is_err());
        let late = still_ready(seen(&changed("/reviewThreads/nodes", thread(false, "NONE", "Bot", "reviewer")))).unwrap_err();
        assert!(late.contains("a.rs:3 broken"), "{late}");
        assert!(still_ready(seen(&changed("/labels/nodes", json!([{ "name": "Hold" }])))).is_err());
        assert!(still_ready(seen(&changed("/reviews/nodes", json!([])))).is_err());
        assert!(still_ready(seen(&changed("/baseRefName", json!("side")))).unwrap_err().contains("side instead of main"));
        assert!(still_ready(seen(&changed("/commits/nodes/0/commit/statusCheckRollup/contexts/nodes/0/conclusion", json!("FAILURE")))).is_err());
    }

    #[test]
    fn a_reviewer_who_asks_for_changes_blocks_until_they_approve() {
        let review = |state: &str, commit: &str, association: &str| json!({ "state": state, "body": "rename it", "authorAssociation": association, "author": { "login": "reviewer", "__typename": "User" }, "commit": { "oid": commit } });
        let given = |reviews: Vec<Value>| judge(&changed("/reviews/nodes", json!(reviews)), HEAD, "main", &[], true);
        let Finding::Decided(Verdict::Rejected(why)) = given(vec![review("CHANGES_REQUESTED", HEAD, "OWNER")]) else { panic!("not blocked") };
        assert!(why.contains("reviewer asks for changes: rename it"), "{why}");
        for reviews in [
            vec![review("CHANGES_REQUESTED", HEAD, "OWNER"), review("APPROVED", HEAD, "OWNER")],
            vec![review("CHANGES_REQUESTED", "older", "OWNER")],
            vec![review("CHANGES_REQUESTED", HEAD, "NONE")],
        ] {
            assert_eq!(given(reviews), Finding::Decided(Verdict::Ready));
        }
    }

    #[test]
    fn a_merge_uses_a_method_the_repository_allows_and_can_undo() {
        for (squash, merge, method) in [(true, true, Some("--squash")), (false, true, Some("--merge")), (false, false, None)] {
            assert_eq!(merge_method(&json!({ "squashMergeAllowed": squash, "mergeCommitAllowed": merge })), method);
        }
    }

    #[test]
    fn open_comments_of_the_project_send_a_job_back_and_those_of_strangers_do_not() {
        for (association, kind, login) in [("OWNER", "User", "me"), ("NONE", "Bot", "robot"), ("NONE", "User", "reviewer")] {
            let Finding::Decided(Verdict::Rejected(why)) = seen(&changed("/reviewThreads/nodes", thread(false, association, kind, login))) else { panic!("{login}") };
            for part in ["a.rs:3 broken", "https://example.com/pull/7", "Thread T1", "resolveReviewThread(input:{threadId:$id})"] { assert!(why.contains(part), "{part}: {why}"); }
        }
        assert_eq!(seen(&changed("/reviewThreads/nodes", thread(true, "OWNER", "User", "me"))), Finding::Decided(Verdict::Ready));
        assert_eq!(seen(&changed("/reviewThreads/nodes", thread(false, "NONE", "User", "stranger"))), Finding::Decided(Verdict::Ready));
    }
}
