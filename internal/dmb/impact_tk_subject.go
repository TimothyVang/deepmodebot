package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func tkSubjectField(row jsonx.Value, key string) string {
	return rt.Base64Encode([]byte(rt.Or(hookString(row, key), "")), rt.Base64Standard)
}

func tkSubjectLine(op, action jsonx.Value, checks []jsonx.Value) string {
	verb := rt.Or(hookString(op, "action"), "initial")
	var line strings.Builder
	line.WriteString(verb + "|" + tkSubjectField(op, "locator") + "|" + tkSubjectField(action, "value"))
	for _, check := range checks {
		line.WriteString("|" + boardDisplay(check, "property", "") + "|" + tkSubjectField(check, "locator"))
	}
	return line.String() + "\n"
}

func tkSubjectValue(check jsonx.Value, encoded string) (jsonx.Value, error) {
	found := tkDecode(encoded)
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "invalid Tk observation"}
	}
	raw := *found
	subject := boardDisplay(check, "property", "")
	switch subject {
	case "count":
		v, err := rt.ParseCount(raw)
		if err != nil {
			return jsonx.Value{}, UsageError{Message: "invalid Tk count"}
		}
		return cockpitNum(v), nil
	case "enabled", "checked":
		if raw != "1" && raw != "0" {
			return jsonx.Value{}, UsageError{Message: "invalid Tk boolean"}
		}
		return jsonx.Bool(raw == "1"), nil
	default:
		return cockpitStr(raw), nil
	}
}

func tkSubjectJudge(reply string, checks []jsonx.Value, journal *string) (string, error) {
	fields := rt.Split(reply, "|")
	if fields[0] == "ERR" && len(fields) == 2 {
		return "", UsageError{Message: rt.Or(tkDecode(fields[1]), "invalid Tk error")}
	}
	if fields[0] != "OK" || len(fields) != len(checks)+1 {
		return "", UsageError{Message: "unexpected Tk response"}
	}
	var values []jsonx.Value
	valid := true
	for i := range len(checks) {
		value, err := tkSubjectValue(checks[i], fields[i+1])
		if err != nil {
			return "", err
		}
		if !appPredicate(checks[i], value) {
			valid = false
		}
		values = append(values, value)
	}
	observed := jsonx.Encode(values)
	*journal += (`{"event":"subject-observed","assertions":` + jsonx.Encode(checks) + ",\"observed\":" + observed + "}\n")
	if !valid {
		return "", UsageError{Message: "subject invariant violated"}
	}
	return observed, nil
}

func tkSubjectSteps(h *Host, child *sys.Child, plan jsonx.Value, deadline int, journal *string) error {
	spec, _ := plan.Get("subject")
	actions := rulesRows(plan, "actions")
	var operations rt.Map[string, jsonx.Value]
	for _, op := range rulesRows(spec, "operations") {
		operations.Insert(boardDisplay(op, "name", ""), op)
	}
	for step := range len(actions) + 1 {
		if h.Clock.Now() >= deadline {
			return UsageError{Message: "Tk subject timed out"}
		}
		var action jsonx.Value
		if step == 0 {
			action = jsonx.Value{}
		} else {
			action = actions[step-1]
		}
		var op2 jsonx.Value
		if step == 0 {
			op2 = jsonx.Value{}
		} else {
			v, ok2 := operations.Get(boardDisplay(action, "op", ""))
			if !ok2 {
				return UsageError{Message: "unknown application operation"}
			}
			op2 = v
		}
		checks := rulesRows(spec, "invariants")
		for _, extra := range rulesRows(op2, "after") {
			checks = append(checks, extra)
		}
		if step > 0 {
			*journal += (`{"event":"dispatch","index":` + strconv.Itoa(step-1) + ",\"action\":" + action.Encode() + "}\n")
		}
		reply, err := tkSubjectExchange(h, child, tkSubjectLine(op2, action, checks), deadline)
		if err != nil {
			return err
		}
		observed, err := tkSubjectJudge(reply, checks, journal)
		if err != nil {
			return err
		}
		var kind string
		if step == 0 {
			kind = "\"initial\""
		} else {
			kind = `"observed","index":` + strconv.Itoa(step-1)
		}
		*journal += ("{\"event\":" + kind + ",\"observed\":" + observed + "}\n")
		if len(*journal) > 8388608 {
			return UsageError{Message: "Tk journal exceeded limit"}
		}
	}
	return nil
}

func tkSubjectFailure(message string, journal *string) AppExit {
	timedOut := message == "Tk subject timed out"
	if !timedOut {
		*journal += (`{"event":"failed","error":` + jsonx.Encode(message) + "}\n")
	}
	var code int32
	if timedOut && sys.Target() != sys.Windows {
		code = -9
	} else {
		code = 1
	}
	return AppExit{Code: code, TimedOut: timedOut, Diagnostic: message}
}

func tkSubjectWorker(h *Host, run AppRun, dir, exe string) (AppExit, string, error) {
	v, _ := run.Plan.Get("subject")
	if err := tkSubjectSetup(h, v, dir); err != nil {
		return AppExit{}, "", err
	}
	cmd := sys.NewCommand(exe)
	cmd.Cwd = dir
	cmd.Args = []string{"bridge.tcl"}
	cmd.Env = new(appEnvironment(h, dir))
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return AppExit{}, "", UsageError{Message: "cannot start disposable Tk worker"}
	}
	deadline := h.Clock.Now() + run.Timeout
	journal := ""
	if result := rt.TryUnit(tkSubjectSteps(h, child, run.Plan, deadline, &journal)); result.Err != nil {
		errValue := result.Err.(UsageError)
		child.Abort()
		status := tkSubjectFailure(errValue.Message, &journal)
		return status, journal, nil
	}
	child.CloseStdin()
	now := h.Clock.Now()
	ok2 := now >= deadline
	if !ok2 {
		v2, _ := child.WaitWithin(deadline - now)
		ok2 = v2 == nil
	}
	if ok2 {
		child.Abort()
		status2 := tkSubjectFailure("Tk subject timed out", &journal)
		return status2, journal, nil
	}
	exit, err := child.CloseExit()
	if err != nil {
		return AppExit{}, "", UsageError{Message: "cannot wait for Tk worker"}
	}
	if exit != sys.ExitCode(0) {
		status3 := tkSubjectFailure("Tk worker did not exit cleanly", &journal)
		return status3, journal, nil
	}
	journal += "{\"event\":\"passed\"}\n"
	return AppExit{Code: 0, TimedOut: false, Diagnostic: ""}, journal, nil
}
