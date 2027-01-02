package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type HookCandidate struct {
	Slug     string
	Updated  float64
	Modified int64
}

func hookCandidateOrder(a, b HookCandidate) int {
	if a.Updated != b.Updated {
		if a.Updated > b.Updated {
			return -1
		}
		return 1
	}
	if a.Modified != b.Modified {
		if a.Modified > b.Modified {
			return -1
		}
		return 1
	}
	return gatePathOrder(a.Slug, b.Slug)
}

func hookBoardUpdated(path, slug string, fallback float64) float64 {
	db, err := openDB(path, true)
	if err != nil {
		return fallback
	}
	defer func() {
		SqliteClose(db)
	}()
	stmt, err := prepareBound(db, "SELECT updated_at FROM boards WHERE slug=?1", []Param{ParamText{slug}})
	if err != nil {
		return fallback
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, _ := nextRow(db, stmt)
	if !v {
		return fallback
	}
	timeValue := SqliteReal(stmt, 0)
	if rt.IsFinite(timeValue) {
		return timeValue
	}
	return fallback
}

func hookBoardCandidates(h *Host, root string) []string {
	found := boardExistingDir(h, root)
	if found == nil {
		return []string{}
	}
	dir := *found
	var rows []HookCandidate
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		slug, ok := strings.CutSuffix(entry.Name, ".db")
		if !ok {
			continue
		}
		ok2 := entry.Kind != sys.KindFile || slug == ""
		if !ok2 {
			v2, _ := boardSlug(slug)
			ok2 = v2 != slug
		}
		if ok2 {
			continue
		}
		path := nativeJoin(dir, entry.Name)
		stat, err := h.Fs.Lstat(path)
		if err != nil {
			continue
		}
		if stat.Kind != sys.KindFile {
			continue
		}
		modified := stat.Modified.Ns
		updated := hookBoardUpdated(path, slug, float64(modified)/1000000000.0)
		rows = append(rows, HookCandidate{Slug: slug, Modified: modified, Updated: updated})
	}
	slices.SortStableFunc(rows, hookCandidateOrder)
	var out []string
	for _, row := range rows {
		out = append(out, row.Slug)
	}
	return out
}

func hookUnfinishedBoardResumeMessage(h *Host, root, sid string) *string {
	if hookHasSessionBoard(h, root, sid) {
		return nil
	}
	for _, slug := range hookBoardCandidates(h, root) {
		state, err := boardEvaluate(h, root, slug, false)
		if err != nil {
			continue
		}
		if state.Passed {
			continue
		}
		v, err := boardJSON(state)
		if err != nil {
			continue
		}
		banner := boardBanner(v)
		var flag string
		if sid == "" {
			flag = ""
		} else {
			flag = " --session " + sid
		}
		return new(banner + "\nTo resume this board in this session: dmb resume --root . --slug " + slug + flag)
	}
	return nil
}

func hookSpecHookCheck(h *Host, root string, event, session string, dirty, requireBoard bool, target string) BoardHookResult {
	sid := boardSession(session)
	slug := boardResolve(h, root, nil, new(sid))
	if event == "pre-write" {
		return boardHookWrite(h, root, slug, sid, target, requireBoard)
	}
	v, err := boardHookFinish(h, root, slug, sid, event == "stop", requireBoard && dirty)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			v = BoardHookResult{Block: true, Reason: failure.Message}
		}
	}
	return v
}

func hookBoardPaused(h *Host, root, sid string) bool {
	clean := boardSession(sid)
	var session *string
	if clean == "" {
		session = nil
	} else {
		session = new(clean)
	}
	found := boardResolve(h, root, nil, session)
	if found == nil {
		return false
	}
	slug := *found
	return boardSlugPaused(h, root, slug)
}

func hookShippedTreeMismatch(h *Host, root string) *string {
	if boardGit(h, root, []string{"rev-parse", "HEAD"}) == nil {
		return nil
	}
	var names []string
	queries := [][]string{[]string{"diff", "HEAD", "--name-only", "--no-renames", "--"}, []string{"ls-files", "--others", "--exclude-standard"}}
	for _, args := range queries {
		found := boardGit(h, root, args)
		if found == nil {
			return new("cannot compare the working tree with HEAD (git " + strings.Join(args, " ") + ")")
		}
		raw := *found
		for _, name := range rt.Lines(raw) {
			if name == ".scratch" || strings.HasPrefix(name, ".scratch/") || strings.HasPrefix(name, ".worktrees/") {
				continue
			}
			if len(names) == 5 {
				names = append(names, "...")
				break
			}
			names = append(names, name)
		}
		if len(names) > 5 {
			break
		}
	}
	if len(names) == 0 {
		return nil
	}
	return new("the working tree differs from HEAD (" + strings.Join(names, ", ") + "); the proofs cover the working tree, not what ships. Commit (or stash) these changes, then ship.")
}

func hookPublishGuard(h *Host, root, cmd string, gated bool) *string {
	if gated {
		if found := hookShippedTreeMismatch(h, root); found != nil {
			return new("deepmodebot spec-rubric gate blocked push/PR: " + *found)
		}
	}
	joined := rt.Replace(rt.Replace(cmd, "\\\r\n", " "), "\\\n", " ")
	merge := compileRule(`(?i)(?:^|[\s;&|(])gh(?:\.exe)?\s+pr\s+merge\b`)
	if findRule(merge, hookStripPosixUnquotedEscapesLine(joined), 0) == nil {
		return nil
	}
	dir := wsReal(h, root)
	var wf CiWorkflow
	subject := rt.Try(ciWorkflow(h, dir, true))
	if subject.Err == nil {
		wf = subject.Value
	} else {
		e := subject.Err.(UsageError)
		if strings.HasPrefix(e.Message, "cannot read workflow: ") {
			v, ok := strings.CutPrefix(e.Message, "cannot read workflow: ")
			if !ok {
				v = e.Message
			}
			return new("merge requires .deepmodebot/ci.yml and a successful dmb gate ci run --full: " + v)
		}
		return new(e.Message)
	}
	if ciCurrent(h, dir, wf) {
		return nil
	}
	_ = ciInvalidate(h, dir)
	return new("pre-merge requires successful unchanged full CI: dmb gate ci run --full --root <repo>")
}

func hookCheckPreShipVerdict(h *Host, root, sid string, mode HookSpecMode, enforced, edited bool) *string {
	if !(mode == HookSpecModeOff) && (enforced || hookHasSessionBoard(h, root, sid)) {
		result := hookSpecHookCheck(h, root, "pre-ship", sid, edited, enforced, "")
		if result.Block {
			var v string
			if result.Reason == "" {
				v = "Spec-to-100 board incomplete"
			} else {
				v = result.Reason
			}
			return new(v)
		}
	}
	if cqEnabled(h, root) {
		opts := CqOptions{Cmd: "hook-check", Root: root, Event: "pre-ship", RequireReceipt: true, Top: 10}
		var result CqGateVerdict
		subject := rt.Try(cqGateVerdict(h, opts))
		if subject.Err == nil {
			result = subject.Value
		} else {
			e := subject.Err.(DbError)
			return new(e.Message)
		}
		if result.Block {
			return new(result.Reason)
		}
	}
	return nil
}

func hookCheckPreShipVerdictForCmd(h *Host, root, sid string, mode HookSpecMode, enforced, edited bool, cmd string) *string {
	kind := hookClassifyShipCommand(cmd)
	if kind == ShipCommandKindNone {
		return nil
	}
	paused := hookBoardPaused(h, root, sid)
	if kind == ShipCommandKindLocalCommit && paused {
		return nil
	}
	gated := !(mode == HookSpecModeOff) && (enforced || hookHasSessionBoard(h, root, sid))
	if kind == ShipCommandKindPublish && paused && gated {
		return new("deepmodebot spec-rubric gate blocked push/PR while board is paused: local WIP/checkpoint commits are allowed while paused, but `git push` / `gh pr create` / `gh pr merge` require resuming (`dmb spec resume`) and verifying all specs to 100/100 fresh first.")
	}
	result := hookCheckPreShipVerdict(h, root, sid, mode, enforced, edited)
	if result != nil || !(kind == ShipCommandKindPublish) {
		return result
	}
	return hookPublishGuard(h, root, cmd, gated)
}
