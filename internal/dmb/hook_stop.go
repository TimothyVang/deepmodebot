package dmb

import (
	"encoding/hex"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func hookStopRows(board BoardState, sid string) []BoardSpec {
	if board.SessionID != sid || board.Paused || !board.LockOK || !(len(board.OpenIds) == 0) || !(len(board.BlockedIds) == 0) || !(len(board.TamperedIds) == 0) || len(board.StaleIds) == 0 {
		return []BoardSpec{}
	}
	var rows []BoardSpec
	for _, row := range board.Specs {
		if !row.Stale {
			continue
		}
		if row.ProofKind != "cmd" && row.ProofKind != "test" {
			return []BoardSpec{}
		}
		rows = append(rows, row)
	}
	return rows
}

func hookRefreshProofs(h *Host, root string, sid, slug string) (*bool, error) {
	if !hookHasSessionBoard(h, root, sid) || hookSpecRubricMode(h, root) == HookSpecModeOff {
		return nil, nil
	}
	lock, err := boardLock(h, root, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = h.Fs.Close(lock)
	}()
	if !rt.Equal(boardResolve(h, root, nil, new(sid)), new(slug)) {
		return nil, nil
	}
	state, err := boardEvaluate(h, root, slug, false)
	if err != nil {
		return nil, err
	}
	rows := hookStopRows(state, sid)
	if len(rows) == 0 {
		return nil, nil
	}
	opts := BoardOptions{IncludePending: false, Stale: true, Jobs: 1, Timeout: 1800}
	cache, err := boardSchedule(h, root, rows, opts, state.CurrentTreeSha)
	if err != nil {
		return nil, err
	}
	db, err := boardOpen(h, root, slug)
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteClose(db)
	}()
	passed := true
	for _, item := range rows {
		row := item
		row.VerifiedTreeSha = state.CurrentTreeSha
		checks, err := jsonx.Decode[[]BoardCheck](row.Subchecks.Encode())
		if err != nil {
			return nil, DbError{Message: "invalid subchecks"}
		}
		replay := RecheckRow{Spec: row, Receipt: "", Invalid: false}
		proof, err := boardReplay(h, root, replay, row, &checks, cache)
		if err != nil {
			return nil, err
		}
		if err := boardStoreProof(db, slug, row, checks, proof); err != nil {
			return nil, err
		}
		if !proof.Passed {
			passed = false
		}
	}
	if err := boardCheckTree(h, root, state.CurrentTreeSha, rows); err != nil {
		return nil, err
	}
	if err := executeBound(db, "UPDATE boards SET updated_at=?1 WHERE slug=?2", []Param{ParamReal{boardNow(h)}, ParamText{slug}}); err != nil {
		return nil, err
	}
	current, err := boardSync(h, root, slug)
	if err != nil {
		return nil, err
	}
	return new(passed && current.Passed), nil
}

func hookRefreshWorker(h *Host, root string, sid, slug string) byte {
	passed, err := hookRefreshProofs(h, root, sid, slug)
	if err != nil {
		return 1
	}
	if rt.Equal(passed, new(true)) && cqEnabled(h, root) {
		diff := cqDiff(h, root, nil, false, []string{}, false)
		_, _ = cqRecord(h, root, diff, "diff", false)
	}
	return 0
}

type HookRefresh int

const (
	HookRefreshFinished HookRefresh = iota
	HookRefreshRunning
	HookRefreshUnavailable
)

var hookRefreshNames = [...]string{"Finished", "Running", "Unavailable"}

func (v HookRefresh) String() string      { return "HookRefresh." + hookRefreshNames[v] }
func (v HookRefresh) EnumNames() []string { return hookRefreshNames[:] }

func hookStartRefresh(h *Host, root string, sid, slug string, end int) HookRefresh {
	exe, err := studioExecutable(h)
	if err != nil {
		return HookRefreshUnavailable
	}
	cmd := sys.NewCommand(exe)
	cmd.Args = []string{"hook", "refresh-proofs", root, sid, slug}
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: false, ResetSigpipe: true, Detached: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return HookRefreshUnavailable
	}
	now := h.Clock.Now()
	if now < end {
		v, _ := child.WaitWithin(end - now)
		if v != nil {
			if result := rt.Try(child.CloseExit()); result.Err == nil && result.Value.Exited() && result.Value.Number == 0 {
				return HookRefreshFinished
			}
			return HookRefreshUnavailable
		}
	}
	subject := child.Detach()
	if subject.Err == nil {
		return HookRefreshRunning
	}
	errorValue := subject.Err.(sys.IoDetachError)
	errorValue.Child.Abort()
	return HookRefreshUnavailable
}

func hookStopSpec(h *Host, root, sid string, deadline *int, deferred **string) BoardHookResult {
	found := boardResolve(h, root, nil, new(sid))
	if found == nil {
		return BoardHookResult{}
	}
	slug := *found
	state, err := boardEvaluate(h, root, slug, true)
	if err != nil {
		return hookSpecHookCheck(h, root, "stop", sid, false, false, "")
	}
	result, err := boardHookVerdict(state, true, "deepmodebot spec-rubric stop gate")
	if err != nil {
		return hookSpecHookCheck(h, root, "stop", sid, false, false, "")
	}
	if deadline == nil {
		return result
	}
	end := *deadline
	if !result.Block || len(hookStopRows(state, sid)) == 0 {
		*deferred = nil
		return result
	}
	return hookRefreshStale(h, root, sid, slug, end, state.CurrentTreeSha, result, deferred)
}

func hookRefreshStale(h *Host, root string, sid, slug string, end int, tree string, verdict BoardHookResult, deferred **string) BoardHookResult {
	result := verdict
	if hookTargetBusy(h, root) {
		return result
	}
	key := hex.EncodeToString(rt.SHA256([]byte(tree + "\n" + result.Reason)))
	if !rt.Equal(*deferred, new(key)) {
		*deferred = nil
		subject := hookStartRefresh(h, root, sid, slug, end)
		switch subject {
		case HookRefreshFinished:
			return hookSpecHookCheck(h, root, "stop", sid, false, false, "")
		case HookRefreshRunning:
			result.Reason = "Verification is still running in " + root + ". Check the board again before finishing. Do not start a second verifier."
			return result
		case HookRefreshUnavailable:
			if boardVerificationWriteFence(h, root, root) == nil {
				*deferred = new(key)
			}
		}
	}
	result.Reason += "\nAutomatic stale-proof refresh did not finish."
	return result
}

// The one thing a stop hook enforces: a session keeps working on its own unfinished board.
func hookOpenGoal(h *Host, root, sid string, deadline *int, deferred **string) *string {
	if !hookHasSessionBoard(h, root, sid) || hookSpecRubricMode(h, root) == HookSpecModeOff || hookBoardPaused(h, root, sid) {
		return nil
	}
	check := hookStopSpec(h, root, sid, deadline, deferred)
	if check.Block && check.Total != nil {
		return new(check.Reason)
	}
	return nil
}
