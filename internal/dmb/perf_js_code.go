package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// A token interval is half-open. Matched delimiters let us skip nested
// arguments without treating inner commas and arrows as outer separators.
func jsAt(tValue []SlopToken, i int) string {
	if i < len(tValue) {
		return tValue[i].Value
	}
	return ""
}

func jsAfter(tValue []SlopToken, i int) int {
	if i >= len(tValue) {
		return len(tValue)
	}
	return max(rt.Or(tValue[i].Pair, i), i) + 1
}

func jsAngular(tValue []SlopToken, start, end int) int {
	if jsAt(tValue, start) != "<" {
		return start
	}
	level := 0
	i := start
	for i < end {
		if tValue[i].Value == "<" {
			level++
		}
		if tValue[i].Value == ">" {
			level--
			if level == 0 {
				return i + 1
			}
		}
		if tValue[i].Value == ";" {
			break
		}
		i = jsAfter(tValue, i)
	}
	return start
}

func jsStrip(tValue []SlopToken, start, end int) SlopRange {
	a := start
	b := end
	for a < b {
		first := tValue[a].Value
		if (first == "(" || first == "{") && rt.Equal(tValue[a].Pair, new(b-1)) {
			a++
			b--
			continue
		}
		if first == "return" {
			a++
			continue
		}
		if tValue[b-1].Value == ";" || tValue[b-1].Value == "!" {
			b--
			continue
		}
		angle := jsAngular(tValue, a, b)
		if angle > a {
			a = angle
			continue
		}
		cut := nextTopLevel(tValue, a, b, []string{"as", "satisfies", "=>"})
		if cut < b && tValue[cut].Value != "=>" {
			b = cut
			continue
		}
		break
	}
	return SlopRange{Start: a, End: b}
}

func jsSingle(tValue []SlopToken, start, end int) string {
	span := jsStrip(tValue, start, end)
	if span.End == span.Start+1 {
		return tValue[span.Start].Value
	}
	return ""
}

type JsInvocation struct {
	Name  string
	Start int
	End   int
}

func jsInvocation(tValue []SlopToken, start, end int) *JsInvocation {
	s := jsStrip(tValue, start, end)
	if s.End <= s.Start+2 || tValue[s.End-1].Value != ")" {
		return nil
	}
	found := tValue[s.End-1].Pair
	if found == nil {
		return nil
	}
	if *found <= s.Start {
		return nil
	}
	nameEnd := jsAfter(tValue, s.Start)
	if jsAngular(tValue, nameEnd, *found) != *found {
		return nil
	}
	name := jsSingle(tValue, s.Start, nameEnd)
	if name == "" {
		return nil
	}
	return new(JsInvocation{Name: name, Start: *found + 1, End: s.End - 1})
}

type JsCallback struct {
	Name      string
	Params    []string
	RestFirst bool
	Body      SlopRange
}

func jsBindings(tValue []SlopToken, start, end int, cb *JsCallback) bool {
	i := start
	for i < end {
		stop := nextTopLevel(tValue, i, end, []string{","})
		if tokenSequence(tValue, i, []string{".", ".", "."}) {
			if len(cb.Params) == 0 {
				cb.RestFirst = true
			}
			i += 3
		}
		if i >= stop || tValue[i].Value == "{" || tValue[i].Value == "[" || nextTopLevel(tValue, i, stop, []string{"="}) != stop {
			return false
		}
		cb.Params = append(cb.Params, tValue[i].Value)
		i = stop + 1
	}
	return true
}

func jsCallback(tValue []SlopToken, start, end int) *JsCallback {
	span := jsStrip(tValue, start, end)
	i := span.Start
	if i >= span.End {
		return nil
	}
	cb := JsCallback{Body: span}
	if jsAt(tValue, i) == "async" {
		i++
	}
	function := jsAt(tValue, i) == "function"
	if function {
		i++
		if jsAt(tValue, i) != "(" {
			cb.Name = jsAt(tValue, i)
			i++
		}
	}
	if i >= span.End {
		return nil
	}
	if tValue[i].Value == "(" {
		found := tValue[i].Pair
		if found == nil {
			return nil
		}
		if *found >= span.End || !jsBindings(tValue, i+1, *found, &cb) {
			return nil
		}
		i = *found + 1
	} else {
		if function {
			return nil
		}
		cb.Params = append(cb.Params, tValue[i].Value)
		i++
	}
	if !function {
		if jsAt(tValue, i) == ":" {
			i = nextTopLevel(tValue, i, span.End, []string{"=>"})
		}
		if jsAt(tValue, i) != "=>" {
			return nil
		}
		i++
	}
	if i >= span.End {
		return nil
	}
	cb.Body.Start = i
	return new(cb)
}

func jsCallPrefix(prev string) bool {
	return prev == ")" || prev == "]" || prev != "return" && prev != "function" && !(prev == "") && (tokenIdent(prev[0]) || prev[0] == 36 || prev[0] >= 128)
}

func jsArgEffect(tValue []SlopToken, i, start int) bool {
	v := tValue[i].Value
	switch v {
	case "delete", "new", "await", "throw", "yield", "var", "let", "const":
		return true
	default:
	}
	if v == "=" && jsAt(tValue, i+1) != "=" && (i == start || tValue[i-1].Value != "=") {
		return true
	}
	if (v == "+" || v == "-") && jsAt(tValue, i+1) == v {
		return true
	}
	if v == "." && tokenSequence(tValue, i, []string{".", ".", "."}) {
		return true
	}
	if v == "[" && (i == start || tValue[i-1].Value == ",") {
		return true
	}
	if v == "{" && (i == start || tValue[i-1].Value != "=>" && tValue[i-1].Value != ")") {
		return true
	}
	return false
}

func jsPureArgs(tValue []SlopToken, start, end int) bool {
	i := start
	for i < end {
		v := tValue[i].Value
		if v == "(" {
			found := tValue[i].Pair
			if found == nil {
				return false
			}
			next := jsAt(tValue, *found+1)
			if next == "=>" || next == ":" {
				cb := JsCallback{Body: SlopRange{Start: start, End: end}}
				if !jsBindings(tValue, i+1, *found, &cb) {
					return false
				}
				i = *found + 1
				continue
			}
			if i > start && jsCallPrefix(tValue[i-1].Value) {
				return false
			}
		}
		if jsArgEffect(tValue, i, start) {
			return false
		}
		i++
	}
	return true
}

func jsTimerPromise(tValue []SlopToken, call JsInvocation) bool {
	if call.Name != "Promise" || nextTopLevel(tValue, call.Start, call.End, []string{","}) < call.End {
		return false
	}
	found := jsCallback(tValue, call.Start, call.End)
	if found == nil {
		return false
	}
	if found.RestFirst || len(found.Params) == 0 {
		return false
	}
	resolve := found.Params[0]
	end := len(found.Params)
	for i := 1; i < end; i++ {
		if found.Params[i] == resolve {
			return false
		}
	}
	found2 := jsInvocation(tValue, found.Body.Start, found.Body.End)
	if found2 == nil {
		return false
	}
	frame := found2.Name == "requestAnimationFrame"
	if !frame && found2.Name != "setTimeout" || found.Name == found2.Name || slices.Contains(found.Params, found2.Name) {
		return false
	}
	comma := nextTopLevel(tValue, found2.Start, found2.End, []string{","})
	if comma < found2.End && (frame || nextTopLevel(tValue, comma+1, found2.End, []string{","}) != found2.End || !jsPureArgs(tValue, comma+1, found2.End)) {
		return false
	}
	if jsSingle(tValue, found2.Start, comma) == resolve {
		return !frame
	}
	found3 := jsCallback(tValue, found2.Start, comma)
	if found3 == nil {
		return false
	}
	if found3.Name == resolve || slices.Contains(found3.Params, resolve) {
		return false
	}
	found4 := jsInvocation(tValue, found3.Body.Start, found3.Body.End)
	if found4 == nil {
		return false
	}
	return found4.Name == resolve && found4.Start == found4.End
}

func jsTimer(tValue []SlopToken, start int) bool {
	if start >= len(tValue) {
		return false
	}
	var operand int
	if tValue[start].Value == "new" {
		operand = start + 1
	} else {
		operand = start
	}
	bare := jsAfter(tValue, operand)
	args := jsAngular(tValue, bare, len(tValue))
	var end int
	if jsAt(tValue, args) == "(" {
		end = jsAfter(tValue, args)
	} else {
		end = args
	}
	next := jsAt(tValue, end)
	if next == "(" || next == "." || next == "[" || next == "?" {
		return false
	}
	span := jsStrip(tValue, start, end)
	if span.Start >= span.End {
		return false
	}
	if tValue[span.Start].Value == "null" && span.End == span.Start+1 {
		return true
	}
	if tValue[span.Start].Value == "new" {
		found := jsInvocation(tValue, span.Start+1, span.End)
		if found == nil {
			return false
		}
		return jsTimerPromise(tValue, *found)
	}
	found2 := jsInvocation(tValue, span.Start, span.End)
	if found2 == nil {
		return false
	}
	return (found2.Name == "sleep" || found2.Name == "setTimeout" || found2.Name == "requestAnimationFrame") && jsPureArgs(tValue, found2.Start, found2.End)
}

// Decode only identifier characters. An escaped quote or newline must never
// change which tokens are inside a string or comment.
func jsDecoded(text string) string {
	if !strings.Contains(text, "\\u") {
		return text
	}
	var out strings.Builder
	pos := 0
	for pos < len(text) {
		i, ok := rt.FindFrom(text, "\\u", pos)
		if !ok {
			break
		}
		out.WriteString(text[pos:i])
		brace := tokenByte(text, i+2) == 123
		var start int
		if brace {
			start = i + 3
		} else {
			start = i + 2
		}
		end, val := jsHexEscape(text, brace, start)
		var valid bool
		if brace {
			valid = tokenByte(text, end) == 125
		} else {
			valid = end-start == 4
		}
		if valid && val < 128 && (tokenIdent(byte(val)) || val == 36) {
			out.WriteRune(rune(uint32(val)))
			if brace {
				pos = end + 1
			} else {
				pos = end
			}
		} else {
			out.WriteString("\\u")
			pos = i + 2
		}
	}
	out.WriteString(text[pos:len(text)])
	return out.String()
}

func jsHexEscape(text string, brace bool, start int) (int, uint32) {
	end := start
	var val uint32
	var width int
	if brace {
		width = 6
	} else {
		width = 4
	}
	for end < len(text) && end-start < width {
		found := rt.HexNibble(text[end])
		if found == nil {
			break
		}
		val = val*16 + uint32(*found)
		end++
	}
	return end, val
}

func jsProperty(tValue []SlopToken, open int) string {
	i := open
	for i > 0 && tValue[i-1].Value == ")" {
		i--
	}
	if i >= 2 && tValue[i-2].Value == "." {
		return tValue[i-1].Value
	}
	return ""
}

func jsIterationCallback(tValue []SlopToken, parents []int, at int) bool {
	n := len(parents)
	for n > 0 {
		n--
		open := parents[n]
		if tValue[open].Value != "(" {
			return false
		}
		arg := open + 1
		for arg < at {
			if tValue[arg].Value == "," {
				return false
			}
			typeArgs := jsAngular(tValue, arg, at)
			if typeArgs > arg {
				arg = typeArgs
			} else {
				arg = jsAfter(tValue, arg)
			}
		}
		method := jsProperty(tValue, open)
		if !(method == "") {
			switch method {
			case "forEach", "map", "flatMap", "filter", "reduce", "reduceRight", "some", "every", "find", "findIndex", "sort":
				return true
			default:
				return false
			}
		}
		if open > 0 && (tokenIdent(tValue[open-1].Value[0]) || tValue[open-1].Value == ")") {
			return false
		}
	}
	return false
}

func jsInvoked(tValue []SlopToken, end int) bool {
	i := end
	for i < len(tValue) {
		value := tValue[i].Value
		if value == ")" || value == "!" {
			i++
			continue
		}
		if value == "<" {
			after := jsAngular(tValue, i, len(tValue))
			if after == i {
				break
			}
			i = after
			continue
		}
		if value == "as" || value == "satisfies" {
			i = nextTopLevel(tValue, i+1, len(tValue), []string{")", ",", ";"})
			continue
		}
		break
	}
	return jsAt(tValue, i) == "("
}

func jsCallbackEnd(tValue []SlopToken, at int) int {
	value := tValue[at].Value
	if value == "=>" {
		if jsAt(tValue, at+1) == "{" {
			return jsAfter(tValue, at+1)
		}
		return nextTopLevel(tValue, at+1, len(tValue), []string{")", "]", "}", ",", ";"})
	}
	if value != "{" || at == 0 || tValue[at-1].Value != ")" {
		return 0
	}
	found := tValue[at-1].Pair
	if found == nil {
		return 0
	}
	if *found == 0 {
		return 0
	}
	subject := tValue[*found-1].Value
	switch subject {
	case "for", "while", "if", "catch", "switch", "with", "await":
		return 0
	default:
		return jsAfter(tValue, at)
	}
}

type JsScope struct {
	End               int
	Repeated          bool
	SkipStart         int
	SkipEnd           int
	IterationCallback bool
}

func jsStatementEnd(tValue []SlopToken, start int) int {
	if jsAt(tValue, start) == "{" {
		return jsAfter(tValue, start)
	}
	return nextTopLevel(tValue, start, len(tValue), []string{";", "}"})
}

func jsLoop(tValue []SlopToken, at int) *JsScope {
	keyword := tValue[at].Value
	if keyword == "do" {
		return new(JsScope{End: jsStatementEnd(tValue, at+1), Repeated: true})
	}
	if keyword != "while" && keyword != "for" {
		return nil
	}
	var open int
	if jsAt(tValue, at+1) == "await" {
		open = at + 2
	} else {
		open = at + 1
	}
	if jsAt(tValue, open) != "(" {
		return nil
	}
	found := tValue[open].Pair
	if found == nil {
		return nil
	}
	scope := JsScope{End: jsStatementEnd(tValue, *found+1), Repeated: true}
	if keyword == "for" {
		// The initializer and right side of 'of'/'in' are evaluated once.
		semi := nextTopLevel(tValue, open+1, *found, []string{";"})
		if semi < *found {
			scope.SkipStart = open
			scope.SkipEnd = semi
		} else {
			scope.SkipStart = nextTopLevel(tValue, open+1, *found, []string{"in", "of"})
			scope.SkipEnd = *found
		}
	}
	return new(scope)
}

func jsRepeated(scopes []JsScope, at int, db bool) bool {
	n := len(scopes)
	for n > 0 {
		n--
		scope := scopes[n]
		if at >= scope.End || scope.SkipStart <= at && at < scope.SkipEnd {
			continue
		}
		if scope.Repeated {
			return true
		}
		if !db || !scope.IterationCallback {
			return false
		}
	}
	return false
}

func jsDBLine(tValue []SlopToken, i int) int {
	if i == 0 || tValue[i-1].Value != "." {
		return 0
	}
	subject := tValue[i].Value
	switch subject {
	case "query", "execute", "findUnique", "findFirst", "findMany", "findOne":
	default:
		return 0
	}
	j := i + 1
	for jsAt(tValue, j) == ")" {
		j++
	}
	j = jsAngular(tValue, j, len(tValue))
	if tokenSequence(tValue, j, []string{"?", "."}) {
		j += 2
	}
	if jsAt(tValue, j) != "(" {
		return 0
	}
	var start int
	if i >= 2 {
		start = i - 2
	} else {
		start = i
	}
	for start >= 2 && tValue[start-1].Value == "." {
		start -= 2
	}
	return tValue[start].Line
}

func jsLoopFinding(tValue []SlopToken, i int, scopes []JsScope, rel string, out *[]SlopFinding) {
	queryLine := jsDBLine(tValue, i)
	db := queryLine != 0
	if !db && (tValue[i].Value != "await" || i > 0 && (tValue[i-1].Value == "." || tValue[i-1].Value == "for") || jsTimer(tValue, i+1)) {
		return
	}
	if !jsRepeated(scopes, i, db) {
		return
	}
	var line int
	if db {
		line = queryLine
	} else {
		line = tValue[i].Line
	}
	var message string
	if db {
		message = "Database/ORM query inside loop triggers N+1 round trips; batch queries."
	} else {
		message = "Serial `await` inside loop causes latency waterfall; batch or bound concurrency."
	}
	var rule string
	if db {
		rule = "PERF-DB-001"
	} else {
		rule = "PERF-ASYNC-002"
	}
	if !(len(*out) == 0) && (*out)[len(*out)-1].Line == line {
		if db {
			last := len(*out) - 1
			(*out)[last].Rule = rule
			(*out)[last].Message = message
		}
		return
	}
	*out = append(*out, SlopFinding{
		Severity: "high",
		Rule:     rule,
		File:     rel,
		Line:     line,
		Message:  message,
		Fix:      "Batch DB/async calls or move sync I/O off the hot loop.",
	})
}

func perfJs(rel string, text, ext string) []SlopFinding {
	var out []SlopFinding
	if !strings.Contains(text, "for") && !strings.Contains(text, "while") {
		return out
	}
	tValue := slopTokens(jsDecoded(text), ext)
	var scopes []JsScope
	var parents []int
	for i := range len(tValue) {
		for !(len(scopes) == 0) && scopes[len(scopes)-1].End <= i {
			if _, ok := rt.Pop(&scopes); !ok {
				break
			}
		}
		for !(len(parents) == 0) && rt.Or(tValue[parents[len(parents)-1]].Pair, 0) <= i {
			if _, ok := rt.Pop(&parents); !ok {
				break
			}
		}
		if found := jsLoop(tValue, i); found != nil {
			scopes = append(scopes, *found)
		}
		if len(scopes) == 0 {
			continue
		}
		deferred := jsCallbackEnd(tValue, i)
		if deferred > i && !jsInvoked(tValue, deferred) {
			scopes = append(scopes, JsScope{End: deferred, Repeated: false, IterationCallback: jsIterationCallback(tValue, parents, i)})
		}
		if rt.Or(tValue[i].Pair, 0) > i {
			parents = append(parents, i)
		}
		jsLoopFinding(tValue, i, scopes, rel, &out)
	}
	return out
}
