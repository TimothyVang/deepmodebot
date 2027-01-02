package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ImpactCompact struct {
	Text         string
	Removed      []jsonx.Value
	Replacements []jsonx.Value
}

func impactGuarded(line string) bool {
	lower := rt.AsciiLower(line)
	i := 0
	for i < len(lower) {
		if !rewardWord(lower[i]) {
			i++
			continue
		}
		start := i
		for i < len(lower) && rewardWord(lower[i]) {
			i++
		}
		word := lower[start:i]
		if ciIn([]string{"must", "never", "always", "shall", "required", "forbidden", "ensure", "only", "unless", "avoid", "prevent"}, word) {
			return true
		}
		if word == "do" && strings.HasPrefix(lower[i:], " not") && (i+4 == len(lower) || !rewardWord(lower[i+4])) {
			return true
		}
	}
	return false
}

func impactCompactFence(line string) string {
	i := 0
	for i < len(line) && line[i] == 32 {
		i++
	}
	if i > 3 || i == len(line) || line[i] != 96 && line[i] != 126 {
		return ""
	}
	start := i
	for i < len(line) && line[i] == line[start] {
		i++
	}
	if i-start >= 3 {
		return line[start:i]
	}
	return ""
}

func impactPlainParagraph(line string) bool {
	if line == "" || rt.IsSpace(rt.DecodeChar(line, 0).C) || strings.HasPrefix(line, "-") || strings.HasPrefix(line, "+") {
		return false
	}
	for _, token := range []string{"`", "[", "]", "<", ">", "|", "#", "*", "_", "=", "!", "\\", "http://", "https://", "skill://"} {
		if strings.Contains(line, token) {
			return false
		}
	}
	for _, word := range rt.Split(line, " ") {
		if strings.Contains(word, "@") && !strings.HasPrefix(word, "@") && !strings.HasSuffix(word, "@") {
			return false
		}
	}
	i := 0
	for i < len(line) && rt.IsASCIIDigit(line[i]) {
		i++
	}
	if i > 0 && i+1 < len(line) && (line[i] == 41 || line[i] == 46) && rt.IsSpace(rt.DecodeChar(line, i+1).C) {
		return false
	}
	return !impactGuarded(line)
}

func impactCompactLines(text string) []string {
	var lines []string
	start := 0
	i := 0
	for i < len(text) {
		b := text[i]
		i++
		if b != 13 && b != 10 {
			continue
		}
		if b == 13 && i < len(text) && text[i] == 10 {
			i++
		}
		lines = append(lines, text[start:i])
		start = i
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

func impactCompactTable(line string) bool {
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") || !strings.Contains(line, " | ") {
		return false
	}
	for _, token := range []string{"`", "[", "]", "<", ">", "\\"} {
		if strings.Contains(line, token) {
			return false
		}
	}
	return !impactGuarded(line)
}

func impactCompactProtected(body string, index int, front *bool, fence *string) bool {
	if body == "---" && (index == 0 || *front) {
		*front = !*front
		return true
	}
	if *front {
		return true
	}
	marker := impactCompactFence(body)
	if marker == "" {
		return !(*fence == "")
	}
	if *fence == "" {
		*fence = marker
	} else if strings.HasPrefix(marker, *fence) {
		*fence = ""
	}
	return true
}

func impactCompactStandalone(lines []string, i int, body string) bool {
	return (i == 0 || rt.Trim(lines[i-1]) == "") && (i+1 == len(lines) || rt.Trim(lines[i+1]) == "") && impactPlainParagraph(body)
}

func impactCompact(text string) ImpactCompact {
	lines := impactCompactLines(text)
	front := false
	fence := ""
	previous := ""
	out := ImpactCompact{}
	for i := range len(lines) {
		line := lines[i]
		raw, ok := strings.CutSuffix(line, "\n")
		if !ok {
			raw = line
		}
		body, ok2 := strings.CutSuffix(raw, "\r")
		if !ok2 {
			body = raw
		}
		if impactCompactProtected(body, i, &front, &fence) {
			previous = ""
			out.Text += line
			continue
		}
		if impactCompactTable(body) {
			after := rt.Replace(line, " | ", "|")
			out.Replacements = append(out.Replacements, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "line", B: cockpitNum(i + 1)}, rt.Tuple2[string, jsonx.Value]{A: "before", B: cockpitStr(line)}, rt.Tuple2[string, jsonx.Value]{A: "after", B: cockpitStr(after)}}))
			out.Text += after
			previous = ""
			continue
		}
		safe := impactCompactStandalone(lines, i, body)
		if safe && previous == line {
			out.Removed = append(out.Removed, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "line", B: cockpitNum(i + 1)}, rt.Tuple2[string, jsonx.Value]{A: "text", B: cockpitStr(line)}}))
			continue
		}
		out.Text += line
		if !(body == "") {
			if safe {
				previous = line
			} else {
				previous = ""
			}
		}
	}
	return out
}

func impactCompressible(path, name string) bool {
	return !(name == "") && (path == name+"/SKILL.md" || strings.HasPrefix(path, name+"/references/") && strings.HasSuffix(path, ".md"))
}
