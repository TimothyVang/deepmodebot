package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ptEntity(name string) *string {
	if name == "nbsp" {
		return new("\u00a0")
	}
	if !strings.HasPrefix(name, "#") {
		return docEntity(name)
	}
	hexValue := strings.HasPrefix(name, "#x") || strings.HasPrefix(name, "#X")
	var start int
	if hexValue {
		start = 2
	} else {
		start = 1
	}
	end := len(name)
	for i := start; i < end; i++ {
		found := rt.HexNibble(name[i])
		if found == nil {
			return nil
		}
		if !hexValue && *found >= 10 {
			return nil
		}
	}
	if len(name) > start+7 {
		return docEntity(name[:start+7])
	}
	return docEntity(name)
}

func ptUnescapeHTML(text string) string {
	var out strings.Builder
	pos := 0
	for pos < len(text) {
		amp, ok := rt.FindFrom(text, "&", pos)
		if !ok {
			break
		}
		out.WriteString(text[pos:amp])
		pos = amp + 1
		end := pos
		for end < len(text) && end-amp <= 12 && text[end] != 59 {
			end++
		}
		if end < len(text) && end-amp <= 12 && text[end] == 59 {
			if found := ptEntity(text[pos:end]); found != nil {
				out.WriteString(*found)
				pos = end + 1
				continue
			}
		}
		out.WriteString("&")
	}
	out.WriteString(text[pos:])
	return out.String()
}

func ptStripSections(text string, comments bool) string {
	var start string
	if comments {
		start = "<!--"
	} else {
		start = "```"
	}
	var end string
	if comments {
		end = "-->"
	} else {
		end = "```"
	}
	var out strings.Builder
	pos := 0
	for pos < len(text) {
		begin, ok := rt.FindFrom(text, start, pos)
		if !ok {
			break
		}
		out.WriteString(text[pos:begin])
		closeValue, ok2 := rt.FindFrom(text, end, begin+len(start))
		if !ok2 {
			if !comments {
				out.WriteString(text[begin:])
			}
			return out.String()
		}
		pos = closeValue + len(end)
	}
	out.WriteString(text[pos:])
	return out.String()
}

func ptClean(text string) string {
	nul := ""
	nul += string(rune(uint32(0)))
	input := rt.Replace(ptStripSections(text, false), nul, "")
	var spans []string
	var protected strings.Builder
	pos := 0
	inline := compileRule("`[^`\\n]+`")
	for pos < len(input) {
		found := findRule(inline, input, pos)
		if found == nil {
			break
		}
		protected.WriteString(input[pos:found.Start])
		protected.WriteString(nul + strconv.Itoa(len(spans)) + nul)
		spans = append(spans, found.Groups[0])
		pos = found.End
	}
	protected.WriteString(input[pos:])
	var rules rt.Map[string, Pattern]
	rules.Insert("tag", compileRule("<[^>]+>"))
	stripped := replaceMatches(rules, "tag", ptStripSections(protected.String(), true), " ")
	var out strings.Builder
	pos = 0
	for pos < len(stripped) {
		a, ok := rt.FindFrom(stripped, nul, pos)
		if !ok {
			break
		}
		out.WriteString(stripped[pos:a])
		b, ok2 := rt.FindFrom(stripped, nul, a+1)
		if !ok2 {
			break
		}
		index, err := rt.ParseCount(stripped[a+1 : b])
		if err != nil {
			index = math.MaxInt
		}
		if index < len(spans) {
			out.WriteString(spans[index])
		}
		pos = b + 1
	}
	out.WriteString(stripped[pos:])
	return ptUnescapeHTML(out.String())
}

func ptClip(text string, limit *int) string {
	if limit != nil {
		return firstChars(text, *limit)
	}
	return text
}
