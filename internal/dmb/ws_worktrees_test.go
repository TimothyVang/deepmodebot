package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WsWorktrees_WorkspaceTreesPorcelainIgnoresMissingAndPrunableCheckoutsAndPrioritizesCurrentThenMain(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	for _, path := range []string{"/main", "/active checkout", "/pruned", "/other"} {
		if err := h.Fs.MakeDirAll(path); err != nil {
			t.Fatal(err)
		}
	}
	text := `worktree /other
branch refs/heads/topic

worktree /main
HEAD 1234567890abcdef
branch refs/heads/main

worktree /pruned
prunable expired

worktree /gone

worktree /active checkout
detached`
	rows := wsGitTrees(h, text, wsKey(wsReal(h, "/main")))
	if len(rows) != 3 {
		t.Fatal("assert failed: len(rows) != 3")
	}
	if !(rows[0].Branch == "topic" && rows[1].Head == "1234567890ab") {
		t.Fatal("assert failed: !(rows[0].Branch == \"topic\" && rows[1].Head == \"1234567890ab\")")
	}
	if !(rows[1].Main && rows[2].Detached) {
		t.Fatal("assert failed: !(rows[1].Main && rows[2].Detached)")
	}
	if !rt.Equal(wsDirtyIndices(rows, rows[2].Key, true), []int{2, 1}) {
		t.Fatal("assert failed: !rt.Equal(wsDirtyIndices(rows, rows[2].Key, true), []int{2, 1})")
	}
	if !rt.Equal(wsDirtyIndices(rows, rows[2].Key, false), []int{2, 1, 0}) {
		t.Fatal("assert failed: !rt.Equal(wsDirtyIndices(rows, rows[2].Key, false), []int{2, 1, 0})")
	}
	if !rt.Equal(wsDirtyIndices(rows, rows[1].Key, false), []int{1, 0}) {
		t.Fatal("assert failed: !rt.Equal(wsDirtyIndices(rows, rows[1].Key, false), []int{1, 0})")
	}
}

func Test_WsWorktrees_WorkspaceTreesOrcaMetadataAcceptsAlternateFieldsWhileRetainingGitStatus(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/checkout"); err != nil {
		t.Fatal(err)
	}
	text := `{"items":[{"directory":"/checkout","gitBranch":"refs/heads/demo","id":"id","displayName":"name","environment":"host","state":"active","isDirty":true}]}`
	found := wsOrcaRows(text)
	if found == nil {
		found = new([]jsonx.Value{})
	}
	items := *found
	if len(items) != 1 {
		t.Fatal("assert failed: len(items) != 1")
	}
	found2 := wsOrcaTree(h, items[0])
	if found2 == nil {
		found2 = new(WsWorktree{Source: "git"})
	}
	source := *found2
	if !(source.Branch == "demo" && source.Dirty == 1 && source.OrcaStatus == "active") {
		t.Fatal("assert failed: !(source.Branch == \"demo\" && source.Dirty == 1 && source.OrcaStatus == \"active\")")
	}
	row := WsWorktree{Head: "1234", Dirty: 4, Detached: true, Source: "git"}
	wsOverlayOrca(&row, source)
	if !(row.Head == "1234" && row.Detached && row.Dirty == 4) {
		t.Fatal("assert failed: !(row.Head == \"1234\" && row.Detached && row.Dirty == 4)")
	}
	if !(row.Source == "git+orca" && row.Branch == "demo" && row.OrcaHost == "host") {
		t.Fatal("assert failed: !(row.Source == \"git+orca\" && row.Branch == \"demo\" && row.OrcaHost == \"host\")")
	}
	if !(row.OrcaName == "name" && row.OrcaID == "id") {
		t.Fatal("assert failed: !(row.OrcaName == \"name\" && row.OrcaID == \"id\")")
	}
	if !(wsOrcaRows("{}") != nil && wsOrcaRows("[]") != nil) {
		t.Fatal("assert failed: !(wsOrcaRows(\"{}\") != nil && wsOrcaRows(\"[]\") != nil)")
	}
	if !(!(wsOrcaRows("null") != nil) && !(wsOrcaRows("{") != nil)) {
		t.Fatal("assert failed: !(!(wsOrcaRows(\"null\") != nil) && !(wsOrcaRows(\"{\") != nil))")
	}
}

func Test_WsWorktrees_WorkspaceTreesPruneStaleFilesOnlyAfterSuccessfulGitDiscoveryAndPreserveForeignStatus(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	h.Fs = sys.NewMemFs()
	db, err := wsOpen(h, ":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	repo := WsRepo{RepoKey: "r"}
	other := WsRepo{RepoKey: "f"}
	if err := wsUpsertRepo(h, db, repo, false); err != nil {
		t.Fatal(err)
	}
	if err := wsUpsertRepo(h, db, other, false); err != nil {
		t.Fatal(err)
	}
	if err := wsWriteTree(db, "r", WsWorktree{Key: "old", Source: "git"}, 1.0, false); err != nil {
		t.Fatal(err)
	}
	if err := wsWriteTree(db, "f", WsWorktree{Key: "foreign", Dirty: 2, Head: "abcdef", Source: "git"}, 1.0, false); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO files(repo_key,worktree_key,rel_path,mtime_ns,size,lang,role) VALUES('r','old','x',1,1,'rs','src'); INSERT INTO worktree_deleted VALUES('r','old','y')"); err != nil {
		t.Fatal(err)
	}
	plan := WsWorktrees{Now: 2.0, OrcaUsed: true}
	plan.ForeignRows = append(plan.ForeignRows, rt.Tuple2[WsRepo, WsWorktree]{A: other, B: WsWorktree{Source: "orca", Key: "foreign", OrcaID: "o"}})
	count, used, err := wsApplyWorktrees(h, db, repo, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !(count == 0 && used) {
		t.Fatal("assert failed: !(count == 0 && used)")
	}
	v, err := scalar(db, "SELECT count(*) FROM files")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := scalar(db, "SELECT count(*) FROM workspaces WHERE source='git+orca' AND head_sha='abcdef' AND dirty_count=2 AND orca_id='o'")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	if _, _, err := wsApplyWorktrees(h, db, repo, WsWorktrees{GitOK: true, Now: 3.0}); err != nil {
		t.Fatal(err)
	}
	v3, err := scalar(db, "SELECT count(*) FROM files")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0 {
		t.Fatal("assert failed: v3 != 0")
	}
	v4, err := scalar(db, "SELECT count(*) FROM worktree_deleted")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0 {
		t.Fatal("assert failed: v4 != 0")
	}
	v5, err := scalar(db, "SELECT count(*) FROM workspaces")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 1 {
		t.Fatal("assert failed: v5 != 1")
	}
}
