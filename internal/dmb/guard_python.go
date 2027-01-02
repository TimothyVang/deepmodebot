package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func guardCallArgs(text string, open int) string {
	depth := 0
	end := len(text)
	for i := open; i < end; i++ {
		b := text[i]
		if b == 40 {
			depth++
		}
		if b == 41 {
			depth--
			if depth == 0 {
				return text[open+1 : i]
			}
		}
	}
	return text[open+1 : len(text)]
}

type GuardPython struct {
	Object     Pattern
	UnsafeYaml Pattern
	Yaml       Pattern
	SafeLoader Pattern
}

func guardPythonRules() GuardPython {
	return GuardPython{
		Object:     compileRule(`\b(pickle|marshal)\.(loads?)\s*\(`),
		UnsafeYaml: compileRule(`\byaml\.(unsafe_load(?:_all)?|full_load(?:_all)?)\s*\(`),
		Yaml:       compileRule(`\byaml\.(load(?:_all)?)\s*\(`),
		SafeLoader: compileRule("\\b(?:C?SafeLoader|C?BaseLoader)\\b"),
	}
}

func guardPythonLine(rules GuardPython, clean, line string, offset int) []string {
	var out []string
	if found := findRule(rules.Object, line, 0); found != nil {
		out = append(out, "Unsafe `"+found.Groups[1]+"."+found.Groups[2]+"` deserialization.")
	}
	from := 0
	for {
		found2 := findRule(rules.UnsafeYaml, line, from)
		if found2 == nil {
			break
		}
		out = append(out, "Unsafe `yaml."+found2.Groups[1]+"()` deserialization; use `yaml.safe_load()`.")
		from = found2.End
	}
	from = 0
	for {
		found2 := findRule(rules.Yaml, line, from)
		if found2 == nil {
			break
		}
		if findRule(rules.SafeLoader, guardCallArgs(clean, offset+found2.End-1), 0) == nil {
			out = append(out, "Unsafe `yaml."+found2.Groups[1]+"()` without SafeLoader/CSafeLoader/BaseLoader.")
		}
		from = found2.End
	}
	return out
}

func guardPython(rel, text string, catalog []GuardRule, added *rt.Set[int]) []SlopFinding {
	var rows []SlopFinding
	if isTestPath(rel) {
		return rows
	}
	if !strings.Contains(text, "yaml") && !strings.Contains(text, "pickle") && !strings.Contains(text, "marshal") {
		return rows
	}
	rules := guardPythonRules()
	clean := pyStrip(text, false)
	start := 0
	number := 0
	for start < len(clean) {
		end := start
		for end < len(clean) && clean[end] != 10 {
			end++
		}
		number++
		var wanted bool
		if added != nil {
			wanted = added.Has(number)
		} else {
			wanted = true
		}
		line := clean[start:end]
		if wanted && !(rt.Trim(line) == "") {
			for _, message := range guardPythonLine(rules, clean, line, start) {
				rows = append(rows, guardFinding(catalog, "AI068", rel, number, message))
			}
		}
		start = end + 1
	}
	return rows
}
