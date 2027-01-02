package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type WsProject struct {
	StateKey         string
	SourceKind       string
	Product          string
	ActiveSprint     *int64
	PassedSlices     int64
	ActiveSlices     int64
	TotalSlices      int64
	DeferredCount    int64
	PendingInventory int64
	SmeGateBlocked   int64
	LastExitCode     *int64
	LastExitReason   string
}

type WsGoalFile struct {
	Path     string
	Modified int64
}

func wsGoalOrder(a, b WsGoalFile) int {
	if a.Modified < b.Modified {
		return -1
	}
	if a.Modified > b.Modified {
		return 1
	}
	return gatePathOrder(a.Path, b.Path)
}

func wsManifestRel(raw string) string {
	path := rt.Replace(rt.Trim(raw), "\\", "/")
	start := 0
	for strings.HasPrefix(path[start:len(path)], "./") {
		start += 2
	}
	return path[start:len(path)]
}

func wsGoalFields(h *Host, path string) rt.Map[string, string] {
	var fields rt.Map[string, string]
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		return fields
	}
	var end int
	if len(bytesValue) > 32768 {
		end = 32768
	} else {
		end = len(bytesValue)
	}
	first := true
	for _, line := range rt.Lines(rt.Lossy(bytesValue[:end])) {
		if first {
			if rt.Trim(line) != "---" {
				break
			}
			first = false
			continue
		}
		if rt.Trim(line) == "---" {
			break
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		sep, ok := rt.Find(line, ":")
		if !ok {
			continue
		}
		value := rt.Trim(line[sep+1 : len(line)])
		if len(value) >= 2 && (value[0] == 34 || value[0] == 39) && value[0] == value[len(value)-1] {
			value = value[1 : len(value)-1]
		}
		fields.Insert(rt.Trim(line[:sep]), value)
	}
	return fields
}

func wsStateNumber(value jsonx.Value, fallback int64) int64 {
	if found := value.AsString(); found != nil {
		v, err := rt.ParseInt(rt.Trim(*found), int64(math.MaxInt64))
		if err != nil {
			v = fallback
		}
		return v
	}
	return rt.Or(value.AsInt64(), fallback)
}

func wsStateCount(value jsonx.Value) int64 {
	if value.IsList() {
		items := value.Items()
		return int64(len(items))
	}
	return wsStateNumber(value, 0)
}

func wsStateText(obj jsonx.Value, key string) string {
	v, _ := obj.Get(key)
	return rt.Or(v.AsString(), "")
}

func wsManifestState(rel string, data jsonx.Value, fields rt.Map[string, string]) *WsProject {
	v, _ := data.Get("slices")
	if !v.IsList() {
		return nil
	}
	items := v.Items()
	product := wsStateText(data, "product")
	if product == "" {
		v2, _ := fields.Get("goal")
		product = rt.Trim(v2)
	}
	product = wsProductFromName(rel, product)
	rec := WsProject{StateKey: rel, SourceKind: "manifest", Product: capSignature(product, 80)}
	v3, _ := fields.Get("active_sprint")
	sprint, _ := rt.ParseInt(rt.Trim(v3), int64(math.MaxInt64))
	if sprint >= 1 {
		rec.ActiveSprint = new(sprint)
	}
	if rt.AsciiLower(wsStateText(data, "sme_gate")) == "required" {
		rec.SmeGateBlocked = 1
	}
	for i := range len(items) {
		var row jsonx.Value = items[i]
		if !row.IsObject() {
			continue
		}
		rec.TotalSlices++
		if sprint >= 1 {
			v4, _ := row.Get("sprint")
			if wsStateNumber(v4, 1) > sprint {
				rec.DeferredCount++
				continue
			}
		}
		rec.ActiveSlices++
		if rt.AsciiLower(wsStateText(row, "sme_gate")) == "required" {
			rec.SmeGateBlocked = 1
		}
	}
	v4, _ := data.Get("inventory")
	if v4.IsList() {
		inventory := v4.Items()
		for i := range len(inventory) {
			if rt.AsciiLower(wsStateText(inventory[i], "status")) == "pending" {
				rec.PendingInventory++
			}
		}
	}
	return new(rec)
}

func wsProductFromName(rel, product string) string {
	if product == "" {
		base, _ := rt.FileName(rel)
		dot, ok2 := rt.FindLast(base, ".")
		if !ok2 {
			dot = len(base)
		}
		if dot == 0 {
			product = base
		} else {
			product = base[:dot]
		}
	}
	return product
}

// Later summaries override progress, but cannot clear a manifest's required SME gate.
func wsMergeSummary(records *rt.Map[string, WsProject], rel string, data jsonx.Value) {
	if !data.IsObject() {
		return
	}
	scope, _ := data.Get("scope")
	manifest := wsManifestRel(wsStateText(scope, "manifest"))
	product := wsStateText(data, "goal")
	if product == "" {
		v, _ := rt.ParentPath(rel)
		v2, _ := rt.FileName(v)
		product = v2
	}
	rec, ok2 := records.Get(manifest)
	if !ok2 {
		rec = WsProject{StateKey: rel, SourceKind: "goal_summary", Product: capSignature(product, 80)}
	}
	v3, _ := scope.Get("active_sprint")
	if found := v3.AsInt64(); found != nil {
		rec.ActiveSprint = new(*found)
	}
	v4, _ := scope.Get("passed_slices")
	rec.PassedSlices = wsStateNumber(v4, 0)
	v5, _ := scope.Get("active_slices")
	active := wsStateNumber(v5, 0)
	v6, _ := scope.Get("total_slices")
	total := wsStateNumber(v6, 0)
	if active != 0 {
		rec.ActiveSlices = active
	}
	if total != 0 {
		rec.TotalSlices = total
	}
	v7, _ := scope.Get("deferred_slices")
	rec.DeferredCount = wsStateCount(v7)
	v8, _ := scope.Get("pending_inventory")
	rec.PendingInventory = wsStateCount(v8)
	v9, _ := scope.Get("sme_gate_blocked")
	if rt.Equal(v9.AsBool(), new(true)) {
		rec.SmeGateBlocked = 1
	}
	v10, _ := data.Get("exit_code")
	rec.LastExitCode = v10.AsInt64()
	rec.LastExitReason = wsStateText(data, "exit_reason")
	records.Insert(rec.StateKey, rec)
}

func wsFindGoals(h *Host, checkout string, goals, summaries *[]WsGoalFile, paths *rt.Map[string, bool]) {
	for _, dir := range []string{".scratch/goals", "docs/specs"} {
		base := nativeJoin(checkout, dir)
		v, _ := h.Fs.List(base)
		for _, entry := range v {
			path := nativeJoin(base, entry.Name)
			if strings.HasSuffix(entry.Name, "-manifest.json") && fileExists(h, path) {
				paths.Insert(wsReal(h, path), true)
			}
			if dir != ".scratch/goals" {
				continue
			}
			info, err := h.Fs.Stat(path)
			if err != nil {
				continue
			}
			matched := false
			if info.Kind == sys.KindFile {
				v2, _ := rt.Extension(entry.Name)
				if v2 == "md" {
					matched = true
					*goals = append(*goals, WsGoalFile{Path: path, Modified: info.Modified.Ns})
				}
			}
			if !matched && info.Kind == sys.KindDir {
				summary := nativeJoin(path, "latest-summary.json")
				stat, err := h.Fs.Stat(summary)
				if err != nil {
					continue
				}
				if stat.Kind == sys.KindFile {
					*summaries = append(*summaries, WsGoalFile{Path: summary, Modified: stat.Modified.Ns})
				}
			}
		}
	}
}

func wsScanStates(h *Host, root string) []WsProject {
	checkout := wsReal(h, root)
	var goals []WsGoalFile
	var summaries []WsGoalFile
	var paths rt.Map[string, bool]
	wsFindGoals(h, checkout, &goals, &summaries, &paths)
	slices.SortStableFunc(goals, wsGoalOrder)
	slices.SortStableFunc(summaries, wsGoalOrder)
	var linked rt.Map[string, rt.Map[string, string]]
	for _, goal := range goals {
		fields := wsGoalFields(h, goal.Path)
		v, _ := fields.Get("manifest")
		rel := wsManifestRel(v)
		if rel == "" {
			continue
		}
		path := nativeJoin(checkout, rel)
		if fileExists(h, path) {
			paths.Insert(wsReal(h, path), true)
		}
		linked.Insert(rel, fields)
	}
	var records rt.Map[string, WsProject]
	for _, path := range slices.Clone(paths.Keys()) {
		found := fenceRelative(checkout, path)
		if found == nil {
			continue
		}
		rel := wsManifestRel(*found)
		v, err := h.Fs.ReadText(path)
		if err != nil {
			continue
		}
		data, err := jsonx.Parse(v)
		if err != nil {
			continue
		}
		fields, _ := linked.GetClone(rel)
		if found2 := wsManifestState(rel, data, fields); found2 != nil {
			records.Insert(rel, *found2)
		}
	}
	for _, summary := range summaries {
		path2 := wsReal(h, summary.Path)
		found := fenceRelative(checkout, path2)
		if found == nil {
			continue
		}
		rel := wsManifestRel(*found)
		v, err := h.Fs.ReadText(path2)
		if err != nil {
			continue
		}
		data, err := jsonx.Parse(v)
		if err != nil {
			continue
		}
		wsMergeSummary(&records, rel, data)
	}
	keys := slices.Clone(records.Keys())
	rt.Sort(keys)
	var result []WsProject
	for _, key := range keys {
		v, ok := records.Get(key)
		if !ok {
			continue
		}
		result = append(result, v)
	}
	return result
}

func wsStateParam(n *int64) Param {
	if n != nil {
		return ParamInteger{*n}
	}
	return ParamNull{}
}

func wsApplyStates(h *Host, db int, repo WsRepo, records []WsProject) (int, error) {
	now := wsNow(h)
	var keep rt.Set[string]
	for _, rec := range records {
		keep.Insert(rec.StateKey)
	}
	var stale []string
	stmt, err := prepareBound(db, "SELECT state_key FROM project_state WHERE repo_key=?1 AND worktree_key=?2", []Param{ParamText{repo.RepoKey}, ParamText{repo.WorktreeKey}})
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return 0, err
		}
		if !v {
			break
		}
		key := columnText(stmt, 0)
		if !keep.Has(key) {
			stale = append(stale, key)
		}
	}
	for _, key := range stale {
		if err := executeBound(db, "DELETE FROM project_state WHERE repo_key=?1 AND worktree_key=?2 AND state_key=?3", []Param{ParamText{repo.RepoKey}, ParamText{repo.WorktreeKey}, ParamText{key}}); err != nil {
			return 0, err
		}
	}
	for _, rec2 := range records {
		if err := executeBound(db, "INSERT INTO project_state(repo_key,worktree_key,state_key,source_kind,source_path,product,active_sprint,passed_slices,active_slices,total_slices,deferred_count,pending_inventory,sme_gate_blocked,last_exit_code,last_exit_reason,updated_at) VALUES(?1,?2,?3,?4,?3,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15) ON CONFLICT(repo_key,worktree_key,state_key) DO UPDATE SET source_kind=excluded.source_kind,source_path=excluded.source_path,product=excluded.product,active_sprint=excluded.active_sprint,passed_slices=excluded.passed_slices,active_slices=excluded.active_slices,total_slices=excluded.total_slices,deferred_count=excluded.deferred_count,pending_inventory=excluded.pending_inventory,sme_gate_blocked=excluded.sme_gate_blocked,last_exit_code=excluded.last_exit_code,last_exit_reason=excluded.last_exit_reason,updated_at=excluded.updated_at", []Param{ParamText{repo.RepoKey}, ParamText{repo.WorktreeKey}, ParamText{rec2.StateKey}, ParamText{rec2.SourceKind}, ParamText{rec2.Product}, wsStateParam(rec2.ActiveSprint), ParamInteger{rec2.PassedSlices}, ParamInteger{rec2.ActiveSlices}, ParamInteger{rec2.TotalSlices}, ParamInteger{rec2.DeferredCount}, ParamInteger{rec2.PendingInventory}, ParamInteger{rec2.SmeGateBlocked}, wsStateParam(rec2.LastExitCode), ParamText{rec2.LastExitReason}, ParamReal{now}}); err != nil {
			return 0, err
		}
	}
	return len(records), nil
}

func wsCompactState(ps jsonx.Value) string {
	product := wsStateText(ps, "product")
	if product == "" {
		product = wsStateText(ps, "source_path")
	}
	parts := []string{product}
	v, _ := ps.Get("active_sprint")
	if found := v.AsInt64(); found != nil {
		parts = append(parts, "S"+strconv.FormatInt(*found, 10))
	}
	v2, _ := ps.Get("total_slices")
	total := rt.Or(v2.AsInt64(), 0)
	if total > 0 {
		v3, _ := ps.Get("passed_slices")
		passed := rt.Or(v3.AsInt64(), 0)
		parts = append(parts, strconv.FormatInt(passed, 10)+"/"+strconv.FormatInt(total, 10))
	}
	v4, _ := ps.Get("deferred_count")
	deferred := rt.Or(v4.AsInt64(), 0)
	if deferred > 0 {
		parts = append(parts, "def="+strconv.FormatInt(deferred, 10))
	}
	v5, _ := ps.Get("pending_inventory")
	pending := rt.Or(v5.AsInt64(), 0)
	if pending > 0 {
		parts = append(parts, "pend_inv="+strconv.FormatInt(pending, 10))
	}
	v6, _ := ps.Get("sme_gate_blocked")
	if rt.Or(v6.AsInt64(), 0) != 0 {
		parts = append(parts, "SME_BLOCKED")
	}
	v7, _ := ps.Get("last_exit_code")
	if found2 := v7.AsInt64(); found2 != nil {
		reason := wsStateText(ps, "last_exit_reason")
		var v8 string
		if reason == "" {
			v8 = "exit=" + strconv.FormatInt(*found2, 10)
		} else {
			v8 = "exit=" + strconv.FormatInt(*found2, 10) + "(" + reason + ")"
		}
		parts = append(parts, v8)
	}
	return strings.Join(parts, " ")
}
