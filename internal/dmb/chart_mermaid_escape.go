package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartMmRef(c uint32, title bool) string {
	if title {
		return "ﬂ°°" + strconv.Itoa(int(c)) + "¶ß"
	}
	return "#" + strconv.Itoa(int(c)) + ";"
}

func chartMmSafe(c uint32) bool {
	if rt.IsAlphanumeric(c) {
		return true
	}
	for valid := range rt.Chars(" !'()+,-./=?[]\"_|@{}:\\^%<>") {
		if valid == c {
			return true
		}
	}
	return false
}

func chartMmEncode(text string, title bool) string {
	var out strings.Builder
	last := uint32(0)
	for c := range rt.Chars(text) {
		blank := rt.IsSpace(c)
		if !blank && (c == 0 || c >= 128 && c <= 159) {
			continue
		}
		if c == 176 && last == 64258 || c == 223 && last == 182 {
			out.WriteString(chartMmRef(8288, title))
		}
		if blank {
			out.WriteString(" ")
		} else if chartMmSafe(c) {
			out.WriteRune(rune(c))
		} else {
			out.WriteString(chartMmRef(c, title))
		}
		last = c
	}
	joiner := chartMmRef(8288, title)
	return rt.Replace(out.String(), "marker-end=\"", "marker-end="+joiner+"\"")
}

func chartMmColon(text string, after int) bool {
	if after == len(text) || text[after] == 58 {
		return true
	}
	i := after
	for i < len(text) {
		ch := rt.DecodeChar(text, i)
		if chartSpace(ch.C) {
			break
		}
		if ch.C == 35 {
			return true
		}
		i += ch.Len
	}
	return false
}

func chartMmCode(raw string, title bool) string {
	text := chartMmEncode(raw, title)
	var out strings.Builder
	prior := false
	i := 0
	for i < len(text) {
		ch := rt.DecodeChar(text, i)
		i += ch.Len
		var next uint32
		if i < len(text) {
			next = rt.DecodeChar(text, i).C
		} else {
			next = uint32(0)
		}
		var hazard bool
		switch ch.C {
		case 58:
			hazard = chartMmColon(text, i)
		case 92:
			hazard = next == 110
		case 37:
			hazard = next == 37
		case 60:
			hazard = rt.IsAlphanumeric(next) && outcomeDecimalDigit(next) == nil || next == 47 || next == 33 || next == 63
		case 95:
			hazard = !prior || !rt.IsAlphanumeric(next)
		default:
			hazard = false
		}
		if hazard {
			out.WriteString(chartMmRef(ch.C, title))
		} else {
			out.WriteRune(rune(ch.C))
		}
		prior = rt.IsAlphanumeric(ch.C)
	}
	return out.String()
}

func chartMmDirection(text string) string {
	lower := rt.AsciiLower(text)
	if !strings.Contains(lower, "direction ") {
		return text
	}
	i := 0
	var out strings.Builder
	for i < len(text) {
		if strings.HasPrefix(lower[i:len(lower)], "direction ") {
			out.WriteString(text[i : i+9])
			i += 9
			end := i
			for end < len(text) && text[end] == 32 {
				end++
			}
			tail := lower[end:len(lower)]
			if strings.HasPrefix(tail, "lr") || strings.HasPrefix(tail, "rl") || strings.HasPrefix(tail, "tb") || strings.HasPrefix(tail, "bt") {
				out.WriteString("#32;")
				i = end
			}
		}
		ch := rt.DecodeChar(text, i)
		out.WriteRune(rune(ch.C))
		i += ch.Len
	}
	return out.String()
}

func chartMmEscape(raw string, quoted bool) string {
	text := chartMmCode(raw, false)
	if quoted {
		text = rt.Replace(text, "\"", "#34;")
	}
	if rt.Trim(text) == "" {
		return "#32;"
	}
	out := chartMmDirection(text)
	if strings.Contains(out, "[[") {
		var next strings.Builder
		prior := false
		for ch := range rt.Chars(out) {
			if prior {
				var v string
				if ch == 91 {
					v = "#91;"
				} else {
					v = "["
				}
				next.WriteString(v)
			}
			if ch != 91 {
				next.WriteRune(rune(ch))
			}
			prior = ch == 91
		}
		if prior {
			next.WriteString("[")
		}
		out = next.String()
	}
	if strings.Contains(out, "C4") {
		for _, word := range []string{"Container", "Component", "Dynamic", "Deployment"} {
			out = rt.Replace(out, "C4"+word, "C#52;"+word)
		}
	}
	return out
}
