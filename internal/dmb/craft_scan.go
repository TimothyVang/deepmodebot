package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func craftLines(text string) []int {
	var lines []int
	for i := range len(text) {
		if text[i] == 10 {
			lines = append(lines, i)
		}
	}
	return lines
}

func craftLine(lines []int, off int) int {
	lo := 0
	hi := len(lines)
	for lo < hi {
		mid := lo + (hi-lo)/2
		if lines[mid] < off {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo + 1
}

func craftHits(text string, re Pattern) []Hit {
	var rules rt.Map[string, Pattern]
	rules.Insert("scan", rt.Clone(re))
	return captures(rules, "scan", text)
}

func craftLinesMatching(lines []int, hay string, re Pattern) []int {
	var out []int
	last := 0
	for _, hit := range craftHits(hay, re) {
		n := craftLine(lines, hit.Start)
		if n != last {
			out = append(out, n)
			last = n
		}
	}
	return out
}

func craftQuotedEnd(text string, start int) int {
	if start >= len(text) {
		return len(text)
	}
	quote := text[start]
	i := start + 1
	for i < len(text) {
		b := text[i]
		if b == 92 {
			i += 2
			continue
		}
		if b == quote {
			return i + 1
		}
		i++
	}
	return len(text)
}

// Shared byte cursor skips strings, including escaped delimiters, without
// changing any offsets in the original UTF-8 source.
func craftCode(text string, start int) int {
	i := start
	for i < len(text) && slopQuote(text[i]) {
		i = craftQuotedEnd(text, i)
	}
	return i
}

type CraftCall struct {
	Offset int
	Body   string
}

func craftCallBodies(text string, pattern Pattern) []CraftCall {
	var out []CraftCall
	cursor := 0
	for _, hit := range craftHits(text, pattern) {
		for cursor < hit.Start {
			cursor = craftCode(text, cursor)
			if cursor < hit.Start {
				cursor++
			}
		}
		cursor = craftCode(text, cursor)
		if cursor != hit.Start {
			continue
		}
		depth := 0
		end := hit.End
		for end < len(text) {
			end = craftCode(text, end)
			if end == len(text) {
				break
			}
			b := text[end]
			if b == 40 {
				depth++
			}
			if b == 41 {
				if depth == 0 {
					break
				}
				depth--
			}
			end++
		}
		out = append(out, CraftCall{Offset: hit.Start, Body: text[hit.End:end]})
	}
	return out
}

func craftLeavesScope(text string) bool {
	depth := 0
	i := craftCode(text, 0)
	for i < len(text) {
		b := text[i]
		if b == 123 {
			depth++
		}
		if b == 125 {
			if depth == 0 {
				return true
			}
			depth--
		}
		i = craftCode(text, i+1)
	}
	return false
}

func craftArguments(body string) []string {
	var out []string
	start := 0
	depth := 0
	i := craftCode(body, 0)
	for i <= len(body) {
		var b byte
		if i == len(body) {
			b = 44
		} else {
			b = body[i]
		}
		if b == 40 || b == 91 || b == 123 {
			depth++
		} else if b == 41 || b == 93 || b == 125 {
			if depth > 0 {
				depth--
			}
		} else if b == 44 && depth == 0 {
			out = append(out, rt.Trim(body[start:i]))
			start = i + 1
		}
		i = craftCode(body, i+1)
	}
	return out
}

func craftPythonSource(text string) string {
	var out strings.Builder
	start := 0
	i := 0
	for i < len(text) {
		b := text[i]
		end := len(text)
		if b == 35 {
			v, ok := rt.Find(text[i:len(text)], "\n")
			if !ok {
				v = len(text) - i
			}
			end = i + v
		} else if b == 34 || b == 39 {
			if i+2 >= len(text) || text[i+1] != b || text[i+2] != b {
				i = craftQuotedEnd(text, i)
				continue
			}
			delim := text[i : i+3]
			v, v2 := rt.Find(text[i+3:len(text)], delim)
			if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
				end = i + 6 + result.Value
			}
		} else {
			i++
			continue
		}
		out.WriteString(text[start:i])
		end2 := end
		for j := i; j < end2; j++ {
			var v string
			if text[j] == 10 {
				v = "\n"
			} else {
				v = " "
			}
			out.WriteString(v)
		}
		start = end
		i = end
	}
	if start == 0 {
		return text
	}
	out.WriteString(text[start:len(text)])
	return out.String()
}
