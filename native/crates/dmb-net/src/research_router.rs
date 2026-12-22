use crate::flags::parse_flags;
use regex::Regex;
use serde::{Deserialize, Serialize};
use std::sync::LazyLock;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct MatchedTerm {
    pub domain: String,
    pub tier: String,
    pub term: String,
}
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct RoutePlan {
    pub query: String,
    pub domains: Vec<String>,
    pub sources: Vec<String>,
    pub matched_terms: Vec<MatchedTerm>,
    pub reason: String,
}

struct Term {
    domain: &'static str,
    tier: &'static str,
    term: &'static str,
    regex: Regex,
}
static ROUTE_TERMS: LazyLock<Vec<Term>> = LazyLock::new(|| {
        let groups: &[(&str, &str, &[&str])] = &[
            (
                "security",
                "strong",
                &[
                    "cve",
                    "ghsa",
                    "ssrf",
                    "rce",
                    "zero day",
                    "prompt injection",
                    "vulnerability",
                    "exploit",
                    "malware",
                    "ransomware",
                    "security advisory",
                ],
            ),
            (
                "security",
                "medium",
                &["security", "cybersecurity", "attack", "threat", "patch"],
            ),
            (
                "security",
                "weak",
                &["risk", "defense", "breach", "incident"],
            ),
            ("standards", "strong", &["rfc", "ietf", "internet draft"]),
            (
                "standards",
                "medium",
                &["protocol", "standard", "specification"],
            ),
            ("standards", "weak", &["interoperability", "draft", "wire"]),
            (
                "packages",
                "strong",
                &[
                    "rust",
                    "cargo",
                    "crate",
                    "npm",
                    "node",
                    "typescript",
                    "javascript",
                    "python",
                    "pypi",
                    "pip",
                    "package manager",
                ],
            ),
            (
                "packages",
                "medium",
                &["package", "dependency", "library", "ecosystem"],
            ),
            (
                "packages",
                "weak",
                &["install", "version", "registry", "module"],
            ),
            ("oss", "strong", &["github", "open source", "gitlab"]),
            (
                "oss",
                "medium",
                &["repository", "repo", "issue", "pull request"],
            ),
            (
                "oss",
                "weak",
                &["maintainer", "contributor", "commit", "license"],
            ),
            (
                "biomed",
                "strong",
                &[
                    "clinical trial",
                    "pubmed",
                    "patient",
                    "biomedical",
                    "disease",
                    "cancer",
                ],
            ),
            (
                "biomed",
                "medium",
                &["medical", "treatment", "drug", "therapy", "health"],
            ),
            (
                "biomed",
                "weak",
                &["hospital", "diagnosis", "cohort", "mortality"],
            ),
            (
                "cs-ai",
                "strong",
                &[
                    "machine learning",
                    "deep learning",
                    "artificial intelligence",
                    "neural network",
                    "large language model",
                    "llm",
                    "transformer",
                    "reinforcement learning",
                    "ppo",
                    "grpo",
                    "rlhf",
                    "arxiv",
                    "agentic",
                    "diffusion",
                ],
            ),
            (
                "cs-ai",
                "medium",
                &[
                    "algorithm",
                    "model",
                    "dataset",
                    "computer vision",
                    "robotics",
                    "ai",
                ],
            ),
            (
                "cs-ai",
                "weak",
                &["training", "inference", "benchmark", "optimization"],
            ),
            (
                "econ-edu",
                "strong",
                &[
                    "economics",
                    "econometrics",
                    "education",
                    "educational",
                    "school",
                    "learning outcomes",
                ],
            ),
            (
                "econ-edu",
                "medium",
                &["economic", "student", "teacher", "curriculum", "finance"],
            ),
            (
                "econ-edu",
                "weak",
                &["income", "employment", "classroom", "literacy"],
            ),
            (
                "gov-policy",
                "strong",
                &[
                    "federal register",
                    "government policy",
                    "public policy",
                    "legislation",
                    "regulation",
                ],
            ),
            (
                "gov-policy",
                "medium",
                &["government", "policy", "federal", "governance"],
            ),
            (
                "gov-policy",
                "weak",
                &["public", "agency", "law", "administration"],
            ),
        ];
        groups
            .iter()
            .flat_map(|(domain, tier, words)| {
                words.iter().map(move |term| {
                    let words: Vec<&str> = term.split_whitespace().collect();
                    let mut parts: Vec<String> = words[..words.len() - 1]
                        .iter()
                        .map(|w| regex::escape(w))
                        .collect();
                    let last = words[words.len() - 1];
                    let last_pat = if last.len() >= 3
                        && last.ends_with('y')
                        && !matches!(last.as_bytes()[last.len() - 2], b'a' | b'e' | b'i' | b'o' | b'u')
                    {
                        format!("{}(?:y|ies)", regex::escape(&last[..last.len() - 1]))
                    } else {
                        format!("{}(?:s|es)?", regex::escape(last))
                    };
                    parts.push(last_pat);
                    let phrase = parts.join("[ -]+");
                    let pattern = format!(r"(?i)\b{}(?:[-.]?\d+[a-z]?)?\b", phrase);
                    Term {
                        domain,
                        tier,
                        term,
                        regex: Regex::new(&pattern).expect("valid route term"),
                    }
                })
            })
            .collect()
});

pub fn route_query(query: &str) -> RoutePlan {
    let terms = ROUTE_TERMS.as_slice();
    let mut domains = Vec::new();
    let mut matched_terms = Vec::new();
    let mut sources = Vec::new();
    let domains_order = [
        "security",
        "standards",
        "packages",
        "oss",
        "biomed",
        "cs-ai",
        "econ-edu",
        "gov-policy",
    ];
    let valid = crate::research_sources::all_adapter_names();
    for domain in domains_order {
        let hits: Vec<_> = terms
            .iter()
            .filter(|t| t.domain == domain && t.regex.is_match(query))
            .collect();
        let count = |tier| hits.iter().filter(|t| t.tier == tier).count();
        let (strong, medium, weak) = (count("strong"), count("medium"), count("weak"));
        if strong == 0 && medium < 2 && !(medium >= 1 && weak >= 1) && weak < 3 {
            continue;
        }
        domains.push(domain.to_string());
        matched_terms.extend(hits.into_iter().map(|t| MatchedTerm {
            domain: domain.into(),
            tier: t.tier.into(),
            term: t.term.into(),
        }));
        let mut chosen: Vec<&str> = match domain {
            "security" => vec!["nvd", "osv", "cisa-kev", "github-advisories"],
            "standards" => vec!["ietf"],
            "packages" => {
                let mut v = Vec::new();
                let has = |words: &[&str]| {
                    terms.iter().any(|t| {
                        t.domain == "packages" && words.contains(&t.term) && t.regex.is_match(query)
                    })
                };
                if has(&["rust", "cargo", "crate"]) {
                    v.push("crates");
                }
                if has(&["npm", "node", "typescript", "javascript"]) {
                    v.push("npm");
                }
                if has(&["python", "pypi", "pip"]) {
                    v.push("pypi");
                }
                v.extend(["deps-dev", "github-repos", "github-issues"]);
                v
            }
            "oss" => vec!["github-repos", "github-issues"],
            "biomed" => vec!["pubmed", "europepmc", "clinicaltrials", "openalex"],
            "cs-ai" => vec!["arxiv", "openalex", "openreview", "hf-papers"],
            "econ-edu" => vec!["openalex", "crossref", "eric", "worldbank"],
            _ => vec!["federalregister", "worldbank", "openalex"],
        };
        for source in chosen.drain(..) {
            if valid.contains(&source) && !sources.iter().any(|s| s == source) && sources.len() < 8
            {
                sources.push(source.to_string());
            }
        }
    }
    if domains.is_empty() {
        domains.push("academic".into());
        sources = ["openalex", "crossref", "arxiv"]
            .into_iter()
            .filter(|s| valid.contains(s))
            .map(str::to_owned)
            .collect();
    }
    let reason = format!("Matched domains: {}", domains.join(", "));
    RoutePlan {
        query: query.into(),
        domains,
        sources,
        matched_terms,
        reason,
    }
}
pub fn execute_route(args: &[String]) -> Result<String, String> {
    let flags = parse_flags(args, &["query"], &["json"])?;
    if flags.help_requested {
        return Ok("Usage: dmb-net route --query TERMS [--json]\n".into());
    }
    let query = flags.get_str("query", "").trim();
    if query.is_empty() {
        return Err("provide --query".into());
    }
    let plan = route_query(query);
    if flags.get_bool("json", false) {
        Ok(format!(
            "{}\n",
            serde_json::to_string_pretty(&plan).map_err(|e| e.to_string())?
        ))
    } else {
        Ok(format!(
            "{}\nSources: {}\n",
            plan.reason,
            plan.sources.join(", ")
        ))
    }
}
pub fn run_route(args: &[String]) -> Result<(), String> {
    print!("{}", execute_route(args)?);
    Ok(())
}
