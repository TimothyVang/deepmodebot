package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LoopBeginError struct {
	Message string
	Code    byte
}

func (e LoopBeginError) Error() string { return rt.Failure("LoopBeginError", e) }

func loopStateLoad(h *Host, logDir string) *GoalProgress {
	path, err := boardContained(h, logDir, "run-state.json")
	if err != nil {
		return nil
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return nil
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		return nil
	}
	if found := data.Lookup("identity"); found != nil {
		for _, key := range []string{"frontmatter_sha256", "harness", "is_improve"} {
			if found.Lookup(key) == nil {
				return nil
			}
		}
	}
	v, err := jsonx.Decode[GoalProgress](raw)
	if err != nil {
		return nil
	}
	return new(v)
}

func loopStateJSON(state GoalProgress) jsonx.Value {
	v, err := jsonx.Parse(jsonx.Encode(state))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func loopIterations(state GoalProgress) string {
	if state.Limit == 0 {
		return strconv.Itoa(state.Iteration) + " iterations used (persistent)"
	}
	return strconv.Itoa(state.Iteration) + " of " + strconv.Itoa(state.Limit) + " iterations used"
}

func loopUsage(state GoalProgress) string {
	dollar := "$"
	return loopIterations(state) + ", " + dollar + gapSupportFixed(state.SpentUsd) + " spent"
}

func loopStateGuidance(state GoalProgress, statusCommand string, running bool) jsonx.Value {
	used := loopUsage(state)
	var status string
	if running {
		status = "running"
	} else {
		status = "interrupted"
	}
	var next string
	if running {
		next = "Process " + strconv.Itoa(int(state.PID)) + " is running it (" + state.Phase + "; " + used + "). Check again with `" + statusCommand + "`."
	} else {
		next = "The run stopped without finishing (" + used + "). Continue it with `dmb loop resume`."
	}
	var command string
	if running {
		command = statusCommand
	} else {
		command = "dmb loop resume"
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr(status)}, rt.Tuple2[string, jsonx.Value]{A: "next_action", B: cockpitStr(next)}, rt.Tuple2[string, jsonx.Value]{A: "resume_command", B: cockpitStr(command)}})
}

func loopNewState(h *Host, identity GoalIdentity, args []string, limit int, guard, configGuard rt.Map[string, string]) GoalProgress {
	var pid uint32
	if sys.Target() == sys.Windows {
		pid = LoopPidWin()
	} else {
		pid = uint32(LoopPidPosix())
	}
	stamp := rt.Replace(rt.Replace(rt.Replace(cqIso(h), "-", ""), ":", ""), "Z", "")
	return GoalProgress{
		Identity:    identity,
		Args:        slices.Clone(args),
		Limit:       limit,
		RunID:       stamp + "-" + strconv.Itoa(int(pid)),
		PID:         pid,
		GuardDigest: loopContractDigest(guard, configGuard),
	}
}

func loopContractDigest(guard, configGuard rt.Map[string, string]) string {
	digests := []rt.Map[string, string]{rt.Clone(guard), rt.Clone(configGuard)}
	v, err := jsonx.Parse(jsonx.Encode(digests))
	if err != nil {
		v = jsonx.Value{}
	}
	input := orderedJSON(v)
	return hex.EncodeToString(rt.SHA256([]byte(input)))
}

func loopLock(h *Host, logDir string) (_ *sys.File, err error) {
	fd, err := h.Fs.Open(nativeJoin(logDir, "run.lock"), sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, LoopBeginError{Message: "cannot open the loop lock: " + gateMapError(failure.Kind), Code: 1}
	}
	defer func() {
		if err != nil {
			_ = h.Fs.Close(fd)
		}
	}()
	for range 10 {
		subject := rt.TryUnit(h.Fs.Lock(fd, sys.TryLockExclusive))
		if subject.Err == nil {
			return fd, nil
		}
		errValue := subject.Err.(sys.IoError)
		if errValue.Kind != sys.WouldBlock {
			return nil, LoopBeginError{Message: "cannot lock the loop: " + gateMapError(errValue.Kind), Code: 1}
		}
		h.Clock.Sleep(time.Duration(50) * time.Millisecond)
	}
	owner := ""
	if found := loopStateLoad(h, logDir); found != nil {
		owner = " (pid " + strconv.Itoa(int(found.PID)) + ", iteration " + strconv.Itoa(found.Iteration) + ")"
	}
	return nil, LoopBeginError{Message: "another `dmb loop` is already running this goal" + owner, Code: 1}
}

func loopStateSave(h *Host, state *GoalProgress, dir, phase string) {
	state.Phase = phase
	state.UpdatedAt = cqIso(h)
	path := "run-state.json"
	warning := "warning: this loop cannot be resumed if it is interrupted"
	target, err := boardContained(h, dir, path)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(warning + ": " + failure.Message)
		return
	}
	if err := h.Fs.WriteAtomic(target, []byte(prettyJSON(jsonx.Encode(*state)))); err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			h.Stdio.Eprintln(warning + ": " + gateMapError(failure.Kind))
		}
	}
}

func loopStateClear(h *Host, dir string) {
	_ = h.Fs.Remove(nativeJoin(dir, "run-state.json"))
}

func loopInterruptedState(h *Host, dir string, supervised bool) (*GoalProgress, error) {
	state := loopStateLoad(h, dir)
	if state == nil && supervised && fileExists(h, nativeJoin(dir, "run-state.json")) {
		return nil, LoopBeginError{Code: 4, Message: "unreadable interrupted state; inspect it before using --fresh"}
	}
	return state, nil
}

func loopResumeIdentity(prior, next GoalProgress, supervised bool) (bool, error) {
	changed := jsonx.Encode(prior.Identity) != jsonx.Encode(next.Identity)
	ok2 := supervised
	if !ok2 {
		v, _ := rt.At(prior.Args, 0)
		ok2 = v == "supervise"
	}
	if ok2 && (!rt.Equal(prior.Args, next.Args) || changed) {
		return false, LoopBeginError{Code: 4, Message: "supervised goal or launch parameters changed; use loop resume or explicitly start --fresh"}
	}
	return !changed, nil
}

func loopResumeOr(h *Host, newState GoalProgress, dir string, fresh bool) (GoalProgress, error) {
	if fresh {
		return rt.Clone(newState), nil
	}
	v, _ := rt.At(newState.Args, 0)
	supervised := v == "supervise"
	v2, err := loopInterruptedState(h, dir, supervised)
	if err != nil {
		return GoalProgress{}, err
	}
	if v2 == nil {
		return rt.Clone(newState), nil
	}
	prior := *v2
	v3, err := loopResumeIdentity(prior, newState, supervised)
	if err != nil {
		return GoalProgress{}, err
	}
	if !v3 {
		return rt.Clone(newState), nil
	}
	if prior.GuardDigest != newState.GuardDigest {
		return GoalProgress{}, LoopBeginError{
			Code:    4,
			Message: "protected files or guardrail configs changed while this loop was interrupted; restore them, or rerun with --fresh to accept them and start over",
		}
	}
	if prior.DeadlineMS == nil && newState.DeadlineMS != nil {
		return GoalProgress{}, LoopBeginError{Code: 4, Message: "an untimed interrupted run already exists; use --fresh to start a time window"}
	}
	prior.Args = slices.Clone(newState.Args)
	prior.PID = newState.PID
	prior.Limit = newState.Limit
	h.Stdio.Eprintln("continuing interrupted run " + prior.RunID + ": " + loopUsage(prior))
	return prior, nil
}

// The caller retains this descriptor until the entire goal run has ended.
func loopBegin(h *Host, logDir string, newState GoalProgress, fresh bool) (_ *sys.File, _ GoalProgress, err error) {
	fd, err := loopLock(h, logDir)
	if err != nil {
		return nil, GoalProgress{}, err
	}
	defer func() {
		if err != nil {
			_ = h.Fs.Close(fd)
		}
	}()
	state, err := loopResumeOr(h, newState, logDir, fresh)
	if err != nil {
		return nil, GoalProgress{}, err
	}
	v, _ := rt.At(state.Args, 0)
	if v == "supervise" {
		if err := loopCheckpointRequired(h, &state, logDir, "checking"); err != nil {
			return nil, GoalProgress{}, LoopBeginError{Code: 4, Message: "cannot persist supervised run state"}
		}
	} else {
		loopStateSave(h, &state, logDir, "checking")
	}
	return fd, state, nil
}

func loopHarnessArgs(state GoalProgress, fields rt.Map[string, string]) string {
	var key string
	if state.OnFallback {
		key = "fallback_harness_args"
	} else if state.Escalated {
		key = "escalate_harness_args"
	} else {
		key = "harness_args"
	}
	v, _ := fields.Get(key)
	return v
}

func loopUseFallback(state *GoalProgress, fields rt.Map[string, string]) bool {
	if state.OnFallback || fields.Lookup("fallback_harness_args") == nil {
		return false
	}
	state.OnFallback = true
	return true
}

func loopAfterHarness(state *GoalProgress, exit *int32, fields rt.Map[string, string]) (float64, error) {
	if exit != nil && *exit == 0 {
		state.HarnessFailures = 0
		state.QuotaWaitedMinutes = 0.0
		return 0.0, nil
	}
	state.HarnessFailures++
	v, _ := fields.Get("harness_retries")
	retries, err := rt.ParseCount(v)
	if err != nil {
		retries = 2
	}
	if state.HarnessFailures > retries {
		var v2 string
		if exit == nil {
			v2 = "harness_timeout"
		} else {
			v2 = "harness_failure"
		}
		return 0, DbError{Message: v2}
	}
	v3, _ := fields.Get("harness_retry_backoff_seconds")
	delay, err := rt.ParseFloat(v3)
	if err != nil {
		delay = 10.0
	}
	end := min(state.HarnessFailures, 16)
	for i := 1; i < end; i++ {
		delay *= 2.0
	}
	if delay > 600.0 {
		return 600.0, nil
	}
	return delay, nil
}

func loopWallMS(h *Host) int64 {
	return h.Clock.Wall().Ns / int64(time.Millisecond)
}

func loopCheckTime(h *Host, state GoalProgress) error {
	if state.DeadlineMS != nil && loopWallMS(h) >= *state.DeadlineMS {
		h.Stdio.Eprintln("time window expired; no more workers will be launched")
		return LoopStop{Code: 2, Reason: "time_window"}
	}
	return nil
}

func loopSleep(h *Host, state GoalProgress, seconds float64) {
	if !(seconds > 0) {
		return
	}
	ms := math.Round(seconds * 1000)
	if state.DeadlineMS != nil {
		ms = min(ms, float64(*state.DeadlineMS-loopWallMS(h)))
	}
	if ms > 0 {
		h.Clock.Sleep(time.Duration(min(ms, float64(math.MaxInt64/int64(time.Millisecond)))) * time.Millisecond)
	}
}

func loopWaitForQuota(h *Host, state *GoalProgress, dir string, fields rt.Map[string, string]) bool {
	v, _ := fields.Get("quota_wait_minutes")
	v2, _ := rt.ParseFloat(v)
	left := v2 - state.QuotaWaitedMinutes
	if left <= 0.0 {
		return false
	}
	var nap float64
	if left < 15.0 {
		nap = left
	} else {
		nap = 15.0
	}
	h.Stdio.Eprintln("iteration " + strconv.Itoa(state.Iteration) + ": usage limit reached; trying again in " + strconv.Itoa(int(math.Round(nap))) + " min")
	loopStateSave(h, state, dir, "waiting_quota")
	loopSleep(h, *state, nap*60)
	state.QuotaWaitedMinutes += nap
	state.OnFallback = false
	return true
}

func loopReplayableArgs(h *Host, args []string, target *string, goalPath string) []string {
	goal := wsReal(h, goalPath)
	var out []string
	replaced := false
	for _, word := range args {
		if word == "--fresh" {
			continue
		}
		if !replaced && rt.Equal(target, new(word)) {
			out = append(out, goal)
			replaced = true
		} else {
			out = append(out, word)
		}
	}
	if !replaced {
		_ = rt.InsertAt(&out, min(1, len(out)), goal)
	}
	return out
}

func loopShlexJoin(words []string) string {
	safe := compileRule("^[A-Za-z0-9_@%+=:,./-]+$")
	var args []string
	for _, word := range words {
		if findRule(safe, word, 0) != nil {
			args = append(args, word)
		} else {
			escaped := rt.Replace(word, "'", "'\"'\"'")
			args = append(args, "'"+escaped+"'")
		}
	}
	return strings.Join(args, " ")
}

func loopInterrupted(h *Host, root string) []rt.Tuple2[string, GoalProgress] {
	base := nativeJoin(root, ".scratch/loop")
	var found []rt.Tuple2[string, GoalProgress]
	for _, name := range ompEntries(h, base) {
		dir, err := boardContained(h, root, nativeJoin(base, name))
		if err != nil {
			continue
		}
		if !wsIsDir(h, dir) || goalActive(h, dir) {
			continue
		}
		found2 := loopStateLoad(h, dir)
		if found2 == nil {
			continue
		}
		state := *found2
		found = append(found, rt.Tuple2[string, GoalProgress]{A: dir, B: state})
	}
	return found
}

func loopResumeInterrupted(h *Host, path string) (byte, error) {
	root, err := loopProjectRoot(h, path)
	if err != nil {
		root = wsAbsolute(h, path)
	}
	runs := loopInterrupted(h, root)
	if len(runs) == 0 {
		if err := h.Stdio.Write([]byte("no interrupted loops in " + root + "\n")); err != nil {
			return 0, err
		}
	}
	var result byte
	for _, item := range runs {
		if err := h.Stdio.Write([]byte("dmb loop " + loopShlexJoin(item.B.Args) + "\n")); err != nil {
			return 0, err
		}
		action, _ := rt.At(item.B.Args, 0)
		var exit byte
		if action == "run" || action == "improve" || action == "supervise" {
			v, err := loopCLI(h, item.B.Args)
			if err != nil {
				return 0, err
			}
			exit = v
		} else {
			h.Stdio.Eprintln("invalid interrupted loop action")
			exit = 2
		}
		if result == 0 {
			result = exit
		}
	}
	return result, nil
}
