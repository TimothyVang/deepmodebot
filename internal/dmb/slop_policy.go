package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func slopXMLAttr(tag, key string) *string {
	for _, quote := range []string{"\"", "'"} {
		needle := key + "=" + quote
		i, ok := rt.Find(tag, needle)
		if !ok {
			continue
		}
		start := i + len(needle)
		size, ok2 := rt.Find(tag[start:len(tag)], quote)
		if !ok2 {
			continue
		}
		return new(tag[start : start+size])
	}
	return nil
}

func slopStripComments(xml string) string {
	var out strings.Builder
	pos := 0
	for pos < len(xml) {
		start, ok := rt.Find(xml[pos:len(xml)], "<!--")
		if !ok {
			out.WriteString(xml[pos:len(xml)])
			break
		}
		out.WriteString(xml[pos : pos+start])
		pos += start + 4
		end, ok2 := rt.Find(xml[pos:len(xml)], "-->")
		if !ok2 {
			break
		}
		end2 := pos + end
		for i := pos; i < end2; i++ {
			if xml[i] == 10 {
				out.WriteString("\n")
			}
		}
		pos += end + 3
	}
	return out.String()
}

func slopPolicyXML(h *Host, root string, staged bool) string {
	path := ".deepmodebot/policy.xml"
	if staged {
		if found := slopSource(h, root, path, true, 67108864); found != nil {
			return slopStripComments(*found)
		}
	}
	return slopStripComments(rt.Or(slopSource(h, root, path, false, 67108864), ""))
}

func slopSuppressionPaths(xml string) []string {
	var paths []string
	for _, raw := range rt.Split(xml, "\n") {
		line := rt.Trim(raw)
		if !strings.HasPrefix(line, "<allow-suppression ") {
			continue
		}
		if rt.Trim(rt.Or(slopXMLAttr(line, "reason"), "")) == "" {
			continue
		}
		found := slopXMLAttr(line, "path")
		if found == nil {
			continue
		}
		if !slices.Contains(paths, *found) {
			paths = append(paths, *found)
		}
	}
	rt.Sort(paths)
	return paths
}

func slopAllowedSuppressions(h *Host, root string, staged bool) []string {
	return slopSuppressionPaths(slopPolicyXML(h, root, staged))
}

func policyGo(xml string) bool {
	rule := compileRule(`(?i)<runtime\b[^>]*\blanguage\s*=\s*["']go["']`)
	return findRule(rule, slopStripComments(xml), 0) != nil
}

func slopNoPython(xml string) bool {
	start := 0
	for start < len(xml) {
		i, ok := rt.Find(xml[start:len(xml)], "<runtime")
		if !ok {
			break
		}
		start += i
		end, ok2 := rt.Find(xml[start:len(xml)], ">")
		if !ok2 {
			break
		}
		value := rt.Or(slopXMLAttr(xml[start:start+end], "no-python"), "")
		subject := rt.AsciiLower(rt.Trim(value))
		switch subject {
		case "yes", "true", "1":
			return true
		default:
		}
		start += end + 1
	}
	return false
}

func slopPythonExempt(rel string) bool {
	path := rt.AsciiLower(rt.Replace(rel, "\\", "/"))
	var start int
	if strings.HasPrefix(path, "./") {
		start = 2
	} else {
		start = 0
	}
	low := path[start:len(path)]
	return strings.HasPrefix(low, "evals/") || strings.HasPrefix(low, "docs/evidence/") || strings.HasPrefix(low, "fixtures/") || strings.HasPrefix(low, "tests/fixtures/")
}

func slopPythonShebang(text string) bool {
	var start int
	if len(text) >= 3 && text[0] == 239 && text[1] == 187 && text[2] == 191 {
		start = 3
	} else {
		start = 0
	}
	first := rt.Trim(rt.SplitN(text[start:len(text)], "\n", 2)[0])
	return strings.HasPrefix(first, "#!") && strings.Contains(rt.AsciiLower(first), "python")
}

func slopPythonTarget(h *Host, root, rel string, staged bool) bool {
	if slopPythonExempt(rel) {
		return false
	}
	parts := rt.Split(rt.Replace(rel, "\\", "/"), "/")
	name := parts[len(parts)-1]
	fields := rt.Split(name, ".")
	var ext string
	if len(fields) < 2 || len(fields) == 2 && fields[0] == "" {
		ext = ""
	} else {
		ext = rt.AsciiLower(fields[len(fields)-1])
	}
	switch ext {
	case "py", "pyw", "pyi", "pyx", "pxd", "ipynb":
		return true
	case "":
		return slopPythonShebang(rt.Or(slopSource(h, root, rel, staged, 4096), ""))
	default:
		return false
	}
}

func slopQuotedSpec(raw string) *string {
	text := rt.Trim(raw)
	if !strings.HasPrefix(text, "'") && !strings.HasPrefix(text, "\"") {
		return nil
	}
	size, ok := rt.Find(text[1:len(text)], text[:1])
	if !ok {
		return nil
	}
	spec := rt.Trim(text[1 : 1+size])
	if spec == "" {
		return nil
	}
	start := 0
	for strings.HasPrefix(spec[start:len(spec)], "./") {
		start += 2
	}
	return new(spec[start:len(spec)])
}

func slopFromSpec(line string) *string {
	pos := 0
	for pos < len(line) {
		i, ok := rt.Find(line[pos:len(line)], "from")
		if !ok {
			break
		}
		pos += i + 4
		if pos == 4 || pos == len(line) {
			continue
		}
		b := line[pos-5]
		if b != 32 && b != 9 && b != 125 && b != 42 {
			continue
		}
		c := line[pos]
		if c != 32 && c != 39 && c != 34 && c != 9 && c != 10 && c != 12 && c != 13 {
			continue
		}
		if found := slopQuotedSpec(line[pos:len(line)]); found != nil {
			return new(*found)
		}
	}
	return nil
}

func slopModule(raw string) string {
	name, _ := rt.At(rt.Fields(raw), 0)
	end := len(name)
	for end > 0 && (name[end-1] == 44 || name[end-1] == 59) {
		end--
	}
	return rt.Replace(name[:end], ".", "/")
}

func slopImports(raw string) []string {
	line := rt.Trim(raw)
	if strings.HasPrefix(line, "from ") {
		name := slopModule(line[5:len(line)])
		if !(name == "") {
			return []string{name}
		}
	}
	if !strings.HasPrefix(line, "import ") && !strings.HasPrefix(line, "export ") {
		return []string{}
	}
	if found := slopFromSpec(line); found != nil {
		return []string{*found}
	}
	if strings.HasPrefix(line, "export ") {
		return []string{}
	}
	rest := line[7:len(line)]
	if found2 := slopQuotedSpec(rest); found2 != nil {
		return []string{*found2}
	}
	var names []string
	for _, part := range rt.Split(rt.Split(rest, "#")[0], ",") {
		name := slopModule(part)
		if !(name == "") && !strings.HasPrefix(name, "{") && !strings.HasPrefix(name, "*") {
			names = append(names, name)
		}
	}
	return names
}

func slopGlobSegment(pattern, text string) bool {
	p := 0
	tValue := 0
	star := 0
	retry := 0
	for tValue < len(text) {
		ch := rt.DecodeChar(text, tValue)
		if p < len(pattern) {
			token := rt.DecodeChar(pattern, p)
			if token.C == 63 || token.C == ch.C {
				p += token.Len
				tValue += ch.Len
				continue
			}
			if token.C == 42 {
				for p < len(pattern) && pattern[p] == 42 {
					p++
				}
				star = p
				retry = tValue
				continue
			}
		}
		if star == 0 {
			return false
		}
		retry += rt.DecodeChar(text, retry).Len
		p = star
		tValue = retry
	}
	for p < len(pattern) && pattern[p] == 42 {
		p++
	}
	return p == len(pattern)
}

func slopGlob(pattern, path string) bool {
	parts := rt.Split(rt.Replace(path, "\\", "/"), "/")
	current := rt.Filled[bool](len(parts)+1, false)
	current[0] = true
	for _, seg := range rt.Split(rt.Replace(pattern, "\\", "/"), "/") {
		next := rt.Filled[bool](len(parts)+1, false)
		if seg == "**" {
			next[0] = current[0]
		}
		for i := range len(parts) {
			if seg == "**" {
				next[i+1] = current[i+1] || next[i]
			} else {
				next[i+1] = current[i] && slopGlobSegment(seg, parts[i])
			}
		}
		current = next
	}
	return current[len(parts)]
}

type SlopBoundary struct {
	From   string
	To     string
	Reason string
}

func slopBudget(out *[]SlopFinding, path string, tag, text string) {
	bytesValue := rt.Try(rt.ParseCount(rt.Or(slopXMLAttr(tag, "max-bytes"), ""))).Option()
	if bytesValue != nil && len(text) > *bytesValue {
		*out = append(*out, SlopFinding{
			Severity: "P1",
			Rule:     "budget-max-bytes",
			File:     path,
			Line:     1,
			Message:  path + " is " + strconv.Itoa(len(text)) + " B > budget " + strconv.Itoa(*bytesValue) + " B.",
			Fix:      "Trim file or split into references.",
		})
	}
	lines := rt.Try(rt.ParseCount(rt.Or(slopXMLAttr(tag, "max-lines"), ""))).Option()
	if lines != nil {
		count := 0
		for range rt.Lines(text) {
			count++
		}
		if count > *lines {
			*out = append(*out, SlopFinding{
				Severity: "P1",
				Rule:     "budget-max-lines",
				File:     path,
				Line:     1,
				Message:  path + " is " + strconv.Itoa(count) + " L > budget " + strconv.Itoa(*lines) + " L.",
				Fix:      "Trim file to stay within policy.xml budget.",
			})
		}
	}
}

func slopCheckImports(out *[]SlopFinding, rel, text string, rules []SlopBoundary) {
	number := 0
	for _, line := range rt.Lines(text) {
		number++
		for _, target := range slopImports(line) {
			for _, rule := range rules {
				if slopGlob(rule.To, target) {
					*out = append(*out, SlopFinding{
						Severity: "P1",
						Rule:     "arch-boundary",
						File:     rel,
						Line:     number,
						Message:  "Forbidden import `" + target + "` violates policy.xml (" + rule.Reason + ").",
						Fix:      "Route through an allowed interface/service layer.",
					})
				}
			}
		}
	}
}

func slopPolicy(h *Host, root string, changed []string, staged bool) []SlopFinding {
	xml := slopPolicyXML(h, root, staged)
	out, rules := slopPolicyBoundaries(h, root, staged, xml)
	if slopNoPython(xml) {
		for _, rel := range changed {
			if !slopPythonTarget(h, root, rel, staged) {
				continue
			}
			if policyGo(xml) {
				out = append(out, SlopFinding{
					Severity: "P0",
					Rule:     "go-only-no-python",
					File:     rel,
					Line:     1,
					Message:  "Python runtime script `" + rel + "` violates the Go runtime policy.",
					Fix:      "Implement runtime logic in Go under `cmd/` or `internal/`.",
				})
				continue
			}
			out = append(out, SlopFinding{
				Severity: "P0",
				Rule:     "rust-only-no-python",
				File:     rel,
				Line:     1,
				Message:  "Python runtime script `" + rel + "` added or modified under Rust-only policy (`no-python=\"true\"` in `.deepmodebot/policy.xml`).",
				Fix:      "Implement runtime logic in the Rust workspace (`native/`) instead of adding or editing Python scripts.",
			})

		}
	}
	if len(rules) == 0 {
		return out
	}
	for _, rel := range changed {
		var active []SlopBoundary
		for _, rule := range rules {
			if slopGlob(rule.From, rel) {
				active = append(active, rule)
			}
		}
		if len(active) == 0 {
			continue
		}
		found := slopSource(h, root, rel, staged, 4194304)
		if found == nil {
			continue
		}
		slopCheckImports(&out, rel, *found, active)
	}
	return out
}

func slopPolicyBoundaries(h *Host, root string, staged bool, xml string) ([]SlopFinding, []SlopBoundary) {
	var out []SlopFinding
	var rules []SlopBoundary
	for _, line := range rt.Lines(xml) {
		tag := rt.Trim(line)
		if strings.HasPrefix(tag, "<file ") {
			found := slopXMLAttr(tag, "path")
			if found == nil {
				continue
			}
			found2 := slopSource(h, root, *found, staged, 67108864)
			if found2 == nil {
				continue
			}
			slopBudget(&out, *found, tag, *found2)
		} else if strings.HasPrefix(tag, "<forbid ") {
			found := slopXMLAttr(tag, "from")
			if found == nil {
				continue
			}
			found2 := slopXMLAttr(tag, "to")
			if found2 == nil {
				continue
			}
			reason := rt.Or(slopXMLAttr(tag, "reason"), *found+" must not import "+*found2)
			rules = append(rules, SlopBoundary{From: *found, To: *found2, Reason: reason})
		}
	}
	return out, rules
}
