package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func contractCheckResult(gate jsonx.Value, status int32) (bool, error) {
	v, _ := gate.Get("ok")
	found := v.AsBool()
	if found == nil {
		return false, UsageError{Message: "invalid mutation observation"}
	}
	ok2 := *found
	killed := 0
	invalid := 0
	survived := 0
	timeouts := 0
	v2, err := contractRows(gate, "mutants")
	if err != nil {
		return false, err
	}
	for _, item := range v2 {
		subject := boardDisplay(item, "status", "")
		switch subject {
		case "killed":
			killed++
		case "invalid":
			invalid++
		case "survived":
			survived++
		case "timeout":
			timeouts++
		default:
			return false, UsageError{Message: "invalid mutant status"}
		}
	}
	v3, err := contractRows(gate, "survived")
	if err != nil {
		return false, err
	}
	v5 := len(v3)
	v4, err := contractRows(gate, "survived_boundary")
	if err != nil {
		return false, err
	}
	survivors := v5 + len(v4)
	violations, err := contractRows(gate, "violations")
	if err != nil {
		return false, err
	}
	ok3 := status != 0 && status != 1 || status == 0 != ok2
	if !ok3 {
		v6, err := impactLimit(gate, "killed", 0)
		if err != nil {
			return false, err
		}
		ok3 = v6 != killed
	}
	ok4 := ok3
	if !ok4 {
		v7, err := impactLimit(gate, "invalid", 0)
		if err != nil {
			return false, err
		}
		ok4 = v7 != invalid
	}
	ok5 := ok4 || survivors != survived
	if !ok5 {
		v8, err := contractRows(gate, "timeouts")
		if err != nil {
			return false, err
		}
		ok5 = len(v8) != timeouts
	}
	if ok5 {
		return false, UsageError{Message: "inconsistent mutation observation"}
	}
	return ok2 && len(violations) == 0 && killed > 0 && invalid == 0 && survived == 0 && timeouts == 0, nil
}

func contractProcess(h *Host, dir, program string, args []string, timeout int, temp string) (int32, []byte, error) {
	cmd := sys.NewCommand(program)
	cmd.Cwd = dir
	cmd.Args = slices.Clone(args)
	cmd.TimeoutNs = timeout * 1000000000
	env := []string{"TMPDIR=" + temp, "TMP=" + temp, "TEMP=" + temp, "GIT_TERMINAL_PROMPT=0"}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if ciIn([]string{"TMPDIR", "TMP", "TEMP", "GIT_TERMINAL_PROMPT", "GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE"}, rt.AsciiUpper(key)) {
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
		return 0, nil, UsageError{Message: program + ": " + gateMapError(failure.Kind)}
	}
	if !out.Status.Exited() {
		return 0, nil, UsageError{Message: program + " terminated"}
	}
	if out.Status.Number > 1 || program == "git" && out.Status.Number != 0 {
		return 0, nil, UsageError{Message: program + ": " + mutationTail(rt.Lossy(out.Stderr))}
	}
	return int32(out.Status.Number), out.Stdout, nil
}

func contractSnapshot(h *Host, root, temp string, timeout int) (string, error) {
	clone := nativeJoin(temp, "repo")
	_, listing, err := contractProcess(h, root, "git", []string{"ls-files", "-z", "--cached", "--others", "--exclude-standard"}, timeout, temp)
	if err != nil {
		return "", err
	}
	paths := f2pGitPaths(listing)
	reserved := "test_dmb_contract_probe.py"
	if slices.Contains(paths, reserved) || rt.Try(h.Fs.Lstat(nativeJoin(root, reserved))).Err == nil {
		return "", UsageError{Message: "reserved probe filename already exists"}
	}
	// Populate the index without checking out files. The copy below supplies the
	// current worktree, including untracked inputs and tracked deletions.
	if _, _, err := contractProcess(h, temp, "git", []string{"clone", "--quiet", "--no-hardlinks", "--no-checkout", "--", root, clone}, timeout, temp); err != nil {
		return "", err
	}
	if _, _, err := contractProcess(h, clone, "git", []string{"read-tree", "HEAD"}, timeout, temp); err != nil {
		return "", err
	}
	if err := mutationCopy(h, root, paths, clone); err != nil {
		return "", err
	}
	return clone, nil
}

func contractQuoted(path string) (string, error) {
	if strings.Contains(path, "\"") || strings.Contains(path, "\n") || strings.Contains(path, "\r") {
		return "", UsageError{Message: "unsupported character in executable path"}
	}
	var normalized string
	if sys.Target() == sys.Windows {
		normalized = rt.Replace(path, "\\", "/")
	} else {
		normalized = path
	}
	return "\"" + normalized + "\"", nil
}

func contractTestCmd(h *Host, spec, marker string) (string, error) {
	exe, err := h.Process.SelfPath()
	if err != nil {
		return "", UsageError{Message: "cannot locate contract runner"}
	}
	runner, err := contractQuoted(exe)
	if err != nil {
		return "", err
	}
	input, err := contractQuoted(spec)
	if err != nil {
		return "", err
	}
	invalid, err := contractQuoted(marker)
	if err != nil {
		return "", err
	}
	return runner + " verify-control impact-contract-probe --root . --trust-programs " + input + " " + invalid, nil
}
