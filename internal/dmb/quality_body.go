package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type CqBody struct {
	Metric  CqMeasure
	Callees rt.Set[string]
	Rust    bool
	Js      bool
	Blood   bool
	Go      bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CqBody) SetDefaults() {
	v.Metric = CqMeasure{Cyclomatic: 1, Npath: 1}
}

func cqBodySkip(tValue CqTokens, i int) int {
	subject := tValue.Tokens[i]
	switch subject {
	case "{", "(", "[":
		v, ok := tValue.Closes.Get(i)
		if !ok {
			v = i
		}
		return v + 1
	default:
		return i + 1
	}
}

func cqBodyTerminal(tValue CqTokens, lo, hi int, blood bool) bool {
	last := lo
	i := lo
	for i < hi {
		if blood && (tValue.Tokens[i] == "fail" || tValue.Tokens[i] == "return") {
			return true
		}
		if tValue.Tokens[i] == ";" && i+1 < hi {
			last = i + 1
		}
		i = cqBodySkip(tValue, i)
	}
	return last < hi && (tValue.Tokens[last] == "return" || tValue.Tokens[last] == "throw")
}

func cqForwarder(tValue CqTokens, lo, hi int, params []string) bool {
	if len(params) == 0 {
		return false
	}
	var tok []string
	for i := lo; i < hi; i++ {
		if tValue.Tokens[i] != ";" {
			tok = append(tok, tValue.Tokens[i])
		}
	}
	if len(tok) < 3 || tok[len(tok)-1] != ")" {
		return false
	}
	var first int
	if tok[0] == "return" {
		first = 1
	} else {
		first = 0
	}
	i := first
	for i < len(tok) && tok[i] != "(" {
		if tok[i] != "." && tok[i] != "::" && !cqIdent(tok[i]) {
			return false
		}
		i++
	}
	if i == first || i+2 >= len(tok) || cqBuiltin(tok[first]) || cqBuiltin(tok[i-1]) {
		return false
	}
	count := 0
	end := len(tok) - 1
	for j := i + 1; j < end; j++ {
		if tok[j] == "," {
			continue
		}
		if !cqIdent(tok[j]) || !slices.Contains(params, tok[j]) {
			return false
		}
		count++
	}
	return count == len(params)
}

func cqDepth(body *CqBody, depth int) {
	if depth > body.Metric.Nesting {
		body.Metric.Nesting = depth
	}
}

func cqBodyCall(tValue CqTokens, body *CqBody, i, lo int) {
	if i <= lo {
		return
	}
	prev := tValue.Tokens[i-1]
	if !cqControl(prev) && cqIdent(prev) {
		body.Callees.Insert(prev)
	}
}

// Both conditions and statements charge one cognitive point for a run of
// identical logical operators, but every operator adds a decision.
func cqLogic(body *CqBody, tok string, last byte) byte {
	var op byte
	if tok == "&&" {
		op = 1
	} else {
		op = 2
	}
	body.Metric.Cyclomatic++
	if op != last {
		body.Metric.Cognitive++
	}
	return op
}

func cqQuestion(tValue CqTokens, body *CqBody, i, hi int) {
	if body.Rust || i+1 < hi && tValue.Tokens[i+1] != "." {
		body.Metric.Cyclomatic++
		if !body.Rust {
			body.Metric.Cognitive++
		}
	}
}

func cqCondition(tValue CqTokens, body *CqBody, lo, hi int) int {
	extra := 0
	var last byte
	for i := lo; i < hi; i++ {
		tok := tValue.Tokens[i]
		switch tok {
		case "&&", "||":
			last = cqLogic(body, tok, last)
			extra++
		case "??", "?.":
			body.Metric.Cyclomatic++
		case "?":
			cqQuestion(tValue, body, i, hi)
		case "(":
			cqBodyCall(tValue, body, i, lo)
		case "{", "}":
			last = 0
		default:
		}
	}
	return extra
}

func cqStep(tValue CqTokens, body *CqBody, i int, lo, depth int, last byte) byte {
	tok := tValue.Tokens[i]
	switch tok {
	case "return", "throw":
		body.Metric.Exits++
		return 0
	case "&&", "||":
		return cqLogic(body, tok, last)
	case "??", "?.":
		body.Metric.Cyclomatic++
	case "?":
		body.Metric.Cyclomatic++
		if !body.Rust {
			body.Metric.Cognitive += 1 + depth
			cqDepth(body, depth+1)
			return 0
		}
	case "(":
		cqBodyCall(tValue, body, i, lo)
	case ";", ",":
		return 0
	default:
	}
	return last
}

func cqStmtEnd(tValue CqTokens, start, hi int) int {
	i := start
	for i < hi {
		if tValue.Tokens[i] == ";" {
			return i + 1
		}
		if tValue.Tokens[i] == "{" && tValue.Closes.Has(i) {
			return cqBodySkip(tValue, i)
		}
		i = cqBodySkip(tValue, i)
	}
	return hi
}

func cqBranch(tValue CqTokens, body *CqBody, start int, hi, depth int) (int, int) {
	if start < hi && tValue.Tokens[start] == "{" {
		if found := tValue.Closes.Lookup(start); found != nil {
			return cqWalk(tValue, body, start+1, *found, depth), *found + 1
		}
	}
	end := cqStmtEnd(tValue, start, hi)
	return cqWalk(tValue, body, start, end, depth), end
}

func cqParenTest(tValue CqTokens, body *CqBody, start, hi int) (int, int) {
	if start < hi && tValue.Tokens[start] == "(" {
		if found := tValue.Closes.Lookup(start); found != nil {
			return cqCondition(tValue, body, start+1, *found), *found + 1
		}
	}
	return 0, start
}

// An else-if remains at its parent's depth and contributes just one cognitive
// point. Accumulate each alternative without recursing down long chains.
func cqDoPaths(tValue CqTokens, body *CqBody, cursor int, hi, depth int) (int, int) {
	paths, after := cqBranch(tValue, body, cursor, hi, depth+1)
	end := after
	extra := 0
	if after < hi && tValue.Tokens[after] == "while" {
		decisions, next := cqParenTest(tValue, body, after+1, hi)
		extra = decisions
		end = next
		if end < hi && tValue.Tokens[end] == ";" {
			end++
		}
	}
	return cqAdd(cqAdd(paths, 1), extra), end
}

// Go spells error propagation as `if err != nil { return err }`, the
// counterpart of Rust's `?` and Blood's `try`. It costs no cognitive points
// when that is the whole test, the body ends by leaving, and no else follows.
func cqGoErrorExit(tValue CqTokens, start, hi int) bool {
	open := cqGoHeaderEnd(tValue, start+1, hi)
	closeValue, ok := tValue.Closes.Get(open)
	if !ok || open < start+4 || closeValue+1 < hi && tValue.Tokens[closeValue+1] == "else" {
		return false
	}
	test := tValue.Tokens[open-4 : open]
	if test[0] != "if" && test[0] != ";" || test[2] != "!=" || test[3] != "nil" {
		return false
	}
	return (test[1] == "err" || strings.HasSuffix(test[1], "Err")) && cqGoLeaves(tValue, open+1, closeValue)
}

func cqGoHeaderEnd(tValue CqTokens, start, hi int) int {
	for i := start; i < hi; i++ {
		switch tValue.Tokens[i] {
		case "{":
			return i
		case "(", "[":
			if closeValue, ok := tValue.Closes.Get(i); ok {
				i = closeValue
			}
		}
	}
	return hi
}

// A leaving statement directly inside a Go block is that block's last one:
// go vet rejects anything written after it.
func cqGoLeaves(tValue CqTokens, lo, hi int) bool {
	for i := lo; i < hi; i++ {
		switch tValue.Tokens[i] {
		case "return", "continue", "break", "panic":
			return true
		}
		if closeValue, ok := tValue.Closes.Get(i); ok {
			i = closeValue
		}
	}
	return false
}

func cqControlPaths(tValue CqTokens, body *CqBody, start int, hi, depth int) (int, int) {
	i := start
	total := 0
	for {
		var v int
		if i != start {
			v = 1
		} else if !body.Go || !cqGoErrorExit(tValue, start, hi) {
			v = 1 + depth
		}
		body.Metric.Cognitive += v
		body.Metric.Cyclomatic++
		cqDepth(body, depth+1)
		cursor := i + 1
		if tValue.Tokens[i] == "do" {
			return cqDoPaths(tValue, body, cursor, hi, depth)
		}
		if cursor < hi && tValue.Tokens[cursor] == "(" {
			extra, next := cqParenTest(tValue, body, cursor, hi)
			total = cqAdd(total, extra)
			cursor = next
		} else if found := cqFindBodyBrace(tValue, cursor, hi); found != nil {
			total = cqAdd(total, cqCondition(tValue, body, cursor, *found))
			cursor = *found
		}
		paths, next := cqBranch(tValue, body, cursor, hi, depth+1)
		total = cqAdd(total, paths)
		if tValue.Tokens[i] != "if" || next >= hi || tValue.Tokens[next] != "else" {
			return cqAdd(total, 1), next
		}
		if next+1 < hi && tValue.Tokens[next+1] == "if" {
			i = next + 1
			continue
		}
		body.Metric.Cognitive++
		alternative, end := cqBranch(tValue, body, next+1, hi, depth+1)
		return cqAdd(total, alternative), end
	}
}

func cqMatchRhs(tValue CqTokens, body *CqBody, start int, hi, depth int) (int, int) {
	cursor := start
	paths := 1
	if start < hi && tValue.Tokens[start] == "{" && tValue.Closes.Has(start) {
		sub, end := cqBranch(tValue, body, start, hi, depth)
		cursor = end
		paths = sub
	} else {
		for cursor < hi && tValue.Tokens[cursor] != "," {
			cursor = cqBodySkip(tValue, cursor)
		}
		paths = cqWalk(tValue, body, start, cursor, depth)
	}
	if cursor < hi && tValue.Tokens[cursor] == "," {
		cursor++
	}
	return paths, cursor
}

func cqCasePaths(tValue CqTokens, body *CqBody, j *int, end, depth int) int {
	for *j < end && tValue.Tokens[*j] != ":" {
		*j++
	}
	if *j < end {
		*j++
	}
	start := *j
	for *j < end && tValue.Tokens[*j] != "case" && tValue.Tokens[*j] != "default" {
		*j = cqBodySkip(tValue, *j)
	}
	return cqWalk(tValue, body, start, *j, depth+1)
}

func cqSwitchPaths(tValue CqTokens, body *CqBody, i int, hi, depth int) (int, int) {
	isMatch := tValue.Tokens[i] == "match"
	body.Metric.Cognitive += 1 + depth
	cqDepth(body, depth+1)
	_, cursor := cqParenTest(tValue, body, i+1, hi)
	found := cqFindBodyBrace(tValue, cursor, hi)
	if found == nil {
		return 1, cursor
	}
	open := *found
	end, ok := tValue.Closes.Get(open)
	if !ok {
		return 1, cursor
	}
	count := 0
	total := 0
	j := open + 1
	for j < end {
		tok := tValue.Tokens[j]
		if isMatch && tok == "=>" {
			count++
			paths, next := cqMatchRhs(tValue, body, j+1, end, depth+1)
			total = cqAdd(total, paths)
			j = next
		} else if !isMatch && (tok == "case" || tok == "default") {
			if tok == "case" {
				count++
			}
			total = cqAdd(total, cqCasePaths(tValue, body, &j, end, depth))
		} else {
			j = cqBodySkip(tValue, j)
		}
	}
	if isMatch && count > 0 {
		count--
	}
	body.Metric.Cyclomatic += count
	var v int
	if total > 0 {
		v = total
	} else {
		v = 1
	}
	return v, end + 1
}

func cqTryPaths(tValue CqTokens, body *CqBody, i int, hi, depth int) (int, int) {
	paths, cursor := cqBranch(tValue, body, i+1, hi, depth)
	for cursor < hi && tValue.Tokens[cursor] == "catch" {
		body.Metric.Cognitive += 1 + depth
		body.Metric.Cyclomatic++
		cqDepth(body, depth+1)
		cursor++
		if cursor < hi && tValue.Tokens[cursor] == "(" {
			cursor = cqBodySkip(tValue, cursor)
		}
		caught, next := cqBranch(tValue, body, cursor, hi, depth+1)
		paths = cqAdd(paths, caught)
		cursor = next
	}
	if cursor < hi && tValue.Tokens[cursor] == "finally" {
		finalPaths, next := cqBranch(tValue, body, cursor+1, hi, depth)
		return cqMul(paths, finalPaths), next
	}
	return paths, cursor
}

func cqNestedFunction(tValue CqTokens, body *CqBody, i int, hi, depth int) *int {
	if body.Js {
		if found := cqGeneratorEnd(tValue, i, hi); found != nil {
			return new(*found + 1)
		}
	}
	tok := tValue.Tokens[i]
	if tok == "=>" && i+1 < hi && tValue.Tokens[i+1] == "{" {
		if found := tValue.Closes.Lookup(i + 1); found != nil {
			cqDepth(body, depth+1)
			cqWalk(tValue, body, i+2, *found, depth+1)
			return new(*found + 1)
		}
	}
	return nil
}

func cqWalk(tValue CqTokens, body *CqBody, lo int, hi, depth int) int {
	paths := 1
	i := lo
	var last byte
	for i < hi {
		if found := cqNestedFunction(tValue, body, i, hi, depth); found != nil {
			i = *found
			last = 0
			continue
		}
		tok := tValue.Tokens[i]
		if tok == "{" {
			if found2 := tValue.Closes.Lookup(i); found2 != nil {
				paths = cqMul(paths, cqWalk(tValue, body, i+1, *found2, depth))
				i = *found2 + 1
				continue
			}
		}
		if body.Blood && (tok == "try" || tok == "fail") {
			if tok == "fail" {
				body.Metric.Exits++
			}
			i++
			continue
		}
		var branch int
		var next int
		switch tok {
		case "if", "for", "while", "loop", "do":
			branch, next = cqControlPaths(tValue, body, i, hi, depth)
		case "switch", "match":
			branch, next = cqSwitchPaths(tValue, body, i, hi, depth)
		case "try":
			branch, next = cqTryPaths(tValue, body, i, hi, depth)
		default:
			last = cqStep(tValue, body, i, lo, depth, last)
			i++
			continue
		}
		paths = cqMul(paths, branch)
		i = next
		last = 0
	}
	return paths
}

func cqMeasure(tValue CqTokens, ext string, open, closeValue int, params []string) CqMeasure {
	body := CqBody{
		Rust:   ext == ".rs" || ext == ".blood",
		Js:     cqJs(ext),
		Blood:  ext == ".blood",
		Go:     ext == ".go",
		Metric: CqMeasure{Cyclomatic: 1, Npath: 1},
	}
	lo := open + 1
	paths := cqWalk(tValue, &body, lo, closeValue, 0)
	body.Metric.Npath = paths
	body.Metric.FanOut = body.Callees.Len()
	if !cqBodyTerminal(tValue, lo, closeValue, body.Blood) {
		body.Metric.Exits++
	}
	if body.Metric.Cognitive == 0 && body.Metric.Cyclomatic == 1 && body.Metric.Nesting == 0 {
		body.Metric.TrivialWrapper = cqForwarder(tValue, lo, closeValue, params)
	}
	return body.Metric
}

func cqBodyFixture(text, ext string, params []string) CqMeasure {
	tValue := cqTokens(text, ext)
	return cqMeasure(tValue, ext, 0, len(tValue.Tokens)-1, params)
}
