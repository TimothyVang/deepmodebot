package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func boardPointers(h *Host, root string, slug, session string) error {
	path, err := boardPath(h, root, slug)
	if err != nil {
		return err
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return DbError{Message: "invalid board directory"}
	}
	raw := "{\"session_id\":" + jsonx.Encode(session) + ",\"slug\":" + jsonx.Encode(slug) + ",\"updated_at\":" + rt.ShowFloat(boardNow(h)) + "}"
	payload := prettyJSON(raw) + "\n"
	if err := boardAtomic(h, root, nativeJoin(dir, "latest.json"), payload); err != nil {
		return err
	}
	if session == "" {
		return nil
	}
	sessions := nativeJoin(dir, "sessions")
	if err := boardNoLink(h, sessions, "sessions dir"); err != nil {
		return err
	}
	if err := h.Fs.MakeDirAll(sessions); err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: gateMapError(failure.Kind)}
	}
	if err := boardAtomic(h, root, nativeJoin(sessions, boardSession(session)+".json"), payload); err != nil {
		return err
	}
	return nil
}

func boardSlugPaused(h *Host, root, slug string) bool {
	db, err := boardOpen(h, root, slug)
	if err != nil {
		return false
	}
	defer func() {
		SqliteClose(db)
	}()
	stmt, err := prepareBound(db, "SELECT paused FROM boards WHERE slug=?1", []Param{ParamText{slug}})
	if err != nil {
		return false
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, _ := nextRow(db, stmt)
	return v && SqliteNumber(stmt, 0) != 0
}

func boardSessionAllowed(h *Host, root, slug string, rebind bool) bool {
	path, err := boardPath(h, root, slug)
	if err != nil {
		return true
	}
	if !fileExists(h, path) || boardSlugPaused(h, root, slug) {
		return true
	}
	state, err := boardEvaluate(h, root, slug, true)
	if err != nil {
		return false
	}
	// A stale-only board may release a session even though resetting it still requires confirmation.
	return state.Passed || rebind && state.LockOK && state.Total > 0 && len(state.OpenIds) == 0 && len(state.BlockedIds) == 0 && len(state.TamperedIds) == 0
}

func boardResetOK(h *Host, root, slug string) bool {
	return boardSessionAllowed(h, root, slug, false)
}

func boardRebindOK(h *Host, root, slug string) bool {
	return boardSessionAllowed(h, root, slug, true)
}

type BoardSessionChange interface{ isBoardSessionChange() }

type BoardSessionChangePause struct{ Value string }
type BoardSessionChangeResume struct{}
type BoardSessionChangeAttach struct{ Value string }

func (BoardSessionChangePause) isBoardSessionChange()  {}
func (BoardSessionChangeResume) isBoardSessionChange() {}
func (BoardSessionChangeAttach) isBoardSessionChange() {}

func boardSessionUpdate(db int, slug string, change BoardSessionChange, now float64) (err error) {
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	var action string
	var detail string
	switch kind := change.(type) {
	case BoardSessionChangePause:
		var clean string
		if rt.Trim(kind.Value) == "" {
			clean = "paused by operator"
		} else {
			clean = firstChars(rt.Trim(kind.Value), 240)
		}
		if err := executeBound(db, "UPDATE boards SET paused=1,pause_reason=?1,paused_at=?2,updated_at=?2 WHERE slug=?3", []Param{ParamText{clean}, ParamReal{now}, ParamText{slug}}); err != nil {
			return err
		}
		action, detail = "pause", clean
	case BoardSessionChangeResume:
		if err := executeBound(db, "UPDATE boards SET paused=0,pause_reason='',paused_at=0,updated_at=?1 WHERE slug=?2", []Param{ParamReal{now}, ParamText{slug}}); err != nil {
			return err
		}
		action, detail = "resume", ""
	case BoardSessionChangeAttach:
		if err := executeBound(db, "UPDATE boards SET session_id=?1,updated_at=?2 WHERE slug=?3", []Param{ParamText{kind.Value}, ParamReal{now}, ParamText{slug}}); err != nil {
			return err
		}
		action, detail = "attach", kind.Value
	}
	if err := executeBound(db, "INSERT INTO events(spec_id,action,score,detail,created_at) VALUES ('',?1,0,?2,?3)", []Param{ParamText{action}, ParamText{detail}, ParamReal{now}}); err != nil {
		return err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}

func boardChangeSession(h *Host, root string, slug, session *string, change BoardSessionChange) (BoardState, error) {
	repo, err := quotaRoot(h, root)
	if err != nil {
		failure := err.(UsageError)
		return BoardState{}, DbError{Message: failure.Message}
	}
	var attach string
	if attach2, ok := change.(BoardSessionChangeAttach); ok {
		if attach2.Value == "" {
			return BoardState{}, DbError{Message: "--session is required and must contain alphanumeric characters"}
		}
		attach = attach2.Value
	} else {
		attach = ""
	}
	found2 := boardResolve(h, repo, slug, new(rt.Or(session, "")))
	if found2 == nil {
		var v string
		{
			if !(attach == "") {
				return BoardState{}, DbError{Message: "spec board not found to attach; pass --slug or run `dmb spec init` first"}
			}
			found := boardGlobal(h, repo)
			if found == nil {
				return BoardState{}, DbError{Message: "spec board not found; pass --slug or run `dmb spec init` first"}
			}
			v = *found
		}
		found2 = new(v)
	}
	target := *found2
	now := boardNow(h)
	{
		err := func() (err error) {
			db, err := boardOpen(h, repo, target)
			if err != nil {
				return err
			}
			defer func() {
				SqliteClose(db)
			}()
			if err := boardSessionUpdate(db, target, change, now); err != nil {
				return err
			}
			return nil
		}()
		if err != nil {
			return BoardState{}, err
		}
	}
	if !(attach == "") {
		if err := boardPointers(h, repo, target, attach); err != nil {
			return BoardState{}, err
		}
	}
	v2, err := boardSync(h, repo, target)
	if err != nil {
		return BoardState{}, err
	}
	return v2, nil
}

func boardPause(h *Host, root string, slug, session *string, reason string) (BoardState, error) {
	v, err := boardChangeSession(h, root, slug, session, BoardSessionChangePause{reason})
	if err != nil {
		return BoardState{}, err
	}
	return v, nil
}

func boardResume(h *Host, root string, slug, session *string) (BoardState, error) {
	v, err := boardChangeSession(h, root, slug, session, BoardSessionChangeResume{})
	if err != nil {
		return BoardState{}, err
	}
	return v, nil
}

func boardAttach(h *Host, root, session string, slug *string) (BoardState, error) {
	v, err := boardChangeSession(h, root, slug, nil, BoardSessionChangeAttach{boardSession(session)})
	if err != nil {
		return BoardState{}, err
	}
	return v, nil
}
