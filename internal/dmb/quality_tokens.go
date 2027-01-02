package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func cqBlockComment(text string, start int, nested bool) (int, int) {
	i := start + 2
	depth := 1
	lines := 0
	for i < len(text) && depth > 0 {
		c := text[i]
		next := tokenByte(text, i+1)
		if c == 42 && next == 47 {
			depth--
			i += 2
		} else if nested && c == 47 && next == 42 {
			depth++
			i += 2
		} else {
			if c == 10 {
				lines++
			}
			i++
		}
	}
	return i, lines
}

// The Rust scanner treats an apostrophe that doesn't form a character
// literal as a lifetime marker and resumes scanning at the next byte.
func cqRustChar(text string, start int) *int {
	i := start + 1
	if i+1 >= len(text) {
		return nil
	}
	c := text[i]
	if c == 10 || c == 13 || c == 39 {
		return nil
	}
	if c != 92 {
		i += rt.DecodeChar(text, i).Len
		if tokenByte(text, i) == 39 {
			return new(i + 1)
		}
		return nil
	}
	i++
	for i < len(text) && i < start+14 {
		b := text[i]
		if b == 10 || b == 13 {
			return nil
		}
		if b == 39 && i > start+2 {
			return new(i + 1)
		}
		i++
	}
	return nil
}

func cqSingleQuote(text string, start int, rust bool) *int {
	i := start + 1
	if rust {
		return cqRustChar(text, start)
	}
	for i < len(text) {
		c := text[i]
		if c == 10 || c == 13 {
			return nil
		}
		if c == 39 {
			return new(i + 1)
		}
		if c == 92 {
			if i+1 >= len(text) || text[i+1] == 10 {
				return nil
			}
			i++
		}
		i++
	}
	return nil
}

func cqRegexAllowed(tokens []string) bool {
	if len(tokens) == 0 {
		return true
	}
	subject := tokens[len(tokens)-1]
	switch subject {
	case "=", "(", "[", "{", ",", ":", ";", "!", "?", "&&", "||", "=>", "return", "case", "throw", "typeof", "in", "of":
		return true
	default:
		return false
	}
}

func cqRegexEnd(text string, start int) *int {
	i := start + 1
	bracket := false
	for i < len(text) {
		b := text[i]
		i++
		if b == 10 || b == 13 {
			return nil
		}
		if b == 92 {
			if i >= len(text) || text[i] == 10 || text[i] == 13 {
				return nil
			}
			i++
		} else if b == 91 {
			bracket = true
		} else if b == 93 {
			bracket = false
		} else if b == 47 && !bracket {
			for i < len(text) {
				flag := text[i]
				if !(flag >= 65 && flag <= 90) && !(flag >= 97 && flag <= 122) {
					break
				}
				i++
			}
			return new(i)
		}
	}
	return nil
}

func cqNumberEnd(text string, start int) int {
	i := start + 1
	ok := text[start] == 48
	if ok {
		var v bool
		subject := tokenByte(text, i)
		switch subject {
		case 120, 88, 98, 66, 111, 79:
			v = true
		default:
			v = false
		}
		ok = v
	}
	radix := ok
	if radix {
		i++
	}
	decimalValue := false
	for i < len(text) {
		b := text[i]
		if b == 95 || b >= 48 && b <= 57 || radix && (b >= 65 && b <= 70 || b >= 97 && b <= 102) {
			i++
			continue
		}
		next := tokenByte(text, i+1)
		if b != 46 || radix || decimalValue || next < 48 || next > 57 {
			break
		}
		decimalValue = true
		i++
	}
	return i
}

func cqOperator(text string, start int, tokens []string, js bool) int {
	c := text[start]
	if c >= 128 {
		return 0
	}
	if start+1 < len(text) && text[start+1] < 128 {
		subject := text[start : start+2]
		switch subject {
		case "=>", "->", "::", "??", "?.", "&&", "||", "==", "!=", "<=", ">=":
			return 2
		default:
		}
	}
	if c == 42 && js && !(len(tokens) == 0) && tokens[len(tokens)-1] == "function" {
		return 1
	}
	subject2 := text[start : start+1]
	switch subject2 {
	case "{", "}", "(", ")", "[", "]", ";", ",", "?", ":", "=", ".", "<", ">", "/":
		return 1
	default:
		return 0
	}
}

func cqTrackBracket(out *CqTokens, stack *[]int, value string) {
	if value == "{" || value == "(" || value == "[" {
		*stack = append(*stack, len(out.Tokens))
		return
	}
	if len(*stack) == 0 {
		return
	}
	var expected string
	switch value {
	case "}":
		expected = "{"
	case ")":
		expected = "("
	case "]":
		expected = "["
	default:
		return
	}
	top := (*stack)[len(*stack)-1]
	if out.Tokens[top] == expected {
		_, _ = rt.Pop(stack)
		out.Closes.Insert(top, len(out.Tokens))
	}
}

func cqTrivia(text string, start int, nested bool) *rt.Tuple2[int, int] {
	subject := text[start]
	switch subject {
	case 10:
		return new(rt.Tuple2[int, int]{A: start + 1, B: 1})
	case 32, 9, 12, 13:
		return new(rt.Tuple2[int, int]{A: start + 1, B: 0})
	case 47:
		subject2 := tokenByte(text, start+1)
		switch subject2 {
		case 47:
			i := start + 2
			for i < len(text) && text[i] != 10 {
				i++
			}
			return new(rt.Tuple2[int, int]{A: i, B: 0})
		case 42:
			v, v2 := cqBlockComment(text, start, nested)
			return new(rt.Tuple2[int, int]{A: v, B: v2})
		default:
			return nil
		}
	default:
		return nil
	}
}

func cqLiteralEnd(text string, start int, ext string, js bool, tokens []string) *int {
	c := text[start]
	if c == 39 {
		return cqSingleQuote(text, start, ext == ".rs")
	}
	if c == 34 && ext == ".blood" {
		return new(cqBloodString(text, start))
	}
	if c == 114 {
		next := tokenByte(text, start+1)
		if next == 35 || ext == ".blood" && next == 34 {
			return tokenLiteral(text, start, "rs")
		}
	}
	if c == 34 || c == 96 {
		var v string
		if ext == ".go" {
			v = "go"
		} else {
			v = ""
		}
		return tokenLiteral(text, start, v)
	}
	if c >= 48 && c <= 57 {
		return new(cqNumberEnd(text, start))
	}
	if c == 47 && js && cqRegexAllowed(tokens) {
		return cqRegexEnd(text, start)
	}
	return nil
}

func cqSymbolEnd(text string, start int, js bool, out *CqTokens, stack *[]int) int {
	c := text[start]
	if tokenIdent(c) || c == 36 {
		i := start + 1
		for i < len(text) && (tokenIdent(text[i]) || text[i] == 36) {
			i++
		}
		return i
	}
	width := cqOperator(text, start, out.Tokens, js)
	if width == 1 {
		cqTrackBracket(out, stack, text[start:start+1])
	}
	return start + width
}

func cqTokens(text, ext string) CqTokens {
	out := CqTokens{Closes: rt.Map[int, int]{}}
	var stack []int
	js := cqJs(ext)
	nested := ext == ".rs" || ext == ".blood"
	line := 1
	i := 0
	for i < len(text) {
		start := i
		if found := cqTrivia(text, start, nested); found != nil {
			i = found.A
			line += found.B
			continue
		}
		if found2 := cqLiteralEnd(text, start, ext, js, out.Tokens); found2 != nil {
			out.Tokens = append(out.Tokens, "<lit>")
			out.Lines = append(out.Lines, line)
			for j := start; j < *found2; j++ {
				if text[j] == 10 {
					line++
				}
			}
			i = *found2
			continue
		}
		i = cqSymbolEnd(text, start, js, &out, &stack)
		if i == start {
			i++
			continue
		}
		out.Tokens = append(out.Tokens, text[start:i])
		out.Lines = append(out.Lines, line)
	}
	return out
}
