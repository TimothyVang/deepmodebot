package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type PtGistRules struct {
	Finding Pattern
	Verdict Pattern
	Item    Pattern
	Row     Pattern
	Phrase  Pattern
	Divider Pattern
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *PtGistRules) SetDefaults() {
	v.Finding = compileRule(`^\s*[-*]?\s*\**(P[012])\b[^—\n]*—\s*(.+)$`)
	v.Verdict = compileRule("(?i)(VERDICT:\\s*(?:NOT )?DONE|^`?(?:panel|conversation):\\s*[^\\n]+)")
	v.Item = compileRule(`(?i)^\s*(?:\d+[.)]|[-*])\s*\*\*(.+?)[:.]?\s+(fixed|dismissed)\.?\*\*\s*(.*)$`)
	v.Row = compileRule("(?i)^\\|\\s*([^|]*[^\\s|])\\s*\\|\\s*\\*\\*(fixed|dismissed)(?: in `?[0-9a-f]{7,40}`?)?\\*\\*[:.]?\\s*(.*?)\\s*\\|?$")
	v.Phrase = compileRule("(?i)\\*\\*(fixed|dismissed)(?: in `?[0-9a-f]{7,40}`?)?\\*\\*")
	v.Divider = compileRule(`^\|\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?$`)
}

func ptSentences(line string) []string {
	start := 0
	i := 0
	var out []string
	for i < len(line) {
		b := line[i]
		i++
		if (b == 46 || b == 33 || b == 63) && i < len(line) {
			end := i
			for i < len(line) {
				next := rt.DecodeChar(line, i)
				if !rt.IsSpace(next.C) {
					break
				}
				i += next.Len
			}
			if end < i {
				out = append(out, line[start:end])
				start = i
			}
		}
	}
	if start < len(line) {
		out = append(out, line[start:])
	}
	return out
}

func ptAnswer(p PtGistRules, line string) *Hit {
	if found := findRule(p.Item, line, 0); found != nil {
		return new(rt.Clone(*found))
	}
	return findRule(p.Row, line, 0)
}

func ptProseAnswers(p PtGistRules, lines []string, limit *int) []string {
	var answers []string
	end := len(lines)
	for i := 1; i < end; i++ {
		line := lines[i]
		if found := ptAnswer(p, line); found != nil {
			title := rt.Trim(rt.Replace(found.Groups[1], "**", ""))
			action := rt.AsciiLower(found.Groups[2])
			reason := ptClip(rt.Replace(found.Groups[3], "**", ""), limit)
			answers = append(answers, action+" "+title+" — "+reason)
		} else if found2 := findRule(p.Phrase, line, 0); found2 != nil {
			action := rt.AsciiLower(found2.Groups[1])
			for _, sentence := range ptSentences(line) {
				if findRule(p.Phrase, sentence, 0) != nil {
					text := ptClip(rt.Replace(sentence, "**", ""), limit)
					answers = append(answers, action+" — "+text)
					break
				}
			}
		}
	}
	return answers
}

func ptTableText(line string) string {
	s := mdTrim(line, "|")
	var cells []string
	var part strings.Builder
	start := 0
	for i := range len(s) {
		if s[i] != 124 {
			continue
		}
		if i > start && s[i-1] == 92 {
			part.WriteString(s[start : i-1])
			part.WriteString("|")
		} else {
			part.WriteString(s[start:i])
			if !(rt.Trim(part.String()) == "") {
				cells = append(cells, rt.Trim(part.String()))
			}
			part.Reset()
		}
		start = i + 1
	}
	part.WriteString(s[start:])
	if !(rt.Trim(part.String()) == "") {
		cells = append(cells, rt.Trim(part.String()))
	}
	return strings.Join(cells, " · ")
}

func ptDivider(p PtGistRules, lines []string, i int) bool {
	return i >= 1 && i < len(lines) && strings.HasPrefix(lines[i-1], "|") && (i < 2 || !strings.HasPrefix(lines[i-2], "|")) && findRule(p.Divider, lines[i], 0) != nil
}

func ptUntable(p PtGistRules, body string) []string {
	var lines []string
	for _, line := range rt.Split(ptClean(body), "\n") {
		text := firstChars(rt.Trim(line), 2000)
		if !(text == "") {
			lines = append(lines, text)
		}
	}
	var out []string
	for i := range len(lines) {
		if !strings.HasPrefix(lines[i], "|") || findRule(p.Row, lines[i], 0) != nil {
			out = append(out, lines[i])
		} else if !ptDivider(p, lines, i) && !ptDivider(p, lines, i+1) {
			text := ptTableText(lines[i])
			if !(text == "") {
				out = append(out, text)
			}
		}
	}
	return out
}

func ptReviewerGuide(body string) string {
	label := "Recommended focus areas"
	v, v2 := rt.Find(body, label)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		after := body[result.Value+len(label):]
		v3, ok := rt.Find(after, "</table>")
		if !ok {
			v3 = len(after)
		}
		section := after[:v3]
		var seen rt.Set[string]
		var titles []string
		var rules rt.Map[string, Pattern]
		rules.Insert("focus", compileRule("<strong>([^<]{3,80})</strong>"))
		for _, hit := range captures(rules, "focus", section) {
			ptGistPush(&titles, &seen, rt.Trim(hit.Groups[1]))
		}
		if !(len(titles) == 0) {
			joined := strings.Join(titles, "; ")
			return "focus: " + joined
		}
	}
	if found := findRule(compileRule("No major issues detected[^<\\n]*"), body, 0); found != nil {
		return rt.Trim(found.Groups[0])
	}
	return "No major issues detected"
}

func ptFirstProse(p PtGistRules, lines []string, hasAnswers bool) string {
	end := len(lines)
	for i := 1; i < end; i++ {
		if strings.HasPrefix(lines[i], "#") {
			continue
		}
		if !hasAnswers {
			return lines[i]
		}
		if ptAnswer(p, lines[i]) != nil {
			return ""
		}
		var kept []string
		for _, sentence := range ptSentences(lines[i]) {
			if findRule(p.Phrase, sentence, 0) != nil {
				break
			}
			kept = append(kept, sentence)
		}
		return strings.Join(kept, " ")
	}
	return ""
}

func ptGist(body, kind string, limit *int, objects []jsonx.Value) []string {
	if kind == "pr-agent" && strings.Contains(body, "PR Reviewer Guide") {
		return []string{ptReviewerGuide(body)}
	}
	structured := ptJSONGist(objects, limit)
	if !(len(structured) == 0) {
		return structured
	}
	p := PtGistRules{
		Finding: compileRule(`^\s*[-*]?\s*\**(P[012])\b[^—\n]*—\s*(.+)$`),
		Verdict: compileRule("(?i)(VERDICT:\\s*(?:NOT )?DONE|^`?(?:panel|conversation):\\s*[^\\n]+)"),
		Item:    compileRule(`(?i)^\s*(?:\d+[.)]|[-*])\s*\*\*(.+?)[:.]?\s+(fixed|dismissed)\.?\*\*\s*(.*)$`),
		Row:     compileRule("(?i)^\\|\\s*([^|]*[^\\s|])\\s*\\|\\s*\\*\\*(fixed|dismissed)(?: in `?[0-9a-f]{7,40}`?)?\\*\\*[:.]?\\s*(.*?)\\s*\\|?$"),
		Phrase:  compileRule("(?i)\\*\\*(fixed|dismissed)(?: in `?[0-9a-f]{7,40}`?)?\\*\\*"),
		Divider: compileRule(`^\|\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?$`),
	}
	lines := ptUntable(p, body)
	var out []string
	for _, line := range lines {
		if found := findRule(p.Verdict, line, 0); found != nil {
			out = append(out, found.Groups[1])
			break
		}
	}
	for _, line2 := range lines {
		if found := findRule(p.Finding, line2, 0); found != nil {
			claim := ptClip(rt.Replace(found.Groups[2], "**", ""), limit)
			out = append(out, found.Groups[1]+": "+claim)
		}
	}
	if !(len(out) == 0) || len(lines) <= 1 {
		return out
	}
	var answers []string
	if kind == "author" {
		answers = ptProseAnswers(p, lines, limit)
	} else {
		answers = []string{}
	}
	first := rt.Replace(ptFirstProse(p, lines, !(len(answers) == 0)), "**", "")
	var longer *int
	if limit != nil && *limit < math.MaxInt-60 {
		longer = new(*limit + 60)
	} else {
		longer = nil
	}
	clipped := ptClip(first, longer)
	if !(clipped == "") {
		out = append(out, clipped)
	}
	for _, answer := range answers {
		out = append(out, answer)
	}
	return out
}
