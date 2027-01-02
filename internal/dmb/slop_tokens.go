package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type SlopToken struct {
	Value string
	Line  int
	Pair  *int
}

func tokenByte(source string, at int) byte {
	if at < len(source) {
		return source[at]
	}
	return 0
}

func tokenIdent(c byte) bool {
	return c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122 || c == 95
}

// Skip strings before pairing brackets. Rust lifetimes have a leading
// apostrophe too, so treat one as a literal only with a closing quote.
func tokenRustRaw(text string, start int) *int {
	i := start + 1
	for tokenByte(text, i) == 35 {
		i++
	}
	if tokenByte(text, i) != 34 {
		return nil
	}
	count := i - start - 1
	i++
	for i < len(text) {
		i++
		if text[i-1] != 34 {
			continue
		}
		n := 0
		for n < count && tokenByte(text, i+n) == 35 {
			n++
		}
		if n == count {
			return new(i + n)
		}
	}
	return new(i)
}

func tokenRustChar(text string, start int) *int {
	i := start + 1
	if i == len(text) {
		return nil
	}
	if text[i] == 92 {
		i++
		for i < len(text) && i < start+14 && text[i] != 39 {
			i++
		}
		if i == start+14 {
			return nil
		}
	} else {
		i += rt.DecodeChar(text, i).Len
	}
	if tokenByte(text, i) == 39 {
		return new(i + 1)
	}
	return nil
}

func tokenLiteral(text string, start int, ext string) *int {
	c := text[start]
	i := start + 1
	if ext == "rs" && c == 114 {
		return tokenRustRaw(text, start)
	}
	if c != 34 && c != 39 && c != 96 {
		return nil
	}
	if ext == "rs" && c == 39 {
		return tokenRustChar(text, start)
	}
	triple := ext == "py" && c != 96 && tokenByte(text, i) == c && tokenByte(text, i+1) == c
	if triple {
		i += 2
	}
	for i < len(text) {
		ch := text[i]
		i++
		if ch == c {
			if !triple {
				break
			}
			if tokenByte(text, i) == c && tokenByte(text, i+1) == c {
				i += 2
				break
			}
		}
		if ch == 92 && !(c == 96 && ext == "go") && i < len(text) {
			i++
		}
	}
	return new(i)
}

func slopLiteral(text string, start int, ext string, tokens []SlopToken) *int {
	c := text[start]
	if ext == "blood" {
		if c == 34 {
			return new(cqBloodString(text, start))
		}
		if c == 114 {
			return tokenLiteral(text, start, "rs")
		}
	}
	if c == 47 && slices.Contains(slopJsExts, ext) && (len(tokens) == 0 || cqRegexAllowed([]string{tokens[len(tokens)-1].Value})) {
		return cqRegexEnd(text, start)
	}
	return tokenLiteral(text, start, ext)
}

func slopSkipBlock(text, ext string, i, line *int) {
	*i++
	depth := 1
	for *i < len(text) && depth > 0 {
		a := text[*i]
		b := tokenByte(text, *i+1)
		if a == 42 && b == 47 {
			depth--
			*i += 2
		} else if (ext == "rs" || ext == "blood") && a == 47 && b == 42 {
			depth++
			*i += 2
		} else {
			if a == 10 {
				*line++
			}
			*i++
		}
	}
}

func slopSkipComment(text, ext string, start int, i, line *int) bool {
	c := text[start]
	next := tokenByte(text, *i)
	if ext == "py" && c == 35 || ext != "py" && c == 47 && next == 47 {
		for *i < len(text) && text[*i] != 10 {
			*i++
		}
		return true
	}
	if ext != "py" && c == 47 && next == 42 {
		slopSkipBlock(text, ext, i, line)
		return true
	}
	return false
}

func slopTokenEnd(text string, start int) int {
	i := start + 1
	c := text[start]
	next := tokenByte(text, i)
	if tokenIdent(c) || c == 36 || c >= 128 {
		for i < len(text) {
			b := text[i]
			if !tokenIdent(b) && b != 36 && b < 128 {
				break
			}
			i++
		}
	} else if (c == 61 || c == 45) && next == 62 || c == 58 && next == 58 {
		i++
	}
	return i
}

func slopPushToken(value string, line int, stack *[]int, tokens *[]SlopToken) {
	var pair *int
	if value == "{" || value == "(" || value == "[" {
		*stack = append(*stack, len(*tokens))
	} else if !(len(*stack) == 0) && (value == "}" || value == ")" || value == "]") {
		open := (*stack)[len(*stack)-1]
		var expected string
		switch value {
		case "}":
			expected = "{"
		case ")":
			expected = "("
		default:
			expected = "["
		}
		if (*tokens)[open].Value == expected {
			_, _ = rt.Pop(stack)
			(*tokens)[open].Pair = new(len(*tokens))
			pair = new(open)
		}
	}
	*tokens = append(*tokens, SlopToken{Value: value, Line: line, Pair: pair})
}

func slopTokens(text, ext string) []SlopToken {
	var tokens []SlopToken
	var stack []int
	i := 0
	line := 1
	for i < len(text) {
		start := i
		c := text[i]
		i++
		if c == 10 {
			line++
			continue
		}
		if c == 32 || c == 9 || c == 12 || c == 13 {
			continue
		}
		if slopSkipComment(text, ext, start, &i, &line) {
			continue
		}
		if found := slopLiteral(text, start, ext, tokens); found != nil {
			tokens = append(tokens, SlopToken{Value: "<literal>", Line: line})
			for j := start; j < *found; j++ {
				if text[j] == 10 {
					line++
				}
			}
			i = *found
			continue
		}
		i = slopTokenEnd(text, start)
		value := text[start:i]
		slopPushToken(value, line, &stack, &tokens)
	}
	return tokens
}

func tokenSequence(tokens []SlopToken, at int, pattern []string) bool {
	if at+len(pattern) > len(tokens) {
		return false
	}
	for i := range len(pattern) {
		if tokens[at+i].Value != pattern[i] {
			return false
		}
	}
	return true
}

func nextTopLevel(tokens []SlopToken, start, end int, stops []string) int {
	at := start
	for at < end && !slices.Contains(stops, tokens[at].Value) {
		pair := rt.Or(tokens[at].Pair, at)
		if pair > at {
			at = pair + 1
		} else {
			at = at + 1
		}
	}
	return min(at, end)
}

func beforeAttributes(tokens []SlopToken, at int) int {
	i := at
	for i >= 2 && tokens[i-1].Value == "]" {
		found := tokens[i-1].Pair
		if found == nil {
			break
		}
		if *found == 0 || tokens[*found-1].Value != "#" {
			break
		}
		i = *found - 1
	}
	return i
}

func afterAttributes(tokens []SlopToken, at int) int {
	i := at
	for tokenSequence(tokens, i, []string{"#", "["}) {
		found := tokens[i+1].Pair
		if found == nil {
			break
		}
		i = *found + 1
	}
	return i
}

func cfgRanges(tokens []SlopToken) []SlopRange {
	var ranges []SlopRange
	for i := range len(tokens) {
		if tokens[i].Value != "#" || !tokenSequence(tokens, i, []string{"#", "[", "cfg", "(", "test", ")", "]"}) {
			continue
		}
		start := beforeAttributes(tokens, i)
		body := nextTopLevel(tokens, afterAttributes(tokens, i+7), len(tokens), []string{"{", ";"})
		if body >= len(tokens) {
			continue
		}
		end := rt.Or(tokens[body].Pair, body)
		ranges = append(ranges, SlopRange{Start: tokens[start].Line, End: tokens[end].Line})
	}
	return ranges
}

func slopRustRanges(text string) []SlopRange {
	return cfgRanges(slopTokens(text, "rs"))
}
