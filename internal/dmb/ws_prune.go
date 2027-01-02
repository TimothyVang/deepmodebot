package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type WsPruned struct {
	AfterBytes        int    `json:"after_bytes"`
	BeforeBytes       int    `json:"before_bytes"`
	DBPath            string `json:"db_path"`
	DroppedPrs        int    `json:"dropped_prs"`
	DroppedRepos      int    `json:"dropped_repos"`
	DroppedStates     int    `json:"dropped_states"`
	DroppedWorkspaces int    `json:"dropped_workspaces"`
	ReclaimedBytes    int    `json:"reclaimed_bytes"`
}

func wsOldRepos(h *Host, db int, cutoff float64, removeUndated bool) ([]string, error) {
	stmt, err := prepare(db, "SELECT r.repo_key,r.main_checkout,CASE WHEN MAX(r.last_sync_ts,r.last_pr_sync_ts)>0 THEN MAX(r.last_sync_ts,r.last_pr_sync_ts) ELSE COALESCE(w.latest,0) END FROM repos r LEFT JOIN (SELECT repo_key,MAX(updated_at) latest FROM workspaces GROUP BY repo_key) w ON w.repo_key=r.repo_key")
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var keys []string
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		last := SqliteReal(stmt, 2)
		var stale bool
		if last <= 0.0 {
			stale = removeUndated
		} else {
			stale = last < cutoff
		}
		if stale || !wsIsDir(h, columnText(stmt, 1)) {
			keys = append(keys, columnText(stmt, 0))
		}
	}
	return keys, nil
}

func wsOldTrees(h *Host, db int, cutoff float64) ([]rt.Tuple2[string, string], error) {
	stmt, err := prepare(db, "SELECT repo_key,worktree_key,path,updated_at FROM workspaces")
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var keys []rt.Tuple2[string, string]
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		last := SqliteReal(stmt, 3)
		if last > 0.0 && last < cutoff || !wsIsDir(h, columnText(stmt, 2)) {
			keys = append(keys, rt.Tuple2[string, string]{A: columnText(stmt, 0), B: columnText(stmt, 1)})
		}
	}
	return keys, nil
}

func wsPruneRows(h *Host, db int, cutoff float64, removeUndated bool) (_ WsPruned, err error) {
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return WsPruned{}, err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	repos, err := wsOldRepos(h, db, cutoff, removeUndated)
	if err != nil {
		return WsPruned{}, err
	}
	for _, key := range repos {
		if err := executeBound(db, "DELETE FROM repos WHERE repo_key=?1", []Param{ParamText{key}}); err != nil {
			return WsPruned{}, err
		}
	}
	// Count only worktrees that survived cascading repository deletion.
	trees, err := wsOldTrees(h, db, cutoff)
	if err != nil {
		return WsPruned{}, err
	}
	for _, item := range trees {
		if err := executeBound(db, "DELETE FROM workspaces WHERE worktree_key=?1", []Param{ParamText{item.B}}); err != nil {
			return WsPruned{}, err
		}
		if item.B != item.A {
			params := []Param{ParamText{item.A}, ParamText{item.B}}
			if err := executeBound(db, "DELETE FROM files WHERE repo_key=?1 AND worktree_key=?2", params); err != nil {
				return WsPruned{}, err
			}
			if err := executeBound(db, "DELETE FROM worktree_deleted WHERE repo_key=?1 AND worktree_key=?2", params); err != nil {
				return WsPruned{}, err
			}
		}
	}
	if err := executeBound(db, "DELETE FROM prs WHERE synced_at>0 AND synced_at<?1", []Param{ParamReal{cutoff}}); err != nil {
		return WsPruned{}, err
	}
	prs := int(SqliteChanges(db))
	if err := executeBound(db, "DELETE FROM project_state WHERE updated_at>0 AND updated_at<?1", []Param{ParamReal{cutoff}}); err != nil {
		return WsPruned{}, err
	}
	states := int(SqliteChanges(db))
	if err := execute(db, "COMMIT"); err != nil {
		return WsPruned{}, err
	}
	return WsPruned{DroppedRepos: len(repos), DroppedWorkspaces: len(trees), DroppedPrs: prs, DroppedStates: states}, nil
}

func wsPruneDB(h *Host, path string, days float64) (WsPruned, error) {
	v2 := wsNow(h)
	var v float64
	if days > 0.0 {
		v = days
	} else {
		v = 0.0
	}
	cutoff := v2 - v*86400.0
	db, err := wsOpen(h, path, false)
	if err != nil {
		return WsPruned{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	stats, err := wsPruneRows(h, db, cutoff, days >= 0.0)
	if err != nil {
		return WsPruned{}, err
	}
	_ = execute(db, "INSERT INTO symbols_fts(symbols_fts) VALUES('optimize')")
	_ = execute(db, "PRAGMA wal_checkpoint(TRUNCATE); VACUUM;")
	return stats, nil
}

func wsPrune(h *Host, opts WsOpts) (byte, error) {
	path := wsDBPath(h, opts.DB, opts.UseGlobal, wsRepo(h, "."))
	exists, err := h.Fs.Exists(path)
	if err != nil {
		return 0, err
	}
	stats := WsPruned{}
	if exists {
		before := wsBytes(h, path)
		v, err := wsPruneDB(h, path, opts.Days)
		if err != nil {
			return 0, err
		}
		stats = v
		stats.BeforeBytes = before
		stats.AfterBytes = wsBytes(h, path)
		if before > stats.AfterBytes {
			stats.ReclaimedBytes = before - stats.AfterBytes
		}
	}
	stats.DBPath = wsDisplay(path)
	if opts.AsJSON {
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(stats)) + "\n")); err != nil {
			return 0, err
		}
	} else if !exists {
		if err := h.Stdio.Write([]byte("prune: nothing to prune (" + path + " does not exist)\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte("pruned: repos=" + strconv.Itoa(stats.DroppedRepos) + " workspaces=" + strconv.Itoa(stats.DroppedWorkspaces) + " prs=" + strconv.Itoa(stats.DroppedPrs) + " states=" + strconv.Itoa(stats.DroppedStates) + " | reclaimed " + strconv.Itoa(stats.ReclaimedBytes) + " bytes (" + strconv.Itoa(stats.BeforeBytes) + " -> " + strconv.Itoa(stats.AfterBytes) + ")\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
