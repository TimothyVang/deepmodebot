package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type CqDecl struct {
	Name   string
	Line   int
	Params int
	Open   int
	Close  int
}

func cqAngles(tValue CqTokens, start, limit int) int {
	if start >= limit || tValue.Tokens[start] != "<" {
		return start
	}
	depth := 0
	for i := start; i < limit; i++ {
		subject := tValue.Tokens[i]
		switch subject {
		case "<":
			depth++
		case ">":
			depth--
			if depth == 0 {
				return i + 1
			}
		case "{", "}", ";":
			return start
		default:
		}
	}
	return start
}

func cqFindBodyBrace(tValue CqTokens, start, limit int) *int {
	i := start
	for i < limit {
		subject := tValue.Tokens[i]
		switch subject {
		case "{":
			if tValue.Closes.Has(i) {
				return new(i)
			}
			return nil
		case ";", "}":
			return nil
		case "(", "[":
			v, ok := tValue.Closes.Get(i)
			if !ok {
				v = i
			}
			i = v
		default:
		}
		i++
	}
	return nil
}

func cqFunctionKeyword(tValue CqTokens, i int) bool {
	return i < len(tValue.Tokens) && tValue.Tokens[i] == "function" && (i == 0 || tValue.Tokens[i-1] != "." && tValue.Tokens[i-1] != "?.")
}

func cqGeneratorStart(tValue CqTokens, i int) bool {
	return cqFunctionKeyword(tValue, i) && i+1 < len(tValue.Tokens) && tValue.Tokens[i+1] == "*"
}

func cqDecl(tValue CqTokens, i int, name string, params, open int) *CqDecl {
	closeValue, ok := tValue.Closes.Get(open)
	if !ok {
		return nil
	}
	return new(CqDecl{Name: name, Line: tValue.Lines[i], Params: params, Open: open, Close: closeValue})
}

func cqReceiverIdent(s string) bool {
	return cqIdent(s) && !strings.Contains(s, "$")
}

func cqMatchKeywordFunc(tValue CqTokens, i, limit int, ext string) *CqDecl {
	pos := i + 1
	if cqJs(ext) && cqGeneratorStart(tValue, i) {
		pos++
	}
	receiver := ""
	if tValue.Tokens[i] == "func" && pos < limit && tValue.Tokens[pos] == "(" {
		end, ok := tValue.Closes.Get(pos)
		if !ok {
			return nil
		}
		for j := pos + 1; j < end; j++ {
			if cqReceiverIdent(tValue.Tokens[j]) {
				receiver = tValue.Tokens[j]
			}
		}
		pos = end + 1
	}
	if pos >= limit || !cqIdent(tValue.Tokens[pos]) || cqControl(tValue.Tokens[pos]) {
		return nil
	}
	params := cqAngles(tValue, pos+1, limit)
	if params >= limit || tValue.Tokens[params] != "(" {
		return nil
	}
	end2, ok2 := tValue.Closes.Get(params)
	if !ok2 {
		return nil
	}
	found := cqFindBodyBrace(tValue, end2+1, limit)
	if found == nil {
		return nil
	}
	open := *found
	var name string
	if receiver == "" {
		name = tValue.Tokens[pos]
	} else {
		name = receiver + "." + tValue.Tokens[pos]
	}
	return cqDecl(tValue, i, name, params, open)
}

func cqGeneratorEnd(tValue CqTokens, i, limit int) *int {
	if !cqGeneratorStart(tValue, i) {
		return nil
	}
	found := cqMatchKeywordFunc(tValue, i, limit, ".js")
	if found == nil {
		return nil
	}
	return new(found.Close)
}

func cqArrowMarker(tValue CqTokens, start, limit int, marker string) *int {
	i := start
	for i < limit {
		if tValue.Tokens[i] == marker {
			return new(i)
		}
		if tValue.Tokens[i] == ";" || tValue.Tokens[i] == "{" || tValue.Tokens[i] == "}" {
			break
		}
		v, ok := tValue.Closes.Get(i)
		if !ok {
			v = i
		}
		i = v + 1
	}
	return nil
}

func cqArrow(tValue CqTokens, i, limit int) *CqDecl {
	if i+3 >= limit || !cqIdent(tValue.Tokens[i+1]) || cqControl(tValue.Tokens[i+1]) {
		return nil
	}
	found := cqArrowMarker(tValue, i+2, limit, "=")
	if found == nil {
		return nil
	}
	eq := *found
	pos := eq + 1
	if pos < limit && tValue.Tokens[pos] == "async" {
		pos++
	}
	params := cqAngles(tValue, pos, limit)
	if params >= limit || tValue.Tokens[params] != "(" {
		return nil
	}
	end, ok := tValue.Closes.Get(params)
	if !ok {
		return nil
	}
	found2 := cqArrowMarker(tValue, end+1, limit, "=>")
	if found2 == nil {
		return nil
	}
	arrow := *found2
	if arrow+1 >= limit || tValue.Tokens[arrow+1] != "{" {
		return nil
	}
	return cqDecl(tValue, i, tValue.Tokens[i+1], params, arrow+1)
}

func cqMethod(tValue CqTokens, i, limit int, ext string) *CqDecl {
	if !cqIdent(tValue.Tokens[i]) || cqControl(tValue.Tokens[i]) || cqModifier(tValue.Tokens[i]) {
		return nil
	}
	if i > 0 {
		subject := tValue.Tokens[i-1]
		switch subject {
		case ".", "::", "->", "return", "throw", "new", "=", ":", ",", "(":
			return nil
		case "else", "=>", "*":
			if cqJs(ext) {
				return nil
			}
		default:
		}
	}
	params := cqAngles(tValue, i+1, limit)
	if params >= limit || tValue.Tokens[params] != "(" {
		return nil
	}
	end, ok := tValue.Closes.Get(params)
	if !ok {
		return nil
	}
	after := end + 1
	if after >= limit {
		return nil
	}
	var open int
	subject2 := tValue.Tokens[after]
	switch subject2 {
	case "{":
		open = after
	case ":", "->", "throws", "where", "const", "noexcept", "override":
		found := cqFindBodyBrace(tValue, after, limit)
		if found == nil {
			return nil
		}
		open = *found
	default:
		return nil
	}
	return cqDecl(tValue, i, tValue.Tokens[i], params, open)
}

func cqParamName(tValue CqTokens, start, end int) *string {
	if start == end || start+1 == end && tValue.Tokens[start] == "void" {
		return nil
	}
	depth := 0
	candidate := end
loop130:
	for i := start; i < end; i++ {
		subject := tValue.Tokens[i]
		switch subject {
		case "(", "[", "{", "<":
			depth++
		case ")", "]", "}", ">":
			if depth > 0 {
				depth--
			}
		case ":", "=":
			if depth == 0 {
				break loop130
			}
		case "self", "this", "mut", "ref", "in", "out":
		default:
			if depth == 0 && cqIdent(tValue.Tokens[i]) && !cqModifier(tValue.Tokens[i]) {
				candidate = i
			}
		}
	}
	if candidate == end {
		return nil
	}
	return new(tValue.Tokens[candidate])
}

func cqSelfParam(tValue CqTokens, start, end int) bool {
	return tValue.Tokens[start] == "self" || start+1 < end && tValue.Tokens[start] == "&" && tValue.Tokens[start+1] == "self" || start+2 < end && tValue.Tokens[start] == "&" && tValue.Tokens[start+1] == "mut" && tValue.Tokens[start+2] == "self"
}

func cqParams(tValue CqTokens, open int) (int, []string) {
	end, ok := tValue.Closes.Get(open)
	if !ok {
		end = open
	}
	start := open + 1
	if end <= start {
		return 0, []string{}
	}
	if start+1 == end && tValue.Tokens[start] == "void" || start+2 == end && tValue.Tokens[start] == "mut" && tValue.Tokens[start+1] == "self" {
		return 0, []string{}
	}
	firstSelf := cqSelfParam(tValue, start, end)
	var count int
	if firstSelf {
		count = 0
	} else {
		count = 1
	}
	var names []string
	depth := 0
	chunk := start
	for i := start; i < end; i++ {
		subject := tValue.Tokens[i]
		switch subject {
		case "(", "[", "{", "<":
			depth++
		case ")", "]", "}", ">":
			if depth > 0 {
				depth--
			}
		case ",":
			if depth != 0 {
				continue
			}
			if i+1 < end {
				count++
			}
			if found := cqParamName(tValue, chunk, i); found != nil {
				names = append(names, *found)
			}
			chunk = i + 1
		default:
		}
	}
	if found := cqParamName(tValue, chunk, end); found != nil {
		names = append(names, *found)
	}
	return count, names
}

type CqScope struct {
	Name string
	End  int
}

func cqTypeScope(tValue CqTokens, i int, parent CqScope) *rt.Tuple2[int, CqScope] {
	pos := i + 1
	name := ""
	for pos < parent.End && tValue.Tokens[pos] != "{" && tValue.Tokens[pos] != ";" {
		if tValue.Tokens[pos] == "<" {
			next := cqAngles(tValue, pos, parent.End)
			if next > pos {
				pos = next
			} else {
				pos = pos + 1
			}
			continue
		}
		if tValue.Tokens[pos] == "for" && tValue.Tokens[i] == "impl" {
			pos++
			if pos < parent.End && cqReceiverIdent(tValue.Tokens[pos]) {
				name = tValue.Tokens[pos]
			}
			pos++
			continue
		}
		if name == "" && cqIdent(tValue.Tokens[pos]) && tValue.Tokens[pos] != "implements" && tValue.Tokens[pos] != "extends" {
			name = tValue.Tokens[pos]
		}
		pos++
	}
	if pos >= parent.End || tValue.Tokens[pos] != "{" {
		return nil
	}
	end, ok := tValue.Closes.Get(pos)
	if !ok {
		return nil
	}
	if name == "" {
		name = parent.Name
	} else if !(parent.Name == "") {
		name = parent.Name + "." + name
	}
	return new(rt.Tuple2[int, CqScope]{A: pos, B: CqScope{Name: name, End: end}})
}

func cqMatchDecl(tValue CqTokens, i, limit int, ext string) *CqDecl {
	token := tValue.Tokens[i]
	if cqIntro(token) {
		if token == "function" && cqJs(ext) && !cqFunctionKeyword(tValue, i) {
			return nil
		}
		return cqMatchKeywordFunc(tValue, i, limit, ext)
	}
	if cqJs(ext) && (token == "let" || token == "var" || token == "const") {
		return cqArrow(tValue, i, limit)
	}
	switch ext {
	case ".rs", ".go", ".baml", ".zig":
		return nil
	default:
		return cqMethod(tValue, i, limit, ext)
	}
}

// A stack keeps nested type declarations in source order without recursing
// into function bodies or using the native call stack for generated code.
func cqDeclarations(tValue CqTokens, ext string) []CqDecl {
	var found []CqDecl
	scopes := []CqScope{CqScope{Name: "", End: len(tValue.Tokens)}}
	i := 0
	for i < len(tValue.Tokens) {
		top := len(scopes) - 1
		limit := scopes[top].End
		if i >= limit {
			if _, ok := rt.Pop(&scopes); !ok {
				break
			}
			i++
			continue
		}
		subject := tValue.Tokens[i]
		switch subject {
		case "class", "struct", "impl", "interface", "trait", "namespace":
			if found2 := cqTypeScope(tValue, i, scopes[top]); found2 != nil {
				scopes = append(scopes, found2.B)
				i = found2.A + 1
				continue
			}
		default:
		}
		found2 := cqMatchDecl(tValue, i, limit, ext)
		if found2 == nil {
			i++
			continue
		}
		if !(scopes[top].Name == "") && !strings.Contains(found2.Name, ".") {
			found2.Name = scopes[top].Name + "." + found2.Name
		}
		i = found2.Close + 1
		found = append(found, *found2)
	}
	return found
}

func cqNestedGenerators(tValue CqTokens, parent CqDecl, out *[]CqDecl) {
	stack := []CqScope{CqScope{Name: parent.Name, End: parent.Close}}
	end := parent.Close
	for i := parent.Params + 1; i < end; i++ {
		if !cqFunctionKeyword(tValue, i) {
			continue
		}
		for !(len(stack) == 0) && i >= stack[len(stack)-1].End {
			if _, ok := rt.Pop(&stack); !ok {
				break
			}
		}
		if len(stack) == 0 {
			break
		}
		top := len(stack) - 1
		found := cqMatchKeywordFunc(tValue, i, stack[top].End, ".js")
		if found == nil {
			continue
		}
		found.Name = stack[top].Name + "." + found.Name
		stack = append(stack, CqScope{Name: found.Name, End: found.Close})
		if cqGeneratorStart(tValue, i) {
			*out = append(*out, *found)
		}
	}
}

// A From implementation can legitimately forward to a tuple constructor.
func cqFromImpls(tValue CqTokens, ext string) []rt.Tuple2[int, int] {
	var bodies []rt.Tuple2[int, int]
	if ext != ".rs" {
		return bodies
	}
	limit := len(tValue.Tokens)
	for i := range limit {
		if tValue.Tokens[i] != "impl" {
			continue
		}
		from := cqAngles(tValue, i+1, limit)
		if from >= limit || tValue.Tokens[from] != "From" {
			continue
		}
		target := cqAngles(tValue, from+1, limit)
		if target >= limit || tValue.Tokens[target] != "for" {
			continue
		}
		found := cqFindBodyBrace(tValue, target, limit)
		if found == nil {
			continue
		}
		open := *found
		v, ok := tValue.Closes.Get(open)
		if !ok {
			continue
		}
		bodies = append(bodies, rt.Tuple2[int, int]{A: open, B: v})
	}
	return bodies
}

func cqBrace(rel string, text, ext string) []CqFunction {
	tValue := cqTokens(text, ext)
	if len(tValue.Tokens) == 0 {
		return []CqFunction{}
	}
	lines := rt.Split(text, "\n")
	bodies := cqFromImpls(tValue, ext)
	var functions []CqDecl
	if ext == ".blood" {
		functions = cqBloodDecls(tValue)
	} else {
		functions = cqDeclarations(tValue, ext)
	}
	if cqJs(ext) {
		var generators []CqDecl
		for _, decl := range functions {
			cqNestedGenerators(tValue, decl, &generators)
		}
		for _, child := range generators {
			functions = append(functions, child)
		}
	}
	var results []CqFunction
	for _, decl := range functions {
		end := tValue.Lines[decl.Close]
		count, names := cqParams(tValue, decl.Params)
		measured := cqMeasure(tValue, ext, decl.Open, decl.Close, names)
		if measured.TrivialWrapper {
			for _, pair := range bodies {
				if pair.A < decl.Open && decl.Open < pair.B {
					measured.TrivialWrapper = false
					break
				}
			}
		}
		sloc := cqLines(lines, decl.Line, end, ext)
		results = append(results, cqFunction(rel, decl.Name, decl.Line, end, count, sloc, measured))
	}
	return results
}
