use crate::cli::run_cmd_limited;
use serde_json::Value;
use std::collections::BTreeMap;
use std::path::Path;

#[derive(Debug, Clone)]
pub(super) struct DeliveryTarget {
    repo: String,
    owner: String,
    head: String,
    base: String,
    workflow: String,
}

fn valid_branch(s: &str) -> bool {
    !s.is_empty()
        && !s.starts_with('-')
        && !s.starts_with('/')
        && !s.ends_with('/')
        && !s.ends_with('.')
        && !s.contains("..")
        && !s.contains("@{")
        && s != "@"
        && s.split('/').all(|p| !p.is_empty() && !p.starts_with('.') && !p.ends_with(".lock"))
        && s.bytes().all(|b| b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.' | b'/'))
}

fn valid_sha(s: &str) -> bool {
    s.len() == 40 && s.bytes().all(|b| b.is_ascii_hexdigit())
}

fn github_remote_matches(remote: &str, repo: &str) -> bool {
    let path = if let Some(path) = remote.strip_prefix("git@github.com:") {
        path.to_owned()
    } else {
        let Ok(url) = url::Url::parse(remote) else { return false };
        if !matches!(url.scheme(), "https" | "ssh")
            || url.host_str() != Some("github.com")
            || url.port().is_some()
            || url.query().is_some()
            || url.fragment().is_some()
        {
            return false;
        }
        url.path().trim_start_matches('/').to_owned()
    };
    path.strip_suffix(".git").unwrap_or(&path).eq_ignore_ascii_case(repo)
}

fn command(root: &Path, args: &[String]) -> Result<String, String> {
    let out = run_cmd_limited(args, 30.0, Some(root), None, None)
        .map_err(|_| "delivery: command unavailable".to_string())?;
    if out.timed_out || out.exit_code != Some(0) {
        return Err("delivery: command failed or timed out".into());
    }
    Ok(out.stdout)
}

impl DeliveryTarget {
    pub(super) fn from_fields(fields: &BTreeMap<String, String>) -> Result<Option<Self>, String> {
        let keys = ["delivery_repo", "delivery_head", "delivery_base", "delivery_workflow"];
        if keys.iter().all(|key| !fields.contains_key(*key)) {
            return Ok(None);
        }
        let values: Vec<&str> = keys.iter().map(|key| fields.get(*key).map(String::as_str).unwrap_or("")).collect();
        if values.iter().any(|value| value.is_empty() || *value != value.trim()) {
            return Err("delivery: all four delivery fields are required".into());
        }
        let (owner, repo) = values[0].split_once('/').ok_or("delivery: repository must be owner/repo")?;
        let valid_component = |s: &str| !s.is_empty() && s != "." && s != ".." && s.bytes().all(|b| b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.'));
        if !valid_component(owner) || !valid_component(repo) {
            return Err("delivery: repository must be owner/repo".into());
        }
        if !valid_branch(values[1]) || !valid_branch(values[2]) || values[1] == values[2] || values[1].starts_with("refs/") || values[2].starts_with("refs/") {
            return Err("delivery: head and base must be distinct branch names".into());
        }
        let workflow = values[3];
        if !(workflow.ends_with(".yml") || workflow.ends_with(".yaml")) || !valid_component(workflow) || workflow.starts_with('.') {
            return Err("delivery: workflow must be a .yml or .yaml basename".into());
        }
        Ok(Some(Self { repo: values[0].into(), owner: owner.into(), head: values[1].into(), base: values[2].into(), workflow: workflow.into() }))
    }

    pub(super) fn guidance(&self) -> String {
        format!("Delivery: push branch {} to {}, open a pull request into {}, address review and CI, merge through the normal process, and wait for {} to pass on the merge commit.", self.head, self.repo, self.base, self.workflow)
    }

    fn api(&self, root: &Path, endpoint: &str, fields: &[(&str, &str)]) -> Result<Value, String> {
        let mut args: Vec<String> = ["gh", "api", "--hostname", "github.com", "--method", "GET", endpoint].iter().map(|s| (*s).to_owned()).collect();
        for (key, value) in fields {
            args.push("-f".into());
            args.push(format!("{key}={value}"));
        }
        let output = command(root, &args)?;
        dmb_core::json::parse_json_unbounded(&output).map_err(|_| "delivery: invalid GitHub response".into())
    }

    pub(super) fn check(&self, root: &Path) -> Result<String, String> {
        let git = |args: &[&str]| -> Result<String, String> {
            let argv: Vec<String> = std::iter::once("git").chain(args.iter().copied()).map(str::to_owned).collect();
            command(root, &argv)
        };
        for args in [&["remote", "get-url", "--all", "origin"][..], &["remote", "get-url", "--push", "--all", "origin"][..]] {
            let remotes = git(args).map_err(|_| "delivery: cannot resolve origin".to_string())?;
            if remotes.lines().next().is_none() || remotes.lines().any(|remote| !github_remote_matches(remote.trim(), &self.repo)) {
                return Err("delivery: origin does not match the delivery repository".into());
            }
        }
        let branch_ref = format!("refs/heads/{}^{{commit}}", self.head);
        let local = git(&["rev-parse", "--verify", &branch_ref]).map_err(|_| "delivery: local head branch is missing".to_string())?;
        let local = local.trim();
        if !valid_sha(local) {
            return Err("delivery: invalid local head commit".into());
        }
        let head = git(&["rev-parse", "--verify", "HEAD^{commit}"]).map_err(|_| "delivery: cannot resolve checkout HEAD".to_string())?;
        if head.trim() != local {
            return Err("delivery: checkout HEAD does not match the delivery head".into());
        }
        let status = git(&["status", "--porcelain", "--untracked-files=normal"]).map_err(|_| "delivery: cannot inspect working tree".to_string())?;
        if !status.is_empty() {
            return Err("delivery: working tree is not clean".into());
        }
        let head_filter = format!("{}:{}", self.owner, self.head);
        let pulls = self.api(root, &format!("repos/{}/pulls", self.repo), &[("state", "all"), ("head", &head_filter), ("base", &self.base), ("per_page", "100")])?;
        let number = self.select_pull(&pulls, local)?;
        let detail = self.api(root, &format!("repos/{}/pulls/{number}", self.repo), &[])?;
        let merge_sha = self.merged_sha(&detail, number, local)?;
        let workflow = self.api(root, &format!("repos/{}/actions/workflows/{}", self.repo, self.workflow), &[])?;
        let workflow_path = format!(".github/workflows/{}", self.workflow);
        if workflow.get("path").and_then(Value::as_str) != Some(workflow_path.as_str()) {
            return Err("delivery: configured workflow path does not match".into());
        }
        let runs = self.api(root, &format!("repos/{}/actions/workflows/{}/runs", self.repo, self.workflow), &[("event", "push"), ("branch", &self.base), ("head_sha", &merge_sha), ("per_page", "100")])?;
        let run_id = self.check_runs(&runs, &merge_sha)?;
        Ok(format!("delivery: merged pull request #{number}; post-merge workflow run {run_id} succeeded at {merge_sha}"))
    }

    fn matches_pull(&self, pull: &Value, local: &str) -> bool {
        pull.pointer("/head/ref").and_then(Value::as_str) == Some(self.head.as_str())
            && pull.pointer("/base/ref").and_then(Value::as_str) == Some(self.base.as_str())
            && pull.pointer("/head/repo/full_name").and_then(Value::as_str).is_some_and(|s| s.eq_ignore_ascii_case(&self.repo))
            && pull.pointer("/base/repo/full_name").and_then(Value::as_str).is_some_and(|s| s.eq_ignore_ascii_case(&self.repo))
            && pull.pointer("/head/sha").and_then(Value::as_str) == Some(local)
    }

    fn select_pull(&self, response: &Value, local: &str) -> Result<u64, String> {
        let pulls = response.as_array().ok_or("delivery: invalid pull request list")?;
        if pulls.len() >= 100 { return Err("delivery: pull request list is incomplete or ambiguous".into()); }
        let mut matches = pulls.iter().filter(|p| self.matches_pull(p, local));
        let pull = matches.next().ok_or("delivery: push the exact head and open a same-repository pull request")?;
        if matches.next().is_some() { return Err("delivery: multiple matching pull requests require resolution".into()); }
        pull.get("number").and_then(Value::as_u64).filter(|n| *n > 0).ok_or_else(|| "delivery: invalid pull request number".into())
    }

    fn merged_sha(&self, detail: &Value, number: u64, local: &str) -> Result<String, String> {
        if detail.get("number").and_then(Value::as_u64) != Some(number) || !self.matches_pull(detail, local) {
            return Err("delivery: pull request head or repository changed; refresh delivery".into());
        }
        if detail.get("merged").and_then(Value::as_bool) != Some(true) || detail.get("state").and_then(Value::as_str) != Some("closed") || detail.get("merged_at").and_then(Value::as_str).is_none_or(str::is_empty) {
            return Err("delivery: pull request is not merged; address review and CI and merge normally".into());
        }
        let sha = detail.get("merge_commit_sha").and_then(Value::as_str).filter(|s| valid_sha(s)).ok_or("delivery: merged pull request has no valid merge commit")?;
        Ok(sha.to_owned())
    }

    fn check_runs(&self, response: &Value, merge_sha: &str) -> Result<u64, String> {
        let runs = response.get("workflow_runs").and_then(Value::as_array).ok_or("delivery: invalid workflow response")?;
        if runs.len() >= 100 { return Err("delivery: workflow run list is incomplete or ambiguous".into()); }
        let workflow_path = format!(".github/workflows/{}", self.workflow);
        let matching = runs.iter().filter(|run| {
            run.get("event").and_then(Value::as_str) == Some("push")
                && run.get("head_branch").and_then(Value::as_str) == Some(self.base.as_str())
                && run.get("head_sha").and_then(Value::as_str) == Some(merge_sha)
                && run.get("path").and_then(Value::as_str) == Some(workflow_path.as_str())
        });
        let mut by_id = BTreeMap::new();
        for run in matching {
            let id = run.get("id").and_then(Value::as_u64).filter(|id| *id > 0).ok_or("delivery: invalid workflow run identity")?;
            if by_id.insert(id, run).is_some() {
                return Err("delivery: duplicate workflow run identity".into());
            }
        }
        let (run_id, run) = by_id.pop_last().ok_or("delivery: wait for the post-merge push workflow")?;
        if run.get("status").and_then(Value::as_str) != Some("completed") {
            return Err(format!("delivery: post-merge workflow run {run_id} is pending"));
        }
        if run.get("conclusion").and_then(Value::as_str) != Some("success") {
            return Err(format!("delivery: post-merge workflow run {run_id} did not succeed"));
        }
        Ok(run_id)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    const HEAD: &str = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
    const MERGE: &str = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";

    fn target() -> DeliveryTarget {
        DeliveryTarget::from_fields(&BTreeMap::from([
            ("delivery_repo".into(), "acme/project".into()),
            ("delivery_head".into(), "feature/work".into()),
            ("delivery_base".into(), "main".into()),
            ("delivery_workflow".into(), "ci.yml".into()),
        ])).unwrap().unwrap()
    }

    fn pull() -> Value {
        json!({"number": 42, "state": "closed", "merged": true, "merged_at": "2026-01-01T00:00:00Z", "merge_commit_sha": MERGE,
            "head": {"ref": "feature/work", "sha": HEAD, "repo": {"full_name": "acme/project"}},
            "base": {"ref": "main", "repo": {"full_name": "acme/project"}}})
    }

    fn run() -> Value {
        json!({"id": 10, "event": "push", "head_branch": "main", "head_sha": MERGE, "path": ".github/workflows/ci.yml", "status": "completed", "conclusion": "success"})
    }

    #[test]
    fn origin_must_be_the_named_github_repository() {
        assert!(github_remote_matches("https://github.com/acme/project.git", "acme/project"));
        assert!(github_remote_matches("git@github.com:acme/project.git", "acme/project"));
        assert!(!github_remote_matches("https://github.com.evil/acme/project", "acme/project"));
        assert!(!github_remote_matches("git@github.com:other/project.git", "acme/project"));
    }

    #[test]
    fn validates_contract_and_rejects_partial_fields() {
        assert!(DeliveryTarget::from_fields(&BTreeMap::new()).unwrap().is_none());
        assert!(DeliveryTarget::from_fields(&BTreeMap::from([("delivery_repo".into(), "acme/project".into())])).is_err());
        let mut fields = BTreeMap::from([("delivery_repo".into(), "acme/project".into()), ("delivery_head".into(), "main".into()), ("delivery_base".into(), "main".into()), ("delivery_workflow".into(), "ci.yml".into())]);
        assert!(DeliveryTarget::from_fields(&fields).is_err());
        fields.insert("delivery_head".into(), "feature".into());
        fields.insert("delivery_workflow".into(), "../ci.yml".into());
        assert!(DeliveryTarget::from_fields(&fields).is_err());
    }

    #[test]
    fn rejects_wrong_head_fork_and_ambiguous_pulls() {
        let t = target();
        let mut wrong = pull(); wrong["head"]["sha"] = json!(MERGE);
        assert!(t.select_pull(&json!([wrong]), HEAD).is_err());
        let mut fork = pull(); fork["head"]["repo"]["full_name"] = json!("other/project");
        assert!(t.select_pull(&json!([fork]), HEAD).is_err());
        assert!(t.select_pull(&json!([pull(), pull()]), HEAD).is_err());
    }

    #[test]
    fn requires_merged_authoritative_detail() {
        let t = target();
        let mut p = pull(); p["merged"] = json!(false);
        assert!(t.merged_sha(&p, 42, HEAD).is_err());
        p["state"] = json!("open");
        assert!(t.merged_sha(&p, 42, HEAD).is_err());
        p = pull(); p["merge_commit_sha"] = json!("invalid");
        assert!(t.merged_sha(&p, 42, HEAD).is_err());
    }

    #[test]
    fn requires_exact_push_and_latest_run_success() {
        let t = target();
        for (key, value) in [("head_sha", HEAD), ("event", "pull_request"), ("head_branch", "other"), ("path", ".github/workflows/other.yml")] {
            let mut r = run(); r[key] = json!(value);
            assert!(t.check_runs(&json!({"workflow_runs": [r]}), MERGE).is_err());
        }
        for (status, conclusion) in [("in_progress", "success"), ("completed", "failure")] {
            let mut r = run(); r["id"] = json!(11); r["status"] = json!(status); r["conclusion"] = json!(conclusion);
            assert!(t.check_runs(&json!({"workflow_runs": [run(), r]}), MERGE).is_err());
        }
    }

    #[test]
    fn rejects_conflicting_rows_for_one_workflow_run() {
        let mut failed = run();
        failed["conclusion"] = json!("failure");
        let error = target().check_runs(&json!({"workflow_runs": [failed, run()]}), MERGE).unwrap_err();
        assert_eq!(error, "delivery: duplicate workflow run identity");
    }

    #[test]
    fn accepts_verified_merge_and_successful_push() {
        let t = target();
        let number = t.select_pull(&json!([pull()]), HEAD).unwrap();
        let sha = t.merged_sha(&pull(), number, HEAD).unwrap();
        assert_eq!(sha, MERGE);
        assert!(t.check_runs(&json!({"workflow_runs": [run()]}), &sha).is_ok());
    }
}
