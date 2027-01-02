package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func loopHoldoutCLI(h *Host, args []string) (byte, error) {
	if len(args) == 0 {
		h.Stdio.Eprintln("loop holdout: expected add or run")
		return 2, nil
	}
	action := args[0]
	if action != "add" && action != "run" {
		h.Stdio.Eprintln("loop holdout: unknown action " + simDebug(action))
		return 2, nil
	}
	root := "."
	name := ""
	cmd := ""
	cwd := "."
	timeout := 120.0
	var suiteDir *string
	json := false
	i := 1
	for i < len(args) {
		key := args[i]
		i++
		if key == "--json" {
			json = true
			continue
		}
		if key != "--root" && (action != "add" || !ciIn([]string{"--name", "--cmd", "--cwd", "--timeout", "--suite-dir"}, key)) {
			h.Stdio.Eprintln("holdout " + action + ": unknown arg " + simDebug(key))
			return 2, nil
		}
		if i == len(args) {
			return 2, nil
		}
		value := args[i]
		i++
		switch key {
		case "--root":
			root = value
		case "--name":
			name = value
		case "--cmd":
			cmd = value
		case "--cwd":
			cwd = value
		case "--timeout":
			v, _ := rt.ParseFloat(value)
			timeout = v
		case "--suite-dir":
			suiteDir = new(value)
		default:
		}
	}
	data, err := func() (jsonx.Value, error) {
		if action == "add" {
			v, err := loopAddHoldoutSuite(h, root, name, suiteDir, cmd, cwd, timeout)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v, nil
		}
		v2, err := loopRunHoldouts(h, root)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	}()
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("holdout " + action + ": " + failure.Message)
		return 1, nil
	}
	ok := mcpBool(data, "ok")
	if json {
		if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(data)) + "\n")); err != nil {
			return 0, err
		}
	} else if action == "add" {
		if err := h.Stdio.Write([]byte("registered private holdout suite " + name + " (" + boardDisplay(data, "id", "") + ")\n")); err != nil {
			return 0, err
		}
	} else {
		v, _ := data.Get("passed")
		passed := v.Encode()
		v3, _ := data.Get("failed")
		failed := v3.Encode()
		if err := h.Stdio.Write([]byte("holdouts: ok=" + strconv.FormatBool(ok) + " passed=" + passed + " failed=" + failed + "\n")); err != nil {
			return 0, err
		}
	}
	if ok {
		return 0, nil
	}
	return 1, nil
}
