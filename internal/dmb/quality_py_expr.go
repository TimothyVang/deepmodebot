package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func pyExprOpen(tValue PyTok) bool {
	return tValue.Kind == PyTokKindOp && (tValue.Text == "(" || tValue.Text == "[" || tValue.Text == "{")
}

func pyExprLevel(level int, tValue PyTok) int {
	if pyExprOpen(tValue) {
		return level + 1
	}
	if level > 0 && tValue.Kind == PyTokKindOp && (tValue.Text == ")" || tValue.Text == "]" || tValue.Text == "}") {
		return level - 1
	}
	return level
}

func pyTernary(tokens []PyTok) *rt.Tuple2[int, int] {
	level := 0
	first := len(tokens)
	nested := 0
	for i := range len(tokens) {
		tValue := tokens[i]
		level = pyExprLevel(level, tValue)
		if level != 0 || tValue.Kind != PyTokKindIdent {
			continue
		}
		if tValue.Text == "lambda" || tValue.Text == "for" {
			return nil
		}
		if tValue.Text == "if" {
			if first == len(tokens) {
				first = i
			} else {
				nested++
			}
		} else if tValue.Text == "else" && first < len(tokens) {
			if nested == 0 {
				return new(rt.Tuple2[int, int]{A: first, B: i})
			}
			nested--
		}
	}
	return nil
}

func pyBoolParts(tokens []PyTok, op string) [][]PyTok {
	var parts [][]PyTok
	start := 0
	level := 0
	for i := range len(tokens) {
		tValue := tokens[i]
		level = pyExprLevel(level, tValue)
		if level != 0 {
			continue
		}
		if pyIsIdent(tValue, "lambda") {
			break
		}
		if pyIsIdent(tValue, op) {
			parts = append(parts, pySlice(tokens, start, i))
			start = i + 1
		}
	}
	if start != 0 {
		parts = append(parts, pySlice(tokens, start, len(tokens)))
	}
	return parts
}

// Boolean runs contribute one cognitive point per operator change. Each
// operator still contributes a decision, including a repeated one.
func pyNestedBooleans(tokens []PyTok, m *CqMeasure) {
	i := 0
	for i < len(tokens) {
		tValue := tokens[i]
		if pyIsIdent(tValue, "lambda") {
			break
		}
		if tValue.Kind == PyTokKindFString {
			for _, sub := range tValue.Exprs {
				pyBooleans(sub, "", m)
			}
		} else if pyExprOpen(tValue) {
			if found := pyClose(tokens, i); found != nil {
				for _, part := range pySplit(pySlice(tokens, i+1, *found), ",") {
					pyBooleans(part, "", m)
				}
				i = *found
			}
		}
		i++
	}
}

func pyBooleans(expr []PyTok, parent string, m *CqMeasure) {
	tokens := pyUnwrap(expr)
	if len(tokens) == 0 || pyIsIdent(tokens[0], "lambda") {
		return
	}
	if found := pyTernary(tokens); found != nil {
		pyBooleans(pySlice(tokens, 0, found.A), "", m)
		pyBooleans(pySlice(tokens, found.A+1, found.B), "", m)
		pyBooleans(pySlice(tokens, found.B+1, len(tokens)), "", m)
		return
	}
	for _, op := range []string{"or", "and"} {
		parts := pyBoolParts(tokens, op)
		if len(parts) == 0 {
			continue
		}
		if op != parent {
			m.Cognitive++
		}
		m.Cyclomatic += len(parts) - 1
		for _, part := range parts {
			pyBooleans(part, op, m)
		}
		return
	}
	pyNestedBooleans(tokens, m)
}

func pyGeneratorAt(tokens []PyTok, i int) bool {
	return pyIsIdent(tokens[i], "for") || pyIsIdent(tokens[i], "async") && i+1 < len(tokens) && pyIsIdent(tokens[i+1], "for")
}

func pyGeneratorStart(tokens []PyTok) *int {
	level := 0
	for i := range len(tokens) {
		level = pyExprLevel(level, tokens[i])
		if level != 0 {
			continue
		}
		if pyIsIdent(tokens[i], "lambda") {
			break
		}
		if pyGeneratorAt(tokens, i) {
			return new(i)
		}
	}
	return nil
}

// A top-level else before the next generator belongs to a conditional
// expression. Only an unmatched if starts a comprehension filter.
func pyClauseEnd(tokens []PyTok, start int) int {
	level := 0
	filter := len(tokens)
	end := len(tokens)
	for i := start; i < end; i++ {
		tValue := tokens[i]
		level = pyExprLevel(level, tValue)
		if level != 0 {
			continue
		}
		if pyGeneratorAt(tokens, i) {
			return min(filter, i)
		}
		if pyIsIdent(tValue, "if") && filter == len(tokens) {
			filter = i
		}
		if pyIsIdent(tValue, "else") {
			filter = len(tokens)
		}
	}
	return filter
}

func pyScanGroup(inner []PyTok, depth int, m *CqMeasure, calls *rt.Set[string]) {
	found := pyGeneratorStart(inner)
	if found == nil {
		for _, part := range pySplit(inner, ",") {
			pyExprNodes(part, depth, m, calls)
		}
		return
	}
	pos := *found
	level := depth
	for pos < len(inner) && pyGeneratorAt(inner, pos) {
		nested := pos != *found
		if nested {
			level++
			m.Cognitive += level
			m.Cyclomatic++
			m.Nesting = max(m.Nesting, level)
		}
		var v int
		if pyIsIdent(inner[pos], "async") {
			v = 2
		} else {
			v = 1
		}
		pos += v
		pos = pyFindTop(inner, pos, len(inner), "in")
		if pos < len(inner) {
			pos++
		}
		stop := pyClauseEnd(inner, pos)
		pyExprNodes(pySlice(inner, pos, stop), level, m, calls)
		pos = stop
		for pos < len(inner) && pyIsIdent(inner[pos], "if") {
			if nested {
				m.Cognitive += 1 + level
				m.Cyclomatic++
			}
			pos++
			end := pyClauseEnd(inner, pos)
			pyExprNodes(pySlice(inner, pos, end), level, m, calls)
			pos = end
		}
	}
	pyExprNodes(pySlice(inner, 0, *found), level, m, calls)
}

func pyRecordCall(tokens []PyTok, i int, calls *rt.Set[string]) {
	if tokens[i].Text == "(" && i > 0 && tokens[i-1].Kind == PyTokKindIdent {
		name := tokens[i-1].Text
		if i >= 2 && pyIsOp(tokens[i-2], ".") || !slices.Contains(pyNonCallKeywords, name) {
			calls.Insert(name)
		}
	}
}

func pyExprNodes(expr []PyTok, depth int, m *CqMeasure, calls *rt.Set[string]) {
	tokens := pyUnwrap(expr)
	if len(tokens) == 0 {
		return
	}
	if pyIsIdent(tokens[0], "lambda") {
		colon := pyFindTop(tokens, 1, len(tokens), ":")
		if colon < len(tokens) {
			m.Nesting = max(m.Nesting, depth+1)
			pyExprNodes(pySlice(tokens, colon+1, len(tokens)), depth+1, m, calls)
		}
		return
	}
	if found := pyTernary(tokens); found != nil {
		m.Cognitive += 1 + depth
		m.Cyclomatic++
		m.Nesting = max(m.Nesting, depth+1)
		pyExprNodes(pySlice(tokens, 0, found.A), depth+1, m, calls)
		pyExprNodes(pySlice(tokens, found.A+1, found.B), depth+1, m, calls)
		pyExprNodes(pySlice(tokens, found.B+1, len(tokens)), depth+1, m, calls)
		return
	}
	i := 0
	for i < len(tokens) {
		tValue := tokens[i]
		if pyIsIdent(tValue, "lambda") {
			pyExprNodes(pySlice(tokens, i, len(tokens)), depth, m, calls)
			return
		}
		if tValue.Kind == PyTokKindFString {
			for _, sub := range tValue.Exprs {
				pyExprNodes(sub, depth, m, calls)
			}
		} else if pyExprOpen(tValue) {
			pyRecordCall(tokens, i, calls)
			if found2 := pyClose(tokens, i); found2 != nil {
				pyScanGroup(pySlice(tokens, i+1, *found2), depth, m, calls)
				i = *found2
			}
		}
		i++
	}
}

func pyWalkExpr(expr []PyTok, depth int, m *CqMeasure, calls *rt.Set[string]) int {
	before := m.Cyclomatic
	pyBooleans(expr, "", m)
	decisions := m.Cyclomatic - before
	pyExprNodes(expr, depth, m, calls)
	return decisions
}
