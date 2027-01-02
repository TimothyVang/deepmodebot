package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Present the original expression and byte position when a rule cannot load.
func hookRegexError(source string) string {
	var opens []int
	var bracket *int
	escaped := false
	reason := "invalid or unsupported expression"
	at := 0
	for i := range len(source) {
		c := source[i]
		if escaped {
			escaped = false
			continue
		}
		if c == 92 {
			escaped = true
			continue
		}
		if bracket != nil {
			if c == 93 {
				bracket = nil
			}
		} else if c == 91 {
			bracket = new(i)
		} else if c == 40 {
			opens = append(opens, i)
		} else if c == 41 {
			v, v2 := rt.Pop(&opens)
			if rt.TryOK(v, v2, rt.NotFound{}).Err != nil {
				reason = "unopened group"
				at = i
				break
			}
		}
	}
	if escaped {
		reason = "incomplete escape sequence, reached end of pattern prematurely"
		at = len(source) - 1
	} else if bracket != nil {
		i := *bracket

		reason = "unclosed character class"
		at = i
	} else {
		v, v2 := rt.Pop(&opens)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			reason = "unclosed group"
			at = result.Value
		}
	}
	var pad strings.Builder
	for range gapChars(source[:at]) {
		pad.WriteString(" ")
	}
	return "regex parse error:\n    " + source + "\n    " + pad.String() + "^\nerror: " + reason
}
