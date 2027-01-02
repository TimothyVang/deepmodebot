package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func isTestPath(rel string) bool {
	low := rt.AsciiLower(rel)
	for _, dir := range []string{"tests/", "test/", "spec/", "__tests__/", "fixtures/", "evals/"} {
		if strings.HasPrefix(low, dir) || strings.Contains(low, "/"+dir) {
			return true
		}
	}
	parts := rt.Split(low, "/")
	name, _ := rt.Pop(&parts)
	return strings.HasPrefix(name, "test_") || strings.Contains(name, "_test.") || strings.Contains(name, ".test.") || strings.Contains(name, ".spec.")
}

func isJsoncPath(rel string) bool {
	low := rt.AsciiLower(rt.Replace(rt.Trim(rel), "\\", "/"))
	parts := rt.Split(low, "/")
	name, _ := rt.Pop(&parts)
	if strings.HasSuffix(name, ".jsonc") || strings.HasSuffix(name, "devcontainer.json") {
		return true
	}
	return strings.HasSuffix(name, ".json") && (strings.HasPrefix(name, "tsconfig.") || strings.HasPrefix(name, "jsconfig.") || strings.Contains("/"+low, "/.vscode/"))
}

func guardPromptPath(rel string) bool {
	low := rt.AsciiLower(rel)
	parts := rt.Split(low, "/")
	name, _ := rt.Pop(&parts)
	switch name {
	case "skill.md", "agents.md", "claude.md", "gemini.md", "worker.md", "rules.md":
		return true
	default:
	}
	for _, part := range []string{".omp/", ".claude/", ".agents/", ".cursor/rules/", ".deepmodebot/guardrails/"} {
		if strings.Contains(low, part) {
			return true
		}
	}
	return false
}

func guardDocPatterns() rt.Map[string, Pattern] {
	var rules rt.Map[string, Pattern]
	rules.Insert("inline_code", compileRule("`[^`\\n]+`"))
	rules.Insert("fence_open", compileRule("^[ \\t]*(`{3,}|~{3,})"))
	rules.Insert("overclaim", compileRule(`(?i)\b(?:100%\s+(?:bug[- ]free|accurate|reliable|safe|guaranteed|error[- ]free|hallucination[- ]free)|zero\s+(?:bugs|defects|hallucinations)\s+guaranteed|completely\s+bug[- ]free|guaranteed\s+to\s+(?:never\s+fail|always\s+work|be\s+bug[- ]free)|never\s+fails\s+under\s+any\s+circumstances?)\b`))
	rules.Insert("omitted_image", compileRule(`(?i)\[(?:\d+\s+)?images?\s+omitted\b`))
	rules.Insert("bullet_head", compileRule(`^[ \t]*(?:[-*]|\d+\.)[ \t]+`))
	rules.Insert("vague_phrase", compileRule(`(?i)\b(?:try\s+to|if\s+possible|do\s+your\s+best|whenever\s+convenient|as\s+much\s+as\s+possible)\b`))
	rules.Insert("negative_head", compileRule(`(?i)^[ \t]*(?:[-*]|\d+\.)[ \t]+(?:never|do\s+not|don't|avoid)\b`))
	rules.Insert("replacement_cue", compileRule(`(?i)(?:\binstead\b|\buse\b|\brather\b|\breplace\b|\bmust\b|->|→)`))
	rules.Insert("contradict_always", compileRule(`(?i)\b(?:always|must)\s+([a-z][a-z0-9_-]{2,}(?:\s+[a-z][a-z0-9_-]{2,}){1,3})\b`))
	rules.Insert("contradict_never", compileRule(`(?i)\b(?:never|must\s+not|do\s+not)\s+([a-z][a-z0-9_-]{2,}(?:\s+[a-z][a-z0-9_-]{2,}){1,3})\b`))
	rules.Insert("win_user_path", compileRule(`[A-Za-z]:[\\/]Users[\\/]([A-Za-z0-9._-]{2,})[\\/]`))
	rules.Insert("unix_user_path", compileRule("/(?:Users|home)/([A-Za-z0-9._-]{2,})/"))
	rules.Insert("doc_placeholder", compileRule(`\[(?:TBD|TODO|FIXME|INSERT[_A-Z0-9\s]{2,}|FILL[_\s]+IN[^\]]*)\]`))
	rules.Insert("lorem_ipsum", compileRule(`(?i)\blorem\s+ipsum\b`))
	rules.Insert("md_link", compileRule(`\[[^\]]+\]\(([^)\s]+)\)`))
	return rules
}

func guardPersonalPath(rules rt.Map[string, Pattern], line string) bool {
	if strings.Contains(line, "Users") {
		safe := []string{"public", "default", "all users", "user", "username", "name", "example"}
		for _, hit := range captures(rules, "win_user_path", line) {
			if !slices.Contains(safe, rt.AsciiLower(hit.Groups[1])) {
				return true
			}
		}
	}
	if strings.Contains(line, "/Users/") || strings.Contains(line, "/home/") {
		safe := []string{"runner", "ubuntu", "root", "user", "username", "name", "example", "alice", "bob"}
		for _, hit := range captures(rules, "unix_user_path", line) {
			if !slices.Contains(safe, rt.AsciiLower(hit.Groups[1])) {
				return true
			}
		}
	}
	return false
}

func guardPlaceholder(rules rt.Map[string, Pattern], line string) bool {
	if matches(rules, "lorem_ipsum", line) {
		return true
	}
	if !strings.Contains(line, "[") {
		return false
	}
	for _, hit := range captures(rules, "doc_placeholder", line) {
		if hit.End == len(line) || line[hit.End] != 40 {
			return true
		}
	}
	return false
}

func guardDocLink(h *Host, root string, rel, target string, number int, catalog []GuardRule) *SlopFinding {
	for _, prefixValue := range []string{"http://", "https://", "mailto:", "skill://", "file://", "#"} {
		if strings.HasPrefix(target, prefixValue) {
			return nil
		}
	}
	if strings.Contains(target, "#") && strings.Contains("/"+rel, "/skills/") {
		return new(guardFinding(catalog, "ai082", rel, number, "Anchor link `"+target+"` is unsupported in skill docs."))
	}
	part := percentUnquote(rt.Split(rt.Split(target, "#")[0], "?")[0])
	if part == "" {
		return nil
	}
	var path string
	if strings.HasPrefix(part, "/") {
		path = nativeJoin(root, part[1:len(part)])
	} else {
		dirs := rt.Split(rel, "/")
		_, _ = rt.Pop(&dirs)
		path = nativeJoin(nativeJoin(root, strings.Join(dirs, "/")), part)
	}
	candidate := rt.NormalizePathIn(rt.HostFlavor(), path)
	v, _ := inside(h, candidate, root)
	if !v {
		return new(guardFinding(catalog, "ai067", rel, number, "Markdown link `"+target+"` escapes repository root."))
	}
	v2, _ := h.Fs.Exists(candidate)
	if !v2 {
		return new(guardFinding(catalog, "ai082", rel, number, "Broken local Markdown link `"+target+"`."))
	}
	return nil
}

func guardDocPhrase(raw string) string {
	return strings.Join(rt.Fields(rt.AsciiLower(raw)), " ")
}

type GuardDocument struct {
	Base   string
	Rel    string
	Prompt bool
	Custom bool
	Rules  rt.Map[string, Pattern]
}

type GuardDirectives struct {
	Always rt.Set[string]
	Never  rt.Map[string, int]
}

func guardDocSkipped(rel string) bool {
	if isTestPath(rel) {
		return true
	}
	for _, prefixValue := range []string{"docs/evidence/", "docs/research/", "evals/", "trending/", "plugins/deepmodebot/skills/deepmodebot/references/100-ai-guardrails.md", "docs/llms-full.txt"} {
		if strings.HasPrefix(rel, prefixValue) {
			return true
		}
	}
	return false
}

// Opening and closing markers are excluded along with the example between them.
func guardDocProse(rules rt.Map[string, Pattern], raw string, fence *string) *string {
	if strings.Contains(raw, "```") || strings.Contains(raw, "~~~") {
		markers := captures(rules, "fence_open", raw)
		if !(len(markers) == 0) {
			marker := markers[0].Groups[1]
			if *fence == "" {
				*fence = marker
			} else if strings.HasPrefix(marker, *fence) && rt.Trim(raw[markers[0].End:len(raw)]) == "" {
				*fence = ""
			}
			return nil
		}
	}
	if !(*fence == "") || raw == "" {
		return nil
	}
	var clean string
	if strings.Contains(raw, "`") {
		clean = replaceMatches(rules, "inline_code", raw, " ")
	} else {
		clean = raw
	}
	if len(clean) > 4096 {
		return new(firstChars(clean, 4096))
	}
	return new(clean)
}

func guardDocDirectives(rules rt.Map[string, Pattern], line string, number int, directives *GuardDirectives) {
	for _, hit := range captures(rules, "contradict_always", line) {
		directives.Always.Insert(guardDocPhrase(hit.Groups[1]))
	}
	for _, hit2 := range captures(rules, "contradict_never", line) {
		key := guardDocPhrase(hit2.Groups[1])
		if directives.Never.Lookup(key) == nil {
			directives.Never.Insert(key, number)
		}
	}
}

func guardDocConflict(doc GuardDocument, directives GuardDirectives, catalog []GuardRule) *SlopFinding {
	var conflicts []string
	for _, key := range directives.Never.Keys() {
		if directives.Always.Has(key) {
			conflicts = append(conflicts, key)
		}
	}
	if len(conflicts) == 0 {
		return nil
	}
	rt.Sort(conflicts)
	phrase := conflicts[0]
	ln, ok := directives.Never.Get(phrase)
	if !ok {
		ln = 1
	}
	return new(guardFinding(catalog, "ai073", doc.Rel, ln, "Contradictory ALWAYS vs NEVER directive on `"+phrase+"`."))
}

func guardDocLine(doc GuardDocument, row SlopLine, catalog []GuardRule, out *[]SlopFinding) {
	if matches(doc.Rules, "overclaim", row.Text) {
		*out = append(*out, guardFinding(catalog, "ai001", doc.Rel, row.Number, "Unbacked universal guarantee in prose."))
	}
	if strings.Contains(row.Text, "[") && matches(doc.Rules, "omitted_image", row.Text) {
		*out = append(*out, guardFinding(catalog, "ai003", doc.Rel, row.Number, "Transcript/report references omitted image output."))
	}
	if guardPlaceholder(doc.Rules, row.Text) {
		*out = append(*out, guardFinding(catalog, "ai081", doc.Rel, row.Number, "Unfinished placeholder marker left in Markdown document."))
	}
	if !doc.Prompt {
		return
	}
	if matches(doc.Rules, "bullet_head", row.Text) && matches(doc.Rules, "vague_phrase", row.Text) {
		*out = append(*out, guardFinding(catalog, "ai071", doc.Rel, row.Number, "Vague hedging phrase in agent rule/skill directive."))
	}
	if doc.Custom && matches(doc.Rules, "negative_head", row.Text) && !matches(doc.Rules, "replacement_cue", row.Text) {
		*out = append(*out, guardFinding(catalog, "ai080", doc.Rel, row.Number, "Negative-only rule omits replacement pattern."))
	}
	if guardPersonalPath(doc.Rules, row.Text) {
		*out = append(*out, guardFinding(catalog, "ai074", doc.Rel, row.Number, "Hardcoded personal workstation path in shared prompt/rule file."))
	}
}

func guardDocLinks(h *Host, doc GuardDocument, row SlopLine, catalog []GuardRule, out *[]SlopFinding) {
	if !strings.Contains(row.Text, "](") {
		return
	}
	for _, hit := range captures(doc.Rules, "md_link", row.Text) {
		if hit.Start > 0 && row.Text[hit.Start-1] == 33 {
			continue
		}
		if found := guardDocLink(h, doc.Base, doc.Rel, rt.Trim(hit.Groups[1]), row.Number, catalog); found != nil {
			*out = append(*out, *found)
		}
	}
}

func guardDocSections(doc GuardDocument, text string, catalog []GuardRule, out *[]SlopFinding) {
	if (doc.Rel == "SKILL.md" || strings.HasSuffix(doc.Rel, "/SKILL.md")) && guardFrontmatter(text) == nil {
		*out = append(*out, guardFinding(catalog, "ai076", doc.Rel, 1, "SKILL.md is missing `---` YAML frontmatter."))
	}
	if strings.HasPrefix(doc.Rel, "docs/specs/") && strings.HasSuffix(doc.Rel, ".md") {
		lower := rt.AsciiLower(text)
		if !strings.Contains(lower, "acceptance") || !strings.Contains(lower, "non-goal") && !strings.Contains(lower, "non goal") {
			*out = append(*out, guardFinding(catalog, "ai083", doc.Rel, 1, "Spec Markdown is missing Acceptance or Non-Goals sections."))
		}
	}
	if doc.Custom && strings.HasSuffix(doc.Rel, ".md") {
		var empty bool
		if found := guardFrontmatter(text); found != nil {
			empty = found.B == ""
		} else {
			empty = true
		}
		if empty {
			*out = append(*out, guardFinding(catalog, "ai076", doc.Rel, 1, "Custom guardrail file is missing `---` frontmatter or directive body."))
		}
	}
}

func guardDocs(h *Host, root string, rel, text string, catalog []GuardRule) []SlopFinding {
	if guardDocSkipped(rel) {
		return []SlopFinding{}
	}
	v, err := realPath(h, root)
	if err != nil {
		v = root
	}
	doc := GuardDocument{
		Base:   v,
		Rel:    rel,
		Rules:  guardDocPatterns(),
		Prompt: guardPromptPath(rel),
		Custom: strings.HasPrefix(rel, ".deepmodebot/guardrails/"),
	}
	var out []SlopFinding
	directives := GuardDirectives{}
	fence := ""
	number := 0
	for _, raw := range rt.Lines(text) {
		number++
		found := guardDocProse(doc.Rules, raw, &fence)
		if found == nil {
			continue
		}
		if doc.Prompt {
			guardDocDirectives(doc.Rules, *found, number, &directives)
		}
		row := SlopLine{Number: number, Text: *found}
		guardDocLine(doc, row, catalog, &out)
		guardDocLinks(h, doc, row, catalog, &out)
	}
	if found := guardDocConflict(doc, directives, catalog); found != nil {
		out = append(out, *found)
	}
	guardDocSections(doc, text, catalog, &out)
	return out
}
