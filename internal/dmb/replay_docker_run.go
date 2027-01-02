package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const replayOutputLimit int = 4194304

func replayDockerChunk(stream *[]byte, chunk []byte) error {
	if len(chunk) > replayOutputLimit-len(*stream) {
		return UsageError{Message: "isolated output exceeds replay limit"}
	}
	*stream = append(*stream, chunk...)
	return nil
}

// Alternate reads because either pipe can fill while the other is quiet.
// The deadline covers both pipe drains and process exit.
func replayDockerRead(child *sys.Child, output, chunk *[]byte, wait int, stderrStream bool) (bool, error) {
	*chunk = (*chunk)[:0]
	var read rt.Result[int, error]
	if stderrStream {
		read = rt.Try(child.ReadStderrWithin(chunk, wait))
	} else {
		read = rt.Try(child.ReadStdoutWithin(chunk, wait))
	}
	if read.Err == nil && read.Value == 0 {
		return true, nil
	}
	if read.Err == nil {
		if err := replayDockerChunk(output, *chunk); err != nil {
			return false, err
		}
	} else {
		errValue := read.Err.(sys.IoError)
		if errValue.Kind != sys.TimedOut {
			return false, errValue
		}
	}
	return false, nil
}

func replayDockerDrain(h *Host, child *sys.Child, deadline int) ([]byte, []byte, error) {
	stdout := []byte(nil)
	stderr := []byte(nil)
	chunk := []byte(nil)
	outDone := false
	errDone := false
	for {
		now := h.Clock.Now()
		if now >= deadline {
			return nil, nil, sys.IoError{Kind: sys.TimedOut, Path: ""}
		}
		wait := min(deadline-now, 25000000)
		if outDone && errDone {
			v, err := child.WaitWithin(wait)
			if err != nil {
				return nil, nil, err
			}
			if v != nil {
				break
			}
			continue
		}
		if !outDone {
			v2, err := replayDockerRead(child, &stdout, &chunk, wait, false)
			if err != nil {
				return nil, nil, err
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
			v4, err := replayDockerRead(child, &stderr, &chunk, v3, true)
			if err != nil {
				return nil, nil, err
			}
			errDone = v4
		}
	}
	return stdout, stderr, nil
}

func replayDockerOutput(h *Host, root string, args []string, seconds int) (F2pOutput, error) {
	cmd := sys.NewCommand("docker")
	cmd.Args = slices.Clone(args)
	cmd.Cwd = root
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return F2pOutput{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	deadline := h.Clock.Now() + seconds*1000000000
	stdout, stderr, err := replayDockerDrain(h, child, deadline)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			child.Abort()
			if failure.Kind == sys.TimedOut {
				return F2pOutput{}, UsageError{Message: "Docker command timed out"}
			}
			return F2pOutput{}, UsageError{Message: gateMapError(failure.Kind)}
		case UsageError:
			child.Abort()
			return F2pOutput{}, UsageError{Message: failure.Message}
		default:
			panic("unreachable")
		}
	}
	status, err := child.CloseExit()
	if err != nil {
		failure := err.(sys.IoError)
		return F2pOutput{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	return F2pOutput{Status: status, Stdout: stdout, Stderr: stderr}, nil
}

func replayDockerRemove(h *Host, root, target string) error {
	output, err := replayDockerOutput(h, root, []string{"rm", "--force", target}, 15)
	if err != nil {
		failure := err.(UsageError)
		return UsageError{Message: "Docker cleanup for " + target + ": " + failure.Message}
	}
	if output.Status != sys.ExitCode(0) {
		detail := rt.Trim(rt.Lossy(output.Stderr))
		return UsageError{Message: "Docker cleanup failed for " + target + ": " + detail}
	}
	return nil
}

func replayDockerState(state jsonx.Value, code byte, stderr string) error {
	ok2 := boardDisplay(state, "Status", "") != "exited"
	if !ok2 {
		v, _ := state.Get("ExitCode")
		ok2 = !rt.Equal(v.AsInt(), new(int(code)))
	}
	ok4 := ok2
	if !ok4 {
		v2, _ := state.Get("Error")
		ok4 = !rt.Equal(v2.AsString(), new(""))
	}
	ok6 := ok4
	if !ok6 {
		v3, _ := state.Get("OOMKilled")
		ok6 = !rt.Equal(v3.AsBool(), new(false))
	}
	if ok6 {
		return UsageError{Message: "Docker did not complete a normal test run: " + orderedJSON(state) + "; " + rt.Trim(stderr)}
	}
	return nil
}

func replayDockerAttach(h *Host, root, id string, seconds int) (jsonx.Value, error) {
	output, err := replayDockerOutput(h, root, []string{"start", "--attach", id}, seconds)
	if err != nil {
		failure := err.(UsageError)
		if failure.Message == "Docker command timed out" {
			return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "timed_out", B: jsonx.Bool(true)}}), nil
		}
		return jsonx.Value{}, UsageError{Message: failure.Message}
	}
	if !output.Status.Exited() {
		return jsonx.Value{}, UsageError{Message: "Docker process terminated without an exit code"}
	}
	diagnostic := rt.Lossy(output.Stderr)
	if output.Status.Number >= 125 && output.Status.Number <= 127 {
		return jsonx.Value{}, UsageError{Message: "isolated runtime failed: " + firstChars(diagnostic, 2000)}
	}
	inspect, err := replayDockerOutput(h, root, []string{"container", "inspect", "--format", "{{json .State}}", id}, 10)
	if err != nil {
		return jsonx.Value{}, err
	}
	if inspect.Status != sys.ExitCode(0) {
		detail := rt.Trim(rt.Lossy(inspect.Stderr))
		return jsonx.Value{}, UsageError{Message: "Docker state inspection failed: " + detail}
	}
	raw, err := rt.Text(inspect.Stdout)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid Docker state UTF-8"}
	}
	state, err := jsonx.Parse(raw)
	if err != nil {
		errValue := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: guardJSONError(raw, errValue)}
	}
	if err := replayDockerState(state, output.Status.Number, diagnostic); err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "exit", B: cockpitNum(int(output.Status.Number))}, rt.Tuple2[string, jsonx.Value]{A: "stdout", B: cockpitStr(rt.Lossy(output.Stdout))}}), nil
}

func replayDockerRun(h *Host, root, name string, args []string, seconds int) (jsonx.Value, error) {
	created, err := replayDockerOutput(h, root, args, 15)
	if err != nil {
		failure := err.(UsageError)
		var cleanup string
		subject := rt.TryUnit(replayDockerRemove(h, root, name))
		if subject.Err == nil {
			cleanup = "container removed"
		} else {
			errValue := subject.Err.(UsageError)
			cleanup = "container state unknown: " + errValue.Message
		}
		return jsonx.Value{}, UsageError{Message: "Docker create for " + name + ": " + failure.Message + "; " + cleanup}
	}
	if created.Status != sys.ExitCode(0) {
		detail := rt.Trim(rt.Lossy(created.Stderr))
		return jsonx.Value{}, UsageError{Message: "Docker create for " + name + ": " + detail}
	}
	id := rt.Trim(rt.Lossy(created.Stdout))
	valid := e2eHex64(rt.AsciiLower(id))
	var target string
	if valid {
		target = id
	} else {
		target = name
	}
	result := rt.Try(func() (jsonx.Value, error) {
		if !valid {
			return jsonx.Value{}, UsageError{Message: "Docker create did not return a container ID"}
		}
		v, err := replayDockerAttach(h, root, id, seconds)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}())
	cleanup := rt.TryUnit(replayDockerRemove(h, root, target))
	if result.Err != nil {
		errValue := result.Err.(UsageError)
		if cleanup.Err != nil {
			problem := cleanup.Err.(UsageError)
			return jsonx.Value{}, UsageError{Message: errValue.Message + "; " + problem.Message}
		}
		return jsonx.Value{}, UsageError{Message: errValue.Message}
	}
	if cleanup.Err != nil {
		problem := cleanup.Err.(UsageError)
		if mcpBool(result.Value, "timed_out") {
			return jsonx.Value{}, UsageError{Message: "isolated execution timed out; " + problem.Message}
		}
		return jsonx.Value{}, UsageError{Message: problem.Message}
	}
	return result.Value, nil
}
