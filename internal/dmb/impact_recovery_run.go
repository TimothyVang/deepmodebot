package dmb

import (
	"encoding/hex"
	"math"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type RecoverSession struct {
	Root    string
	Plan    jsonx.Value
	Paths   jsonx.Value
	Hashes  jsonx.Value
	Target  string
	Receipt string
	State   jsonx.Value
}

func recoverVerify(h *Host, session RecoverSession, current string) error {
	v2 := boardNow(h)
	v, err := recoverParam(session.Plan, "expires")
	if err != nil {
		return err
	}
	if v2 >= v {
		return UsageError{Message: "approval expired"}
	}
	for _, key := range recoverFiles {
		path := boardDisplay(session.Paths, key, "")
		var expected string
		if key == "target" {
			expected = boardDisplay(session.Hashes, current, "")
		} else {
			expected = boardDisplay(session.Hashes, key, "")
		}
		v3, err := recoverPath(h, session.Root, path)
		if err != nil {
			return err
		}
		ok := v3 != path
		if !ok {
			v4, err := recoverHash(h, path)
			if err != nil {
				return err
			}
			ok = v4 != expected
		}
		if ok {
			return UsageError{Message: key + " drifted"}
		}
	}
	return nil
}

func recoverRecord(h *Host, session *RecoverSession, phase string) error {
	session.State = tourPut(session.State, "state", cockpitStr(phase))
	text := impactCanonical(session.State, false, true)
	if err := recoverReplace(h, session.Receipt, []byte(text), ""); err != nil {
		return err
	}
	return nil
}

func recoverInstall(h *Host, session RecoverSession, source, current string) error {
	if err := recoverVerify(h, session, current); err != nil {
		return err
	}
	bytesValue, err := recoverBytes(h, boardDisplay(session.Paths, source, ""))
	if err != nil {
		return err
	}
	if hex.EncodeToString(rt.SHA256(bytesValue)) != boardDisplay(session.Hashes, source, "") {
		return UsageError{Message: source + " drifted"}
	}
	if err := recoverReplace(h, session.Target, bytesValue, boardDisplay(session.Hashes, current, "")); err != nil {
		return err
	}
	return nil
}

func recoverProbe(h *Host, session RecoverSession, timeout int) (jsonx.Value, error) {
	cmd := sys.NewCommand(boardDisplay(session.Paths, "probe", ""))
	cmd.Args = []string{session.Target}
	cmd.Cwd = session.Root
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	deadline := h.Clock.Now() + timeout
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot start health probe"}
	}
	out := []byte(nil)
	errValue := []byte(nil)
	if rt.TryUnit(routePump(h, child, "", deadline, &out, &errValue, true, math.MaxInt)).Err != nil {
		child.Abort()
		return jsonx.Value{}, UsageError{Message: "health probe failed or timed out"}
	}
	result := rt.Try(child.CloseExit())
	if result.Err != nil {
		return jsonx.Value{}, UsageError{Message: "health probe failed"}
	}
	if !result.Value.Exited() {
		return jsonx.Value{}, UsageError{Message: "health probe failed"}
	}
	if result.Value.Number != 0 {
		return jsonx.Value{}, UsageError{Message: "health probe failed"}
	}
	result2, err := impactScheduleJSON(out)
	if err != nil {
		return jsonx.Value{}, err
	}
	value, _ := result2.Get("value")
	if _, err := recoverNumber(value); err != nil {
		return jsonx.Value{}, err
	}
	return value, nil
}

func recoverNs(seconds float64) (int, error) {
	if seconds <= 0.0 || seconds > 9223372036.0 {
		return 0, UsageError{Message: "invalid monitoring window"}
	}
	return max(1, int(math.Round(seconds*1000000000.0))), nil
}

func recoverMonitor(h *Host, session *RecoverSession, baseline float64, interval, duration int) error {
	end := h.Clock.Now() + duration
	threshold, err := recoverParam(session.Plan, "threshold")
	if err != nil {
		return err
	}
	for h.Clock.Now() < end {
		if err := recoverVerify(h, *session, "deploy"); err != nil {
			return err
		}
		now := h.Clock.Now()
		if now >= end {
			break
		}
		value, err := recoverProbe(h, *session, max(1000000, min(interval, end-now)))
		if err != nil {
			return err
		}
		if err := recoverVerify(h, *session, "deploy"); err != nil {
			return err
		}
		v, err := recoverNumber(value)
		if err != nil {
			return err
		}
		if v-baseline >= threshold {
			session.State = tourPut(session.State, "observed", value)
			if err := recoverRecord(h, session, "rolling_back"); err != nil {
				return err
			}
			if err := recoverInstall(h, *session, "rollback", "deploy"); err != nil {
				return err
			}
			if err := recoverRecord(h, session, "rolled_back"); err != nil {
				return err
			}
			return nil
		}
		after := h.Clock.Now()
		if after < end {
			h.Clock.Sleep(time.Duration(int64((min(interval, end-after)+999999)/1000000)) * time.Millisecond)
		}
	}
	if err := recoverVerify(h, *session, "deploy"); err != nil {
		return err
	}
	if err := recoverRecord(h, session, "healthy"); err != nil {
		return err
	}
	return nil
}

func recoverDeploy(h *Host, session *RecoverSession) error {
	if err := recoverVerify(h, *session, "target"); err != nil {
		return err
	}
	expires, err := recoverParam(session.Plan, "expires")
	if err != nil {
		return err
	}
	duration, err := recoverParam(session.Plan, "duration")
	if err != nil {
		return err
	}
	span, err := recoverNs(duration)
	if err != nil {
		return err
	}
	v, err := recoverParam(session.Plan, "interval")
	if err != nil {
		return err
	}
	interval, err := recoverNs(v)
	if err != nil {
		return err
	}
	v2, err := recoverNs(expires - boardNow(h))
	if err != nil {
		return err
	}
	timeout := min(interval, v2)
	value, err := recoverProbe(h, *session, timeout)
	if err != nil {
		return err
	}
	if err := recoverVerify(h, *session, "target"); err != nil {
		return err
	}
	baseline, err := recoverNumber(value)
	if err != nil {
		return err
	}
	v3, err := recoverParam(session.Plan, "baseline_max")
	if err != nil {
		return err
	}
	if baseline > v3 {
		return UsageError{Message: "baseline is not healthy"}
	}
	if boardNow(h)+duration >= expires {
		return UsageError{Message: "approval expires before monitoring deadline"}
	}
	session.State = tourPut(session.State, "baseline", value)
	if err := recoverRecord(h, session, "deploying"); err != nil {
		return err
	}
	if err := recoverInstall(h, *session, "deploy", "target"); err != nil {
		return err
	}
	if err := recoverRecord(h, session, "monitoring"); err != nil {
		return err
	}
	if err := recoverMonitor(h, session, baseline, interval, span); err != nil {
		return err
	}
	return nil
}

func recoverRun(h *Host, root string, plan jsonx.Value, digest string) (jsonx.Value, error) {
	paths, _ := plan.Get("paths")
	target := boardDisplay(paths, "target", "")
	lock := target + ".recovery-lock"
	receipt := target + ".recovery-" + digest + ".json"
	for _, key := range recoverFiles {
		if boardDisplay(paths, key, "") == receipt {
			return jsonx.Value{}, UsageError{Message: "receipt conflicts with approved files"}
		}
	}
	// Exclusive creation also conflicts with the checkout runner's directory lock.
	fd, err := h.Fs.OpenMode(lock, sys.OpenCreateNew, 384)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot acquire target lock"}
	}
	defer func() {
		_ = h.Fs.Close(fd)
		_ = h.Fs.Remove(lock)
	}()
	state := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "approval", B: cockpitStr(digest)}, rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr("started")}, rt.Tuple2[string, jsonx.Value]{A: "target", B: cockpitStr(target)}})
	if err := recoverCreate(h, receipt, state); err != nil {
		return jsonx.Value{}, err
	}
	v, _ := plan.Get("sha256")
	session := RecoverSession{Root: root, Plan: plan, Paths: paths, Hashes: v, Target: target, Receipt: receipt, State: state}
	if err := recoverDeploy(h, &session); err != nil {
		failure := err.(UsageError)
		v2, _ := session.State.Get("state")
		session.State = tourPut(session.State, "failed_phase", v2)
		session.State = tourPut(session.State, "error", cockpitStr("ValueError: "+failure.Message))
		if err := recoverRecord(h, &session, "error"); err != nil {
			return jsonx.Value{}, err
		}
		return jsonx.Value{}, UsageError{Message: failure.Message}
	}
	return session.State, nil
}
