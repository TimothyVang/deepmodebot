package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func boundedStdout(h *Host, child *sys.Child, limit, deadline int, label string) ([]byte, error) {
	data := []byte(nil)
	timeout := UsageError{Message: label + " deadline exceeded"}
	for {
		now := h.Clock.Now()
		if now >= deadline {
			return nil, timeout
		}
		subject := rt.Try(child.ReadStdoutWithin(&data, deadline-now))
		if subject.Err == nil && subject.Value == 0 {
			break
		}
		if subject.Err == nil {
			if len(data) > limit {
				return nil, UsageError{Message: label + " output limit exceeded"}
			}
		} else {
			e := subject.Err.(sys.IoError)
			if e.Kind == sys.TimedOut {
				return nil, timeout
			}
			return nil, UsageError{Message: label + " read error: " + gateMapError(e.Kind)}
		}
	}
	now := h.Clock.Now()
	if now >= deadline {
		return nil, timeout
	}
	status, err := child.WaitWithin(deadline - now)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: label + " wait error: " + gateMapError(failure.Kind)}
	}
	if status == nil {
		return nil, timeout
	}
	return data, nil
}

func rvGitBounded(h *Host, repo string, args []string, limit, timeout int) ([]byte, error) {
	cmd := sys.NewCommand("git")
	cmd.Cwd = repo
	cmd.Args = []string{"--no-pager", "-c", "core.fsmonitor=false"}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	var nullDevice string
	if sys.Target() == sys.Windows {
		nullDevice = "NUL"
	} else {
		nullDevice = "/dev/null"
	}
	env := []string{"MIMALLOC_EAGER_COMMIT=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + nullDevice}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if strings.HasPrefix(rt.AsciiLower(key), "git_") || childKey(key) == childKey("MIMALLOC_EAGER_COMMIT") {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd.Env = new(env)
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		var reason string
		if failure.Kind == sys.NotDir && sys.Target() == sys.Windows {
			reason = "The directory name is invalid. (os error 267)"
		} else {
			reason = gateMapError(failure.Kind)
		}
		return nil, UsageError{Message: "failed spawning git: " + reason}
	}
	data, err := boundedStdout(h, child, limit, h.Clock.Now()+timeout*1000000000, "git")
	if err != nil {
		failure := err.(UsageError)
		child.Abort()
		return nil, UsageError{Message: failure.Message}
	}
	status, err := child.CloseExit()
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: "git wait error: " + gateMapError(failure.Kind)}
	}
	if status != sys.ExitCode(0) {
		return nil, UsageError{Message: "git object unavailable"}
	}
	return data, nil
}

func rvTreeRows(tree string) (rt.Map[string, jsonx.Value], error) {
	var entries rt.Map[string, jsonx.Value]
	var folded rt.Set[string]
	rows := rt.Split(tree, "\x00")
	for i := range len(rows) {
		row := rows[i]
		if row == "" && i+1 == len(rows) {
			break
		}
		tab, ok := rt.Find(row, "\t")
		if !ok {
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "invalid Git tree record"}
		}
		path, err := rvPortable(row[tab+1:])
		if err != nil {
			return rt.Map[string, jsonx.Value]{}, err
		}
		var fields []string
		for _, part := range rt.Split(row[:tab], " ") {
			if !(part == "") {
				fields = append(fields, part)
			}
		}
		if len(fields) == 0 {
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "missing Git mode"}
		}
		if !ciIn([]string{"100644", "100755"}, fields[0]) || len(fields) < 2 || fields[1] != "blob" {
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "unsupported non-regular Git tree entry: " + path}
		}
		if len(fields) < 3 {
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "missing Git blob ID"}
		}
		lower := httpCatalogLower(path)
		if folded.Has(lower) || entries.Len() == 10000 {
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "case-colliding path or Git tree file limit exceeded: " + path}
		}
		folded.Insert(lower)
		entries.Insert(path, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "blob", B: cockpitStr(fields[2])}, rt.Tuple2[string, jsonx.Value]{A: "mode", B: cockpitStr(fields[0])}}))
	}
	return entries, nil
}

func rvBindingTree(h *Host, repo, revision string) (rt.Map[string, jsonx.Value], error) {
	if !rvHexID(cockpitStr(revision), []int32{40, 64}) {
		return rt.Map[string, jsonx.Value]{}, UsageError{Message: "base and head require full lowercase commit object IDs"}
	}
	raw, err := rvGitBounded(h, repo, []string{"rev-parse", "--verify", revision + "^{commit}"}, 256, 30)
	if err != nil {
		return rt.Map[string, jsonx.Value]{}, err
	}
	resolved, err := rt.Text(raw)
	if err != nil {
		return rt.Map[string, jsonx.Value]{}, UsageError{Message: promptUTF8Error(raw)}
	}
	if rt.Trim(resolved) != revision {
		return rt.Map[string, jsonx.Value]{}, UsageError{Message: "revision must identify a commit, not a tag"}
	}
	tree, err := rvGitBounded(h, repo, []string{"ls-tree", "-rz", "--full-tree", revision}, 16777216, 30)
	if err != nil {
		return rt.Map[string, jsonx.Value]{}, err
	}
	v, err := rt.Text(tree)
	if err != nil {
		return rt.Map[string, jsonx.Value]{}, UsageError{Message: promptUTF8Error(tree)}
	}
	v2, err := rvTreeRows(v)
	if err != nil {
		return rt.Map[string, jsonx.Value]{}, err
	}
	return v2, nil
}

func rvPatchSha(h *Host, repo string, base, head string) (string, error) {
	var empty string
	if sys.Target() == sys.Windows {
		empty = "core.attributesFile=NUL"
	} else {
		empty = "core.attributesFile=/dev/null"
	}
	patch, err := rvGitBounded(h, repo, []string{"-c", empty, "-c", "core.quotePath=true", "-c", "diff.suppressBlankEmpty=false", "--attr-source=" + head, "diff", "--patch", "--no-ext-diff", "--no-textconv", "--binary", "--full-index", "--no-renames", "--no-color", "--no-relative", "--src-prefix=a/", "--dst-prefix=b/", "--diff-algorithm=myers", "--no-indent-heuristic", "--unified=3", "--inter-hunk-context=0", "-O/dev/null", base, head, "--"}, 16777216, 30)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(rt.SHA256(patch)), nil
}
