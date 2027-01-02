package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func tkExecutable(h *Host) *string {
	if found := routeExecutable(h, "tclsh"); found != nil && (sys.Target() != sys.Windows || strings.HasSuffix(rt.AsciiLower(*found), ".exe")) {
		return new(*found)
	}
	if sys.Target() != sys.Windows {
		return nil
	}
	// Git for Windows ships Tk for git-gui but normally adds only cmd to PATH.
	found2 := routeExecutable(h, "git")
	if found2 == nil {
		return nil
	}
	git := *found2
	bin, err := rt.ParentPathIn(rt.HostFlavor(), git)
	if err != nil {
		return nil
	}
	root, err := rt.ParentPathIn(rt.HostFlavor(), bin)
	if err != nil {
		return nil
	}
	path := nativeJoin(root, "mingw64/bin/tclsh.exe")
	if fileExists(h, path) {
		return new(path)
	}
	return nil
}

func tkDecode(text string) *string {
	bytesValue, err := rt.Base64Decode([]byte(text), rt.Base64Standard)
	if err != nil {
		return nil
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		return nil
	}
	return new(v)
}

func tkObserved(line string) *jsonx.Value {
	parts := rt.Split(line, "|")
	if len(parts) != 5 || parts[0] != "O" || !ciIn([]string{"normal", "disabled"}, parts[2]) {
		return nil
	}
	count, err := rt.ParseCount(parts[1])
	if err != nil {
		return nil
	}
	found := tkDecode(parts[3])
	if found == nil {
		return nil
	}
	input := *found
	found2 := tkDecode(parts[4])
	if found2 == nil {
		return nil
	}
	raw := *found2
	var rows []jsonx.Value
	for _, item := range rt.Lines(raw) {
		if !strings.HasPrefix(item, "[ ] ") && !strings.HasPrefix(item, "[x] ") {
			return nil
		}
		rows = append(rows, tourRows([]jsonx.Value{cockpitStr(item[4:]), jsonx.Bool(strings.HasPrefix(item, "[x] "))}))
	}
	return new(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "tasks", B: tourRows(rows)}, rt.Tuple2[string, jsonx.Value]{A: "count", B: cockpitNum(count)}, rt.Tuple2[string, jsonx.Value]{A: "undo", B: jsonx.Bool(parts[2] == "normal")}, rt.Tuple2[string, jsonx.Value]{A: "input", B: cockpitStr(input)}}))
}

func tkJournal(actions []jsonx.Value, output string) string {
	var events strings.Builder
	sent := 0
	pending := true
	for _, line := range rt.Lines(output) {
		if line == "P" && !pending && sent == len(actions) {
			events.WriteString("{\"event\":\"passed\"}\n")
			break
		}
		if line == "D" && !pending && sent < len(actions) {
			events.WriteString(`{"event":"dispatch","index":` + strconv.Itoa(sent) + ",\"action\":" + actions[sent].Encode() + "}\n")
			sent++
			pending = true
			continue
		}
		if !pending {
			break
		}
		found := tkObserved(line)
		if found == nil {
			break
		}
		var state jsonx.Value = *found
		var tag string
		if sent == 0 {
			tag = "\"initial\""
		} else {
			tag = `"observed","index":` + strconv.Itoa(sent-1)
		}
		events.WriteString("{\"event\":" + tag + ",\"observed\":" + state.Encode() + "}\n")
		pending = false
	}
	return events.String()
}

func tkWorker(h *Host, run AppRun, dir, exe string) (AppExit, string, error) {
	cmd := sys.NewCommand(exe)
	cmd.Cwd = dir
	cmd.Env = new(appEnvironment(h, dir))
	actions := rulesRows(run.Plan, "actions")
	out := []byte(nil)
	exit, err := appProcess(h, cmd, tkCommands(actions), run.Timeout, &out)
	if err != nil {
		return AppExit{}, "", err
	}
	v, _ := rt.Text(out)
	journal := tkJournal(actions, v)
	return exit, journal, nil
}
