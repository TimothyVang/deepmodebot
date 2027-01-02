package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type WsWorktree struct {
	Key        string
	Path       string
	RawPath    string
	Branch     string
	Head       string
	Main       bool
	Detached   bool
	Dirty      int64
	Source     string
	OrcaID     string
	OrcaName   string
	OrcaHost   string
	OrcaStatus string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *WsWorktree) SetDefaults() {
	v.Source = "git"
}

type WsWorktrees struct {
	GitOK       bool
	OrcaUsed    bool
	Now         float64
	Rows        []WsWorktree
	ForeignRows []rt.Tuple2[WsRepo, WsWorktree]
}

func wsShortBranch(name string) string {
	if strings.HasPrefix(name, "refs/heads/") {
		return name[11:len(name)]
	}
	return name
}

func wsGitTrees(h *Host, text, mainValue string) []WsWorktree {
	var rows []WsWorktree
	row := WsWorktree{Source: "git"}
	prunable := false
	lines := rt.Lines(text)
	for i := range len(lines) + 1 {
		line, _ := rt.At(lines, i)
		if rt.Trim(line) == "" {
			if !prunable && !(row.RawPath == "") && wsIsDir(h, row.RawPath) {
				realValue := wsReal(h, row.RawPath)
				row.Key = wsKey(realValue)
				row.Path = wsDisplay(realValue)
				row.Main = row.Key == mainValue
				rows = append(rows, row)
			}
			row = WsWorktree{Source: "git"}
			prunable = false
		} else if strings.HasPrefix(line, "worktree ") {
			row.RawPath = rt.Trim(line[9:len(line)])
		} else if strings.HasPrefix(line, "HEAD ") {
			row.Head = firstChars(rt.Trim(line[5:len(line)]), 12)
		} else if strings.HasPrefix(line, "branch ") {
			row.Branch = wsShortBranch(rt.Trim(line[7:len(line)]))
		} else if line == "detached" {
			row.Detached = true
		} else if strings.HasPrefix(line, "prunable") {
			prunable = true
		}
	}
	return rows
}

func wsDirtyIndices(rows []WsWorktree, current string, fast bool) []int {
	var indices []int
	var seen rt.Set[string]
	var limit int
	if fast {
		limit = 2
	} else {
		limit = 16
	}
	for pass := range 3 {
		if fast && pass == 2 {
			break
		}
		for i := range len(rows) {
			row := rows[i]
			var wanted bool
			switch pass {
			case 0:
				wanted = row.Key == current
			case 1:
				wanted = row.Main
			default:
				wanted = !row.Detached
			}
			if !wanted || seen.Has(row.Key) {
				continue
			}
			seen.Insert(row.Key)
			indices = append(indices, i)
			if len(indices) == limit {
				return indices
			}
		}
	}
	return indices
}

func wsDirtyCount(h *Host, path string) int64 {
	found := wsGitText(h, path, []string{"-c", "core.preloadIndex=false", "status", "--porcelain"})
	if found == nil {
		return 0
	}
	status := *found
	var count int64
	for _, line := range rt.Lines(status) {
		if !(rt.Trim(line) == "") {
			count++
		}
	}
	return count
}

func wsCheckDirty(h *Host, rows *[]WsWorktree, current string, fast bool) {
	indices := wsDirtyIndices(*rows, current, fast)
	start := 0
	for start < len(indices) {
		end := min(start+3, len(indices))
		var paths []string
		for i := start; i < end; i++ {
			paths = append(paths, (*rows)[indices[i]].RawPath)
		}
		counts := rt.ParMap(h.Tasks, paths, func(path string) int64 { return wsDirtyCount(h, path) })
		for i := start; i < end; i++ {
			(*rows)[indices[i]].Dirty = counts[i-start]
		}
		start = end
	}
}

func wsOrcaField(item jsonx.Value, keys []string) string {
	for _, key := range keys {
		if found := item.Lookup(key); found != nil {
			if found2 := found.AsString(); found2 != nil {
				return *found2
			}
		}
	}
	return ""
}

func wsOrcaRows(text string) *[]jsonx.Value {
	doc, err := jsonx.Parse(text)
	if err != nil {
		return nil
	}
	var rows []jsonx.Value
	if doc.IsList() {
		items := doc.Items()
		for i := range len(items) {
			rows = append(rows, items[i])
		}
		return new(rows)
	}
	if !doc.IsObject() {
		return nil
	}
	for _, key := range []string{"worktrees", "items", "data", "rows"} {
		if found := doc.Lookup(key); found != nil {
			if found.IsList() {
				items2 := found.Items()
				for i := range len(items2) {
					rows = append(rows, items2[i])
				}
			}
			break
		}
	}
	return new(rows)
}

func wsFetchOrca(h *Host) *[]jsonx.Value {
	found := sys.Which(h.Env, h.Fs, "orca", sys.AllowScripts)
	if found == nil {
		return nil
	}
	exe := *found
	cmd := sys.NewCommand(exe)
	cmd.Args = []string{"worktree", "list", "--json"}
	output, err := h.Process.Run(cmd)
	if err != nil {
		return nil
	}
	if output.Status != sys.ExitCode(0) {
		return nil
	}
	return wsOrcaRows(output.Stdout)
}

func wsOrcaTree(h *Host, item jsonx.Value) *WsWorktree {
	raw := rt.Trim(wsOrcaField(item, []string{"path", "worktreePath", "worktree_path", "directory", "dir"}))
	if raw == "" {
		return nil
	}
	realValue := wsReal(h, raw)
	branch := wsShortBranch(wsOrcaField(item, []string{"branch", "headRef", "gitBranch"}))
	v, ok := item.Get("dirty")
	if !ok {
		v2, _ := item.Get("isDirty")
		v = v2
	}
	dirty := rt.Or(v.AsBool(), false)
	v4 := wsKey(realValue)
	v5 := wsDisplay(realValue)
	var v3 int64
	if dirty {
		v3 = 1
	} else {
		v3 = 0
	}
	v8 := wsOrcaField(item, []string{"id"})
	v6, ok3 := item.Get("name")
	if !ok3 {
		v7, _ := item.Get("displayName")
		v6 = v7
	}
	v11 := rt.Or(v6.AsString(), "")
	v9, ok5 := item.Get("host")
	if !ok5 {
		v10, _ := item.Get("environment")
		v9 = v10
	}
	v14 := rt.Or(v9.AsString(), "")
	v12, ok7 := item.Get("status")
	if !ok7 {
		v13, _ := item.Get("state")
		v12 = v13
	}
	return new(WsWorktree{
		Key:        v4,
		Path:       v5,
		RawPath:    raw,
		Source:     "orca",
		Detached:   branch == "",
		Branch:     branch,
		Dirty:      v3,
		OrcaID:     v8,
		OrcaName:   v11,
		OrcaHost:   v14,
		OrcaStatus: rt.Or(v12.AsString(), ""),
	})
}

func wsOverlayOrca(row *WsWorktree, source WsWorktree) {
	row.Source = "git+orca"
	row.OrcaID = source.OrcaID
	row.OrcaName = source.OrcaName
	row.OrcaHost = source.OrcaHost
	row.OrcaStatus = source.OrcaStatus
	if row.Branch == "" {
		row.Branch = source.Branch
	}
}

func wsMergeOrca(h *Host, repo WsRepo, item jsonx.Value, foreign bool, index *rt.Map[string, int], plan *WsWorktrees) {
	found := wsOrcaTree(h, item)
	if found == nil {
		return
	}
	row := *found
	if found2 := index.Lookup(row.Key); found2 != nil {
		wsOverlayOrca(&plan.Rows[*found2], row)
		return
	}
	if !wsIsDir(h, row.RawPath) {
		return
	}
	owner := wsOrcaField(item, []string{"repoPath", "repo_path", "repoRoot"})
	row.Main = row.Key == repo.RepoKey
	if row.Main || strings.HasPrefix(row.Key, repo.RepoKey+"/") || !(owner == "") && wsKey(wsReal(h, owner)) == repo.RepoKey {
		index.Insert(row.Key, len(plan.Rows))
		plan.Rows = append(plan.Rows, row)
	} else if foreign {
		if found3 := wsRepo(h, row.RawPath); found3 != nil {
			if found3.RepoKey == repo.RepoKey {
				return
			}
			row.Main = row.Key == found3.RepoKey
			plan.ForeignRows = append(plan.ForeignRows, rt.Tuple2[WsRepo, WsWorktree]{A: *found3, B: row})
		}
	}
}

func wsPrepareWorktrees(h *Host, repo WsRepo, noOrca bool, foreign, fast bool) WsWorktrees {
	plan := WsWorktrees{Now: wsNow(h)}
	var index rt.Map[string, int]
	if found := wsGitText(h, repo.CheckoutRoot, []string{"worktree", "list", "--porcelain"}); found != nil {
		plan.GitOK = true
		rows := wsGitTrees(h, *found, wsKey(repo.MainCheckout))
		wsCheckDirty(h, &rows, repo.WorktreeKey, fast)
		for _, row := range rows {
			if found2 := index.Lookup(row.Key); found2 != nil {
				plan.Rows[*found2] = row
			} else {
				index.Insert(row.Key, len(plan.Rows))
				plan.Rows = append(plan.Rows, row)
			}
		}
	}
	if !noOrca {
		if found2 := wsFetchOrca(h); found2 != nil {
			plan.OrcaUsed = true
			for _, item := range *found2 {
				wsMergeOrca(h, repo, item, foreign, &index, &plan)
			}
		}
	}
	slices.SortStableFunc(plan.Rows, func(a WsWorktree, b WsWorktree) int {
		if a.Key < b.Key {
			return -1
		}
		if a.Key > b.Key {
			return 1
		}
		return 0
	})
	return plan
}

// Foreign rows carry Orca metadata only. Keep Git's HEAD and status when
// that checkout was already indexed through its own repository.
func wsWriteTree(db int, key string, row WsWorktree, now float64, foreign bool) error {
	var update string
	if foreign {
		update = "source=CASE WHEN workspaces.source='git' THEN 'git+orca' ELSE excluded.source END"
	} else {
		update = "head_sha=excluded.head_sha,is_main=excluded.is_main,is_detached=excluded.is_detached,is_dirty=excluded.is_dirty,dirty_count=excluded.dirty_count,source=excluded.source"
	}
	sql := "INSERT INTO workspaces(worktree_key,repo_key,path,branch,head_sha,is_main,is_detached,is_dirty,dirty_count,source,orca_id,orca_name,orca_host,orca_status,updated_at) VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15) ON CONFLICT(worktree_key) DO UPDATE SET repo_key=excluded.repo_key,path=excluded.path,branch=excluded.branch," + update + ",orca_id=excluded.orca_id,orca_name=excluded.orca_name,orca_host=excluded.orca_host,orca_status=excluded.orca_status,updated_at=excluded.updated_at"
	v2 := ParamText{row.Key}
	v3 := ParamText{key}
	v4 := ParamText{row.Path}
	v5 := ParamText{row.Branch}
	v6 := ParamText{row.Head}
	var v int64
	if row.Main {
		v = 1
	} else {
		v = 0
	}
	v8 := ParamInteger{v}
	var v7 int64
	if row.Detached {
		v7 = 1
	} else {
		v7 = 0
	}
	v10 := ParamInteger{v7}
	var v9 int64
	if row.Dirty > 0 {
		v9 = 1
	} else {
		v9 = 0
	}
	if err := executeBound(db, sql, []Param{v2, v3, v4, v5, v6, v8, v10, ParamInteger{v9}, ParamInteger{row.Dirty}, ParamText{row.Source}, ParamText{row.OrcaID}, ParamText{row.OrcaName}, ParamText{row.OrcaHost}, ParamText{row.OrcaStatus}, ParamReal{now}}); err != nil {
		return err
	}
	return nil
}

func wsPruneTrees(db int, key string, rows []WsWorktree) error {
	var keep rt.Set[string]
	for _, row := range rows {
		keep.Insert(row.Key)
	}
	var stale []string
	{
		err := func() (err error) {
			stmt, err := prepareBound(db, "SELECT worktree_key FROM workspaces WHERE repo_key=?1", []Param{ParamText{key}})
			if err != nil {
				return err
			}
			defer func() {
				SqliteFinalize(stmt)
			}()
			for {
				v, err := nextRow(db, stmt)
				if err != nil {
					return err
				}
				if !v {
					break
				}
				path := columnText(stmt, 0)
				if !keep.Has(path) {
					stale = append(stale, path)
				}
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}
	for _, path := range stale {
		for _, table := range []string{"workspaces", "files", "worktree_deleted"} {
			if err := executeBound(db, "DELETE FROM "+table+" WHERE repo_key=?1 AND worktree_key=?2", []Param{ParamText{key}, ParamText{path}}); err != nil {
				return err
			}
		}
	}
	return nil
}

func wsApplyWorktrees(h *Host, db int, repo WsRepo, plan WsWorktrees) (int, bool, error) {
	for _, item := range plan.ForeignRows {
		if err := wsUpsertRepo(h, db, item.A, false); err != nil {
			return 0, false, err
		}
	}
	for _, item2 := range plan.ForeignRows {
		if err := wsWriteTree(db, item2.A.RepoKey, item2.B, plan.Now, true); err != nil {
			return 0, false, err
		}
	}
	// A transient Git failure is not evidence that a checkout disappeared.
	if plan.GitOK {
		if err := wsPruneTrees(db, repo.RepoKey, plan.Rows); err != nil {
			return 0, false, err
		}
	}
	for _, row := range plan.Rows {
		if err := wsWriteTree(db, repo.RepoKey, row, plan.Now, false); err != nil {
			return 0, false, err
		}
	}
	return len(plan.Rows), plan.OrcaUsed, nil
}
