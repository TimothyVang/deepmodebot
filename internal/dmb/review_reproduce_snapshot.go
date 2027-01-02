package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rvReproRead(h *Host, path string, limit int) ([]byte, error) {
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	if meta.Kind != sys.KindFile || meta.Len > limit {
		return nil, UsageError{Message: path + " exceeds its byte limit or is not a regular file"}
	}
	v, err := h.Fs.ReadRegularBounded(path, limit)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return v, nil
}

func rvCheckTime(h *Host, deadline int) error {
	if h.Clock.Now() >= deadline {
		return UsageError{Message: rvReproTimeout}
	}
	return nil
}

func rvReproStreamRead(child *sys.Child, out *[]byte, limit, wait int, stderrStream bool) (bool, error) {
	var read rt.Result[int, error]
	if stderrStream {
		read = rt.Try(child.ReadStderrWithin(out, wait))
	} else {
		read = rt.Try(child.ReadStdoutWithin(out, wait))
	}
	if read.Err == nil && read.Value == 0 {
		return true, nil
	}
	if read.Err == nil {
		if len(*out) > limit {
			return false, UsageError{Message: "probe exceeded " + strconv.Itoa(limit) + " byte output limit"}
		}
	} else {
		e := read.Err.(sys.IoError)
		if e.Kind != sys.TimedOut {
			return false, e
		}
	}
	return false, nil
}

func rvReproDrain(h *Host, child *sys.Child, deadline, limit int) ([]byte, error) {
	out := []byte(nil)
	errValue := []byte(nil)
	outDone := false
	errDone := false
	for {
		now := h.Clock.Now()
		if now >= deadline {
			return nil, UsageError{Message: rvReproTimeout}
		}
		wait := min(deadline-now, 25000000)
		if outDone && errDone {
			v, err := child.WaitWithin(wait)
			if err != nil {
				return nil, err
			}
			if v != nil {
				break
			}
			continue
		}
		if !outDone {
			v2, err := rvReproStreamRead(child, &out, limit, wait, false)
			if err != nil {
				return nil, err
			}
			outDone = v2
		}
		if !errDone {
			var v3 int
			if outDone {
				v3 = wait
			} else {
				v3 = 0
			}
			v4, err := rvReproStreamRead(child, &errValue, rvReproStream, v3, true)
			if err != nil {
				return nil, err
			}
			errDone = v4
		}
	}
	return out, nil
}

func rvObserve(h *Host, cmd sys.Command, deadline, limit int) (int32, []byte, error) {
	if err := rvCheckTime(h, deadline); err != nil {
		return 0, nil, err
	}
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return 0, nil, UsageError{Message: gateMapError(failure.Kind)}
	}
	out, err := rvReproDrain(h, child, deadline, limit)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			child.Abort()
			return 0, nil, UsageError{Message: gateMapError(failure.Kind)}
		case UsageError:
			child.Abort()
			return 0, nil, UsageError{Message: failure.Message}
		default:
			panic("unreachable")
		}
	}
	status, err := child.CloseExit()
	if err != nil {
		failure := err.(sys.IoError)
		return 0, nil, UsageError{Message: gateMapError(failure.Kind)}
	}
	var code int32
	if status.Exited() {
		code = int32(status.Number)
	} else {
		code = -1
	}
	return code, out, nil
}

func rvReproGit(h *Host, repo string, args []string, deadline, limit int) ([]byte, error) {
	var nullDevice string
	if sys.Target() == sys.Windows {
		nullDevice = "NUL"
	} else {
		nullDevice = "/dev/null"
	}
	found := doctorTool(h, "git")
	if found == nil {
		return nil, UsageError{Message: "Git object unavailable"}
	}
	git := *found
	cmd := sys.NewCommand(git)
	cmd.Cwd = repo
	cmd.Args = []string{"--no-pager", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "core.hooksPath=" + nullDevice}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + nullDevice, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL="}
	for _, key := range []string{"SYSTEMROOT", "WINDIR", "PATH", "LANG", "LC_ALL", "TMP", "TEMP", "TMPDIR"} {
		if found2 := h.Env.Var(key); found2 != nil {
			env = append(env, key+"="+*found2)
		}
	}
	cmd.Env = new(env)
	code, out, err := rvObserve(h, cmd, deadline, limit)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, UsageError{Message: "Git object unavailable"}
	}
	return out, nil
}

func rvReproFold(path string) string {
	var folded strings.Builder
	for c := range rt.Chars(path) {
		if c == 223 || c == 7838 {
			folded.WriteString("ss")
		} else {
			folded.WriteRune(rune(rt.LowerChar(rt.UpperChar(c))))
		}
	}
	return folded.String()
}

func rvReproEntry(row string, paths *rt.Set[string]) (string, string, uint16, error) {
	invalid := UsageError{Message: "invalid Git tree record"}
	tab, ok := rt.Find(row, "\t")
	if !ok {
		return "", "", 0, invalid
	}
	path, err := rvPortable(row[tab+1:])
	if err != nil {
		return "", "", 0, err
	}
	key := rvReproFold(path)
	if paths.Len() >= 10000 || paths.Has(key) {
		return "", "", 0, UsageError{Message: "case-colliding worktree path or file admission limit: " + path}
	}
	paths.Insert(key)
	fields := rt.Split(row[:tab], " ")
	if len(fields) != 3 || !ciIn([]string{"100644", "100755"}, fields[0]) || fields[1] != "blob" {
		return "", "", 0, UsageError{Message: "unsupported symlink or submodule in isolated worktree: " + path}
	}
	if !rvHexID(cockpitStr(fields[2]), []int32{40, 64}) {
		return "", "", 0, invalid
	}
	var mode uint16
	if fields[0] == "100755" {
		mode = 493
	} else {
		mode = 420
	}
	return path, fields[2], mode, nil
}

func rvBlobWrite(h *Host, path string, mode uint16, data []byte) error {
	parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return UsageError{Message: "missing snapshot file parent"}
	}
	if err := func() error {
		if err := h.Fs.MakeDirAll(parent); err != nil {
			return err
		}
		file, err := h.Fs.OpenMode(path, sys.OpenCreateNew, uint32(mode))
		if err != nil {
			return err
		}
		defer func() {
			_ = h.Fs.Close(file)
		}()
		if err := h.Fs.WriteAll(file, data); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func rvReproSnapshot(h *Host, repo string, oid, tree string, deadline int) error {
	raw, err := rvReproGit(h, repo, []string{"ls-tree", "-rz", "--full-tree", oid}, deadline, rvReproMax)
	if err != nil {
		return err
	}
	listing, err := rt.Text(raw)
	if err != nil {
		return UsageError{Message: "invalid UTF-8 Git listing"}
	}
	var paths rt.Set[string]
	budget := rvReproMax
	for _, row := range rt.Split(listing, "\x00") {
		if row == "" {
			continue
		}
		name, blob, mode, err := rvReproEntry(row, &paths)
		if err != nil {
			return err
		}
		data, err := rvReproGit(h, repo, []string{"cat-file", "blob", blob}, deadline, budget)
		if err != nil {
			return err
		}
		budget -= len(data)
		v, err := workflowInside(h, tree, name)
		if err != nil {
			return err
		}
		if err := rvBlobWrite(h, v, mode, data); err != nil {
			return err
		}
	}
	return nil
}

func rvReproWork(h *Host, root string) (string, error) {
	errorValue := UsageError{Message: "review evidence work directory must remain inside the checkout"}
	parent, err := workflowInside(h, root, ".worktrees/review-evidence")
	if err != nil {
		return "", errorValue
	}
	v, _ := inside(h, parent, root)
	if !v || sameWorkspace(parent, root) {
		return "", errorValue
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	return parent, nil
}

func rvReproTemp(h *Host, parent, prefixValue string) (string, error) {
	bytesValue, err := h.Random.Bytes(16)
	if err != nil {
		return "", UsageError{Message: "cannot allocate review directory"}
	}
	path := nativeJoin(parent, prefixValue+"-"+hex.EncodeToString(bytesValue))
	if err := freezeNewDir(h, path); err != nil {
		return "", err
	}
	return path, nil
}
