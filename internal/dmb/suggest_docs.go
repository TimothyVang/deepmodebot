package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type SuggestDocHits struct {
	Claims []jsonx.Value
	Links  []jsonx.Value
	Tasks  []jsonx.Value
}

func suggestDocRules() rt.Map[string, Pattern] {
	var rules rt.Map[string, Pattern]
	rules.Insert("unchecked_task", compileRule(`^\s*[-*]\s+\[\s\]\s+(.{6,200})$`))
	rules.Insert("backtick_span", compileRule("`[^`]+`"))
	rules.Insert("fence_open", compileRule("^(`{3,}|~{3,})"))
	rules.Insert("keep_100_scope", compileRule(`(?i)\bkeep\s+100%\s+of\s+scope\b|\b100%\s+vs\b`))
	rules.Insert("negated_overclaim", compileRule(`(?i)\b(?:never\s+(?:claim|say|assert|promise|report|ship)|do\s+not\s+claim|ban(?:s|ned|ning)?|forbid(?:s|den)?|avoid|flag(?:s|ged)?|reject(?:s|ed)?|overclaim|anti[- ]overclaim)\b`))
	rules.Insert("overclaim_universal", compileRule(`(?i)\b100%\s+(?:accurate|accuracy|reliable|reliability|uptime|bug[- ]free|error[- ]free|pass(?:ing)?|secure|safe|guaranteed|working)\b|\b(?:accuracy|uptime|reliability|success\s+rate)\s*(?:of|is|=|:)\s*100%(?:$|[^A-Za-z0-9_])|\b(?:always\s+works|zero\s+(?:bugs|errors|failures)|guaranteed\s+to|completely\s+bug[- ]free)\b`))
	rules.Insert("never_fails", compileRule(`(?i)\bnever\s+fails\b`))
	rules.Insert("never_fails_safe_suffix", compileRule("(?i)^\\s+(?:open|closed|silently|fast)\\b"))
	rules.Insert("overclaim_unbounded", compileRule(`(?i)\b(?:supports?\s+all|handles?\s+every|works?\s+everywhere|fully\s+automated|production[- ]ready)\b`))
	rules.Insert("overclaim_unbacked", compileRule(`(?i)\b(?:all\s+tests\s+pass|every\s+check\s+passes|fully\s+verified)\b`))
	rules.Insert("md_link", compileRule(`\[[^\]]+\]\((<[^>]+>|[^)\s]+)\)`))
	rules.Insert("uri_scheme", compileRule("^[a-zA-Z][a-zA-Z0-9+.-]*://"))
	return rules
}

func suggestDocBases(rel string, skills rt.Set[string]) []string {
	dir := graphParent(rel)
	bases := []string{dir, ""}
	for !skills.Has(dir) {
		if dir == "" {
			return bases
		}
		dir = graphParent(dir)
	}
	parent := graphParent(dir)
	for _, skill := range skills.Items() {
		if skill != bases[0] && !(skill == "") && graphParent(skill) == parent {
			bases = append(bases, skill)
		}
	}
	return bases
}

func suggestDocExists(target string, bases []string, all rt.Set[string]) bool {
	start := 0
	for start < len(target) && target[start] == 47 {
		start++
	}
	clean := target[start:]
	for _, base := range bases {
		var norm string
		if base == "" {
			norm = suggestNormpath(clean)
		} else {
			norm = suggestNormpath(base + "/" + clean)
		}
		if !strings.HasPrefix(norm, "..") && !strings.HasPrefix(norm, "/") && all.Has(norm) {
			return true
		}
	}
	return false
}

func suggestDocRoadmap(rel, name string) bool {
	lower := rt.AsciiLower(name)
	if strings.Contains(lower, "template") || strings.Contains(rt.AsciiLower("/"+rel), "/issue_template/") {
		return false
	}
	if ciIn([]string{"skill.md", "worker.md", "agents.md", "claude.md", "contributing.md", "changelog.md"}, lower) {
		return false
	}
	padded := "/" + rel
	return !suggestAux(rel) && !strings.Contains(padded, "/references/") && !strings.Contains(padded, "/commands/")
}

func suggestDocClaim(prose string, rules rt.Map[string, Pattern]) *rt.Tuple2[string, string] {
	if matches(rules, "keep_100_scope", prose) || matches(rules, "negated_overclaim", prose) {
		return nil
	}
	for _, hit := range captures(rules, "overclaim_universal", prose) {
		return new(rt.Tuple2[string, string]{A: "universal-guarantee", B: hit.Groups[0]})
	}
	for _, hit2 := range captures(rules, "never_fails", prose) {
		if !matches(rules, "never_fails_safe_suffix", prose[hit2.End:]) {
			return new(rt.Tuple2[string, string]{A: "universal-guarantee", B: hit2.Groups[0]})
		}
	}
	for _, hit3 := range captures(rules, "overclaim_unbounded", prose) {
		return new(rt.Tuple2[string, string]{A: "unbounded-coverage", B: hit3.Groups[0]})
	}
	for _, hit4 := range captures(rules, "overclaim_unbacked", prose) {
		return new(rt.Tuple2[string, string]{A: "unbacked-pass-claim", B: hit4.Groups[0]})
	}
	return nil
}

func suggestDocTarget(raw string, template bool, rules rt.Map[string, Pattern]) *string {
	path := mdTrim(raw, "<>")
	fragment, ok := rt.Find(path, "#")
	if !ok {
		fragment = len(path)
	}
	query, ok2 := rt.Find(path, "?")
	if !ok2 {
		query = len(path)
	}
	target := rt.Trim(path[:min(fragment, query)])
	if target == "" || matches(rules, "uri_scheme", target) || strings.HasPrefix(target, "mailto:") || strings.Contains(target, "{{") || strings.Contains(target, "}}") || template && strings.HasPrefix(target, "../") {
		return nil
	}
	return new(target)
}

type SuggestDoc struct {
	Rel      string
	Bases    []string
	Template bool
	Roadmap  bool
}

func suggestDocTasks(line, location string, rules rt.Map[string, Pattern], hits *SuggestDocHits) {
	for _, hit := range captures(rules, "unchecked_task", line) {
		task := rt.Trim(hit.Groups[1])
		if !strings.Contains(task, "<") {
			v, err := jsonx.Parse("{" + location + ",\"task\":" + jsonx.Encode(task) + "}")
			if err != nil {
				v = jsonx.Value{}
			}
			hits.Tasks = append(hits.Tasks, v)
		}
	}
}

func suggestDocScan(doc SuggestDoc, raw string, rules rt.Map[string, Pattern], all rt.Set[string], hits *SuggestDocHits) {
	path := jsonx.Encode(doc.Rel)
	fence := 0
	number := 0
	for _, line := range rt.Lines(raw) {
		number++
		fences := captures(rules, "fence_open", rt.Trim(line))
		if !(len(fences) == 0) {
			fence = suggestFence(fence, fences)
			continue
		}
		if fence > 0 {
			continue
		}
		location := "\"line\":" + strconv.Itoa(number) + ",\"path\":" + path
		if doc.Roadmap && len(hits.Tasks) < 60 {
			suggestDocTasks(line, location, rules, hits)
		}
		prose := replaceMatches(rules, "backtick_span", line, " ")
		if found := suggestDocClaim(prose, rules); found != nil {
			excerpt := jsonx.Encode(firstChars(rt.Trim(line), 140))
			report := "{\"excerpt\":" + excerpt + `,"kind":"` + found.A + `","line":` + strconv.Itoa(number) + ",\"match\":" + jsonx.Encode(found.B) + ",\"path\":" + path + "}"
			v, err := jsonx.Parse(report)
			if err != nil {
				v = jsonx.Value{}
			}
			hits.Claims = append(hits.Claims, v)
		}
		for _, link := range captures(rules, "md_link", prose) {
			found2 := suggestDocTarget(link.Groups[1], doc.Template, rules)
			if found2 == nil {
				continue
			}
			if suggestDocExists(*found2, doc.Bases, all) {
				continue
			}
			v2, err := jsonx.Parse("{" + location + ",\"target\":" + jsonx.Encode(*found2) + "}")
			if err != nil {
				v2 = jsonx.Value{}
			}
			hits.Links = append(hits.Links, v2)

		}
	}
}

func suggestFence(fence int, fences []Hit) int {
	ticks := len(fences[0].Groups[1])
	if fence == 0 {
		fence = ticks
	} else if ticks >= fence {
		fence = 0
	}
	return fence
}

func suggestDocs(h *Host, root string, files []string, all rt.Set[string]) ([]jsonx.Value, []jsonx.Value, []jsonx.Value) {
	var skills rt.Set[string]
	for _, rel := range files {
		if strings.HasSuffix(rel, "/SKILL.md") || rel == "SKILL.md" {
			skills.Insert(graphParent(rel))
		}
	}
	hits := SuggestDocHits{}
	rules := suggestDocRules()
	for _, rel2 := range files {
		if !strings.HasSuffix(rt.AsciiLower(rel2), ".md") {
			continue
		}
		path := nativeJoin(root, rel2)
		meta, err := h.Fs.StatFollow(path)
		if err != nil {
			continue
		}
		if meta.Kind != sys.KindFile || meta.Len > 512000 {
			continue
		}
		raw, err := h.Fs.ReadText(path)
		if err != nil {
			continue
		}
		name := structureLeaf(rel2)
		doc := SuggestDoc{
			Rel:      rel2,
			Bases:    suggestDocBases(rel2, skills),
			Template: strings.HasSuffix(name, ".template.md"),
			Roadmap:  suggestDocRoadmap(rel2, name),
		}
		suggestDocScan(doc, raw, rules, all, &hits)
	}
	return hits.Claims, hits.Links, hits.Tasks
}
