package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func slopSuppressionMessage(ext string) string {
	switch ext {
	case "py":
		return "Inline Python lint/type suppression added."
	case "ts", "tsx", "js", "jsx", "mjs", "cjs", "css":
		return "Inline JS/TS/CSS lint/type suppression added."
	case "rs":
		return "Inline Rust lint suppression (`#[allow(`) added in production code."
	case "go":
		return "Inline Go lint suppression (`//nolint`) added."
	default:
		return ""
	}
}

func suppressionAlpha(b byte) bool {
	return b >= 65 && b <= 90 || b >= 97 && b <= 122
}

func suppressionWord(b byte) bool {
	return suppressionAlpha(b) || b >= 48 && b <= 57 || b == 95
}

func suppressionDirective(ext, body string) bool {
	if ext == "py" {
		return strings.Contains(body, "# noqa") || strings.Contains(body, "# type: ignore") || strings.Contains(body, "# pyright: ignore")
	}
	if ext == "go" {
		var end int
		if strings.HasPrefix(body, "nolint") {
			end = 6
		} else if strings.HasPrefix(body, " nolint") {
			end = 7
		} else {
			return false
		}
		return len(body) == end || body[end] == 58 || rt.IsSpace(rt.DecodeChar(body, end).C)
	}
	for _, directive := range []string{"@ts-ignore", "@ts-expect-error", "eslint-disable", "biome-ignore"} {
		offset := 0
		for offset < len(body) {
			idx, ok := rt.Find(body[offset:len(body)], directive)
			if !ok {
				break
			}
			start := offset + idx
			if start == 0 || !suppressionWord(body[start-1]) && body[start-1] != 45 {
				return true
			}
			offset = start + len(directive)
		}
	}
	return false
}

func suppressionHits(hits *[]int, first, last int, ranges []SlopRange) {
	end := last + 1
	for line := first; line < end; line++ {
		if !(len(*hits) == 0) && (*hits)[len(*hits)-1] >= line {
			continue
		}
		var testLine bool
		found := false
		for _, span := range ranges {
			if line >= span.Start && line <= span.End {
				testLine = true
				found = true
				break
			}
		}
		if !found {
			testLine = false
		}
		if !testLine {
			*hits = append(*hits, line)
		}
	}
}

func rustSuppressionHits(text string, ranges []SlopRange) []int {
	tokens := slopTokens(text, "rs")
	var hits []int
	for i := range len(tokens) {
		if tokens[i].Value != "#" {
			continue
		}
		var open int
		if tokenSequence(tokens, i, []string{"#", "[", "allow", "("}) {
			open = i + 1
		} else if tokenSequence(tokens, i, []string{"#", "!", "[", "allow", "("}) {
			open = i + 2
		} else {
			continue
		}
		closeValue := rt.Or(tokens[open].Pair, open)
		suppressionHits(&hits, tokens[i].Line, tokens[closeValue].Line, ranges)
	}
	return hits
}

func suppressionTriple(text string, i int, q byte) bool {
	return i+2 < len(text) && text[i] == q && text[i+1] == q && text[i+2] == q
}

func suppressionQuote(text string, start int, python bool, line *int) int {
	quote := text[start]
	triple := python && suppressionTriple(text, start, quote)
	var i int
	if triple {
		i = start + 3
	} else {
		i = start + 1
	}
	for i < len(text) {
		b := text[i]
		if b == 92 && quote != 96 && i+1 < len(text) {
			if text[i+1] == 10 {
				*line++
			}
			i += 2
			continue
		}
		if b == 10 {
			if !triple && quote != 96 {
				return i
			}
			*line++
		}
		if b == quote {
			if !triple {
				return i + 1
			}
			if suppressionTriple(text, i, quote) {
				return i + 3
			}
		}
		i++
	}
	return i
}

func suppressionRegex(text string, start int) int {
	i := start + 1
	inClass := false
	for i < len(text) {
		b := text[i]
		if b == 10 {
			break
		}
		if b == 92 && i+1 < len(text) && text[i+1] != 10 {
			i += 2
			continue
		}
		i++
		if b == 91 {
			inClass = true
		}
		if b == 93 {
			inClass = false
		}
		if b == 47 && !inClass {
			for i < len(text) && suppressionAlpha(text[i]) {
				i++
			}
			break
		}
	}
	return i
}

// Template interpolations can contain both comments and nested templates.
// Remember the brace depth at each interpolation to resume literal scanning.
type SuppressionJs struct {
	Template      bool
	Regex         bool
	Depth         int
	Interpolation []int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *SuppressionJs) SetDefaults() {
	v.Regex = true
}

func suppressionJsToken(text string, i int, js *SuppressionJs) int {
	b := text[i]
	if b == 123 {
		js.Depth++
		js.Regex = true
	} else if b == 125 {
		suppressionJsCloseBrace(js)
	} else {
		if suppressionWord(b) || b == 36 {
			end := i + 1
			for end < len(text) && (suppressionWord(text[end]) || text[end] == 36) {
				end++
			}
			subject := text[i:end]
			switch subject {
			case "return", "case", "throw", "typeof", "void", "delete", "in", "of", "instanceof", "new", "yield", "await", "else", "do":
				js.Regex = true
			default:
				js.Regex = false
			}
			return end
		}
		if (b == 43 || b == 45) && i+1 < len(text) && text[i+1] == b {
			js.Regex = false
			return i + 2
		}
		if b != 32 && b != 9 && b != 13 {
			end2 := i + rt.DecodeChar(text, i).Len
			js.Regex = strings.Contains("(,=:[!&|?;+-*/%~^<>", text[i:end2])
			return end2
		}
	}
	return i + 1
}

func suppressionJsCloseBrace(js *SuppressionJs) {
	if !(len(js.Interpolation) == 0) && js.Interpolation[len(js.Interpolation)-1] == js.Depth {
		_, _ = rt.Pop(&js.Interpolation)
		js.Template = true
	} else {
		if js.Depth > 0 {
			js.Depth--
		}
		js.Regex = false
	}
}

func suppressionTemplate(text string, js *SuppressionJs, i, line *int) {
	b := text[*i]
	next := tokenByte(text, *i+1)
	if b == 92 && *i+1 < len(text) {
		if next == 10 {
			*line++
		}
		*i += 2
	} else if b == 36 && next == 123 {
		js.Interpolation = append(js.Interpolation, js.Depth)
		js.Template = false
		js.Regex = true
		*i += 2
	} else {
		if b == 96 {
			js.Template = false
			js.Regex = false
		}
		*i++
	}
}

func suppressionLine(ext, text string, start, line int, hits *[]int) int {
	end := start
	for end < len(text) && text[end] != 10 {
		end++
	}
	if suppressionDirective(ext, text[start:end]) {
		suppressionHits(hits, line, line, []SlopRange{})
	}
	return end
}

func suppressionBlock(ext, text string, i, line *int, hits *[]int) {
	start := *i + 2
	first := *line
	*i = start
	for *i < len(text) {
		if text[*i] == 42 && *i+1 < len(text) && text[*i+1] == 47 {
			break
		}
		if text[*i] == 10 {
			*line++
		}
		*i++
	}
	if suppressionDirective(ext, text[start:*i]) {
		suppressionHits(hits, first, *line, []SlopRange{})
	}
	if *i < len(text) {
		*i += 2
	}
}

func suppressionLineStart(ext string, b, next byte) bool {
	if ext == "py" {
		return b == 35
	}
	return ext != "css" && b == 47 && next == 47
}

func suppressionStringStart(ext string, b byte) bool {
	return b == 34 || b == 39 || ext == "go" && b == 96
}

func slopSuppressions(ext, text string, ranges []SlopRange) []int {
	if ext == "rs" {
		return rustSuppressionHits(text, ranges)
	}
	if slopSuppressionMessage(ext) == "" {
		return []int{}
	}
	python := ext == "py"
	javascript := !python && ext != "go" && ext != "css"
	js := SuppressionJs{Regex: true}
	var hits []int
	i := 0
	line := 1
	for i < len(text) {
		b := text[i]
		next := tokenByte(text, i+1)
		if b == 10 {
			line++
			i++
			continue
		}
		if js.Template {
			suppressionTemplate(text, &js, &i, &line)
		} else if suppressionStringStart(ext, b) {
			i = suppressionQuote(text, i, python, &line)
			js.Regex = false
		} else if suppressionLineStart(ext, b, next) {
			var v int
			if python {
				v = i
			} else {
				v = i + 2
			}
			i = suppressionLine(ext, text, v, line, &hits)
		} else if !python && b == 47 && next == 42 {
			suppressionBlock(ext, text, &i, &line, &hits)
		} else if javascript && b == 96 {
			js.Template = true
			i++
		} else if javascript && b == 47 && js.Regex {
			i = suppressionRegex(text, i)
			js.Regex = false
		} else if javascript {
			i = suppressionJsToken(text, i, &js)
		} else {
			i++
		}
	}
	return hits
}
