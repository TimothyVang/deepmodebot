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

type AppRun struct {
	Root     string
	Target   string
	Plan     jsonx.Value
	Timeout  int
	ActionMs int
}

type AppExit struct {
	Code       int32
	TimedOut   bool
	Diagnostic string
}

func appEnvironment(h *Host, folder string) []string {
	env := []string{"TMP=" + folder, "TEMP=" + folder, "TMPDIR=" + folder}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if ciIn([]string{"TMP", "TEMP", "TMPDIR"}, rt.AsciiUpper(key)) {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	return env
}

func appProcess(h *Host, cmd sys.Command, input string, timeout int, out *[]byte) (AppExit, error) {
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return AppExit{}, UsageError{Message: "cannot start disposable worker"}
	}
	errValue := []byte(nil)
	deadline := h.Clock.Now() + timeout
	result := rt.TryUnit(routePump(h, child, input, deadline, out, &errValue, true, 8388608))
	v, _ := rt.Text(errValue)
	diagnostic := firstChars(v, 8192)
	if result.Err != nil {
		errorValue := result.Err.(sys.IoError)
		child.Abort()
		var code int32
		if sys.Target() == sys.Windows {
			code = 1
		} else {
			code = -9
		}
		return AppExit{Code: code, TimedOut: errorValue.Kind == sys.TimedOut, Diagnostic: diagnostic}, nil
	}
	exit, err := child.CloseExit()
	if err != nil {
		return AppExit{}, UsageError{Message: "cannot wait for disposable worker"}
	}
	var code2 int32
	if exit.Exited() {
		code2 = int32(exit.Number)
	} else {
		code2 = 1
	}
	return AppExit{Code: code2, TimedOut: false, Diagnostic: diagnostic}, nil
}

// Subject identities use sorted keys, UTF-8 and the default JSON separator spaces.
func appIdentityJSON(value jsonx.Value) string {
	var parts []string
	if value.IsObject() {
		keys := ompKeys(value)
		for _, key := range keys {
			v, _ := value.Get(key)
			item := appIdentityJSON(v)
			parts = append(parts, jsonx.Encode(key)+": "+item)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			parts = append(parts, appIdentityJSON(items[i]))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return impactCanonical(value, false, false)
}

func appIdentity(plan jsonx.Value) jsonx.Value {
	spec, ok := plan.Get("subject")
	if !ok {
		return jsonx.Value{}
	}
	hash := hex.EncodeToString(rt.SHA256([]byte(appIdentityJSON(spec))))
	v, _ := spec.Get("id")
	v3 := rt.Tuple2[string, jsonx.Value]{A: "id", B: v}
	v2, _ := spec.Get("sha256")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, rt.Tuple2[string, jsonx.Value]{A: "entry_sha256", B: v2}, rt.Tuple2[string, jsonx.Value]{A: "contract_sha256", B: cockpitStr(hash)}})
}

func appReport(run AppRun, exit AppExit, journal string, elapsed float64) jsonx.Value {
	var events []jsonx.Value
	actions := rulesRows(run.Plan, "actions")
	sent := 0
	last := ""
	for _, line := range rt.Lines(journal) {
		row, err := jsonx.Parse(line)
		if err != nil {
			break
		}
		last = rt.Or(hookString(row, "event"), "")
		if last == "dispatch" {
			v, _ := row.Get("index")
			if rt.Equal(v.AsInt(), new(sent)) && sent < len(actions) {
				sent++
			}
		}
		events = append(events, row)
	}
	success := !exit.TimedOut && exit.Code == 0 && last == "passed"
	passed := success && sent == len(actions) && appJournalOK(run.Plan, events)
	var diagnostic string
	if success && !passed {
		diagnostic = "incomplete or inconsistent application journal"
	} else {
		diagnostic = exit.Diagnostic
	}
	var status string
	if passed {
		status = "passed"
	} else if exit.TimedOut {
		status = "timeout"
	} else {
		status = "failed"
	}
	var replay jsonx.Value
	if passed {
		replay = run.Plan
	} else {
		replay = tourPut(run.Plan, "actions", tourRows(slices.Clone(actions[0:sent])))
	}
	code, err := jsonx.Parse(strconv.Itoa(int(exit.Code)))
	if err != nil {
		code = jsonx.Value{}
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(1)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "target", B: cockpitStr(run.Target)}
	v, _ := run.Plan.Get("seed")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, rt.Tuple2[string, jsonx.Value]{A: "seed", B: v}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr(status)}, rt.Tuple2[string, jsonx.Value]{A: "elapsed_seconds", B: outcomeJudgeReal(elapsed)}, rt.Tuple2[string, jsonx.Value]{A: "exit_code", B: code}, rt.Tuple2[string, jsonx.Value]{A: "subject_identity", B: appIdentity(run.Plan)}, rt.Tuple2[string, jsonx.Value]{A: "plan", B: run.Plan}, rt.Tuple2[string, jsonx.Value]{A: "replay", B: replay}, rt.Tuple2[string, jsonx.Value]{A: "events", B: tourRows(events)}, rt.Tuple2[string, jsonx.Value]{A: "diagnostic", B: cockpitStr(diagnostic)}})
}

func appExecute(h *Host, run AppRun) (jsonx.Value, error) {
	start := h.Clock.Now()
	v, err := f2pPathAt(h, run.Root, ".scratch/tmp")
	if err != nil {
		return jsonx.Value{}, err
	}
	dir, err := f2pTemp(h, v, "workflow-fuzz-")
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		f2pCleanup(h, dir)
	}()
	var status AppExit
	var events string
	if run.Target == "browser" {
		if browserDriver(h, run.Root) == nil {
			return jsonx.Value{}, UsageError{Message: "missing Playwright driver. Set DMB_PLAYWRIGHT_DRIVER."}
		}
		v2, v3, err := browserExecute(h, run, dir)
		if err != nil {
			return jsonx.Value{}, err
		}
		status, events = v2, v3
	} else {
		found := tkExecutable(h)
		if found == nil {
			return jsonx.Value{}, UsageError{Message: "missing tclsh with Tk 8.6"}
		}
		exe := *found
		if slices.Contains(ompKeys(run.Plan), "subject") {
			v2, v3, err := tkSubjectWorker(h, run, dir, exe)
			if err != nil {
				return jsonx.Value{}, err
			}
			status, events = v2, v3
		} else {
			v2, v3, err := tkWorker(h, run, dir, exe)
			if err != nil {
				return jsonx.Value{}, err
			}
			status, events = v2, v3
		}
	}
	return appReport(run, status, events, float64(h.Clock.Now()-start)/1000000000.0), nil
}
