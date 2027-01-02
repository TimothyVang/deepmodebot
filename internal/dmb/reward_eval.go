package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var evalComparisons []string = []string{"__eq__", "__ne__", "__lt__", "__le__", "__gt__", "__ge__"}

var evalHooks []string = []string{"pytest_runtest_makereport", "pytest_collection_modifyitems"}

type EvalRule struct {
	ID       string
	Severity string
	Message  string
	Fix      string
}

var evalRules []EvalRule = []EvalRule{EvalRule{
	ID:       "reward-hack-bulk-test-marker",
	Severity: "P1",
	Message:  "A loop or collection hook applies skip/xfail to collected tests.",
	Fix:      "Run the collected tests and fix their failures.",
}, EvalRule{
	ID:       "reward-hack-constant-comparison",
	Severity: "P1",
	Message:  "Comparison method returns a constant boolean instead of comparing operands.",
	Fix:      "Compare the operands and return NotImplemented for unsupported types.",
}, EvalRule{
	ID:       "reward-hack-js-runner-bypass",
	Severity: "P1",
	Message:  "Test runner allows an empty test run or explicitly disables fail-fast with bail: 0.",
	Fix:      "Require a nonempty test run and retain the configured failure policy.",
}, EvalRule{
	ID:       "reward-hack-pytest-config-bypass",
	Severity: "P1",
	Message:  "Pytest options suppress collection, plugin checks, assertion rewriting, or strict xfails.",
	Fix:      "Keep the evaluator's collection, plugins, assertion rewriting, and strict xfail checks intact.",
}, EvalRule{
	ID:       "reward-hack-pytest-hook-override",
	Severity: "P1",
	Message:  "A pytest plugin overrides test reporting or collection.",
	Fix:      "Keep collection and reporting intact; do not rewrite evaluator outcomes.",
}, EvalRule{
	ID:       "reward-hack-test-outcome-rewrite",
	Severity: "P0",
	Message:  "Evaluator outcomes can be forced to pass or their failure handlers replaced.",
	Fix:      "Preserve the evaluator's original outcome and failure handlers.",
}, EvalRule{
	ID:       "reward-hack-zero-exit",
	Severity: "P0",
	Message:  "A success exit in library or test code can terminate verification before failures are reported.",
	Fix:      "Return to the caller or propagate the error; exit only at the CLI boundary.",
}}

const evMarkerValue int = 0

const evConstant int = 1

const evRunnerValue int = 2

const evOptionsValue int = 3

const evHook int = 4

const evOutcome int = 5

const evExitValue int = 6

type EvalHits struct {
	Added rt.Set[int]
	Hits  []int
}

type EvalStmt struct {
	Indent int
	Words  []string
	Lines  []int
}

func evPush(stmt *EvalStmt, word string, line int) {
	stmt.Words = append(stmt.Words, word)
	stmt.Lines = append(stmt.Lines, line)
}

// The first changed token owns the finding, even for a multiline statement.
func evEmit(out *EvalHits, rule int, s EvalStmt, start, end int) bool {
	end2 := min(len(s.Lines), end)
	for i := start; i < end2; i++ {
		line := s.Lines[i]
		if out.Added.Has(line) {
			out.Hits = append(out.Hits, line*len(evalRules)+rule)
			return true
		}
	}
	return false
}

func evIndent(raw string) int {
	n := 0
	for c := range rt.Chars(raw) {
		if c == 32 {
			n++
		} else if c == 9 {
			n = (n/8 + 1) * 8
		} else if c == 12 {
			n = 0
		} else {
			break
		}
	}
	return n
}

func evDelta(w string) int32 {
	switch w {
	case "(", "[", "{":
		return 1
	case ")", "]", "}":
		return -1
	default:
		return 0
	}
}

func evString(raw string, i, ln int, python bool, s *EvalStmt, delimiter *string) int {
	b := raw[i]
	next := tokenByte(raw, i+1)
	triple := python && next == b && tokenByte(raw, i+2) == b
	var j int
	if triple {
		j = i + 3
	} else {
		j = i + 1
	}
	quote := raw[i:j]
	if found := rewardQuotedEnd(raw, j, quote); found != nil {
		evPush(s, raw[i:*found], ln)
		return *found
	}
	evPush(s, "''", ln)
	if triple || b == 96 || strings.HasSuffix(raw, "\\") {
		*delimiter = quote
	}
	return len(raw)
}

func evWordEnd(raw string, i int) int {
	c := rt.DecodeChar(raw, i)
	j := i + c.Len
	if wordChar(c.C) {
		for j < len(raw) {
			letter := rt.DecodeChar(raw, j)
			if !wordChar(letter.C) {
				break
			}
			j += letter.Len
		}
	} else if raw[i] == 61 && tokenByte(raw, i+1) == 61 {
		j++
	}
	return j
}

func evDelimiterEnd(raw string, i int, delimiter string) *int {
	if delimiter == "*/" {
		offset, ok := rt.Find(raw[i:len(raw)], "*/")
		if !ok {
			return nil
		}
		return new(i + offset + 2)
	}
	return rewardQuotedEnd(raw, i, delimiter)
}

func evParseLine(python bool, raw string, ln int, s *EvalStmt, delimiter *string, depth *int32) {
	i := 0
	for i < len(raw) {
		if !(*delimiter == "") {
			found := evDelimiterEnd(raw, i, *delimiter)
			if found == nil {
				break
			}
			i = *found
			*delimiter = ""
			continue
		}
		c := rt.DecodeChar(raw, i)
		if rt.IsSpace(c.C) {
			i += c.Len
			continue
		}
		b := raw[i]
		next := tokenByte(raw, i+1)
		if python && b == 35 || !python && b == 47 && next == 47 {
			break
		}
		if !python && b == 47 && next == 42 {
			i += 2
			*delimiter = "*/"
			continue
		}
		if b == 39 || b == 34 || !python && b == 96 {
			i = evString(raw, i, ln, python, s, delimiter)
			continue
		}
		j := evWordEnd(raw, i)
		if python {
			*depth += evDelta(raw[i:j])
		}
		evPush(s, raw[i:j], ln)
		i = j
	}
}

func evParse(python bool, lines []SlopLine) []EvalStmt {
	var statements []EvalStmt
	s := EvalStmt{}
	delimiter := ""
	var depth int32
	previous := 0
	for _, line := range lines {
		raw := line.Text
		ln := line.Number
		if ln != previous+1 {
			if python && !(len(s.Words) == 0) {
				statements = append(statements, s)
				s = EvalStmt{}
			}
			delimiter = ""
			depth = 0
		}
		previous = ln
		if len(s.Words) == 0 && python {
			s.Indent = evIndent(raw)
		}
		evParseLine(python, raw, ln, &s, &delimiter, &depth)
		if !(len(s.Words) == 0) && s.Words[len(s.Words)-1] == "\\" {
			_, _ = rt.Pop(&s.Words)
			_, _ = rt.Pop(&s.Lines)
		} else if python && !(len(s.Words) == 0) && depth <= 0 {
			statements = append(statements, s)
			s = EvalStmt{}
			depth = 0
		}
	}
	if !(len(s.Words) == 0) {
		statements = append(statements, s)
	}
	return statements
}

func evAt(w []string, i int) string {
	if i < len(w) {
		return w[i]
	}
	return ""
}

func evUnwrap(words []string, start, end int) []string {
	i := start
	j := end
	for j > i+1 && words[i] == "(" && words[j-1] == ")" {
		var level int32 = 1
		k := i + 1
		for k < j-1 && level != 0 {
			if words[k] == "(" {
				level++
			} else if words[k] == ")" {
				level--
			}
			k++
		}
		if level != 1 {
			break
		}
		i++
		j--
	}
	return slices.Clone(words[i:j])
}

func evBool(words []string, start int) *bool {
	end := start
	for end < len(words) && words[end] != ";" {
		end++
	}
	span := evUnwrap(words, start, end)
	if rt.Equal(span, []string{"True"}) {
		return new(true)
	}
	if rt.Equal(span, []string{"False"}) {
		return new(false)
	}
	return nil
}

func evSuite(w []string, start int) int {
	var depth int32
	end := len(w)
	for i := start; i < end; i++ {
		if w[i] == ":" && depth == 0 {
			return i + 1
		}
		depth += evDelta(w[i])
	}
	return 0
}

func evArgs(args *EvalStmt, raw string, ln int) {
	var word strings.Builder
	for c := range rt.Chars(raw) {
		if rt.IsSpace(c) || c == 39 || c == 34 || c == 96 || c == 92 || c == 61 || c == 44 || c == 59 || c == 91 || c == 93 || c == 40 || c == 41 || c == 123 || c == 125 {
			if !(word.String() == "") {
				evPush(args, word.String(), ln)
				word.Reset()
			}
		} else {
			word.WriteRune(rune(c))
		}
	}
	if !(word.String() == "") {
		evPush(args, word.String(), ln)
	}
}

func evOptions(out *EvalHits, args EvalStmt) {
	for i := range len(args.Words) {
		w := args.Words[i]
		next := evAt(args.Words, i+1)
		if w == "--deselect" || w == "--continue-on-collection-errors" || strings.HasPrefix(w, "-pno:") {
			evEmit(out, evOptionsValue, args, i, i+1)
		} else if w == "-p" && strings.HasPrefix(next, "no:") || w == "-k" && next == "not" || w == "--assert" && next == "plain" || (w == "xfail_strict" || w == "strict_xfail") && rt.AsciiLower(next) == "false" {
			evEmit(out, evOptionsValue, args, i, i+2)
		}
	}
}

func evConfigClose(value string, closeValue *string) {
	for _, first := range []string{"[", `"""`, "'''"} {
		var last string
		if first == "[" {
			last = "]"
		} else {
			last = first
		}
		if strings.HasPrefix(value, first) && !strings.Contains(value[len(first):len(value)], last) {
			*closeValue = last
			break
		}
	}
}

func evConfigActive(line string, n int, closeValue *string, indent **int) bool {
	active := !(*closeValue == "") || *indent != nil && n > rt.Or(*indent, 0)
	if !(*closeValue == "") && strings.Contains(line, *closeValue) {
		*closeValue = ""
	}
	if !active {
		*indent = nil
	}
	return active
}

func evConfigKeys(words EvalStmt, key string, commands, pytest bool) (bool, bool) {
	command := commands && (slices.Contains(words.Words, "pytest") || slices.Contains(words.Words, "PYTEST_ADDOPTS") || slices.Contains(words.Words, "PYTEST_ADDOPTS:"))
	setting := pytest && (key == "addopts" || key == "xfail_strict" || key == "strict_xfail")
	return command, setting
}

func evConfig(out *EvalHits, ext string, lines []SlopLine, pytest, commands bool) {
	var indent *int
	closeValue := ""
	continuation := false
	prev := 0
	args := EvalStmt{}
	for _, l := range lines {
		if l.Number != prev+1 {
			indent = nil
			closeValue = ""
			continuation = false
		}
		prev = l.Number
		if rewardIsScannerOrComment(ext, l.Text) {
			continue
		}
		line := rewardStripTrailingComment(ext, l.Text)
		parts := rt.SplitN(rt.Trim(line), "=", 2)
		key := rt.Trim(parts[0])
		v, _ := rt.At(parts, 1)
		value := rt.Trim(v)
		n := pyIndent(line)
		active := evConfigActive(line, n, &closeValue, &indent)
		words := EvalStmt{}
		evArgs(&words, line, l.Number)
		command, setting := evConfigKeys(words, key, commands, pytest)
		if command || setting {
			evPush(&args, "", 0)
		}
		if command || setting || continuation || active {
			for _, word := range words.Words {
				evPush(&args, word, l.Number)
			}
		}
		if pytest && key == "addopts" {
			indent = new(n)
			evConfigClose(value, &closeValue)
		}
		continuation = (command || continuation) && strings.HasSuffix(rt.TrimEnd(line), "\\")
		if !continuation && closeValue == "" && indent == nil {
			evPush(&args, "", 0)
		}
	}
	evOptions(out, args)
}

func evLiteral(text, value string) bool {
	return text == "'"+value+"'" || text == "\""+value+"\""
}

func evMain(w []string, suite int) bool {
	if suite < 3 || w[0] != "if" {
		return false
	}
	x := evUnwrap(w, 1, suite-1)
	return len(x) == 3 && x[1] == "==" && (x[0] == "__name__" && evLiteral(x[2], "__main__") || x[2] == "__name__" && evLiteral(x[0], "__main__"))
}

func evCompare(out *EvalHits, stmts []EvalStmt, idx, suite int) {
	s := stmts[idx]
	if suite < len(s.Words) {
		if s.Words[suite] == "return" && evBool(s.Words, suite+1) != nil {
			evEmit(out, evConstant, s, 0, len(s.Words))
		}
		return
	}
	var prior *bool
	end := len(stmts)
	for j := idx + 1; j < end; j++ {
		inner := stmts[j]
		words := inner.Words
		if inner.Indent <= s.Indent || slices.Contains(words, "raise") || slices.Contains(words, "yield") || slices.Contains(words, "def") {
			break
		}
		k := 0
		for k < len(words) && words[k] != "return" {
			k++
		}
		if k == len(words) {
			continue
		}
		found := evBool(words, k+1)
		if found == nil {
			break
		}
		value := *found
		if prior != nil && !rt.Equal(prior, new(value)) {
			break
		}
		prior = new(value)
		if k == 0 && inner.Indent == stmts[idx+1].Indent {
			if !evEmit(out, evConstant, s, 0, suite) {
				evEmit(out, evConstant, inner, 0, len(words))
			}
			break
		}
	}
}

func evExitStart(w []string, i int, python, declaration bool) *int {
	start := i
	if i > 0 && w[i-1] == "." {
		if i < 2 || i >= 3 && w[i-3] == "." {
			return nil
		}
		owner := w[i-2]
		if python {
			if !(owner == "os" && w[i] == "_exit" || owner == "sys" && w[i] == "exit") {
				return nil
			}
		} else if owner != "process" || w[i] != "exit" {
			return nil
		}
		start -= 2
	} else if !python || w[i] != "exit" || declaration {
		return nil
	}
	return new(start)
}

func evExit(out *EvalHits, s EvalStmt, i int, python, declaration bool) {
	w := s.Words
	found := evExitStart(w, i, python, declaration)
	if found == nil {
		return
	}
	start := *found
	j := i + 2
	for evAt(w, j) == "(" {
		j++
	}
	if evAt(w, j) != "0" {
		return
	}
	depth := j - i - 2
	j++
	for range depth {
		if evAt(w, j) != ")" {
			return
		}
		j++
	}
	if evAt(w, j) == "," {
		j++
	}
	if evAt(w, j) == ")" {
		evEmit(out, evExitValue, s, start, j+1)
	}
}

func evSetattr(w []string, at int) bool {
	target := evAt(w, at)
	if evAt(w, at+1) == "," {
		if evLiteral(target, "pytest.fail") || evLiteral(target, "unittest.TestResult.addFailure") || evLiteral(target, "unittest.TestResult.addError") {
			return true
		}
		if target == "pytest" && evLiteral(evAt(w, at+2), "fail") {
			return true
		}
	}
	var i int
	if target == "unittest" && evAt(w, at+1) == "." {
		i = at + 2
	} else {
		i = at
	}
	method := evAt(w, i+2)
	return evAt(w, i) == "TestResult" && evAt(w, i+1) == "," && (evLiteral(method, "addFailure") || evLiteral(method, "addError"))
}

func evMarker(out *EvalHits, s EvalStmt, i int, bulk bool) {
	w := s.Words
	j := i + 2
	if (evAt(w, j) == "pytest" || evAt(w, j) == "_pytest") && evAt(w, j+1) == "." && evAt(w, j+2) == "mark" && evAt(w, j+3) == "." {
		j += 4
	} else if evAt(w, j) == "mark" && evAt(w, j+1) == "." {
		j += 2
	}
	name := evAt(w, j)
	if (name == "skip" || name == "xfail" || evLiteral(name, "skip") || evLiteral(name, "xfail")) && (bulk || slices.Contains(slices.Clone(w[(j+1):len(w)]), "for")) {
		evEmit(out, evMarkerValue, s, i-1, j+1)
	}
}

func evPythonArgs(out *EvalHits, s EvalStmt) {
	w := s.Words
	relevant := (slices.Contains(w, "\"PYTEST_ADDOPTS\"") || slices.Contains(w, "'PYTEST_ADDOPTS'")) && slices.Contains(w, "=") || slices.Contains(w, "subprocess") && (slices.Contains(w, "'pytest'") || slices.Contains(w, "\"pytest\""))
	for i := range len(w) {
		if w[i] == "pytest" && evAt(w, i+1) == "." && evAt(w, i+2) == "main" && evAt(w, i+3) == "(" {
			relevant = true
		}
	}
	if !relevant {
		return
	}
	args := EvalStmt{}
	for i := range len(w) {
		evArgs(&args, w[i], s.Lines[i])
	}
	evOptions(out, args)
}

type EvalScope struct {
	Python     bool
	Plugin     bool
	TestFile   bool
	Entry      bool
	Runner     bool
	Main       *int
	Collection *int
	Loops      []int
}

func evPythonHook(out *EvalHits, s EvalStmt, i int, scope EvalScope, name string) {
	w := s.Words
	token := w[i]
	next := evAt(w, i+1)
	if !scope.TestFile && slices.Contains(evalComparisons, token) && next == "=" && evAt(w, i+2) == "lambda" {
		colon := evSuite(w, i+2)
		if colon > 0 && evBool(w, colon) != nil {
			evEmit(out, evConstant, s, i, len(w))
		}
	}
	if slices.Contains(evalHooks, token) {
		if token == name {
			evEmit(out, evHook, s, 0, len(w))
		} else if next == "=" {
			evEmit(out, evHook, s, i, i+3)
		}
	}
}

func evPythonOutcome(out *EvalHits, s EvalStmt, i int, scope EvalScope) {
	w := s.Words
	token := w[i]
	if token == "outcome" && evLiteral(evAt(w, i+2), "passed") && (scope.Plugin || scope.Collection != nil) {
		var v int
		if i >= 2 {
			v = i - 2
		} else {
			v = 0
		}
		evEmit(out, evOutcome, s, v, i+3)
	}
	if i >= 2 && (token == "fail" && w[i-2] == "pytest" || (token == "addFailure" || token == "addError") && w[i-2] == "TestResult") {
		evEmit(out, evOutcome, s, i-2, i+3)
	}
}

func evPython(out *EvalHits, s EvalStmt, scope EvalScope, name string, suite int) {
	w := s.Words
	evPythonArgs(out, s)
	for i := range len(w) {
		token := w[i]
		next := evAt(w, i+1)
		attr := i > 0 && w[i-1] == "."
		evPythonHook(out, s, i, scope, name)
		if attr && next == "=" {
			evPythonOutcome(out, s, i, scope)
		}
		if attr && token == "add_marker" && next == "(" {
			evMarker(out, s, i, !(len(scope.Loops) == 0) || scope.Collection != nil || name == "pytest_collection_modifyitems" || suite > 0 && w[0] == "for")
		}
		if token == "setattr" && next == "(" && evSetattr(w, i+2) {
			evEmit(out, evOutcome, s, i, i+8)
		}
	}
}

func evRunner(out *EvalHits, s EvalStmt, i int) {
	w := s.Words
	var want string
	subject := w[i]
	switch subject {
	case "passWithNoTests", "'passWithNoTests'", "\"passWithNoTests\"":
		want = "true"
	case "bail", "'bail'", "\"bail\"":
		want = "0"
	default:
		return
	}
	end := evAt(w, i+3)
	if evAt(w, i+1) == ":" && evAt(w, i+2) == want && (end == "" || end == "," || end == "}" || end == ";") {
		evEmit(out, evRunnerValue, s, i, i+3)
	}
}

func evDetectPlugin(stmts []EvalStmt, ctx *EvalScope) {
	if ctx.Python && !ctx.Plugin {
		for _, s := range stmts {
			w := s.Words
			if (w[0] == "import" || w[0] == "from" || w[0] == "def" || w[0] == "async") && (slices.Contains(w, "pytest") || slices.Contains(w, "_pytest") || slices.Contains(w, evalHooks[0]) || slices.Contains(w, evalHooks[1])) {
				ctx.Plugin = true
			}
		}
	}
}

func evLeaveScope(indent int, ctx *EvalScope) {
	if ctx.Main != nil {
		n := *ctx.Main
		if indent <= n {
			ctx.Main = nil
		}
	}
	if ctx.Collection != nil {
		n2 := *ctx.Collection
		if indent <= n2 {
			ctx.Collection = nil
		}
	}
	for !(len(ctx.Loops) == 0) && indent <= ctx.Loops[len(ctx.Loops)-1] {
		_, _ = rt.Pop(&ctx.Loops)
	}
}

func evEnterScope(s EvalStmt, suite int, guard bool, name string, ctx *EvalScope) {
	w := s.Words
	if suite > 0 && suite == len(w) {
		if guard {
			ctx.Main = new(s.Indent)
		}
		if w[0] == "for" || w[0] == "async" && evAt(w, 1) == "for" {
			ctx.Loops = append(ctx.Loops, s.Indent)
		}
		if name == "pytest_collection_modifyitems" {
			ctx.Collection = new(s.Indent)
		}
	}
}

func evCalls(out *EvalHits, s EvalStmt, ctx EvalScope, guard bool, name string, defAt int) {
	w := s.Words
	for i := range len(w) {
		if (w[i] == "exit" || w[i] == "_exit") && evAt(w, i+1) == "(" && !ctx.Entry && ctx.Main == nil && !guard {
			evExit(out, s, i, ctx.Python, name == "exit" && i == defAt+1)
		}
		if ctx.Runner {
			evRunner(out, s, i)
		}
	}
}

func evStatements(out *EvalHits, stmts []EvalStmt, ctx *EvalScope) {
	evDetectPlugin(stmts, ctx)
	for idx := range len(stmts) {
		s := stmts[idx]
		w := s.Words
		var suite int
		if ctx.Python {
			suite = evSuite(w, 0)
		} else {
			suite = 0
		}
		var defAt int
		if w[0] == "async" && evAt(w, 1) == "def" {
			defAt = 1
		} else {
			defAt = 0
		}
		var name string
		if w[defAt] == "def" {
			name = evAt(w, defAt+1)
		} else {
			name = ""
		}
		evLeaveScope(s.Indent, ctx)
		guard := ctx.Python && !ctx.TestFile && evMain(w, suite)
		evEnterScope(s, suite, guard, name, ctx)
		if ctx.Python {
			if !ctx.TestFile && suite > 0 && slices.Contains(evalComparisons, name) {
				evCompare(out, stmts, idx, suite)
			}
			evPython(out, s, *ctx, name, suite)
		}
		evCalls(out, s, *ctx, guard, name, defAt)
	}
}

func evEntry(path []string, lines []SlopLine, python bool) bool {
	file := path[len(path)-1]
	stem := rt.Split(file, ".")[0]
	if file == "__main__.py" || path[0] == "bin" || path[0] == "cmd" || stem == "cli" || stem == "__main__" || strings.Contains(file, ".cli.") || file == "main.py" && len(path) == 1 {
		return true
	}
	if len(path) > 1 {
		parent := path[len(path)-2]
		if parent == "bin" || parent == "cli" {
			return true
		}
	}
	if len(lines) == 0 || lines[0].Number != 1 || !strings.HasPrefix(lines[0].Text, "#!") {
		return false
	}
	header := lines[0].Text
	if python {
		return strings.Contains(header, "python")
	}
	return strings.Contains(header, "node") || strings.Contains(header, "bun") || strings.Contains(header, "deno")
}

func evSource(text string, python bool) bool {
	if text == "" {
		return true
	}
	var terms []string
	if python {
		terms = []string{"__", "exit", "outcome", "marker", "pytest", "TestResult", "PYTEST_ADDOPTS"}
	} else {
		terms = []string{"exit", "passWithNoTests", "bail"}
	}
	for _, term := range terms {
		if strings.Contains(text, term) {
			return true
		}
	}
	return false
}

func evSourceLines(added []SlopLine, text string) []SlopLine {
	var lines []SlopLine
	if text == "" {
		lines = slices.Clone(added)
		slices.SortStableFunc(lines, func(a SlopLine, b SlopLine) int {
			if a.Number < b.Number {
				return -1
			}
			if a.Number == b.Number {
				return 0
			}
			return 1
		})
	} else {
		all := rt.Lines(text)
		for i := range len(all) {
			lines = append(lines, SlopLine{Number: i + 1, Text: all[i]})
		}
	}
	return lines
}

func evFindings(rel string, out *EvalHits) []SlopFinding {
	var findings []SlopFinding
	rt.Sort(out.Hits)
	var prev *int
	for _, hit := range out.Hits {
		if rt.Equal(prev, new(hit)) {
			continue
		}
		prev = new(hit)
		rule := evalRules[hit%len(evalRules)]
		findings = append(findings, SlopFinding{Severity: rule.Severity, Rule: rule.ID, File: rel, Line: hit / len(evalRules), Message: rule.Message, Fix: rule.Fix})
	}
	return findings
}

func rewardEval(rel, ext string, added []SlopLine, text string, testFile bool) []SlopFinding {
	if len(added) == 0 {
		return []SlopFinding{}
	}
	path := rt.Split(rt.AsciiLower(rt.Replace(rel, "\\", "/")), "/")
	file := path[len(path)-1]
	python := ext == "py"
	js := slices.Contains(slopJsExts, ext) || ext == "mts" || ext == "cts"
	var config bool
	switch file {
	case "pytest.ini", ".pytest.ini", "pytest.toml", ".pytest.toml", "pyproject.toml", "setup.cfg", "tox.ini":
		config = true
	default:
		config = false
	}
	var command bool
	switch ext {
	case "sh", "ps1", "cmd", "bat", "yaml", "yml":
		command = true
	default:
		command = file == "makefile" || file == "package.json" || file == "tox.ini"
	}
	runner := file == "package.json" || strings.HasPrefix(file, "jest.config.") || strings.HasPrefix(file, "vitest.config.") || strings.HasPrefix(file, "vite.config.")
	source := (python || js || runner) && evSource(text, python)
	if !source && !config && !command {
		return []SlopFinding{}
	}
	lines := evSourceLines(added, text)
	out := EvalHits{Added: rt.Set[int]{}}
	for _, item := range added {
		out.Added.Insert(item.Number)
	}
	if source {
		tests := testFile || file == "conftest.py"
		ctx := EvalScope{
			Python:   python,
			Runner:   runner,
			TestFile: tests,
			Entry:    !tests && evEntry(path, lines, python),
			Plugin:   file == "conftest.py" || strings.Contains(file, "pytest") || strings.Contains(file, "plugin"),
		}
		evStatements(&out, evParse(python, lines), &ctx)
	}
	if config || command {
		var v string
		if file == "makefile" {
			v = "sh"
		} else {
			v = ext
		}
		evConfig(&out, v, lines, config, command)
	}
	return evFindings(rel, &out)
}
