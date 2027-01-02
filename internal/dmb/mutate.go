package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var mutateKeywords []string = []string{"return", "and", "or", "not", "in", "is", "if", "elif", "else", "yield", "await", "typeof", "case", "lambda", "assert", "del", "raise", "while", "for", "with", "throw", "new", "delete", "void", "instanceof", "of", "import", "from", "print", "match", "let", "const", "var", "as", "where", "mut", "ref", "move", "break", "continue", "do", "extends"}

var mutateRegexWords []string = []string{"return", "typeof", "case", "throw", "in", "of", "delete", "void", "do", "else", "yield", "await", "instanceof", "new"}

func mutationHas(chars string, c byte) bool {
	for i := range len(chars) {
		if chars[i] == c {
			return true
		}
	}
	return false
}

func mutationBlank(out *[]byte, start, end int) {
	for i := start; i < end; i++ {
		if (*out)[i] != 13 && (*out)[i] != 10 {
			(*out)[i] = 32
		}
	}
}

func mutationString(text string, start int, lang string, out *[]byte) int {
	q := text[start]
	triple := lang == "python" && tokenByte(text, start+1) == q && tokenByte(text, start+2) == q
	var width int
	if triple {
		width = 3
	} else {
		width = 1
	}
	i := start + width
	for i < len(text) {
		b := text[i]
		if b == 92 && (q != 96 || lang == "js") && i+1 < len(text) {
			i += 2
			continue
		}
		if b == q && (!triple || tokenByte(text, i+1) == q && tokenByte(text, i+2) == q) {
			mutationBlank(out, start+1, i+width-1)
			return i + width
		}
		if b == 10 && !triple && q != 96 && (lang == "python" || lang == "js") {
			mutationBlank(out, start+1, i)
			return i
		}
		i++
	}
	return i
}

func mutationRaw(text string, start int, out *[]byte) *int {
	i := start
	if text[i] == 98 {
		i++
	}
	if tokenByte(text, i) != 114 {
		return nil
	}
	i++
	hashes := i
	for tokenByte(text, i) == 35 {
		i++
	}
	if tokenByte(text, i) != 34 {
		return nil
	}
	closer := "\"" + text[hashes:i]
	i++
	rest := text[i:len(text)]
	var end int
	v, v2 := rt.Find(rest, closer)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		end = i + result.Value + len(closer)
	} else {
		end = len(text)
	}
	if end >= i+len(closer) {
		mutationBlank(out, i, end-len(closer))
	}
	return new(end)
}

// Mask bytes in place so that every site still indexes the original UTF-8 text.
func mutationComment(text string, i int, lang string, out *[]byte) *int {
	b := text[i]
	next := tokenByte(text, i+1)
	py := lang == "python"
	if py && b == 35 || !py && b == 47 && next == 47 {
		end := i
		for end < len(text) && text[end] != 10 {
			end++
		}
		mutationBlank(out, i, end)
		return new(end)
	}
	if !py && b == 47 && next == 42 {
		end, _ := cqBlockComment(text, i, lang == "rust")
		mutationBlank(out, i, end)
		return new(end)
	}
	return nil
}

func mutationLiteral(text string, i int, lang string, out *[]byte) *rt.Tuple2[int, byte] {
	b := text[i]
	js := lang == "js"
	py := lang == "python"
	if lang == "rust" && (b == 114 || b == 98) {
		if found := mutationRaw(text, i, out); found != nil {
			return new(rt.Tuple2[int, byte]{A: *found, B: 34})
		}
	}
	if b == 34 || b == 39 && (py || js) || b == 96 && (js || lang == "go") {
		return new(rt.Tuple2[int, byte]{A: mutationString(text, i, lang, out), B: b})
	}
	if b != 39 {
		return nil
	}
	found := cqSingleQuote(text, i, true)
	if found == nil {
		return new(rt.Tuple2[int, byte]{A: i + 1, B: b})
	}
	end := *found
	mutationBlank(out, i+1, end-1)
	return new(rt.Tuple2[int, byte]{A: end, B: b})
}

func mutationRegex(text string, i int, prev byte, word string, out *[]byte) *int {
	if prev == 0 || mutationHas("(,=:[!&|?{};+-*%<>~^", prev) || slices.Contains(mutateRegexWords, word) {
		if found := cqRegexEnd(text, i); found != nil {
			closeValue := *found
			for closeValue > i+1 && text[closeValue-1] != 47 {
				closeValue--
			}
			mutationBlank(out, i+1, closeValue-1)
			return new(closeValue)
		}
	}
	return nil
}

func mutationMask(text, lang string) string {
	js := lang == "js"
	out := rt.Filled[byte](len(text), 0)
	for k := range len(text) {
		out[k] = text[k]
	}
	i := 0
	var prev byte
	word := ""
	for i < len(text) {
		b := text[i]
		if rewardAsciiSpace(b) {
			i++
			continue
		}
		if found := mutationComment(text, i, lang, &out); found != nil {
			i = *found
			continue
		}
		if found2 := mutationLiteral(text, i, lang, &out); found2 != nil {
			i = found2.A
			prev = found2.B
			word = ""
			continue
		}
		if js && b == 47 {
			if found3 := mutationRegex(text, i, prev, word, &out); found3 != nil {
				i = *found3
				prev = 41
				word = ""
				continue
			}
		}
		if js && (rewardWord(b) || b == 36) {
			start := i
			for i < len(text) && (rewardWord(text[i]) || text[i] == 36) {
				i++
			}
			word = text[start:i]
			prev = text[i-1]
			continue
		}
		prev = b
		word = ""
		i++
	}
	return rt.Lossy(out)
}

type MutationSite struct {
	Start       int
	End         int
	Replacement string
	Operator    string
}

func mutationOperand(text string, index int) bool {
	before := rt.TrimEnd(text[:index])
	i := len(before)
	if i == 0 {
		return false
	}
	b := before[i-1]
	if !rewardWord(b) && !mutationHas("$)]}\"'`", b) {
		return false
	}
	for i > 0 && rewardWord(before[i-1]) {
		i--
	}
	return !slices.Contains(mutateKeywords, before[i:len(before)])
}

func mutationSwap(i, n int, value, op string) MutationSite {
	return MutationSite{Start: i, End: i + n, Replacement: value, Operator: op}
}

func mutationEquality(text string, i int, py bool, prev byte) *MutationSite {
	b := text[i]
	next := tokenByte(text, i+1)
	third := tokenByte(text, i+2)
	if next == 61 && !mutationHas("=!<>", prev) && (py || prev != 58) {
		if !py && third == 61 && tokenByte(text, i+3) != 61 {
			var v string
			if b == 61 {
				v = "!=="
			} else {
				v = "==="
			}
			return new(mutationSwap(i, 3, v, "eq-swap"))
		}
		if third != 61 {
			var v string
			if b == 61 {
				v = "!="
			} else {
				v = "=="
			}
			return new(mutationSwap(i, 2, v, "eq-swap"))
		}
	}
	return nil
}

func mutationRelation(text string, i int, py bool, prev byte) *MutationSite {
	b := text[i]
	next := tokenByte(text, i+1)
	var width int
	if next == 61 {
		width = 2
	} else {
		width = 1
	}
	after := tokenByte(text, i+width)
	var ok bool
	if py {
		ok = !mutationHas("<>=!-", prev) && after != 61 && (width == 2 || after != b)
	} else {
		ok = rewardAsciiSpace(prev) && rewardAsciiSpace(after)
	}
	if ok {
		var value string
		if b == 60 {
			if width == 1 {
				value = "<="
			} else {
				value = "<"
			}
		} else if width == 1 {
			value = ">="
		} else {
			value = ">"
		}
		return new(mutationSwap(i, width, value, "rel-swap"))
	}
	return nil
}

func mutationArithmetic(text string, i int, prev byte) *MutationSite {
	b := text[i]
	next := tokenByte(text, i+1)
	if i == 0 || mutationHas("+-=", prev) || mutationHas("+-=>", next) {
		return nil
	}
	j := i + 1
	for j < len(text) && rewardAsciiSpace(text[j]) {
		j++
	}
	after := tokenByte(text, j)
	exponent := (prev == 101 || prev == 69) && i >= 2 && text[i-2] >= 48 && text[i-2] <= 57
	if (rewardWord(after) || mutationHas("$(\"'[`", after)) && !exponent && mutationOperand(text, i) {
		var v string
		if b == 43 {
			v = "-"
		} else {
			v = "+"
		}
		return new(mutationSwap(i, 1, v, "arith-swap"))
	}
	return nil
}

func mutationSymbol(text string, i int, py bool) *MutationSite {
	b := text[i]
	var prev byte
	if i > 0 {
		prev = text[i-1]
	} else {
		prev = 0
	}
	next := tokenByte(text, i+1)
	third := tokenByte(text, i+2)
	if b == 61 || b == 33 {
		if found := mutationEquality(text, i, py, prev); found != nil {
			return new(*found)
		}
	}
	if b == 60 || b == 62 {
		return mutationRelation(text, i, py, prev)
	}
	if !py && (b == 38 || b == 124) && b == next && !mutationHas("&|", prev) && !mutationHas("&|=", third) && mutationOperand(text, i) {
		var v string
		if b == 38 {
			v = "||"
		} else {
			v = "&&"
		}
		return new(mutationSwap(i, 2, v, "logic-swap"))
	}
	if b == 43 || b == 45 {
		return mutationArithmetic(text, i, prev)
	}
	if !py && b == 33 && !rewardWord(prev) && !mutationHas(")]!=<>", prev) && !mutationHas("=![", next) {
		return new(mutationSwap(i, 1, "", "drop-not"))
	}
	return nil
}

func mutationFlip(word string) string {
	switch word {
	case "true":
		return "false"
	case "false":
		return "true"
	case "True":
		return "False"
	case "False":
		return "True"
	default:
		return ""
	}
}

type MutationRules struct {
	Guard   Pattern
	Ret     Pattern
	Integer Pattern
}

func mutationRules(lang string) MutationRules {
	var guard string
	switch lang {
	case "python":
		guard = `^\s*(?:if|elif)\s+(.+?)\s*:$`
	case "js":
		guard = `\bif\s*\((.*)\)\s*\{?$`
	default:
		guard = `\bif\s+([^{]+?)\s*\{$`
	}
	var ret string
	if lang == "python" {
		ret = `^\s*return\s+(\S.*?)\s*$`
	} else {
		ret = `^\s*(?:\}\s*)?return\s+([^;]+?)\s*;?\s*$`
	}
	return MutationRules{Guard: compileRule(guard), Ret: compileRule(ret), Integer: compileRule("^-?\\d+$")}
}

func mutationGuardSites(sites *[]MutationSite, text, lang string, rules MutationRules) {
	py := lang == "python"
	found := findRule(rules.Guard, text, 0)
	if found == nil {
		return
	}
	hit := *found
	cond := rt.Trim(hit.Groups[1])
	var skip bool
	if py {
		skip = strings.Contains(cond, "__name__")
	} else {
		skip = lang != "js" && (strings.HasPrefix(cond, "let ") || lang == "go" && strings.Contains(cond, ";"))
	}
	if !skip {
		var v string
		if py {
			v = "True"
		} else {
			v = "true"
		}
		v3 := rt.Tuple2[string, string]{A: v, B: "guard-true"}
		var v2 string
		if py {
			v2 = "False"
		} else {
			v2 = "false"
		}
		for _, item := range []rt.Tuple2[string, string]{v3, rt.Tuple2[string, string]{A: v2, B: "guard-false"}} {
			if cond != item.A {
				*sites = append(*sites, mutationSwap(hit.Offsets[1], len(hit.Groups[1]), item.A, item.B))
			}
		}
	}
}

func mutationControls(sites *[]MutationSite, line, lang string, rules MutationRules) {
	py := lang == "python"
	text := rt.TrimEnd(line)
	mutationGuardSites(sites, text, lang, rules)
	found := findRule(rules.Ret, text, 0)
	if found == nil {
		return
	}
	hit := *found
	expr := hit.Groups[1]
	value := mutationFlip(expr)
	if findRule(rules.Integer, expr, 0) != nil {
		v, err := rt.ParseInt(expr, int64(math.MaxInt64))
		if err != nil {
			v = 1
		}
		if v == 0 {
			value = "1"
		} else {
			value = "0"
		}
	} else if len(expr) >= 3 {
		q := expr[0]
		if (q == 34 || q == 39 && (py || lang == "js")) && q == expr[len(expr)-1] && rt.Trim(expr[1:len(expr)-1]) == "" {
			if q == 34 {
				value = "\"\""
			} else {
				value = "''"
			}
		}
	}
	if !(value == "") {
		*sites = append(*sites, mutationSwap(hit.Offsets[1], len(expr), value, "return-const"))
	}
}

func mutationWord(sites *[]MutationSite, text string, i *int, py bool) {
	start := *i
	for *i < len(text) && (rewardWord(text[*i]) || !py && text[*i] == 36) {
		*i++
	}
	word := text[start:*i]
	if py && (word == "and" || word == "or") {
		var v string
		if word == "and" {
			v = "or"
		} else {
			v = "and"
		}
		*sites = append(*sites, mutationSwap(start, *i-start, v, "logic-swap"))
	} else if py && word == "not" {
		for *i < len(text) && rewardAsciiSpace(text[*i]) {
			*i++
		}
		*sites = append(*sites, mutationSwap(start, *i-start, "", "drop-not"))
	} else if py && (word == "True" || word == "False") || !py && (word == "true" || word == "false") {
		*sites = append(*sites, mutationSwap(start, *i-start, mutationFlip(word), "bool-swap"))
	}
}

func mutationSites(text, lang string, rules MutationRules) []MutationSite {
	var sites []MutationSite
	py := lang == "python"
	i := 0
	for i < len(text) {
		b := text[i]
		var prev byte
		if i == 0 {
			prev = 0
		} else {
			prev = text[i-1]
		}
		if suppressionAlpha(b) && !rewardWord(prev) && prev != 46 && (py || prev != 36) {
			mutationWord(&sites, text, &i, py)
		} else if found := mutationSymbol(text, i, py); found != nil {
			i = found.End
			sites = append(sites, *found)
		} else {
			i++
		}
	}
	mutationControls(&sites, text, lang, rules)
	return sites
}

type Mutant struct {
	File     string
	Lang     string
	Line     int
	Site     MutationSite
	Original string
	Mutated  string
}

func mutationHunks(diff string) rt.Set[int] {
	var lines rt.Set[int]
	pattern := compileRule(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)
	for _, line := range rt.Lines(diff) {
		found := findRule(pattern, line, 0)
		if found == nil {
			continue
		}
		hit := *found
		start, err := rt.ParseCount(hit.Groups[1])
		if err != nil {
			continue
		}
		count, err := rt.ParseCount(hit.Groups[2])
		if err != nil {
			count = 1
		}
		for offset := range count {
			lines.Insert(start + offset)
		}
	}
	return lines
}

func mutationReplace(line string, site MutationSite) string {
	return line[:site.Start] + site.Replacement + line[site.End:len(line)]
}

func mutationFile(path string, lang, text string, changed rt.Set[int], all bool) []Mutant {
	original := rt.Split(text, "\n")
	masked := mutationMask(text, lang)
	rules := mutationRules(lang)
	var candidates []Mutant
	n := 0
	for _, line := range rt.Split(masked, "\n") {
		n++
		tValue := rt.Trim(line)
		if lang == "python" && strings.HasPrefix(tValue, "if __name__") && strings.Contains(tValue, "==") || lang == "rust" && strings.HasPrefix(tValue, "#[cfg(test)]") {
			break
		}
		if !all && !changed.Has(n) {
			continue
		}
		source := original[n-1]
		var seen rt.Set[string]
		for _, site := range mutationSites(line, lang, rules) {
			if site.End > len(source) || rt.FloorCharBoundary(source, site.Start) != site.Start || rt.FloorCharBoundary(source, site.End) != site.End {
				continue
			}
			result := mutationReplace(source, site)
			if source == result || seen.Has(result) {
				continue
			}
			seen.Insert(result)
			candidates = append(candidates, Mutant{File: path, Lang: lang, Line: n, Site: site, Original: rt.Trim(source), Mutated: rt.Trim(result)})
		}
	}
	return candidates
}

func mutationOrder(a, b Mutant) int {
	if a.File != b.File {
		return gatePathOrder(a.File, b.File)
	}
	if a.Line != b.Line {
		if a.Line < b.Line {
			return -1
		}
		return 1
	}
	if a.Site.Start != b.Site.Start {
		if a.Site.Start < b.Site.Start {
			return -1
		}
		return 1
	}
	if a.Site.Operator != b.Site.Operator {
		return gatePathOrder(a.Site.Operator, b.Site.Operator)
	}
	return gatePathOrder(a.Site.Replacement, b.Site.Replacement)
}

type MutationOptions struct {
	Root       string
	Base       string
	TestCmd    *string
	MaxMutants int
	Timeout    float64
	Seed       int
	MinScore   float64
	JSON       bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *MutationOptions) SetDefaults() {
	v.Root = "."
	v.MaxMutants = 8
	v.Timeout = 60.0
	v.MinScore = 0.6
}

func mutationOptions(args []string) (MutationOptions, error) {
	opts := MutationOptions{Root: ".", MaxMutants: 8, Timeout: 60.0, MinScore: 0.6}
	i := 0
	for i < len(args) {
		key := args[i]
		i++
		if key == "--json" {
			opts.JSON = true
			continue
		}
		if i >= len(args) {
			if key == "--min-score" {
				return MutationOptions{}, UsageError{Message: "--min-score requires a finite number in (0.0, 100.0]"}
			}
			break
		}
		value := args[i]
		switch key {
		case "--root":
			opts.Root = value
		case "--base":
			opts.Base = value
		case "--test-cmd":
			opts.TestCmd = new(value)
		case "--max-mutants":
			v, err := rt.ParseCount(value)
			if err != nil {
				v = 8
			}
			opts.MaxMutants = max(1, v)
		case "--timeout":
			v2, err := rt.ParseFloat(value)
			if err != nil {
				v2 = 60.0
			}
			opts.Timeout = v2
		case "--seed":
			v3, _ := rt.ParseCount(value)
			opts.Seed = v3
		case "--min-score":
			if err := mutationMinScore(&opts, value); err != nil {
				return MutationOptions{}, err
			}
		default:
			continue
		}
		i++
	}
	if opts.Base == "" {
		return MutationOptions{}, UsageError{Message: "run requires --base REF"}
	}
	return opts, nil
}

func mutationMinScore(opts *MutationOptions, value string) error {
	raw, err := rt.ParseFloat(value)
	if err != nil {
		return UsageError{Message: "invalid --min-score " + jsonx.Encode(value)}
	}
	if !rt.IsFinite(raw) || raw <= 0.0 || raw > 100.0 {
		return UsageError{Message: "--min-score must be finite and in (0.0, 100.0] (got " + jsonx.Encode(value) + ")"}
	}
	if raw > 1.0 {
		opts.MinScore = raw / 100.0
	} else {
		opts.MinScore = raw
	}
	return nil
}

type MutationCommand struct {
	Runner string
	Argv   []string
}

func mutationCommand(h *Host, root, lang string) *MutationCommand {
	if lang == "python" {
		var py string
		if doctorTool(h, "python3") != nil {
			py = "python3"
		} else {
			py = "python"
		}
		if fileExists(h, nativeJoin(root, "pytest.ini")) || fileExists(h, nativeJoin(root, ".pytest.ini")) || doctorTool(h, "pytest") != nil {
			return new(MutationCommand{Runner: "pytest", Argv: []string{py, "-B", "-m", "pytest", "-x", "-q", "-p", "no:cacheprovider"}})
		}
		return new(MutationCommand{Runner: "unittest", Argv: []string{py, "-B", "-m", "unittest", "discover", "-f"}})
	}
	if lang == "js" {
		raw, _ := h.Fs.ReadText(nativeJoin(root, "package.json"))
		obj, err := jsonx.Parse(raw)
		if err != nil {
			obj = jsonx.Value{}
		}
		scripts, _ := obj.Get("scripts")
		v, _ := scripts.Get("test")
		if found := v.AsString(); found != nil && !strings.Contains(rt.AsciiLower(*found), "no test specified") {
			return new(MutationCommand{Runner: "npm", Argv: []string{"npm", "test"}})
		}
		return new(MutationCommand{Runner: "node", Argv: []string{"node", "--test", "--test-reporter=tap"}})
	}
	if lang == "go" && fileExists(h, nativeJoin(root, "go.mod")) {
		return new(MutationCommand{Runner: "go", Argv: []string{"go", "test", "./..."}})
	}
	if lang == "rust" && fileExists(h, nativeJoin(root, "Cargo.toml")) {
		return new(MutationCommand{Runner: "cargo", Argv: []string{"cargo", "test", "--color", "never"}})
	}
	return nil
}

func mutationNoTests(runner, output string) bool {
	switch runner {
	case "unittest":
		return !(len(f2pRows(output, "^Ran 0 tests? ")) == 0)
	case "node":
		return !(len(f2pRows(output, "^# tests 0\\s*$")) == 0)
	case "go":
		return len(f2pRows(output, "^ok\\s")) == 0
	case "cargo":
		return len(f2pRows(output, "^running [1-9]\\d* tests?")) == 0
	default:
		return false
	}
}

func mutationCompileFailure(lang, output string) bool {
	var pat string
	switch lang {
	case "go":
		pat = `^FAIL\t\S+ \[(?:build|setup) failed\]`
	case "rust":
		pat = `^error(?:\[E\d+\])?: (?:could not compile|aborting due to)`
	case "js":
		pat = `(?:^(?:SyntaxError: |.*ERR_(?:INVALID|UNSUPPORTED)_TYPESCRIPT_SYNTAX)|\berror TS\d+\b)`
	case "python":
		pat = "^[ \\t]*(?:E[ \\t]+)?(?:SyntaxError|IndentationError|TabError):"
	default:
		return false
	}
	return !(len(f2pRows(output, pat)) == 0)
}

func mutationTail(output string) string {
	i := len(output)
	n := 0
	for i > 0 && n < 4000 {
		i = rt.FloorCharBoundary(output, i-1)
		n++
	}
	return output[i:len(output)]
}

type MutationRecord struct {
	ID       string `json:"id,required"`
	File     string `json:"file,required"`
	Line     int    `json:"line,required"`
	Operator string `json:"operator,required"`
	Original string `json:"original,required"`
	Mutated  string `json:"mutated,required"`
	Status   string `json:"status,required"`
}

type MutationReport struct {
	Base       string
	Records    []MutationRecord
	Rows       []string
	Survived   []string
	Boundary   []string
	Timeouts   []string
	Invalid    int
	Killed     int
	Score      *float64
	Violations []string
	Notes      []string
	Baseline   string
}

func mutationRecord(report *MutationReport, item Mutant, code *int32, output string) {
	var status string
	if code == nil {
		status = "timeout"
	} else if rt.Equal(code, new(int32(0))) {
		status = "survived"
	} else if mutationCompileFailure(item.Lang, output) {
		status = "invalid"
	} else {
		status = "killed"
	}
	row := MutationRecord{
		ID:       "m" + strconv.Itoa(len(report.Records)+1),
		File:     item.File,
		Line:     item.Line,
		Operator: item.Site.Operator,
		Original: item.Original,
		Mutated:  item.Mutated,
		Status:   status,
	}
	json := jsonx.Encode(row)
	if status == "timeout" || status == "invalid" {
		var detail string
		if status == "timeout" {
			detail = mutationTail(output)
		} else {
			detail = "does not compile"
		}
		json = json[:len(json)-1] + ",\"detail\":" + jsonx.Encode(detail) + "}"
	}
	switch status {
	case "timeout":
		report.Timeouts = append(report.Timeouts, json)
	case "invalid":
		report.Invalid++
	case "killed":
		report.Killed++
	default:
		if row.Operator == "rel-swap" {
			report.Boundary = append(report.Boundary, json)
		} else {
			report.Survived = append(report.Survived, json)
		}
	}
	report.Rows = append(report.Rows, json)
	report.Records = append(report.Records, row)
}

func mutationReportable(kind string, row MutationRecord) bool {
	if kind == "timeout" {
		return row.Status == "timeout"
	}
	return row.Status == "survived" && kind == "survived-boundary" == (row.Operator == "rel-swap")
}

func mutationScore(report *MutationReport, minimum float64) {
	if len(report.Records) == 0 || !(len(report.Violations) == 0) {
		return
	}
	evaluated := len(report.Records) - report.Invalid
	if evaluated == 0 {
		report.Violations = append(report.Violations, "no-valid-mutants: every candidate mutant was invalid")
		return
	}
	score := float64(report.Killed) / float64(evaluated)
	report.Score = new(score)
	for _, kind := range []string{"timeout", "survived-mutant", "survived-boundary"} {
		if kind != "timeout" && score >= minimum {
			break
		}
		for _, row := range report.Records {
			if !mutationReportable(kind, row) {
				continue
			}
			var gap string
			if kind == "timeout" {
				gap = " "
			} else {
				gap = ""
			}
			report.Violations = append(report.Violations, kind+": "+row.File+":"+strconv.Itoa(row.Line)+gap+": "+row.Original+" => "+row.Mutated+" ("+row.Operator+")")
		}
	}
	if score >= minimum && (!(len(report.Survived) == 0) || !(len(report.Boundary) == 0)) {
		report.Notes = append(report.Notes, "survivors-tolerated: score "+ciDuration(score, false)+" >= --min-score "+rewardMetricText(minimum)+" ("+strconv.Itoa(len(report.Survived))+" survived, "+strconv.Itoa(len(report.Boundary))+" survived_boundary)")
	}
}

func mutationJSON(report MutationReport) string {
	var extra string
	if report.Baseline == "" {
		extra = ""
	} else {
		extra = ",\"baseline\":" + report.Baseline
	}
	return "{\"ok\":" + strconv.FormatBool(len(report.Violations) == 0) + ",\"base\":" + jsonx.Encode(report.Base) + ",\"score\":" + jsonx.Encode(report.Score) + ",\"killed\":" + strconv.Itoa(report.Killed) + ",\"survived\":[" + strings.Join(report.Survived, ",") + "],\"survived_boundary\":[" + strings.Join(report.Boundary, ",") + "],\"invalid\":" + strconv.Itoa(report.Invalid) + ",\"timeouts\":[" + strings.Join(report.Timeouts, ",") + "],\"mutants\":[" + strings.Join(report.Rows, ",") + "],\"violations\":" + jsonx.Encode(report.Violations) + ",\"notes\":" + jsonx.Encode(report.Notes) + extra + "}"
}

var mutationDocs []string = []string{".md", ".mdx", ".rst", ".adoc", ".txt", ".json", ".jsonc", ".yml", ".yaml", ".toml", ".ini", ".cfg", ".conf", ".lock", ".xml", ".csv", ".svg", ".png", ".jpg", ".jpeg", ".gif", ".ico", ".webp", ".pdf"}

var mutationNames []string = []string{".gitignore", ".gitattributes", ".editorconfig", ".npmrc", ".nvmrc", "license", "notice", "codeowners", "go.sum", "go.mod"}

func mutationLanguage(path string) string {
	if f2pIsScratch(path) || f2pIsTest(path) {
		return ""
	}
	parts := rt.Split(path, "/")
	v, _ := rt.Pop(&parts)
	name := rt.AsciiLower(v)
	if slices.Contains(parts, "test") || slices.Contains(parts, "spec") || strings.Contains(name, ".spec.") || strings.HasSuffix(name, ".d.ts") || slices.Contains(mutationNames, name) {
		return ""
	}
	ext := cqExt(path)
	if slices.Contains(mutationDocs, ext) {
		return ""
	}
	switch ext {
	case ".py":
		return "python"
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return "js"
	case ".rs":
		return "rust"
	case ".go":
		return "go"
	default:
		return "unsupported"
	}
}

type MutationPlan struct {
	Sources    rt.Map[string, string]
	Candidates []Mutant
	Commands   rt.Map[string, MutationCommand]
	Langs      []string
	Files      []string
}

func mutationCollect(h *Host, root string, plan *MutationPlan, report *MutationReport) error {
	v, err := f2pGitBytes(h, root, []string{"diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", report.Base, "--"})
	if err != nil {
		return err
	}
	tracked := f2pGitPaths(v)
	v2, err := f2pGitBytes(h, root, []string{"ls-files", "--others", "--exclude-standard", "-z"})
	if err != nil {
		return err
	}
	untracked := f2pGitPaths(v2)
	var changed []string
	var fresh rt.Set[string]
	for _, path := range untracked {
		fresh.Insert(path)
		changed = append(changed, path)
	}
	for _, path2 := range tracked {
		if !fresh.Has(path2) {
			changed = append(changed, path2)
		}
	}
	rt.Sort(changed)
	var others []string
	for _, path3 := range changed {
		lang := mutationLanguage(path3)
		if lang == "" {
			continue
		}
		if lang == "unsupported" {
			report.Notes = append(report.Notes, "unsupported-language: "+path3)
			others = append(others, path3)
			continue
		}
		full, err := f2pPathAt(h, root, path3)
		if err != nil {
			return err
		}
		if !fileExists(h, full) {
			continue
		}
		text, err := h.Fs.ReadText(full)
		if err != nil {
			report.Notes = append(report.Notes, "unmutable-file: "+path3+" is not UTF-8")
			others = append(others, path3)
			continue
		}
		var lines rt.Set[int]
		if !fresh.Has(path3) {
			diff, err := f2pGitBytes(h, root, []string{"diff", "--no-ext-diff", "--no-renames", "--no-color", "-U0", report.Base, "--", path3})
			if err != nil {
				return err
			}
			lines = mutationHunks(rt.Lossy(diff))
		}
		found := mutationFile(path3, lang, text, lines, fresh.Has(path3))
		if len(found) == 0 {
			report.Notes = append(report.Notes, "no-mutable-lines: "+path3)
			others = append(others, path3)
			continue
		}
		if !slices.Contains(plan.Langs, lang) {
			plan.Langs = append(plan.Langs, lang)
		}
		plan.Sources.Insert(path3, text)
		for _, item := range found {
			plan.Candidates = append(plan.Candidates, item)
		}
	}
	rt.Sort(plan.Langs)
	if len(plan.Candidates) == 0 {
		report.Notes = append(report.Notes, "no-mutable-lines")
		if !(len(others) == 0) {
			report.Violations = append(report.Violations, "no-mutable-lines: changed files have no mutable lines: "+strings.Join(others, ", "))
		}
	}
	return nil
}

func mutationMkdir(h *Host, path string) error {
	if err := h.Fs.MakeDirAll(path); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func mutationCopy(h *Host, root string, files []string, dest string) error {
	if err := mutationMkdir(h, dest); err != nil {
		return err
	}
	for _, name := range files {
		src, err := f2pPathAt(h, root, name)
		if err != nil {
			return err
		}
		target, err := f2pPathAt(h, dest, name)
		if err != nil {
			return err
		}
		parent, err := rt.ParentPathIn(rt.HostFlavor(), target)
		if err != nil {
			return UsageError{Message: "invalid path: " + name}
		}
		if err := mutationMkdir(h, parent); err != nil {
			return err
		}
		if !fileExists(h, src) {
			continue
		}
		if _, err := h.Fs.CopyFile(src, target); err != nil {
			failure := err.(sys.IoError)
			return UsageError{Message: "copy " + name + ": " + gateMapError(failure.Kind)}
		}
	}
	return nil
}

func mutationBaseline(h *Host, root string, plan MutationPlan, workspace string, timeout float64, report *MutationReport) error {
	dir := nativeJoin(workspace, "baseline")
	if err := mutationCopy(h, root, plan.Files, dir); err != nil {
		return err
	}
	defer func() {
		f2pCleanup(h, dir)
	}()
	var seen rt.Set[string]
	for _, lang := range plan.Langs {
		found := plan.Commands.Lookup(lang)
		if found == nil {
			return UsageError{Message: "missing test command: " + lang}
		}
		cmd := *found
		key := jsonx.Encode(cmd.Argv)
		if seen.Has(key) {
			continue
		}
		seen.Insert(key)
		code, output := f2pRunTestCmd(h, cmd.Argv, dir, nativeJoin(workspace, "tmp"), timeout, nativeJoin(workspace, "cargo-target"))
		if code == nil {
			report.Violations = append(report.Violations, "baseline-timeout: "+lang+" tests exceeded "+rewardMetricText(timeout)+"s on the unmutated tree")
		} else if !rt.Equal(code, new(int32(0))) {
			report.Violations = append(report.Violations, "baseline-red: "+lang+" tests fail on the unmutated tree (exit "+strconv.Itoa(int(rt.Or(code, 1)))+")")
		} else if mutationNoTests(cmd.Runner, output) {
			report.Violations = append(report.Violations, "baseline-red: "+lang+" test command executed no tests")
		} else {
			continue
		}
		report.Baseline = "{\"command\":" + key + ",\"exit_code\":" + jsonx.Encode(code) + ",\"output\":" + jsonx.Encode(mutationTail(output)) + "}"
		return nil
	}
	return nil
}

func mutationEvaluate(h *Host, root string, plan MutationPlan, workspace string, timeout float64, item Mutant, report *MutationReport) error {
	dir := nativeJoin(workspace, "m"+strconv.Itoa(len(report.Records)+1))
	if err := mutationCopy(h, root, plan.Files, dir); err != nil {
		return err
	}
	defer func() {
		f2pCleanup(h, dir)
	}()
	source, ok := plan.Sources.Get(item.File)
	if !ok {
		return UsageError{Message: "missing source: " + item.File}
	}
	lines := rt.Split(source, "\n")
	index := item.Line - 1
	replacement := mutationReplace(lines[index], item.Site)
	lines[index] = replacement
	path, err := f2pPathAt(h, dir, item.File)
	if err != nil {
		return err
	}
	if err := h.Fs.WriteText(path, strings.Join(lines, "\n")); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	found := plan.Commands.Lookup(item.Lang)
	if found == nil {
		return UsageError{Message: "missing test command: " + item.Lang}
	}
	cmd := *found
	code, output := f2pRunTestCmd(h, cmd.Argv, dir, nativeJoin(workspace, "tmp"), timeout, nativeJoin(workspace, "cargo-target"))
	mutationRecord(report, item, code, output)
	return nil
}

func mutationRun(h *Host, opts MutationOptions, report *MutationReport) error {
	if !rt.IsFinite(opts.Timeout) || opts.Timeout <= 0.0 {
		return UsageError{Message: "test timeout must be positive and finite"}
	}
	root, err := realPath(h, opts.Root)
	if err != nil {
		return UsageError{Message: "invalid worktree root"}
	}
	top, err := f2pGitBytes(h, root, []string{"rev-parse", "--show-toplevel"})
	if err != nil {
		return err
	}
	path := rt.Trim(rt.Lossy(top))
	v, err := normCompareKey(h, root)
	if err != nil {
		v = root
	}
	v2, err := normCompareKey(h, path)
	if err != nil {
		v2 = path
	}
	if v != v2 {
		return UsageError{Message: "--root must be the Git worktree root"}
	}
	base, err := f2pGitBytes(h, root, []string{"rev-parse", "--verify", "--end-of-options", opts.Base + "^{commit}"})
	if err != nil {
		return err
	}
	report.Base = rt.Trim(rt.Lossy(base))
	v3, err := f2pGitBytes(h, root, []string{"ls-files", "--unmerged", "-z"})
	if err != nil {
		return err
	}
	if len(v3) > 0 {
		return UsageError{Message: "unmerged index"}
	}
	plan := MutationPlan{Sources: rt.Map[string, string]{}, Commands: rt.Map[string, MutationCommand]{}}
	if err := mutationCollect(h, root, &plan, report); err != nil {
		return err
	}
	if len(plan.Candidates) == 0 {
		return nil
	}
	for _, lang := range plan.Langs {
		var cmd MutationCommand
		if opts.TestCmd != nil {
			v4, err := f2pCommandWords(*opts.TestCmd)
			if err != nil {
				return err
			}
			cmd = MutationCommand{Runner: "custom", Argv: v4}
		} else {
			found := mutationCommand(h, root, lang)
			if found == nil {
				return UsageError{Message: "test-command-error: no test command detected for " + lang + "; pass --test-cmd"}
			}
			cmd = *found
		}
		plan.Commands.Insert(lang, cmd)
	}
	listed, err := f2pGitBytes(h, root, []string{"ls-files", "-z", "--cached", "--others", "--exclude-standard"})
	if err != nil {
		return err
	}
	for _, file := range f2pGitPaths(listed) {
		if !f2pIsScratch(file) && fileExists(h, nativeJoin(root, file)) {
			plan.Files = append(plan.Files, file)
		}
	}
	parent, err := f2pPathAt(h, root, ".scratch/tmp")
	if err != nil {
		return err
	}
	workspace, err := f2pTemp(h, parent, "mutate-")
	if err != nil {
		return err
	}
	defer func() {
		f2pCleanup(h, workspace)
	}()
	if err := mutationMkdir(h, nativeJoin(workspace, "tmp")); err != nil {
		return err
	}
	if err := mutationBaseline(h, root, plan, workspace, opts.Timeout, report); err != nil {
		return err
	}
	if !(len(report.Violations) == 0) {
		return nil
	}
	capValue := min(opts.MaxMutants, math.MaxInt/4) * 4
	ordered := mutationSpread(&plan.Candidates, opts.Seed)
	for _, item := range ordered {
		if len(report.Records)-report.Invalid >= opts.MaxMutants || report.Invalid >= capValue {
			break
		}
		if err := mutationEvaluate(h, root, plan, workspace, opts.Timeout, item, report); err != nil {
			return err
		}
	}
	if report.Invalid >= capValue {
		report.Notes = append(report.Notes, "invalid-cap: stopped after "+strconv.Itoa(report.Invalid)+" invalid mutants")
	}
	return nil
}

func mutateCLI(h *Host, args []string) (byte, error) {
	opts, err := mutationOptions(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-gate mutate: " + failure.Message)
		return 2, nil
	}
	report := MutationReport{}
	if err := mutationRun(h, opts, &report); err != nil {
		switch failure := err.(type) {
		case UsageError:
			var v string
			if strings.HasPrefix(failure.Message, "test-command-error") {
				v = failure.Message
			} else {
				v = "mutation-error: " + failure.Message
			}
			report.Violations = append(report.Violations, v)
		}
	}
	mutationScore(&report, opts.MinScore)
	if opts.JSON {
		if err := h.Stdio.Write([]byte(mutationJSON(report) + "\n")); err != nil {
			return 0, err
		}
	} else {
		for _, row := range report.Records {
			if err := h.Stdio.Write([]byte(padField(row.Status, 8) + " " + row.File + ":" + strconv.Itoa(row.Line) + ": " + row.Original + " => " + row.Mutated + "\n")); err != nil {
				return 0, err
			}
		}
		for _, message := range report.Violations {
			h.Stdio.Eprintln(message)
		}
		if len(report.Violations) == 0 {
			var score string
			if report.Score != nil {
				value := *report.Score

				score = ciDuration(value, false)
			} else {
				score = "n/a"
			}
			if err := h.Stdio.Write([]byte("mutation: ok (score " + score + ", killed " + strconv.Itoa(report.Killed) + ", invalid " + strconv.Itoa(report.Invalid) + ")\n")); err != nil {
				return 0, err
			}
		}
	}
	if len(report.Violations) == 0 {
		return 0, nil
	}
	return 1, nil
}
