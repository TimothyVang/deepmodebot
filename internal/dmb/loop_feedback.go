package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func loopFeedbackCommand(command string) (string, bool, error) {
	raw := rt.Trim(command)
	v, ok := strings.CutPrefix(raw, "test:")
	if !ok {
		v = raw
	}
	cmd := rt.Trim(v)
	if cmd == "false" {
		return "", false, DbError{Message: "No acceptance check configured. Replace the scaffold's `false` with a behavioral check."}
	}
	valid, err := boardValidateCmd(cmd)
	if err != nil {
		failure := err.(DbError)
		return "", false, DbError{Message: "Invalid feedback: " + failure.Message + ". Supply a check that can detect a broken outcome."}
	}
	return valid, strings.HasPrefix(raw, "test:"), nil
}

func loopLimited(h *Host, cmd sys.Command, seconds float64) (*int32, string) {
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return new(int32(1)), "check spawn failed: " + gateMapError(failure.Kind) + "\n"
	}
	now := h.Clock.Now()
	var deadline int
	if seconds >= float64(math.MaxInt-now)/1000000000.0 {
		deadline = math.MaxInt
	} else {
		deadline = now + int(seconds*1000000000.0)
	}
	stdout, stderr, err := boardPipes(h, child, deadline, true)
	if err != nil {
		failure := err.(sys.IoError)
		child.Abort()
		if failure.Kind == sys.TimedOut {
			return nil, ""
		}
		return new(int32(1)), "check spawn failed: " + gateMapError(failure.Kind) + "\n"
	}
	text := loopHarnessOutput(stdout, stderr)
	status, err := child.Wait()
	if err != nil {
		return nil, text
	}
	var code *int32
	if status.Exited() {
		code = new(int32(status.Number))
	} else {
		code = nil
	}
	return code, text
}

func loopRunCheck(h *Host, command, root string, protect []string, minutes float64) (*int32, string) {
	loopClearCaches(h, root, protect)
	cmd := boardShell(h, root, command)
	if sys.Target() == sys.Windows {
		if found := proofSh(h); found != nil {
			cmd.Program = *found
			cmd.RawWinArgs = nil
			cmd.Args = []string{"-c", command}
		}
	}
	var v float64
	if minutes*60.0 > 0.1 {
		v = minutes * 60.0
	} else {
		v = 0.1
	}
	return loopLimited(h, cmd, v)
}

func loopFeedbackCheck(h *Host, command, root string, protect []string, minutes float64) (*int32, string, error) {
	cmd, typed, err := loopFeedbackCommand(command)
	if err != nil {
		return nil, "", err
	}
	before := loopProtectDigest(h, root, protect)
	code, output := loopRunCheck(h, cmd, root, protect, minutes)
	if !(len(loopChangedKeys(before, loopProtectDigest(h, root, protect))) == 0) {
		return nil, "", DbError{Message: "Verification changed protected inputs. Restore them and make the check read-only."}
	}
	if rt.Equal(code, new(int32(126))) || rt.Equal(code, new(int32(127))) || rt.Equal(code, new(int32(9009))) || strings.HasPrefix(output, "check spawn failed:") {
		return nil, "", DbError{Message: "Cannot run verification; repair the command before dispatch.\n" + output}
	}
	if rt.Equal(code, new(int32(0))) && typed && !boardTestOutputPassed(output) {
		return nil, "", DbError{Message: "Test proof missing, empty, skipped or failing. Run the selected tests before dispatch.\n" + output}
	}
	return code, output, nil
}
