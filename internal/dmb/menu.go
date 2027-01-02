package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type MenuRepo struct {
	EmptyDir   bool `json:"empty_dir"`
	HasFactory bool `json:"has_factory"`
	HasRoot    bool `json:"has_root"`
	// The Rust compact packet reads is_git from gather_repo_facts, which
	// currently omits that key. Preserve its default even for worktrees.
	IsGit bool `json:"is_git"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *MenuRepo) SetDefaults() {
	v.HasRoot = true
}

type MenuPrior struct {
	Mode                string   `json:"mode,required"`
	ReferenceSkillHints []string `json:"reference_skill_hints,required"`
	SelfGrill           string   `json:"self_grill,required"`
	Size                string   `json:"size,required"`
	SpecializedHints    []string `json:"specialized_hints,required"`
}

type MenuCounts struct {
	Playbooks     int `json:"playbooks,required"`
	References    int `json:"references,required"`
	SiblingSkills int `json:"sibling_skills,required"`
	Techniques    int `json:"techniques,required"`
}

type MenuCore struct {
	Mode      string `json:"mode,required"`
	RouteFile string `json:"route_file,required"`
}

type MenuMatch struct {
	Kind      string `json:"kind,required"`
	Mode      string `json:"mode,required"`
	RouteFile string `json:"route_file,required"`
}

type MenuPacket struct {
	AdvisoryPrior       MenuPrior   `json:"advisory_prior,required"`
	CatalogCounts       MenuCounts  `json:"catalog_counts,required"`
	CatalogRef          string      `json:"catalog_ref"`
	Compact             bool        `json:"compact"`
	FullMenuCmd         string      `json:"full_menu_cmd"`
	HardcoreMode        bool        `json:"hardcore_mode,required"`
	Prompt              string      `json:"prompt,required"`
	Repo                MenuRepo    `json:"repo,required"`
	RoutingEngine       string      `json:"routing_engine"`
	Tier1CorePlaybooks  []MenuCore  `json:"tier1_core_playbooks,required"`
	Tier2MatchedSignals []MenuMatch `json:"tier2_matched_signals,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *MenuPacket) SetDefaults() {
	v.CatalogRef = "references/catalog.md"
	v.Compact = true
	v.FullMenuCmd = "dmb autoroute menu --json"
	v.RoutingEngine = "llm-semantic-compact"
}

func menuFacts(h *Host, repo string) MenuRepo {
	facts := MenuRepo{HasFactory: fileExists(h, nativeJoin(repo, "factory.json")), EmptyDir: true, HasRoot: true}
	v, _ := h.Fs.List(repo)
	for _, item := range v {
		name := item.Name
		if name != ".git" && name != ".scratch" && name != ".worktrees" && name != ".DS_Store" {
			facts.EmptyDir = false
			break
		}
	}
	return facts
}

func menuRouteSize(rules rt.Map[string, Pattern], text string, route QuotaRoute, empty, sensitive bool) string {
	lower := rt.AsciiLower(text)
	cross := matches(rules, "cross_cutting", lower)
	if route.Mode == "prior-art" {
		if empty || matches(rules, "prior_art_new", lower) {
			return "L"
		}
		return "none"
	}
	if route.Mode == "inner-loop" {
		if route.Intent == "audit" {
			return "none"
		}
		if cross {
			return "L"
		}
		return "M"
	}
	if route.Mode == "pr-review" || route.Mode == "investigation" || route.Mode == "grill" || route.Mode == "self-grill" || route.Mode == "tournament" || route.Mode == "research" || route.Mode == "flows" || route.Mode == "architecture-review" || route.Mode == "retro" || route.Mode == "course" || route.Mode == "questionnaire" || route.Mode == "re-explain" || route.Mode == "security-audit" || route.Mode == "pr-agent" || route.Mode == "blast-radius" || route.Mode == "sharpen" || route.Mode == "reflect" || route.Mode == "recall" || route.Mode == "interrogate" || route.Mode == "sme-review" || route.Mode == "eval" || route.Mode == "formal-verification" || route.Mode == "prompt-upgrade" || route.Mode == "suggest" || route.Mode == "runtime-forensics" || route.Mode == "trace-forensics" || route.Mode == "teach" || route.Mode == "autoroute" || route.Mode == "video-forensics" || route.Mode == "gen-ui" || route.Mode == "goal-review" || route.Mode == "workspace-map" || route.Mode == "deep-stack" || route.Mode == "agent-collaboration" || route.Mode == "tool-routing" {
		return "none"
	}
	if route.Mode == "work-a-queue" || route.Mode == "run-a-goal" || route.Mode == "phased-build" || route.Mode == "wayfinder" || route.Mode == "shipping" || route.Mode == "swarm" || route.Mode == "end-to-end" {
		return "L"
	}
	if (route.Mode == "bug-fix" || route.Mode == "pr-conversation" || route.Mode == "refactoring") && !sensitive && !cross && matches(rules, "small_fix", text) {
		return "S"
	}
	if (route.Mode == "feature" || route.Mode == "refactoring" || route.Mode == "tdd") && (cross || sensitive && len(captures(rules, "clause_count", lower)) >= 2) {
		return "L"
	}
	return "M"
}

func menuPrior(rules rt.Map[string, Pattern], text string, empty bool, skills, signals []string) MenuPrior {
	route := quotaClassify(rules, text)
	sensitive := matches(rules, "sensitive_prompt", text) || matches(rules, "env_anchor", text)
	size := menuRouteSize(rules, text, route, empty, sensitive)
	var grill string
	switch route.Mode {
	case "self-grill":
		grill = "checks"
	case "grill", "wayfinder", "spec", "architect", "sme-review", "goal-review":
		grill = "plan"
	default:
		if size == "L" || size == "M" && sensitive {
			grill = "both"
		} else if size == "M" {
			grill = "checks"
		} else {
			grill = "none"
		}
	}
	var v int
	if len(skills) > 4 {
		v = 4
	} else {
		v = len(skills)
	}
	v3 := slices.Clone(skills[0:v])
	var v2 int
	if len(signals) > 4 {
		v2 = 4
	} else {
		v2 = len(signals)
	}
	return MenuPrior{Mode: route.Mode, ReferenceSkillHints: v3, SelfGrill: grill, Size: size, SpecializedHints: slices.Clone(signals[0:v2])}
}

func menuCore(catalog MenuCatalog) []MenuCore {
	var result []MenuCore
	for _, mode := range []string{"feature", "bug-fix", "refactoring", "investigation", "perf-issue", "runtime-forensics", "spec", "phased-build"} {
		if found := catalog.Playbooks.Lookup(mode); found != nil {
			result = append(result, MenuCore{Mode: mode, RouteFile: found.File})
		}
	}
	if len(result) == 0 {
		var keys []string
		for _, mode2 := range catalog.Playbooks.Keys() {
			keys = append(keys, mode2)
		}
		rt.Sort(keys)
		for _, mode3 := range keys {
			if len(result) == 8 {
				break
			}
			if found := catalog.Playbooks.Lookup(mode3); found != nil {
				result = append(result, MenuCore{Mode: mode3, RouteFile: found.File})
			}
		}
	}
	return result
}

func menuPick(output *[]MenuMatch, mode string, catalog MenuCatalog) {
	if len(*output) >= 6 {
		return
	}
	for _, item := range *output {
		if item.Mode == mode {
			return
		}
	}
	if found := catalog.Modes.Lookup(mode); found != nil {
		*output = append(*output, MenuMatch{Kind: found.Kind, Mode: mode, RouteFile: found.File})
	} else if found2 := catalog.Skills.Lookup(mode); found2 != nil {
		*output = append(*output, MenuMatch{Kind: found2.Kind, Mode: mode, RouteFile: found2.File})
	}
}

func menuScores(scores *rt.Map[string, int], entries rt.Map[string, MenuEntry], tokens rt.Set[string]) {
	for _, name := range entries.Keys() {
		found := entries.Lookup(name)
		if found == nil {
			continue
		}
		var short string
		if strings.HasPrefix(name, "skill://") {
			short = name[8:len(name)]
		} else {
			short = name
		}
		summary := found.Summary
		haystack := rt.AsciiLower(short + " " + summary)
		score := 0
		for _, token := range tokens.Items() {
			if strings.Contains(haystack, token) {
				score++
			}
		}
		if score > 0 {
			scores.Insert(name, score)
		}
	}
}

func menuMatches(catalog MenuCatalog, core []MenuCore, text, mode string, signals, skills []string) []MenuMatch {
	var result []MenuMatch
	menuPick(&result, mode, catalog)
	for _, signal := range signals {
		menuPick(&result, signal, catalog)
	}
	for _, skill := range skills {
		menuPick(&result, skill, catalog)
	}
	if len(result) == 6 {
		return result
	}
	var tokens rt.Set[string]
	var rule rt.Map[string, Pattern]
	rule.Insert("token", compileRule("[a-z0-9-]{4,}"))
	for _, hit := range captures(rule, "token", rt.AsciiLower(text)) {
		tokens.Insert(hit.Groups[0])
	}
	if tokens.Len() == 0 {
		return result
	}
	var scores rt.Map[string, int]
	menuScores(&scores, catalog.Modes, tokens)
	menuScores(&scores, catalog.Skills, tokens)
	var keys []string
	var skip rt.Set[string]
	for _, entry := range core {
		skip.Insert(entry.Mode)
	}
	for _, entry2 := range result {
		skip.Insert(entry2.Mode)
	}
	for _, key := range scores.Keys() {
		if !skip.Has(key) {
			keys = append(keys, key)
		}
	}
	rt.Sort(keys)
	// Only six slots are ever needed. A stable maximum preserves lexical ties.
	for len(result) < 6 {
		best := ""
		high := 0
		for _, key2 := range keys {
			score, _ := scores.Get(key2)
			if score > high {
				high = score
				best = key2
			}
		}
		if high == 0 {
			break
		}
		menuPick(&result, best, catalog)
		scores.Insert(best, 0)
	}
	return result
}

func compactMenu(h *Host, prompt, repo string) *MenuPacket {
	var root string
	if repo == "" {
		root = ""
	} else {
		v, err := quotaRoot(h, repo)
		if err != nil {
			return nil
		}
		root = v
	}
	rules := quotaRules()
	text := rt.Trim(replaceMatches(rules, "whitespace", prompt, " "))
	if text == "" {
		return nil
	}
	var facts MenuRepo
	if repo == "" {
		facts = MenuRepo{HasRoot: false}
	} else {
		facts = menuFacts(h, root)
	}
	if facts.HasFactory && findRule(compileRule(`(?i)\b(?:run|start|work|drive|check|status\s+of)\s+(?:the\s+)?factory\b|\bfactory\s+(?:queue|board|backlog|run|loop|workers?)\b`), text, 0) != nil {
		rules.Insert("work_queue", compileRule("^"))
	}
	if facts.EmptyDir {
		rules.Insert("new_app", compileRule("^"))
	}
	catalog := menuCatalog(h, root)
	skills := referenceSkills(h, text, root)
	signals := specializedSignals(text)
	prior := menuPrior(rules, text, facts.EmptyDir, skills, signals)
	core := menuCore(catalog)
	matched := menuMatches(catalog, core, text, prior.Mode, signals, skills)
	return new(MenuPacket{
		AdvisoryPrior: prior,
		CatalogCounts: MenuCounts{
			Playbooks:     catalog.Playbooks.Len(),
			References:    catalog.References,
			SiblingSkills: catalog.Skills.Len(),
			Techniques:    catalog.Techniques,
		},
		HardcoreMode:        !quotaMinimal(rules, text),
		Prompt:              firstChars(text, 200),
		Repo:                facts,
		Tier1CorePlaybooks:  core,
		Tier2MatchedSignals: matched,
		CatalogRef:          "references/catalog.md",
		Compact:             true,
		FullMenuCmd:         "dmb autoroute menu --json",
		RoutingEngine:       "llm-semantic-compact",
	})
}

func menuLines(packet MenuPacket) []string {
	var lines []string
	var core []string
	for _, entry := range packet.Tier1CorePlaybooks {
		if len(core) == 10 {
			break
		}
		core = append(core, entry.Mode)
	}
	if !(len(core) == 0) {
		names := strings.Join(core, ", ")
		lines = append(lines, "Core playbooks: "+names)
	}
	var matchesValue []string
	for _, entry2 := range packet.Tier2MatchedSignals {
		if len(matchesValue) == 8 {
			break
		}
		matchesValue = append(matchesValue, entry2.Mode)
	}
	if !(len(matchesValue) == 0) {
		names2 := strings.Join(matchesValue, ", ")
		lines = append(lines, "Matched signals/techniques: "+names2)
	}
	return lines
}
