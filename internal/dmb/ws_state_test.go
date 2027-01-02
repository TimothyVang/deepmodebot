package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WsState_WorkspaceStateMergesScopedProgressAndPreservesRequiredGates(t *testing.T) {
	var fields rt.Map[string, string]
	fields.Insert("active_sprint", "2")
	fields.Insert("goal", "Build   this")
	manifest, err := jsonx.Parse(`{"slices":[null,{"sprint":"1","sme_gate":"Required"},{"sprint":3}],"inventory":[{"status":"PENDING"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	found := wsManifestState("docs/demo.json", manifest, fields)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found.Product == "Build this" && found.ActiveSlices == 1 && found.TotalSlices == 2) {
		t.Fatal("assert failed: !(found.Product == \"Build this\" && found.ActiveSlices == 1 && found.TotalSlices == 2)")
	}
	if !(found.DeferredCount == 1 && found.PendingInventory == 1 && rt.Equal(found.ActiveSprint, new(int64(2)))) {
		t.Fatal("assert failed: !(found.DeferredCount == 1 && found.PendingInventory == 1 && rt.Equal(found.ActiveSprint, new(int64(2))))")
	}
	var records rt.Map[string, WsProject]
	records.Insert(found.StateKey, *found)
	summary, err := jsonx.Parse(`{"scope":{"manifest":"./docs\\demo.json","passed_slices":"1","deferred_slices":["two"],"pending_inventory":["x","y"],"sme_gate_blocked":false},"exit_code":3}`)
	if err != nil {
		t.Fatal(err)
	}
	wsMergeSummary(&records, "run/latest-summary.json", summary)
	row, ok := records.Get("docs/demo.json")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(row.TotalSlices == 2 && row.ActiveSlices == 1 && row.PassedSlices == 1) {
		t.Fatal("assert failed: !(row.TotalSlices == 2 && row.ActiveSlices == 1 && row.PassedSlices == 1)")
	}
	if !(row.SmeGateBlocked == 1 && row.PendingInventory == 2 && rt.Equal(row.LastExitCode, new(int64(3)))) {
		t.Fatal("assert failed: !(row.SmeGateBlocked == 1 && row.PendingInventory == 2 && rt.Equal(row.LastExitCode, new(int64(3))))")
	}
	v, err := jsonx.Parse("{}")
	if err != nil {
		t.Fatal(err)
	}
	wsMergeSummary(&records, "solo/latest-summary.json", v)
	v2, ok2 := records.Get("solo/latest-summary.json")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.Product != "solo" {
		t.Fatal("assert failed: v2.Product != \"solo\"")
	}
}

func Test_WsState_WorkspaceProjectStateUpsertsAndPrunesOnlyOneWorktree(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	db, err := wsOpen(h, ":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	repo := WsRepo{RepoKey: "demo", WorktreeKey: "one"}
	if err := wsUpsertRepo(h, db, repo, true); err != nil {
		t.Fatal(err)
	}
	row := WsProject{StateKey: "state", SourceKind: "manifest", Product: "Demo"}
	v, err := wsApplyStates(h, db, repo, []WsProject{row})
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	row.PassedSlices = 3
	v2, err := wsApplyStates(h, db, repo, []WsProject{row})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, err := scalar(db, "SELECT passed_slices FROM project_state")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 3 {
		t.Fatal("assert failed: v3 != 3")
	}
	repo.WorktreeKey = "two"
	v4, err := wsApplyStates(h, db, repo, []WsProject{row})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1 {
		t.Fatal("assert failed: v4 != 1")
	}
	v5, err := wsApplyStates(h, db, repo, []WsProject{})
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 0 {
		t.Fatal("assert failed: v5 != 0")
	}
	v6, err := scalar(db, "SELECT count(*) FROM project_state WHERE worktree_key='one'")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 1 {
		t.Fatal("assert failed: v6 != 1")
	}
	v7, err := scalar(db, "SELECT count(*) FROM project_state")
	if err != nil {
		t.Fatal(err)
	}
	if v7 != 1 {
		t.Fatal("assert failed: v7 != 1")
	}
}

func Test_WsState_WorkspaceProjectStateCompactLabels(t *testing.T) {
	state, err := jsonx.Parse(`{"source_path":"demo","active_sprint":2,"total_slices":3,"passed_slices":1,"deferred_count":1,"pending_inventory":4,"sme_gate_blocked":1,"last_exit_code":0,"last_exit_reason":"ok"}`)
	if err != nil {
		t.Fatal(err)
	}
	if wsCompactState(state) != "demo S2 1/3 def=1 pend_inv=4 SME_BLOCKED exit=0(ok)" {
		t.Fatal("assert failed: wsCompactState(state) != \"demo S2 1/3 def=1 pend_inv=4 SME_BLOCKED exit=0(ok)\"")
	}
}

func Test_WsState_WorkspaceScanResolvesLinkedManifestsOnlyInsideTheCheckout(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/repo"
	goals := nativeJoin(root, ".scratch/goals")
	if err := h.Fs.MakeDirAll(goals); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(goals, "plan.md"), `---
manifest: './plan.json'
active_sprint: 1
goal: Build
  goal: nested
---
`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(goals, "outside.md"), "---\nmanifest: ../outside.json\n---\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "plan.json"), `{"slices":[{},{"sprint":2}]}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/outside.json", "{\"slices\":[]}"); err != nil {
		t.Fatal(err)
	}
	rows := wsScanStates(h, root)
	if !(len(rows) == 1 && rows[0].StateKey == "plan.json") {
		t.Fatal("assert failed: !(len(rows) == 1 && rows[0].StateKey == \"plan.json\")")
	}
	if !(rows[0].Product == "Build" && rows[0].DeferredCount == 1) {
		t.Fatal("assert failed: !(rows[0].Product == \"Build\" && rows[0].DeferredCount == 1)")
	}
}
