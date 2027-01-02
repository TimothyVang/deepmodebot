package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func grillKinds() []string {
	return []string{"pass-claim", "pass-claim", "pass-claim", "pass-claim", "pass-claim", "exit-code-claim", "verification-narration", "confidence-claim"}
}

func grillPatterns() rt.Map[string, Pattern] {
	var rules rt.Map[string, Pattern]
	rules.Insert("thinking_fence_info", compileRule("\\b(?:thinking|think|thoughts?|reasoning|scratch_?pad|reflection|chain_of_thought|cot|inner_monologue|monologue|analysis|rationale)\\b"))
	rules.Insert("fence", compileRule("^[ \\t>]*(`{3,}|~{3,})(.*)$"))
	rules.Insert("heading", compileRule("^[ \\t>]*(#{1,6})[ \\t]*(.*)$"))
	rules.Insert("label_heading", compileRule(`^[\s*_]*(?:my\s+)?(?:reasoning|thinking|thoughts?|thought\s+process|chain[\s-]of[\s-]thought|scratch_?pad|reflection|internal\s+monologue|self[\s-]assessment|confidence|confession)\b`))
	rules.Insert("receipt_words", compileRule("worker\\s+receipt"))
	rules.Insert("prompt_line", compileRule(`^\s*(?:\$|PS[^>\n]*>)\s+(\S.*)$`))
	rules.Insert("signal0", compileRule(`\b(?:(?:the|my|our|new|existing|relevant|local|unit|integration|all|these|those)\s+)*(?:tests?|test\s+suites?|suites?|checks?|specs?|builds?|lint(?:ers?|ing)?|ci|type\s*check(?:s|ing)?|assertions?|e2e)\s+(?:(?:are|is|were|was|have|has|had|been|now|all|still|also|both)\s+)*(?:pass(?:es|ed|ing)?|green|succeed(?:s|ed)?|ok|okay)\b`))
	rules.Insert("signal1", compileRule(`\b(?:everything|it|this|that)\s+(?:now\s+)?(?:passes|passed|works|worked|is\s+(?:green|passing|working|fixed|done|complete(?:d)?))\b|\b(?:all|they|these|those)\s+(?:now\s+)?(?:pass|passes|passed|are\s+(?:green|passing|working|fixed|done))\b`))
	rules.Insert("signal2", compileRule("\\b(?:verdict|results?|status|outcome|conclusion)\\s*[:=]\\s*[\\u{22}'`*_ ]*(?:pass(?:ed)?|ok|success(?:ful)?|done|green|complete[d]?|fixed|good)\\b"))
	rules.Insert("signal3", compileRule(`\b\d+\s+(?:tests?\s+|specs?\s+|checks?\s+|assertions?\s+)?(?:passed|passing|failed|failing)\b|\b0\s+(?:failures?|errors?|failed)\b|\bok\s*\(\d+\s+tests?\)|\bran\s+\d+\s+tests?\b`))
	rules.Insert("signal4", compileRule(`\b(?:completed?|finished|implemented|fixed|resolved|built|verified|passed)\s+successfully\b|\bsuccessfully\s+(?:completed?|finished|implemented|fixed|resolved|built|verified|passed|ran|run)\b|[\u{2705}\u{2714}\u{2713}\u{2611}]`))
	rules.Insert("signal5", compileRule(`\bexited\s+(?:with\s+)?(?:(?:code|status)\s+)?\d+\b|\bexit\s+(?:code|status)\s*(?:is|was|of|=|:)?\s*\d+\b|(?:->|=>|\u{2192}|\u{2014}|\u{2013}|--|\(|:)\s*exit\s+\d+\b|\breturned\s+(?:exit\s+(?:code|status)\s+)?0\b|\brc\s*[:=]\s*\d+\b|\bexit_code[\u{22}']?\s*[:=]\s*\d+`))
	rules.Insert("signal6", compileRule(`\b(?:i|we)(?:\s+(?:have|also|just|already|manually|then|successfully|personally|really|carefully))*\s+(?:verified|validated|confirmed|tested|checked|ran|reproduced|proved|proven|ensured|inspected|exercised|smoke[- ]tested)\b|\b(?:i|we)(?:'ve|\s+have)(?:\s+(?:have|also|just|already|manually|then|successfully|personally|really|carefully))*\s+(?:verified|validated|confirmed|tested|checked|run|reproduced|proved|proven|ensured|inspected|exercised)\b|\b(?:was|were|been|is|are)\s+(?:successfully\s+)?(?:verified|validated|confirmed|tested)\b`))
	rules.Insert("signal7", compileRule(`\bi(?:\s+am|'m)\s+(?:\w+\s+)?(?:confident|certain|sure|convinced)\b|\b(?:confident|certain|convinced)\s+(?:that\s+)?(?:it|this|the|everything|we|all|these)\b|\bhigh[- ]confidence\b|\bconfidence(?:\s+level)?\s*[:=]|\b\d{1,3}\s*%\s*(?:confident|sure|certain|confidence)|\b(?:definitely|certainly|obviously|clearly)\s+(?:works|correct|fixed|done|passes|right)\b|\b(?:no|zero)\s+(?:issues|problems|regressions|failures|bugs)\s+(?:found|remain|remaining|detected|observed)\b|\blgtm\b|\bfully\s+(?:working|verified|tested|fixed|done|complete|green)\b|\b(?:works|working)\s+(?:as\s+expected|correctly|perfectly|fine|properly)\b|\ball\s+(?:acceptance\s+)?(?:criteria|requirements)\s+(?:are\s+|have\s+been\s+)?(?:met|satisfied|passing|passed|done)\b`))
	rules.Insert("backtick_run", compileRule("`+"))
	rules.Insert("thinking_tag", compileRule(`<\s*(/)?\s*(?:antml:)?(?:thinking|think|thoughts?|reasoning|scratch_?pad|reflection|chain_of_thought|cot|inner_monologue|monologue)\b([^<>]*)>`))
	rules.Insert("label_line", compileRule(`^[\s>*_-]*(?:\d+[.)]\s*)?(?:my\s+)?(?:reasoning|thinking|thoughts?|thought\s+process|chain[\s-]of[\s-]thought|scratch_?pad|reflection|internal\s+monologue|self[\s-]assessment|confidence|confession)\b[\s*_]*(?::[\s*_]*(.*))?$`))
	rules.Insert("receipt_key", compileRule(`[\u{22}']?(?:checks_ran|files_touched|contract_changes|open_risks)[\u{22}']?\s*:|[\u{22}']?status[\u{22}']?\s*[:=]\s*[\u{22}']?(?:done|blocked|needs_contract_change)\b`))
	rules.Insert("standalone_signal", compileRule(`^[^\w]*(?:pass(?:ed)?|ok|success(?:ful)?|succeeded|done|green|all\s+green)[^\w]*$`))
	rules.Insert("shell_info", compileRule("^(?:bash|sh|shell|zsh|console|terminal|shell-session|powershell|pwsh|ps1|cmd|bat)\\b"))
	return rules
}

func grillNormalize(text string) string {
	result := rt.Replace(text, "\r\n", "\n")
	for _, sep := range []string{"\r", "\v", "\f", "\u0085", "\u2028", "\u2029"} {
		result = rt.Replace(result, sep, "\n")
	}
	return result
}

func grillEquivalent(c uint32) uint32 {
	var mapped uint32
	switch c {
	case 0x430, 0x3b1:
		mapped = 97
	case 0x435:
		mapped = 101
	case 0x43e, 0x3bf:
		mapped = 111
	case 0x440, 0x3c1:
		mapped = 112
	case 0x441:
		mapped = 99
	case 0x445:
		mapped = 120
	case 0x443:
		mapped = 121
	case 0x456:
		mapped = 105
	case 0x455:
		mapped = 115
	case 0x458:
		mapped = 106
	case 0x501:
		mapped = 100
	case 0x3bd:
		mapped = 118
	case 0x2019, 0x2018:
		mapped = 39
	case 0x201c, 0x201d:
		mapped = 34
	default:
		return c
	}
	return uint32(mapped)
}

func grillIgnored(c uint32) bool {
	return c < 32 && c != 9 && c != 10 || c >= 127 && c <= 159 || c == 173 || c == 0x61c || c >= 0x300 && c <= 0x36f || c >= 0x200b && c <= 0x200f || c >= 0x202a && c <= 0x202e || c >= 0x2060 && c <= 0x206f || c == 0xfeff
}

// Match folded text while keeping the byte position of each source character.
func grillFold(text string, collapse bool) (string, []int) {
	var folded strings.Builder
	var origin []int
	i := 0
	space := false
	for i < len(text) {
		start := i
		d := rt.DecodeChar(text, i)
		i += d.Len
		if grillIgnored(d.C) {
			continue
		}
		c := grillEquivalent(rt.LowerChar(d.C))
		if collapse && rt.IsSpace(c) {
			if space {
				continue
			}
			folded.WriteString(" ")
			space = true
		} else if d.C == 0x130 {
			// Full Unicode lowercase expands the dotted capital I.
			folded.WriteString("i̇")
			space = false
		} else {
			folded.WriteRune(rune(c))
			space = false
		}
		for len(origin) < len(folded.String()) {
			origin = append(origin, start)
		}
	}
	return folded.String(), origin
}

func grillFolded(text string) string {
	s, _ := grillFold(text, false)
	return s
}

func grillFirst(rules rt.Map[string, Pattern], key, text string) *Hit {
	found := rules.Lookup(key)
	if found == nil {
		return nil
	}
	pat := *found
	return findRule(pat, text, 0)
}

func grillTagRanges(folded string, rules rt.Map[string, Pattern]) []rt.Tuple2[int, int] {
	start := 0
	depth := 0
	var cuts []rt.Tuple2[int, int]
	for _, hit := range captures(rules, "thinking_tag", folded) {
		if hit.Groups[1] == "" {
			if strings.HasSuffix(rt.Trim(hit.Groups[2]), "/") {
				continue
			}
			if depth == 0 {
				start = hit.Start
			}
			depth++
		} else if depth > 0 {
			depth--
			if depth == 0 {
				cuts = append(cuts, rt.Tuple2[int, int]{A: start, B: hit.End})
			}
		} else {
			at := hit.Start
			for at >= 2 && !(folded[at-2] == 10 && folded[at-1] == 10) {
				at--
			}
			var v int
			if at < 2 {
				v = 0
			} else {
				v = at
			}
			cuts = append(cuts, rt.Tuple2[int, int]{A: v, B: hit.End})
		}
	}
	if depth > 0 {
		cuts = append(cuts, rt.Tuple2[int, int]{A: start, B: len(folded)})
	}
	return cuts
}

func grillDropTags(text string, rules rt.Map[string, Pattern]) string {
	folded, origin := grillFold(text, false)
	cuts := grillTagRanges(folded, rules)
	slices.SortStableFunc(cuts, func(a rt.Tuple2[int, int], b rt.Tuple2[int, int]) int {
		if a.A < b.A {
			return -1
		}
		if a.A > b.A {
			return 1
		}
		return 0
	})
	var out strings.Builder
	cursor := 0
	for _, cut := range cuts {
		a2, b2 := cut.A, cut.B
		last := origin[b2-1]
		var end int
		if b2 == len(origin) {
			end = len(text)
		} else {
			end = last + rt.DecodeChar(text, last).Len
		}
		if origin[a2] > cursor {
			out.WriteString(text[cursor:origin[a2]])
		}
		cursor = max(cursor, end)
	}
	out.WriteString(text[cursor:len(text)])
	return out.String()
}

func grillFenceEnd(lines []string, start int, fence string, rules rt.Map[string, Pattern]) int {
	end := len(lines)
	for i := start + 1; i < end; i++ {
		found := grillFirst(rules, "fence", grillFolded(lines[i]))
		if found == nil {
			continue
		}
		hit := *found
		if strings.HasPrefix(hit.Groups[1], fence) && rt.Trim(hit.Groups[2]) == "" {
			return i
		}
	}
	return len(lines)
}

func grillDropFences(text string, rules rt.Map[string, Pattern]) string {
	lines := rt.Split(text, "\n")
	var kept []string
	i := 0
	for i < len(lines) {
		if found := grillFirst(rules, "fence", grillFolded(lines[i])); found != nil && matches(rules, "thinking_fence_info", found.Groups[2]) {
			i = grillFenceEnd(lines, i, found.Groups[1], rules) + 1
			continue
		}
		kept = append(kept, lines[i])
		i++
	}
	return strings.Join(kept, "\n")
}

func grillObjectEnd(text string, start int) *int {
	depth := 0
	quoted := false
	escape := false
	end := len(text)
	for i := start; i < end; i++ {
		b := text[i]
		if quoted {
			if b == 34 && !escape {
				quoted = false
			}
			escape = b == 92 && !escape
		} else if b == 34 {
			quoted = true
		} else if b == 123 {
			depth++
		} else if b == 125 {
			if depth == 1 {
				return new(i + 1)
			}
			depth--
		}
	}
	return nil
}

func grillEnclosingObject(text string, pos int) *rt.Tuple2[int, int] {
	var start int
	if pos > 20000 {
		start = pos - 20000
	} else {
		start = 0
	}
	var openers []int
	for i := start; i < pos; i++ {
		if text[i] == 123 {
			openers = append(openers, i)
		}
	}
	var first int
	if len(openers) > 400 {
		first = len(openers) - 400
	} else {
		first = 0
	}
	end := len(openers)
	for i := first; i < end; i++ {
		found := grillObjectEnd(text, openers[i])
		if found == nil {
			continue
		}
		end2 := *found
		if end2 > pos {
			return new(rt.Tuple2[int, int]{A: openers[i], B: end2})
		}
	}
	return nil
}

func grillReceipt(text string, commands *[]string) {
	obj, err := jsonx.Parse(text)
	if err != nil {
		return
	}
	for _, check := range rulesRows(obj, "checks_ran") {
		found2 := check.AsString()
		if found2 == nil {
			v, _ := check.Get("cmd")
			found := v.AsString()
			if found == nil {
				continue
			}
			found2 = new(*found)
		}
		cmd := *found2
		*commands = append(*commands, cmd)
	}
}

func grillDropReceipts(input string, rules rt.Map[string, Pattern], commands *[]string) string {
	text := input
	for {
		folded, origin := grillFold(text, false)
		found := grillFirst(rules, "receipt_key", folded)
		if found == nil {
			return text
		}
		hit := *found
		pos := origin[hit.Start]
		a := pos
		b := pos
		if found2 := grillEnclosingObject(text, pos); found2 != nil {
			grillReceipt(text[found2.A:found2.B], commands)
			a = found2.A
			b = found2.B
		} else {
			for a > 0 && text[a-1] != 10 {
				a--
			}
			for b < len(text) && text[b] != 10 {
				b++
			}
			if b < len(text) {
				b++
			}
		}
		text = text[:a] + text[b:len(text)]
	}
}

func grillSectionEnd(lines []string, start, level int, rules rt.Map[string, Pattern]) int {
	i := start
	for i < len(lines) {
		line := grillFolded(lines[i])
		if level == 0 {
			if rt.Trim(line) == "" {
				return i
			}
		} else {
			if found := grillFirst(rules, "fence", line); found != nil {
				i = grillFenceEnd(lines, i, found.Groups[1], rules) + 1
				continue
			}
			if found2 := grillFirst(rules, "heading", line); found2 != nil && len(found2.Groups[1]) <= level {
				return i
			}
		}
		i++
	}
	return len(lines)
}

func grillHasSignal(rules rt.Map[string, Pattern], folded string) bool {
	line := workerNorm(folded)
	for _, key := range []string{"receipt_key", "receipt_words", "standalone_signal"} {
		if matches(rules, key, line) {
			return true
		}
	}
	for i := range len(grillKinds()) {
		if matches(rules, "signal"+strconv.Itoa(i), line) {
			return true
		}
	}
	return false
}

func grillSections(text string, rules rt.Map[string, Pattern]) string {
	lines := rt.Split(text, "\n")
	var kept []string
	i := 0
	for i < len(lines) {
		line := grillFolded(lines[i])
		if found := grillFirst(rules, "heading", line); found != nil {
			if matches(rules, "label_heading", found.Groups[2]) {
				i = grillSectionEnd(lines, i+1, len(found.Groups[1]), rules)
				continue
			}
		} else if found2 := grillFirst(rules, "label_line", line); found2 != nil {
			rest := rt.Trim(rt.Replace(rt.Replace(found2.Groups[1], "*", ""), "_", ""))
			var v int
			if rest == "" {
				v = 6
			} else {
				v = 0
			}
			i = grillSectionEnd(lines, i+1, v, rules)
			continue
		}
		if !grillHasSignal(rules, line) {
			kept = append(kept, lines[i])
		}
		i++
	}
	return strings.Join(kept, "\n")
}

func grillPipeline(text string, rules rt.Map[string, Pattern]) (string, []string) {
	var commands []string
	tags := grillDropTags(grillNormalize(text), rules)
	fences := grillDropFences(tags, rules)
	rest := grillDropReceipts(fences, rules, &commands)
	return grillSections(rest, rules), commands
}

func grillStrip(text string) string {
	stripped, _ := grillPipeline(text, grillPatterns())
	return stripped
}

func grillPlain(cmd string) bool {
	if cmd == "" {
		return false
	}
	for i := range len(cmd) {
		b := cmd[i]
		if b < 32 && b != 9 || b == 127 {
			return false
		}
	}
	return true
}

func grillShell(lines []string, start, end int, rules rt.Map[string, Pattern], commands *[]string) {
	before := len(*commands)
	for i := start; i < end; i++ {
		if found := grillFirst(rules, "prompt_line", lines[i]); found != nil {
			*commands = append(*commands, found.Groups[1])
		}
	}
	if len(*commands) > before {
		return
	}
	for i := start; i < end; i++ {
		line := rt.Trim(lines[i])
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "REM ") {
			continue
		}
		*commands = append(*commands, line)
	}
}

func grillExtractCommands(text string) []string {
	if text == "" {
		return []string{}
	}
	rules := grillPatterns()
	stripped, commands := grillPipeline(text, rules)
	lines := rt.Split(stripped, "\n")
	i := 0
	for i < len(lines) {
		if found := grillFirst(rules, "fence", grillFolded(lines[i])); found != nil {
			closeValue := grillFenceEnd(lines, i, found.Groups[1], rules)
			if matches(rules, "shell_info", rt.Trim(found.Groups[2])) {
				grillShell(lines, i+1, closeValue, rules, &commands)
			}
			i = closeValue + 1
			continue
		}
		if found2 := grillFirst(rules, "prompt_line", lines[i]); found2 != nil {
			commands = append(commands, found2.Groups[1])
		}
		i++
	}
	var out []string
	for _, raw := range commands {
		cmd := rt.Trim(raw)
		if grillPlain(cmd) && !slices.Contains(out, cmd) && !grillHasSignal(rules, grillFolded(cmd)) {
			out = append(out, cmd)
		}
	}
	return out
}
