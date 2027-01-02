package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type SlopTestResult struct {
	Findings    []SlopFinding
	Production  int
	TestTouched bool
}

func testStem(stem string, strict bool) bool {
	if strings.HasPrefix(stem, "test_") && (!strict || len(stem) > 5) {
		return true
	}
	for _, suffix := range []string{"_test", ".test", ".spec"} {
		if strings.HasSuffix(stem, suffix) && (!strict || len(stem) > len(suffix)) {
			return true
		}
	}
	return false
}

func slopTestFile(rel string) bool {
	parts := rt.Split(rt.AsciiLower(rel), "/")
	file, _ := rt.Pop(&parts)
	for _, dir := range parts {
		if dir == "test" || dir == "tests" || dir == "spec" || dir == "__tests__" {
			return true
		}
	}
	pieces := rt.Split(file, ".")
	ext, _ := rt.Pop(&pieces)
	return !(ext == "") && testStem(strings.Join(pieces, "."), true)
}

func slopTestTarget(rel, ext string) bool {
	js := slices.Contains(slopJsExts, ext)
	if !js && ext != "py" && ext != "go" && ext != "rs" && ext != "blood" {
		return false
	}
	parts := rt.Split(rt.AsciiLower(rel), "/")
	v, _ := rt.Pop(&parts)
	pieces := rt.Split(v, ".")
	_, _ = rt.Pop(&pieces)
	stem := strings.Join(pieces, ".")
	if ext == "go" {
		return strings.HasSuffix(stem, "_test")
	}
	if testStem(stem, false) || ext == "blood" && strings.HasSuffix(stem, "_tests") {
		return true
	}
	if js {
		return slices.Contains(parts, "__tests__")
	}
	if ext != "rs" {
		return false
	}
	dir, _ := rt.Pop(&parts)
	ok6 := dir == "tests"
	if !ok6 {
		ok5 := stem == "main"
		if ok5 {
			v2, _ := rt.Pop(&parts)
			ok5 = v2 == "tests"
		}
		ok6 = ok5
	}
	return ok6
}

func testIssue(rel string, line int, rule string, message, fix string) SlopFinding {
	return SlopFinding{Severity: "P1", File: rel, Line: line, Rule: rule, Message: message, Fix: fix}
}

func testTheater(rel string, line int, rule, message string) SlopFinding {
	return testIssue(rel, line, rule, message, "Assert an observable behavior that fails when the implementation regresses.")
}

type TestBody struct {
	Start  int
	End    int
	Oracle bool
}

func braceBody(tokens []SlopToken, at int, oracle bool) *TestBody {
	if at >= len(tokens) || tokens[at].Value != "{" {
		return nil
	}
	found := tokens[at].Pair
	if found == nil {
		return nil
	}
	return new(TestBody{Start: at + 1, End: *found, Oracle: oracle})
}

func jsTestBody(tokens []SlopToken, i int) *TestBody {
	value := tokens[i].Value
	next := tokens[i+1]
	if value != "it" && value != "test" || next.Value != "(" {
		return nil
	}
	if next.Pair == nil {
		return nil
	}
	marker := nextTopLevel(tokens, i+2, *next.Pair, []string{"=>", "function"})
	if marker == *next.Pair {
		return nil
	}
	var body int
	if tokens[marker].Value == "function" {
		body = nextTopLevel(tokens, marker+1, *next.Pair, []string{"{"})
	} else {
		body = marker + 1
	}
	if body >= *next.Pair {
		return nil
	}
	if tokens[body].Value == "{" {
		return braceBody(tokens, body, false)
	}
	return new(TestBody{Start: body, End: nextTopLevel(tokens, body, *next.Pair, []string{","})})
}

func testBody(tokens []SlopToken, i int, ext string) *TestBody {
	if i+1 >= len(tokens) {
		return nil
	}
	value := tokens[i].Value
	next := tokens[i+1]
	if slices.Contains(slopJsExts, ext) {
		return jsTestBody(tokens, i)
	}
	if ext == "go" {
		if value != "func" || !strings.HasPrefix(next.Value, "Test") || !tokenSequence(tokens, i+2, []string{"("}) {
			return nil
		}
		found := tokens[i+2].Pair
		if found == nil {
			return nil
		}
		return braceBody(tokens, *found+1, false)
	}
	if value != "#" || next.Value != "[" {
		return nil
	}
	if next.Pair == nil {
		return nil
	}
	if !tokenSequence(tokens, i+2, []string{"test", "]"}) && !tokenSequence(tokens, i+2, []string{"tokio", "::", "test", "]"}) && !tokenSequence(tokens, i+2, []string{"tokio", "::", "test", "("}) {
		return nil
	}
	start := afterAttributes(tokens, *next.Pair+1)
	fun := nextTopLevel(tokens, start, len(tokens), []string{"fn", "{", ";", "}"})
	if !tokenSequence(tokens, fun, []string{"fn"}) {
		return nil
	}
	body := nextTopLevel(tokens, fun+1, len(tokens), []string{"{", ";", "}"})
	var panicValue bool
	found2 := false
	for j := beforeAttributes(tokens, i); j < fun; j++ {
		if tokenSequence(tokens, j, []string{"#", "[", "should_panic"}) {
			panicValue = true
			found2 = true
			break
		}
	}
	if !found2 {
		panicValue = false
	}
	var fallible bool
	found3 := false
	for j := fun + 1; j < body; j++ {
		if tokenSequence(tokens, j, []string{"->", "Result", "<"}) {
			fallible = true
			found3 = true
			break
		}
	}
	if !found3 {
		fallible = false
	}
	return braceBody(tokens, body, panicValue || fallible)
}

func jsDeclaration(tokens []SlopToken, i int) bool {
	value := tokens[i].Value
	if value != "it" && value != "test" || i > 0 && tokens[i-1].Value == "function" {
		return false
	}
	j := i + 1
loop106:
	for j+1 < len(tokens) && tokens[j].Value == "." {
		subject := tokens[j+1].Value
		switch subject {
		case "only", "skip", "todo", "concurrent", "each":
			j += 2
		default:
			break loop106
		}
	}
	if !tokenSequence(tokens, j, []string{"("}) {
		return false
	}
	found := tokens[j].Pair
	if found == nil {
		return false
	}
	return *found > j+1 && !tokenSequence(tokens, *found+1, []string{"{"})
}

func testTouched(added rt.Set[int], start, end int) bool {
	end2 := end + 1
	for i := start; i < end2; i++ {
		if added.Has(i) {
			return true
		}
	}
	return false
}

func slopJsAssertion(tokens []SlopToken, j int, oracle *bool) bool {
	name := tokens[j].Value
	next := tokens[j+1].Value
	tautology := false
	throws := name == "throws" || name == "rejects"
	if (throws || name == "expect" || name == "assert" || name == "verify") && (next == "(" || next == ".") || throws && tokens[j-1].Value == "." {
		*oracle = true
	}
	if name == "expect" && j+2 < len(tokens) {
		literal := tokens[j+2].Value
		tautology = (literal == "true" || literal == "false" || literal == "1") && tokenSequence(tokens, j+1, []string{"(", literal, ")", ".", "toBe", "(", literal, ")"})
	}
	return tautology
}

func slopRsAssertion(tokens []SlopToken, j int, oracle *bool) bool {
	name := tokens[j].Value
	next := tokens[j+1].Value
	if next == "!" && (strings.HasPrefix(name, "assert") || strings.HasPrefix(name, "debug_assert") || name == "panic") {
		*oracle = true
	}
	return name == "assert" && tokenSequence(tokens, j+1, []string{"!", "(", "true", ")"}) || name == "assert_eq" && tokenSequence(tokens, j+1, []string{"!", "(", "1", ",", "1", ")"})
}

func slopGoAssertion(tokens []SlopToken, j int, oracle *bool) {
	name := tokens[j].Value
	if name == "require" || name == "assert" {
		*oracle = true
	}
	if name == "t" && j+2 < len(tokens) {
		subject := tokens[j+2].Value
		switch subject {
		case "Fatal", "Fatalf", "Error", "Errorf", "Fail", "FailNow":
			*oracle = true
		default:
		}
	}
}

func braceAssertions(rel, ext string, tokens []SlopToken, added rt.Set[int], body TestBody, line int, result *SlopTestResult) {
	js := slices.Contains(slopJsExts, ext)
	oracle := body.Oracle
	end := body.End
	for j := body.Start; j < end; j++ {
		next := tokens[j+1].Value
		tautology := false
		if js {
			tautology = slopJsAssertion(tokens, j, &oracle)
		} else if ext == "rs" {
			tautology = slopRsAssertion(tokens, j, &oracle)
		} else if next == "." {
			slopGoAssertion(tokens, j, &oracle)
		}
		if tautology && added.Has(tokens[j].Line) {
			result.Findings = append(result.Findings, testTheater(rel, tokens[j].Line, "test-theater-tautology", "Test assertion always passes."))
		}
	}
	if !oracle {
		result.Findings = append(result.Findings, testTheater(rel, line, "test-theater-no-assert", "Test has zero behavioral assertions."))
	}
}

func braceScan(rel, ext string, tokens []SlopToken, added rt.Set[int], countFile bool, result *SlopTestResult) bool {
	scan := slopTestFile(rel)
	if ext == "rs" {
		for _, rangeValue := range cfgRanges(tokens) {
			scan = true
			if testTouched(added, rangeValue.Start, rangeValue.End) {
				result.TestTouched = true
			}
		}
	}
	js := slices.Contains(slopJsExts, ext)
	declared := false
	last := 0
	for i := range len(tokens) {
		line := tokens[i].Line
		if countFile && last != line && added.Has(line) {
			result.Production++
		}
		last = line
		if js && !declared && jsDeclaration(tokens, i) {
			declared = true
		}
		found := testBody(tokens, i, ext)
		if found == nil {
			continue
		}
		if !js {
			declared = true
		}
		if !scan || !testTouched(added, line, tokens[found.End].Line) {
			continue
		}
		if found.Start == found.End {
			result.Findings = append(result.Findings, testTheater(rel, line, "test-theater-empty", "Empty test proves nothing."))
			continue
		}
		braceAssertions(rel, ext, tokens, added, *found, line, result)
	}
	return declared
}

func pyIndent(text string) int {
	i := 0
	for i < len(text) {
		ch := rt.DecodeChar(text, i)
		if !rt.IsSpace(ch.C) {
			break
		}
		i += ch.Len
	}
	return i
}

type PyClass struct {
	Depth int
	Case  bool
}

func pyInheritsTestcase(tokens []SlopToken, paren bool, next *int) bool {
	caseValue := false
	if paren {
		if found := tokens[*next].Pair; found != nil {
			base := *next + 1
			for base < *found {
				boundary := nextTopLevel(tokens, base, *found, []string{","})
				if boundary > base && tokens[boundary-1].Value == "TestCase" && (boundary == base+1 || tokens[boundary-2].Value == ".") {
					caseValue = true
				}
				base = boundary + 1
			}
			*next = *found + 1
		}
	}
	return caseValue
}

func pyAfterTypeParams(tokens []SlopToken, i int) int {
	next := i + 2
	if tokenSequence(tokens, next, []string{"["}) {
		if found := tokens[next].Pair; found != nil {
			next = *found + 1
		}
	}
	return next
}

func pyLeaveClasses(classes *[]PyClass, indent int) {
	for !(len(*classes) == 0) && (*classes)[len(*classes)-1].Depth >= indent {
		if _, ok := rt.Pop(classes); !ok {
			break
		}
	}
}

func pyDeclaresTests(text string, lines []string) bool {
	tokens := slopTokens(text, "py")
	var classes []PyClass
	line := 0
	indent := 0
	i := 0
	for i+1 < len(tokens) {
		token := tokens[i]
		if token.Line > line {
			line = token.Line
			indent = pyIndent(lines[line-1])
			pyLeaveClasses(&classes, indent)
		}
		name := tokens[i+1].Value
		next := pyAfterTypeParams(tokens, i)
		if token.Value == "def" && tokenSequence(tokens, next, []string{"("}) && (strings.HasPrefix(name, "test_") || strings.HasPrefix(name, "test") && !(len(classes) == 0) && classes[len(classes)-1].Case) {
			return true
		}
		if token.Value == "class" {
			paren := tokenSequence(tokens, next, []string{"("})
			if strings.HasPrefix(name, "Test") && (paren || tokenSequence(tokens, next, []string{":"})) {
				return true
			}
			caseValue := pyInheritsTestcase(tokens, paren, &next)
			if tokenSequence(tokens, next, []string{":"}) {
				line = tokens[next].Line
				classes = append(classes, PyClass{Depth: indent, Case: caseValue})
				i = next
			}
		}
		i++
	}
	return false
}

func pyTautology(line string) bool {
	assertion := strings.HasPrefix(line, "assert ")
	var expr string
	if assertion {
		expr = rt.Trim(line[7:len(line)])
	} else {
		expr = line
	}
	if assertion {
		if expr == "True" || strings.HasPrefix(expr, "True,") {
			return true
		}
		parts := rt.SplitN(expr, "==", 2)
		if len(parts) == 2 {
			return rt.Trim(parts[0]) == rt.Trim(rt.Split(parts[1], ",")[0])
		}
	}
	var code strings.Builder
	for c := range rt.Chars(expr) {
		if !rt.IsSpace(c) {
			code.WriteRune(rune(c))
		}
	}
	if assertion {
		return strings.HasPrefix(code.String(), "isinstance(") && strings.HasSuffix(code.String(), ",object)") || strings.HasPrefix(code.String(), "len(") && strings.HasSuffix(code.String(), ")>=0") || strings.HasPrefix(code.String(), "0<=len(") && strings.HasSuffix(code.String(), ")")
	}
	if strings.Contains(code.String(), ".assertTrue(True)") {
		return true
	}
	parts2 := rt.SplitN(code.String(), ".assertEqual(", 2)
	if len(parts2) != 2 || !strings.HasSuffix(parts2[1], ")") {
		return false
	}
	args := rt.SplitN(parts2[1][:len(parts2[1])-1], ",", 2)
	return len(args) == 2 && args[0] == args[1]
}

func pyOracle(code string) bool {
	if strings.HasPrefix(code, "assert ") {
		return true
	}
	parts := rt.Split(code, "(")
	for i := range len(parts) - 1 {
		raw := rt.Trim(parts[i])
		j := len(raw)
		for j > 0 && (tokenIdent(raw[j-1]) || raw[j-1] >= 128) {
			j--
		}
		name := raw[j:len(raw)]
		if strings.HasPrefix(name, "assert") || strings.HasPrefix(name, "check_") || name == "fail" || name == "raises" || name == "warns" || name == "called" {
			return true
		}
	}
	return false
}

func pyTriple(code string, initial byte) byte {
	delimiter := initial
	i := 0
	for i+2 < len(code) {
		c := code[i]
		if c == 92 {
			i += 2
			continue
		}
		if (c == 34 || c == 39) && (delimiter == 0 || delimiter == c) && code[i+1] == c && code[i+2] == c {
			if delimiter == 0 {
				delimiter = c
			} else {
				delimiter = 0
			}
			i += 3
		} else {
			i++
		}
	}
	return delimiter
}

func pyTestLines(lines []string, indent int, i *int) ([]SlopLine, bool, int) {
	var body []SlopLine
	var quote byte
	empty := true
	end := *i
	for *i < len(lines) {
		line := lines[*i]
		var code string
		if quote == 0 {
			code = rt.Split(line, "#")[0]
		} else {
			code = line
		}
		if quote == 0 && rt.Trim(code) == "" {
			*i++
			continue
		}
		if quote == 0 && pyIndent(line) <= indent {
			break
		}
		var text string
		if quote == 0 {
			text = rt.Trim(code)
		} else {
			text = ""
		}
		quote = pyTriple(code, quote)
		if text != "pass" && text != "..." {
			empty = false
		}
		*i++
		end = *i
		body = append(body, SlopLine{Number: *i, Text: text})
	}
	return body, empty, end
}

func pyTestAssertions(rel string, start int, name string, body []SlopLine, added rt.Set[int], out *[]SlopFinding) {
	oracle := false
	for _, row := range body {
		if added.Has(row.Number) && pyTautology(row.Text) {
			*out = append(*out, testTheater(rel, row.Number, "test-theater-tautology", "Test assertion always passes."))
		}
		if pyOracle(row.Text) {
			oracle = true
		}
	}
	if !oracle {
		*out = append(*out, testIssue(rel, start, "test-theater-no-assert", "Test `"+name+"` has zero assertions.", "Add concrete behavioral assertions or delete the dead test."))
	}
}

func pyScanTests(rel string, lines []string, added rt.Set[int], out *[]SlopFinding) {
	i := 0
	for i < len(lines) {
		raw := lines[i]
		trimmed := rt.Trim(raw)
		indent := pyIndent(raw)
		i++
		start := i
		var offset int
		if strings.HasPrefix(trimmed, "def test_") {
			offset = 4
		} else if strings.HasPrefix(trimmed, "async def test_") {
			offset = 10
		} else {
			continue
		}
		pos := offset
		for pos < len(trimmed) && tokenIdent(trimmed[pos]) {
			pos++
		}
		name := trimmed[offset:pos]
		body, empty, end := pyTestLines(lines, indent, &i)
		if !testTouched(added, start, end) {
			continue
		}
		if empty {
			*out = append(*out, testIssue(rel, start, "test-theater-empty", "Empty test `"+name+"` proves nothing.", "Assert real observable behavior or delete the placeholder test."))
			continue
		}
		pyTestAssertions(rel, start, name, body, added, out)
	}
}

func pySubprocess(rel string, lines []string, added rt.Set[int], out *[]SlopFinding) {
	for i := range len(lines) {
		if !added.Has(i + 1) {
			continue
		}
		pos, ok := rt.Find(rt.Split(lines[i], "#")[0], "subprocess.run(")
		if !ok {
			continue
		}
		var call strings.Builder
		var depth int64
		end := min(len(lines), i+26)
		for j := i; j < end; j++ {
			var begin int
			if i == j {
				begin = pos
			} else {
				begin = 0
			}
			part := rt.Split(lines[j][begin:len(lines[j])], "#")[0]
			call.WriteString(part)
			call.WriteString(" ")
			for c := range rt.Chars(part) {
				if c == 40 {
					depth++
				} else if c == 41 {
					depth--
				}
			}
			if depth <= 0 {
				break
			}
		}
		if !strings.Contains(call.String(), "timeout=") && !strings.Contains(call.String(), "timeout =") && !strings.Contains(call.String(), "**") {
			*out = append(*out, testIssue(rel, i+1, "safety-subprocess-timeout", "`subprocess.run()` called without `timeout=`.", "Pass an explicit `timeout=` bound so child commands cannot hang forever."))
		}
	}
}

func slopPythonTests(rel, text string, target bool, added []SlopLine, numbers rt.Set[int], countFile bool, result *SlopTestResult) bool {
	lines := rt.Split(text, "\n")
	declared := target && pyDeclaresTests(text, lines)
	if !(len(added) == 0) {
		if slopTestFile(rel) {
			pyScanTests(rel, lines, numbers, &result.Findings)
		} else {
			pySubprocess(rel, lines, numbers, &result.Findings)
		}
	}
	if countFile {
		for _, row := range added {
			code := rt.Trim(row.Text)
			if !(code == "") && !strings.HasPrefix(code, "#") {
				result.Production++
			}
		}
	}
	return declared
}

func slopTestScan(rel string, ext, text string, added []SlopLine, countFile, staged bool) SlopTestResult {
	result := SlopTestResult{}
	target := slopTestTarget(rel, ext) && (!staged || len(text) <= 1048576)
	testFile := slopTestFile(rel)
	var numbers rt.Set[int]
	for _, row := range added {
		numbers.Insert(row.Number)
	}
	declared := false
	if ext == "py" {
		declared = slopPythonTests(rel, text, target, added, numbers, countFile, &result)
	} else if ext == "blood" && (target || !(len(added) == 0) && (countFile || strings.Contains(text, "test"))) {
		declared = bloodTestScan(rel, text, numbers, countFile, &result)
	} else if (ext == "rs" || ext == "go" || slices.Contains(slopJsExts, ext)) && (target || !(len(added) == 0) && (ext == "rs" || testFile || countFile)) {
		tokens := slopTokens(text, ext)
		declared = braceScan(rel, ext, tokens, numbers, countFile, &result)
	}
	if target && !declared {
		findings := []SlopFinding{testIssue(rel, 1, "empty-test-file", "Test file contains no test definitions.", "Add a behavioral test or move helpers out of the test target.")}
		for _, finding := range result.Findings {
			findings = append(findings, finding)
		}
		result.Findings = findings
	}
	return result
}

func slopFixture(rel string, ext, text string) SlopTestResult {
	var added []SlopLine
	for _, line := range rt.Split(text, "\n") {
		added = append(added, SlopLine{Number: len(added) + 1, Text: line})
	}
	return slopTestScan(rel, ext, text, added, true, false)
}
