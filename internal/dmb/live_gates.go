package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func gateChildEnv(h *Host, standaloneGate bool) *[]string {
	// A packaged dmb is also dmb-gate. Never re-enter the parent Studio alias.
	if standaloneGate || h.Env.Var("DMB_INVOKED_AS") != nil {
		var env []string
		for _, pair := range h.Env.Entries() {
			key, err := rt.Text(pair.Key)
			if err != nil {
				continue
			}
			if rt.AsciiLower(key) == "dmb_invoked_as" {
				continue
			}
			value, err := rt.Text(pair.Value)
			if err != nil {
				continue
			}
			env = append(env, key+"="+value)
		}
		if standaloneGate {
			env = append(env, "DMB_INVOKED_AS=dmb-gate")
		}
		return new(env)
	}
	return nil
}

func runGateCmd(h *Host, dir, bin string, args []string, timeout int, standaloneGate bool) GateResult {
	cmd := sys.NewCommand(bin)
	cmd.Cwd = dir
	cmd.Args = slices.Clone(args)
	cmd.Env = gateChildEnv(h, standaloneGate)
	if timeout == 0 {
		return GateResult{Name: bin, ExitCode: 124, Output: "gate timed out"}
	}
	cmd.TimeoutNs = timeout
	out, err := h.Process.Run(cmd)
	if err != nil {
		if failure, ok := err.(sys.Nonzero); ok {
			out = failure.Output
		} else {
			if failure2, ok2 := err.(sys.IoError); ok2 && failure2.Kind == sys.TimedOut {
				return GateResult{Name: bin, ExitCode: 124, Output: "gate timed out"}
			}
			if _, ok := err.(sys.IoError); ok {
				return GateResult{Name: bin, ExitCode: 1, Output: "could not execute " + bin}
			}
		}
	}
	var code int32
	if out.Status.Exited() {
		code = int32(out.Status.Number)
	} else {
		code = 1
	}
	return GateResult{Name: bin, OK: code == 0, ExitCode: code, Output: out.Stdout + out.Stderr}
}

func leftNs(h *Host, deadline int) int {
	now := h.Clock.Now()
	if now < deadline {
		return deadline - now
	}
	return 0
}

func checkpointGit(h *Host, dir, run string, deadline int) (string, error) {
	probe := runGateCmd(h, dir, "git", []string{"rev-parse", "--is-inside-work-tree"}, leftNs(h, deadline), false)
	if !probe.OK || rt.Trim(probe.Output) != "true" {
		return "", nil
	}
	add := runGateCmd(h, dir, "git", []string{"add", "-A"}, leftNs(h, deadline), false)
	if !add.OK {
		return "", DbError{Message: "checkpoint add failed: " + add.Output}
	}
	message := "deepmode-studio checkpoint " + firstChars(run, 8)
	commit := runGateCmd(h, dir, "git", []string{"-c", "user.name=deepmode-studio", "-c", "user.email=studio@localhost", "commit", "-m", message, "--allow-empty"}, leftNs(h, deadline), false)
	if !commit.OK {
		return "", DbError{Message: "checkpoint commit failed: " + commit.Output}
	}
	head := runGateCmd(h, dir, "git", []string{"rev-parse", "--verify", "HEAD"}, leftNs(h, deadline), false)
	if !head.OK {
		return "", DbError{Message: "checkpoint head failed: " + head.Output}
	}
	return rt.Trim(head.Output), nil
}

func slopGate(h *Host, dir string, deadline int) GateResult {
	// Only the running Blood executable may verify this turn.
	bin, _ := studioExecutable(h)
	if bin == "" || !fileExists(h, bin) {
		return GateResult{Name: "dmb-gate:slop", ExitCode: 1, Output: "cannot locate the Studio executable for code verification"}
	}
	remaining := leftNs(h, deadline)
	var timeout int
	if remaining < 45000000000 {
		timeout = remaining
	} else {
		timeout = 45000000000
	}
	result := runGateCmd(h, dir, bin, []string{"slop", "--root", dir}, timeout, true)
	result.Name = "dmb-gate:slop"
	return result
}

func liveDecision(h *Host, tValue LiveThread, answer string, events []StreamEvent, force bool, prior []string, cfg StudioConfig, deadline int) GateDecision {
	problems := fenceProblems(h, tValue.Dir, events)
	var results []GateResult
	if !(len(problems) == 0) {
		results = append(results, GateResult{Name: "fence", ExitCode: 1, Output: strings.Join(problems, "\n"), Problems: problems})
	} else {
		if !shouldRunCodeGates(h, tValue.Dir, tValue.Base, events, force) {
			return GateDecision{Action: "allow", Skipped: true, Message: "Read-only / Q&A turn — code-mutation gates skipped."}
		}
		results = append(results, checkTraceReceipt(events, answer))
		results = append(results, slopGate(h, tValue.Dir, deadline))
	}
	return decideGates(results, prior, int32(len(prior)), cfg.MaxRejections, cfg.StallLimit)
}

func saveVerdicts(h *Host, db int, r LiveRun, attempt int32, decision GateDecision) error {
	for _, gate := range decision.Results {
		v8 := "INSERT INTO gate_verdicts(" + gateColumns + ") VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11)"
		v, err := liveID(db)
		if err != nil {
			return err
		}
		v3 := ParamText{v}
		v4 := ParamText{r.ID}
		v5 := ParamText{r.Thread}
		v6 := ParamInteger{int64(attempt)}
		v7 := ParamText{gate.Name}
		var v2 int64
		if gate.OK {
			v2 = 1
		} else {
			v2 = 0
		}
		if err := executeBound(db, v8, []Param{v3, v4, v5, v6, v7, ParamInteger{v2}, ParamInteger{int64(gate.ExitCode)}, ParamText{decision.Fingerprint}, ParamText{jsonx.Encode(gate.Problems)}, ParamText{gate.Output}, ParamText{liveStamp(h)}}); err != nil {
			return err
		}
	}
	return nil
}

func runVerdicts(db int, r LiveRun) ([]string, error) {
	stmt, err := prepareBound(db, "SELECT "+gateColumns+" FROM gate_verdicts WHERE run_id=?1 ORDER BY created_at DESC LIMIT 50", []Param{ParamText{r.ID}})
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []string
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		rows = append(rows, studioRow(stmt, gateColumns, true))
	}
	return rows, nil
}
