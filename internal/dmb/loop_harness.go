package dmb

import (
	"math"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func loopClassifyHarnessFailure(logText string) (string, *float64) {
	quota := compileRule("(?i)usage limit|weekly limit|five[- ]hour limit|5[- ]hour limit|session limit|insufficient_quota|quota exceeded|credit balance")
	if findRule(quota, logText, 0) != nil {
		return "quota", nil
	}
	limited := compileRule("(?i)\\b429\\b|rate[- ]limit|too many requests|overloaded_error|retry[- ]after")
	if findRule(limited, logText, 0) == nil {
		return "other", nil
	}
	retry := compileRule(`(?i)retry[- ]after\s*[:=]\s*([0-9]+(?:\.[0-9]+)?)`)
	if found := findRule(retry, logText, 0); found != nil {
		seconds, err := rt.ParseFloat(found.Groups[1])
		if err != nil {
			seconds = -1.0
		}
		if seconds >= 0.0 && rt.IsFinite(seconds) {
			return "rate_limit", new(seconds)
		}
	}
	return "rate_limit", nil
}

func loopResolveHarness(h *Host, raw string, dryRunValue bool) (string, error) {
	name := rt.AsciiLower(rt.Trim(raw))
	if name == "" {
		return "", DbError{Message: "harness name cannot be empty; use auto, claude, codex, agy, or omp"}
	}
	if name != "auto" {
		return name, nil
	}
	for _, candidate := range []string{"claude", "codex", "agy", "omp"} {
		if routeExecutable(h, candidate) != nil {
			return candidate, nil
		}
	}
	if dryRunValue {
		return "claude", nil
	}
	return "", DbError{Message: "no supported harness binary found on PATH (checked claude, codex, agy, omp)"}
}

func loopHarnessCommand(fields rt.Map[string, string], harness, extraArgs string) ([]string, error) {
	var argv []string
	switch harness {
	case "claude":
		argv = []string{"claude", "-p"}
	case "codex":
		argv = []string{"codex", "exec"}
	case "agy":
		argv = []string{"agy", "-p"}
	case "omp":
		argv = []string{"omp", "-p", "--no-title", "--auto-approve", "--wait-async"}
	default:
		return nil, DbError{Message: "unknown harness " + simDebug(harness) + "; use auto, claude, codex, agy, or omp"}
	}
	cost, _ := fields.Get("max_cost_usd")
	if !(rt.Trim(cost) == "") && (harness == "omp" || harness == "claude") {
		var v string
		if harness == "omp" {
			v = "--max-cost"
		} else {
			v = "--max-budget-usd"
		}
		argv = append(argv, v)
		argv = append(argv, cost)
	}
	v2, err := loopShlexSplit(extraArgs)
	if err != nil {
		return nil, err
	}
	for _, arg := range v2 {
		argv = append(argv, arg)
	}
	return argv, nil
}

func loopHarnessEnvironment(h *Host) []string {
	var env []string
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if childScrub(key, true) && !childScrub(key, false) {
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

func loopHarnessOutput(stdout, stderr string) string {
	if stderr == "" {
		return stdout
	}
	if stdout == "" {
		return stderr
	}
	return rt.TrimEnd(stdout) + "\n" + rt.TrimEnd(stderr)
}

func loopRunHarness(h *Host, root string, argv []string, minutes float64, prompt string, lock *sys.File, supervise bool) (*int32, string, error) {
	if len(argv) == 0 {
		return nil, "", DbError{Message: "empty command"}
	}
	found := routeExecutable(h, argv[0])
	if found == nil {
		return nil, "", DbError{Message: "failed to spawn " + argv[0] + ": executable not found"}
	}
	exe := *found
	cmd, err := ompCommand(h, exe, slices.Clone(argv[1:len(argv)]))
	if err != nil {
		failure := err.(UsageError)
		return nil, "", DbError{Message: failure.Message}
	}
	cmd.Cwd = root
	cmd.Env = new(loopHarnessEnvironment(h))
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	var held LeasedChild
	if supervise {
		v, err := leasedSpawn(h, lock, cmd, options)
		if err != nil {
			failure := err.(sys.IoError)
			return nil, "", DbError{Message: "failed to spawn " + argv[0] + ": " + gateMapError(failure.Kind)}
		}
		held = v
	} else {
		child, err := h.Process.Spawn(cmd, options)
		if err != nil {
			failure := err.(sys.IoError)
			return nil, "", DbError{Message: "failed to spawn " + argv[0] + ": " + gateMapError(failure.Kind)}
		}
		held = LeasedChild{Child: child, Cancel: -1}
	}
	now := h.Clock.Now()
	var seconds float64
	if minutes*60.0 > 1.0 {
		seconds = minutes * 60.0
	} else {
		seconds = 1.0
	}
	var deadline int
	if seconds >= float64(math.MaxInt-now)/1000000000.0 {
		deadline = math.MaxInt
	} else {
		deadline = now + int(seconds*1000000000.0)
	}
	stdout := []byte(nil)
	stderr := []byte(nil)
	var code *int32
	io := rt.TryUnit(routePump(h, held.Child, prompt, deadline, &stdout, &stderr, true, math.MaxInt))
	if io.Err != nil {
		errValue := io.Err.(sys.IoError)

		leasedAbort(h, held)
		if errValue.Kind != sys.TimedOut {
			return nil, "", DbError{Message: "harness I/O failed: " + gateMapError(errValue.Kind)}
		}
	} else {
		// close_exit drains to EOF again, which would undo the bounded drain.
		status, err := leasedWait(h, held)
		if err != nil {
			failure := err.(sys.IoError)
			return nil, "", DbError{Message: "harness wait failed: " + gateMapError(failure.Kind)}
		}
		if status.Exited() {
			code = new(int32(status.Number))
		} else {
			code = new(int32(1))
		}
	}
	return code, loopHarnessOutput(rt.Lossy(stdout), rt.Lossy(stderr)), nil
}
