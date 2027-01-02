package dmb

import (
	"slices"
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func loopSupervisedContract(goal LoopGoal, manifest *jsonx.Value, sprint *int64, opts LoopCliOpts) error {
	fields := goal.Fields
	if manifest == nil || fields.Lookup("requirements") == nil || rt.Trim(goal.Body) == "" {
		return DbError{Message: "supervise requires the original request in the goal body, requirements IDs and a manifest"}
	}
	ok2 := sprint != nil || opts.CyclesOpt != nil
	if !ok2 {
		v, _ := fields.Get("mode")
		ok2 = rt.AsciiLower(rt.Trim(v)) == "improve"
	}
	if ok2 {
		return DbError{Message: "supervise checks the entire goal; remove sprint and improvement-cycle settings"}
	}
	v2, _ := fields.Get("check")
	check := rt.Trim(v2)
	found := manifest
	if found == nil {
		found = new(jsonx.Value{})
	}
	for _, row := range rulesRows(*found, "slices") {
		if check == loopTrim(row, "check") {
			return DbError{Message: "supervise requires a joined check distinct from each slice check"}
		}
	}
	reuse := []string{"resume", "--resume", "--continue", "--session", "--session-id", "--fork-session", "-r", "-c"}
	for _, key := range []string{"harness_args", "fallback_harness_args", "escalate_harness_args"} {
		v3, _ := fields.Get(key)
		v4, err := loopShlexSplit(v3)
		if err != nil {
			return err
		}
		for _, arg := range v4 {
			flag, _ := rt.At(rt.Split(arg, "="), 0)
			if slices.Contains(reuse, flag) {
				return DbError{Message: "supervised workers require fresh sessions; remove " + flag + " from " + key}
			}
		}
	}
	return nil
}

func loopCheckpointRequired(h *Host, state *GoalProgress, dir, phase string) error {
	state.Phase = phase
	state.UpdatedAt = cqIso(h)
	if err := boardAtomic(h, dir, "run-state.json", prettyJSON(jsonx.Encode(*state))); err != nil {
		return LoopStop{Code: 4, Reason: "checkpoint_write_failed"}
	}
	return nil
}

func loopCancel(h *Host, ctx LoopContext) (byte, error) {
	found := loopStateLoad(h, ctx.LogDir)
	if found == nil {
		h.Stdio.Eprintln("no supervised run to cancel")
		return 1, nil
	}
	state := *found
	v, _ := rt.At(state.Args, 0)
	if v != "supervise" || !slices.Contains(state.Args, wsReal(h, ctx.GoalLabel)) {
		return 1, nil
	}
	if err := boardAtomic(h, ctx.LogDir, "cancel", state.RunID); err != nil {
		h.Stdio.Eprintln("cannot persist cancellation")
		return 1, nil
	}
	if err := h.Stdio.Write([]byte("cancellation requested for " + state.RunID + " at the next worker boundary\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

func loopCancelled(h *Host, run LoopRun) bool {
	path, err := boardContained(h, run.Ctx.LogDir, "cancel")
	if err != nil {
		return true
	}
	v, _ := h.Fs.ReadText(path)
	return v == run.State.RunID
}

func loopDetach(h *Host, ctx LoopContext, args []string) (byte, error) {
	if goalActive(h, ctx.LogDir) {
		h.Stdio.Eprintln("goal already running")
		return 1, nil
	}
	exe, err := studioExecutable(h)
	if err != nil {
		h.Stdio.Eprintln("cannot locate dmb executable")
		return 1, nil
	}
	ticket := h.Clock.Now()
	dir, err := boardContained(h, ctx.Root, ctx.LogDir)
	if err != nil {
		return 4, nil
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return 0, err
	}
	ready, err := boardContained(h, dir, "watch-"+strconv.Itoa(ticket))
	if err != nil {
		return 4, nil
	}
	cmd := sys.NewCommand(exe)
	cmd.Args = []string{"loop", "watch", "--watch-ticket", strconv.Itoa(ticket)}
	for _, a := range args {
		if a != "--background" {
			cmd.Args = append(cmd.Args, a)
		}
	}
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: false, ResetSigpipe: true, Detached: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return 0, err
	}
	var pid uint32
	subject := child.Detach()
	if subject.Err == nil {
		pid = subject.Value
	} else {
		errorValue := subject.Err.(sys.IoDetachError)
		errorValue.Child.Abort()
		return 1, nil
	}
	for range 200 {
		response := rt.Try(h.Fs.ReadText(ready)).Option()
		if response != nil {
			_ = h.Fs.Remove(ready)
			if *response == "failed" {
				h.Stdio.Eprintln("supervision refused; inspect loop status and interrupted state")
				return 1, nil
			}
			if err := h.Stdio.Write([]byte("watchdog " + strconv.Itoa(int(pid)) + "; supervisor " + *response + "; dmb loop status " + ctx.GoalRel + " --json\n")); err != nil {
				return 0, err
			}
			return 0, nil
		}
		h.Clock.Sleep(time.Duration(50) * time.Millisecond)
	}
	h.Stdio.Eprintln("watchdog " + strconv.Itoa(int(pid)) + " launched but startup unconfirmed; inspect loop status before retrying")
	return 1, nil
}

func loopWatchRelease(h *Host, dir string, prior GoalProgress) *byte {
	for range 100 {
		if !goalActive(h, dir) {
			break
		}
		h.Clock.Sleep(time.Duration(50) * time.Millisecond)
	}
	if goalActive(h, dir) {
		return new(byte(1))
	}
	found := loopStateLoad(h, dir)
	if found == nil {
		return new(byte(0))
	}
	current := *found
	if current.RunID != prior.RunID || current.PID != prior.PID {
		return new(byte(0))
	}
	return nil
}

func loopWatchFailedStart(h *Host, dir string, ticket int) {
	if fileExists(h, nativeJoin(dir, "watch-"+strconv.Itoa(ticket))) || fileExists(h, nativeJoin(dir, "latest-summary.json")) {
		return
	}
	_ = boardAtomic(h, dir, "watch-"+strconv.Itoa(ticket), "failed")
}

func loopWatch(h *Host, ctx LoopContext, args []string) (byte, error) {
	exe, err := studioExecutable(h)
	if err != nil {
		return 1, nil
	}
	if ctx.Opts.Ticket == nil {
		return 1, nil
	}
	ticket := *ctx.Opts.Ticket
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	cmd := sys.NewCommand(exe)
	cmd.Args = []string{"loop", "supervise"}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	for restart := range 4 {
		child, err := h.Process.Spawn(cmd, options)
		if err != nil {
			return 0, err
		}
		pid := child.PID()
		status, err := child.Wait()
		if err != nil {
			return 0, err
		}
		state := loopStateLoad(h, ctx.LogDir)
		ok := state == nil
		if !ok {
			found := state
			if found == nil {
				found = new(GoalProgress{Identity: GoalIdentity{}})
			}
			ok = int(found.PID) != int(pid)
		}
		if ok {
			if restart == 0 {
				loopWatchFailedStart(h, ctx.LogDir, ticket)
			}
			return 0, nil
		}
		if state == nil {
			return 1, nil
		}
		prior := *state
		ok3 := restart == 3
		if !ok3 {
			v, _ := rt.At(prior.Args, 0)
			ok3 = v != "supervise"
		}
		if ok3 {
			return 1, nil
		}
		if status.Exited() && status.Number == 4 {
			return 4, nil
		}
		if found2 := loopWatchRelease(h, ctx.LogDir, prior); found2 != nil {
			return *found2, nil
		}
		cmd.Args = loopLaunchArgs("supervise", args, true)
		h.Clock.Sleep(time.Duration(250) * time.Millisecond)
	}
	return 1, nil
}
