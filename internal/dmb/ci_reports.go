package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const ciRan byte = 1

const ciZero byte = 2

const ciError byte = 4

var ciReporters []string = []string{"pytest", "unittest", "node", "jest/vitest", "cargo", "go", "dotnet", "maven", "gradle"}

func ciPythonExe(exe string) bool {
	if exe == "py" || exe == "python" {
		return true
	}
	if !strings.HasPrefix(exe, "python") {
		return false
	}
	for _, part := range rt.Split(exe[6:len(exe)], ".") {
		if part == "" || !rgDigits(part) {
			return false
		}
	}
	return true
}

func ciRunnerCommand(words []string) *rt.Tuple2[string, int] {
	i := 0
	for i < len(words) {
		word := words[i]
		i++
		if word == "" {
			return nil
		}
		path := rt.Split(rt.Replace(word, "\\", "/"), "/")
		exe := rt.AsciiLower(path[len(path)-1])
		for _, ext := range []string{".exe", ".cmd", ".bat"} {
			if strings.HasSuffix(exe, ext) {
				exe = exe[:len(exe)-len(ext)]
			}
		}
		if strings.Contains(word, "=") || exe == "env" || exe == "call" || exe == "npx" {
			continue
		}
		arg, _ := rt.At(words, i)
		py := exe == "uv" || exe == "poetry"
		if py && (arg == "run" || arg == "exec") || arg == "exec" && (exe == "npm" || exe == "pnpm" || exe == "yarn") {
			i++
			continue
		}
		return new(rt.Tuple2[string, int]{A: exe, B: i})
	}
	return nil
}

func ciPythonModule(words []string, start int) *string {
	i := start
	for i < len(words) {
		arg := words[i]
		i++
		if arg == "-m" {
			name, _ := rt.At(words, i)
			if name == "pytest" || name == "unittest" {
				return new(name)
			}
			return nil
		}
		if arg == "-" || arg == "--" || arg == "-c" || !strings.HasPrefix(arg, "-") {
			break
		}
		if arg == "-W" || arg == "-X" {
			i++
		}
	}
	return nil
}

func ciNodeRunner(words []string, start int) *string {
	i := start
loop56:
	for i < len(words) {
		flag := words[i]
		i++
		switch flag {
		case "--test":
			return new("node")
		case "--", "-", "-e", "--eval", "-p", "--print":
			break loop56
		case "-r", "--require", "--import", "--loader", "--experimental-loader", "-C", "--conditions", "--test-reporter", "--test-reporter-destination", "--test-name-pattern":
			i++
		default:
			if !strings.HasPrefix(flag, "-") {
				break loop56
			}
		}
	}
	return nil
}

func ciPackageScript(words []string, start int) *string {
	i := start
	for i < len(words) && strings.HasPrefix(words[i], "-") {
		var v int
		subject := words[i]
		switch subject {
		case "--prefix", "--filter", "--dir", "--cwd", "-C", "-w", "--workspace":
			v = 2
		default:
			v = 1
		}
		i += v
	}
	v, _ := rt.At(words, i)
	if v == "run" {
		i++
	}
	script, _ := rt.At(words, i)
	if script == "test" || script == "t" {
		return new("package-manager")
	}
	return nil
}

func ciJvmTask(words []string, start int, runner string) *string {
	end := len(words)
	for i := start; i < end; i++ {
		if words[i] == "test" || runner == "gradle" && strings.HasSuffix(words[i], ":test") {
			return new(runner)
		}
	}
	return nil
}

func ciTestRunner(words []string) *string {
	found := ciRunnerCommand(words)
	if found == nil {
		return nil
	}
	exe, i := (*found).A, (*found).B
	if ciPythonExe(exe) {
		return ciPythonModule(words, i)
	}
	arg, _ := rt.At(words, i)
	switch exe {
	case "pytest":
		return new("pytest")
	case "jest", "vitest":
		return new("jest/vitest")
	case "node":
		return ciNodeRunner(words, i)
	case "npm", "pnpm", "yarn":
		return ciPackageScript(words, i)
	case "cargo":
		if strings.HasPrefix(arg, "+") {
			i++
		}
		v, _ := rt.At(words, i)
		if v == "test" {
			return new("cargo")
		}
	case "go":
		ok4 := arg == "test"
		if !ok4 {
			ok3 := arg == "-C"
			if ok3 {
				v2, _ := rt.At(words, i+2)
				ok3 = v2 == "test"
			}
			ok4 = ok3
		}
		if ok4 {
			return new("go")
		}
	case "dotnet":
		if arg == "test" {
			return new("dotnet")
		}
	case "mvn", "mvnw":
		return ciJvmTask(words, i, "maven")
	case "gradle", "gradlew":
		return ciJvmTask(words, i, "gradle")
	default:
	}
	return nil
}

// Detect commands only. Preserve shell quoting, comments, escapes and redirection boundaries.
func ciCommandSeparator(c uint32) bool {
	return c == 59 || c == 38 || c == 124 || c == 10
}

func ciCommandEscape(text string, pos int, c, quote uint32) bool {
	if c != 92 || quote == 39 || pos+1 >= len(text) {
		return false
	}
	subject := text[pos]
	switch subject {
	case 92, 39, 34, 59, 38, 124, 10, 32:
		return true
	default:
		return false
	}
}

func ciQuotedChar(c uint32, quote *uint32) bool {
	if *quote != 0 {
		if *quote == c {
			*quote = 0
		}
		return true
	}
	if c != 39 && c != 34 {
		return false
	}
	*quote = c
	return true
}

func ciTestRunners(command string) rt.Set[string] {
	var runners rt.Set[string]
	var words []string
	start := 0
	pos := 0
	var quote uint32
	redirect := false
	comment := false
	text := command + "\n"
	for pos < len(text) {
		i := pos
		ch := rt.DecodeChar(text, i)
		pos += ch.Len
		c := ch.C
		if comment && c != 10 {
			continue
		}
		if ciCommandEscape(text, pos, c, quote) {
			pos++
			continue
		}
		if ciQuotedChar(c, &quote) {
			continue
		}
		if c == 35 && start == i {
			comment = true
			continue
		}
		separator := ciCommandSeparator(c)
		if !separator && c != 60 && c != 62 && !rt.IsSpace(c) {
			continue
		}
		if start != i && !redirect && !comment {
			words = append(words, mdTrim(text[start:i], "'\""))
		}
		start = pos
		if separator {
			if found := ciTestRunner(words); found != nil {
				runners.Insert(*found)
			}
			words = []string{}
			redirect = false
			comment = false
		} else if c == 60 || c == 62 {
			redirect = true
		}
	}
	return runners
}

func ciAfter(line, label string) *int {
	idx, ok := rt.Find(line, label)
	if !ok {
		return nil
	}
	digits := rt.Trim(line[idx+len(label) : len(line)])
	n := 0
	for n < len(digits) && digits[n] >= 48 && digits[n] <= 57 {
		n++
	}
	if n == 0 || n >= 20 {
		return nil
	}
	v, err := rt.ParseCount(digits[:n])
	if err != nil {
		return nil
	}
	return new(v)
}

func ciBefore(line, label string) *int {
	idx, ok := rt.Find(line, label)
	if !ok {
		return nil
	}
	fields := rt.Fields(line[:idx])
	if len(fields) == 0 {
		return nil
	}
	digits := fields[len(fields)-1]
	if len(digits) >= 20 || !rgDigits(digits) {
		return nil
	}
	v, err := rt.ParseCount(digits)
	if err != nil {
		return nil
	}
	return new(v)
}

func ciCount(value *int) byte {
	if value == nil {
		return 0
	}
	if *value == 0 {
		return ciZero
	}
	return ciRan
}

func ciStarts(line string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return false
}

func ciPositiveBefore(line string, labels []string) bool {
	for _, label := range labels {
		if rt.Or(ciBefore(line, label), 0) > 0 {
			return true
		}
	}
	return false
}

func ciPytest(line string) byte {
	if ciStarts(line, []string{"error collecting ", "error: "}) || strings.Contains(line, " during collection") && (strings.Contains(line, " error") || strings.HasPrefix(line, "error")) {
		return ciError
	}
	if ciStarts(line, []string{"collected 0 items", "no tests ran"}) || strings.Contains(line, " / 0 selected") {
		return ciZero
	}
	end, ok := rt.Find(line, " in ")
	if !ok {
		end = len(line)
	}
	summary := line[:end]
	words := rt.Fields(summary)
	if len(words) < 2 || !rgDigits(words[0]) {
		return 0
	}
	status := words[1]
	for strings.HasSuffix(status, ",") {
		status = status[:len(status)-1]
	}
	switch status {
	case "passed", "failed", "skipped", "deselected", "xfailed", "xpassed", "error", "errors":
	default:
		return 0
	}
	if ciPositiveBefore(summary, []string{" failed", " error"}) {
		return ciError
	}
	if ciPositiveBefore(summary, []string{" passed", " xfailed", " xpassed"}) {
		return ciRan
	}
	return ciZero
}

func ciNodeReport(line string) byte {
	for _, p := range []string{"# ", "ℹ "} {
		if !strings.HasPrefix(line, p) {
			continue
		}
		summary := line[len(p):len(line)]
		if strings.HasPrefix(summary, "fail ") && rt.Or(ciAfter(summary, "fail "), 0) > 0 {
			return ciError
		}
		if strings.HasPrefix(summary, "tests ") {
			return ciCount(ciAfter(summary, "tests "))
		}
		if strings.HasPrefix(summary, "pass ") && rt.Equal(ciAfter(summary, "pass "), new(0)) {
			return ciZero
		}
	}
	return 0
}

func ciJsReport(runner, line string) byte {
	if runner == "node" {
		return ciNodeReport(line)
	}
	if ciStarts(line, []string{"test suite failed to run", "error: failed to load config", "unhandled errors"}) || ciStarts(line, []string{"test suites:", "test files  "}) && ciPositiveBefore(line, []string{" failed"}) {
		return ciError
	}
	if ciStarts(line, []string{"no tests found", "no test files found"}) {
		return ciZero
	}
	if !ciStarts(line, []string{"tests:", "tests  "}) {
		return 0
	}
	if ciPositiveBefore(line, []string{" failed"}) {
		return ciError
	}
	if ciPositiveBefore(line, []string{" passed"}) {
		return ciRan
	}
	return ciZero
}

func ciGoReport(raw, line string) byte {
	if strings.HasPrefix(raw, "{") {
		event, err := jsonx.Parse(raw)
		if err != nil {
			return 0
		}
		subject := boardDisplay(event, "Action", "")
		switch subject {
		case "build-fail", "fail":
			return ciError
		case "pass":
			if !(boardDisplay(event, "Test", "") == "") {
				return ciRan
			}
		default:
		}
		return 0
	}
	field, _ := rt.At(rt.Fields(line), 2)
	elapsed := false
	if strings.HasSuffix(field, "s") {
		pair := rt.Split(field[:len(field)-1], ".")
		elapsed = len(pair) == 2 && !(pair[0] == "") && !(pair[1] == "") && rgDigits(pair[0]) && rgDigits(pair[1])
	}
	if line == "fail" || strings.HasPrefix(line, "--- fail:") || ciStarts(line, []string{"fail ", "fail\t"}) && (strings.Contains(line, "[build failed]") || strings.Contains(line, "[setup failed]") || elapsed) {
		return ciError
	}
	if strings.HasPrefix(line, "--- pass:") || ciStarts(line, []string{"ok ", "ok\t"}) && (field == "(cached)" || elapsed) && !strings.Contains(line, "[no tests to run]") {
		return ciRan
	}
	return 0
}

func ciDotnetReport(line string) byte {
	if ciStarts(line, []string{"error ", "error:", "build failed"}) || strings.Contains(line, ": error ") {
		return ciError
	}
	if !ciStarts(line, []string{"passed!", "failed!", "skipped!", "test summary:"}) {
		return 0
	}
	if strings.HasPrefix(line, "failed!") || rt.Or(ciAfter(line, "failed:"), 0) > 0 {
		return ciError
	}
	if rt.Or(ciAfter(line, "passed:"), 0) > 0 || rt.Or(ciAfter(line, "succeeded:"), 0) > 0 {
		return ciRan
	}
	return ciZero
}

func ciMavenReport(line string) byte {
	var msg string
	if strings.HasPrefix(line, "[info]") {
		msg = rt.Trim(line[6:len(line)])
	} else {
		msg = line
	}
	if ciStarts(msg, []string{"[error]", "build failure"}) {
		return ciError
	}
	if !strings.HasPrefix(msg, "tests run:") {
		return 0
	}
	if rt.Or(ciAfter(msg, "failures:"), 0) > 0 || rt.Or(ciAfter(msg, "errors:"), 0) > 0 {
		return ciError
	}
	if rt.Or(ciAfter(msg, "tests run:"), 0) > rt.Or(ciAfter(msg, "skipped:"), 0) {
		return ciRan
	}
	return ciZero
}

func ciJvmDotnet(runner, line string) byte {
	if runner == "dotnet" {
		return ciDotnetReport(line)
	}
	if runner == "maven" {
		return ciMavenReport(line)
	}
	if ciStarts(line, []string{"build failed", "compilation failed", "failure: build failed"}) || strings.Contains(line, " > ") && strings.HasSuffix(line, " failed") {
		return ciError
	}
	if strings.Contains(line, " > ") && strings.HasSuffix(line, " passed") {
		return ciRan
	}
	if strings.Contains(line, " tests completed") {
		if ciPositiveBefore(line, []string{" failed"}) {
			return ciError
		}
		return ciCount(ciBefore(line, " tests completed"))
	}
	return 0
}

func ciTestReport(runner string, raw, line string) byte {
	switch runner {
	case "pytest":
		return ciPytest(line)
	case "unittest":
		if ciStarts(line, []string{"error: ", "fail: ", "failed ("}) {
			return ciError
		}
		if strings.HasPrefix(line, "ran ") && strings.Contains(line, " test") {
			return ciCount(ciAfter(line, "ran "))
		}
		return 0
	case "node", "jest/vitest":
		return ciJsReport(runner, line)
	case "cargo":
		if ciStarts(line, []string{"error: could not compile", "error[", "error: aborting"}) {
			return ciError
		}
		if !strings.HasPrefix(line, "test result:") {
			return 0
		}
		if strings.HasPrefix(line, "test result: failed") || ciPositiveBefore(line, []string{" failed;"}) {
			return ciError
		}
		if ciPositiveBefore(line, []string{" passed;"}) {
			return ciRan
		}
		return ciZero
	case "go":
		return ciGoReport(raw, line)
	case "dotnet", "maven", "gradle":
		return ciJvmDotnet(runner, line)
	default:
		return 0
	}
}

func ciNormalizeReport(raw string) string {
	var cleaned strings.Builder
	start := 0
	i := 0
	for i+1 < len(raw) {
		if raw[i] != 27 || raw[i+1] != 91 {
			i++
			continue
		}
		end := i + 2
		for end < len(raw) && (raw[end] >= 48 && raw[end] <= 57 || raw[end] == 59) {
			end++
		}
		if end < len(raw) && raw[end] == 109 {
			cleaned.WriteString(raw[start:i])
			start = end + 1
			i = start
		} else {
			i = end
		}
	}
	cleaned.WriteString(raw[start:len(raw)])
	return rt.Trim(mdTrim(rt.Trim(cleaned.String()), "="))
}

type CiTestFlags struct {
	Name  string
	Flags byte
}

func ciCountFailure(command, output string) *string {
	runners := ciTestRunners(command)
	if runners.Len() == 0 {
		return nil
	}
	wrapped := runners.Has("package-manager")
	var reports []CiTestFlags
	for _, name := range ciReporters {
		if wrapped || runners.Has(name) {
			reports = append(reports, CiTestFlags{Name: name})
		}
	}
	for _, raw := range rt.Lines(output) {
		text := ciNormalizeReport(raw)
		line := rt.AsciiLower(text)
		for i := range len(reports) {
			flags := ciTestReport(reports[i].Name, text, line)
			reports[i].Flags = reports[i].Flags | flags
		}
	}
	executed := false
	for _, report := range reports {
		name2 := report.Name
		if report.Flags&ciError != 0 {
			return new("Test runner reported a test, collection, or build failure: " + name2 + ".")
		}
		var aggregate bool
		switch name2 {
		case "cargo", "go", "dotnet", "maven", "gradle":
			aggregate = true
		default:
			aggregate = false
		}
		ran := report.Flags&ciRan != 0 && (aggregate || report.Flags&ciZero == 0)
		if runners.Has(name2) && !ran {
			return new("Test runner did not report any executed tests: " + name2 + ".")
		}
		if ran {
			executed = true
		}
	}
	if wrapped && !executed {
		return new("Test runner did not report any executed tests: package-manager.")
	}
	return nil
}

func ciFailureParts(output string) []string {
	text := rt.Trim(output)
	var tail string
	if text == "" {
		tail = ""
	} else {
		tail = proofTail(text)
	}
	var parts []string
	previous := ""
	count := 0
	for _, raw := range rt.Lines(output) {
		line := rt.Trim(raw)
		if line == previous {
			continue
		}
		if !strings.HasSuffix(line, "... FAILED") && !strings.Contains(line, "panicked at") && !ciStarts(line, []string{"not ok ", "✖ ", "--- FAIL:", "FAILED ", "error: ", "error["}) {
			continue
		}
		previous = line
		if !strings.Contains(tail, line) {
			parts = append(parts, firstChars(line, 300))
		}
		count++
		if count >= 12 {
			break
		}
	}
	if !(tail == "") {
		parts = append(parts, tail)
	}
	return parts
}

func ciLogPath(id string) string {
	var name strings.Builder
	for c := range rt.Chars(id) {
		if c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122 || c == 45 {
			name.WriteRune(rune(c))
		} else {
			name.WriteString("_")
		}
	}
	return ".scratch/logs/ci-" + name.String() + ".log"
}

func ciFailureReport(h *Host, root string, id, output string) string {
	parts := ciFailureParts(output)
	rel := ciLogPath(id)
	raw := []byte(output)
	if rt.TryUnit(rulesSafeWrite(h, root, rel, raw)).Err == nil {
		parts = append(parts, "full output: "+rel)
	}
	return strings.Join(parts, "\n")
}
