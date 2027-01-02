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

func freezeExcludedKey(key string) bool {
	upper := rt.AsciiUpper(key)
	v2 := []string{"TMPDIR", "TMP", "TEMP"}
	var v string
	if sys.Target() == sys.Windows {
		v = upper
	} else {
		v = key
	}
	if ciIn(v2, v) {
		return true
	}
	for _, prefixValue := range []string{"AWS_", "AZURE_", "GOOGLE_", "GCLOUD_", "VERTEX_", "BEDROCK_", "ANTHROPIC_", "OPENAI_", "CODEX_", "GEMINI_", "CLAUDE_CODE_USE_", "OMP_AUTH_BROKER_", "PI_AUTH_BROKER_"} {
		if strings.HasPrefix(upper, prefixValue) {
			return true
		}
	}
	for _, suffix := range []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "CREDENTIALS", "COOKIES", "PAT"} {
		if strings.HasSuffix(upper, suffix) || strings.HasSuffix(upper, suffix+"_ID") {
			return true
		}
	}
	return false
}

func freezeEnvironment(h *Host, tmp string) []string {
	env := []string{"TMPDIR=" + tmp, "TEMP=" + tmp, "TMP=" + tmp}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if freezeExcludedKey(key) {
			continue
		}
		val, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+val)
	}
	return env
}

// Read only the temporary phase output consumed by the oracle. A single deadline
// covers draining TAP and waiting for process exit, including descendants.
func freezeDrain(h *Host, child *sys.Child, deadline int) (string, error) {
	data := []byte(nil)
	chunk := []byte(nil)
	for {
		now := h.Clock.Now()
		if now >= deadline {
			return "", sys.IoError{Kind: sys.TimedOut, Path: ""}
		}
		chunk = chunk[:0]
		n, err := child.ReadStdoutWithin(&chunk, deadline-now)
		if err != nil {
			return "", err
		}
		if n == 0 {
			break
		}
		if len(data)+n > 16777216 {
			return "", UsageError{Message: "outcome oracle TAP exceeds 16 MiB"}
		}
		data = append(data, chunk...)
	}
	now := h.Clock.Now()
	ok := now >= deadline
	if !ok {
		v, err := child.WaitWithin(deadline - now)
		if err != nil {
			return "", err
		}
		ok = v == nil
	}
	if ok {
		return "", sys.IoError{Kind: sys.TimedOut, Path: ""}
	}
	return rt.Lossy(data), nil
}

func freezeRunNode(h *Host, project string, files []string, timeoutNs int) (jsonx.Value, error) {
	tmp, err := workflowInside(h, project, ".scratch/tmp")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := f2pMkdir(h, tmp); err != nil {
		return jsonx.Value{}, err
	}
	cmd := sys.NewCommand("node")
	cmd.Cwd = project
	cmd.Args = []string{"--test", "--test-reporter=tap"}
	for _, name := range files {
		cmd.Args = append(cmd.Args, name)
	}
	cmd.Env = new(freezeEnvironment(h, tmp))
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	deadline := h.Clock.Now() + timeoutNs
	text, err := freezeDrain(h, child, deadline)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			child.Abort()
			if failure.Kind == sys.TimedOut {
				return tourPut(outcomeParse("", 1), "exit", cockpitStr("timeout")), nil
			}
			return jsonx.Value{}, UsageError{Message: gateMapError(failure.Kind)}
		case UsageError:
			child.Abort()
			return jsonx.Value{}, UsageError{Message: failure.Message}
		default:
			panic("unreachable")
		}
	}
	status, err := child.CloseExit()
	if err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	var exit int64
	if status.Exited() {
		exit = int64(status.Number)
	} else if status.Signaled() {
		exit = -int64(status.Number)
	} else {
		exit = 1
	}
	return outcomeParse(text, exit), nil
}

func outcomeNodeTests(h *Host, project string, files []string, seconds float64) (jsonx.Value, error) {
	if !(seconds > 0.0 && seconds <= 86400.0) {
		return jsonx.Value{}, UsageError{Message: "timeout must be positive and at most 86400 seconds"}
	}
	if len(files) == 0 {
		return tourPut(outcomeParse("", 0), "exit", jsonx.Value{}), nil
	}
	for _, name := range files {
		if strings.HasPrefix(name, "-") {
			return jsonx.Value{}, UsageError{Message: "expected a project-relative test file: " + name}
		}
		path, err := workflowInside(h, project, name)
		if err != nil {
			return jsonx.Value{}, err
		}
		var regular bool
		subject := rt.Try(h.Fs.Lstat(path))
		if subject.Err == nil {
			regular = subject.Value.Kind == sys.KindFile
		} else {
			regular = false
		}
		if !regular {
			return jsonx.Value{}, UsageError{Message: "expected a project-relative test file: " + name}
		}
	}
	v, err := freezeRunNode(h, project, files, int(math.Round(seconds*1000000000.0)))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func outcomeNodeTestsCommand(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) < 2 {
		return jsonx.Value{}, UsageError{Message: "expected PROJECT TIMEOUT_SECONDS [FILES...]"}
	}
	project, err := freezeProject(h, root, args[0])
	if err != nil {
		return jsonx.Value{}, err
	}
	v2 := slices.Clone(args[2:len(args)])
	v, _ := rt.ParseFloat(args[1])
	v3, err := outcomeNodeTests(h, project, v2, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}

func freezeGit(h *Host, project string) (jsonx.Value, error) {
	branches, err := workflowGit(h, project, []string{"branch", "--format=%(refname:short)", "--no-merged", "HEAD"})
	if err != nil {
		return jsonx.Value{}, err
	}
	worktrees, err := workflowGit(h, project, []string{"worktree", "list", "--porcelain"})
	if err != nil {
		return jsonx.Value{}, err
	}
	status, err := workflowGit(h, project, []string{"status", "--porcelain"})
	if err != nil {
		return jsonx.Value{}, err
	}
	names := rt.Fields(rt.Lossy(branches))
	var extra int64 = -1
	for _, line := range rt.Lines(rt.Lossy(worktrees)) {
		if strings.HasPrefix(line, "worktree ") {
			extra++
		}
	}
	v, err := jsonx.Parse(jsonx.Encode(names))
	if err != nil {
		v = jsonx.Value{}
	}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "unmerged_branches", B: v}
	v2, err := jsonx.Parse(strconv.FormatInt(extra, 10))
	if err != nil {
		v2 = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, rt.Tuple2[string, jsonx.Value]{A: "extra_worktrees", B: v2}, rt.Tuple2[string, jsonx.Value]{A: "uncommitted", B: jsonx.Bool(!(rt.Trim(rt.Lossy(status)) == ""))}}), nil
}

func outcomeGitState(h *Host, project string) jsonx.Value {
	v, err := freezeGit(h, project)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			v = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(failure.Message)}})
		}
	}
	return v
}

func outcomeGitStateCommand(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) != 1 {
		return jsonx.Value{}, UsageError{Message: "expected PROJECT_DIRECTORY"}
	}
	v, err := freezeProject(h, root, args[0])
	if err != nil {
		return jsonx.Value{}, err
	}
	return outcomeGitState(h, v), nil
}
