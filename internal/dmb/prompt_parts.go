package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var promptAbbreviations []string = []string{"e.g", "i.e", "eg", "ie", "etc", "vs", "cf", "approx", "fig", "no", "mr", "mrs", "ms", "dr", "st"}

var promptContext []string = []string{"it", "its", "it's", "this", "that", "these", "those", "they", "which", "because", "since"}

var promptCourtesy []string = []string{"thanks", "thank you", "thx", "ty", "please", "pls"}

// Preserve byte offsets while hiding inline code and balanced parentheses.
// Delimiters then slice the original UTF-8 string, without placeholder text.
func promptMaskParts(text string, tick Pattern) string {
	bytesValue := []byte(text)
	for _, hit := range craftHits(text, tick) {
		end := hit.End
		for i := hit.Start; i < end; i++ {
			bytesValue[i] = 120
		}
	}
	depth := 0
	start := 0
	for i := range len(bytesValue) {
		if bytesValue[i] == 40 {
			if depth == 0 {
				start = i
			}
			depth++
		} else if bytesValue[i] == 41 && depth > 0 {
			depth--
			if depth == 0 {
				end := i + 1
				for j := start; j < end; j++ {
					bytesValue[j] = 120
				}
			}
		} else if depth > 0 && bytesValue[i] == 59 {
			bytesValue[i] = 120
		}
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		v = text
	}
	return v
}

func promptAbbreviation(text string, start, end int) bool {
	i := end
	for i > start {
		prev := rt.FloorCharBoundary(text, i-1)
		if rt.IsSpace(rt.DecodeChar(text, prev).C) {
			break
		}
		i = prev
	}
	for i < end {
		ch := rt.DecodeChar(text, i)
		if rt.IsAlphanumeric(ch.C) {
			break
		}
		i += ch.Len
	}
	return slices.Contains(promptAbbreviations, rt.AsciiLower(text[i:end]))
}

func promptCloseQuotes(text string, i *int) {
	for *i < len(text) {
		ch := rt.DecodeChar(text, *i)
		if ch.C != 34 && ch.C != 39 && ch.C != 8221 && ch.C != 8217 && ch.C != 187 {
			break
		}
		*i += ch.Len
	}
}

func promptSentences(text string) []string {
	var out []string
	start := 0
	depth := 0
	ticks := false
	i := 0
	for i < len(text) {
		pos := i
		c := text[i]
		i++
		if c == 96 {
			ticks = !ticks
			continue
		}
		if ticks {
			continue
		}
		if c == 40 {
			depth++
			continue
		}
		if c == 41 && depth > 0 {
			depth--
			continue
		}
		if depth > 0 || c != 46 && c != 33 && c != 63 {
			continue
		}
		promptCloseQuotes(text, &i)
		if i < len(text) && !rt.IsSpace(rt.DecodeChar(text, i).C) {
			continue
		}
		if promptAbbreviation(text, start, pos) {
			continue
		}
		out = append(out, rt.Trim(text[start:i]))
		start = i
	}
	tail := rt.Trim(text[start:len(text)])
	if !(tail == "") {
		out = append(out, tail)
	}
	return out
}

func promptLead(bare string) string {
	first, _ := rt.At(rt.Fields(bare), 0)
	start := len(first)
	end := 0
	i := 0
	for i < len(first) {
		ch := rt.DecodeChar(first, i)
		if ch.C == 39 || rt.IsAlphanumeric(ch.C) {
			if start == len(first) {
				start = i
			}
			end = i + ch.Len
		}
		i += ch.Len
	}
	if start >= end {
		return ""
	}
	return first[start:end]
}

func promptParagraph(raw string, asks *[]string) {
	base := len(*asks)
	for _, sentence := range promptSentences(simWs(raw)) {
		bare := rt.AsciiLower(rt.Trim(gapTrimEnd(sentence, ".!?")))
		if slices.Contains(promptCourtesy, bare) {
			continue
		}
		if len(*asks) > base && slices.Contains(promptContext, promptLead(bare)) {
			last := len(*asks) - 1
			(*asks)[last] += (" " + sentence)
		} else {
			*asks = append(*asks, sentence)
		}
	}
}

func promptBlocks(text string, split bool) []string {
	marker := compileRule(`^\s*(?:\d+[.)]|[-*])\s+`)
	var blocks []string
	var current strings.Builder
	listed := false
	for _, line := range rt.Lines(text) {
		if found := findRule(marker, line, 0); found != nil {
			previous := simWs(current.String())
			if !(previous == "") && (listed || !strings.HasSuffix(previous, ":")) {
				blocks = append(blocks, previous)
			}
			listed = true
			current.Reset()
			current.WriteString(line[found.End:len(line)])
		} else {
			if !(current.String() == "") {
				current.WriteString(" ")
			}
			current.WriteString(rt.Trim(line))
		}
	}
	if listed || !split {
		last := simWs(current.String())
		if !(last == "") {
			blocks = append(blocks, last)
		}
		return blocks
	}
	current.Reset()
	for _, line2 := range rt.Lines(text) {
		if rt.Trim(line2) == "" {
			if !(current.String() == "") {
				promptParagraph(current.String(), &blocks)
				current.Reset()
			}
			continue
		}
		current.WriteString(" ")
		current.WriteString(line2)
	}
	if !(current.String() == "") {
		promptParagraph(current.String(), &blocks)
	}
	return blocks
}

func promptAddPart(raw string, number Pattern, seen *rt.Set[string], out *[]string) {
	value := rt.Trim(raw)
	var start int
	if found := findRule(number, value, 0); found != nil {
		start = found.End
	} else {
		start = 0
	}
	part := mdTrim(value[start:len(value)], " ,;.-")
	if len(part) < 3 {
		return
	}
	key := rt.AsciiLower(part)
	if seen.Has(key) {
		return
	}
	seen.Insert(key)
	*out = append(*out, part)
}

func extractDeliverables(raw string, split bool) []string {
	text := rt.Trim(raw)
	if text == "" {
		return []string{}
	}
	var seen rt.Set[string]
	var out []string
	tick := compileRule("`[^`]+`")
	number := compileRule("^\\d+[.)]\\s+")
	delimiter := compileRule(`(?i)\s+(?:and\s+also|also|as\s+well\s+as)\s+`)
	for _, block := range promptBlocks(text, split) {
		masked := promptMaskParts(block, tick)
		base := 0
		for _, part := range rt.Split(rt.Replace(masked, "\x1f", ";"), ";") {
			fragment := rt.Trim(part)
			if !(fragment == "") {
				v, _ := rt.Find(part, fragment)
				pos := base + v
				start := pos
				for _, hit := range craftHits(fragment, delimiter) {
					promptAddPart(block[start:pos+hit.Start], number, &seen, &out)
					start = pos + hit.End
				}
				promptAddPart(block[start:pos+len(fragment)], number, &seen, &out)
			}
			base += len(part) + 1
		}
	}
	if len(out) == 0 {
		out = append(out, simWs(text))
	}
	return out
}

// Rust's regex replacement treats dollar-prefixed names and indices as
// references to the current match, even when the label came from the first.
func promptExpandLabel(label string, hit Hit) string {
	if !strings.Contains(label, "$") {
		return label
	}
	var result strings.Builder
	start := 0
	for _, field := range craftHits(label, compileRule(`\$(?:\$|([a-zA-Z0-9_]+)|\{([^}]*)\})`)) {
		result.WriteString(label[start:field.Start])
		if field.Groups[0] == "$$" {
			result.WriteString("$")
		} else {
			var name string
			if field.Groups[1] == "" {
				name = field.Groups[2]
			} else {
				name = field.Groups[1]
			}
			i, err := rt.ParseCount(name)
			if err != nil {
				i = len(hit.Groups)
			}
			if i < len(hit.Groups) {
				result.WriteString(hit.Groups[i])
			}
		}
		start = field.End
	}
	result.WriteString(label[start:len(label)])
	return result.String()
}

func promoteOptionalHardcoreItem(item string) (string, bool) {
	lead := compileRule(`(?i)^(?:\(\s*optional\s+hardcore(?:\s+mode)?\s*\)|optional\s+hardcore(?:\s+mode)?\b|bonus(?:\s+hardcore)?(?:\s+tier)?\b)\s*[:\-\u{2013}\u{2014}]?\s*`)
	if found := findRule(lead, item, 0); found != nil {
		body := rt.Trim(item[found.End:len(item)])
		if body == "" {
			return "[Hardcore mandatory] " + item, true
		}
		return "[Hardcore mandatory] " + body, true
	}
	inline := compileRule(`(?i)\(\s*optional\s+hardcore(?:\s+mode)?(?:\s*[:\-\u{2013}\u{2014}]\s*([^)]+))?\s*\)`)
	hits := craftHits(item, inline)
	if len(hits) == 0 {
		return item, false
	}
	inner := rt.Trim(hits[0].Groups[1])
	var replacement string
	if inner == "" {
		replacement = "[Hardcore mandatory]"
	} else {
		replacement = "[Hardcore mandatory: " + inner + "]"
	}
	var result strings.Builder
	start := 0
	for _, hit := range hits {
		result.WriteString(item[start:hit.Start])
		result.WriteString(promptExpandLabel(replacement, hit))
		start = hit.End
	}
	result.WriteString(item[start:len(item)])
	return rt.Trim(result.String()), true
}
