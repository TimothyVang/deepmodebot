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

var arenaCaches []string = []string{"__pycache__", ".pytest_cache", "node_modules", ".venv", "venv", "target", ".next", ".nuxt", ".turbo", ".mypy_cache", ".ruff_cache"}

var arenaSkip []string = []string{".git", ".scratch", ".worktrees"}

type ArenaOptions struct {
	Root       string
	Base       string
	Candidates []string
	File       string
	Command    *string
	Timeout    float64
	JSON       bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ArenaOptions) SetDefaults() {
	v.Root = "."
	v.Timeout = 60.0
}

type ArenaTarget struct {
	Label     string
	Source    string
	Directory bool
}

type ArenaTrial struct {
	Cause       *string  `json:"cause"`
	EditedFiles []string `json:"edited_files"`
	Executed    *int     `json:"executed,omitempty"`
	ExitCode    *int32   `json:"exit_code"`
	Failed      *int     `json:"failed,omitempty"`
	Output      string   `json:"output"`
	Passed      *int     `json:"passed,omitempty"`
	Runner      string   `json:"runner"`
	Status      string   `json:"status"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ArenaTrial) SetDefaults() {
	v.Status = "error"
}

type ArenaReport struct {
	Violations []string
	File       *string
	Base       *ArenaTrial
	Results    rt.Map[string, ArenaTrial]
	Ranking    []string
	Failing    []string
}

func arenaDigest(h *Host, root string, skip []string) rt.Map[string, string] {
	var digest rt.Map[string, string]
	stack := []string{""}
	for !(len(stack) == 0) {
		parent, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		v, _ := h.Fs.List(nativeJoin(root, parent))
		for _, item := range v {
			if slices.Contains(arenaCaches, item.Name) || parent == "" && slices.Contains(skip, item.Name) {
				continue
			}
			var rel string
			if parent == "" {
				rel = item.Name
			} else {
				rel = parent + "/" + item.Name
			}
			path := nativeJoin(root, rel)
			meta, err := h.Fs.Lstat(path)
			if err != nil {
				continue
			}
			if meta.Kind == sys.KindSymlink {
				link, err := h.Fs.ReadLink(path)
				if err != nil {
					link = "<reparse-point>"
				}
				digest.Insert(rt.Replace(rel, "\\", "/"), "link:"+link)
			} else if meta.Kind == sys.KindDir {
				stack = append(stack, rel)
			} else if meta.Kind == sys.KindFile {
				data, err := h.Fs.Read(path)
				if err != nil {
					continue
				}
				digest.Insert(rt.Replace(rel, "\\", "/"), hex.EncodeToString(rt.SHA256(data)))
			}
		}
	}
	return digest
}

func arenaChanged(before, after rt.Map[string, string], changed *rt.Set[string]) {
	for _, key := range before.Keys() {
		if !rt.Equal(before.Lookup(key), after.Lookup(key)) {
			changed.Insert(key)
		}
	}
	for _, key2 := range after.Keys() {
		if !before.Has(key2) {
			changed.Insert(key2)
		}
	}
}

func arenaCopy(h *Host, src, dst string) error {
	if err := h.Fs.MakeDirAll(dst); err != nil {
		return err
	}
	stack := []string{""}
	for !(len(stack) == 0) {
		parent, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		v, err := h.Fs.List(nativeJoin(src, parent))
		if err != nil {
			return err
		}
		for _, entry := range v {
			if slices.Contains(arenaCaches, entry.Name) || parent == "" && slices.Contains(arenaSkip, entry.Name) {
				continue
			}
			var rel string
			if parent == "" {
				rel = entry.Name
			} else {
				rel = parent + "/" + entry.Name
			}
			path := nativeJoin(src, rel)
			target := nativeJoin(dst, rel)
			meta, err := h.Fs.Lstat(path)
			if err != nil {
				continue
			}
			if meta.Kind == sys.KindDir {
				if err := h.Fs.MakeDirAll(target); err != nil {
					return err
				}
				stack = append(stack, rel)
			} else if meta.Kind == sys.KindFile {
				if _, err := h.Fs.CopyFile(path, target); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func arenaRef(h *Host, root, spec string) (string, error) {
	bytesValue, err := f2pGitBytes(h, root, []string{"rev-parse", "--verify", "--end-of-options", spec + "^{commit}"})
	if err != nil {
		return "", err
	}
	return rt.Trim(rt.Lossy(bytesValue)), nil
}

func arenaResolve(h *Host, root, spec string) (ArenaTarget, error) {
	if wsIsDir(h, spec) {
		return ArenaTarget{Label: spec, Source: wsReal(h, spec), Directory: true}, nil
	}
	sha, err := arenaRef(h, root, spec)
	if err != nil {
		return ArenaTarget{}, UsageError{Message: "candidate is neither a directory nor a commit: " + simDebug(spec)}
	}
	return ArenaTarget{Label: spec, Source: sha}, nil
}

func arenaLocate(h *Host, root, spec string) (string, []byte, error) {
	var full string
	if rt.IsAbsolute(spec) {
		full = spec
	} else {
		full = nativeJoin(root, spec)
	}
	found2 := fenceRelative(root, full)
	if found2 == nil {
		found := fenceRelative(root, wsReal(h, full))
		if found == nil {
			return "", nil, UsageError{Message: "test file must be inside --root: " + spec}
		}
		found2 = new(*found)
	}
	rel := *found2
	file, err := f2pPathAt(h, root, rel)
	if err != nil {
		return "", nil, err
	}
	if !fileExists(h, file) {
		return "", nil, UsageError{Message: "test file not found: " + spec}
	}
	v, err := f2pReadTest(h, root, rel)
	if err != nil {
		return "", nil, err
	}
	return rel, v, nil
}

func arenaExecuted(runner string, exit int32, output, path string, expected rt.Set[string]) *ArenaTrial {
	found := f2pExecuted(runner, output, path, expected)
	if found == nil {
		found = new([]rt.Tuple2[string, bool]{})
	}
	cases := *found
	if !(len(cases) == 0) {
		failed := f2pFailed(cases)
		trial := ArenaTrial{Executed: new(len(cases)), Failed: new(failed), Passed: new(len(cases) - failed), Status: "error"}
		var failCode bool
		switch runner {
		case "cargo":
			failCode = exit == 101
		case "auto":
			failCode = exit == 1 || exit == 101
		default:
			failCode = exit == 1
		}
		if failed == 0 && exit == 0 {
			trial.Status = "pass"
		} else if failed > 0 && failCode {
			var missing bool
			switch runner {
			case "pytest", "unittest", "auto":
				missing = f2pPythonMissing(output)
			case "node":
				missing = f2pNodeCaseMissingCount(output) > 0
			default:
				missing = false
			}
			trial.Status = "fail"
			var v string
			if missing {
				v = "missing-symbol"
			} else {
				v = "assertion"
			}
			trial.Cause = new(v)
		} else {
			trial.Cause = new("unclassified")
		}
		return new(trial)
	}
	return nil
}

func arenaClassify(runner string, code *int32, output, path string, expected rt.Set[string]) ArenaTrial {
	if code == nil {
		return ArenaTrial{Status: "timeout", Cause: new("timeout")}
	}
	broken := f2pSyntaxBroken(output)
	unexec := f2pNotExecuted(output)
	if !broken && !unexec {
		if found := arenaExecuted(runner, *code, output, path, expected); found != nil {
			return *found
		}
		if *code == 0 || *code == 5 {
			none := compileRule(`(?i)^(?:=+ no tests ran\b.*|Ran 0 tests?\b.*|NO TESTS RAN\b.*|# tests 0\s*|running 0 tests\s*|.*\bno tests to run\b.*)$`)
			for _, line := range rt.Lines(output) {
				if findRule(none, line, 0) != nil {
					return ArenaTrial{Status: "no-tests", Cause: new("no-tests")}
				}
			}
		}
	}
	if !broken && f2pMissingSymbolFailure(runner, *code, output) {
		return ArenaTrial{Status: "fail", Cause: new("missing-symbol")}
	}
	compile := compileRule(`\[build failed\]|^error(?:\[E\d+\])?:|^# command-line-arguments`)
	for _, line := range rt.Lines(output) {
		if findRule(compile, line, 0) != nil {
			return ArenaTrial{Cause: new("compile"), Status: "error"}
		}
	}
	var v string
	if broken || unexec {
		v = "collection"
	} else {
		v = "unclassified"
	}
	return ArenaTrial{Cause: new(v), Status: "error"}
}

type ArenaRank struct {
	Label  string
	Status byte
	Passed int
	Index  int
}

func arenaOrder(a, b ArenaRank) int {
	if a.Status != b.Status {
		if a.Status < b.Status {
			return -1
		}
		return 1
	}
	if a.Passed != b.Passed {
		if a.Passed > b.Passed {
			return -1
		}
		return 1
	}
	if a.Index < b.Index {
		return -1
	}
	if a.Index > b.Index {
		return 1
	}
	return 0
}

func arenaRank(labels []string, report *ArenaReport) {
	var ranked []ArenaRank
	for i := range len(labels) {
		found := report.Results.Lookup(labels[i])
		if found == nil {
			continue
		}
		run := *found
		var status byte
		switch run.Status {
		case "pass":
			status = 0
		case "fail":
			status = 1
		case "error":
			status = 2
		default:
			status = 3
		}
		ranked = append(ranked, ArenaRank{Label: labels[i], Status: status, Passed: rt.Or(run.Passed, 0), Index: i})
	}
	slices.SortStableFunc(ranked, arenaOrder)
	for _, row := range ranked {
		report.Ranking = append(report.Ranking, row.Label)
		if row.Status != 0 {
			report.Failing = append(report.Failing, row.Label)
		}
	}
}

func arenaJudge(base ArenaTrial, results rt.Map[string, ArenaTrial]) []string {
	var issues []string
	var idle []string
	errorsValue := base.Status == "error"
	passing := 0
	var causes rt.Set[string]
	var edits rt.Map[string, []string]
	if !(len(base.EditedFiles) == 0) {
		edits.Insert("BASE", slices.Clone(base.EditedFiles))
	}
	if base.Status == "no-tests" {
		idle = append(idle, "BASE")
	}
	keys := slices.Clone(results.Keys())
	rt.Sort(keys)
	for _, key := range keys {
		found := results.Lookup(key)
		if found == nil {
			continue
		}
		trial := *found
		if !(len(trial.EditedFiles) == 0) {
			edits.Insert(key, slices.Clone(trial.EditedFiles))
		}
		if trial.Status == "no-tests" {
			idle = append(idle, key)
		}
		if trial.Status != "error" {
			errorsValue = false
		}
		if trial.Status == "pass" {
			passing++
		}
		causes.Insert(rt.Or(trial.Cause, "unknown"))
	}
	edited := slices.Clone(edits.Keys())
	rt.Sort(edited)
	for _, key2 := range edited {
		issues = arenaEditPreview(issues, edits, key2)
	}
	if !(len(idle) == 0) {
		issues = append(issues, "no-tests-executed: "+strings.Join(idle, ", "))
	}
	cause := rt.Or(base.Cause, "unknown")
	if errorsValue {
		issues = append(issues, "test-errors-on-all: the test cannot be collected or compiled anywhere: "+cause)
	}
	if !(len(issues) == 0) {
		return issues
	}
	if base.Status == "pass" {
		issues = append(issues, "base-passes: the test does not exercise the task; BASE must fail cleanly")
	} else if base.Status != "fail" {
		issues = append(issues, "base-not-clean-failure: BASE "+base.Status+" ("+cause+")")
	}
	if passing == len(keys) {
		issues = append(issues, "test-passes-everywhere: every candidate passes, so the test does not discriminate")
	} else if passing == 0 {
		listed := strings.Join(slopUnique(causes), ", ")
		issues = append(issues, "test-fails-everywhere: no candidate passes ("+listed+"); the test is toxic or over-specific")
	}
	return issues
}

func arenaEditPreview(issues []string, edits rt.Map[string, []string], key2 string) []string {
	found := edits.Lookup(key2)
	if found == nil {
		return issues
	}
	paths := *found
	var preview []string
	for i := range min(len(paths), 5) {
		preview = append(preview, paths[i])
	}
	issues = append(issues, "test-edited-candidate-files: "+key2+": "+strings.Join(preview, ", "))
	return issues
}

type ArenaCommand struct {
	Runner   string
	Argv     []string
	Expected rt.Set[string]
}

func arenaTail(output string) string {
	i := len(output)
	n := 0
	for i > 0 && n < 3000 {
		i--
		if output[i]&192 != 128 {
			n++
		}
	}
	return output[i:len(output)]
}

// A command resolved on BASE must run unchanged against every candidate.
func arenaTrial(h *Host, root string, target ArenaTarget, workspace string, index int, rel string, data []byte, overrideWords *[]string, timeout float64, cmd *ArenaCommand) (ArenaTrial, error) {
	checkout := nativeJoin(workspace, "checkout-"+strconv.Itoa(index))
	runWs := nativeJoin(workspace, "run-"+strconv.Itoa(index))
	if err := h.Fs.MakeDirAll(runWs); err != nil {
		return ArenaTrial{}, err
	}
	var original rt.Map[string, string]
	if target.Directory {
		original = arenaDigest(h, target.Source, arenaSkip)
		if err := arenaCopy(h, target.Source, checkout); err != nil {
			return ArenaTrial{}, err
		}
	} else if err := f2pWorktree(h, root, target.Source, F2pCheckout{Dest: checkout, HooksDir: nativeJoin(workspace, "no-hooks")}); err != nil {
		return ArenaTrial{}, err
	}
	defer func() {
		if !target.Directory {
			f2pRemoveWorktree(h, root, checkout)
		}
	}()
	if cmd.Runner == "" {
		v, err := f2pCommandFor(h, checkout, rel, data, overrideWords)
		if err != nil {
			return ArenaTrial{}, err
		}
		if v == nil {
			return ArenaTrial{}, UsageError{Message: "no runnable test runner for " + rel}
		}
		runner, argv, expected := (*v).A, (*v).B, (*v).C
		cmd.Runner = runner
		cmd.Argv = slices.Clone(argv)
		cmd.Expected = rt.Clone(expected)
	}
	dest, err := f2pPathAt(h, checkout, rel)
	if err != nil {
		return ArenaTrial{}, err
	}
	if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), dest)); result.Err == nil {
		if err := h.Fs.MakeDirAll(result.Value); err != nil {
			return ArenaTrial{}, err
		}
	}
	if err := h.Fs.WriteAtomic(dest, data); err != nil {
		return ArenaTrial{}, err
	}
	before := arenaDigest(h, checkout, []string{".git"})
	code, output := f2pRunTestCmd(h, cmd.Argv, checkout, runWs, timeout, nativeJoin(runWs, "cargo-target"))
	var moved rt.Set[string]
	arenaChanged(before, arenaDigest(h, checkout, []string{".git"}), &moved)
	if target.Directory {
		arenaChanged(original, arenaDigest(h, target.Source, arenaSkip), &moved)
	}
	run := arenaClassify(cmd.Runner, code, output, rel, cmd.Expected)
	run.Runner = cmd.Runner
	run.ExitCode = code
	run.Output = arenaTail(output)
	run.EditedFiles = slopUnique(moved)
	return run, nil
}

func arenaRun(h *Host, opts ArenaOptions, report *ArenaReport) error {
	if !rt.IsFinite(opts.Timeout) || opts.Timeout <= 0.0 {
		return UsageError{Message: "test timeout must be positive and finite"}
	}
	root := wsReal(h, opts.Root)
	top, err := f2pGitBytes(h, root, []string{"rev-parse", "--show-toplevel"})
	if err != nil {
		return err
	}
	if wsKey(root) != wsKey(wsReal(h, rt.Trim(rt.Lossy(top)))) {
		return UsageError{Message: "--root must be the Git worktree root"}
	}
	rel, data, err := arenaLocate(h, root, opts.File)
	if err != nil {
		return err
	}
	report.File = new(rel)
	if len(opts.Candidates) < 2 {
		return UsageError{Message: "arena needs at least two candidates"}
	}
	var seen rt.Set[string]
	for _, label := range opts.Candidates {
		if label == "BASE" || seen.Has(label) {
			return UsageError{Message: "duplicate or reserved candidate name"}
		}
		seen.Insert(label)
	}
	v, err := arenaRef(h, root, opts.Base)
	if err != nil {
		return err
	}
	targets := []ArenaTarget{ArenaTarget{Label: "BASE", Source: v}}
	for _, spec := range opts.Candidates {
		v2, err := arenaResolve(h, root, spec)
		if err != nil {
			return err
		}
		targets = append(targets, v2)
	}
	var overrideWords *[]string
	if opts.Command != nil {
		v2, err := f2pCommandWords(*opts.Command)
		if err != nil {
			return err
		}
		overrideWords = new(v2)
	}
	parent, err := f2pPathAt(h, root, ".scratch/tmp")
	if err != nil {
		return err
	}
	workspace, err := f2pTemp(h, parent, "arena-")
	if err != nil {
		return err
	}
	defer func() {
		f2pCleanup(h, workspace)
	}()
	if err := h.Fs.MakeDirAll(nativeJoin(workspace, "no-hooks")); err != nil {
		return err
	}
	cmd := ArenaCommand{Expected: rt.Set[string]{}}
	var results rt.Map[string, ArenaTrial]
	for i := range len(targets) {
		trial, err := arenaTrial(h, root, targets[i], workspace, i, rel, data, overrideWords, opts.Timeout, &cmd)
		if err != nil {
			return err
		}
		results.Insert(targets[i].Label, trial)
	}
	found := results.Remove("BASE")
	if found == nil {
		return UsageError{Message: "missing base result"}
	}
	base := *found
	report.Violations = arenaJudge(base, results)
	report.Base = new(base)
	report.Results = results
	if len(report.Violations) == 0 {
		arenaRank(opts.Candidates, report)
	}
	return nil
}

func arenaJSON(report ArenaReport) string {
	keys := slices.Clone(report.Results.Keys())
	rt.Sort(keys)
	var matrix []string
	var results []string
	for _, key := range keys {
		found := report.Results.Lookup(key)
		if found == nil {
			continue
		}
		trial := *found
		label := jsonx.Encode(key)
		matrix = append(matrix, label+":"+jsonx.Encode(trial.Status))
		results = append(results, label+":"+jsonx.Encode(trial))
	}
	fields := []string{"\"base\":" + jsonx.Encode(report.Base), "\"failing\":" + jsonx.Encode(report.Failing), "\"matrix\":{" + strings.Join(matrix, ",") + "}", "\"ok\":" + strconv.FormatBool(len(report.Violations) == 0), "\"ranking\":" + jsonx.Encode(report.Ranking), "\"results\":{" + strings.Join(results, ",") + "}", "\"test\":" + jsonx.Encode(report.File), "\"violations\":" + jsonx.Encode(report.Violations)}
	return "{" + strings.Join(fields, ",") + "}"
}

func arenaArgs(args []string) ArenaOptions {
	opts := ArenaOptions{Root: ".", Timeout: 60.0}
	var i int
	v, _ := rt.At(args, 0)
	if v == "run" {
		i = 1
	} else {
		i = 0
	}
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--json" {
			opts.JSON = true
			continue
		}
		if flag == "--candidates" {
			for i < len(args) && !strings.HasPrefix(args[i], "--") {
				opts.Candidates = append(opts.Candidates, args[i])
				i++
			}
			continue
		}
		if i == len(args) {
			break
		}
		value := args[i]
		switch flag {
		case "--root":
			opts.Root = value
		case "--base":
			opts.Base = value
		case "--test":
			opts.File = value
		case "--test-cmd":
			opts.Command = new(value)
		case "--timeout":
			subject := rt.AsciiLower(value)
			switch subject {
			case "nan", "+nan", "-nan", "inf", "+inf", "-inf", "infinity", "+infinity", "-infinity":
				opts.Timeout = 0.0
			default:
				v2, err := rt.ParseFloat(value)
				if err != nil {
					v2 = 60.0
				}
				opts.Timeout = v2
			}
		default:
			continue
		}
		i++
	}
	return opts
}

func arenaCLI(h *Host, args []string) (byte, error) {
	opts := arenaArgs(args)
	if opts.Base == "" || opts.File == "" || len(opts.Candidates) == 0 {
		h.Stdio.Eprintln("dmb-gate arena run requires --root, --base, --candidates, and --test")
		return 2, nil
	}
	report := ArenaReport{Results: rt.Map[string, ArenaTrial]{}}
	if err := arenaRun(h, opts, &report); err != nil {
		switch failure := err.(type) {
		case UsageError:
			report.Violations = append(report.Violations, "arena-error: "+failure.Message)
		case sys.IoError:
			report.Violations = append(report.Violations, "arena-error: "+gateMapError(failure.Kind))
		}
	}
	ok := len(report.Violations) == 0
	if opts.JSON {
		if err := h.Stdio.Write([]byte(arenaJSON(report) + "\n")); err != nil {
			return 0, err
		}
	} else if ok {
		if err := h.Stdio.Write([]byte("arena: discriminating test is valid\n")); err != nil {
			return 0, err
		}
		for i := range len(report.Ranking) {
			label := report.Ranking[i]
			found := report.Results.Lookup(label)
			if found == nil {
				continue
			}
			result := *found
			if err := h.Stdio.Write([]byte(strconv.Itoa(i+1) + ". " + label + ": " + result.Status + "\n")); err != nil {
				return 0, err
			}
		}
		var failing string
		if len(report.Failing) == 0 {
			failing = "none"
		} else {
			failing = strings.Join(report.Failing, ", ")
		}
		if err := h.Stdio.Write([]byte("failing: " + failing + "\n")); err != nil {
			return 0, err
		}
	} else {
		for _, violation := range report.Violations {
			h.Stdio.Eprintln(violation)
		}
	}
	if ok {
		return 0, nil
	}
	return 1, nil
}
