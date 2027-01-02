package dmb

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const rvMutation string = "consumer verifier mutated the isolated snapshot"

func rvTreeState(h *Host, root string, deadline int) (rt.Map[string, string], error) {
	pending := []string{root}
	var rows rt.Map[string, string]
	budget := rvReproMax
	for !(len(pending) == 0) {
		if err := rvCheckTime(h, deadline); err != nil {
			return rt.Map[string, string]{}, err
		}
		path, ok := rt.Pop(&pending)
		if !ok {
			break
		}
		meta, err := h.Fs.Lstat(path)
		if err != nil {
			return rt.Map[string, string]{}, UsageError{Message: rvMutation}
		}
		if path == root && meta.Kind != sys.KindDir {
			return rt.Map[string, string]{}, UsageError{Message: "consumer verifier replaced the isolated snapshot"}
		}
		mode := meta.Mode
		if sys.Target() == sys.Windows {
			attrs := CiVolumesAttributes(ciWide(path))
			if attrs == uint32(math.MaxUint32) || attrs&1024 != 0 {
				return rt.Map[string, string]{}, UsageError{Message: rvMutation}
			}
			mode = uint16(attrs % 2)
		}
		if meta.Kind == sys.KindDir {
			rows.Insert(path, "directory:"+strconv.Itoa(int(mode)))
			v, err := freezeEntries(h, path)
			if err != nil {
				return rt.Map[string, string]{}, err
			}
			for _, item := range v {
				pending = append(pending, nativeJoin(path, item.Name))
			}
		} else if meta.Kind == sys.KindFile {
			data, err := rvReproRead(h, path, budget)
			if err != nil {
				return rt.Map[string, string]{}, err
			}
			budget -= len(data)
			rows.Insert(path, strconv.Itoa(int(mode))+":"+hex.EncodeToString(rt.SHA256(data)))
		} else {
			return rt.Map[string, string]{}, UsageError{Message: rvMutation}
		}
	}
	return rows, nil
}

func rvProbeCommand(h *Host, exe, cwd string) sys.Command {
	cmd := sys.NewCommand(exe)
	cmd.Cwd = cwd
	var env []string
	for _, key := range []string{"SYSTEMROOT", "WINDIR", "PATH", "LANG", "LC_ALL"} {
		if found := h.Env.Var(key); found != nil {
			env = append(env, key+"="+*found)
		}
	}
	for _, key2 := range []string{"TMPDIR", "TMP", "TEMP", "HOME", "USERPROFILE"} {
		env = append(env, key2+"="+cwd)
	}
	cmd.Env = new(env)
	return cmd
}

// rvProbeFile is the only source file of a probe package. Compile errors name it.
const rvProbeFile = "main.go"

func rvProbePackage(h *Host, root string, source []byte) error {
	// Use a trusted module file, never build metadata from the reviewed tree.
	if err := workflowWriteNew(h, nativeJoin(root, "go.mod"), []byte("module fixture\n\ngo 1.26.0\n")); err != nil {
		return err
	}
	return workflowWriteNew(h, nativeJoin(root, rvProbeFile), source)
}

// rvGoCommand runs Go in cwd without downloads, C code, a workspace or the user's Go settings.
// Only the build cache is shared, which holds compiled packages by content.
func rvGoCommand(h *Host, cwd, home string, args []string) (sys.Command, error) {
	found := doctorTool(h, "go")
	if found == nil {
		return sys.Command{}, UsageError{Message: "Go compiler unavailable"}
	}
	ask := sys.NewCommand(*found)
	ask.Args = []string{"env", "GOCACHE"}
	ask.TimeoutNs = 30000000000
	cache, err := h.Process.Run(ask)
	if err != nil {
		return sys.Command{}, UsageError{Message: "Go compiler unavailable"}
	}
	cmd := rvProbeCommand(h, *found, home)
	cmd.Cwd = cwd
	cmd.Args = args
	*cmd.Env = append(*cmd.Env, "GOCACHE="+strings.TrimSpace(cache.Stdout), "GOPATH="+nativeJoin(home, "gopath"),
		"GOENV=off", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off", "CGO_ENABLED=0")
	return cmd, nil
}

// rvSourceErrors reports whether go build -json failed because of the probe file itself.
func rvSourceErrors(output string) bool {
	failed, named := false, false
	for _, line := range rt.Lines(output) {
		event, err := jsonx.Parse(line)
		if err != nil {
			return false
		}
		failed = failed || boardDisplay(event, "Action", "") == "build-fail"
		for _, text := range rt.Lines(boardDisplay(event, "Output", "")) {
			text = strings.TrimPrefix(strings.TrimPrefix(text, "./"), ".\\")
			named = named || strings.HasPrefix(text, rvProbeFile+":")
		}
	}
	return failed && named
}

func rvStaticCheck(h *Host, tree string, command jsonx.Value, deadline int) (bool, error) {
	found := hookString(command, "path")
	if found == nil {
		return false, UsageError{Message: "missing probe path"}
	}
	rel := *found
	v, err := rvPortable(rel)
	if err != nil {
		return false, err
	}
	path, err := workflowInside(h, tree, v)
	if err != nil {
		return false, err
	}
	if !fileExists(h, path) {
		return false, UsageError{Message: "required probe input is missing: " + rel}
	}
	kind := boardDisplay(command, "type", "")
	data, err := rvReproRead(h, path, rvReproMax)
	if err != nil {
		return false, err
	}
	if kind == "go_compiles" {
		var out bool
		leave, err := func() (leave bool, err error) {
			parent, err := rt.ParentPathIn(rt.HostFlavor(), tree)
			if err != nil {
				return false, UsageError{Message: "missing work directory"}
			}
			tmp, err := rvReproTemp(h, parent, "syntax-tmp")
			if err != nil {
				return false, err
			}
			defer func() {
				f2pCleanup(h, tmp)
			}()
			// Keep the compiler's disposable HOME cache outside its package.
			packageDir := nativeJoin(tmp, "source")
			if err := freezeNewDir(h, packageDir); err != nil {
				return false, err
			}
			if err := rvProbePackage(h, packageDir, data); err != nil {
				return false, err
			}
			args := []string{"build", "-json", "-o", nativeJoin(tmp, "probe"+sys.ExeSuffix), rvProbeFile}
			cmd, err := rvGoCommand(h, packageDir, tmp, args)
			if err != nil {
				return false, err
			}
			code, out2, err := rvObserve(h, cmd, deadline, rvReproStream)
			if err != nil {
				return false, err
			}
			if code == 0 {
				out = true
				return true, nil
			}
			if text, err := rt.Text(out2); err == nil && code == 1 && rvSourceErrors(text) {
				out = false
				return true, nil
			}
			return false, UsageError{Message: "Go subject compilation could not be observed"}
		}()
		if err != nil {
			return false, err
		}
		if leave {
			return out, nil
		}
	}
	if kind == "json_equals" {
		return rvJSONEquals(data, command), nil
	}
	if kind == "text_contains" {
		text, err := rt.Text(data)
		if err != nil {
			return false, UsageError{Message: promptUTF8Error(data)}
		}
		found2 := hookString(command, "text")
		if found2 == nil {
			return false, UsageError{Message: "missing probe text"}
		}
		needle := *found2
		return strings.Contains(text, needle), nil
	}
	return false, UsageError{Message: "invalid static probe"}
}

func rvReproScriptHash(h *Host, script string) (string, error) {
	data, err := rvReproRead(h, script, rvReproMax)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(rt.SHA256(data)), nil
}

func rvConsumerCheck(h *Host, tree, script string, verifier jsonx.Value, deadline int) (bool, error) {
	hash := boardDisplay(verifier, "script_sha256", "")
	v, err := rvReproScriptHash(h, script)
	if err != nil {
		return false, err
	}
	if hash != v {
		return false, UsageError{Message: "authorized verifier bytes changed during execution"}
	}
	found := hookString(verifier, "test_id")
	if found == nil {
		return false, UsageError{Message: "missing test identity"}
	}
	id := *found
	before, err := rvTreeState(h, tree, deadline)
	if err != nil {
		return false, err
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), tree)
	if err != nil {
		return false, UsageError{Message: "missing work directory"}
	}
	tmp, err := rvReproTemp(h, parent, "consumer-tmp")
	if err != nil {
		return false, err
	}
	defer func() {
		f2pCleanup(h, tmp)
	}()
	cmd := rvProbeCommand(h, script, tmp)
	cmd.Args = append(cmd.Args, "--worktree")
	cmd.Args = append(cmd.Args, tree)
	cmd.Args = append(cmd.Args, "--test-id")
	cmd.Args = append(cmd.Args, id)
	code, output, err := rvObserve(h, cmd, deadline, rvReproStream)
	if err != nil {
		return false, err
	}
	v2, err := rvTreeState(h, tree, deadline)
	if err != nil {
		return false, err
	}
	if !(len(loopChangedKeys(before, v2)) == 0) {
		return false, UsageError{Message: rvMutation}
	}
	v3, err := rvReproScriptHash(h, script)
	if err != nil {
		return false, err
	}
	if hash != v3 {
		return false, UsageError{Message: "consumer verifier mutated its authorized executable"}
	}
	if code != 0 {
		return false, UsageError{Message: "consumer verifier failed its result contract: exit status: " + strconv.Itoa(int(code))}
	}
	v4, err := rvConsumerResult(output, id)
	if err != nil {
		return false, err
	}
	return v4, nil
}

func rvTrial(h *Host, tree, script string, receipt jsonx.Value, deadline int) (jsonx.Value, error) {
	var row []jsonx.Value
	for _, cmd := range rulesRows(receipt, "commands") {
		if err := rvCheckTime(h, deadline); err != nil {
			return jsonx.Value{}, err
		}
		var value bool
		if boardDisplay(cmd, "type", "") == "consumer_verifier" {
			v, _ := receipt.Get("verifier")
			v2, err := rvConsumerCheck(h, tree, script, v, deadline)
			if err != nil {
				return jsonx.Value{}, err
			}
			value = v2
		} else {
			v, err := rvStaticCheck(h, tree, cmd, deadline)
			if err != nil {
				return jsonx.Value{}, err
			}
			value = v
		}
		row = append(row, jsonx.Bool(value))
	}
	if err := rvCheckTime(h, deadline); err != nil {
		return jsonx.Value{}, err
	}
	return tourRows(row), nil
}

func rvRunTrials(h *Host, parent string, input RvReproInput, deadline int, fields *rt.Map[string, jsonx.Value]) error {
	for _, side := range []string{"base", "head"} {
		oid := boardDisplay(input.Receipt, side, "")
		raw, err := rvReproGit(h, input.Repo, []string{"rev-parse", "--verify", oid + "^{commit}"}, deadline, 256)
		if err != nil {
			return err
		}
		if rt.Trim(rt.Lossy(raw)) != oid {
			return UsageError{Message: "revision must identify a commit, not a tag"}
		}
	}
	temp, err := rvReproTemp(h, parent, "reproduce")
	if err != nil {
		return err
	}
	defer func() {
		f2pCleanup(h, temp)
	}()
	script := nativeJoin(temp, "operator-verifier"+sys.ExeSuffix)
	if input.Verifier != nil {
		if err := rvBlobWrite(h, script, 448, *input.Verifier); err != nil {
			return err
		}
	}
	for _, side2 := range []string{"base", "head"} {
		tree := nativeJoin(temp, side2)
		if err := freezeNewDir(h, tree); err != nil {
			return err
		}
		if err := rvReproSnapshot(h, input.Repo, boardDisplay(input.Receipt, side2, ""), tree, deadline); err != nil {
			return err
		}
		var trials []jsonx.Value
		for range 2 {
			v, err := rvTrial(h, tree, script, input.Receipt, deadline)
			if err != nil {
				return err
			}
			trials = append(trials, v)
			fields.Insert(side2+"_outcomes", tourRows(trials))
		}
	}
	return nil
}
