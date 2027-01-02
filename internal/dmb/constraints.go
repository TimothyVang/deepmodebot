package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type OwnerRule struct {
	Pattern Pattern
	Owners  []string
}

func ownerPattern(glob string) Pattern {
	i := 0
	for i < len(glob) && glob[i] == 47 {
		i++
	}
	var regex strings.Builder
	regex.WriteString("^")
	if !strings.Contains(glob[i:len(glob)], "/") {
		regex.WriteString("(?:.*/)?")
	}
	for i < len(glob) {
		c := rt.DecodeChar(glob, i)
		i += c.Len
		if c.C == 42 {
			if i < len(glob) && glob[i] == 42 {
				i++
				regex.WriteString(".*")
			} else {
				regex.WriteString("[^/]*")
			}
		} else if c.C == 63 {
			regex.WriteString("[^/]")
		} else {
			literal := glob[i-c.Len : i]
			if strings.Contains("\\.^$|()[]{}+", literal) {
				regex.WriteString("\\")
			}
			regex.WriteString(literal)
		}
	}
	var v string
	if strings.HasSuffix(glob, "/") {
		v = ".*"
	} else {
		v = "(?:/.*)?$"
	}
	regex.WriteString(v)
	return compileRule(regex.String())
}

func ownerWords(line string) []string {
	var words []string
	var word strings.Builder
	for c := range rt.Chars(line) {
		if c == 35 {
			break
		}
		if rt.IsSpace(c) {
			if !(word.String() == "") {
				words = append(words, word.String())
				word.Reset()
			}
		} else {
			word.WriteRune(rune(c))
		}
	}
	if !(word.String() == "") {
		words = append(words, word.String())
	}
	return words
}

func ownershipRules(files rt.Map[string, string]) []OwnerRule {
	var rules []OwnerRule
	for _, path := range []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS"} {
		found := files.Lookup(path)
		if found == nil {
			continue
		}
		for _, line := range rt.Lines(*found) {
			words := ownerWords(line)
			if len(words) == 0 {
				continue
			}
			rules = append(rules, OwnerRule{Pattern: ownerPattern(words[0]), Owners: slices.Clone(words[1:len(words)])})
		}
		break
	}
	return rules
}

func intelOwners(rules []OwnerRule, path string) []string {
	n := len(rules)
	for n > 0 {
		n--
		if findRule(rules[n].Pattern, path, 0) != nil {
			return slices.Clone(rules[n].Owners)
		}
	}
	return []string{}
}

type IntelLink struct {
	Excerpt string `json:"excerpt,required"`
	Line    int    `json:"line,required"`
	Path    string `json:"path,required"`
}

func resolveDocLink(doc, target string) string {
	parts := rt.Split(doc, "/")
	_, _ = rt.Pop(&parts)
	path := rt.Replace(target, "\\", "/")
	if strings.HasPrefix(path, "/") {
		return ""
	}
	for _, part := range rt.Split(path, "/") {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			if _, ok2 := rt.Pop(&parts); !ok2 {
				return ""
			}
		} else {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "/")
}

func constraintTargets(doc, line string, files rt.Map[string, string], links rt.Map[string, Pattern]) rt.Set[string] {
	var targets rt.Set[string]
	var token strings.Builder
	for c := range rt.Chars(line) {
		if wordChar(c) || c == 46 || c == 47 || c == 45 {
			token.WriteRune(rune(c))
		} else if !(token.String() == "") {
			if files.Lookup(token.String()) != nil {
				targets.Insert(token.String())
			}
			token.Reset()
		}
	}
	if !(token.String() == "") && files.Lookup(token.String()) != nil {
		targets.Insert(token.String())
	}
	for _, hit := range captures(links, "target", line) {
		path := resolveDocLink(doc, hit.Groups[1])
		if files.Lookup(path) != nil {
			targets.Insert(path)
		}
	}
	return targets
}

func constraintIndex(files rt.Map[string, string]) rt.Map[string, []IntelLink] {
	var links rt.Map[string, Pattern]
	links.Insert("target", compileRule(`\]\(([^)#]+)(?:#[^)]*)?\)`))
	var index rt.Map[string, []IntelLink]
	var docs []string
	for _, path := range files.Keys() {
		if intelLang(path) == "markdown" {
			docs = append(docs, path)
		}
	}
	rt.Sort(docs)
	for _, doc := range docs {
		found := files.Lookup(doc)
		if found == nil {
			continue
		}
		n := 0
		for _, line := range rt.Lines(*found) {
			n++
			found2 := safeExcerpt(line)
			if found2 == nil {
				continue
			}
			targets := constraintTargets(doc, line, files, links)
			for _, target := range targets.Items() {
				entries, _ := index.GetClone(target)
				if len(entries) >= 8 {
					continue
				}
				entries = append(entries, IntelLink{Excerpt: *found2, Line: n, Path: doc})
				index.Insert(target, entries)
			}
		}
	}
	return index
}
