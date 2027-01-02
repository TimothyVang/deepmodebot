package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func f2pRows(output, expression string) []Hit {
	pattern := compileRule(expression)
	var rows []Hit
	for _, line := range rt.Lines(output) {
		if found := findRule(pattern, line, 0); found != nil {
			rows = append(rows, *found)
		}
	}
	return rows
}

func f2pMissingExport(line string) bool {
	var normalized string
	if strings.HasPrefix(line, "#") {
		normalized = line[1:len(line)]
	} else {
		normalized = line
	}
	if !strings.HasPrefix(normalized, "SyntaxError: The requested module ") && !strings.HasPrefix(normalized, " SyntaxError: The requested module ") {
		return false
	}
	suffix := " does not provide an export named"
	pos, ok := rt.Find(normalized, suffix)
	if !ok {
		return false
	}
	end := pos + len(suffix)
	return end == len(normalized) || !wordChar(rt.DecodeChar(normalized, end).C)
}

func f2pNodeAssertionCount(output string) int {
	return len(f2pRows(output, `^\s*code: ['"]ERR_ASSERTION['"]\s*$`))
}

func f2pNodeCaseMissingCount(output string) int {
	pattern := compileRule(`^\s*error:\s*(?:\|-\s*\n\s*)?['"]?(?:Error:\s*)?(?:Cannot find module\b|[^\n]*\bis not a (?:function|constructor)\b|ReferenceError:\s*\S+ is not defined\b)`)
	lines := rt.Lines(output)
	count := 0
	for i := range len(lines) {
		if !strings.HasPrefix(rt.Trim(lines[i]), "error:") {
			continue
		}
		line := lines[i]
		if strings.HasSuffix(rt.TrimEnd(line), "|-") || rt.Trim(line) == "error:" {
			j := i + 1
			for j < len(lines) && rt.Trim(lines[j]) == "" {
				j++
			}
			if j < len(lines) {
				line += "\n"
				line += lines[j]
			}
		}
		if findRule(pattern, line, 0) != nil {
			count++
		}
	}
	return count
}

func f2pSyntaxBroken(output string) bool {
	pat := compileRule(`(?i)^\s*(?:#\s+)?(?:E\s+)?(?:(?:\w+\.)?(?:SyntaxError|IndentationError|TabError):|ERROR at (?:setup|teardown)\b)`)
	for _, line := range rt.Lines(output) {
		if !f2pMissingExport(line) && findRule(pat, line, 0) != nil {
			return true
		}
	}
	return false
}

func f2pNotExecuted(output string) bool {
	return !(len(f2pRows(output, `(?i)^\s*(?:ERROR collecting\b|(?:FAIL|#)\s+.*\[(?:build|setup) failed\])`)) == 0)
}

func f2pPythonMissing(output string) bool {
	for _, capValue := range f2pRows(output, "^(?:E\\s+)?([A-Za-z_][\\w.]*(?:Error|Exception)): (.*)$") {
		parts := rt.Split(capValue.Groups[1], ".")
		name := parts[len(parts)-1]
		if name == "ImportError" || name == "ModuleNotFoundError" || name == "NameError" {
			return true
		}
		if name == "AttributeError" && strings.Contains(capValue.Groups[2], "has no attribute") {
			return true
		}
	}
	return false
}

func f2pGoMissing(output string) bool {
	missing := compileRule(`undefined: \S+|\S+ undefined \(type .+ has no field or method \w+\)`)
	for _, capValue := range f2pRows(output, `^.*?\.go:\d+:\d+: (.*)$`) {
		if findRule(missing, capValue.Groups[1], 0) != nil {
			return true
		}
	}
	return false
}

func f2pMissingSymbolFailure(runner string, code int32, output string) bool {
	if code == 0 {
		return false
	}
	if runner == "pytest" || runner == "unittest" {
		return f2pPythonMissing(output)
	}
	if runner == "auto" && f2pPythonMissing(output) {
		return true
	}
	if runner == "node" || runner == "auto" {
		for _, line := range rt.Lines(output) {
			if f2pMissingExport(line) {
				return true
			}
		}
		if runner == "node" {
			return f2pNodeCaseMissingCount(output) > 0
		}
	}
	if runner == "go" {
		return f2pGoMissing(output)
	}
	if runner == "cargo" || runner == "auto" {
		for _, marker := range []string{"error[E0425]", "error[E0432]", "error[E0433]", "error[E0599]"} {
			if strings.Contains(output, marker) {
				return true
			}
		}
	}
	return false
}

func f2pCount(rows []Hit) *int {
	if len(rows) != 1 {
		return nil
	}
	v, err := rt.ParseCount(rows[0].Groups[1])
	if err != nil {
		return nil
	}
	return new(v)
}

func f2pFailed(cases []rt.Tuple2[string, bool]) int {
	failed := 0
	for _, pair := range cases {
		if pair.B {
			failed++
		}
	}
	return failed
}

func f2pChecked(cases []rt.Tuple2[string, bool], passed, failed int) *[]rt.Tuple2[string, bool] {
	if f2pFailed(cases) != failed || len(cases)-failed != passed {
		return nil
	}
	return new(slices.Clone(cases))
}

func f2pPytest(output, file string) *[]rt.Tuple2[string, bool] {
	summary := f2pRows(output, `^=+\s*(.*?)\s+in\s+[\d.]+s\s*=+\s*$`)
	if len(summary) != 1 {
		return nil
	}
	body := summary[0].Groups[1]
	if findRule(compileRule("\\b(?:errors?|skipped|deselected|xfailed|xpassed)\\b"), body, 0) != nil {
		return nil
	}
	var counts rt.Map[string, Pattern]
	counts.Insert("count", compileRule("(\\d+) (passed|failed)\\b"))
	passed := 0
	failed := 0
	for _, capValue := range captures(counts, "count", body) {
		n, err := rt.ParseCount(capValue.Groups[1])
		if err != nil {
			return nil
		}
		if capValue.Groups[2] == "passed" {
			passed = n
		} else {
			failed = n
		}
	}
	var cases []rt.Tuple2[string, bool]
	for _, capValue2 := range f2pRows(output, `^(\S.*?)::(.+?)\s+(PASSED|FAILED)(?:\s+\[\s*\d+%\])?\s*$`) {
		path := rt.Replace(capValue2.Groups[1], "\\", "/")
		if strings.HasPrefix(path, "./") {
			path = path[2:len(path)]
		}
		if path != file {
			return nil
		}
		cases = append(cases, rt.Tuple2[string, bool]{A: capValue2.Groups[2], B: capValue2.Groups[3] == "FAILED"})
	}
	return f2pChecked(cases, passed, failed)
}

func f2pUnittest(output, file string) *[]rt.Tuple2[string, bool] {
	found := f2pCount(f2pRows(output, `^Ran (\d+) tests? in [\d.]+s\s*$`))
	if found == nil {
		return nil
	}
	total := *found
	if len(f2pRows(output, `^(?:OK|FAILED \(failures=\d+\))\s*$`)) == 0 {
		return nil
	}
	parts := rt.Split(rt.Replace(file, "\\", "/"), "/")
	base := parts[len(parts)-1]
	dot, ok := rt.FindLast(base, ".")
	if !ok {
		dot = len(base)
	}
	var stem string
	if dot == 0 {
		stem = base
	} else {
		stem = base[:dot]
	}
	pattern := compileRule(`^(\S+ \(.+?\))(?:\n[^\n]+)? \.\.\. (ok|FAIL)\s*$`)
	lines := rt.Lines(output)
	i := 0
	var cases []rt.Tuple2[string, bool]
	for i < len(lines) {
		row := lines[i]
		i++
		if !strings.Contains(row, " (") {
			continue
		}
		capValue := findRule(pattern, row, 0)
		if capValue == nil && i < len(lines) {
			row += "\n"
			row += lines[i]
			capValue = findRule(pattern, row, 0)
			if capValue != nil {
				i++
			}
		}
		if capValue == nil {
			continue
		}
		name := capValue.Groups[1]
		if !strings.Contains(name, "("+stem+".") && !strings.Contains(name, "."+stem+".") {
			return nil
		}
		cases = append(cases, rt.Tuple2[string, bool]{A: name, B: capValue.Groups[2] == "FAIL"})
	}
	if len(cases) != total {
		return nil
	}
	return new(cases)
}

func f2pNode(output, file string) *[]rt.Tuple2[string, bool] {
	found := f2pCount(f2pRows(output, "^# tests (\\d+)\\s*$"))
	if found == nil {
		return nil
	}
	total := *found
	found2 := f2pCount(f2pRows(output, "^# pass (\\d+)\\s*$"))
	if found2 == nil {
		return nil
	}
	passed := *found2
	found3 := f2pCount(f2pRows(output, "^# fail (\\d+)\\s*$"))
	if found3 == nil {
		return nil
	}
	failed := *found3
	for _, key := range []string{"cancelled", "skipped", "todo"} {
		if !rt.Equal(f2pCount(f2pRows(output, "^# "+key+" (\\d+)\\s*$")), new(0)) {
			return nil
		}
	}
	var cases []rt.Tuple2[string, bool]
	for _, capValue := range f2pRows(output, `^([ \t]*)(ok|not ok) \d+ - (.+?)\s*$`) {
		name := capValue.Groups[3]
		if strings.HasSuffix(rt.Replace(name, "\\", "/"), file) {
			return nil
		}
		cases = append(cases, rt.Tuple2[string, bool]{A: capValue.Groups[1] + name, B: capValue.Groups[2] == "not ok"})
	}
	if total != len(cases) || failed != f2pNodeAssertionCount(output)+f2pNodeCaseMissingCount(output) {
		return nil
	}
	return f2pChecked(cases, passed, failed)
}

func f2pCargo(output string) *[]rt.Tuple2[string, bool] {
	summary := f2pRows(output, `^test result: (?:ok|FAILED)\. (\d+) passed; (\d+) failed; 0 ignored; \d+ measured; 0 filtered out;.*$`)
	found := f2pCount(summary)
	if found == nil {
		return nil
	}
	passed := *found
	failed, err := rt.ParseCount(summary[0].Groups[2])
	if err != nil {
		return nil
	}
	var cases []rt.Tuple2[string, bool]
	for _, capValue := range f2pRows(output, `^test (.+) \.\.\. (ok|FAILED)\s*$`) {
		cases = append(cases, rt.Tuple2[string, bool]{A: capValue.Groups[1], B: capValue.Groups[2] == "FAILED"})
	}
	return f2pChecked(cases, passed, failed)
}

func f2pGo(output string, expected rt.Set[string]) *[]rt.Tuple2[string, bool] {
	var packages rt.Set[string]
	var names rt.Set[string]
	var cases []rt.Tuple2[string, bool]
	for _, line := range rt.Lines(output) {
		if !strings.HasPrefix(line, "{") {
			continue
		}
		event, err := jsonx.Parse(line)
		if err != nil {
			return nil
		}
		action := boardDisplay(event, "Action", "")
		if action == "build-fail" || action == "skip" || event.Lookup("FailedBuild") != nil {
			return nil
		}
		v, _ := event.Get("Test")
		found := v.AsString()
		if found == nil {
			continue
		}
		name := *found
		v2, _ := event.Get("Package")
		if found2 := v2.AsString(); found2 != nil {
			packages.Insert(*found2)
		}
		if action == "pass" || action == "fail" {
			names.Insert(rt.Split(name, "/")[0])
			cases = append(cases, rt.Tuple2[string, bool]{A: name, B: action == "fail"})
		}
	}
	if packages.Len() != 1 {
		return nil
	}
	if expected.Len() > 0 {
		if names.Len() != expected.Len() {
			return nil
		}
		for _, name := range expected.Items() {
			if !names.Has(name) {
				return nil
			}
		}
	}
	return new(cases)
}

func f2pDetectRunner(output, file string, expected rt.Set[string]) *[]rt.Tuple2[string, bool] {
	var found *[]rt.Tuple2[string, bool]
	for _, kind := range []string{"pytest", "unittest", "node", "cargo"} {
		if found2 := f2pExecuted(kind, output, file, expected); found2 != nil {
			if len(*found2) == 0 {
				continue
			}
			if found != nil {
				return nil
			}
			found = new(*found2)
		}
	}
	return found
}

func f2pExecuted(runner string, output, file string, expected rt.Set[string]) *[]rt.Tuple2[string, bool] {
	switch runner {
	case "pytest":
		return f2pPytest(output, file)
	case "unittest":
		return f2pUnittest(output, file)
	case "node":
		return f2pNode(output, file)
	case "cargo":
		return f2pCargo(output)
	case "go":
		return f2pGo(output, expected)
	case "auto":
		return f2pDetectRunner(output, file, expected)
	default:
		return nil
	}
}

func f2pFrozenPath(h *Host, root, worker string) (string, error) {
	if findRule(compileRule("^[A-Za-z0-9_][A-Za-z0-9._-]*$"), worker, 0) == nil {
		return "", UsageError{Message: "invalid worker ID"}
	}
	v, err := f2pPathAt(h, root, ".scratch/f2p/"+worker+".json")
	if err != nil {
		return "", err
	}
	return v, nil
}

func f2pMkdir(h *Host, path string) error {
	if err := h.Fs.MakeDirAll(path); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func f2pWriteReceipt(h *Host, path string, hashes rt.Map[string, string]) error {
	raw, err := jsonx.Parse(jsonx.Encode(hashes))
	if err != nil {
		return UsageError{Message: "invalid test paths"}
	}
	body := prettyJSON(orderedJSON(raw)) + "\n"
	fd, err := h.Fs.Open(path, sys.OpenCreateNew)
	if err != nil {
		failure := err.(sys.IoError)
		var reason string
		if failure.Kind == sys.Exists && sys.Target() == sys.Windows {
			reason = "The file exists. (os error 80)"
		} else {
			reason = gateMapError(failure.Kind)
		}
		return UsageError{Message: "cannot create freeze receipt " + path + ": " + reason}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.WriteAll(fd, []byte(body)); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func f2pFreeze(h *Host, root, worker string) (jsonx.Value, error) {
	receipt, err := f2pFrozenPath(h, root, worker)
	if err != nil {
		return jsonx.Value{}, err
	}
	raw, err := f2pGitBytes(h, root, []string{"ls-files", "-z", "--cached", "--others", "--exclude-standard"})
	if err != nil {
		return jsonx.Value{}, err
	}
	var tests rt.Map[string, string]
	var paths []string
	for _, path := range f2pGitPaths(raw) {
		if !f2pIsTest(path) {
			continue
		}
		resolved, err := f2pPathAt(h, root, path)
		if err != nil {
			return jsonx.Value{}, err
		}
		v, _ := h.Fs.Exists(resolved)
		if !v {
			continue
		}
		data, err := f2pReadTest(h, root, path)
		if err != nil {
			return jsonx.Value{}, err
		}
		tests.Insert(path, hex.EncodeToString(rt.SHA256(data)))
		paths = append(paths, path)
	}
	if err := f2pMkdir(h, nativeJoin(root, ".scratch/f2p")); err != nil {
		return jsonx.Value{}, err
	}
	if err := f2pWriteReceipt(h, receipt, tests); err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonx.Parse("{\"frozen_tests\":" + jsonx.Encode(paths) + `,"ok":true,"path":` + jsonx.Encode(receipt) + ",\"violations\":[]}")
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid freeze report"}
	}
	return v, nil
}

func f2pLoadFrozen(h *Host, root string, worker *string) (rt.Map[string, string], error) {
	var tests rt.Map[string, string]
	if worker == nil {
		return tests, nil
	}
	path, err := f2pFrozenPath(h, root, *worker)
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return rt.Map[string, string]{}, UsageError{Message: "missing freeze receipt for " + *worker}
	}
	invalid := "invalid freeze receipt for " + *worker
	parsed, err := jsonx.Parse(raw)
	if err != nil {
		return rt.Map[string, string]{}, UsageError{Message: invalid}
	}
	if !parsed.IsObject() {
		return rt.Map[string, string]{}, UsageError{Message: invalid}
	}
	keys := parsed.Keys()
	values := parsed.Items()
	digest := compileRule("^[0-9a-f]{64}$")
	for i := range len(keys) {
		found := values[i].AsString()
		if found == nil {
			return rt.Map[string, string]{}, UsageError{Message: invalid}
		}
		value := *found
		if !f2pIsTest(keys[i]) || findRule(digest, value, 0) == nil {
			return rt.Map[string, string]{}, UsageError{Message: invalid}
		}
		tests.Insert(keys[i], value)
	}
	return tests, nil
}

func f2pEdited(h *Host, root string, digests rt.Map[string, string], rule string, violations *[]string) {
	paths := slices.Clone(digests.Keys())
	rt.Sort(paths)
	for _, path := range paths {
		if result := rt.Try(f2pReadTest(h, root, path)); result.Err == nil {
			original, _ := digests.Get(path)
			if hex.EncodeToString(rt.SHA256(result.Value)) == original {
				continue
			}
		}
		*violations = append(*violations, rule+": "+path)
	}
}

type F2pCommand struct {
	Path     string
	Runner   string
	Argv     []string
	Expected rt.Set[string]
}

type F2pPhase struct {
	Ids     rt.Map[string, []string]
	Summary jsonx.Value
	Error   string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *F2pPhase) SetDefaults() {
	v.Summary = jsonx.Value{}
}

func f2pTail(output string) string {
	pos := len(output)
	n := 0
	for pos > 0 && n < 2000 {
		pos = rt.FloorCharBoundary(output, pos-1)
		n++
	}
	return output[pos:len(output)]
}

func f2pRecordIds(phase *F2pPhase, path string, cases []rt.Tuple2[string, bool]) {
	var names rt.Set[string]
	for _, entry := range cases {
		names.Insert(entry.A)
	}
	phase.Ids.Insert(path, slopUnique(names))
}

func f2pFailureStatus(runner string, status int32) bool {
	return status == 1 && runner != "cargo" || status == 101 && (runner == "cargo" || runner == "auto")
}

func f2pCaseMissing(runner, output string) bool {
	return (runner == "pytest" || runner == "unittest" || runner == "auto") && f2pPythonMissing(output) || runner == "node" && f2pNodeCaseMissingCount(output) > 0
}

func f2pCaseResult(phase *F2pPhase, cmd F2pCommand, rows []rt.Tuple2[string, bool], status int32, output string, expectFail bool, cause **string, prefixValue string) *string {
	runner := cmd.Runner
	path := cmd.Path
	failed := f2pFailed(rows)
	total := len(rows)
	if expectFail {
		valid := f2pFailureStatus(runner, status)
		if failed > 0 && valid {
			missing := f2pCaseMissing(runner, output)
			var reason string
			if missing {
				reason = "missing-symbol"
			} else {
				reason = "assertion"
			}
			if missing {
				*cause = new("missing-symbol")
			}
			f2pRecordIds(phase, path, rows)
			return new("{" + prefixValue + `,"cause":"` + reason + `","executed":` + strconv.Itoa(total) + ",\"failed\":" + strconv.Itoa(failed) + "}")
		}
		if failed == 0 && status == 0 {
			phase.Error = path + " passed on BASE"
			return new("{" + prefixValue + `,"cause":"passed-on-base"}`)
		}
	} else if total > 0 && failed == 0 && status == 0 {
		f2pRecordIds(phase, path, rows)
		return new("{" + prefixValue + ",\"executed\":" + strconv.Itoa(total) + ",\"passed\":" + strconv.Itoa(total) + "}")
	}
	return nil
}

func f2pClassify(phase *F2pPhase, cmd F2pCommand, code *int32, output string, expectFail bool, cause **string) string {
	path := cmd.Path
	runner := cmd.Runner
	prefixValue := "\"file\":" + jsonx.Encode(path) + ",\"runner\":" + jsonx.Encode(runner) + ",\"exit_code\":" + jsonx.Encode(code)
	if code == nil {
		phase.Error = path + " timed out"
		return "{" + prefixValue + `,"cause":"timeout","output":` + jsonx.Encode(f2pTail(output)) + "}"
	}
	broken := f2pSyntaxBroken(output)
	var cases *[]rt.Tuple2[string, bool]
	if broken || f2pNotExecuted(output) {
		cases = nil
	} else {
		cases = f2pExecuted(runner, output, path, cmd.Expected)
	}
	if cases != nil {
		if found := f2pCaseResult(phase, cmd, *cases, *code, output, expectFail, cause, prefixValue); found != nil {
			return *found
		}
	}
	if expectFail {
		if !broken && f2pMissingSymbolFailure(runner, *code, output) {
			*cause = new("missing-symbol")
			return "{" + prefixValue + `,"cause":"missing-symbol"}`
		}
		phase.Error = path + " did not fail cleanly on BASE (exit " + strconv.Itoa(int(*code)) + ")"
		return "{" + prefixValue + `,"cause":"error","output":` + jsonx.Encode(f2pTail(output)) + "}"
	}
	phase.Error = path + " failed on HEAD (exit " + strconv.Itoa(int(*code)) + ")"
	return "{" + prefixValue + ",\"output\":" + jsonx.Encode(f2pTail(output)) + "}"
}

func f2pPhase(h *Host, root, workspace string, commands []F2pCommand, timeout float64, expectFail bool, target string) F2pPhase {
	phase := F2pPhase{Ids: rt.Map[string, []string]{}, Summary: jsonx.Value{}}
	var runs []string
	var cause *string
	if expectFail {
		cause = new("assertion")
	} else {
		cause = nil
	}
	for _, cmd := range commands {
		code, output := f2pRunTestCmd(h, cmd.Argv, root, workspace, timeout, target)
		runs = append(runs, f2pClassify(&phase, cmd, code, output, expectFail, &cause))
		if !(phase.Error == "") {
			cause = nil
			break
		}
	}
	v, err := jsonx.Parse("{\"cause\":" + jsonx.Encode(cause) + ",\"runs\":[" + strings.Join(runs, ",") + "]}")
	if err != nil {
		v = jsonx.Value{}
	}
	phase.Summary = v
	return phase
}

type F2pResult struct {
	Violations []string
	NewTests   []string
	BaseResult jsonx.Value
	HeadResult jsonx.Value
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *F2pResult) SetDefaults() {
	v.BaseResult = jsonx.Value{}
	v.HeadResult = jsonx.Value{}
}

func f2pBasePhase(h *Host, root string, sha, ws string, tests rt.Map[string, []byte], commands []F2pCommand, timeout float64) (F2pPhase, error) {
	hooks := nativeJoin(ws, "no-hooks")
	if err := f2pMkdir(h, hooks); err != nil {
		return F2pPhase{}, err
	}
	checkout := nativeJoin(ws, "base")
	if err := f2pWorktree(h, root, sha, F2pCheckout{Dest: checkout, HooksDir: hooks}); err != nil {
		return F2pPhase{}, err
	}
	defer func() {
		f2pRemoveWorktree(h, root, checkout)
	}()
	paths := slices.Clone(tests.Keys())
	rt.Sort(paths)
	for _, path := range paths {
		dest, err := f2pPathAt(h, checkout, path)
		if err != nil {
			return F2pPhase{}, err
		}
		if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), dest)); result.Err == nil {
			if err := f2pMkdir(h, result.Value); err != nil {
				return F2pPhase{}, err
			}
		}
		found := tests.Lookup(path)
		if found == nil {
			continue
		}
		data := *found
		if err := h.Fs.WriteAtomic(dest, data); err != nil {
			failure := err.(sys.IoError)
			return F2pPhase{}, UsageError{Message: gateMapError(failure.Kind)}
		}
	}
	return f2pPhase(h, checkout, ws, commands, timeout, true, nativeJoin(checkout, ".f2p-cargo-target")), nil
}

func f2pSameIds(red, green F2pPhase) bool {
	for _, key := range red.Ids.Keys() {
		found := red.Ids.Lookup(key)
		if found == nil {
			return false
		}
		old := *found
		found2 := green.Ids.Lookup(key)
		if found2 == nil {
			return false
		}
		current := *found2
		if len(old) != len(current) {
			return false
		}
		for i := range len(old) {
			if old[i] != current[i] {
				return false
			}
		}
	}
	return true
}

func f2pChanged(h *Host, root, sha string) ([]string, error) {
	v, err := f2pGitBytes(h, root, []string{"ls-files", "--unmerged", "-z"})
	if err != nil {
		return nil, err
	}
	if len(v) > 0 {
		return nil, UsageError{Message: "unmerged index"}
	}
	tracked, err := f2pGitBytes(h, root, []string{"diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", sha, "--"})
	if err != nil {
		return nil, err
	}
	other, err := f2pGitBytes(h, root, []string{"ls-files", "--others", "--exclude-standard", "-z"})
	if err != nil {
		return nil, err
	}
	var names rt.Set[string]
	for _, path := range f2pGitPaths(tracked) {
		names.Insert(path)
	}
	for _, path2 := range f2pGitPaths(other) {
		names.Insert(path2)
	}
	return slopUnique(names), nil
}

func f2pChangedTests(h *Host, root, sha string) (rt.Map[string, []byte], bool, error) {
	changed, err := f2pChanged(h, root, sha)
	if err != nil {
		return rt.Map[string, []byte]{}, false, err
	}
	var tests rt.Map[string, []byte]
	nonDoc := false
	for _, path := range changed {
		if f2pIsTest(path) {
			target, err := f2pPathAt(h, root, path)
			if err != nil {
				return rt.Map[string, []byte]{}, false, err
			}
			v, _ := h.Fs.Exists(target)
			if v {
				v2, err := f2pReadTest(h, root, path)
				if err != nil {
					return rt.Map[string, []byte]{}, false, err
				}
				tests.Insert(path, v2)
			}
		} else if !f2pIsScratch(path) {
			ext := cqExt(path)
			if ext != ".md" && ext != ".rst" && ext != ".adoc" {
				nonDoc = true
			}
		}
	}
	return tests, nonDoc, nil
}

func f2pCheck(h *Host, root, base string, testCmd, worker *string, timeout float64, result *F2pResult) error {
	if timeout <= 0.0 || !rt.IsFinite(timeout) {
		return UsageError{Message: "test timeout must be positive and finite"}
	}
	top, err := f2pGitBytes(h, root, []string{"rev-parse", "--show-toplevel"})
	if err != nil {
		return err
	}
	actual := wsReal(h, rt.Trim(rt.Lossy(top)))
	v, err := normCompareKey(h, root)
	if err != nil {
		v = root
	}
	v2, err := normCompareKey(h, actual)
	if err != nil {
		v2 = actual
	}
	if v != v2 {
		return UsageError{Message: "--root must be the Git worktree root"}
	}
	frozen, err := f2pLoadFrozen(h, root, worker)
	if err != nil {
		return err
	}
	f2pEdited(h, root, frozen, "frozen-test-edited", &result.Violations)
	if !(len(result.Violations) == 0) {
		return nil
	}
	commit, err := f2pGitBytes(h, root, []string{"rev-parse", "--verify", "--end-of-options", base + "^{commit}"})
	if err != nil {
		return err
	}
	sha := rt.Trim(rt.Lossy(commit))
	tests, nonDoc, err := f2pChangedTests(h, root, sha)
	if err != nil {
		return err
	}
	result.NewTests = slices.Clone(tests.Keys())
	rt.Sort(result.NewTests)
	if len(result.NewTests) == 0 {
		if nonDoc {
			result.Violations = append(result.Violations, "no-new-tests: non-test changes have no added or modified tests")
		}
		return nil
	}
	var overrideWords *[]string
	if testCmd != nil {
		v3, err := f2pCommandWords(*testCmd)
		if err != nil {
			return err
		}
		overrideWords = new(v3)
	}
	var commands []F2pCommand
	var nonFrozen rt.Map[string, string]
	for _, path := range result.NewTests {
		found := tests.Lookup(path)
		if found == nil {
			continue
		}
		data := *found
		if frozen.Lookup(path) == nil {
			nonFrozen.Insert(path, hex.EncodeToString(rt.SHA256(data)))
		}
		v4, err := f2pCommandFor(h, root, path, data, overrideWords)
		if err != nil {
			return err
		}
		if v4 != nil {
			runner, argv, expected := (*v4).A, (*v4).B, (*v4).C
			commands = append(commands, F2pCommand{Path: path, Runner: runner, Argv: argv, Expected: expected})
		}
	}
	if len(commands) == 0 {
		result.Violations = append(result.Violations, "no-new-tests: no runnable changed test files")
		return nil
	}
	v4, err := f2pPathAt(h, root, ".scratch/tmp")
	if err != nil {
		return err
	}
	ws, err := f2pTemp(h, v4, "f2p-")
	if err != nil {
		return err
	}
	defer func() {
		f2pCleanup(h, ws)
	}()
	red, err := f2pBasePhase(h, root, sha, ws, tests, commands, timeout)
	if err != nil {
		return err
	}
	result.BaseResult = red.Summary
	if !(red.Error == "") {
		result.Violations = append(result.Violations, "base-not-clean-failure: "+red.Error)
	} else {
		green := f2pPhase(h, root, ws, commands, timeout, false, nativeJoin(ws, "head-cargo-target"))
		result.HeadResult = green.Summary
		if !(green.Error == "") {
			result.Violations = append(result.Violations, "head-not-pass: "+green.Error)
		} else if !f2pSameIds(red, green) {
			result.Violations = append(result.Violations, "test-selection-changed: BASE and HEAD executed different test cases")
		}
	}
	f2pEdited(h, root, frozen, "frozen-test-edited", &result.Violations)
	f2pEdited(h, root, nonFrozen, "test-edited-during-verify", &result.Violations)
	return nil
}

func f2pVerify(h *Host, root, base string, testCmd, worker *string, timeout float64) jsonx.Value {
	result := F2pResult{BaseResult: jsonx.Value{}, HeadResult: jsonx.Value{}}
	if err := f2pCheck(h, wsReal(h, root), base, testCmd, worker, timeout, &result); err != nil {
		switch failure := err.(type) {
		case UsageError:
			result.Violations = append(result.Violations, "f2p-error: "+failure.Message)
		}
	}
	ok := len(result.Violations) == 0
	v, err := jsonx.Parse("{\"base_result\":" + result.BaseResult.Encode() + ",\"head_result\":" + result.HeadResult.Encode() + ",\"new_tests\":" + jsonx.Encode(result.NewTests) + ",\"ok\":" + strconv.FormatBool(ok) + ",\"violations\":" + jsonx.Encode(result.Violations) + "}")
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func f2pCLI(h *Host, args []string) byte {
	action, _ := rt.At(args, 0)
	var options []string
	if action == "verify" || action == "freeze" {
		options = slices.Clone(args[1:len(args)])
	} else {
		options = slices.Clone(args)
	}
	usage := "<verify|freeze> [--root DIR] [--base REF] [--test-cmd CMD] [--worker ID] [--timeout SECONDS] [--json]"
	values := []string{"--root", "--base", "--test-cmd", "--worker", "--timeout"}
	stop, err := gateUsage(h, "f2p", options, usage, []string{"--json"}, values)
	if err != nil {
		return 2
	}
	if stop != nil {
		return *stop
	}
	if len(args) == 0 {
		h.Stdio.Eprintln("Usage: dmb-gate f2p <verify|freeze> --root DIR ...")
		return 2
	}
	root := "."
	base := ""
	var worker *string
	var command *string
	timeout := 60.0
	json := false
	i := 1
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--json" {
			json = true
			continue
		}
		value, ok2 := rt.At(args, i)
		if !ok2 {
			break
		}
		i++
		switch flag {
		case "--root":
			root = value
		case "--base":
			base = value
		case "--worker":
			worker = new(value)
		case "--test-cmd":
			command = new(value)
		case "--timeout":
			v, err := rt.ParseFloat(value)
			if err != nil {
				v = 60.0
			}
			timeout = v
		default:
		}
	}
	return f2pRunAction(h, action, root, base, worker, command, timeout, json)
}

func f2pRunAction(h *Host, action, root, base string, worker, command *string, timeout float64, json bool) byte {
	var report jsonx.Value
	switch action {
	case "freeze":
		if worker == nil {
			h.Stdio.Eprintln("f2p freeze requires --worker")
			return 2
		}
		v, err := f2pFreeze(h, wsReal(h, root), *worker)
		if err != nil {
			switch failure := err.(type) {
			case UsageError:
				problem := "f2p-error: " + failure.Message
				v2, err := jsonx.Parse(`{"ok":false,"violations":[` + jsonx.Encode(problem) + "]}")
				if err != nil {
					v2 = jsonx.Value{}
				}
				v = v2
			}
		}
		report = v
	case "verify":
		if base == "" {
			h.Stdio.Eprintln("f2p verify requires --base")
			return 2
		}
		report = f2pVerify(h, root, base, command, worker, timeout)
	default:
		h.Stdio.Eprintln("dmb-gate f2p: unknown subcommand '" + action + "' (expected verify or freeze)")
		return 2
	}
	v2, _ := report.Get("ok")
	ok3 := rt.Or(v2.AsBool(), false)
	if json {
		rulesPrint(h, orderedJSON(report))
	} else if ok3 {
		if action == "freeze" {
			rulesPrint(h, "f2p: frozen "+boardDisplay(report, "path", ""))
		} else {
			rulesPrint(h, "f2p: ok")
		}
	} else {
		for _, violation := range rulesRows(report, "violations") {
			h.Stdio.Eprintln(rt.Or(violation.AsString(), ""))
		}
	}
	if ok3 {
		return 0
	}
	return 1
}
