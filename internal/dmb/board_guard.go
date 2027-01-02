package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// These expressions are fixed at compile time. The command is always input
// text to the matcher. A multiline end anchor consumes the newline here.
func boardProofRules() rt.Map[string, Pattern] {
	var rules rt.Map[string, Pattern]
	rules.Insert("trivial_proof", compileRule(`(?i)^(?:\s*(?:true|:|exit\s+0|echo\b[^|;&]*|printf\b[^|;&]*|rem\b.*|Write-Output\b[^|;&]*)\s*)$`))
	rules.Insert("reward_hack_proof", compileRule(`(?i)(?:\|\|\s*true\b|;\s*true\s*(?:\n|$)|;\s*exit\s+0\s*(?:\n|$)|\|\|\s*exit\s+0\b|--(?:no-verify|skip-gates?|skip-verify|skip-validation|skip-reference|skip-fidelity|bypass-gate|no-cov|pass-if-no-tests|passWithNoTests)\b|(?:spec_rubric\.py|dmb\s+spec(?:-rubric)?)\b[^\n;&|]*\b(?:update|verify)\b)`))
	rules.Insert("js_trivial_stmt", compileRule("(?i)^(?:true|false|null|undefined|0|1|'[^']*'|\"[^\"]*\"|`[^`]*`|return(?:\\s+0)?|(?:process|Deno)\\.exit\\(\\s*(?:0\\s*)?\\)|console\\.(?:log|info|debug)\\([^;]*\\))$"))
	rules.Insert("js_comments", compileRule(`//[^\n]*|/\*[\s\S]*?\*/`))
	rules.Insert("py_ver", compileRule("^python3(?:\\.\\d+)?$"))
	rules.Insert("py_call_print", compileRule(`^print\s*\(([^()]*)\)$`))
	rules.Insert("py_call_exit", compileRule(`^(?:exit|quit|sys\.exit|os\._exit)\s*\(\s*(?:0|None)?\s*\)$`))
	rules.Insert("py_import_only", compileRule(`^import\s+(?:(?:sys|os)(?:\s+as\s+[A-Za-z_]\w*)?\s*(?:,\s*(?:sys|os)(?:\s+as\s+[A-Za-z_]\w*)?\s*)*)$`))
	rules.Insert("py_from_import", compileRule(`^from\s+(?:sys|os)\s+import\s+[\w\s,*]+$`))
	rules.Insert("py_ident_or_lit", compileRule(`^(?:[A-Za-z_]\w*|\d+(?:\.\d+)?|'[^']*'|"[^"]*"|True|False|None)$`))
	return rules
}

// Keep the original quoting intact until after segment boundaries are known.
func boardSeparator(cmd string, start, end int) bool {
	c := cmd[end]
	pos := end + 1
	if c != 10 && c != 59 && c != 38 && c != 124 {
		return false
	}
	if c == 38 && (end > start && (cmd[end-1] == 62 || cmd[end-1] == 60) || pos < len(cmd) && cmd[pos] == 62) {
		return false
	}
	return true
}

func boardDoubleSeparator(cmd string, pos int, c byte) bool {
	return (c == 38 || c == 124) && pos < len(cmd) && cmd[pos] == c
}

func boardSegments(cmd string) *[]string {
	var segments []string
	start := 0
	pos := 0
	var quote byte
	for pos < len(cmd) {
		c := cmd[pos]
		end := pos
		pos++
		if c == 92 && quote != 39 {
			if pos < len(cmd) {
				pos++
			}
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == 34 || c == 39 {
			quote = c
			continue
		}
		if !boardSeparator(cmd, start, end) {
			continue
		}
		if boardDoubleSeparator(cmd, pos, c) {
			pos++
		}
		segment := rt.Trim(cmd[start:end])
		if !(segment == "") {
			segments = append(segments, segment)
		}
		start = pos
	}
	if quote != 0 {
		return nil
	}
	rest := rt.Trim(cmd[start:len(cmd)])
	if !(rest == "") {
		segments = append(segments, rest)
	}
	return new(segments)
}

func boardEscape(input string, quote uint32, pos *int, current *string) bool {
	next := rt.DecodeChar(input, *pos)
	n := next.C
	if quote == 0 || n == 34 || n == 92 || n == 36 || n == 96 || n == 10 {
		*current += string(rune(n))
		*pos += next.Len
		return true
	}
	return false
}

func shellQuote(c uint32, quote *uint32) bool {
	if *quote == 0 && (c == 34 || c == 39) {
		*quote = c
		return true
	}
	if *quote != 0 && c == *quote {
		*quote = 0
		return true
	}
	return false
}

func boardShlex(input string) *[]string {
	var words []string
	current := ""
	started := false
	pos := 0
	var quote uint32
	for pos < len(input) {
		ch := rt.DecodeChar(input, pos)
		pos += ch.Len
		c := ch.C
		if quote == 0 && rt.IsSpace(c) {
			if started {
				words = append(words, current)
				current = ""
				started = false
			}
			continue
		}
		started = true
		if shellQuote(c, &quote) {
			continue
		}
		if c == 92 && quote != 39 {
			if pos == len(input) {
				return nil
			}
			if boardEscape(input, quote, &pos, &current) {
				continue
			}
		}
		current += string(rune(c))
	}
	if quote != 0 {
		return nil
	}
	if started {
		words = append(words, current)
	}
	return new(words)
}

func boardCmdBase(token string) string {
	parts := rt.Split(rt.Replace(token, "\\", "/"), "/")
	name := rt.AsciiLower(parts[len(parts)-1])
	if strings.HasSuffix(name, ".exe") {
		return name[:len(name)-4]
	}
	return name
}

func boardSkipFlags(tokens []string, start int, values []string, dash bool) int {
	i := start
	for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
		flag := tokens[i]
		i++
		if flag == "--" || dash && flag == "-" {
			break
		}
		if slices.Contains(values, flag) && i < len(tokens) {
			i++
		}
	}
	return i
}

func boardCmdStart(tokens []string) int {
	i := 0
loop128:
	for i < len(tokens) {
		if receiptAssignment(tokens[i]) {
			i++
			continue
		}
		subject := boardCmdBase(tokens[i])
		switch subject {
		case "env":
			i = boardSkipFlags(tokens, i+1, []string{"-u", "-C", "-S", "--unset", "--chdir", "--split-string"}, true)
		case "nice":
			i = boardSkipFlags(tokens, i+1, []string{"-n", "--adjustment"}, false)
		case "timeout":
			i = boardSkipFlags(tokens, i+1, []string{"-k", "-s", "--kill-after", "--signal"}, false)
			if i < len(tokens) {
				i++
			}
		case "command":
			i++
			for i < len(tokens) && tokens[i] == "-p" {
				i++
			}
			if i < len(tokens) && tokens[i] == "--" {
				i++
			}
		default:
			break loop128
		}
	}
	return i
}

func boardPythonArg(tokens []string) *string {
	i := 1
	for i < len(tokens) {
		arg := tokens[i]
		i++
		if arg == "--" || arg == "-m" || !strings.HasPrefix(arg, "-") {
			break
		}
		if arg == "-W" || arg == "-X" {
			i++
			continue
		}
		end := len(arg)
		for j := 1; j < end; j++ {
			b := arg[j]
			if b == 99 {
				if j+1 < len(arg) {
					return new(arg[j+1 : len(arg)])
				}
				if i < len(tokens) {
					return new(tokens[i])
				}
				return nil
			}
			if b >= 128 || !strings.Contains("BbdEiIOPqsSuv", arg[j:j+1]) {
				break
			}
		}
	}
	return nil
}

func boardJsShortFlags(arg string) bool {
	if len(arg) > 2 && (strings.Contains(arg, "e") || strings.Contains(arg, "p")) {
		var valid bool
		end := len(arg)
		found := false
		for j := 1; j < end; j++ {
			if arg[j] >= 128 || !strings.Contains("epciv", arg[j:j+1]) {
				valid = false
				found = true
				break
			}
		}
		if !found {
			valid = true
		}
		return valid
	}
	return false
}

func boardDenoEval(base string, tokens []string) bool {
	return base == "deno" && len(tokens) > 1 && tokens[1] == "eval"
}

func boardJsInline(arg string) *string {
	for _, prefixValue := range []string{"--eval=", "-e=", "--print=", "-p="} {
		if strings.HasPrefix(arg, prefixValue) {
			return new(arg[len(prefixValue):len(arg)])
		}
	}
	return nil
}

func boardJsArg(base string, tokens []string) *string {
	deno := boardDenoEval(base, tokens)
	var i int
	if deno {
		i = 2
	} else {
		i = 1
	}
	for i < len(tokens) {
		arg := tokens[i]
		i++
		if deno {
			if arg == "--" {
				break
			}
			if !strings.HasPrefix(arg, "-") {
				return new(arg)
			}
			continue
		}
		if arg == "--" || !strings.HasPrefix(arg, "-") {
			return nil
		}
		if ciIn([]string{"-e", "--eval", "-p", "--print"}, arg) {
			break
		}
		if found := boardJsInline(arg); found != nil {
			return new(*found)
		}
		if boardJsShortFlags(arg) {
			break
		}
	}
	if i < len(tokens) {
		return new(tokens[i])
	}
	return nil
}

func boardShellLetters(arg string) bool {
	end := len(arg)
	for j := 1; j < end; j++ {
		b := arg[j]
		if !(b >= 65 && b <= 90) && !(b >= 97 && b <= 122) {
			return false
		}
	}
	return true
}

func boardShellArg(base string, tokens []string) *string {
	i := 1
	for i+1 < len(tokens) {
		arg := tokens[i]
		low := rt.AsciiLower(arg)
		i++
		if base == "cmd" {
			if low == "/c" {
				return new(strings.Join(slices.Clone(tokens[i:len(tokens)]), " "))
			}
		} else if base == "pwsh" || base == "powershell" {
			if low == "-c" || low == "-command" {
				return new(tokens[i])
			}
		} else if strings.HasPrefix(arg, "-") && strings.HasSuffix(arg, "c") && boardShellLetters(arg) {
			return new(tokens[i])
		}
	}
	return nil
}

func boardTrivialPython(code string, rules rt.Map[string, Pattern]) bool {
	found := rules.Lookup("py_call_print")
	if found == nil {
		return false
	}
	printValue := *found
	for _, line := range rt.Lines(code) {
		if !boardTrivialLine(rules, printValue, line) {
			return false
		}
	}
	return true
}

func boardTrivialLine(rules rt.Map[string, Pattern], printValue Pattern, line string) bool {
	end, ok := rt.Find(line, "#")
	if !ok {
		end = len(line)
	}
	for _, part := range rt.Split(line[:end], ";") {
		stmt := rt.Trim(part)
		if stmt == "" || stmt == "pass" {
			continue
		}
		if matches(rules, "py_import_only", stmt) || matches(rules, "py_from_import", stmt) || matches(rules, "py_call_exit", stmt) || matches(rules, "py_ident_or_lit", stmt) {
			continue
		}
		found2 := findRule(printValue, stmt, 0)
		if found2 == nil {
			return false
		}
		inner := rt.Trim(found2.Groups[1])
		if inner == "" {
			continue
		}
		for _, arg := range rt.Split(inner, ",") {
			if !matches(rules, "py_ident_or_lit", rt.Trim(arg)) {
				return false
			}
		}
	}
	return true
}

func boardTrivialJs(code string, rules rt.Map[string, Pattern]) bool {
	cleaned := replaceMatches(rules, "js_comments", code, "")
	for _, part := range rt.Split(cleaned, ";") {
		stmt := rt.Trim(part)
		if !(stmt == "") && !matches(rules, "js_trivial_stmt", stmt) {
			return false
		}
	}
	return true
}

var toolchains []string = []string{"go", "node", "bun", "deno", "python", "py", "python3", "ruby", "java", "rustc", "cargo", "npm", "pnpm", "yarn", "npx", "uv", "pip", "gcc", "clang", "make", "cmake", "git", "dotnet", "zig", "blood"}

var versionWords []string = []string{"version", "--version", "-version", "-V", "-v", "help", "--help", "-h"}

// Asking a toolchain for its version passes whatever the code does.
func boardVersionQuery(base string, core []string) bool {
	if len(core) < 2 || !slices.Contains(toolchains, base) {
		return false
	}
	for _, word := range slices.Clone(core[1:len(core)]) {
		if !slices.Contains(versionWords, word) {
			return false
		}
	}
	return true
}

func boardTrivialSegment(segment string, depth int, rules rt.Map[string, Pattern]) bool {
	if depth > 3 {
		return false
	}
	if segment == "" || matches(rules, "trivial_proof", segment) {
		return true
	}
	found := boardShlex(segment)
	if found == nil {
		return true
	}
	start := boardCmdStart(*found)
	if start == len(*found) {
		return true
	}
	core := slices.Clone((*found)[start:len(*found)])
	base := boardCmdBase(core[0])
	if boardVersionQuery(base, core) {
		return true
	}
	switch base {
	case "true", ":", "echo", "printf", "rem", "write-output":
		return true
	case "exit":
		return len(core) == 1 || core[1] == "0"
	case "node", "bun", "deno":
		found2 := boardJsArg(base, core)
		if found2 == nil {
			return false
		}
		return boardTrivialJs(*found2, rules)
	case "sh", "bash", "zsh", "dash", "pwsh", "powershell", "cmd":
		found3 := boardShellArg(base, core)
		if found3 == nil {
			return false
		}
		cmd := rt.Trim(*found3)
		return matches(rules, "reward_hack_proof", cmd) || boardTrivial(cmd, depth+1, rules)
	default:
		if base != "python" && base != "py" && !matches(rules, "py_ver", base) {
			return false
		}
		found4 := boardPythonArg(core)
		if found4 == nil {
			return false
		}
		return boardTrivialPython(*found4, rules)
	}
}

func boardTrivial(cmd string, depth int, rules rt.Map[string, Pattern]) bool {
	found := boardSegments(cmd)
	if found == nil {
		return true
	}
	for _, segment := range *found {
		if !boardTrivialSegment(segment, depth, rules) {
			return false
		}
	}
	return true
}

func boardValidateCmd(raw string) (string, error) {
	cmd := rt.Trim(raw)
	if cmd == "" {
		return "", DbError{Message: "cmd proof requires a non-empty verification command"}
	}
	rules := boardProofRules()
	if found := rules.Lookup("reward_hack_proof"); found != nil {
		if found2 := findRule(*found, cmd, 0); found2 != nil {
			matched := found2.Groups[0]
			if strings.HasSuffix(matched, "\n") && found2.End < len(cmd) {
				matched = matched[:len(matched)-1]
			}
			return "", DbError{Message: "reward-hacking proof command rejected (" + jsonx.Encode(matched) + "): " + jsonx.Encode(cmd)}
		}
	}
	if boardTrivial(cmd, 0, rules) {
		return "", DbError{Message: "trivial no-op proof command rejected: " + jsonx.Encode(cmd)}
	}
	return cmd, nil
}
