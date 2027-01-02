package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type PyTokKind int

const (
	PyTokKindIdent PyTokKind = iota
	PyTokKindStringLit
	PyTokKindFString
	PyTokKindNumberLit
	PyTokKindOp
	PyTokKindNewline
	PyTokKindIndent
	PyTokKindDedent
)

var pyTokKindNames = [...]string{"Ident", "StringLit", "FString", "NumberLit", "Op", "Newline", "Indent", "Dedent"}

func (v PyTokKind) String() string      { return "PyTokKind." + pyTokKindNames[v] }
func (v PyTokKind) EnumNames() []string { return pyTokKindNames[:] }

type PyTok struct {
	Kind  PyTokKind
	Line  int
	Text  string
	Exprs [][]PyTok
}

func pyIsIdent(tValue PyTok, expected string) bool {
	return tValue.Kind == PyTokKindIdent && tValue.Text == expected
}

func pyIsOp(tValue PyTok, expected string) bool {
	return tValue.Kind == PyTokKindOp && tValue.Text == expected
}

func pyAsIdent(tValue PyTok) *string {
	if tValue.Kind == PyTokKindIdent {
		return new(tValue.Text)
	}
	return nil
}

func pyAsOp(tValue PyTok) *string {
	if tValue.Kind == PyTokKindOp {
		return new(tValue.Text)
	}
	return nil
}

var pyNonCallKeywords []string = []string{"if", "elif", "else", "for", "while", "return", "yield", "raise", "assert", "del", "and", "or", "not", "in", "is", "lambda", "with", "except", "finally", "try", "class", "def", "async", "await", "import", "from", "as", "global", "nonlocal", "pass", "break", "continue"}

func pyQuote(c byte) bool {
	return c == 34 || c == 39
}

func pyBracketOpen(c byte) bool {
	return c == 40 || c == 91 || c == 123
}

func pyBracketClose(c byte) bool {
	return c == 41 || c == 93 || c == 125
}

func pyTokTriple(text string, start int) bool {
	return start+2 < len(text) && text[start+1] == text[start] && text[start+2] == text[start]
}

func pyEscapeEnd(text string, start int, lines *int) *int {
	pos := start + 1
	if pos == len(text) {
		return nil
	}
	if text[pos] == 13 && pos+1 < len(text) && text[pos+1] == 10 {
		pos++
	}
	if text[pos] == 10 {
		*lines++
	}
	return new(pos)
}

func pyScanString(text string, start int) *rt.Tuple2[int, int] {
	triple := pyTokTriple(text, start)
	var v int
	if triple {
		v = 3
	} else {
		v = 1
	}
	pos := start + v
	lines := 0
	for pos < len(text) {
		c := text[pos]
		if c == 92 {
			found := pyEscapeEnd(text, pos, &lines)
			if found == nil {
				return nil
			}
			pos = *found
		} else if c == 10 {
			if !triple {
				return nil
			}
			lines++
		} else if c == text[start] {
			if !triple {
				return new(rt.Tuple2[int, int]{A: pos + 1, B: lines})
			}
			if pyTokTriple(text, pos) {
				return new(rt.Tuple2[int, int]{A: pos + 3, B: lines})
			}
		}
		pos++
	}
	return nil
}

func pyFieldTokens(raw string, depth int) []PyTok {
	src := rt.Trim(raw)
	if strings.HasSuffix(src, "=") && !strings.HasSuffix(src, "==") && !strings.HasSuffix(src, "!=") && !strings.HasSuffix(src, "<=") && !strings.HasSuffix(src, ">=") && !strings.HasSuffix(src, ":=") {
		src = rt.Trim(src[:len(src)-1])
	}
	if src == "" {
		return []PyTok{}
	}
	found := tokenizePythonDepth(src, depth+1)
	if found == nil {
		return []PyTok{}
	}
	var cleaned []PyTok
	for _, tValue := range *found {
		if tValue.Kind != PyTokKindIndent && tValue.Kind != PyTokKindDedent && tValue.Kind != PyTokKindNewline {
			cleaned = append(cleaned, rt.Clone(tValue))
		}
	}
	return cleaned
}

func pyFieldBounds(inner string, start int) (*int, int) {
	i := start
	var stop *int
	nesting := 0
	for i < len(inner) {
		c := inner[i]
		if pyQuote(c) {
			if found := pyScanString(inner, i); found != nil {
				i = found.A
				continue
			}
		} else if pyBracketOpen(c) {
			nesting++
		} else if pyBracketClose(c) {
			if c == 125 && nesting == 0 {
				return new(rt.Or(stop, i)), i + 1
			}
			if nesting > 0 {
				nesting--
			}
		} else if nesting == 0 && stop == nil {
			// A top-level conversion or format spec ends the expression. Keep
			// scanning to skip nested fields inside the format specification.
			conversion := c == 33 && i+1 < len(inner) && inner[i+1] != 61
			if c == 58 || conversion {
				stop = new(i)
			}
		}
		i++
	}
	return stop, i
}

func pyFstringExprs(raw string, depth int) [][]PyTok {
	if depth >= 8 || len(raw) < 2 {
		return [][]PyTok{}
	}
	var delim int
	if len(raw) >= 6 && pyTokTriple(raw, 0) {
		delim = 3
	} else {
		delim = 1
	}
	inner := raw[delim : len(raw)-delim]
	var exprs [][]PyTok
	i := 0
	for i < len(inner) {
		b := inner[i]
		i++
		if (b == 123 || b == 125) && i < len(inner) && inner[i] == b {
			i++
			continue
		}
		if b != 123 {
			continue
		}
		start := i
		end, next := pyFieldBounds(inner, start)
		i = next
		if end != nil {
			tokens := pyFieldTokens(inner[start:*end], depth)
			if !(len(tokens) == 0) {
				exprs = append(exprs, tokens)
			}
		}
	}
	return exprs
}

func pyOpWidth(text string, pos int) int {
	if pos+1 >= len(text) || text[pos+1] >= 128 {
		return 1
	}
	if pos+2 < len(text) && text[pos+2] < 128 {
		subject := text[pos : pos+3]
		switch subject {
		case "**=", "//=", "<<=", ">>=", "...":
			return 3
		default:
		}
	}
	subject2 := text[pos : pos+2]
	switch subject2 {
	case "==", "!=", "<=", ">=", "**", "//", "<<", ">>", "->", ":=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "@=":
		return 2
	default:
		return 1
	}
}

func pyNewline(tokens *[]PyTok, line int) {
	if !(len(*tokens) == 0) && (*tokens)[len(*tokens)-1].Kind != PyTokKindNewline {
		*tokens = append(*tokens, PyTok{Kind: PyTokKindNewline, Line: line})
	}
}

func tokenizePython(text string) *[]PyTok {
	return tokenizePythonDepth(text, 0)
}

type PyCursor struct {
	Pos      int
	Line     int
	AtStart  bool
	Brackets int
	Indents  []int
	Tokens   []PyTok
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *PyCursor) SetDefaults() {
	v.Line = 1
	v.AtStart = true
	v.Indents = []int{0}
}

func pyLexIndent(text string, s *PyCursor) bool {
	column := 0
loop155:
	for s.Pos < len(text) {
		subject := text[s.Pos]
		switch subject {
		case 32:
			column++
		case 9:
			column = (column/8 + 1) * 8
		case 12:
		default:
			break loop155
		}
		s.Pos++
	}
	if s.Pos == len(text) {
		return true
	}
	first := text[s.Pos]
	if first == 35 || first == 13 || first == 10 {
		return true
	}
	s.AtStart = false
	if column > s.Indents[len(s.Indents)-1] {
		s.Indents = append(s.Indents, column)
		s.Tokens = append(s.Tokens, PyTok{Kind: PyTokKindIndent, Line: s.Line})
		return true
	}
	for s.Indents[len(s.Indents)-1] > column {
		_, _ = rt.Pop(&s.Indents)
		s.Tokens = append(s.Tokens, PyTok{Kind: PyTokKindDedent, Line: s.Line})
	}
	return s.Indents[len(s.Indents)-1] == column
}

func pyLexLineBreak(text string, s *PyCursor) {
	b := text[s.Pos]
	s.Pos++
	if b == 92 {
		after := s.Pos
		if after < len(text) && text[after] == 13 {
			after++
		}
		if after < len(text) && text[after] == 10 {
			s.Pos = after + 1
			s.Line++
		}
		return
	}
	if b == 13 && s.Pos < len(text) && text[s.Pos] == 10 {
		s.Pos++
	}
	if s.Brackets == 0 {
		if !s.AtStart {
			pyNewline(&s.Tokens, s.Line)
		}
		s.AtStart = true
	}
	s.Line++
}

func pyLexString(text string, depth int, s *PyCursor, formatted bool) bool {
	found := pyScanString(text, s.Pos)
	if found == nil {
		return false
	}
	var exprs [][]PyTok
	if formatted {
		exprs = pyFstringExprs(text[s.Pos:found.A], depth)
	} else {
		exprs = [][]PyTok{}
	}
	var kind PyTokKind
	if len(exprs) == 0 {
		kind = PyTokKindStringLit
	} else {
		kind = PyTokKindFString
	}
	s.Tokens = append(s.Tokens, PyTok{Kind: kind, Line: s.Line, Exprs: exprs})
	s.Line += found.B
	s.Pos = found.A
	return true
}

func pyLexWord(text string, depth int, s *PyCursor) bool {
	start := s.Pos
	for ch := range rt.Chars(text[start:len(text)]) {
		var width int
		if ch < 128 {
			width = 1
		} else if ch < 2048 {
			width = 2
		} else if ch < 65536 {
			width = 3
		} else {
			width = 4
		}
		if ch != 95 && !rt.IsAlphanumeric(ch) {
			if s.Pos == start {
				s.Pos += width
				return true
			}
			break
		}
		s.Pos += width
	}
	word := text[start:s.Pos]
	if s.Pos < len(text) && pyQuote(text[s.Pos]) && len(word) <= 2 {
		subject := rt.AsciiLower(word)
		switch subject {
		case "r", "u", "b", "rb", "br":
			return pyLexString(text, depth, s, false)
		case "f", "rf", "fr":
			return pyLexString(text, depth, s, true)
		default:
		}
	}
	s.Tokens = append(s.Tokens, PyTok{Kind: PyTokKindIdent, Line: s.Line, Text: word})
	return true
}

func pyLexNumber(text string, s *PyCursor) {
	s.Pos++
	for s.Pos < len(text) {
		c := text[s.Pos]
		exp := (c == 43 || c == 45) && (text[s.Pos-1] == 101 || text[s.Pos-1] == 69)
		if !rt.IsASCIIAlnum(c) && c != 95 && c != 46 && !exp {
			break
		}
		s.Pos++
	}
	s.Tokens = append(s.Tokens, PyTok{Kind: PyTokKindNumberLit, Line: s.Line})
}

func pyLexOperator(text string, s *PyCursor) {
	b := text[s.Pos]
	if pyBracketOpen(b) {
		s.Brackets++
	}
	if pyBracketClose(b) && s.Brackets > 0 {
		s.Brackets--
	}
	end := s.Pos + pyOpWidth(text, s.Pos)
	s.Tokens = append(s.Tokens, PyTok{Kind: PyTokKindOp, Line: s.Line, Text: text[s.Pos:end]})
	s.Pos = end
}

func pyLexNext(text string, depth int, s *PyCursor) bool {
	b := text[s.Pos]
	switch b {
	case 32, 9, 12:
		s.Pos++
	case 35:
		for s.Pos < len(text) && text[s.Pos] != 10 {
			s.Pos++
		}
	case 92, 13, 10:
		pyLexLineBreak(text, s)
	default:
		if pyQuote(b) {
			return pyLexString(text, depth, s, false)
		}
		if rt.IsASCIIAlpha(b) || b == 95 || b >= 128 {
			return pyLexWord(text, depth, s)
		}
		fraction := b == 46 && s.Pos+1 < len(text) && rt.IsASCIIDigit(text[s.Pos+1])
		if rt.IsASCIIDigit(b) || fraction {
			pyLexNumber(text, s)
		} else {
			pyLexOperator(text, s)
		}
	}
	return true
}

func tokenizePythonDepth(text string, depth int) *[]PyTok {
	var v int
	if strings.HasPrefix(text, "\ufeff") {
		v = 3
	} else {
		v = 0
	}
	s := PyCursor{Pos: v, Line: 1, AtStart: true, Indents: []int{0}}
	for s.Pos < len(text) {
		if s.AtStart && s.Brackets == 0 {
			if !pyLexIndent(text, &s) {
				return nil
			}
			if s.Pos == len(text) {
				break
			}
		}
		if !pyLexNext(text, depth, &s) {
			return nil
		}
	}
	if s.Brackets != 0 {
		return nil
	}
	pyNewline(&s.Tokens, s.Line)
	for len(s.Indents) > 1 {
		_, _ = rt.Pop(&s.Indents)
		s.Tokens = append(s.Tokens, PyTok{Kind: PyTokKindDedent, Line: s.Line})
	}
	return new(s.Tokens)
}
