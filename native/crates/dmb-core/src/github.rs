/// First path segments on github.com that name site pages instead of repository owners.
const RESERVED_OWNERS: &[&str] = &[
    "about", "apps", "collections", "customer-stories", "enterprise", "explore", "features",
    "login", "marketplace", "orgs", "pricing", "search", "security", "settings", "sponsors",
    "topics", "trending", "users",
];

fn strip_prefix_ignore_case<'a>(text: &'a str, prefix: &str) -> Option<&'a str> {
    let head = text.get(..prefix.len())?;
    head.eq_ignore_ascii_case(prefix)
        .then(|| &text[prefix.len()..])
}

fn repo_from_path(path: &str) -> Option<(String, &str)> {
    let path = path.split(['?', '#']).next().unwrap_or("");
    let (owner, rest) = path.split_once('/')?;
    let (repo, subpath) = rest.split_once('/').unwrap_or((rest, ""));
    let repo = repo.strip_suffix(".git").unwrap_or(repo);
    let owner_ok = !owner.is_empty()
        && owner.chars().all(|c| c.is_ascii_alphanumeric() || c == '-')
        && !RESERVED_OWNERS.iter().any(|r| owner.eq_ignore_ascii_case(r));
    let repo_ok = !matches!(repo, "" | "." | "..")
        && repo
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, '-' | '_' | '.'));
    (owner_ok && repo_ok).then(|| (format!("{owner}/{repo}"), subpath.trim_matches('/')))
}

/// Splits a github.com link into its `owner/repo` slug and the path below the repository.
pub fn parse_repo_url(raw: &str) -> Option<(String, &str)> {
    let s = raw.trim();
    let s = strip_prefix_ignore_case(s, "https://")
        .or_else(|| strip_prefix_ignore_case(s, "http://"))
        .unwrap_or(s);
    let s = strip_prefix_ignore_case(s, "www.").unwrap_or(s);
    repo_from_path(strip_prefix_ignore_case(s, "github.com/")?)
}

/// Accepts a github.com link or a bare `owner/repo`.
pub fn parse_repo_ref(raw: &str) -> Option<String> {
    if let Some((slug, _)) = parse_repo_url(raw) {
        return Some(slug);
    }
    let s = raw.trim();
    (s.matches('/').count() == 1)
        .then(|| repo_from_path(s))
        .flatten()
        .map(|(slug, _)| slug)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn repo_links_split_into_slug_and_subpath() {
        assert_eq!(
            parse_repo_url("https://github.com/acme/demo.git"),
            Some(("acme/demo".to_string(), ""))
        );
        assert_eq!(
            parse_repo_url("www.GitHub.com/acme/demo/pull/42?x=1"),
            Some(("acme/demo".to_string(), "pull/42"))
        );
        for not_repo in [
            "https://github.com/topics/ai-agents",
            "https://github.com/acme",
            "https://github.com.evil.test/acme/demo",
            "https://example.com/acme/demo",
        ] {
            assert_eq!(parse_repo_url(not_repo), None, "{not_repo}");
        }
        assert_eq!(parse_repo_ref("acme/demo"), Some("acme/demo".to_string()));
        assert_eq!(parse_repo_ref("../demo"), None);
        assert_eq!(parse_repo_ref("a/b/c"), None);
    }
}
