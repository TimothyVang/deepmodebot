package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RouteGroup struct {
	Domain string
	Strong []string
	Medium []string
	Weak   []string
}

func routeGroups() []RouteGroup {
	return []RouteGroup{RouteGroup{
		Domain: "security",
		Strong: []string{"cve", "ghsa", "ssrf", "rce", "zero day", "prompt injection", "vulnerability", "exploit", "malware", "ransomware", "security advisory"},
		Medium: []string{"security", "cybersecurity", "attack", "threat", "patch"},
		Weak:   []string{"risk", "defense", "breach", "incident"},
	}, RouteGroup{
		Domain: "standards",
		Strong: []string{"rfc", "ietf", "internet draft"},
		Medium: []string{"protocol", "standard", "specification"},
		Weak:   []string{"interoperability", "draft", "wire"},
	}, RouteGroup{
		Domain: "packages",
		Strong: []string{"rust", "cargo", "crate", "npm", "node", "typescript", "javascript", "python", "pypi", "pip", "package manager"},
		Medium: []string{"package", "dependency", "library", "ecosystem"},
		Weak:   []string{"install", "version", "registry", "module"},
	}, RouteGroup{
		Domain: "oss",
		Strong: []string{"github", "open source", "gitlab"},
		Medium: []string{"repository", "repo", "issue", "pull request"},
		Weak:   []string{"maintainer", "contributor", "commit", "license"},
	}, RouteGroup{
		Domain: "biomed",
		Strong: []string{"clinical trial", "pubmed", "patient", "biomedical", "disease", "cancer"},
		Medium: []string{"medical", "treatment", "drug", "therapy", "health"},
		Weak:   []string{"hospital", "diagnosis", "cohort", "mortality"},
	}, RouteGroup{
		Domain: "cs-ai",
		Strong: []string{"machine learning", "deep learning", "artificial intelligence", "neural network", "large language model", "llm", "transformer", "reinforcement learning", "ppo", "grpo", "rlhf", "arxiv", "agentic", "diffusion"},
		Medium: []string{"algorithm", "model", "dataset", "computer vision", "robotics", "ai"},
		Weak:   []string{"training", "inference", "benchmark", "optimization"},
	}, RouteGroup{
		Domain: "econ-edu",
		Strong: []string{"economics", "econometrics", "education", "educational", "school", "learning outcomes"},
		Medium: []string{"economic", "student", "teacher", "curriculum", "finance"},
		Weak:   []string{"income", "employment", "classroom", "literacy"},
	}, RouteGroup{
		Domain: "gov-policy",
		Strong: []string{"federal register", "government policy", "public policy", "legislation", "regulation"},
		Medium: []string{"government", "policy", "federal", "governance"},
		Weak:   []string{"public", "agency", "law", "administration"},
	}}
}

type MatchedTerm struct {
	Domain string `json:"domain,required"`
	Tier   string `json:"tier,required"`
	Term   string `json:"term,required"`
}

type RoutePlan struct {
	Query        string        `json:"query,required"`
	Domains      []string      `json:"domains"`
	Sources      []string      `json:"sources"`
	MatchedTerms []MatchedTerm `json:"matched_terms"`
	Reason       string        `json:"reason"`
}

func routeHit(term, query string) bool {
	phrase := rt.Replace(term, " ", "[ -]+")
	last := rt.Split(term, " ")
	word := last[len(last)-1]
	n := len(phrase)
	var stem string
	if len(word) >= 3 && strings.HasSuffix(word, "y") && !strings.Contains("aeiou", phrase[n-2:n-1]) {
		stem = phrase[:n-1] + "(?:y|ies)"
	} else {
		stem = phrase + "(?:s|es)?"
	}
	pattern := compileRule("(?i)\\b" + stem + "(?:[-.]?\\d+[a-z]?)?\\b")
	return findRule(pattern, query, 0) != nil
}

func routeSources(domain string, hits []string) []string {
	switch domain {
	case "security":
		return []string{"nvd", "osv", "cisa-kev", "github-advisories"}
	case "standards":
		return []string{"ietf"}
	case "packages":
		var sources []string
		if slices.Contains(hits, "rust") || slices.Contains(hits, "cargo") || slices.Contains(hits, "crate") {
			sources = append(sources, "crates")
		}
		if slices.Contains(hits, "npm") || slices.Contains(hits, "node") || slices.Contains(hits, "typescript") || slices.Contains(hits, "javascript") {
			sources = append(sources, "npm")
		}
		if slices.Contains(hits, "python") || slices.Contains(hits, "pypi") || slices.Contains(hits, "pip") {
			sources = append(sources, "pypi")
		}
		sources = append(sources, "deps-dev")
		sources = append(sources, "github-repos")
		sources = append(sources, "github-issues")
		return sources
	case "oss":
		return []string{"github-repos", "github-issues"}
	case "biomed":
		return []string{"pubmed", "europepmc", "clinicaltrials", "openalex"}
	case "cs-ai":
		return []string{"arxiv", "openalex", "openreview", "hf-papers"}
	case "econ-edu":
		return []string{"openalex", "crossref", "eric", "worldbank"}
	case "academic":
		return []string{"openalex", "crossref", "arxiv"}
	default:
		return []string{"federalregister", "worldbank", "openalex"}
	}
}

func collectTier(query string, domain, tier string, terms []string, hits *[]string, details *[]MatchedTerm) int {
	before := len(*hits)
	for _, term := range terms {
		if !routeHit(term, query) {
			continue
		}
		*hits = append(*hits, term)
		*details = append(*details, MatchedTerm{Domain: domain, Tier: tier, Term: term})
	}
	return len(*hits) - before
}

func routeQuery(query string, cat ResearchCatalog) RoutePlan {
	var valid []string
	for _, src := range cat.Sources {
		if src.Adapter != nil {
			valid = append(valid, *src.Adapter)
		}
	}
	plan := RoutePlan{Query: query}
	for _, group := range routeGroups() {
		var hits []string
		var details []MatchedTerm
		strong := collectTier(query, group.Domain, "strong", group.Strong, &hits, &details)
		medium := collectTier(query, group.Domain, "medium", group.Medium, &hits, &details)
		weak := collectTier(query, group.Domain, "weak", group.Weak, &hits, &details)
		if strong == 0 && medium < 2 && !(medium >= 1 && weak >= 1) && weak < 3 {
			continue
		}
		plan.Domains = append(plan.Domains, group.Domain)
		for _, hit := range details {
			plan.MatchedTerms = append(plan.MatchedTerms, hit)
		}
		for _, source := range routeSources(group.Domain, hits) {
			if slices.Contains(valid, source) && !slices.Contains(plan.Sources, source) && len(plan.Sources) < 8 {
				plan.Sources = append(plan.Sources, source)
			}
		}
	}
	if len(plan.Domains) == 0 {
		plan.Domains = append(plan.Domains, "academic")
		for _, source := range routeSources("academic", []string{}) {
			if slices.Contains(valid, source) {
				plan.Sources = append(plan.Sources, source)
			}
		}
	}
	plan.Reason = "Matched domains: " + strings.Join(plan.Domains, ", ")
	return plan
}

func routeOutput(h *Host, args []string) (string, error) {
	opts, err := netFlags(args, []string{"query"}, []string{"json"})
	if err != nil {
		return "", err
	}
	if optionValue(opts, "help") == "true" {
		return "Usage: dmb-net route --query TERMS [--json]\n", nil
	}
	query := rt.Trim(optionValue(opts, "query"))
	if query == "" {
		return "", UsageError{Message: "provide --query"}
	}
	v, err := loadCatalog(h)
	if err != nil {
		return "", err
	}
	plan := routeQuery(query, v)
	if optionValue(opts, "json") == "true" {
		raw := jsonx.Encode(plan)
		pretty, err := jsonx.Pretty(raw)
		if err != nil {
			pretty = raw
		}
		return pretty + "\n", nil
	}
	sources := strings.Join(plan.Sources, ", ")
	return plan.Reason + "\nSources: " + sources + "\n", nil
}
