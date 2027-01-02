package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func pyStripQuote(b byte) bool {
	return b == 34 || b == 39
}

func pyStripPrefix(b byte) bool {
	switch b {
	case 66, 70, 82, 85, 98, 102, 114, 117:
		return true
	default:
		return false
	}
}

func pyStripWord(b byte) bool {
	return rt.IsASCIIAlnum(b) || b == 95
}

// Returns the opening quote for a string literal that starts at i.
func pyStringQuote(text string, i int) *int {
	if pyStripQuote(text[i]) {
		return new(i)
	}
	if i > 0 && pyStripWord(text[i-1]) {
		return nil
	}
	at := i
	for at < len(text) && at < i+2 && pyStripPrefix(text[at]) {
		at++
	}
	if at > i && at < len(text) && pyStripQuote(text[at]) {
		return new(at)
	}
	return nil
}

func pyStripTriple(text string, at int, quote byte) bool {
	return at+2 < len(text) && text[at] == quote && text[at+1] == quote && text[at+2] == quote
}

func pyStringEnd(text string, start int) int {
	quote := text[start]
	triple := pyStripTriple(text, start, quote)
	var i int
	if triple {
		i = start + 3
	} else {
		i = start + 1
	}
	for i < len(text) {
		b := text[i]
		if b == 92 {
			i += 2
			continue
		}
		if triple && pyStripTriple(text, i, quote) {
			return i + 3
		}
		if !triple && b == quote {
			return i + 1
		}
		if !triple && b == 10 {
			return i
		}
		i++
	}
	return len(text)
}

func pyBlank(text string, start, end int, keep bool, out *[]byte) {
	for i := start; i < end; i++ {
		b := text[i]
		var v byte
		if keep || b == 10 || b == 13 {
			v = b
		} else {
			v = 32
		}
		*out = append(*out, v)
	}
}

// Blanks comments and strings without moving any byte offset.
func pyStrip(text string, keepFstrings bool) string {
	out := []byte(nil)
	i := 0
	for i < len(text) {
		if text[i] == 35 {
			end := i
			for end < len(text) && text[end] != 10 {
				end++
			}
			pyBlank(text, i, end, false, &out)
			i = end
		} else if found := pyStringQuote(text, i); found != nil {
			end := pyStringEnd(text, *found)
			formatted := strings.Contains(text[i:*found], "f") || strings.Contains(text[i:*found], "F")
			pyBlank(text, i, end, keepFstrings && formatted, &out)
			i = end
		} else {
			out = append(out, text[i])
			i++
		}
	}
	v, _ := rt.Text(out)
	return v
}
