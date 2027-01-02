package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func pySlice(toks []PyTok, start, end int) []PyTok {
	if end <= start {
		return []PyTok{}
	}
	return rt.Clone(toks[start:end])
}

func pyClose(toks []PyTok, open int) *int {
	if open >= len(toks) {
		return nil
	}
	found := pyAsOp(toks[open])
	if found == nil {
		return nil
	}
	left := *found
	var right string
	switch left {
	case "(":
		right = ")"
	case "[":
		right = "]"
	case "{":
		right = "}"
	default:
		return nil
	}
	depth := 0
	end := len(toks)
	for i := open; i < end; i++ {
		if pyIsOp(toks[i], left) {
			depth++
		}
		if pyIsOp(toks[i], right) {
			depth--
			if depth == 0 {
				return new(i)
			}
		}
	}
	return nil
}

func pyFindTop(toks []PyTok, start, end int, term string) int {
	depth := 0
	for i := start; i < end; i++ {
		if depth == 0 && (pyIsOp(toks[i], term) || pyIsIdent(toks[i], term)) {
			return i
		}
		subject := rt.Or(pyAsOp(toks[i]), "")
		switch subject {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		default:
		}
	}
	return end
}

func pySplit(toks []PyTok, op string) [][]PyTok {
	var chunks [][]PyTok
	start := 0
	for start < len(toks) {
		end := pyFindTop(toks, start, len(toks), op)
		chunks = append(chunks, pySlice(toks, start, end))
		start = end + 1
	}
	return chunks
}

func pyUnwrap(toks []PyTok) []PyTok {
	start := 0
	end := len(toks)
	for start+2 <= end && pyIsOp(toks[start], "(") {
		if rt.Or(pyClose(toks, start), end) != end-1 {
			break
		}
		if pyFindTop(toks, start+1, end-1, ",") < end-1 || pyFindTop(toks, start+1, end-1, "for") < end-1 {
			break
		}
		start++
		end--
	}
	return pySlice(toks, start, end)
}

// Clause headers stay beside their controlling statement. Each suite owns its
// child statements, so a nested function can be measured without its parent.
type PyStmt struct {
	Kind       string
	Expr       []PyTok
	Body       []PyStmt
	Name       string
	Decorators []string
	Line       int
	End        int
}

func pySimple(line []PyTok, out *[]PyStmt) {
	for _, chunk := range pySplit(line, ";") {
		if len(chunk) == 0 {
			continue
		}
		if len(chunk) == 1 && pyIsIdent(chunk[0], "pass") {
			*out = append(*out, PyStmt{Kind: "pass"})
		} else if len(chunk) == 1 && chunk[0].Kind == PyTokKindStringLit {
			*out = append(*out, PyStmt{Kind: "doc"})
		} else if pyIsIdent(chunk[0], "return") || pyIsIdent(chunk[0], "raise") {
			*out = append(*out, PyStmt{Kind: chunk[0].Text, Expr: pySlice(chunk, 1, len(chunk))})
		} else {
			*out = append(*out, PyStmt{Kind: "simple", Expr: rt.Clone(chunk)})
		}
	}
}

func pyDecorator(toks []PyTok, start, end int) string {
	name := ""
	for i := start; i < end; i++ {
		if found := pyAsIdent(toks[i]); found != nil {
			name = *found
		} else if !pyIsOp(toks[i], ".") {
			break
		}
	}
	return name
}

func pySkipLines(toks []PyTok, start int) int {
	i := start
	for i < len(toks) && toks[i].Kind == PyTokKindNewline {
		i++
	}
	return i
}

func pyLineEnd(toks []PyTok, start int) int {
	end := len(toks)
	for i := start; i < end; i++ {
		subject := toks[i].Kind
		switch subject {
		case PyTokKindNewline, PyTokKindIndent, PyTokKindDedent:
			return i
		default:
		}
	}
	return len(toks)
}

func pyHeader(toks []PyTok, start, end int, cases bool) *rt.Tuple3[string, int, int] {
	asyncDef := pyIsIdent(toks[start], "async")
	var kw int
	if asyncDef {
		kw = start + 1
	} else {
		kw = start
	}
	if kw >= end {
		return nil
	}
	found := pyAsIdent(toks[kw])
	if found == nil {
		return nil
	}
	kind := *found
	switch kind {
	case "def", "for", "with":
	case "if", "elif", "else", "class", "try", "except", "finally", "while", "match":
		if asyncDef {
			return nil
		}
	case "case":
		if !cases {
			return nil
		}
	default:
		return nil
	}
	colon := pyFindTop(toks, kw+1, end, ":")
	if colon == end {
		return nil
	}
	if kind == "match" {
		indent := pySkipLines(toks, end)
		if colon <= kw+1 || indent >= len(toks) || !(toks[indent].Kind == PyTokKindIndent) {
			return nil
		}
		first := pySkipLines(toks, indent+1)
		if first >= len(toks) || !pyIsIdent(toks[first], "case") {
			return nil
		}
	}
	return new(rt.Tuple3[string, int, int]{A: kind, B: kw, C: colon})
}

func pyStatementHeader(toks []PyTok, kw, colon int, decorators []string, stmt *PyStmt) bool {
	kind := stmt.Kind
	if kind == "def" || kind == "class" {
		if kw+1 >= colon {
			return false
		}
		found := pyAsIdent(toks[kw+1])
		if found == nil {
			return false
		}
		stmt.Name = *found
		stmt.Decorators = slices.Clone(decorators)
		if kind == "def" && kw+2 < colon && pyIsOp(toks[kw+2], "(") {
			closeValue := rt.Or(pyClose(toks, kw+2), colon)
			if closeValue < colon {
				stmt.Expr = pySlice(toks, kw+3, closeValue)
			}
		}
	} else {
		from := kw + 1
		if kind == "for" {
			sep := pyFindTop(toks, from, colon, "in")
			if sep < colon {
				from = sep + 1
			}
		}
		stmt.Expr = pySlice(toks, from, colon)
	}
	return true
}

func pyBlock(toks []PyTok, start int, cases bool) ([]PyStmt, int, int) {
	var out []PyStmt
	var decorators []string
	pos := start
	last := 0
loop166:
	for pos < len(toks) {
		begin := pos
		subject := toks[pos].Kind
		switch subject {
		case PyTokKindDedent:
			pos++
			break loop166
		case PyTokKindNewline, PyTokKindIndent:
			pos++
			continue
		default:
		}
		end := pyLineEnd(toks, pos)
		pos = end
		last = toks[end-1].Line
		if pyIsOp(toks[begin], "@") {
			name := pyDecorator(toks, begin+1, end)
			if !(name == "") {
				decorators = append(decorators, name)
			}
			continue
		}
		found := pyHeader(toks, begin, end, cases)
		if found == nil {
			pySimple(pySlice(toks, begin, end), &out)
			decorators = []string{}
			continue
		}
		stmt := PyStmt{Kind: found.A, Line: toks[begin].Line}
		if !pyStatementHeader(toks, found.B, found.C, decorators, &stmt) {
			continue
		}
		decorators = []string{}
		if found.C+1 < end {
			pySimple(pySlice(toks, found.C+1, end), &stmt.Body)
		} else {
			pos = pySkipLines(toks, end)
			if pos < len(toks) && toks[pos].Kind == PyTokKindIndent {
				body, next, bodyEnd := pyBlock(toks, pos+1, found.A == "match")
				pos = next
				stmt.Body = body
				last = max(last, bodyEnd)
			}
		}
		stmt.End = last
		out = append(out, stmt)
	}
	return out, pos, last
}

func pyBranch(depth int, m *CqMeasure) {
	m.Cognitive += 1 + depth
	m.Cyclomatic++
	m.Nesting = max(m.Nesting, depth+1)
}

func pyIfChain(stmts []PyStmt, start, depth int, chained bool, m *CqMeasure, calls *rt.Set[string]) (int, int) {
	i := start
	paths := 0
	for {
		pyBranch(depth, m)
		if chained || i != start {
			m.Cognitive -= depth
		}
		extra := pyWalkExpr(stmts[i].Expr, depth, m, calls)
		body := pyWalkBlock(stmts[i].Body, depth+1, m, calls)
		paths = cqAdd(paths, cqAdd(extra, body))
		i++
		if i >= len(stmts) || stmts[i].Kind != "elif" {
			break
		}
	}
	if i == len(stmts) || stmts[i].Kind != "else" || len(stmts[i].Body) == 0 {
		return cqAdd(paths, 1), i
	}
	other := stmts[i].Body
	j := 1
	for j < len(other) && other[j].Kind == "elif" {
		j++
	}
	if j < len(other) && other[j].Kind == "else" {
		j++
	}
	if other[0].Kind == "if" && j == len(other) {
		nested, _ := pyIfChain(other, 0, depth, true, m, calls)
		return cqAdd(paths, nested), i + 1
	}
	m.Cognitive++
	alternate := pyWalkBlock(other, depth+1, m, calls)
	return cqAdd(paths, alternate), i + 1
}

func pyTryChain(stmts []PyStmt, start, depth int, m *CqMeasure, calls *rt.Set[string]) (int, int) {
	body := pyWalkBlock(stmts[start].Body, depth, m, calls)
	handlers := 0
	success := 1
	finalPaths := 1
	i := start + 1
loop246:
	for i < len(stmts) {
		subject := stmts[i].Kind
		switch subject {
		case "except":
			pyBranch(depth, m)
			count := pyWalkBlock(stmts[i].Body, depth+1, m, calls)
			handlers = cqAdd(handlers, count)
		case "else":
			success = pyWalkBlock(stmts[i].Body, depth, m, calls)
		case "finally":
			finalPaths = pyWalkBlock(stmts[i].Body, depth, m, calls)
		default:
			break loop246
		}
		i++
	}
	return cqMul(cqAdd(cqMul(body, success), handlers), finalPaths), i
}

func pyCases(stmt PyStmt, depth int, m *CqMeasure, calls *rt.Set[string]) int {
	m.Cognitive += 1 + depth
	m.Nesting = max(m.Nesting, depth+1)
	pyWalkExpr(stmt.Expr, depth, m, calls)
	paths := 0
	wildcard := false
	first := true
	for _, arm := range stmt.Body {
		if arm.Kind != "case" {
			continue
		}
		if !first {
			m.Cyclomatic++
		}
		first = false
		end := len(arm.Expr)
		guard := pyFindTop(arm.Expr, 0, end, "if")
		if guard+1 < end {
			m.Cyclomatic++
			extra := pyWalkExpr(pySlice(arm.Expr, guard+1, end), depth+1, m, calls)
			paths = cqAdd(paths, extra)
		} else if guard == 1 {
			if found := pyAsIdent(arm.Expr[0]); found != nil && *found != "True" && *found != "False" && *found != "None" {
				wildcard = true
			}
		}
		body := pyWalkBlock(arm.Body, depth+1, m, calls)
		paths = cqAdd(paths, body)
	}
	if wildcard {
		return paths
	}
	return cqAdd(paths, 1)
}

func pyWalkBlock(stmts []PyStmt, depth int, m *CqMeasure, calls *rt.Set[string]) int {
	paths := 1
	i := 0
	for i < len(stmts) {
		stmt := stmts[i]
		next := i + 1
		count := 1
		switch stmt.Kind {
		case "if":
			n, after := pyIfChain(stmts, i, depth, false, m, calls)
			count = n
			next = after
		case "for", "while":
			pyBranch(depth, m)
			extra := pyWalkExpr(stmt.Expr, depth, m, calls)
			body := pyWalkBlock(stmt.Body, depth+1, m, calls)
			count = cqAdd(cqAdd(body, 1), extra)
			if next < len(stmts) && stmts[next].Kind == "else" {
				if !(len(stmts[next].Body) == 0) {
					m.Cognitive++
					alternate := pyWalkBlock(stmts[next].Body, depth+1, m, calls)
					count = cqAdd(count, alternate)
				}
				next++
			}
		case "try":
			n, after := pyTryChain(stmts, i, depth, m, calls)
			count = n
			next = after
		case "match":
			count = pyCases(stmt, depth, m, calls)
		case "with":
			pyWalkExpr(stmt.Expr, depth, m, calls)
			count = pyWalkBlock(stmt.Body, depth, m, calls)
		case "return", "raise", "simple":
			if stmt.Kind != "simple" {
				m.Exits++
			}
			pyWalkExpr(stmt.Expr, depth, m, calls)
		default:
		}
		paths = cqMul(paths, count)
		i = next
	}
	return paths
}

func pyParams(tokens []PyTok, method bool) (int, []string) {
	var names []string
	count := 0
	first := true
	for _, chunk := range pySplit(tokens, ",") {
		if len(chunk) == 0 {
			continue
		}
		if pyIsOp(chunk[0], "*") || pyIsOp(chunk[0], "**") {
			first = false
			if len(chunk) > 1 {
				count++
			}
			continue
		}
		found := pyAsIdent(chunk[0])
		if found == nil {
			continue
		}
		receiver := *found == "self" || *found == "cls"
		if !receiver {
			names = append(names, *found)
		}
		if !method || !first || !receiver {
			count++
		}
		first = false
	}
	return count, names
}

func pyForward(expr []PyTok, names []string) bool {
	if len(names) == 0 || len(expr) < 3 || !pyIsOp(expr[len(expr)-1], ")") {
		return false
	}
	open := pyFindTop(expr, 0, len(expr), "(")
	if open >= len(expr) || open%2 == 0 || rt.Or(pyClose(expr, open), 0) != len(expr)-1 {
		return false
	}
	for i := range open {
		if !pyForwardArg(expr, open, i) {
			return false
		}
	}
	count := 0
	for _, arg := range pySplit(pySlice(expr, open+1, len(expr)-1), ",") {
		if len(arg) == 0 {
			continue
		}
		if len(arg) != 1 && !(len(arg) == 3 && pyIsOp(arg[1], "=") && pyAsIdent(arg[0]) != nil) {
			return false
		}
		found := pyAsIdent(arg[len(arg)-1])
		if found == nil {
			return false
		}
		value := *found
		if !slices.Contains(names, value) {
			return false
		}
		count++
	}
	return count == len(names)
}

func pyForwardArg(expr []PyTok, open, i int) bool {
	if i%2 == 0 {
		found := pyAsIdent(expr[i])
		if found == nil {
			return false
		}
		name := *found
		if cqPyNoncall(name) || i+1 == open && cqBuiltin(name) {
			return false
		}
	} else if !pyIsOp(expr[i], ".") {
		return false
	}
	return true
}

func pyWrapper(stmt PyStmt, names []string) bool {
	if strings.HasPrefix(stmt.Name, "__") && strings.HasSuffix(stmt.Name, "__") {
		return false
	}
	for _, dec := range stmt.Decorators {
		if dec == "property" || dec == "abstractmethod" || dec == "overload" {
			return false
		}
	}
	found := false
	for i := range len(stmt.Body) {
		child := stmt.Body[i]
		if child.Kind == "pass" || i == 0 && child.Kind == "doc" {
			continue
		}
		if found || child.Kind != "return" && child.Kind != "simple" {
			return false
		}
		if !pyForward(child.Expr, names) {
			return false
		}
		found = true
	}
	return found
}

func pyVisit(stmts []PyStmt, prefixValue string, method bool, rel string, lines []string, result *[]CqFunction) {
	for _, stmt := range stmts {
		if stmt.Kind != "class" && stmt.Kind != "def" {
			if !(len(stmt.Body) == 0) {
				pyVisit(stmt.Body, prefixValue, method, rel, lines, result)
			}
			continue
		}
		var name string
		if prefixValue == "" {
			name = stmt.Name
		} else {
			name = prefixValue + "." + stmt.Name
		}
		if stmt.Kind == "def" {
			params, names := pyParams(stmt.Expr, method)
			m := CqMeasure{Cyclomatic: 1, Npath: 1}
			var calls rt.Set[string]
			paths := pyWalkBlock(stmt.Body, 0, &m, &calls)
			m.Npath = paths
			m.FanOut = calls.Len()
			var last string
			if len(stmt.Body) == 0 {
				last = ""
			} else {
				last = stmt.Body[len(stmt.Body)-1].Kind
			}
			if last != "return" && last != "raise" {
				m.Exits++
			}
			m.TrivialWrapper = pyWrapper(stmt, names)
			sloc := cqLines(lines, stmt.Line, stmt.End, ".py")
			*result = append(*result, cqFunction(rel, name, stmt.Line, stmt.End, params, sloc, m))
		}
		pyVisit(stmt.Body, name, stmt.Kind == "class", rel, lines, result)
	}
}

func cqPython(rel, text string) []CqFunction {
	found := tokenizePython(text)
	if found == nil {
		return []CqFunction{}
	}
	toks := *found
	stmts, _, _ := pyBlock(toks, 0, false)
	var result []CqFunction
	pyVisit(stmts, "", false, rel, rt.Split(text, "\n"), &result)
	return result
}
