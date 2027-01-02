package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const ghuCanonicalValue string = "https://github.com/TimothyVang/deepmodebot.git"

var ghuCaches []string = []string{"__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache"}

type GhuSource struct {
	Path string
	Sha  string
}

type GhuResult struct {
	Action string
	Record jsonx.Value
}

func ghuCanonical(url string) bool {
	rule := compileRule(`(?i)^(?:https://github\.com/|ssh://git@github\.com/|git@github\.com:)TimothyVang/(?:deepmodebot|deep-mode)(?:\.git)?/?$`)
	return findRule(rule, rt.Trim(url), 0) != nil
}

func ghuGenerated(name string) bool {
	for _, part := range rt.Split(name, "/") {
		if slices.Contains(ghuCaches, part) {
			return true
		}
	}
	return false
}

func ghuLinked(h *Host, path string) bool {
	cwd, err := h.Fs.Resolve(".")
	if err != nil {
		return true
	}
	var absolute string
	if rt.IsAbsolute(path) {
		absolute = path
	} else {
		absolute = nativeJoin(cwd, path)
	}
	walk := rt.StartResolve(rt.HostFlavor(), cwd, absolute)
	for {
		found := walk.Next()
		if found == nil {
			break
		}
		stat, err := h.Fs.Lstat(*found)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				continue
			}
			if _, ok := err.(sys.IoError); ok {
				return true
			}
		}
		if stat.Kind == sys.KindSymlink {
			return true
		}
		if sys.Target() == sys.Windows {
			flags := CiVolumesAttributes(ciWide(*found))
			if flags == uint32(math.MaxUint32) || flags&0x400 != 0 && flags&0x400000 == 0 {
				return true
			}
		}
	}
	return false
}

func ghuGit(h *Host, path string, args []string, check, discoverCopy bool) (F2pOutput, error) {
	found := doctorTool(h, "git")
	if found == nil {
		return F2pOutput{}, UsageError{Message: "failed running git: executable not found"}
	}
	git := *found
	cmd := sys.NewCommand(git)
	cmd.Args = []string{"-c", "core.hooksPath=", "-c", "core.fsmonitor=false", "-C", path}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	env := []string{"LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "MIMALLOC_EAGER_COMMIT=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_LITERAL_PATHSPECS=1"}
	// Standalone copies respect the caller's repository discovery boundary.
	// Keep repository and worktree overrides isolated for all Git operations.
	if discoverCopy {
		if found2 := h.Env.Var("GIT_CEILING_DIRECTORIES"); found2 != nil {
			env = append(env, "GIT_CEILING_DIRECTORIES="+*found2)
		}
	}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if strings.HasPrefix(rt.AsciiLower(key), "git_") || childKey(key) == childKey("MIMALLOC_EAGER_COMMIT") || childKey(key) == childKey("LC_ALL") {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd.Env = new(env)
	out, err := f2pCapture(h, cmd)
	if err != nil {
		failure := err.(sys.IoError)
		return F2pOutput{}, UsageError{Message: "failed running git: " + gateMapError(failure.Kind)}
	}
	if check && out.Status != sys.ExitCode(0) {
		stderr := rt.Trim(rt.Lossy(out.Stderr))
		var v string
		if stderr == "" {
			v = "git failed"
		} else {
			v = stderr
		}
		return F2pOutput{}, UsageError{Message: v}
	}
	return out, nil
}

func ghuText(h *Host, path string, args []string) (string, error) {
	out, err := ghuGit(h, path, args, true, false)
	if err != nil {
		return "", err
	}
	return rt.Trim(rt.Lossy(out.Stdout)), nil
}

func ghuAncestor(h *Host, source GhuSource, sha string) bool {
	if !rvHexID(cockpitStr(sha), []int32{40}) {
		return false
	}
	out, err := ghuGit(h, source.Path, []string{"merge-base", "--is-ancestor", sha, source.Sha}, false, false)
	if err != nil {
		return false
	}
	return out.Status == sys.ExitCode(0)
}

func ghuCleanStatus(rows string, ignored bool) error {
	for _, row := range rt.Split(rows, "\x00") {
		if row == "" {
			continue
		}
		if ignored {
			if ghuGenerated(row) {
				continue
			}
			return UsageError{Message: "checkout has unknown ignored files; preserved"}
		}
		if strings.HasPrefix(row, "?? ") && ghuGenerated(row[3:]) {
			continue
		}
		return UsageError{Message: "dirty checkout; tracked edits or unknown untracked files are preserved"}
	}
	return nil
}

func ghuCheckoutCheck(h *Host, path string) (string, error) {
	if ghuLinked(h, path) {
		return "", UsageError{Message: "linked checkout is not managed"}
	}
	raw, err := ghuText(h, path, []string{"remote", "get-url", "--all", "origin"})
	if err != nil {
		return "", err
	}
	count := 0
	for _, url := range rt.Lines(raw) {
		if rt.Trim(url) == "" {
			continue
		}
		if !ghuCanonical(url) {
			count = 0
			break
		}
		count++
	}
	if count != 1 {
		return "", UsageError{Message: "origin is a fork or unknown source (canonical upstream does not override origin)"}
	}
	top, err := ghuText(h, path, []string{"rev-parse", "--show-toplevel"})
	if err != nil {
		return "", err
	}
	invalid := UsageError{Message: "path is inside another checkout"}
	v, err := normCompareKey(h, top)
	if err != nil {
		return "", invalid
	}
	v2, err := normCompareKey(h, path)
	if err != nil {
		return "", invalid
	}
	if v != v2 {
		return "", invalid
	}
	branch, err := ghuGit(h, path, []string{"symbolic-ref", "--quiet", "--short", "HEAD"}, false, false)
	if err != nil {
		return "", err
	}
	if branch.Status != sys.ExitCode(0) {
		return "", UsageError{Message: "detached HEAD; no branch switch is permitted"}
	}
	if rt.Trim(rt.Lossy(branch.Stdout)) != "main" {
		return "", UsageError{Message: "not on main; feature branches are preserved"}
	}
	index, err := ghuText(h, path, []string{"ls-files", "-v"})
	if err != nil {
		return "", err
	}
	for _, row := range rt.Lines(index) {
		if !(row == "") && !strings.HasPrefix(row, "H") {
			return "", UsageError{Message: "index has sparse, skip-worktree, or assume-unchanged entries"}
		}
	}
	status, err := ghuGit(h, path, []string{"status", "--porcelain=v1", "-z", "--untracked-files=all"}, true, false)
	if err != nil {
		return "", err
	}
	if err := ghuCleanStatus(rt.Lossy(status.Stdout), false); err != nil {
		return "", err
	}
	ignored, err := ghuGit(h, path, []string{"ls-files", "--others", "--ignored", "--exclude-standard", "-z"}, true, false)
	if err != nil {
		return "", err
	}
	if err := ghuCleanStatus(rt.Lossy(ignored.Stdout), true); err != nil {
		return "", err
	}
	v3, err := ghuText(h, path, []string{"rev-parse", "HEAD"})
	if err != nil {
		return "", err
	}
	return v3, nil
}

func ghuCheckout(h *Host, path string, source GhuSource, dry bool) (GhuResult, error) {
	before, err := ghuCheckoutCheck(h, path)
	if err != nil {
		return GhuResult{}, err
	}
	if !ghuAncestor(h, source, before) {
		return GhuResult{}, UsageError{Message: "local commits or diverged history; no reset, stash, or branch switch"}
	}
	action := "current"
	if before != source.Sha {
		action = "would fast-forward"
		if !dry {
			if _, err := ghuGit(h, path, []string{"fetch", "--no-tags", ghuCanonicalValue, "refs/heads/main"}, true, false); err != nil {
				return GhuResult{}, err
			}
			v, err := ghuCheckoutCheck(h, path)
			if err != nil {
				return GhuResult{}, err
			}
			if v != before {
				return GhuResult{}, UsageError{Message: "checkout changed during update; preserved"}
			}
			if _, err := ghuGit(h, path, []string{"merge", "--ff-only", source.Sha}, true, false); err != nil {
				return GhuResult{}, err
			}
			action = "fast-forwarded"
		}
	}
	return GhuResult{
		Action: action,
		Record: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr("checkout")}, rt.Tuple2[string, jsonx.Value]{A: "sha", B: cockpitStr(source.Sha)}, rt.Tuple2[string, jsonx.Value]{A: "origin", B: cockpitStr(ghuCanonicalValue)}}),
	}, nil
}
