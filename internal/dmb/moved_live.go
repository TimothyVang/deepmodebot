package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Tokens from `start` up to, but not including, `end`.
type TokenSpan struct {
	Start int
	End   int
}

type NamedBody struct {
	Name string
	Span TokenSpan
}

var liveSkips []string = []string{"skip", "xfail", "xit(", "xtest(", "xdescribe(", ".todo(", "@ignore", "@disabled"}

var runsSomewhere []string = []string{"test", "unix", "windows", "target_os", "target_family", "all", "not", "<literal>", "=", ",", "(", ")"}

func inSpans(spans []TokenSpan, at int) bool {
	for _, span := range spans {
		if at >= span.Start && at < span.End {
			return true
		}
	}
	return false
}

func rustFunctions(tokens []SlopToken) []NamedBody {
	var out []NamedBody
	for at := range len(tokens) {
		if tokens[at].Value != "fn" {
			continue
		}
		body := nextTopLevel(tokens, at+2, len(tokens), []string{"{", ";", "}"})
		if body >= len(tokens) || tokens[body].Value != "{" {
			continue
		}
		found := tokens[body].Pair
		if found == nil {
			continue
		}
		out = append(out, NamedBody{Name: tokens[at+1].Value, Span: TokenSpan{Start: body + 1, End: *found}})
	}
	return out
}

// Bindings whose name never appears again, such as a stored closure that
// nothing calls.
func unusedBindings(tokens []SlopToken) []TokenSpan {
	var counts rt.Map[string, int]
	for _, token := range tokens {
		movedAdd(&counts, token.Value, 1)
	}
	var out []TokenSpan
	for at := range len(tokens) {
		value := tokens[at].Value
		if value != "let" && value != "const" && value != "var" {
			continue
		}
		var name int
		if tokenSequence(tokens, at+1, []string{"mut"}) {
			name = at + 2
		} else {
			name = at + 1
		}
		ok2 := name >= len(tokens)
		if !ok2 {
			v, _ := counts.Get(tokens[name].Value)
			ok2 = v != 1
		}
		if ok2 {
			continue
		}
		out = append(out, TokenSpan{Start: at, End: nextTopLevel(tokens, name, len(tokens), []string{";", "}"})})
	}
	return out
}

// Items behind a `cfg` that may never be on. Tests for one platform run there,
// so those stay.
func switchedOff(tokens []SlopToken) []TokenSpan {
	var out []TokenSpan
	for at := range len(tokens) {
		if tokens[at].Value != "#" {
			continue
		}
		inner := tokenSequence(tokens, at, []string{"#", "!", "[", "cfg", "("})
		if !inner && !tokenSequence(tokens, at, []string{"#", "[", "cfg", "("}) {
			continue
		}
		var open int
		if inner {
			open = at + 2
		} else {
			open = at + 1
		}
		found := tokens[open].Pair
		if found == nil {
			continue
		}
		var runs bool
		runs = switchedRunsSomewhere(tokens, open, found, runs)
		if runs {
			continue
		}
		if inner {
			return []TokenSpan{TokenSpan{Start: 0, End: len(tokens)}}
		}
		body := nextTopLevel(tokens, afterAttributes(tokens, at), len(tokens), []string{"{", ";"})
		var end int
		if body < len(tokens) {
			end = rt.Or(tokens[body].Pair, body)
		} else {
			end = body
		}
		out = append(out, TokenSpan{Start: at, End: end + 1})
	}
	return out
}

func switchedRunsSomewhere(tokens []SlopToken, open int, found *int, runs bool) bool {
	found2 := false
	for word := open + 2; word < *found; word++ {
		if slices.Contains(runsSomewhere, tokens[word].Value) && !tokenSequence(tokens, word, []string{"not", "(", "test"}) {
			continue
		}
		runs = false
		found2 = true
		break

	}
	if !found2 {
		runs = true
	}
	return runs
}

// A call by name alone, without a receiver or a path.
func plainCall(tokens []SlopToken, at int) bool {
	if !tokenSequence(tokens, at+1, []string{"("}) {
		return false
	}
	if at == 0 {
		return true
	}
	before := tokens[at-1].Value
	return before != "." && before != "::" && before != "fn"
}

// Functions without attributes whose name the file uses only for one definition
// and plain calls, so that no variable, parameter or method can be meant.
func plainHelpers(tokens []SlopToken) []NamedBody {
	var other rt.Map[string, int]
	for at := range len(tokens) {
		if !plainCall(tokens, at) {
			movedAdd(&other, tokens[at].Value, 1)
		}
	}
	var out []NamedBody
	for _, body := range rustFunctions(tokens) {
		v, _ := other.Get(body.Name)
		if v != 1 {
			continue
		}
		at := body.Span.Start - 1
		marked := false
		for at > 0 {
			at--
			value := tokens[at].Value
			if value == "{" || value == "}" || value == ";" {
				break
			}
			if value == "#" {
				marked = true
				break
			}
		}
		if !marked {
			out = append(out, body)
		}
	}
	return out
}

// Tokens of a body without the functions defined inside it and without unused
// bindings.
func ownTokens(body TokenSpan, functions []NamedBody, unused []TokenSpan) []int {
	var leftOut []TokenSpan
	for _, f := range functions {
		if f.Span.Start > body.Start && f.Span.Start < body.End {
			leftOut = append(leftOut, f.Span)
		}
	}
	for _, span := range unused {
		if span.Start < body.End && span.End > body.Start {
			leftOut = append(leftOut, span)
		}
	}
	var out []int
	end := body.End
	for at := body.Start; at < end; at++ {
		if !inSpans(leftOut, at) {
			out = append(out, at)
		}
	}
	return out
}

func rustLiveTests(tokens []SlopToken, testFile bool) []TokenSpan {
	ranges := cfgRanges(tokens)
	off := switchedOff(tokens)
	var out []TokenSpan
	for at := range len(tokens) {
		if tokens[at].Value != "#" || inSpans(off, at) {
			continue
		}
		found := testBody(tokens, at, "rs")
		if found == nil {
			continue
		}
		line := tokens[at].Line
		compiled := testFile
		for _, rangeValue := range ranges {
			if line >= rangeValue.Start && line <= rangeValue.End {
				compiled = true
			}
		}
		if !compiled {
			continue
		}
		end := nextTopLevel(tokens, afterAttributes(tokens, at), found.Start, []string{"fn"})
		var ignored bool
		found2 := false
		for i := beforeAttributes(tokens, at); i < end; i++ {
			if tokens[i].Value == "ignore" {
				ignored = true
				found2 = true
				break
			}
		}
		if !found2 {
			ignored = false
		}
		if !ignored {
			out = append(out, TokenSpan{Start: found.Start, End: found.End})
		}
	}
	return out
}

// Tokens of the Rust tests that run, and of the functions in the same file that
// they reach. A function inside a test counts only when it is reached too.
func runningRust(tokens []SlopToken, testFile bool) []int {
	live := rustLiveTests(tokens, testFile)
	functions := rustFunctions(tokens)
	unused := unusedBindings(tokens)
	waiting := plainHelpers(tokens)
	var out []int
	next := 0
	for next < len(live) {
		own := ownTokens(live[next], functions, unused)
		next++
		var called rt.Set[string]
		for _, at := range own {
			if plainCall(tokens, at) {
				called.Insert(tokens[at].Value)
			}
			out = append(out, at)
		}
		var left []NamedBody
		for _, helper := range waiting {
			if called.Has(helper.Name) {
				live = append(live, helper.Span)
			} else {
				left = append(left, helper)
			}
		}
		waiting = left
	}
	return out
}

type PythonScope struct {
	Depth  int
	Tested bool
}

func pythonDepth(line string) int {
	depth := 0
	for depth < len(line) && (line[depth] == 32 || line[depth] == 9) {
		depth++
	}
	return depth
}

func pythonLeave(scopes *[]PythonScope, body string, depth int) {
	if strings.HasPrefix(body, ")") || strings.HasPrefix(body, "]") || strings.HasPrefix(body, "}") {
		return
	}
	for !(len(*scopes) == 0) && (*scopes)[len(*scopes)-1].Depth >= depth {
		*scopes = (*scopes)[:min(len(*scopes)-1, len(*scopes))]
	}
}

// Lines inside `def test…`, without the triple-quoted text and the functions
// defined inside it.
func livePythonLines(text string) rt.Set[int] {
	var out rt.Set[int]
	inText := false
	var scopes []PythonScope
	number := 0
	for _, line := range rt.Lines(text) {
		number++
		quotes := len(rt.Split(line, `"""`)) + len(rt.Split(line, "'''")) - 2
		code := !inText && quotes == 0
		if quotes%2 == 1 {
			inText = !inText
		}
		depth := pythonDepth(line)
		body := rt.Trim(line[depth:len(line)])
		if !code || body == "" || strings.HasPrefix(body, "#") {
			continue
		}
		pythonLeave(&scopes, body, depth)
		var rest string
		if strings.HasPrefix(body, "async ") {
			rest = body[6:len(body)]
		} else {
			rest = body
		}
		if strings.HasPrefix(rest, "def ") {
			scopes = append(scopes, PythonScope{Depth: depth, Tested: strings.HasPrefix(rest, "def test")})
			continue
		}
		if len(scopes) == 1 && scopes[0].Tested {
			out.Insert(number)
		}
	}
	return out
}

func liveSkipped(text string) bool {
	low := rt.AsciiLower(text)
	for _, skip := range liveSkips {
		if strings.Contains(low, skip) {
			return true
		}
	}
	return false
}

func liveBodyTokens(tokens []SlopToken, ext string) []int {
	var bodies []TestBody
	if ext == "blood" {
		bodies = bloodTestBodies(tokens)
	} else {
		for at := range len(tokens) {
			if found := testBody(tokens, at, ext); found != nil {
				bodies = append(bodies, *found)
			}
		}
	}
	unused := unusedBindings(tokens)
	var live []int
	for _, body := range bodies {
		for _, at := range ownTokens(TokenSpan{Start: body.Start, End: body.End}, []NamedBody{}, unused) {
			live = append(live, at)
		}
	}
	return live
}

// Lines of the tests that a test run reaches: no comments, text, ignored tests
// or functions that no test calls. A file in a language without its own ignore
// rules here has none once it mentions a skip.
func liveTestLines(rel, text string) rt.Set[int] {
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	if ext != "rs" && ext != "blood" {
		if !slopTestFile(rel) || liveSkipped(text) {
			return rt.Set[int]{}
		}
		if ext == "py" {
			return livePythonLines(text)
		}
	}
	tokens := slopTokens(text, ext)
	var live []int
	if ext == "rs" {
		live = runningRust(tokens, slopTestFile(rel))
	} else {
		live = liveBodyTokens(tokens, ext)
	}
	var out rt.Set[int]
	for _, at := range live {
		if tokens[at].Value != "<literal>" {
			out.Insert(tokens[at].Line)
		}
	}
	return out
}
