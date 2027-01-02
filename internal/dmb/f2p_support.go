package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type F2pOutput struct {
	Status sys.Exit
	Stdout []byte
	Stderr []byte
}

// The Blood pipe reader drains its sibling stream while waiting, so a full
// stderr pipe cannot block the child. Keep the streams separate for Git.
func f2pCapture(h *Host, cmd sys.Command) (F2pOutput, error) {
	opts := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return F2pOutput{}, err
	}
	out := []byte(nil)
	errValue := []byte(nil)
	for {
		n, err := child.ReadStdout(&out)
		if err != nil {
			failure := err.(sys.IoError)
			child.Abort()
			return F2pOutput{}, sys.IoError{Kind: failure.Kind, Path: failure.Path}
		}
		if n == 0 {
			break
		}
	}
	for {
		n2, err := child.ReadStderr(&errValue)
		if err != nil {
			failure := err.(sys.IoError)
			child.Abort()
			return F2pOutput{}, sys.IoError{Kind: failure.Kind, Path: failure.Path}
		}
		if n2 == 0 {
			break
		}
	}
	v, err := child.CloseExit()
	if err != nil {
		return F2pOutput{}, err
	}
	return F2pOutput{Status: v, Stdout: out, Stderr: errValue}, nil
}

func f2pGitBytes(h *Host, root string, args []string) ([]byte, error) {
	cmd := sys.NewCommand("git")
	cmd.Args = []string{"-C", root}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	out, err := f2pCapture(h, cmd)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: "git spawn failed: " + gateMapError(failure.Kind)}
	}
	if out.Status != sys.ExitCode(0) {
		errValue := rt.Trim(rt.Lossy(out.Stderr))
		v, _ := rt.At(args, 0)
		return nil, UsageError{Message: "git " + v + ": " + errValue}
	}
	return out.Stdout, nil
}

func f2pGitPaths(data []byte) []string {
	var paths []string
	var seen rt.Set[string]
	for _, item := range rt.Split(rt.Lossy(data), "\x00") {
		if !(item == "") && !seen.Has(item) {
			seen.Insert(item)
			paths = append(paths, item)
		}
	}
	rt.Sort(paths)
	return paths
}

func f2pPathAt(h *Host, root, relative string) (string, error) {
	path := root
	for _, part := range rt.Split(relative, "/") {
		if part == "" || part == "." || part == ".." || strings.Contains(part, "\\") || strings.Contains(part, ":") || strings.Contains(part, "\x00") {
			return "", UsageError{Message: "invalid repo-relative path: " + simDebug(relative)}
		}
		path = nativeJoin(path, part)
		meta, err := h.Fs.Lstat(path)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return "", UsageError{Message: simDebug(relative) + ": " + gateMapError(failure2.Kind)}
			}
		}
		if meta.Kind == sys.KindSymlink {
			return "", UsageError{Message: "linked path is not allowed: " + simDebug(relative)}
		}
		if meta.Kind != sys.KindFile && meta.Kind != sys.KindDir {
			return "", UsageError{Message: "not a regular path: " + simDebug(relative)}
		}
	}
	return path, nil
}

func f2pIsScratch(path string) bool {
	v, _ := rt.At(rt.SplitN(path, "/", 2), 0)
	return rt.AsciiLower(v) == ".scratch"
}

func f2pJs(path string) bool {
	for _, ext := range []string{"js", "jsx", "ts", "tsx", "mjs", "cjs"} {
		if strings.HasSuffix(path, ".test."+ext) {
			return true
		}
	}
	return false
}

func f2pIsTest(path string) bool {
	if f2pIsScratch(path) {
		return false
	}
	parts := rt.Split(path, "/")
	name, ok := rt.Pop(&parts)
	if !ok {
		return false
	}
	return slices.Contains(parts, "tests") || slices.Contains(parts, "__tests__") || strings.HasPrefix(name, "test_") && strings.HasSuffix(name, ".py") || strings.HasSuffix(name, "_test.py") || strings.HasSuffix(name, "_test.go") || f2pJs(name)
}

func f2pReadTest(h *Host, root, path string) ([]byte, error) {
	file, err := f2pPathAt(h, root, path)
	if err != nil {
		return nil, err
	}
	if !f2pRegular(h, file) {
		return nil, UsageError{Message: "not a regular test file: " + path}
	}
	data, err := h.Fs.Read(file)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: "read " + path + ": " + gateMapError(failure.Kind)}
	}
	return data, nil
}

func f2pRegular(h *Host, path string) bool {
	meta, err := h.Fs.StatFollow(path)
	if err != nil {
		return false
	}
	return meta.Kind == sys.KindFile
}

func f2pRustTarget(h *Host, root, path string) *rt.Tuple2[string, string] {
	parts := rt.Split(path, "/")
	name, ok := rt.Pop(&parts)
	if !ok {
		return nil
	}
	if !strings.HasSuffix(name, ".rs") || len(name) <= 3 {
		return nil
	}
	target := name[:len(name)-3]
	if name == "main.rs" && len(parts) >= 2 && parts[len(parts)-2] == "tests" {
		v, ok2 := rt.Pop(&parts)
		if !ok2 {
			return nil
		}
		target = v
	}
	v2, _ := rt.Pop(&parts)
	if v2 != "tests" {
		return nil
	}
	parts = append(parts, "Cargo.toml")
	manifest := strings.Join(parts, "/")
	if !f2pRegular(h, nativeJoin(root, manifest)) {
		return nil
	}
	return new(rt.Tuple2[string, string]{A: target, B: manifest})
}

func f2pRunnerFor(h *Host, root, path string) *string {
	if strings.HasSuffix(path, ".py") {
		if f2pRegular(h, nativeJoin(root, "pytest.ini")) || f2pRegular(h, nativeJoin(root, ".pytest.ini")) || !(harnessPath(h, "pytest") == "") {
			return new("pytest")
		}
		return new("unittest")
	}
	if f2pJs(path) {
		return new("node")
	}
	if strings.HasSuffix(path, "_test.go") && f2pRegular(h, nativeJoin(root, "go.mod")) {
		return new("go")
	}
	if f2pRustTarget(h, root, path) != nil {
		return new("cargo")
	}
	return nil
}

func f2pFinishWords(words *[]string, cur string, quote uint32, escaped, started bool) error {
	if quote != 0 {
		return UsageError{Message: "unterminated quote in test command"}
	}
	if started {
		var v string
		if escaped {
			v = cur + "\\"
		} else {
			v = cur
		}
		*words = append(*words, v)
	}
	if len(*words) == 0 {
		return UsageError{Message: "empty test command"}
	}
	return nil
}

func f2pCommandWords(command string) ([]string, error) {
	var words []string
	var cur strings.Builder
	var quote uint32
	started := false
	escaped := false
	for c := range rt.Chars(command) {
		if escaped {
			cur.WriteRune(rune(c))
			escaped = false
			continue
		}
		if sys.Target() != sys.Windows && c == 92 && quote != 39 {
			escaped = true
			started = true
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			} else {
				cur.WriteRune(rune(c))
			}
		} else if c == 39 || c == 34 {
			if c == 39 {
				quote = 39
			} else {
				quote = 34
			}
			started = true
		} else if rt.IsSpace(c) {
			if started {
				words = append(words, cur.String())
				cur.Reset()
				started = false
			}
		} else {
			cur.WriteRune(rune(c))
			started = true
		}
	}
	if err := f2pFinishWords(&words, cur.String(), quote, escaped, started); err != nil {
		return nil, err
	}
	return words, nil
}

func f2pTemp(h *Host, parent, prefixValue string) (string, error) {
	if err := h.Fs.MakeDirAll(parent); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	id := prefixValue + strconv.Itoa(int(sys.PID()))
	sequence := h.Clock.Now()
	for i := range 128 {
		path := nativeJoin(parent, id+"-"+strconv.Itoa(sequence+i))
		if err := h.Fs.CreateDir(path); err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.Exists {
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return "", UsageError{Message: gateMapError(failure2.Kind)}
			}
		}
		return path, nil
	}
	return "", UsageError{Message: "could not create unique temporary workspace"}
}

func f2pCleanup(h *Host, path string) {
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return
	}
	if info.Kind == sys.KindDir {
		_ = h.Fs.RemoveTree(path)
	}
}

type F2pCheckout struct {
	Dest     string
	HooksDir string
}

func f2pWorktree(h *Host, root, refName string, target F2pCheckout) error {
	hooks := rt.Replace(target.HooksDir, "\\", "/")
	if _, err := f2pGitBytes(h, root, []string{"-c", "core.hooksPath=" + hooks, "worktree", "add", "--detach", target.Dest, refName}); err != nil {
		return err
	}
	return nil
}

func f2pRemoveWorktree(h *Host, root, dest string) {
	if _, err := f2pGitBytes(h, root, []string{"worktree", "remove", "--force", dest}); err != nil {
		_ = []byte(nil)
	}
	if _, err := f2pGitBytes(h, root, []string{"worktree", "prune"}); err != nil {
		_ = []byte(nil)
	}
}

func f2pExe(raw string) string {
	parts := rt.Split(rt.Replace(raw, "\\", "/"), "/")
	v, _ := rt.Pop(&parts)
	name := rt.AsciiLower(v)
	dots := rt.Split(name, ".")
	if len(dots) <= 1 {
		return name
	}
	_, _ = rt.Pop(&dots)
	stem := strings.Join(dots, ".")
	if stem == "" {
		return name
	}
	return stem
}

func f2pOverride(args *[]string, file string, detected bool) (*string, error) {
	if len(*args) == 0 {
		return nil, UsageError{Message: "empty test command"}
	}
	exe := f2pExe((*args)[0])
	if (exe == "uv" || exe == "poetry") && len(*args) > 2 && (*args)[1] == "run" {
		exe = f2pExe((*args)[2])
	}
	if exe == "py" || strings.HasPrefix(exe, "python") {
		end := len(*args)
		for i := 1; i < end; i++ {
			if (*args)[i-1] == "-m" {
				exe = rt.AsciiLower((*args)[i])
				break
			}
		}
	}
	selector := false
	for i := range len(*args) {
		if (*args)[i] != "{files}" {
			continue
		}
		if selector {
			return nil, UsageError{Message: "use {files} once as a separate argument"}
		}
		selector = true
		(*args)[i] = file
	}
	if !detected {
		return nil, nil
	}
	for _, name := range []string{"pytest", "unittest", "node", "go", "cargo"} {
		if exe == name {
			return new(exe), nil
		}
	}
	if selector {
		return new("auto"), nil
	}
	return nil, UsageError{Message: "a test wrapper must take {files} as a separate argument"}
}

func f2pPython(h *Host) string {
	if !(harnessPath(h, "python3") == "") {
		return "python3"
	}
	if !(harnessPath(h, "python") == "") {
		return "python"
	}
	return "py"
}

func f2pInsert(args []string, marker string, extra []string) []string {
	var out []string
	added := false
	for _, word := range args {
		if !added && word == marker {
			if marker == "--test" {
				out = append(out, word)
			}
			for _, item := range extra {
				out = append(out, item)
			}
			added = true
			if marker == "--test" {
				continue
			}
		}
		out = append(out, word)
	}
	if !added {
		for _, item := range extra {
			out = append(out, item)
		}
	}
	return out
}

func f2pGoArgv(args *[]string, path, parent string, data []byte) (rt.Set[string], error) {
	if !strings.HasSuffix(path, "_test.go") || slices.Contains(*args, "./"+path) {
		return rt.Set[string]{}, UsageError{Message: "Go tests must run as a package, not as a file argument"}
	}
	var expected rt.Set[string]
	var names []string
	pat := compileRule(`^\s*func\s+((?:Test|Example|Fuzz)\w*)\s*\(`)
	for _, line := range rt.Lines(rt.Lossy(data)) {
		found := findRule(pat, line, 0)
		if found == nil {
			continue
		}
		name := found.Groups[1]
		if !expected.Has(name) {
			expected.Insert(name)
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return rt.Set[string]{}, UsageError{Message: "no Go test functions found in " + path}
	}
	rt.Sort(names)
	var clean []string
	for _, word := range *args {
		if word != "./..." {
			clean = append(clean, word)
		}
	}
	clean = append(clean, "-json")
	clean = append(clean, "-count=1")
	clean = append(clean, "-run")
	clean = append(clean, "^("+strings.Join(names, "|")+")$")
	var v string
	if parent == "." {
		v = "."
	} else {
		v = "./" + parent
	}
	clean = append(clean, v)
	*args = clean
	return expected, nil
}

func f2pCommandFor(h *Host, root, path string, data []byte, overrideCmd *[]string) (*rt.Tuple3[string, []string, rt.Set[string]], error) {
	file := "./" + path
	detected := f2pRunnerFor(h, root, path)
	var args []string
	runner := ""
	if overrideCmd != nil {
		args = slices.Clone(*overrideCmd)
		v, err := f2pOverride(&args, file, detected != nil)
		if err != nil {
			return nil, err
		}
		if v == nil {
			return nil, nil
		}
		runner = *v
	} else {
		if detected == nil {
			return nil, nil
		}
		runner = *detected
		if runner == "pytest" || runner == "unittest" {
			args = []string{f2pPython(h), "-B", "-m", runner}
		} else if runner == "node" {
			args = []string{"node", "--test"}
		} else {
			args = []string{runner, "test"}
		}
	}
	return f2pCommandForFile(h, root, path, data, file, &args, runner)
}

func f2pCommandForFile(h *Host, root, path string, data []byte, file string, args *[]string, runner string) (*rt.Tuple3[string, []string, rt.Set[string]], error) {
	parts := rt.Split(path, "/")
	name, ok := rt.Pop(&parts)
	if !ok {
		name = path
	}
	var parent string
	if len(parts) == 0 {
		parent = "."
	} else {
		parent = strings.Join(parts, "/")
	}
	var expected rt.Set[string]
	switch runner {
	case "pytest":
		*args = f2pInsert(*args, "--", []string{"-vv", "--color=no", "-o", "console_output_style=classic"})
		if !slices.Contains(*args, file) {
			*args = append(*args, file)
		}
	case "unittest":
		if !slices.Contains(*args, file) {
			if !slices.Contains(*args, "discover") {
				*args = append(*args, "discover")
			}
			*args = append(*args, "-s")
			*args = append(*args, "./"+parent)
			*args = append(*args, "--pattern="+name)
		}
		*args = append(*args, "-v")
	case "node":
		if !slices.Contains(*args, "--test") {
			return nil, UsageError{Message: "node command must use --test"}
		}
		*args = f2pInsert(*args, "--test", []string{"--test-reporter=tap"})
		if !slices.Contains(*args, file) {
			*args = append(*args, file)
		}
	case "go":
		v, err := f2pGoArgv(args, path, parent, data)
		if err != nil {
			return nil, err
		}
		expected = v
	case "cargo":
		errValue := "Cargo tests must run as an integration target, not as a file argument"
		found := f2pRustTarget(h, root, path)
		if found == nil {
			return nil, UsageError{Message: errValue}
		}
		target, manifest := (*found).A, (*found).B
		if slices.Contains(*args, file) {
			return nil, UsageError{Message: errValue}
		}
		*args = f2pInsert(*args, "--", []string{"--manifest-path", manifest, "--test", target, "--color", "never"})
	default:
	}
	return new(rt.Tuple3[string, []string, rt.Set[string]]{A: runner, B: *args, C: expected}), nil
}

func f2pRunTestCmd(h *Host, argv []string, cwd, workspace string, timeoutS float64, cargoTarget string) (*int32, string) {
	if len(argv) == 0 {
		return new(int32(1)), "empty command"
	}
	cmd := sys.NewCommand(argv[0])
	end := len(argv)
	for i := 1; i < end; i++ {
		cmd.Args = append(cmd.Args, argv[i])
	}
	cmd.Cwd = cwd
	env := []string{"TMPDIR=" + workspace, "TMP=" + workspace, "TEMP=" + workspace, "PYTHONDONTWRITEBYTECODE=1", "PYTHONIOENCODING=utf-8", "NO_COLOR=1", "CARGO_TARGET_DIR=" + cargoTarget}
	reserved := []string{"TMPDIR", "TMP", "TEMP", "PYTHONDONTWRITEBYTECODE", "PYTHONIOENCODING", "NO_COLOR", "CARGO_TARGET_DIR"}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		var v string
		if sys.Target() == sys.Windows {
			v = rt.AsciiUpper(key)
		} else {
			v = key
		}
		if slices.Contains(reserved, v) {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd.Env = new(env)
	var seconds float64
	if timeoutS >= 0.1 {
		seconds = timeoutS
	} else {
		seconds = 0.1
	}
	if seconds >= 18446744073.0 {
		cmd.TimeoutNs = math.MaxInt
	} else {
		cmd.TimeoutNs = int(math.Round(seconds * 1000000000.0))
	}
	output, err := f2pCapture(h, cmd)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.TimedOut {
			return nil, "test command timed out"
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return new(int32(1)), "failed to spawn " + argv[0] + ": " + gateMapError(failure2.Kind)
		}
	}
	combined := rt.Lossy(output.Stdout)
	if len(output.Stderr) != 0 {
		if !(combined == "") && !strings.HasSuffix(combined, "\n") {
			combined += "\n"
		}
		combined += rt.Lossy(output.Stderr)
	}
	var code int32
	if output.Status.Exited() {
		code = int32(output.Status.Number)
	} else {
		code = 1
	}
	return new(code), combined
}
